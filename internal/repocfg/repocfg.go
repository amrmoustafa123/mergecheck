// Package repocfg reads a repository's .mergecheck.yml.
//
// The file is always read from the PR's BASE branch, never from the PR itself,
// so a pull request cannot disable the scanner or rewrite its own test command.
package repocfg

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type LoadTest struct {
	Image   string
	Command string
	Timeout time.Duration
}

type Config struct {
	Version int
	Test    struct {
		Image   string
		Workdir string
		Setup   string
		Command string
		Timeout time.Duration
		Env     map[string]string
	}
	LoadTest LoadTest
	Scan     struct {
		FailOn      string // "high" (default) or "medium"
		Disable     []string
		IgnorePaths []string
	}
	Paths []string // monorepo: only review PRs that touch these paths
}

func Default() *Config {
	c := &Config{Version: 1}
	c.Scan.FailOn = "high"
	return c
}

// ---- minimal YAML subset: nested maps, block lists of scalars, [a, b] lists,
// quoted strings, comments. Anything else is a parse error. ----

type yline struct {
	indent int
	text   string
	num    int
}

func stripComment(s string) string {
	var q rune
	for i, r := range s {
		switch {
		case q != 0:
			if r == q {
				q = 0
			}
		case r == '"' || r == '\'':
			q = r
		case r == '#' && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t'):
			return s[:i]
		}
	}
	return s
}

func unquote(v string) (string, error) {
	v = strings.TrimSpace(v)
	switch {
	case len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"':
		return strconv.Unquote(v)
	case len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'':
		return strings.ReplaceAll(v[1:len(v)-1], "''", "'"), nil
	}
	return v, nil
}

