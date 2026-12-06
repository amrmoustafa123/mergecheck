package config

import "testing"

func TestLoadUsesGo127SandboxImageByDefault(t *testing.T) {
	t.Setenv("IMAGE_GO", "")

	if got := Load().Images["go"]; got != "golang:1.27.1" {
		t.Fatalf("Go sandbox image = %q, want %q", got, "golang:1.27.1")
	}
}

func TestLoadUsesStrongerGeminiFlashModelByDefault(t *testing.T) {
	t.Setenv("GEMINI_MODEL", "")

	if got := Load().GeminiModel; got != "gemini-3.5-flash" {
		t.Fatalf("Gemini model = %q, want %q", got, "gemini-3.5-flash")
	}
}

func TestLoadReadsBuildMetadata(t *testing.T) {
	t.Setenv("BUILD_TIME", "2026-12-03T03:00:00Z")
	t.Setenv("GIT_COMMIT", "abc1234")

	cfg := Load()
	if cfg.BuildTime != "2026-12-03T03:00:00Z" || cfg.GitCommit != "abc1234" {
		t.Errorf("build metadata = (%q, %q)", cfg.BuildTime, cfg.GitCommit)
	}
}

func TestPublicAnalyticsRequiresExplicitOptIn(t *testing.T) {
	t.Setenv("PUBLIC_ANALYTICS", "")
	if cfg := Load(); cfg.PublicAnalytics {
		t.Fatal("public analytics should be disabled by default")
	}
	t.Setenv("PUBLIC_ANALYTICS", "true")
	if cfg := Load(); !cfg.PublicAnalytics {
		t.Fatal("PUBLIC_ANALYTICS=true should enable public aggregates")
	}
}
