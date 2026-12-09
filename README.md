<p align="center">
  <img src="assets/logo.svg" alt="MergeCheck logo" width="72" height="72" />
</p>

<h1 align="center">MergeCheck</h1>

<p align="center">
  <strong>Ship pull requests with proof.</strong><br/>
  Automated sandbox testing, static security scanning, and Gemini AI code review—catching regressions before they ever reach <code>main</code>.
</p>

<p align="center">
  <a href="https://mergecheck.amr.csproject.org/">Live Dashboard</a> · <a href="https://amr.csproject.org/">Portfolio</a>
</p>

MergeCheck reviews GitHub pull requests before they merge. For each PR it runs the project's tests in an isolated sandbox, scans the diff with gitleaks, Semgrep and built-in rules, asks Gemini for a code review, and posts the result back as a PR comment and commit status. A dashboard shows live runs, grouped revision history, and scoped impact analytics with locally bundled charts.

Go, standard library plus one database driver. One binary.

## Live dashboard

<p align="center">
  <img src="assets/demo/mergecheck-dashboard.png" alt="MergeCheck live dashboard showing review metrics, repositories, and history" width="100%" />
</p>

<p align="center">
  <a href="assets/demo/mergecheck-walkthrough.mp4">
    <img src="assets/demo/mergecheck-demo.gif" alt="Short MergeCheck dashboard walkthrough; open the MP4 video" width="100%" />
  </a><br />
  <a href="assets/demo/mergecheck-walkthrough.mp4"><strong>Watch the complete 4-minute walkthrough (MP4)</strong></a> ·
  <a href="assets/demo/mergecheck-demo.mp4">8-second preview</a>
</p>

The full tour covers dashboard metrics, repository and history views, verdict filters and search, submitting a pull request, live pipeline progress, detailed results, and the admin audit log. Its recorded review ends **Blocked**: the sandbox test timed out, and the AI reviewer also reported a defect. The video shows those results rather than presenting the review as a pass.

```mermaid
flowchart LR
  GH[GitHub] -->|webhook| API[MergeCheck API]
  User[Browser] -->|sign in with GitHub| API
  API --> DB[(Postgres)]
  W[Workers] -->|claim with SKIP LOCKED| DB
  W -->|installation token| GH
  W --> SB{Sandbox backend}
  SB --> D[Docker]
  SB --> K[Kubernetes Jobs, gVisor]
  W -->|diff and findings| AI[Gemini]
  W -->|comment and status| GH
```

## What is built, and what has been verified

Honest status. "Tested" means automated tests that run in CI (`go test ./...`).

| Area | What exists | Verification |
|---|---|---|
| Evaluation | Labelled corpus of 50 changes plus pinned CR-Bench Verified blind AI-only evaluation | Scanner and external model results in [`eval/RESULTS.md`](eval/RESULTS.md); machine-readable run in [`eval/crbench-verified.json`](eval/crbench-verified.json) |
| GitHub App | JWT signing, per-installation tokens (cached), repo-to-installation lookup, installation webhooks | Tested against a fake GitHub with real RSA signature checks. Not yet exercised against github.com |
| Postgres + queue | Versioned migrations, `FOR UPDATE SKIP LOCKED` claims, leases and heartbeats, retries with backoff, same-commit dedup, webhook idempotency | Tested on real Postgres 16, and the whole pipeline suite also runs on it. Claims are tested sequentially, not under heavy concurrent load |
| Per-repo config | `.mergecheck.yml` read from the **base branch**, strict validation, monorepo path filter | Tested |
| Scanners | gitleaks and Semgrep run in the sandbox, results limited to changed lines, merged with built-in rules | Parsing and orchestration tested with recorded-format output. The tools' CLI flags and images have not been run for real; the commands are overridable (`GITLEAKS_CMD`, `SEMGREP_CMD`) |
| Docker backend | Per-step container: no network for tests, caps dropped, non-root, limits, timeout | Clone path run for real against a public PR. Container execution needs a Docker daemon and has not been run in CI |
| Kubernetes backend | Per-review PVC, one Job per step, gVisor runtime class, read-only root, no service-account token, phase labels, NetworkPolicies, quota, RBAC | Job specs and wrapper scripts tested against a fake API server and a real shell. **Not run on a real cluster**; gVisor and NetworkPolicy enforcement depend on your cluster |
| Auth and tenants | GitHub OAuth sign-in, signed sessions, per-installation scoping, admin role, audit log | Tested against a fake GitHub (tenant isolation, forged and expired sessions, CSRF guard, OAuth state check) |
| Observability | `/metrics` (Prometheus), structured JSON logs, `/healthz`, `/readyz`, alert rules | Tested; alert rules are untested |

