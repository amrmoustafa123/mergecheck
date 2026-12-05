package sandbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type K8sConfig struct {
	APIURL       string // default: in-cluster
	Token        string // default: service account token file
	TokenFile    string
	CAFile       string
	Namespace    string // sandbox namespace, kept separate from the control plane's
	RuntimeClass string // e.g. "gvisor"; empty uses the node default runtime
	StorageClass string
	PVCSize      string
	CloneImage   string
	MemoryMB     int
	CPUs         string
	HTTP         *http.Client
}

// K8s runs each step as a Kubernetes Job against a per-review PVC. Isolation comes from
// the pod spec (gVisor runtime class, read-only root, no capabilities, no service
// account token) plus NetworkPolicies selecting on the mergecheck.dev/phase label:
// "setup" pods get internet egress, "test" pods get none (see deploy/k8s).
type K8s struct {
	cfg  K8sConfig
	http *http.Client
}

const (
	saDir   = "/var/run/secrets/kubernetes.io/serviceaccount/"
	workDir = "/work"
)

func NewK8s(cfg K8sConfig) (*K8s, error) {
	if cfg.APIURL == "" {
		host, port := os.Getenv("KUBERNETES_SERVICE_HOST"), os.Getenv("KUBERNETES_SERVICE_PORT")
		if host == "" {
			return nil, errors.New("not running in a cluster: set K8S_API_URL and K8S_TOKEN")
		}
		cfg.APIURL = "https://" + host + ":" + port
	}
	if cfg.TokenFile == "" {
		cfg.TokenFile = saDir + "token"
	}
	if cfg.CAFile == "" {
		cfg.CAFile = saDir + "ca.crt"
	}
	if cfg.Namespace == "" {
		cfg.Namespace = "mergecheck-sandbox"
	}
	if cfg.PVCSize == "" {
		cfg.PVCSize = "2Gi"
	}
	if cfg.CloneImage == "" {
		cfg.CloneImage = "alpine/git:latest"
	}
	if cfg.MemoryMB == 0 {
		cfg.MemoryMB = 512
	}
	if cfg.CPUs == "" {
		cfg.CPUs = "1"
	}
	h := cfg.HTTP
	if h == nil {
		tr := &http.Transport{}
		if ca, err := os.ReadFile(cfg.CAFile); err == nil {
			pool := x509.NewCertPool()
			pool.AppendCertsFromPEM(ca)
			tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
		}
		h = &http.Client{Transport: tr, Timeout: 60 * time.Second}
	}
	return &K8s{cfg: cfg, http: h}, nil
}

func (k *K8s) Name() string { return "kubernetes" }

func (k *K8s) token() string {
	if k.cfg.Token != "" {
		return k.cfg.Token
	}
	b, _ := os.ReadFile(k.cfg.TokenFile) // re-read: projected tokens rotate
	return strings.TrimSpace(string(b))
}

func (k *K8s) raw(ctx context.Context, method, path string, body any) ([]byte, int, error) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, k.cfg.APIURL+path, rd)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+k.token())
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := k.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode >= 300 {
		msg := string(data)
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return data, resp.StatusCode, fmt.Errorf("kubernetes %s %s: %s %s", method, path, resp.Status, msg)
	}
	return data, resp.StatusCode, nil
}

