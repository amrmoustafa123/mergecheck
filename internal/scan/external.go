package scan

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"mergecheck/internal/store"
)

// Commands for the external scanners. Both print JSON on stdout and run
// inside the sandbox; override with GITLEAKS_CMD / SEMGREP_CMD if your
// image version uses different flags.
const (
	GitleaksCmd = `gitleaks detect --no-git --source . --report-format json --report-path /dev/stdout --redact --no-banner --exit-code 0`
	SemgrepCmd  = `semgrep scan --config p/default --json --quiet --metrics=off --disable-version-check --timeout 20 .`
)

func relPath(p string) string {
	p = strings.TrimPrefix(p, "./")
	for _, root := range []string{"/tmp/work/", "/work/"} {
		p = strings.TrimPrefix(p, root)
	}
	return p
}

// ParseGitleaks converts gitleaks JSON (an array of leaks) to findings.
func ParseGitleaks(b []byte) ([]store.Finding, error) {
	b = []byte(strings.TrimSpace(string(b)))
	if len(b) == 0 || string(b) == "null" {
		return nil, nil
	}
	var leaks []struct {
		RuleID      string `json:"RuleID"`
		Description string `json:"Description"`
		File        string `json:"File"`
		StartLine   int    `json:"StartLine"`
	}
	if err := json.Unmarshal(b, &leaks); err != nil {
		return nil, fmt.Errorf("gitleaks output: %w", err)
	}
	var out []store.Finding
	for _, l := range leaks {
		path := relPath(l.File)
		out = append(out, store.Finding{Rule: "gitleaks:" + l.RuleID, Source: "gitleaks", Severity: "high",
			File: path, Line: l.StartLine, Message: l.Description + " (value redacted)"})
	}
	return out, nil
}

// ParseSemgrep converts `semgrep --json` output to findings. ERROR maps to
// high, WARNING to medium, INFO to low.
func ParseSemgrep(b []byte) ([]store.Finding, error) {
	b = []byte(strings.TrimSpace(string(b)))
	if len(b) == 0 {
		return nil, nil
	}
	var doc struct {
		Results []struct {
			CheckID string `json:"check_id"`
			Path    string `json:"path"`
			Start   struct {
				Line int `json:"line"`
			} `json:"start"`
			Extra struct {
				Message  string `json:"message"`
				Severity string `json:"severity"`
			} `json:"extra"`
		} `json:"results"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("semgrep output: %w", err)
	}
	sev := map[string]string{"ERROR": "high", "WARNING": "medium", "INFO": "low"}
	var out []store.Finding
	for _, r := range doc.Results {
		sv := sev[strings.ToUpper(r.Extra.Severity)]
		if sv == "" {
			sv = "low"
		}
		id := r.CheckID
		if i := strings.LastIndex(id, "."); i >= 0 {
			id = id[i+1:] // registry ids are long dotted paths; keep the readable tail
		}
		msg := strings.SplitN(r.Extra.Message, "\n", 2)[0]
		if len(msg) > 200 {
			msg = msg[:200] + "…"
		}
		out = append(out, store.Finding{Rule: "semgrep:" + id, Source: "semgrep", Severity: sv,
			File: relPath(r.Path), Line: r.Start.Line, Message: msg})
	}
	return out, nil
}

// OnChangedLines keeps only findings on lines the PR added. Pre-existing
// issues are not the author's to fix, and dropping them is the biggest
// false-positive reduction for whole-repo scanners.
func OnChangedLines(fs []store.Finding, files []FileDiff) []store.Finding {
	added := map[string]bool{}
	for _, f := range files {
		for _, l := range f.Added {
			added[fmt.Sprintf("%s:%d", f.Path, l.Num)] = true
		}
	}
	var out []store.Finding
	for _, f := range fs {
		if added[fmt.Sprintf("%s:%d", f.File, f.Line)] {
			out = append(out, f)
		}
	}
	return out
}

func family(f store.Finding) string {
	r := strings.ToLower(f.Rule)
	for _, w := range []string{"secret", "key", "token", "password", "credential", "gitleaks"} {
		if strings.Contains(r, w) {
			return "secret"
		}
	}
	return r
}

// Merge combines scanners, keeping one finding per file, line and kind.
// Specialist scanners win over the built-in regexes (gitleaks > semgrep > builtin).
func Merge(lists ...[]store.Finding) []store.Finding {
	rank := map[string]int{"gitleaks": 0, "semgrep": 1, "builtin": 2, "": 3}
	var all []store.Finding
	for _, l := range lists {
		all = append(all, l...)
	}
	sort.SliceStable(all, func(i, j int) bool { return rank[all[i].Source] < rank[all[j].Source] })
	seen := map[string]bool{}
	var out []store.Finding
	for _, f := range all {
		key := fmt.Sprintf("%s:%d:%s", f.File, f.Line, family(f))
		if !seen[key] {
			seen[key] = true
			out = append(out, f)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return sevWeight[out[i].Severity] < sevWeight[out[j].Severity] })
	if len(out) > 100 {
		out = out[:100]
	}
	return out
}
