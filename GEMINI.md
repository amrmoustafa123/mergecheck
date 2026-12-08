# Gemini instructions for MergeCheck

These rules apply to all code changes, especially GitHub Actions workflows and any file under `.github/workflows/`.

## GitHub Actions security rules

### 1. Pin all actions to commit SHAs — never mutable tags
Every `uses:` in a workflow must reference a full 40-character commit SHA, not a version tag like `@v4` or `@v3`. Tags can be silently repointed by the action owner, enabling supply-chain attacks.

**Wrong:**
```yaml
uses: actions/checkout@v4
uses: docker/login-action@v3
uses: docker/build-push-action@v6
```

**Right:**
```yaml
uses: actions/checkout@11d5960a326750d5838078e36cf38b85af677262 # v4
uses: docker/login-action@c94ce9fb468520275223c153574b00df6fe4bcc9 # v3
uses: docker/build-push-action@10e90e3645eae34f1e60eeb005ba3a3d33f178e8 # v6
```

### 2. Never interpolate `github` context (or any untrusted data) into `run:` shell commands
Interpolating `${{ github.* }}` or other untrusted context directly into a `run:` script lets an attacker inject arbitrary commands into the runner, stealing secrets and code. Pass the value through `env:` first, then reference the environment variable in the shell.

**Wrong:**
```yaml
run: |
  gh api ... -f ref="${{ github.ref }}"
```

**Right:**
```yaml
env:
  GITHUB_REF: ${{ github.ref }}
run: |
  gh api ... -f ref="${GITHUB_REF}"
```

### 3. `workflow_run` must only run trusted main-branch code
When using `workflow_run`, always restrict to `branches: [main]` and gate on `github.event.workflow_run.event == 'push'`. Never check out or execute code from a pull request in the target repository context.

### 4. Secrets in `run:` steps
Always map secrets through `env:`, never inline them in `run:` scripts. Never echo or log secret values.

## General code rules

- All Go code must pass `gofmt -l` (empty) and `go vet ./...` (exit 0).
- All commits must use conventional commit format (`fix(scope): ...`, `feat(scope): ...`, etc.) with body lines under 120 characters.
- All test files must pass `go test -count=1 ./...`.