func flow(v string) ([]string, error) {
	inner := strings.TrimSpace(v[1 : len(v)-1])
	if inner == "" {
		return nil, nil
	}
	var out []string
	for _, p := range strings.Split(inner, ",") {
		s, err := unquote(p)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

type parser struct {
	lines []yline
	i     int
}

func parseYAML(src string) (map[string]any, error) {
	p := &parser{}
	for n, raw := range strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n") {
		if strings.Contains(raw, "\t") && strings.TrimSpace(raw) != "" && strings.HasPrefix(raw, "\t") {
			return nil, fmt.Errorf("line %d: tabs are not allowed for indentation", n+1)
		}
		t := strings.TrimRight(stripComment(raw), " \t")
		if strings.TrimSpace(t) == "" {
			continue
		}
		ind := len(t) - len(strings.TrimLeft(t, " "))
		p.lines = append(p.lines, yline{ind, strings.TrimSpace(t), n + 1})
	}
	if len(p.lines) == 0 {
		return map[string]any{}, nil
	}
	if p.lines[0].indent != 0 {
		return nil, fmt.Errorf("line %d: top level must start at column 1", p.lines[0].num)
	}
	m, err := p.mapping(0)
	if err != nil {
		return nil, err
	}
	if p.i < len(p.lines) {
		return nil, fmt.Errorf("line %d: unexpected indentation", p.lines[p.i].num)
	}
	return m, nil
}

func splitKV(t string) (k, v string, ok bool) {
	i := strings.Index(t, ":")
	for i >= 0 && i+1 < len(t) && t[i+1] != ' ' { // colon inside a value like image: node:20
		j := strings.Index(t[i+1:], ":")
		if j < 0 {
			return "", "", false
		}
		i += 1 + j
		break
	}
	if i <= 0 {
		return "", "", false
	}
	k = strings.TrimSpace(t[:i])
	if k == "" || strings.ContainsAny(k, " \"'") {
		return "", "", false
	}
	return k, strings.TrimSpace(t[i+1:]), true
}

func (p *parser) mapping(indent int) (map[string]any, error) {
	m := map[string]any{}
	for p.i < len(p.lines) && p.lines[p.i].indent == indent {
		l := p.lines[p.i]
		if l.text == "-" || strings.HasPrefix(l.text, "- ") {
			return nil, fmt.Errorf("line %d: list item where a key was expected", l.num)
		}
		k, v, ok := splitKV(l.text)
		if !ok {
			return nil, fmt.Errorf("line %d: expected \"key: value\"", l.num)
		}
		if _, dup := m[k]; dup {
			return nil, fmt.Errorf("line %d: duplicate key %q", l.num, k)
		}
		p.i++
		switch {
		case v == "":
			if p.i < len(p.lines) && p.lines[p.i].indent > indent {
				child, err := p.block(p.lines[p.i].indent)
				if err != nil {
					return nil, err
				}
				m[k] = child
			} else {
				m[k] = ""
			}
		case strings.HasPrefix(v, "[") && strings.HasSuffix(v, "]"):
			list, err := flow(v)
			if err != nil {
				return nil, fmt.Errorf("line %d: %v", l.num, err)
			}
			m[k] = list
		default:
			s, err := unquote(v)
			if err != nil {
				return nil, fmt.Errorf("line %d: %v", l.num, err)
			}
			m[k] = s
		}
	}
	return m, nil
}

func (p *parser) block(indent int) (any, error) {
	if t := p.lines[p.i].text; t == "-" || strings.HasPrefix(t, "- ") {
		var out []string
		for p.i < len(p.lines) && p.lines[p.i].indent == indent {
			l := p.lines[p.i]
			if !strings.HasPrefix(l.text, "- ") {
				return nil, fmt.Errorf("line %d: mixed list and map", l.num)
			}
			s, err := unquote(strings.TrimPrefix(l.text, "- "))
			if err != nil {
				return nil, fmt.Errorf("line %d: %v", l.num, err)
			}
			out = append(out, s)
			p.i++
		}
		return out, nil
	}
	return p.mapping(indent)
}

// ---- typed config ----

var (
	envKey   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	imageRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9._/:@-]*$`)
	maxTimer = 15 * time.Minute
)

func str(m map[string]any, k, where string) (string, error) {
	v, ok := m[k]
	if !ok {
		return "", nil
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("%s%s must be a string", where, k)
	}
	return s, nil
}

func strs(m map[string]any, k, where string) ([]string, error) {
	switch v := m[k].(type) {
	case nil:
		return nil, nil
	case []string:
		return v, nil
	case string:
		if v == "" {
			return nil, nil
		}
	}
	return nil, fmt.Errorf("%s%s must be a list", where, k)
}

func known(m map[string]any, where string, keys ...string) error {
	for k := range m {
		ok := false
		for _, w := range keys {
			ok = ok || k == w
		}
		if !ok {
			return fmt.Errorf("unknown key %q in %s (allowed: %s)", k, where, strings.Join(keys, ", "))
		}
	}
	return nil
}

// Parse reads and validates a .mergecheck.yml document.
func Parse(src []byte) (*Config, error) {
	raw, err := parseYAML(string(src))
	if err != nil {
		return nil, err
	}
	if err := known(raw, "the top level", "version", "test", "load_test", "scan", "paths"); err != nil {
		return nil, err
	}
	c := Default()
	if v, _ := str(raw, "version", ""); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n != 1 {
			return nil, fmt.Errorf("version must be 1")
		}
	}
	if t, ok := raw["test"].(map[string]any); ok {
		if err := known(t, "test", "image", "workdir", "setup", "command", "timeout", "env"); err != nil {
			return nil, err
		}
		c.Test.Image, _ = str(t, "image", "test.")
		c.Test.Workdir, _ = str(t, "workdir", "test.")
		c.Test.Setup, _ = str(t, "setup", "test.")
		c.Test.Command, _ = str(t, "command", "test.")
		if ts, _ := str(t, "timeout", "test."); ts != "" {
			d, err := time.ParseDuration(ts)
			if err != nil || d <= 0 || d > maxTimer {
				return nil, fmt.Errorf("test.timeout must be a duration between 1s and %s", maxTimer)
			}
			c.Test.Timeout = d
		}
		if e, ok := t["env"].(map[string]any); ok {
			c.Test.Env = map[string]string{}
			for k, v := range e {
				s, ok := v.(string)
				if !ok || !envKey.MatchString(k) {
					return nil, fmt.Errorf("test.env.%s: names must be identifiers and values plain scalars", k)
				}
				c.Test.Env[k] = s
			}
		}
	} else if raw["test"] != nil && raw["test"] != "" {
		return nil, fmt.Errorf("test must be a mapping")
	}
	if l, ok := raw["load_test"].(map[string]any); ok {
		if err := known(l, "load_test", "image", "command", "timeout"); err != nil {
			return nil, err
		}
		c.LoadTest.Image, _ = str(l, "image", "load_test.")
		c.LoadTest.Command, _ = str(l, "command", "load_test.")
		if ts, _ := str(l, "timeout", "load_test."); ts != "" {
			d, err := time.ParseDuration(ts)
			if err != nil || d <= 0 || d > maxTimer {
				return nil, fmt.Errorf("load_test.timeout must be a duration between 1s and %s", maxTimer)
			}
			c.LoadTest.Timeout = d
		}
	} else if raw["load_test"] != nil && raw["load_test"] != "" {
		return nil, fmt.Errorf("load_test must be a mapping")
	}
	if s, ok := raw["scan"].(map[string]any); ok {
		if err := known(s, "scan", "fail_on", "disable", "ignore_paths"); err != nil {
			return nil, err
		}
		if f, _ := str(s, "fail_on", "scan."); f != "" {
			if f != "high" && f != "medium" {
				return nil, fmt.Errorf("scan.fail_on must be high or medium")
			}
			c.Scan.FailOn = f
		}
		if c.Scan.Disable, err = strs(s, "disable", "scan."); err != nil {
			return nil, err
		}
		if c.Scan.IgnorePaths, err = strs(s, "ignore_paths", "scan."); err != nil {
			return nil, err
		}
	}
	if c.Paths, err = strs(raw, "paths", ""); err != nil {
		return nil, err
	}
	if c.Test.Image != "" && !imageRe.MatchString(c.Test.Image) {
		return nil, fmt.Errorf("test.image %q is not a valid image reference", c.Test.Image)
	}
	if w := c.Test.Workdir; w != "" && (strings.HasPrefix(w, "/") || strings.Contains(w, "..") || strings.ContainsAny(w, "\"'`$ ;")) {
		return nil, fmt.Errorf("test.workdir must be a relative path inside the repository")
	}
	return c, nil
}

// ---- helpers used by the pipeline ----

func globRe(pattern string) *regexp.Regexp {
	if strings.HasSuffix(pattern, "/") {
		pattern += "**"
	}
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; {
		case c == '*' && strings.HasPrefix(pattern[i:], "**/"):
			b.WriteString("(?:.*/)?")
			i += 2
		case c == '*' && strings.HasPrefix(pattern[i:], "**"):
			b.WriteString(".*")
			i++
		case c == '*':
			b.WriteString("[^/]*")
		case c == '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String())
}

func matchAny(patterns []string, path string) bool {
	for _, p := range patterns {
		if globRe(p).MatchString(path) {
			return true
		}
	}
	return false
}

// Relevant reports whether any changed file falls under c.Paths (always true when unset).
func (c *Config) Relevant(changed []string) bool {
	if len(c.Paths) == 0 {
		return true
	}
	for _, f := range changed {
		if matchAny(c.Paths, f) {
			return true
		}
	}
	return false
}

func (c *Config) Ignored(path string) bool { return matchAny(c.Scan.IgnorePaths, path) }

func (c *Config) RuleDisabled(id string) bool {
	for _, d := range c.Scan.Disable {
		if d == id {
			return true
		}
	}
	return false
}