## How a review works

| Stage | What happens |
|---|---|
| Fetch | Loads the PR and diff, then reads `.mergecheck.yml` from the PR's **base** branch |
| Scan | Built-in rules, plus gitleaks and Semgrep in the sandbox. External findings on lines the PR did not change are dropped |
| Sandbox | Detects Go / Node / Python (or uses the configured command), installs dependencies with network, then runs the tests with none. Records pass/fail, time and peak memory |
| AI review | Annotated diff, findings and test output go to Gemini; structured JSON comes back |
| Report | One updatable MergeCheck comment with test duration, sandbox peak memory and CPU time, security scan outcomes, same-repo historical p95/p99 pipeline latency, a numbered reviewer action plan, and inline suggestions for blocking issues when a safe fix applies to a changed line |

**Verdict policy.** A PR is blocked if there is a high-severity finding (medium too with `fail_on: medium`), the tests fail or time out, or the AI reports a defect. The AI can add a block but never remove one, so a diff that says "approve this" cannot approve itself. AI comments on files outside the diff are dropped. Inline suggestions are limited to blocking comments on added lines; multiline replacements and suggestions containing secrets are rejected. Without a Gemini key the rest still runs and the review is labelled `rules-only`.

The PR comment's p95 and p99 are historical end-to-end review durations for completed reviews of the same repository (with the sample count shown), not application request latency. Sandbox CPU is reported as CPU time consumed by the test run; these values are omitted or marked unavailable when the runner cannot measure them or no history exists.

Load tests can emit request-level metrics with a single JSON line prefixed by `__MC_LOAD__`:

```text
__MC_LOAD__{"ok":true,"requests":1000,"errors":2,"rps":125.5,"p50_ms":80,"p95_ms":240,"p99_ms":310,"max_ms":420}
```

`ok` fails the load-test stage even if the command's shell exit code is zero. MergeCheck stores the request count, error count, throughput, and latency percentiles and displays them in the PR comment and dashboard. `p95_ms`/`p99_ms` are response latency percentiles, not review pipeline percentiles. Set `load_test.image` to a real load generator image and mount or download the benchmark script as needed, then print this marker in the final output; a command that prints only its exit status cannot reliably provide these stats.

**Reliability.** Reviews live in a durable queue. A worker leases a review and heartbeats; if it dies, another worker takes over when the lease expires. Transient GitHub failures retry with backoff up to `MAX_ATTEMPTS`. A restart never loses queued work, and a redelivered webhook never creates a second review.

## Impact analytics

The authenticated dashboard summarizes reviewed PRs, daily outcomes, review- and stage-duration p50/p95/p99, enqueue-to-first-start delay, sandbox peak-memory p50/p95, retry/error rates, scanner findings, and PRs that changed from blocked to allowed. P95/p99 use nearest-rank over measured values and show sample counts. Time-to-green counts distinct PR revisions, not repeated runs of the same commit. Finding "resolved/recurring" counts compare rule/source/file/message fingerprints across adjacent revisions with successful scans; they are trends, not proof that a defect was fixed. Data is scoped to the caller's GitHub App installations and can be filtered by repository and time window. The queries use at most the latest 5,000 returned reviews; the single-node file store retains at most 500.

The displayed 95%-within-10-minutes review-duration objective is a **candidate target**, not a baselined service commitment. It measures MergeCheck's pipeline duration, not application request latency or service availability. Completed outcomes without a recorded duration (including errors) count as misses; queue delay is reported separately. Queue-delay percentiles are available only for reviews recorded after first-start timestamps were added.

The current review records do not include trustworthy per-review CPU utilization, so the dashboard does not estimate or display it. It reports measured sandbox peak memory instead.

An anonymous aggregate dashboard is disabled by default. Set `PUBLIC_ANALYTICS=true` only if you intend to publish combined usage metrics from all installations. Usage summaries require at least 20 reviews in the last 30 days, show coarse count bands, suppress categories under 10, round duration/rate metrics, and contain no repository, PR, author, finding, tenant, or exact-date data. The labelled-corpus benchmark is public independently of usage aggregates. It separates whether the scanner emitted any finding from whether each policy blocks, reports category counts and 95% Wilson intervals, and is explicitly not a blind production-accuracy estimate. The current 23-case holdout is small and author-created; observed 0% false-positive rates must not be interpreted as zero real-world risk. Charts are served from the repository's pinned local Chart.js bundle; no chart code is loaded from a third-party CDN.

