package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeKube simulates just enough of the Kubernetes API to exercise the runner.
type fakeKube struct {
	mu      sync.Mutex
	created map[string]map[string]any // path kind -> last body
	jobs    []map[string]any
	deleted []string
	exit    int
	logs    string
	timeout bool
}

func (f *fakeKube) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer tok" {
		http.Error(w, "unauthorized", 401)
		return
	}
	body, _ := io.ReadAll(r.Body)
	p := r.URL.Path
	switch {
	case r.Method == "POST":
		var m map[string]any
		json.Unmarshal(body, &m)
		kind := m["kind"].(string)
		f.created[kind] = m
		if kind == "Job" {
			f.jobs = append(f.jobs, m)
		}
		w.Write([]byte(`{}`))
	case r.Method == "GET" && strings.Contains(p, "/jobs/"):
		cond := `[]`
		fail := 0
		if f.timeout {
			cond, fail = `[{"type":"Failed","reason":"DeadlineExceeded"}]`, 1
		} else if f.exit != 0 {
			fail = 1
		}
		ok := 0
		if fail == 0 {
			ok = 1
		}
		fmt.Fprintf(w, `{"status":{"succeeded":%d,"failed":%d,"conditions":%s}}`, ok, fail, cond)
	case r.Method == "GET" && strings.HasSuffix(p, "/pods"):
		fmt.Fprintf(w, `{"items":[{"metadata":{"name":"pod-1"},"status":{"containerStatuses":[{"state":{"terminated":{"exitCode":%d}}}]}}]}`, f.exit)
	case r.Method == "GET" && strings.HasSuffix(p, "/log"):
		w.Write([]byte(f.logs))
	case r.Method == "DELETE":
		f.deleted = append(f.deleted, p)
		w.Write([]byte(`{}`))
	default:
		http.NotFound(w, r)
	}
}