func (k *K8s) do(ctx context.Context, method, path string, body, out any) error {
	data, _, err := k.raw(ctx, method, path, body)
	if err != nil {
		return err
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

func (k *K8s) Ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return k.do(ctx, "GET", "/api/v1/namespaces/"+k.cfg.Namespace+"/persistentvolumeclaims?limit=1", nil, nil)
}

type k8sSession struct {
	k      *K8s
	id     string
	n      int
	secret bool
}

func (k *K8s) Open(ctx context.Context, src Source) (Session, error) {
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	s := &k8sSession{k: k, id: hex.EncodeToString(b)}
	ns := k.cfg.Namespace
	labels := s.labels("")
	pvc := map[string]any{"apiVersion": "v1", "kind": "PersistentVolumeClaim",
		"metadata": map[string]any{"name": "mc-" + s.id, "labels": labels},
		"spec": map[string]any{"accessModes": []string{"ReadWriteOnce"},
			"resources": map[string]any{"requests": map[string]string{"storage": k.cfg.PVCSize}}}}
	if k.cfg.StorageClass != "" {
		pvc["spec"].(map[string]any)["storageClassName"] = k.cfg.StorageClass
	}
	if err := k.do(ctx, "POST", "/api/v1/namespaces/"+ns+"/persistentvolumeclaims", pvc, nil); err != nil {
		return nil, err
	}
	env := map[string]string{"HOME": "/tmp"}
	var secretEnv map[string]string
	if src.Token != "" {
		cred := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + src.Token))
		sec := map[string]any{"apiVersion": "v1", "kind": "Secret", "type": "Opaque",
			"metadata":   map[string]any{"name": "mc-" + s.id, "labels": labels},
			"stringData": map[string]string{"git-auth": cred}}
		if err := k.do(ctx, "POST", "/api/v1/namespaces/"+ns+"/secrets", sec, nil); err != nil {
			s.Close()
			return nil, err
		}
		s.secret = true
		secretEnv = map[string]string{"MC_GIT_AUTH": "git-auth"}
	}
	auth := ""
	if src.Token != "" {
		auth = `-c "http.https://github.com/.extraheader=AUTHORIZATION: basic $MC_GIT_AUTH" `
	}
	script := fmt.Sprintf("set -e; cd %s && git init -q . && git -c core.hooksPath=/dev/null %sfetch -q --depth 1 https://github.com/%s/%s.git +refs/pull/%d/head:refs/mc/pr && git checkout -q --detach refs/mc/pr && rm -rf .git && chmod -R a+rwX %s",
		workDir, auth, src.Owner, src.Repo, src.Number, workDir)
	res, err := s.job(ctx, jobSpec{image: k.cfg.CloneImage, script: script, env: env, secretEnv: secretEnv,
		network: true, timeout: 120 * time.Second, memoryMB: 256})
	if err != nil || res.ExitCode != 0 {
		s.Close()
		if err == nil {
			err = fmt.Errorf("clone failed: %s", strings.TrimSpace(res.Output))
		}
		return nil, err
	}
	return s, nil
}

func (s *k8sSession) labels(phase string) map[string]string {
	l := map[string]string{"app": "mergecheck-sandbox", "mergecheck.dev/session": s.id}
	if phase != "" {
		l["mergecheck.dev/phase"] = phase
	}
	return l
}

func (s *k8sSession) Exec(ctx context.Context, st Step) (Result, error) {
	script := k8sExecScript(workDir, st.Workdir, st.Script)
	return s.job(ctx, jobSpec{image: st.Image, script: script, env: mapOf(baseEnv(workDir, st.Env)),
		network: st.Network, timeout: st.Timeout, memoryMB: st.MemoryMB, capture: st.CaptureStdout, trackCPU: st.TrackCPU, wrap: true})
}

func k8sExecScript(root, workdir, userScript string) string {
	directory := root + "/" + strings.Trim(workdir, "/")
	return "cd " + shellQuote(directory) + " && ( " + userScript + " )"
}

func mapOf(kv []string) map[string]string {
	m := map[string]string{}
	for _, e := range kv {
		k, v, _ := strings.Cut(e, "=")
		m[k] = v
	}
	return m
}

type jobSpec struct {
	image, script string
	env           map[string]string
	secretEnv     map[string]string // env name -> key in the session secret
	network       bool
	timeout       time.Duration
	memoryMB      int
	capture       bool // keep stdout separate from stderr
	trackCPU      bool
	wrap          bool // append peak-memory and stdout markers
}

var (
	peakRe = regexp.MustCompile(`(?m)^__MC_PEAK__=(\d+)\r?\n?`)
	outRe  = regexp.MustCompile(`(?s)__MC_OUT_BEGIN__\n(.*?)\n?__MC_OUT_END__\n?`)
)

