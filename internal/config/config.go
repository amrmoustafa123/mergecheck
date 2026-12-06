// Package config loads runtime settings from environment variables.
package config

import (
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Port, DataDir, PublicURL string
	BuildTime, GitCommit     string
	DatabaseURL              string // empty = single-node JSON file store
	LogFormat                string // "text" or "json"
	MetricsToken             string // if set, /metrics needs "Authorization: Bearer <token>"

	// GitHub access: a GitHub App (preferred) and/or a personal access token.
	GitHubToken   string
	AppID         int64
	AppPrivateKey string // PEM contents
	WebhookSecret string

	GeminiKey, GeminiModel string

	// Sandbox
	Backend        string // docker | kubernetes | off
	SandboxTimeout time.Duration
	SetupTimeout   time.Duration
	MemoryMB       int
	CPUs           string
	Images         map[string]string
	Scanners       []string // builtin, gitleaks, semgrep
	GitleaksImage  string
	GitleaksCmd    string
	SemgrepImage   string
	SemgrepCmd     string
	ScannerMemory  int

	K8sAPIURL, K8sToken, K8sNamespace, K8sRuntimeClass, K8sStorageClass, K8sCloneImage string

	Workers      int
	MaxAttempts  int
	AllowedRepos []string // "owner/repo" or "owner/*"

	// Dashboard access
	AuthMode        string // none | github
	OAuthClientID   string
	OAuthSecret     string
	SessionSecret   string
	AdminLogins     []string
	GitHubWebURL    string // https://github.com (override for GitHub Enterprise)
	GitHubAPIURL    string // https://api.github.com
	PublicAnalytics bool   // expose thresholded, anonymous aggregate metrics
}

func Load() Config {
	backend := strings.ToLower(env("SANDBOX", "docker"))
	return Config{
		Port:          env("PORT", "8080"),
		DataDir:       env("DATA_DIR", "./data"),
		PublicURL:     strings.TrimRight(env("PUBLIC_URL", ""), "/"),
		BuildTime:     env("BUILD_TIME", "unknown"),
		GitCommit:     env("GIT_COMMIT", "unknown"),
		DatabaseURL:   env("DATABASE_URL", ""),
		LogFormat:     env("LOG_FORMAT", "text"),
		MetricsToken:  env("METRICS_TOKEN", ""),
		GitHubToken:   env("GITHUB_TOKEN", ""),
		AppID:         int64(envInt("GITHUB_APP_ID", 0)),
		AppPrivateKey: keyFromEnv(),
		WebhookSecret: env("WEBHOOK_SECRET", ""),
		GeminiKey:     env("GEMINI_API_KEY", ""),
		GeminiModel:   env("GEMINI_MODEL", "gemini-3.5-flash-lite"),

		Backend:        backend,
		SandboxTimeout: envDur("SANDBOX_TIMEOUT", 120*time.Second),
		SetupTimeout:   envDur("SANDBOX_SETUP_TIMEOUT", 180*time.Second),
		MemoryMB:       envInt("SANDBOX_MEMORY_MB", 512),
		CPUs:           env("SANDBOX_CPUS", "1"),
		Images: map[string]string{
			"go":     env("IMAGE_GO", "golang:1.27.1"),
			"node":   env("IMAGE_NODE", "node:20-slim"),
			"python": env("IMAGE_PYTHON", "python:3.12-slim"),
		},
		Scanners:      split(env("SCANNERS", "builtin,gitleaks,semgrep")),
		GitleaksImage: env("GITLEAKS_IMAGE", "zricethezav/gitleaks:latest"),
		GitleaksCmd:   env("GITLEAKS_CMD", ""),
		SemgrepImage:  env("SEMGREP_IMAGE", "semgrep/semgrep:latest"),
		SemgrepCmd:    env("SEMGREP_CMD", ""),
		ScannerMemory: envInt("SCANNER_MEMORY_MB", 1024),

		K8sAPIURL:       env("K8S_API_URL", ""),
		K8sToken:        env("K8S_TOKEN", ""),
		K8sNamespace:    env("K8S_NAMESPACE", "mergecheck-sandbox"),
		K8sRuntimeClass: env("K8S_RUNTIME_CLASS", ""),
		K8sStorageClass: env("K8S_STORAGE_CLASS", ""),
		K8sCloneImage:   env("K8S_CLONE_IMAGE", "alpine/git:latest"),

		Workers:      envInt("WORKERS", 2),
		MaxAttempts:  envInt("MAX_ATTEMPTS", 3),
		AllowedRepos: split(env("ALLOWED_REPOS", "")),

		AuthMode:        strings.ToLower(env("AUTH_MODE", "none")),
		OAuthClientID:   env("GITHUB_OAUTH_CLIENT_ID", ""),
		OAuthSecret:     env("GITHUB_OAUTH_CLIENT_SECRET", ""),
		SessionSecret:   env("SESSION_SECRET", ""),
		AdminLogins:     split(env("ADMIN_LOGINS", "")),
		GitHubWebURL:    strings.TrimRight(env("GITHUB_WEB_URL", "https://github.com"), "/"),
		GitHubAPIURL:    strings.TrimRight(env("GITHUB_API_URL", "https://api.github.com"), "/"),
		PublicAnalytics: envBool("PUBLIC_ANALYTICS", false),
	}
}

// keyFromEnv reads the app private key from GITHUB_APP_PRIVATE_KEY or a file.
func keyFromEnv() string {
	if k := env("GITHUB_APP_PRIVATE_KEY", ""); k != "" {
		return k
	}
	if f := env("GITHUB_APP_PRIVATE_KEY_FILE", ""); f != "" {
		if b, err := os.ReadFile(f); err == nil {
			return string(b)
		}
	}
	return ""
}

func (c Config) HasScanner(name string) bool {
	for _, s := range c.Scanners {
		if strings.EqualFold(s, name) {
			return true
		}
	}
	return false
}

func (c Config) IsAdmin(login string) bool {
	for _, a := range c.AdminLogins {
		if strings.EqualFold(a, login) {
			return true
		}
	}
	return false
}

func (c Config) listed(owner, repo string) bool {
	full := strings.ToLower(owner + "/" + repo)
	for _, a := range c.AllowedRepos {
		a = strings.ToLower(a)
		if a == full || a == strings.ToLower(owner)+"/*" {
			return true
		}
	}
	return false
}

// AllowsSubmit: with no allowlist any public repo can be reviewed (local use).
func (c Config) AllowsSubmit(owner, repo string) bool {
	return len(c.AllowedRepos) == 0 || c.listed(owner, repo)
}

// AllowsComment applies to personal-access-token mode: MergeCheck only writes
// to GitHub for repos you explicitly list. App installations imply consent instead.
func (c Config) AllowsComment(owner, repo string) bool {
	return len(c.AllowedRepos) > 0 && c.listed(owner, repo)
}

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if n, err := strconv.Atoi(env(k, "")); err == nil && n > 0 {
		return n
	}
	return def
}

func envDur(k string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(env(k, "")); err == nil && d > 0 {
		return d
	}
	return def
}

func envBool(k string, def bool) bool {
	v, err := strconv.ParseBool(strings.TrimSpace(os.Getenv(k)))
	if err != nil {
		return def
	}
	return v
}

func split(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
