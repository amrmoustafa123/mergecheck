// Package scan parses unified diffs and runs static checks on the added lines.
package scan

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mergecheck/internal/store"
)

type AddedLine struct {
	Num  int
	Text string
}

type FileDiff struct {
	Path  string
	Added []AddedLine
}

type event struct {
	Kind byte // 'F' file, 'H' hunk header, '+', '-', ' '
	Path string
	Line int
	Text string
}

var hunkRe = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,\d+)? @@`)

// walk streams a unified diff as events, tracking new-file line numbers.
func walk(diff string, fn func(event)) {
	inHunk := false
	line := 0
	for _, l := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "diff --git "):
			inHunk = false
		case strings.HasPrefix(l, "@@"):
			if m := hunkRe.FindStringSubmatch(l); m != nil {
				line, _ = strconv.Atoi(m[1])
				inHunk = true
				fn(event{Kind: 'H', Text: l})
			}
		case !inHunk && strings.HasPrefix(l, "+++ "):
			p := strings.SplitN(strings.TrimPrefix(l, "+++ "), "\t", 2)[0]
			p = strings.Trim(p, "\"")
			if p == "/dev/null" {
				continue
			}
			fn(event{Kind: 'F', Path: strings.TrimPrefix(p, "b/")})
		case !inHunk:
			// headers (index, ---, mode lines) carry nothing we need
		case strings.HasPrefix(l, "+"):
			fn(event{Kind: '+', Line: line, Text: l[1:]})
			line++
		case strings.HasPrefix(l, "-"):
			fn(event{Kind: '-', Text: l[1:]})
		case strings.HasPrefix(l, " "):
			fn(event{Kind: ' ', Line: line, Text: l[1:]})
			line++
		}
	}
}

// ParseDiff returns the added lines per file plus total additions and deletions.
func ParseDiff(diff string) (files []FileDiff, adds, dels int) {
	cur := -1
	walk(diff, func(e event) {
		switch e.Kind {
		case 'F':
			files = append(files, FileDiff{Path: e.Path})
			cur = len(files) - 1
		case '+':
			adds++
			if cur >= 0 {
				files[cur].Added = append(files[cur].Added, AddedLine{e.Line, e.Text})
			}
		case '-':
			dels++
		}
	})
	return
}

// Annotate renders the diff with new-file line numbers so a reviewer (human or
// model) can point at exact lines. Output is cut off at maxBytes.
func Annotate(diff string, maxBytes int) string {
	var b strings.Builder
	truncated := false
	walk(diff, func(e event) {
		if truncated {
			return
		}
		if b.Len() > maxBytes {
			truncated = true
			b.WriteString("\n[diff truncated]\n")
			return
		}
		switch e.Kind {
		case 'F':
			fmt.Fprintf(&b, "\n=== %s\n", e.Path)
		case 'H':
			b.WriteString(e.Text + "\n")
		case '+':
			fmt.Fprintf(&b, "%5d + %s\n", e.Line, e.Text)
		case ' ':
			fmt.Fprintf(&b, "%5d   %s\n", e.Line, e.Text)
		case '-':
			fmt.Fprintf(&b, "      - %s\n", e.Text)
		}
	})
	return b.String()
}

type rule struct {
	id, sev, msg string
	re           *regexp.Regexp
	secret       bool           // redact matches in the snippet
	codeOnly     bool           // only code files, and never comment lines
	pathRe       *regexp.Regexp // only files whose path matches
	skip         func(string) bool
}

var codeExts = []string{".go", ".js", ".jsx", ".ts", ".tsx", ".py", ".rb", ".php", ".java", ".kt", ".sh", ".cs", ".rs"}

func placeholder(s string) bool {
	l := strings.ToLower(s)
	for _, w := range []string{"example", "your", "xxxx", "changeme", "placeholder", "<", "${", "{{", "dummy", "test"} {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}

var rules = []rule{
	{id: "aws-access-key", sev: "high", msg: "AWS access key committed to source", secret: true,
		re: regexp.MustCompile(`\b(AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{id: "private-key", sev: "high", msg: "Private key committed to source", secret: true,
		re: regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)},
	{id: "github-token", sev: "high", msg: "GitHub token committed to source", secret: true,
		re: regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36,}\b`)},
	{id: "hardcoded-secret", sev: "high", msg: "Hardcoded credential assigned to a string literal", secret: true, skip: placeholder,
		re: regexp.MustCompile(`(?i)\b[a-z0-9_.-]*(api[_-]?key|secret|passw(or)?d|token)[a-z0-9_]*\s*[:=]\s*["'][^"'\s]{12,}["']`)},
	{id: "env-secret", sev: "high", msg: "Secret value in a .env file", secret: true, skip: placeholder,
		pathRe: regexp.MustCompile(`(^|/)\.env(\.|$)`),
		re:     regexp.MustCompile(`(?i)^\s*(export\s+)?[A-Z0-9_]*(secret|passw(or)?d|token|api_?key|private_?key)[A-Z0-9_]*\s*=\s*[^\s"'#]{16,}\s*$`)},
	{id: "eval-call", sev: "medium", msg: "eval() runs dynamic code; avoid or sanitize input", codeOnly: true,
		re: regexp.MustCompile(`\beval\s*\(`)},
	{id: "shell-exec", sev: "medium", msg: "Shell execution; check that no user input reaches the command", codeOnly: true,
		re: regexp.MustCompile(`shell\s*=\s*True|\bos\.system\s*\(|child_process\.exec(Sync)?\s*\(|\bexecSync\s*\(|exec\.Command\(\s*"(sh|bash)"`)},
	{id: "sql-concat", sev: "medium", msg: "SQL built by string concatenation; use parameterized queries", codeOnly: true,
		re: regexp.MustCompile(`(?i)(\b(select|insert into|update|delete from)\b[^\n]*["']\s*(\+\s*[A-Za-z_]|%\s*[\w(])|\bSprintf\(\s*"[^"]*\b(select|insert into|update|delete from)\b[^"]*%[sv]|\bf["'][^"'\n]*\b(select|insert into|update|delete from)\b[^"'\n]*\{)`)},
	{id: "ci-workflow-risky", sev: "medium", msg: "Risky CI workflow change (broad permissions, pull_request_target, piped installer or event data in a script)",
		pathRe: regexp.MustCompile(`^\.github/workflows/`),
		re:     regexp.MustCompile(`(?i)permissions:\s*write-all|\bpull_request_target\b|curl[^|\n]*\|\s*(ba)?sh|\$\{\{\s*github\.event\.[a-z_.]*(title|body|message|head_ref|ref)`)},
	{id: "insecure-tls", sev: "medium", msg: "TLS certificate verification disabled", codeOnly: true,
		re: regexp.MustCompile(`InsecureSkipVerify\s*:\s*true|verify\s*=\s*False|rejectUnauthorized\s*:\s*false`)},
}

