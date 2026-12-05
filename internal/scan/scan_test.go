package scan

import (
	"strings"
	"testing"
)

const sample = `diff --git a/app/db.py b/app/db.py
index 111..222 100644
--- a/app/db.py
+++ b/app/db.py
@@ -10,3 +10,5 @@ def q():
 ctx = 1
-old = 2
+query = "SELECT * FROM users WHERE id=" + uid
+API_KEY = "sk_live_abcdefghijklmnop1234"
 end = 3
diff --git a/.github/workflows/ci.yml b/.github/workflows/ci.yml
--- a/.github/workflows/ci.yml
+++ b/.github/workflows/ci.yml
@@ -1,1 +1,2 @@
 name: ci
+permissions: write-all
`

func TestParseDiff(t *testing.T) {
	files, adds, dels := ParseDiff(sample)
	if len(files) != 2 || adds != 3 || dels != 1 {
		t.Fatalf("files=%d adds=%d dels=%d", len(files), adds, dels)
	}
	if got := files[0].Added[0]; got.Num != 11 {
		t.Fatalf("first added line number = %d, want 11", got.Num)
	}
}

func TestScanFindsIssuesAndRedacts(t *testing.T) {
	files, _, _ := ParseDiff(sample)
	got := Scan(files)
	rules := map[string]bool{}
	for _, f := range got {
		rules[f.Rule] = true
		if f.Rule == "hardcoded-secret" && strings.Contains(f.Snippet, "abcdefghijklmnop") {
			t.Fatalf("secret leaked in snippet: %q", f.Snippet)
		}
	}
	for _, want := range []string{"hardcoded-secret", "sql-concat", "ci-workflow-risky"} {
		if !rules[want] {
			t.Errorf("missing finding %s (got %v)", want, rules)
		}
	}
	if got[0].Severity != "high" {
		t.Errorf("high severity findings should sort first")
	}
}

func TestSyntheticSecretFixtureIsLowSeverity(t *testing.T) {
	files, _, _ := ParseDiff("+++ b/internal/pipeline/e2e_test.go\n@@ -0,0 +1 @@\n+AWS_KEY = \"AKIA" + "ABCDEFGHIJKLMNOP\"\n")
	got := Scan(files)
	if len(got) == 0 || got[0].Severity != "low" {
		t.Fatalf("synthetic fixture should be low severity: %+v", got)
	}
}

func TestRealisticSecretInTestFixtureRemainsHighSeverity(t *testing.T) {
	files, _, _ := ParseDiff("+++ b/internal/pipeline/e2e_test.go\n@@ -0,0 +1 @@\n+AWS_KEY = \"AKIA" + "J5N2XQ7BPLRTM4KD\"\n")
	got := Scan(files)
	if len(got) == 0 || got[0].Severity != "high" {
		t.Fatalf("realistic-looking test fixture must remain high severity: %+v", got)
	}
}

func TestPlaceholderIgnored(t *testing.T) {
	files, _, _ := ParseDiff("+++ b/x.py\n@@ -0,0 +1 @@\n+api_key = \"your_api_key_goes_here_123\"\n")
	if got := Scan(files); len(got) != 0 {
		t.Fatalf("placeholder flagged: %+v", got)
	}
}

func TestAnnotate(t *testing.T) {
	out := Annotate(sample, 10_000)
	if !strings.Contains(out, "=== app/db.py") || !strings.Contains(out, "   11 + query") {
		t.Fatalf("unexpected annotation:\n%s", out)
	}
}