func newFake(t *testing.T, f *fakeKube, runtime string) *K8s {
	f.created = map[string]map[string]any{}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	k, err := NewK8s(K8sConfig{APIURL: srv.URL, Token: "tok", Namespace: "sbx", RuntimeClass: runtime, HTTP: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func dig(m map[string]any, path ...string) any {
	var cur any = m
	for _, p := range path {
		switch c := cur.(type) {
		case map[string]any:
			cur = c[p]
		case []any:
			var i int
			fmt.Sscan(p, &i)
			cur = c[i]
		}
	}
	return cur
}

func TestK8sSessionAndJobHardening(t *testing.T) {
	f := &fakeKube{logs: "all good\n__MC_PEAK__=104857600\n__MC_CPU_US__=2500000\n"}
	k := newFake(t, f, "gvisor")
	ctx := context.Background()
	sess, err := k.Open(ctx, Source{Owner: "o", Repo: "r", Number: 3, Token: "ghs_x"})
	if err != nil {
		t.Fatal(err)
	}
	if f.created["PersistentVolumeClaim"] == nil || f.created["Secret"] == nil {
		t.Fatal("session should create a PVC and a secret for the git token")
	}
	if dig(f.jobs[0], "metadata", "labels", "mergecheck.dev/phase") != "setup" {
		t.Fatal("clone job must be in the setup phase (internet egress)")
	}
	res, err := sess.Exec(ctx, Step{Image: "golang:1.27.1", Script: "go test ./... # trailing comment\nexit 7", Workdir: "svc", Timeout: 60 * time.Second, TrackMem: true, TrackCPU: true, CaptureStdout: true})
	if err != nil || res.ExitCode != 0 || res.TimedOut {
		t.Fatalf("exec: %+v %v", res, err)
	}
	if res.PeakMemMB != 100 || strings.Contains(res.Output, "__MC_PEAK__") {
		t.Fatalf("peak memory should be parsed and stripped: %+v", res)
	}
	if !res.CPUTracked || res.CPUTimeMS != 2500 || strings.Contains(res.Output, "__MC_CPU_US__") {
		t.Fatalf("CPU time should be parsed and stripped: %+v", res)
	}
	job := f.jobs[len(f.jobs)-1]
	command := fmt.Sprint(dig(job, "spec", "template", "spec", "containers", "0", "command", "2"))
	if !strings.Contains(command, "go test ./... # trailing comment\nexit 7\n)") ||
		!strings.Contains(command, "rc=$?") || !strings.Contains(command, "echo __MC_OUT_BEGIN__") {
		t.Errorf("job wrapper must isolate user script and preserve post-exit metrics: %s", command)
	}
	checks := map[string]any{
		"metadata/labels/mergecheck.dev/phase":                                     "test",
		"spec/template/spec/runtimeClassName":                                      "gvisor",
		"spec/template/spec/automountServiceAccountToken":                          false,
		"spec/template/spec/securityContext/runAsNonRoot":                          true,
		"spec/template/spec/containers/0/securityContext/readOnlyRootFilesystem":   true,
		"spec/template/spec/containers/0/securityContext/allowPrivilegeEscalation": false,
		"spec/backoffLimit": float64(0), "spec/activeDeadlineSeconds": float64(60),
	}
	for path, want := range checks {
		if got := dig(job, strings.Split(path, "/")...); path != "metadata/labels/mergecheck.dev/phase" && got != want {
			t.Errorf("%s = %v, want %v", path, got, want)
		}
	}
	// label keys contain a slash, so check it directly
	if labels := dig(job, "metadata", "labels").(map[string]any); labels["mergecheck.dev/phase"] != "test" {
		t.Errorf("test-phase job must carry phase=test, got %v", labels)
	}
	if drop := dig(job, "spec", "template", "spec", "containers", "0", "securityContext", "capabilities", "drop").([]any); drop[0] != "ALL" {
		t.Error("capabilities must be dropped")
	}
	if wd := fmt.Sprint(dig(job, "spec", "template", "spec", "containers", "0", "command", "2")); !strings.Contains(wd, "cd '/work/svc'") {
		t.Errorf("workdir not applied: %s", wd)
	}
	sess.Close()
	joined := strings.Join(f.deleted, " ")
	for _, want := range []string{"/jobs", "/persistentvolumeclaims/mc-", "/secrets/mc-"} {
		if !strings.Contains(joined, want) {
			t.Errorf("Close should delete %s, deleted: %s", want, joined)
		}
	}
}

func TestK8sFailureStdoutAndTimeout(t *testing.T) {
	f := &fakeKube{}
	k := newFake(t, f, "")
	sess, err := k.Open(context.Background(), Source{Owner: "o", Repo: "r", Number: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	f.mu.Lock()
	f.exit, f.logs = 3, "__MC_OUT_BEGIN__\n{\"results\":[]}\n__MC_OUT_END__\nboom\n__MC_PEAK__=0\n"
	f.mu.Unlock()
	res, err := sess.Exec(context.Background(), Step{Image: "x", Script: "run", Timeout: 30 * time.Second, CaptureStdout: true})
	if err != nil || res.ExitCode != 3 || string(res.Stdout) != `{"results":[]}` || !strings.Contains(res.Output, "boom") {
		t.Fatalf("%+v %v", res, err)
	}
	f.mu.Lock()
	f.timeout = true
	f.mu.Unlock()
	res, _ = sess.Exec(context.Background(), Step{Image: "x", Script: "sleep 999", Timeout: 5 * time.Second})
	if !res.TimedOut || res.ExitCode != -1 {
		t.Fatalf("deadline exceeded should report a timeout: %+v", res)
	}
}

// TestK8sWrapperScriptsInRealShell runs the exact shell the Job would execute,
// to check exit-code passthrough and the stdout/peak markers the parser relies on.
func TestK8sWrapperScriptsInRealShell(t *testing.T) {
	if err := os.MkdirAll("/work/svc", 0o755); err != nil {
		t.Skip("cannot create /work (needs root); skipping")
	}
	defer os.RemoveAll("/work")
	f := &fakeKube{}
	k := newFake(t, f, "")
	sess, err := k.Open(context.Background(), Source{Owner: "o", Repo: "r", Number: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	run := func(st Step) (string, string, int) {
		st.Timeout = 10 * time.Second
		if _, err := sess.Exec(context.Background(), st); err != nil {
			t.Fatal(err)
		}
		f.mu.Lock()
		job := f.jobs[len(f.jobs)-1]
		f.mu.Unlock()
		script := fmt.Sprint(dig(job, "spec", "template", "spec", "containers", "0", "command", "2"))
		cmd := exec.Command("sh", "-c", script)
		var so, se bytes.Buffer
		cmd.Stdout, cmd.Stderr = &so, &se
		code := 0
		if err := cmd.Run(); err != nil {
			code = err.(*exec.ExitError).ExitCode()
		}
		return so.String(), se.String(), code
	}

	so, se, code := run(Step{Image: "x", Workdir: "svc", Script: "echo out-line; echo err-line >&2; exit 3"})
	if code != 3 || !strings.Contains(so+se, "out-line") || !strings.Contains(so+se, "err-line") || !strings.Contains(so+se, "__MC_PEAK__=") {
		t.Fatalf("plain step: code=%d stdout=%q stderr=%q", code, so, se)
	}
	so, se, code = run(Step{Image: "x", Workdir: "svc", Script: `echo '{"results":[]}'; echo noise >&2; exit 0`, CaptureStdout: true})
	if code != 0 || !strings.Contains(so, "__MC_OUT_BEGIN__\n{\"results\":[]}\n__MC_OUT_END__") || strings.Contains(so, "noise") || !strings.Contains(se, "noise") {
		t.Fatalf("captured step: code=%d stdout=%q stderr=%q", code, so, se)
	}
	if _, _, code := run(Step{Image: "x", Workdir: "svc", Script: "exit 7", CaptureStdout: true}); code != 7 {
		t.Fatalf("exit code must pass through the capture wrapper, got %d", code)
	}
}
