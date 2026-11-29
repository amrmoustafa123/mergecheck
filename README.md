# 🚀 MergeCheck - Automated AI Pull Request Security & Load-Testing Sandbox

[![Go Version](https://img.shields.io/badge/go-1.22+-blue.svg)](https://golang.org/)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Kubernetes](https://img.shields.io/badge/k8s-1.29+-blue.svg)](https://kubernetes.io/)
[![Harbor](https://img.shields.io/badge/registry-harbor-blue.svg)](https://goharbor.io/)

## Overview

MergeCheck is an Automated AI Pull Request Security & Load-Testing Sandbox written in Go, hosted on your k3s cluster (e.g., at `mergecheck.amr.csproject.org`).

## 📖 The Pitch

> "An automated AI code reviewer that spins up an isolated cloud sandbox for every GitHub Pull Request, stress-tests it with real traffic and security checks, and blocks bugs or performance regressions before they reach production."

## 🎯 Why MergeCheck Stands Out

MergeCheck is an enterprise-grade automated AI PR security and load-testing sandbox that demonstrates real-world DevOps and AI integration skills. Below are the key differentiators that make it a standout portfolio project:

| differentiator | what it demonstrates |
|----------------|----------------------|
| **Beyond LLM Wrappers** | Instead of superficial LLM integrations, MergeCheck executes PR code in isolated Kubernetes Jobs with real runtime behavior, providing measurable evidence for AI review |
| **Ephemeral Sandbox Architecture** | Each PR spins up a short-lived, isolated Kubernetes Job with strict resource limits (`cap_drop: ALL`, non-root UID 1000, CPU/memory cgroups, 60-second timeout) — demonstrating production-grade container security and orchestration |
| **Full-Stack Observability** | Collects p95/p99 latency, request throughput, peak memory usage, and security findings — showing complete monitoring and metrics skills |
| **AI-Enhanced Review Workflow** | Integrates Google Gemini AI with structured JSON output (APPROVE/BLOCK verdicts with line-level bug explanations) — combining Go systems programming with AI prompt engineering |
| **Production-Ready Deployment** | Deployable on k3s with Traefik Ingress, cert-manager, Harbor registry, and GitHub Actions runner — covering the full DevOps stack recruiters look for |
| **Recruiter-Friendly Dashboard** | Web dashboard at `http://localhost:8080` allows anyone to paste a GitHub PR link and watch the full pipeline execute step by step — making it easy for recruiters to understand the value |
| **Conventional Commits & CI/CD** | Enforces commit message standards with commitlint, auto-generates changelogs, and builds/releases binaries and Docker images — showing professional software engineering practices |

## 🏗️ How It Works

```
┌─────────────────┐      ┌──────────────────┐      ┌─────────────────┐
│   GitHub PR     │      │   MergeCheck     │      │   Kubernetes    │
│   (Trigger)     │─────▶│   Control Plane  │─────▶│   Ephemeral Job │
│                 │      │   (Go + AI)      │      │   (Sandbox)     │
└─────────────────┘      └──────────────────┘      └─────────────────┘
                                           │
                                           ▼
                              ┌─────────────────────┐
                              │   Load & Security   │
                              │   Testing + AI      │
                              │   Verdict (Gemini)  │
                              └─────────────────────┘
                                           │
                                           ▼
                              ┌─────────────────────┐
                              │   GitHub PR Comment │
                              │   (APPROVE/BLOCK)   │
                              └─────────────────────┘
```

### Pipeline Stages

1. **Trigger**: Receives GitHub PR webhook or manual PR URL from web dashboard
2. **Ephemeral Sandbox**: Creates a short-lived, isolated Kubernetes Job (`batch/v1`) with:
   - `cap_drop: ALL` (no Linux capabilities)
   - Non-root user (UID 1000)
   - Strict CPU/memory cgroup limits
   - `activeDeadlineSeconds: 60` (auto-terminates after 60 seconds)
3. **Load & Security Probe**: Concurrent HTTP load testing measuring p95/p99 latency, error rate, memory spikes; scans for hardcoded secrets and unsafe endpoints
4. **AI Verdict**: Feeds PR diff + runtime metrics + container logs into Gemini via structured JSON output; returns `APPROVE` or `BLOCK` verdict with line-level bug explanations
5. **GitHub Integration**: Optionally posts the report directly onto the GitHub PR as a comment

## 🚀 Quick Start

### Prerequisites

- Kubernetes cluster (k3s recommended)
- Traefik Ingress with cert-manager (Let's Encrypt)
- GitHub App or webhook secret
- Gemini API key (for AI verdicts)
- Harbor registry (for Docker images)

### Installation

#### 1. Clone the repository
```bash
git clone https://github.com/oceansync/mergecheck.git
cd mergecheck
```

#### 2. Copy environment configuration
```bash
cp .env.example .env
# Edit .env with your credentials
```

#### 3. Build and push Docker image to Harbor
```bash
# Build the Docker image
docker build -t mergecheck/mergecheck:latest .

# Tag for Harbor
docker tag mergecheck/mergecheck:latest harbor.amr.csproject.org/library/mergecheck:latest

# Login to Harbor (use port-forward if direct login fails)
kubectl port-forward svc/harbor-registry 5000:5000 -n harbor &
docker login http://localhost:5000  # admin / Harbor12345

# Push the image
docker push harbor.amr.csproject.org/library/mergecheck:latest
```

#### 4. Deploy to k3s
```bash
kubectl apply -f k8s/deployment.yaml
kubectl apply -f k8s/ingress.yaml

# Verify deployment
kubectl get pods -n default
kubectl get svc -n default
kubectl get ingressroute -n default
```

### Environment Variables

| Variable | Description | Default |
|----------|-------------|---------|
| `PORT` | HTTP server port | `8080` |
| `NAMESPACE` | Kubernetes namespace | `default` |
| `GITHUB_WEBHOOK_SECRET` | GitHub webhook HMAC secret | Required |
| `GEMINI_API_KEY` | Google Gemini API key | Required |
| `GITHUB_APP_ID` | GitHub App ID | Required |
| `GITHUB_APP_PRIVATE_KEY` | GitHub App private key | Required |
| `JOB_IMAGE` | Sandbox container image | `mergecheck/sandbox:latest` |
| `JOB_ACTIVE_DEADLINE_SEC` | Job timeout in seconds | `60` |
| `DASHBOARD_URL` | Public dashboard URL | `https://mergecheck.amr.csproject.org` |

## 📊 Architecture

```
┌─────────────────┬─────────────────┬─────────────────────────┐
│   Web Dashboard │   Go Control    │   Kubernetes Cluster    │
│   (React + Go)  │   Plane (Go)    │   (k3s + Traefik)       │
│                 │                 │                         │
│  • PR Submission│  • Webhook      │  • Ephemeral Jobs       │
│  • Results View │  • GitHub API   │  • Load Testing         │
│  • Status API   &  • LLM Integration &  • Security Scanning   │
│                 │                 │  • Resource Limits      │
└─────────────────┴─────────────────┴─────────────────────────┘
```

## 🔒 Security

- **Sandboxed Execution**: Every PR runs in an isolated Kubernetes Job with `cap_drop: ALL`, non-root user, and resource limits
- **Time-Boxed Execution**: All jobs have `activeDeadlineSeconds: 60` to prevent runaway processes
- **No Privilege Escalation**: Containers run with `allowPrivilegeEscalation: false` and `seccompProfile: RuntimeDefault`
- **Secret Management**: GitHub webhook secrets and Gemini API keys stored in Kubernetes Secrets

## 📈 Metrics Collected

| Metric | Description |
|--------|-------------|
| p95/p99 Latency | Request latency percentiles under load |
| Requests/sec | Throughput during load testing |
| Error Rate | Percentage of failed requests |
| Peak Memory | Maximum memory usage during execution |
| Security Findings | Hardcoded secrets, unsafe endpoints, eval() usage |

## 🤖 AI Verdict

MergeCheck feeds three signals into Gemini:

1. **PR Code Diff** - The actual code changes
2. **Runtime Metrics** - p99 latency, req/sec, peak RAM
3. **Container Logs** - stdout/stderr from the sandbox

The AI returns a structured verdict (`APPROVE` or `BLOCK`) with performance numbers and line-level bug explanations.

## 🔄 CI/CD Pipeline

```yaml
# .github/workflows/ci.yml
- test: go test ./...
- build: go build ./cmd/mergecheck
- docker: Build and push Docker image
- snyk: Security vulnerability scan
```

## 🏃 Running Locally

```bash
# 1. Build the Go binary
go build -o mergecheck ./cmd/mergecheck

# 2. Start the server
./mergecheck

# The server will be available at http://localhost:8080
# - Health check: http://localhost:8080/healthz
# - Dashboard: Open http://localhost:8080 in your browser
# - API: POST http://localhost:8080/api/pr to submit a PR

# For development with auto-reload, use air or go run:
# go run ./cmd/mergecheck
```

## 📁 Project Structure

```
mergecheck/
├── cmd/mergecheck/          # Go application entry point
│   └── main.go
├── internal/                # Internal packages
│   ├── config/              # Environment configuration
│   ├── github/              # GitHub webhook handling
│   ├── k8s/                 # Kubernetes Job management
│   ├── loadtest/            # HTTP load testing
│   ├── security/            # SAST security scanning
│   └── ai/                  # Gemini AI verdict engine
├── web/                     # Web dashboard (HTML + React)
│   └── index.html
├── k8s/                     # Kubernetes manifests
│   ├── deployment.yaml
│   ├── service.yaml
│   ├── ingress.yaml
│   └── mergecheck-job.yaml
├── .github/workflows/       # CI/CD pipelines
│   ├── ci.yml
│   ├── lint.yml
│   └── release.yml
├── Dockerfile               # Multi-stage Docker build
├── go.mod                   # Go module definition
├── .env.example             # Environment configuration template
├── .gitignore               # Git ignore rules
└── README.md                # This file
```

## 🤝 Contributing

1. Fork the repository
2. Create your feature branch (`git checkout -b feature/amazing-feature`)
3. Commit your changes (`git commit -m 'Add some amazing feature'`)
4. Push to the branch (`git push origin feature/amazing-feature`)
5. Open a Pull Request

## 📄 License

This project is licensed under the MIT License - see the [LICENSE](LICENSE) file for details.

## 🙏 Acknowledgments

- Built on experience from Nokia internship reviewing AI-generated code
- Uses Gemini AI for structured code review
- Built with Go, Kubernetes, Traefik, and Harbor

## 🏢 Project Strucuture

### Conventional Commits
This project enforces [Conventional Commits](https://conventionalcommits.org/) specification. All commit messages must follow the format:
```
<type>(<scope>): <description>

[type]: [feat|fix|docs|style|refactor|perf|test|build|ci|chore|revert]
(scope): optional scope for categorizing the change
description: concise description of the change

### Types:
- **feat** - New feature
- **fix** - Bug fix
- **docs** - Documentation changes
- **style** - Code style formatting (missing semi-colons, formatting)
- **refactor** - Code refactoring
- **perf** - Performance improvement
- **test** - Adding missing tests
- **build** - Build/fetch dependencies
- **ci** - CI configuration changes
- **chore** - Other changes that don't modify src or test files
- **revert** - Revert a previous commit

### Tooling
- **commitlint** - Lints commit messages against `@commitlint/config-conventional`
- **cz-conventional-changelog** - Commitizen adapter for conventional commit prompts

### 📊 Diagrams

#### Architecture Diagram
For the full architecture diagram, see `docs/architecture.mmd` which illustrates the complete flow from Git PR triggers through the Go control plane, Kubernetes ephemeral jobs, AI analysis, and GitHub integration.

#### State Diagram
For the state diagram showing the complete PR processing workflow, see `docs/state-diagram.mmd` which visualizes the states from idle through PR submission, sandbox creation, load testing, security scanning, AI verdict, and results posting.
- **conventional-changelog** - Generates changelog from commit history

### CI/CD Pipeline
The GitHub Actions workflows enforce conventional commits and auto-generate releases:

```yaml
# .github/workflows/lint.yml
- Verify conventional commits using commitlint

# .github/workflows/release.yml
- Generate Changelog using conventional-changelog
- Create GitHub Release with auto-generated release notes
- Build and push Docker image to Harbor registry
```

### Auto Versioning & Changelog
- Uses [Semantic Versioning](https://semver.org/)
- **goreleaser** (recommended) for release management
- `conventional-changelog` generates CHANGELOG.md from commit messages
- Releases triggered on `v*` tags
- Release body auto-populated with "What's Changed" section

### Release Workflow
1. Developer makes a conventional commit (`git cz` or `git commit -m "feat: add feature"`)
2. Commit is linted by commitlint in CI
3. Tag a release: `git tag v1.0.0 && git push origin v10.0.0`
4. GitHub Actions triggers release workflow
5. Auto-generated changelog and release notes
6. Binary and Docker image published

### Local Development
```bash
# Conventional commit prompt
npx cz

# Lint commits
npx commitlint --from-last-tag

# Generate changelog
npx conventional-changelog -p angular -i CHANGELOG.md -s -r 0

# Build
go build -o mergecheck ./cmd/mergecheck

# Run locally
./mergecheck
```