func (s *k8sSession) job(ctx context.Context, js jobSpec) (Result, error) {
	k := s.k
	s.n++
	name := fmt.Sprintf("mc-%s-%d", s.id, s.n)
	phase := "test"
	if js.network {
		phase = "setup"
	}
	script := js.script
	if js.wrap {
		peak := `echo "__MC_PEAK__=$(cat /sys/fs/cgroup/memory.peak 2>/dev/null || cat /sys/fs/cgroup/memory/memory.max_usage_in_bytes 2>/dev/null || echo 0)" >&2`
		cpuBefore, cpuAfter := "", ""
		if js.trackCPU {
			cpuBefore, cpuAfter = cpuUsageFragments()
		}
		if js.capture {
			script = cpuBefore + "mc_exit_trap() { rc=$?; " + cpuAfter + " exit \"$rc\"; }; trap mc_exit_trap EXIT\n" +
				"{\n" + script + "\n} >/tmp/mc.out 2>/tmp/mc.err; rc=$?; trap - EXIT\n" + cpuAfter + "; echo __MC_OUT_BEGIN__; cat /tmp/mc.out; echo __MC_OUT_END__; tail -c 20000 /tmp/mc.err >&2"
		} else {
			script = cpuBefore + "mc_exit_trap() { rc=$?; " + cpuAfter + " exit \"$rc\"; }; trap mc_exit_trap EXIT\n" +
				"{\n" + script + "\n} 2>&1; rc=$?; trap - EXIT\n" + cpuAfter
		}
		script += "; " + peak
		if js.trackCPU {
			script += "; " + cpuAfter
		}
		script += " exit $rc"
	}
	mem := js.memoryMB
	if mem == 0 {
		mem = k.cfg.MemoryMB
	}
	var env []map[string]any
	for key, v := range js.env {
		env = append(env, map[string]any{"name": key, "value": v})
	}
	for key, secKey := range js.secretEnv {
		env = append(env, map[string]any{"name": key, "valueFrom": map[string]any{
			"secretKeyRef": map[string]string{"name": "mc-" + s.id, "key": secKey}}})
	}
	podSpec := map[string]any{
		"restartPolicy": "Never", "automountServiceAccountToken": false, "enableServiceLinks": false,
		"securityContext": map[string]any{"runAsNonRoot": true, "runAsUser": 1000, "runAsGroup": 1000, "fsGroup": 1000,
			"seccompProfile": map[string]string{"type": "RuntimeDefault"}},
		"containers": []map[string]any{{
			"name": "step", "image": js.image, "command": []string{"sh", "-c", script}, "env": env,
			"securityContext": map[string]any{"allowPrivilegeEscalation": false, "readOnlyRootFilesystem": true,
				"capabilities": map[string][]string{"drop": {"ALL"}}},
			"resources": map[string]any{
				"limits":   map[string]string{"memory": strconv.Itoa(mem) + "Mi", "cpu": k.cfg.CPUs, "ephemeral-storage": "1Gi"},
				"requests": map[string]string{"memory": "128Mi", "cpu": "100m"}},
			"volumeMounts": []map[string]string{{"name": "work", "mountPath": workDir}, {"name": "tmp", "mountPath": "/tmp"}},
		}},
		"volumes": []map[string]any{
			{"name": "work", "persistentVolumeClaim": map[string]string{"claimName": "mc-" + s.id}},
			{"name": "tmp", "emptyDir": map[string]string{"sizeLimit": "256Mi"}}},
	}
	if k.cfg.RuntimeClass != "" {
		podSpec["runtimeClassName"] = k.cfg.RuntimeClass
	}
	labels := s.labels(phase)
	job := map[string]any{"apiVersion": "batch/v1", "kind": "Job",
		"metadata": map[string]any{"name": name, "labels": labels},
		"spec": map[string]any{"backoffLimit": 0, "activeDeadlineSeconds": int(js.timeout.Seconds()),
			"ttlSecondsAfterFinished": 300,
			"template":                map[string]any{"metadata": map[string]any{"labels": labels}, "spec": podSpec}}}
	ns := k.cfg.Namespace
	if err := k.do(ctx, "POST", "/apis/batch/v1/namespaces/"+ns+"/jobs", job, nil); err != nil {
		return Result{}, err
	}

	started := time.Now()
	deadline := time.Now().Add(js.timeout + 90*time.Second) // scheduling + image pull headroom
	var res Result
	for {
		var st struct {
			Status struct {
				Succeeded, Failed int
				Conditions        []struct{ Type, Reason string }
			} `json:"status"`
		}
		if err := k.do(ctx, "GET", "/apis/batch/v1/namespaces/"+ns+"/jobs/"+name, nil, &st); err != nil {
			return res, err
		}
		if st.Status.Succeeded > 0 || st.Status.Failed > 0 {
			for _, c := range st.Status.Conditions {
				if c.Reason == "DeadlineExceeded" {
					res.TimedOut = true
				}
			}
			break
		}
		if time.Now().After(deadline) {
			res.TimedOut = true
			break
		}
		select {
		case <-ctx.Done():
			return res, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	res.Duration = time.Since(started)

	var pods struct {
		Items []struct {
			Metadata struct{ Name string } `json:"metadata"`
			Status   struct {
				ContainerStatuses []struct {
					State struct {
						Terminated *struct {
							ExitCode int `json:"exitCode"`
						} `json:"terminated"`
					} `json:"state"`
				} `json:"containerStatuses"`
			} `json:"status"`
		} `json:"items"`
	}
	sel := url.QueryEscape("job-name=" + name)
	if err := k.do(ctx, "GET", "/api/v1/namespaces/"+ns+"/pods?labelSelector="+sel, nil, &pods); err != nil {
		return res, err
	}
	if len(pods.Items) == 0 {
		return res, errors.New("job finished but its pod is gone")
	}
	pod := pods.Items[0]
	if res.TimedOut {
		res.ExitCode = -1
	} else if cs := pod.Status.ContainerStatuses; len(cs) > 0 && cs[0].State.Terminated != nil {
		res.ExitCode = cs[0].State.Terminated.ExitCode
	} else {
		return res, errors.New("pod ended without an exit status (evicted or unschedulable)")
	}
	logs, _, err := k.raw(ctx, "GET", "/api/v1/namespaces/"+ns+"/pods/"+pod.Metadata.Name+"/log", nil)
	if err != nil {
		return res, err
	}
	text := string(logs)
	res.CPUTimeMS, res.CPUTracked, text = parseCPUTime(text)
	if m := peakRe.FindStringSubmatch(text); m != nil {
		bytesPeak, _ := strconv.ParseFloat(m[1], 64)
		res.PeakMemMB = bytesPeak / (1 << 20)
		text = peakRe.ReplaceAllString(text, "")
	}
	if m := outRe.FindStringSubmatch(text); m != nil {
		res.Stdout = []byte(m[1])
		text = outRe.ReplaceAllString(text, "")
	}
	if len(text) > 64<<10 {
		text = text[len(text)-(64<<10):]
	}
	res.Output = text
	return res, nil
}

// Close deletes everything the session created: Jobs (and their pods), the PVC and the secret.
func (s *k8sSession) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ns := s.k.cfg.Namespace
	sel := url.QueryEscape("mergecheck.dev/session=" + s.id)
	opts := map[string]string{"propagationPolicy": "Background"}
	_ = s.k.do(ctx, "DELETE", "/apis/batch/v1/namespaces/"+ns+"/jobs?labelSelector="+sel, opts, nil)
	_ = s.k.do(ctx, "DELETE", "/api/v1/namespaces/"+ns+"/persistentvolumeclaims/mc-"+s.id, nil, nil)
	if s.secret {
		_ = s.k.do(ctx, "DELETE", "/api/v1/namespaces/"+ns+"/secrets/mc-"+s.id, nil, nil)
	}
}