func isCode(path string) bool {
	p := strings.ToLower(path)
	for _, e := range codeExts {
		if strings.HasSuffix(p, e) {
			return true
		}
	}
	return false
}

func isSyntheticFixture(path string) bool {
	p := strings.ToLower(strings.ReplaceAll(path, "\\", "/"))
	return strings.HasSuffix(p, "_test.go") || strings.HasSuffix(p, "_test.js") || strings.HasSuffix(p, "_test.ts") ||
		strings.Contains(p, "/testdata/") || strings.Contains(p, "/fixtures/")
}

var credentialPattern = regexp.MustCompile(`(?i)\b(?:AKIA|ASIA)[A-Z0-9]{16}\b|\bgh[pousr]_[A-Za-z0-9]{36,}\b`)

func isSyntheticFixtureSecret(path, line string) bool {
	if !isSyntheticFixture(path) {
		return false
	}
	for _, value := range credentialPattern.FindAllString(line, -1) {
		upper := strings.ToUpper(value)
		for _, marker := range []string{"EXAMPLE", "PLACEHOLDER", "DUMMY", "FAKE", "TEST", "CHANGEME"} {
			if strings.Contains(upper, marker) {
				return true
			}
		}
		payload := upper
		if strings.HasPrefix(payload, "AKIA") || strings.HasPrefix(payload, "ASIA") {
			payload = payload[4:]
		} else if i := strings.IndexByte(payload, '_'); i >= 0 {
			payload = payload[i+1:]
		}
		if hasObviousSequence(payload) {
			return true
		}
	}
	return false
}

func hasObviousSequence(s string) bool {
	const sequenceLength = 8
	for i := 0; i+sequenceLength <= len(s); i++ {
		ascending, descending, repeated := true, true, true
		for j := 1; j < sequenceLength; j++ {
			ascending = ascending && s[i+j] == s[i]+byte(j)
			descending = descending && s[i+j] == s[i]-byte(j)
			repeated = repeated && s[i+j] == s[i]
		}
		if ascending || descending || repeated {
			return true
		}
	}
	return false
}

// DeclassifySyntheticSecrets downgrades only obvious placeholder credentials
// in fixture files; realistic-looking credentials remain high severity.
func DeclassifySyntheticSecrets(findings []store.Finding, files []FileDiff) []store.Finding {
	lines := make(map[string]string)
	for _, file := range files {
		for _, line := range file.Added {
			lines[fmt.Sprintf("%s:%d", file.Path, line.Num)] = line.Text
		}
	}
	for i := range findings {
		finding := &findings[i]
		if finding.Severity == "high" && family(*finding) == "secret" &&
			isSyntheticFixtureSecret(finding.File, lines[fmt.Sprintf("%s:%d", finding.File, finding.Line)]) {
			finding.Severity = "low"
		}
	}
	return findings
}

func isComment(line string) bool {
	t := strings.TrimSpace(line)
	return strings.HasPrefix(t, "#") || strings.HasPrefix(t, "//") || strings.HasPrefix(t, "/*") || strings.HasPrefix(t, "*")
}

func snippet(r rule, text string) string {
	text = strings.TrimSpace(text)
	if r.secret {
		text = r.re.ReplaceAllStringFunc(text, func(m string) string {
			if len(m) > 8 {
				return m[:4] + "…[redacted]"
			}
			return "[redacted]"
		})
	}
	if len(text) > 120 {
		text = text[:120] + "…"
	}
	return text
}

var sevWeight = map[string]int{"high": 0, "medium": 1, "low": 2}

// Scan applies the rules to every added line. Matched secrets are never echoed.
func Scan(files []FileDiff) []store.Finding {
	var out []store.Finding
	for _, f := range files {
		for _, l := range f.Added {
			for _, r := range rules {
				if r.pathRe != nil && !r.pathRe.MatchString(f.Path) {
					continue
				}
				if r.codeOnly && (!isCode(f.Path) || isComment(l.Text)) {
					continue
				}
				m := r.re.FindString(l.Text)
				if m == "" || (r.skip != nil && r.skip(m)) {
					continue
				}
				severity := r.sev
				if r.secret && isSyntheticFixtureSecret(f.Path, l.Text) {
					severity = "low"
				}
				out = append(out, store.Finding{Rule: r.id, Source: "builtin", Severity: severity, File: f.Path, Line: l.Num,
					Message: r.msg, Snippet: snippet(r, l.Text)})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return sevWeight[out[i].Severity] < sevWeight[out[j].Severity] })
	if len(out) > 100 {
		out = out[:100]
	}
	return out
}
