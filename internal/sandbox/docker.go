package sandbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type DockerConfig struct {
	Bin      string
	MemoryMB int
	CPUs     string
}

// Docker runs steps in containers on the local daemon: no capabilities,
// non-root, PID/memory/CPU limits, and no network unless the step asks.
type Docker struct{ cfg DockerConfig }

func NewDocker(cfg DockerConfig) *Docker {
	if cfg.Bin == "" {
		cfg.Bin = "docker"
	}
	return &Docker{cfg}
}

func (d *Docker) Name() string { return "docker" }

func (d *Docker) Ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, d.cfg.Bin, "version", "--format", "{{.Server.Version}}").CombinedOutput(); err != nil {
		return fmt.Errorf("docker unavailable: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

type dockerSession struct {
	d        *Docker
	tmp, dir string
}

func (d *Docker) Open(ctx context.Context, src Source) (Session, error) {
	tmp, err := os.MkdirTemp("", "mergecheck-")
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(tmp, "work")
	if err := d.clone(ctx, src, dir); err != nil {
		os.RemoveAll(tmp)
		return nil, err
	}
	return &dockerSession{d: d, tmp: tmp, dir: dir}, nil
}

func (s *dockerSession) Close() { os.RemoveAll(s.tmp) }

func (s *dockerSession) Exec(ctx context.Context, st Step) (Result, error) {
	return s.d.run(ctx, s.dir, st)
}

func (d *Docker) git(ctx context.Context, dir, token string, args ...string) error {
	base := []string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false",
		"-c", "protocol.allow=never", "-c", "protocol.https.allow=always"}
	cmd := exec.CommandContext(ctx, "git", append(base, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	if token != "" { // via env so it never shows up in argv
		cred := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
		cmd.Env = append(cmd.Env, "GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0=http.https://github.com/.extraheader", "GIT_CONFIG_VALUE_0=AUTHORIZATION: basic "+cred)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(out)))
	}
	return nil
}

// clone fetches the PR head (refs/pull/N/head) into dir, then deletes .git.
func (d *Docker) clone(ctx context.Context, src Source, dir string) error {
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	url := fmt.Sprintf("https://github.com/%s/%s.git", src.Owner, src.Repo)
	for _, args := range [][]string{
		{"init", "-q"},
		{"fetch", "-q", "--depth", "1", url, fmt.Sprintf("+refs/pull/%d/head:refs/mergecheck/pr", src.Number)},
		{"checkout", "-q", "--detach", "refs/mergecheck/pr"},
	} {
		if err := d.git(ctx, dir, src.Token, args...); err != nil {
			return err
		}
	}
	return os.RemoveAll(filepath.Join(dir, ".git"))
}

const maxRepoBytes = 300 << 20

// prepare makes the tree writable by the container user. It never follows
// symlinks (a hostile repo could point one at a host file) and enforces a size cap.
func prepare(dir string) error {
	var size int64
	return filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		if size += info.Size(); size > maxRepoBytes {
			return errors.New("repository exceeds the 300 MB sandbox limit")
		}
		mode := info.Mode().Perm() | 0o666
		if e.IsDir() || info.Mode().Perm()&0o100 != 0 {
			mode |= 0o111
		}
		return os.Chmod(p, mode)
	})
}

func (d *Docker) docker(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, d.cfg.Bin, args...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return strings.TrimSpace(out.String()), err
}

