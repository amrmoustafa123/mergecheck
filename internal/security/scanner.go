package security

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Finding represents a single security issue detected during scanning.
type Finding struct {
	Severity string `json:"severity"`
	RuleID   string `json:"rule_id"`
	Message  string `json:"message"`
	File     string `json:"file"`
	Line     int    `json:"line"`
}

// Scanner runs security checks against a code directory.
type Scanner struct {
	rules []rule
}

type rule struct {
	id       string
	pattern  *regexp.Regexp
	severity string
	message  string
}

// NewScanner creates a scanner with default rules for hardcoded secrets
// and unsafe endpoints.
func NewScanner() *Scanner {
	rules := []rule{
		{
			id:       "HARDCODED_SECRET",
			pattern:  regexp.MustCompile(`(?i)(api[_-]?key|secret[_-]?key|password|token)\s*[:=]\s*["']?[A-Za-z0-9+/=]{16,}["']?`),
			severity: "high",
			message:  "Potential hardcoded secret or credential detected",
		},
		{
			id:       "UNSAFE_ENDPOINT",
			pattern:  regexp.MustCompile(`(?i)(http://|ftp://|telnet://)`),
			severity: "medium",
			message:  "Unsafe (non-HTTPS) endpoint detected",
		},
		{
			id:       "EVAL_USAGE",
			pattern:  regexp.MustCompile(`\beval\s*\(`),
			severity: "high",
			message:  "Use of eval() detected - potential code injection",
		},
		{
			id:       "DEBUG_ENDPOINT",
			pattern:  regexp.MustCompile(`(?i)(\/debug\/|\/pprof|\/metrics\b)`),
			severity: "medium",
			message:  "Debug or profiling endpoint exposed",
		},
	}
	return &Scanner{rules: rules}
}

// ScanDirectory scans all files under root for security findings.
func (s *Scanner) ScanDirectory(root string) ([]Finding, error) {
	var findings []Finding

	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}

		// Skip large files (>1MB) and binary-ish extensions
		if info.Size() > 1_000_000 {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext == ".png" || ext == ".jpg" || ext == ".gif" || ext == ".zip" || ext == ".tar" || ext == ".gz" {
			return nil
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}

		content := string(data)
		lines := strings.Split(content, "\n")

		for lineNum, line := range lines {
			for _, r := range s.rules {
				if r.pattern.MatchString(line) {
					findings = append(findings, Finding{
						Severity: r.severity,
						RuleID:   r.id,
						Message:  r.message,
						File:     path,
						Line:     lineNum + 1,
					})
				}
			}
		}
		return nil
	})

	if err != nil {
		return nil, fmt.Errorf("scanning directory: %w", err)
	}

	return findings, nil
}
