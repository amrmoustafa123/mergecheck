package config

import (
	"os"
	"time"
)

type Config struct {
	Port                 string
	Namespace            string
	KubeConfigPath       string
	GitHubWebhookSecret  string
	GitHubAppID          string
	GitHubAppPrivateKey  string
	GeminiAPIKey         string
	GeminiModel          string
	LoadTestConcurrency  int
	LoadTestDuration     time.Duration
	JobImage             string
	JobActiveDeadlineSec int64
	JobCPURequest        string
	JobCPULimit          string
	JobMemoryRequest     string
	JobMemoryLimit       string
	DashboardURL         string
}

func Load() (*Config, error) {
	return &Config{
		Port:                 getEnv("PORT", "8080"),
		Namespace:            getEnv("NAMESPACE", "default"),
		KubeConfigPath:       getEnv("KUBECONFIG", ""),
		GitHubWebhookSecret:  getEnv("GITHUB_WEBHOOK_SECRET", ""),
		GitHubAppID:          getEnv("GITHUB_APP_ID", ""),
		GitHubAppPrivateKey:  getEnv("GITHUB_APP_PRIVATE_KEY", ""),
		GeminiAPIKey:         getEnv("GEMINI_API_KEY", ""),
		GeminiModel:          getEnv("GEMINI_MODEL", "gemini-1.5-pro"),
		LoadTestConcurrency:  10,
		LoadTestDuration:     30 * time.Second,
		JobImage:             getEnv("JOB_IMAGE", "mergecheck/sandbox:latest"),
		JobActiveDeadlineSec: 60,
		JobCPURequest:        getEnv("JOB_CPU_REQUEST", "100m"),
		JobCPULimit:          getEnv("JOB_CPU_LIMIT", "500m"),
		JobMemoryRequest:     getEnv("JOB_MEMORY_REQUEST", "128Mi"),
		JobMemoryLimit:       getEnv("JOB_MEMORY_LIMIT", "512Mi"),
		DashboardURL:         getEnv("DASHBOARD_URL", "https://mergecheck.deni.ftp.sh"),
	}, nil
}

func getEnv(key, defaultVal string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return defaultVal
}