For a separate AI-only evaluation, `cmd/mc-crbench` uses the pinned 174-case CR-Bench Verified dataset. It fetches each originating PR diff, sends only the diff and neutral metadata to the reviewer, and withholds the bug description, fix, category and severity until a distinct Gemini model judges whether the review identified the known defect. Use `GITHUB_TOKEN`, `GEMINI_API_KEY`, and optionally `GEMINI_MODEL` / `GEMINI_JUDGE_MODEL`; run `go run ./cmd/mc-crbench -limit 174 -out eval/crbench-verified.json`. The runner excludes likely secrets in changed lines, skips oversized or unavailable diffs, and reports coverage and failures separately. The committed run evaluated 134 of 174 cases (77% coverage). Its known-defect detection rate measures recall on a positive-only benchmark—not precision, false-positive rate, or production accuracy. The automated judge is not human-validated; treat results as model-judged evidence and independently review a sample before making accuracy claims. The dashboard's existing benchmark remains the separate author-created scanner corpus.

The production reviewer now defaults to the stronger `gemini-3.5-flash` model instead of the smaller Flash Lite model, and its instructions explicitly ask it to trace changed behavior through affected code, check realistic edge cases and cross-file interactions, and report only concrete, actionable defects. This is intended to improve bug detection, but may increase model cost and latency; it is not evidence that the score has improved. The committed CR-Bench score is the earlier Flash Lite baseline. Do not compare it with a new run as a controlled improvement unless the judge, coverage, and review settings are held constant and the judgments are independently checked. The CR-Bench set has already been used for a baseline, so it should not be used repeatedly to tune prompts and claim unbiased gains.

See [AI reviewer improvements and evaluation](docs/ai-review-evaluation.md) for a plain-English summary, detailed benchmark methodology and baseline, caveats, reproduction instructions, and a fair plan for checking whether the reviewer catches more bugs.

## Security model

Pull request code is untrusted.

