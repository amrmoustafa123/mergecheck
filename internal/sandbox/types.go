// Package sandbox runs untrusted pull-request code. A Backend (Docker or
// Kubernetes) opens a Session holding a checkout of the PR; each Step runs
// in a fresh locked-down container or Job against that checkout.
package sandbox

import (
	"context"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Source identifies the PR head to check out.
type Source struct {
	Owner, Repo string
	Number      int
	Token       string // optional: installation token for private repos
}

// Step is one command run in an isolated container.
type Step struct {
	Name          string
	Image         string
	Script        string // run with `sh -c` from Workdir
	Workdir       string // relative to the repo root
	Env           map[string]string
	Network       bool // dependency installs and rule downloads only; tests never get it
	Persist       bool // keep filesystem changes (installed dependencies) for later steps
	TrackMem      bool
	TrackCPU      bool
	CaptureStdout bool // return stdout separately (scanner JSON)
	MemoryMB      int  // 0 = backend default
	Timeout       time.Duration
}

type Result struct {
	ExitCode   int
	TimedOut   bool
	Duration   time.Duration
	PeakMemMB  float64
	CPUTimeMS  int64
	CPUTracked bool
	Output     string // tail of the combined console output
	Stdout     []byte // only when Step.CaptureStdout
}

var cpuTimeMarker = regexp.MustCompile(`(?m)^__MC_CPU_US__=(\d+)\r?\n?`)

func cpuUsageFragments() (string, string) {
	before := `mc_cpu_usage() {
  if [ -r /sys/fs/cgroup/cpu.stat ]; then
    while read -r key value; do
      if [ "$key" = "usage_usec" ]; then printf '%s\n' "$value"; return; fi
    done < /sys/fs/cgroup/cpu.stat
  fi
  for path in /sys/fs/cgroup/cpuacct/cpuacct.usage /sys/fs/cgroup/cpu,cpuacct/cpuacct.usage; do
    if [ -r "$path" ]; then read -r ns < "$path"; printf '%s\n' "$((ns / 1000))"; return; fi
  done
}; mc_cpu_start=$(mc_cpu_usage); `
	after := `mc_cpu_end=$(mc_cpu_usage); if [ -n "$mc_cpu_start" ] && [ -n "$mc_cpu_end" ] && [ "$mc_cpu_end" -ge "$mc_cpu_start" ] 2>/dev/null; then printf '__MC_CPU_US__=%s\n' "$((mc_cpu_end - mc_cpu_start))" >&2; fi;`
	return before, after
}

func parseCPUTime(output string) (int64, bool, string) {
	match := cpuTimeMarker.FindStringSubmatch(output)
	if match == nil {
		return 0, false, output
	}
	microseconds, err := strconv.ParseInt(match[1], 10, 64)
	if err != nil {
		return 0, false, cpuTimeMarker.ReplaceAllString(output, "")
	}
	return microseconds / 1000, true, cpuTimeMarker.ReplaceAllString(output, "")
}

func shellSubshell(script string) string {
	return "(\n" + script + "\n)"
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

type Session interface {
	Exec(ctx context.Context, st Step) (Result, error)
	Close()
}

type Backend interface {
	Name() string
	Ping(ctx context.Context) error
	Open(ctx context.Context, src Source) (Session, error)
}

// baseEnv points every cache and home directory inside the checkout so
// installed dependencies survive between steps even with a read-only root filesystem.
func baseEnv(root string, extra map[string]string) []string {
	env := map[string]string{
		"HOME": root + "/.home", "CI": "true", "XDG_CACHE_HOME": root + "/.cache",
		"GOMODCACHE": root + "/.cache/gomod", "GOCACHE": root + "/.cache/gobuild",
		"npm_config_cache": root + "/.cache/npm", "PIP_CACHE_DIR": root + "/.cache/pip",
		"PIP_DISABLE_PIP_VERSION_CHECK": "1",
	}
	for k, v := range extra {
		env[k] = v
	}
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

// tailBuffer keeps only the last max bytes written to it.
type tailBuffer struct {
	buf []byte
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = t.buf[len(t.buf)-t.max:]
	}
	return len(p), nil
}

// headBuffer keeps the first max bytes and silently drops the rest.
type headBuffer struct {
	buf []byte
	max int
}

func (h *headBuffer) Write(p []byte) (int, error) {
	if room := h.max - len(h.buf); room > 0 {
		if len(p) > room {
			h.buf = append(h.buf, p[:room]...)
		} else {
			h.buf = append(h.buf, p...)
		}
	}
	return len(p), nil
}
