Project 2 (MergeCheck) is an Automated AI Pull Request Security & Load-Testing Sandbox written in Go and hosted on your k3s cluster (e.g., at mergecheck.deni.ftp.sh).

**✅ Current Status: Dashboard is accessible at https://mergecheck.deni.ftp.sh**

1. The 1-Sentence Recruiter Pitch

"An automated AI code reviewer that spins up an isolated cloud sandbox for every GitHub Pull Request, stress-tests it with real traffic and security checks, and blocks bugs or performance regressions before they reach production."

2. Why It Helps You Stand Out

• Builds directly on your Nokia internship: On your resume, you highlighted catching 15% of subtle bugs while reviewing AI-generated code. MergeCheck turns that exact real-world engineering experience into a live, automated product.
• Goes far beyond "LLM API wrappers": Instead of just pasting a Git diff into an LLM and asking "is this code good?", your Go orchestrator actually executes the PR code inside an ephemeral, locked-down Kubernetes Job, measures real latency/memory/security behavior, and feeds hard runtime evidence into the AI.
• Easy for recruiters to test: On your live dashboard (mergecheck.deni.ftp.sh), a recruiter can paste any public GitHub PR link (or click a pre-loaded sample PR) and watch the live pipeline execute step by step.

3. How It Works Under the Hood (Go + K8s + AI)

1. Trigger (Webhook or Live Web UI):
   • Receives a GitHub Pull Request event (or a manual PR URL submitted on your web dashboard).
2. Ephemeral Sandbox Execution (k8s.io/api/batch/v1):
   • Your Go control plane dynamically creates a short-lived, isolated Kubernetes Job (cap_drop: ALL, non-root user, strict CPU/memory cgroup limits, activeDeadlineSeconds: 60) that clones the PR branch and runs its test suite / HTTP server.
3. Automated Load & Security Probe:
   • A lightweight Go worker hits the ephemeral sandbox container with concurrent HTTP load (measuring p95/p99 latency, error rate, and memory spikes) and scans for common security issues (hardcoded secrets, unsafe endpoints).
4. Execution-Grounded AI Verdict:
   • Your Go service feeds three real signals into Gemini (via structured JSON output):
     1. The PR code diff
     2. Real benchmark metrics (p99 latency, req/sec, peak RAM)
     3. Container stdout/stderr logs
   • The AI returns a structured verdict (APPROVE or BLOCK) with exact performance numbers and line-level bug explanations—and optionally posts the report straight onto the GitHub PR as a comment.

4. How It Fits Into Your Current k3s Setup

• Same VPS, Same Cluster: Runs right alongside OpsPilot on your k3s cluster under a second subdomain (mergecheck.deni.ftp.sh), using your existing Traefik Ingress, cert-manager (letsencrypt-prod), and self-hosted GitHub Actions runner.
• Resume Bullet Point You Can Write Once Built:
"Engineered MergeCheck, a distributed PR verification sandbox in Go and Kubernetes (batch/v1 Jobs) that isolates untrusted code changes, runs automated concurrent load benchmarks, and feeds runtime telemetry + code diffs into a structured LLM pipeline to block regressions pre-merge."

5. GitHub Actions Self-Hosted Runner

The repository includes a self-hosted GitHub Actions runner installed at `/home/novo/actions-runner/`. Workflows are configured to use `runs-on: self-hosted`, enabling local CI/CD execution within your k3s cluster environment.

6. Quick Start

```bash
# Deploy to k3s
kubectl apply -f k8s/deployment.yaml
kubectl apply -f k8s/ingress.yaml

# Check dashboard
# Access at: https://mergecheck.deni.ftp.sh

# Run locally
./mergecheck

# Submit a PR via the dashboard at https://mergecheck.deni.ftp.sh
```

Would you like to:
• Finish fixing the OpsPilot UI (web/index.html) first so Project 1 is 100% polished, or
• Scaffold additional features for MergeCheck next?
README_UPDATED
