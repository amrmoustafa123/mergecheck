package repocfg

import (
	"strings"
	"testing"
	"time"
)

const sample = `# MergeCheck settings
version: 1
test:
  image: node:20-slim          # runs in a sandbox
  workdir: services/api
  setup: "npm ci --ignore-scripts"
  command: npm test -- --ci
  timeout: 3m
  env:
    NODE_ENV: test
    API_URL: 'http://localhost:3000'
scan:
  fail_on: medium
  disable:
    - eval-call
  ignore_paths: [vendor/, "**/*.generated.go"]
paths:
  - services/api/
  - libs/**/src/*.ts
`

func TestParse(t *testing.T) {
	c, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if c.Test.Image != "node:20-slim" || c.Test.Workdir != "services/api" || c.Test.Command != "npm test -- --ci" ||
		c.Test.Setup != "npm ci --ignore-scripts" || c.Test.Timeout != 3*time.Minute {
		t.Fatalf("test section: %+v", c.Test)
	}
	if c.Test.Env["NODE_ENV"] != "test" || c.Test.Env["API_URL"] != "http://localhost:3000" {
		t.Fatalf("env: %+v", c.Test.Env)
	}
	if c.Scan.FailOn != "medium" || !c.RuleDisabled("eval-call") || c.RuleDisabled("sql-concat") {
		t.Fatalf("scan: %+v", c.Scan)
	}
	if !c.Ignored("vendor/x/y.go") || !c.Ignored("a/b/api.generated.go") || c.Ignored("src/main.go") {
		t.Fatal("ignore globs wrong")
	}
	if !c.Relevant([]string{"services/api/main.go"}) || !c.Relevant([]string{"libs/ui/src/a.ts"}) || c.Relevant([]string{"docs/readme.md"}) {
		t.Fatal("monorepo path filter wrong")
	}
}

func TestDefaultsAndEmpty(t *testing.T) {
	c, err := Parse([]byte("\n# nothing here\n"))
	if err != nil || c.Scan.FailOn != "high" || !c.Relevant([]string{"anything"}) {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestRejects(t *testing.T) {
	bad := map[string]string{
		"unknown top key":   "tset:\n  command: x\n",
		"unknown test key":  "test:\n  cmd: x\n",
		"bad fail_on":       "scan:\n  fail_on: low\n",
		"bad timeout":       "test:\n  timeout: 2h\n",
		"traversal":         "test:\n  workdir: ../../etc\n",
		"absolute workdir":  "test:\n  workdir: /etc\n",
		"option-like image": "test:\n  image: --privileged\n",
		"bad env name":      "test:\n  env:\n    1BAD: x\n",
		"tab indent":        "test:\n\tcommand: x\n",
		"duplicate key":     "version: 1\nversion: 1\n",
		"wrong version":     "version: 2\n",
		"stray indent":      "test:\n  command: x\n    oops: y\n",
		"no colon":          "just some words\n",
	}
	for name, src := range bad {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("%s: accepted %q", name, strings.TrimSpace(src))
		}
	}
}
