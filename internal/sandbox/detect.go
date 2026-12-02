package sandbox

import (
	"context"
	"encoding/json"
	"strings"
)

// Project describes how to install dependencies and run tests.
type Project struct {
	Language, Image, Setup, Test string
}

// Lister reads files of the PR head through the GitHub API, so detection
// works the same for every backend and never touches untrusted files locally.
type Lister interface {
	ListDir(ctx context.Context, path string) ([]string, error)
	ReadFile(ctx context.Context, path string) ([]byte, error)
}

func join(dir, name string) string {
	if dir == "" {
		return name
	}
	return strings.Trim(dir, "/") + "/" + name
}

// Detect picks a test setup from the files in workdir. When it returns nil,
// reason explains why nothing runs.
func Detect(ctx context.Context, l Lister, workdir string, images map[string]string) (*Project, string) {
	names, err := l.ListDir(ctx, strings.Trim(workdir, "/"))
	if err != nil {
		return nil, "could not list repository files: " + err.Error()
	}
	has := map[string]bool{}
	for _, n := range names {
		has[n] = true
	}
	switch {
	case has["go.mod"]:
		return &Project{"go", images["go"], "go mod download", "go test ./..."}, ""
	case has["package.json"]:
		raw, _ := l.ReadFile(ctx, join(workdir, "package.json"))
		var pkg struct {
			Scripts map[string]string `json:"scripts"`
		}
		_ = json.Unmarshal(raw, &pkg)
		if t := pkg.Scripts["test"]; t == "" || strings.Contains(t, "no test specified") {
			return nil, "package.json has no test script"
		}
		return &Project{"node", images["node"],
			"if [ -f package-lock.json ]; then npm ci --ignore-scripts --no-audit --no-fund; else npm install --ignore-scripts --no-audit --no-fund; fi",
			"npm test --silent"}, ""
	case has["requirements.txt"], has["pyproject.toml"], has["setup.py"]:
		setup := "python -m venv .venv && .venv/bin/pip install -q --only-binary=:all: pytest"
		if has["requirements.txt"] {
			setup += " -r requirements.txt"
		}
		return &Project{"python", images["python"], setup, ".venv/bin/python -m pytest -q"}, ""
	}
	return nil, "no supported test setup found (Go, Node or Python); add a .mergecheck.yml to the base branch"
}