// run executes a step in a fresh container. The repo is copied in with
// `docker cp` (no bind mounts, so it also works when MergeCheck itself runs in
// a container).
func (d *Docker) run(ctx context.Context, dir string, st Step) (Result, error) {
	var res Result
	if err := prepare(dir); err != nil {
		return res, err
	}
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	name := "mergecheck-" + hex.EncodeToString(b)
	memMB := d.cfg.MemoryMB
	if st.MemoryMB > 0 {
		memMB = st.MemoryMB
	}
	mem := fmt.Sprintf("%dm", memMB)
	args := []string{"create", "--name", name, "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"--pids-limit", "256", "--memory", mem, "--memory-swap", mem, "--cpus", d.cfg.CPUs, "--user", "1000:1000",
		"--entrypoint", "sh"}
	for _, e := range baseEnv("/tmp/work", st.Env) {
		args = append(args, "-e", e)
	}
	if !st.Network {
		args = append(args, "--network", "none")
	}
	script := dockerExecScript("/tmp/work", st.Workdir, st.Script)
	if st.TrackCPU {
		before, after := cpuUsageFragments()
		script = before + "mc_exit_trap() { mc_rc=$?; " + after + " exit \"$mc_rc\"; }; trap mc_exit_trap EXIT\n" +
			"{\n" + script + "\n}; mc_rc=$?; trap - EXIT\n" + after + " exit \"$mc_rc\""
	}
	args = append(args, st.Image, "-c", script)
	if out, err := d.docker(ctx, args...); err != nil {
		return res, fmt.Errorf("docker create: %s", out)
	}
	defer func() {
		c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, _ = d.docker(c, "rm", "-f", name)
	}()
	if out, err := d.docker(ctx, "cp", dir, name+":/tmp"); err != nil {
		return res, fmt.Errorf("docker cp: %s", out)
	}

	rctx, cancel := context.WithTimeout(ctx, st.Timeout)
	defer cancel()
	done := make(chan struct{})
	peak := make(chan float64, 1)
	go func() {
		var max float64
		defer func() { peak <- max }()
		if !st.TrackMem {
			return
		}
		for {
			select {
			case <-done:
				return
			case <-time.After(400 * time.Millisecond):
			}
			c, cn := context.WithTimeout(rctx, 5*time.Second)
			out, err := d.docker(c, "stats", "--no-stream", "--format", "{{.MemUsage}}", name)
			cn()
			if err == nil {
				if v := parseMem(out); v > max {
					max = v
				}
			}
		}
	}()

	tail := &tailBuffer{max: 64 << 10}
	head := &headBuffer{max: 8 << 20}
	cmd := exec.CommandContext(rctx, d.cfg.Bin, "start", "-a", name)
	cmd.Stderr = tail
	if st.CaptureStdout {
		cmd.Stdout = head
	} else {
		cmd.Stdout = tail
	}
	started := time.Now()
	err := cmd.Run()
	res.Duration = time.Since(started)
	close(done)
	res.PeakMemMB = <-peak
	res.Output, res.Stdout = string(tail.buf), head.buf
	res.CPUTimeMS, res.CPUTracked, res.Output = parseCPUTime(res.Output)

	var ee *exec.ExitError
	switch {
	case rctx.Err() == context.DeadlineExceeded:
		res.TimedOut, res.ExitCode = true, -1
	case errors.As(err, &ee):
		res.ExitCode = ee.ExitCode()
	case err != nil:
		return res, err
	}
	if st.Persist && res.ExitCode == 0 { // bring installed dependencies back to the host copy
		if out, err := d.docker(ctx, "cp", name+":/tmp/work/.", dir); err != nil {
			return res, fmt.Errorf("docker cp out: %s", out)
		}
	}
	return res, nil
}

func dockerExecScript(root, workdir, userScript string) string {
	directory := root + "/" + strings.Trim(workdir, "/")
	return "cd " + shellQuote(directory) + " && " + userScript
}

var memRe = regexp.MustCompile(`([\d.]+)\s*([A-Za-z]+)`)

var unit = map[string]float64{"B": 1, "KiB": 1 << 10, "MiB": 1 << 20, "GiB": 1 << 30, "kB": 1e3, "MB": 1e6, "GB": 1e9}

// parseMem converts docker stats output like "12.5MiB / 512MiB" to MiB.
func parseMem(s string) float64 {
	m := memRe.FindStringSubmatch(strings.SplitN(s, "/", 2)[0])
	if m == nil {
		return 0
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0
	}
	return v * unit[m[2]] / (1 << 20)
}
