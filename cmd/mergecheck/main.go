package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"mergecheck/internal/ai"
	"mergecheck/internal/config"
	"mergecheck/internal/github"
	"mergecheck/internal/metrics"
	"mergecheck/internal/pipeline"
	"mergecheck/internal/sandbox"
	"mergecheck/internal/server"
	"mergecheck/internal/store"
)

func fatal(msg string, err error) {
	slog.Error(msg, "err", err)
	os.Exit(1)
}

func main() {
	cfg := config.Load()
	if cfg.LogFormat == "json" {
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	}
	slog.Info("MergeCheck starting", "commit", cfg.GitCommit, "built_at", cfg.BuildTime, "addr", ":"+cfg.Port)

	if cfg.AuthMode == "github" {
		if cfg.OAuthClientID == "" || cfg.OAuthSecret == "" || len(cfg.SessionSecret) < 32 || cfg.PublicURL == "" {
			fatal("AUTH_MODE=github needs GITHUB_OAUTH_CLIENT_ID, GITHUB_OAUTH_CLIENT_SECRET, PUBLIC_URL and a SESSION_SECRET of 32+ characters", os.ErrInvalid)
		}
	} else {
		slog.Warn("AUTH_MODE=none: the dashboard has no login; do not expose this instance to the internet")
	}

	var repo store.Repo
	var err error
	if cfg.DatabaseURL != "" {
		repo, err = store.OpenPG(cfg.DatabaseURL)
		slog.Info("storage: postgres")
	} else {
		repo, err = store.Open(cfg.DataDir)
		slog.Info("storage: local JSON files (single node only)", "dir", cfg.DataDir)
	}
	if err != nil {
		fatal("open store", err)
	}
	defer repo.Close()

	gh := github.New(cfg.GitHubToken)
	gh.Base = cfg.GitHubAPIURL
	var app *github.App
	if cfg.AppID != 0 && cfg.AppPrivateKey != "" {
		if app, err = github.NewApp(cfg.AppID, cfg.AppPrivateKey); err != nil {
			fatal("github app", err)
		}
		app.Base = cfg.GitHubAPIURL
		slog.Info("github: app authentication", "app_id", cfg.AppID)
	} else if cfg.GitHubToken != "" {
		slog.Info("github: personal access token (comments only on ALLOWED_REPOS)")
	} else {
		slog.Info("github: anonymous (public repos, 60 requests/hour, nothing is posted)")
	}

	var sb sandbox.Backend
	switch cfg.Backend {
	case "docker":
		d := sandbox.NewDocker(sandbox.DockerConfig{MemoryMB: cfg.MemoryMB, CPUs: cfg.CPUs})
		if err := d.Ping(context.Background()); err != nil {
			slog.Warn("sandbox: " + err.Error() + "; reviews will skip tests until Docker is reachable (or set SANDBOX=off)")
		}
		sb = d
	case "kubernetes":
		k, err := sandbox.NewK8s(sandbox.K8sConfig{APIURL: cfg.K8sAPIURL, Token: cfg.K8sToken, Namespace: cfg.K8sNamespace,
			RuntimeClass: cfg.K8sRuntimeClass, StorageClass: cfg.K8sStorageClass, CloneImage: cfg.K8sCloneImage,
			MemoryMB: cfg.MemoryMB, CPUs: cfg.CPUs})
		if err != nil {
			fatal("kubernetes backend", err)
		}
		if err := k.Ping(context.Background()); err != nil {
			slog.Warn("sandbox: " + err.Error())
		}
		sb = k
	default:
		slog.Info("sandbox disabled: static analysis and AI only")
	}
	if cfg.GeminiKey == "" {
		slog.Info("no GEMINI_API_KEY: rules-only verdicts")
	}

	reg := metrics.New()
	p := pipeline.New(cfg, repo, gh, app, sb, ai.New(cfg.GeminiKey, cfg.GeminiModel), pipeline.NewMetrics(reg, repo))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	host, _ := os.Hostname()
	p.Start(ctx, host)

	srv := &http.Server{Addr: ":" + cfg.Port, Handler: server.New(cfg, repo, p, reg),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 60 * time.Second}
	go func() {
		<-ctx.Done()
		sc, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = srv.Shutdown(sc)
	}()
	slog.Info("MergeCheck listening", "addr", srv.Addr, "workers", cfg.Workers, "backend", cfg.Backend)
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		fatal("server", err)
	}
	p.Wait() // let in-flight reviews hand themselves back to the queue
}
