package sandbox

import (
	"context"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDockerScriptKeepsTrailingCommentsAndExitStatus(t *testing.T) {
	script := dockerScript(t.TempDir(), "printf 'before\\n' # trailing comment\nexit 7", true)
	cmd := exec.Command("sh", "-c", script)
	output, err := cmd.CombinedOutput()
	exitErr, ok := err.(*exec.ExitError)
	if !ok || exitErr.ExitCode() != 7 || !strings.Contains(string(output), "before\n") {
		t.Fatalf("subshell output=%q err=%v", output, err)
	}
}

func TestDockerScriptQuotesWorkdir(t *testing.T) {
	root := t.TempDir()
	marker := filepath.Join(root, "injected")
	workdir := filepath.Join(root, "work'; touch injected; #")
	cmd := exec.Command("sh", "-c", dockerScript(workdir, "true", false))
	cmd.Dir = root
	_, _ = cmd.CombinedOutput()
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("workdir was interpreted as shell syntax")
	} else if !os.IsNotExist(err) {
		t.Fatalf("check injection marker: %v", err)
	}
}

func TestK8sWrapperKeepsTrailingCommentsAndExitStatus(t *testing.T) {
	script := wrapJobScript("printf 'before\\n' # trailing comment\nexit 7", true, true)
	cmd := exec.Command("sh", "-c", script)
	output, err := cmd.CombinedOutput()
	exitErr, ok := err.(*exec.ExitError)
	if !ok || exitErr.ExitCode() != 7 ||
		!strings.Contains(string(output), "__MC_OUT_BEGIN__\nbefore\n__MC_OUT_END__") ||
		!strings.Contains(string(output), "__MC_PEAK__=") {
		t.Fatalf("wrapped output=%q err=%v", output, err)
	}
}

func TestK8sExecScriptQuotesWorkdir(t *testing.T) {
	root := t.TempDir()
	marker := filepath.Join(root, "injected")
	script := k8sExecScript(root, "work'; touch injected; #", "true")
	cmd := exec.Command("sh", "-c", script)
	cmd.Dir = root
	_, _ = cmd.CombinedOutput()
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("workdir was interpreted as shell syntax")
	} else if !os.IsNotExist(err) {
		t.Fatalf("check injection marker: %v", err)
	}
}

type fakeFS map[string]string // path -> contents; "" key lists root

func TestDockerScriptQuotesWorkdir(t *testing.T) {
	root := t.TempDir()
	marker := filepath.Join(root, "injected")
	workdir := "work'; touch injected; #"
	cmd := exec.Command("sh", "-c", dockerExecScript(root, workdir, "true"))
	cmd.Dir = root
	_, _ = cmd.CombinedOutput()
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("workdir was interpreted as shell syntax")
	} else if !os.IsNotExist(err) {
		t.Fatalf("check injection marker: %v", err)
	}
}

func TestK8sExecScriptQuotesWorkdir(t *testing.T) {
	root := t.TempDir()
	marker := filepath.Join(root, "injected")
	cmd := exec.Command("sh", "-c", k8sExecScript(root, "work'; touch injected; #", "true"))
	cmd.Dir = root
	_, _ = cmd.CombinedOutput()
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("workdir was interpreted as shell syntax")
	} else if !os.IsNotExist(err) {
		t.Fatalf("check injection marker: %v", err)
	}
}

func (f fakeFS) ListDir(_ context.Context, path string) ([]string, error) {
	prefix := path
	if prefix != "" {
		prefix += "/"
	}
	var out []string
	for p := range f {
		if strings.HasPrefix(p, prefix) && !strings.Contains(strings.TrimPrefix(p, prefix), "/") {
			out = append(out, strings.TrimPrefix(p, prefix))
		}
	}
	if len(out) == 0 && path != "" {
		return nil, errors.New("not found")
	}
	return out, nil
}

func (f fakeFS) ReadFile(_ context.Context, path string) ([]byte, error) { return []byte(f[path]), nil }

func TestParseMem(t *testing.T) {
	cases := map[string]float64{"12.5MiB / 512MiB": 12.5, "1GiB / 2GiB": 1024, "512KiB / 1GiB": 0.5, "garbage": 0}
	for in, want := range cases {
		if got := parseMem(in); math.Abs(got-want) > 0.01 {
			t.Errorf("parseMem(%q)=%v want %v", in, got, want)
		}
	}
}

func TestParseCPUTime(t *testing.T) {
	got, tracked, output := parseCPUTime("test output\n__MC_CPU_US__=2500000\n")
	if !tracked || got != 2500 || output != "test output\n" {
		t.Fatalf("CPU time parse = %d, %v, %q", got, tracked, output)
	}
	if got, tracked, output = parseCPUTime("test output\n"); tracked || got != 0 || output != "test output\n" {
		t.Fatalf("missing CPU time marker = %d, %v, %q", got, tracked, output)
	}
}

func TestDetect(t *testing.T) {
	imgs := map[string]string{"go": "g", "node": "n", "python": "p"}
	ctx := context.Background()
	if p, reason := Detect(ctx, fakeFS{"README.md": ""}, "", imgs); p != nil || reason == "" {
		t.Fatalf("repo without tests should skip, got %+v", p)
	}
	placeholder := fakeFS{"package.json": `{"scripts":{"test":"echo \"Error: no test specified\" && exit 1"}}`}
	if p, _ := Detect(ctx, placeholder, "", imgs); p != nil {
		t.Fatal("default npm placeholder test script should be skipped")
	}
	node := fakeFS{"package.json": `{"scripts":{"test":"jest"}}`}
	if p, _ := Detect(ctx, node, "", imgs); p == nil || p.Language != "node" {
		t.Fatal("node project not detected")
	}
	both := fakeFS{"package.json": `{"scripts":{"test":"jest"}}`, "go.mod": "module x"}
	if p, _ := Detect(ctx, both, "", imgs); p == nil || p.Language != "go" {
		t.Fatal("go.mod should take priority")
	}
	mono := fakeFS{"services/api/requirements.txt": "flask", "services/api/app.py": ""}
	if p, _ := Detect(ctx, mono, "services/api", imgs); p == nil || p.Language != "python" || !strings.Contains(p.Setup, "-r requirements.txt") {
		t.Fatalf("workdir detection failed: %+v", p)
	}
}

func TestPrepareSkipsSymlinks(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret")
	_ = os.WriteFile(outside, []byte("x"), 0o600)
	_ = os.Symlink(outside, filepath.Join(dir, "link"))
	if err := prepare(dir); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(outside); info.Mode().Perm() != 0o600 {
		t.Fatalf("prepare followed a symlink and changed %v", info.Mode().Perm())
	}
}

func TestBaseEnv(t *testing.T) {
	env := strings.Join(baseEnv("/w", map[string]string{"NODE_ENV": "test", "HOME": "/override"}), " ")
	if !strings.Contains(env, "NODE_ENV=test") || !strings.Contains(env, "HOME=/override") || !strings.Contains(env, "GOMODCACHE=/w/.cache/gomod") {
		t.Fatal(env)
	}
}