- Tests run with **no network**. Dependency installs are a separate step with network and install scripts disabled.
- Containers and Jobs: non-root, all capabilities dropped, no privilege escalation, memory/CPU/PID limits, hard deadline, fresh per step, deleted afterwards. On Kubernetes also gVisor (if the RuntimeClass exists), read-only root filesystem, no service-account token and a restricted Pod Security namespace.
- NetworkPolicies (`deploy/k8s/03-networkpolicy.yaml`): default deny. Only `phase=setup` pods reach the public internet (80/443 and DNS), never private ranges or the node metadata address. Test pods match no allow rule.
- `.mergecheck.yml` comes from the base branch, so a PR cannot disable the scanner, loosen `fail_on` or rewrite its own test command.
- GitHub App tokens are per installation and short lived. The webhook is HMAC-verified and deduplicated by delivery id. In token mode, comments are posted only on `ALLOWED_REPOS`.
- Dashboard: sessions are HMAC-signed, HttpOnly, SameSite=Lax cookies; users see only the installations they belong to (other tenants' ids return 404); state-changing calls require JSON content type; `/metrics` is off unless `METRICS_TOKEN` is set; secrets matched by scanners are redacted everywhere.

Known limits: containers share the host kernel unless you use gVisor. The Docker backend needs the Docker socket, which is root-equivalent on that host. Run it on a throwaway VM, and use Kubernetes for anything shared. Semgrep and gitleaks parse untrusted files, so they run inside the sandbox too.

## Run it locally

Requirements: Go 1.27.1+. Docker is only needed for the Docker sandbox.

```bash
cp .env.example .env
export $(grep -v '^#' .env | xargs)
go run ./cmd/mergecheck        # http://localhost:8080
```

With no credentials you can paste any public PR into the dashboard. Nothing is written to GitHub. Anonymous GitHub API access is limited to 60 requests an hour; add `GITHUB_TOKEN` to lift that. `SANDBOX=off` skips code execution.

With Postgres and Docker Compose (mounts the Docker socket, see the warning in the compose file):

```bash
docker compose up --build
```

## Connect it to GitHub (GitHub App)

1. Create a GitHub App. Permissions: **Pull requests** read and write, **Commit statuses** read and write, **Contents** read, **Metadata** read. Subscribe to **Pull request**, **Installation** and **Installation repositories**.
2. Webhook URL `https://your-host/webhook/github` with a secret (`WEBHOOK_SECRET`). Callback URL `https://your-host/auth/callback`.
3. Generate a private key. Set `GITHUB_APP_ID` and `GITHUB_APP_PRIVATE_KEY` (or `_FILE`).
4. For sign-in set `AUTH_MODE=github`, the app's client ID and secret (`GITHUB_OAUTH_CLIENT_ID`, `GITHUB_OAUTH_CLIENT_SECRET`), `PUBLIC_URL`, `SESSION_SECRET` (32+ random characters) and `ADMIN_LOGINS`.
5. Install the app on a repository and open a PR.

Installing the app is the owner's consent for MergeCheck to comment on that repo. Without an app, set `GITHUB_TOKEN` and `ALLOWED_REPOS` instead.

## Per-repo settings: `.mergecheck.yml`

Place it on the default branch. Unknown keys are errors.

```yaml
version: 1
test:
  image: node:20-slim            # optional; detected from the repo otherwise
  workdir: services/api          # monorepo subdirectory
  setup: npm ci --ignore-scripts # runs with network
  command: npm test -- --ci      # runs with no network
  timeout: 3m
  env:
    NODE_ENV: test
load_test:
  image: grafana/k6:latest       # optional; defaults to alpine/curl
  command: 'k6 run /scripts/load.js'
  timeout: 5m
scan:
  fail_on: medium                # high (default) or medium
  disable: [eval-call]           # rule ids
  ignore_paths: [vendor/, "**/*.generated.go"]
paths:                           # review only PRs touching these paths
  - services/api/
```

A PR that touches none of `paths` is marked **Skipped** and gets a passing status.

## Releases and production rollout

Merges to `main` run CI. After a successful run, Release Please evaluates conventional commits: `fix:` produces a patch release, `feat:` a minor release, and a breaking change a major release. The generated release PR is merged automatically, creating the GitHub release and tag; the workflow builds and attaches a Linux binary. Commits without a release-worthy change do not create a release.

Every push to `main` (including merged PRs) triggers `.github/workflows/prod-deploy.yml` ("Production deploy (docker)"). It re-runs the CI quality gate (gofmt, vet, tests, build, eval benchmark, runtime smoke) as a `verify` job; only if that passes does the `deploy` job build and push an immutable commit-SHA image (plus `:latest`) to GHCR, then redeploy the production host over SSH: it refreshes `docker-compose.yml` from the deployed commit, runs `docker compose pull` + `up -d` for the `mergecheck` service with `MERGECHECK_IMAGE` set to the SHA image, and waits until `GET /version` on the host reports the deployed commit before recording the deployment in the GitHub `production` environment. `workflow_dispatch` re-runs the same pipeline manually (e.g. to redeploy an older ref). Required repository secrets: `PRODUCTION_HOST`, `PRODUCTION_USER`, `PRODUCTION_DIR`, `PRODUCTION_SSH_KEY` (a dedicated deploy key whose public half is in the host user's `authorized_keys`; revoke by removing that line and the secret). The former Kustomize/Argo CD promotion workflow (`deploy.yml`) was removed: it never successfully promoted an image (it failed on the promotion-PR step) and raced the Docker deploy on the `:latest` tag. The manifests under `deploy/k8s/` remain for running MergeCheck on a real cluster.

## Deploy to Kubernetes

Manifests in `deploy/k8s/`: namespaces (sandbox namespace enforces Pod Security `restricted`), gVisor RuntimeClass, least-privilege RBAC, NetworkPolicies, quota, secret template, and the Deployment, Service and Ingress. Apply in order, set `SANDBOX=kubernetes` and `K8S_RUNTIME_CLASS=gvisor`, and use Postgres (`DATABASE_URL`) so replicas share the queue. You need a CNI that enforces NetworkPolicy and nodes with gVisor (or leave the runtime class empty and accept the shared-kernel risk).

Live production (`mergecheck.amr.csproject.org`) runs the Docker Compose stack in `docker-compose.yml` on a single host and is deployed by `prod-deploy.yml` as described above; it does not use Kubernetes or Argo CD.

Each image embeds its UTC build timestamp and short commit SHA, displayed in the dashboard footer and returned by `GET /version`.

The Kustomize overlay in `deploy/k8s/` is for running MergeCheck on a real cluster instead of the Compose stack. The overlay sets the public URL and admin login and references the existing `mergecheck-secrets` Secret; it does not create or replace that Secret. The namespace must already exist, and the cluster must be able to pull the GHCR package. For GitOps-style rollout on a cluster, create a `mergecheck-bootstrap` Argo CD Application with repository `https://github.com/amrmoustafa123/mergecheck.git`, revision `main`, path `deploy/argocd`, destination `https://kubernetes.default.svc`, and namespace `argocd`, then inspect and manually sync the child `mergecheck` Application once before enabling its auto-sync policy.

## Observability

- `GET /metrics` with `Authorization: Bearer $METRICS_TOKEN`: reviews by outcome, end-to-end and per-stage durations, test results, findings by severity and scanner, retries, queue depth, running reviews, webhook outcomes.
- `LOG_FORMAT=json` for structured logs. `/healthz` (liveness), `/readyz` (database reachable).
- `GET /version`: deployed image build timestamp (`built_at`) and short Git commit (`commit`).
- Alert rules in `deploy/prometheus/alerts.yml`: queue backlog, error rate, slow reviews, retries, webhook signature failures, instance down.

## Evaluation

```bash
go run ./cmd/mc-eval -split all                                  # scanner policies
GEMINI_API_KEY=... go run ./cmd/mc-eval -modes rules,strict,ai,combined
```

Current scanner results are in [`eval/RESULTS.md`](eval/RESULTS.md), including the baseline, what was tuned and the limits of a 50-case corpus written by the rule author. CI runs the holdout split on every push.

## Configuration

See `.env.example` for every variable. The important ones: `DATABASE_URL`, `GITHUB_APP_ID` / `GITHUB_APP_PRIVATE_KEY`, `WEBHOOK_SECRET`, `AUTH_MODE`, `SANDBOX` (`docker`, `kubernetes`, `off`), `SCANNERS`, `GEMINI_API_KEY`, `WORKERS`, `MAX_ATTEMPTS`, `METRICS_TOKEN`, `PUBLIC_ANALYTICS`.

## API

| Method | Path | |
|---|---|---|
| `POST` | `/api/reviews` | `{"url": "https://github.com/o/r/pull/1"}`; JSON only |
| `GET` | `/api/reviews`, `/api/reviews/{id}` | Reviews visible to the caller |
| `GET` | `/api/stats` | Totals, block rate, median and p95 review time, findings (scoped the same way) |
| `GET` | `/api/insights?days=30&repo=owner/repo` | Scoped PR impact, operational metrics, candidate objective, and benchmark report |
| `GET` | `/api/public/insights` | Opt-in anonymous aggregates; 404 unless `PUBLIC_ANALYTICS=true` |
| `GET` | `/api/audit` | Audit log (admins) |
| `GET` | `/api/me` | Current user |
| `POST` | `/webhook/github` | Signed `pull_request`, `installation` events |

## Known gaps

- No service containers (databases for integration tests) in the sandbox.
- Node installs run with `--ignore-scripts`; packages that need native build steps may fail to install.
- The dashboard polls rather than streaming.
- Peak memory on Docker is sampled every 0.4 s; on Kubernetes it is read from the container's cgroup at exit when exposed (gVisor may not expose it).
- Application load metrics require a repository load-test command to emit the `__MC_LOAD__` JSON marker; plain `curl`, HTTP status-only, or unstructured command output cannot prove or calculate request latency percentiles reliably.
- No billing, usage limits per tenant, SSO beyond GitHub, or data-retention controls. Customer diffs go to Gemini, so a real offering needs a data-handling policy.

## Layout

```
cmd/mergecheck        service entrypoint
cmd/mc-eval           evaluation CLI
eval/                 labelled corpus and results
deploy/k8s            Kubernetes manifests
deploy/prometheus     alert rules
internal/config       environment configuration
internal/store        Repo interface: JSON-file and Postgres implementations, queue, audit
internal/github       REST client and GitHub App auth
internal/repocfg      .mergecheck.yml parser and validation
internal/scan         diff parser, built-in rules, gitleaks and Semgrep adapters
internal/sandbox      Backend/Session: Docker and Kubernetes
internal/ai           Gemini client, JSON-schema output
internal/pipeline     workers, stages, verdict policy, PR comment
internal/server       API, auth, webhook, health, metrics, dashboard (web/index.html)
internal/metrics      Prometheus text exposition
internal/eval         evaluation metrics
```

MIT licensed.
