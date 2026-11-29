# 🚀 MergeCheck - Automated AI Pull Request Security & Load-Testing Sandbox

[![Go Version](https://img.shields.io/badge/go-1.22+-blue.svg)](https://golang.org/)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Kubernetes](https://img.shields.io/badge/k8s-1.29+-blue.svg)](https://kubernetes.io/)
[![Harbor](https://img.shields.io/badge/registry-harbor-blue.svg)](https://goharbor.io/)

## 💡 Mission

MergeCheck is an enterprise-grade automated AI Pull Request security and load-testing sandbox written in Go, hosted on your k3s cluster (e.g., at `mergecheck.amr.csproject.org`). It spins up isolated cloud sandboxes for every GitHub Pull Request, stress-tests with real traffic and security checks, and blocks bugs or performance regressions before they reach production.

## 🎯 Why MergeCheck Stands Out

MergeCheck demonstrates real-world DevOps and AI integration skills that recruiters and technical engineers value:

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

### Architecture Diagram

```mermaid
flowchart TB
    title[MergeCheck Platform]
    
    %% === USER INPUT LAYER ===
    subgraph USER_INPUT["User Input Layer"]
        direction LR
        PR_URL[PR URL Input]
        DASHBOARD[Web Dashboard\nhttp://localhost:8080]
        GIT_HOOK[GitHub Webhook\nPR Event Trigger]
    end
    
    %% === GO CONTROL PLANE ===
    subgraph CONTROL_PLANE["Go Control Plane\n(main.go HTTP Server)"]
        direction LR
        ROUTER[HTTP Router\nmux.HandleFunc()]
        CONFIG[config.Load\nENV configuration]
        K8S_CLIENT[k8s.Client\nKubernetes API client]
        GH_CLIENT[github.Client\nGitHub API client]
        MIDDLEWARE[Middleware\nLogging, health checks]
        SERVER[http.Server\nPort 8080 with timeouts]
    end
    
    %% === KUBERNETES CLUSTER ===
    subgraph K8S_CLUSTER["Kubernetes Cluster\nk3s + Traefik + cert-manager"]
        direction LR
        NAMESPACE[Namespace\n(default)]
        JOB_SANDBOX[Ephemeral Job\nbatch/v1]\n- cap_drop: ALL\n- non-root UID 1000\n- CPU: 100m/500m\n- Memory: 128Mi/512Mi\n- activeDeadlineSeconds: 60]
        INGRESS[Traefik Ingress\nSSL/TLS routing]
        SERVICE[Service\nInternal cluster communication]
        CERT_MANAGER[cert-manager\nLet's Encrypt certificates]
        HARBOR[Harbor Registry\nDocker image storage]
    end
    
    %% === AI & PROCESSING PIPELINE ===
    subgraph AI_PIPELINE["AI & Processing Pipeline"]
        direction LR
        LOAD_TEST[Load Testing\np95/p99 latency, req/sec, memory]
        SECURITY_SCAN[Security SAST\nHardcoded secrets, unsafe endpoints]
        GEMINI_AI[Google Gemini AI\ngemini-3.1-flash-lite]
        STRUCTURED_JSON[Structured JSON Output\nAPPROVE/BLOCK verdict]
    end
    
    %% === GITHUB INTEGRATION ===
    subgraph GITHUB_INTEGRATION["GitHub Integration"]
        direction LR
        PR_COMMENT[PR Comment\nAPPROVE/BLOCK\nGitHub API post]
        STATUS_API[GitHub Status API\nPR status update]
    end
    
    %% === CONNECTIONS/FLOW ===
    GIT_HOOK -->|webhook event| CONTROL_PLANE
    DASHBOARD -->|POST /api/pr| CONTROL_PLANE
    CONTROL_PLANE -->|config| CONFIG
    CONTROL_PLANE -->|K8s client| K8S_CLUSTER
    CONTROL_PLANE -->|GitHub client| GITHUB_INTEGRATION
    CONTROL_PLANE -->|/webhook/github| GITHUB_INTEGRATION
    CONTROL_PLANE -->|/api/pr| submit PR handler
    
    %% Sandbox creation flow
    K8S_CLIENT -->|create Job| JOB_SANDBOX
    JOB_SANDBOX -->|executes code| LOAD_TEST
    JOB_SANDBOX -->|container logs| SECURITY_SCAN
    JOB_SANDBOX -->|stdout/stderr| GEMINI_AI
    
    %% AI verdict flow
    GEMINI_AI -->|PR diff + metrics + logs| STRUCTURED_JSON
    STRUCTURED_JSON -->|verdict| GITHUB_INTEGRATION
    STRUCTURED_JSON -->|performance numbers| GITHUB_INTEGRATION
    
    %% Comment posting
    GITHUB_INTEGRATION -->|PR comment| title
    
    style USER_INPUT fill:#0f172a, stroke:#3b82f6, color:#f8fafc
    style CONTROL_PLANE fill:#1e293b, stroke:#3b82f6, color:#f8fafc
    style K8S_CLUSTER fill:#0f172a, stroke:#ef4444, color:#f8fafc
    style AI_PIPELINE fill:#1e293b, stroke:#8b5cf6, color:#f8fafc
    style GITHUB_INTEGRATION fill:#0f172a, stroke:#10b981, color:#f8fafc
```

### 🔄 Detailed Pipeline Execution

| Step | What Happens | Technologies |
|------|-------------|------------|
| **1. Trigger** | PR webhook received or manual URL submitted via dashboard | GitHub webhook, HTTP POST /api/pr |
| **2. Ephemeral Sandbox** | Kubernetes Job created with strict security constraints | `cap_drop: ALL`, non-root UID 1000, CPU/memory cgroups, 60s timeout |
| **3. Load Testing** | Concurrent HTTP load generated against sandbox endpoint | Go HTTP client, p95/p99 latency, requests/sec, peak memory |
| **4. Security Scan** | Static analysis for hardcoded secrets and unsafe endpoints | Go-based SAST scanner |
| **5. AI Verdict** | PR diff + runtime metrics + container logs fed to Gemini | Google Gemini API, structured JSON output |
| **6. GitHub Integration** | verdict posted as PR comment + status update | GitHub API, comment with APPROVE/BLOCK and bug explanations |

### 📦 Sandbox Execution Details

**Container Configuration:**
- `cap_drop: ALL` — No Linux capabilities retained
- `runAsUser: 1000` — Non-root user
- `resources.limits`: CPU 500m, Memory 512Mi
- `resources.requests`: CPU 100m, Memory 128Mi
- `activeDeadlineSeconds: 60` — Auto-terminates after 60 seconds
- `allowPrivilegeEscalation: false`
- `seccompProfile: RuntimeDefault`

**Resource Monitoring:**
- Standard output/stderr captured for AI analysis
- Metrics exposed via HTTP for load testing
- Error rate and latency measured per endpoint

### 🤖 AI Verdict Format

The Gemini AI returns a structured JSON verdict:

```json
{
  "verdict": "APPROVE" | "BLOCK",
  "performance": {
    "p99_latency_ms": 125,
    "requests_per_sec": 45.2,
    "peak_memory_mb": 45.0
  },
  "security_findings": [
    "Hardcoded API key detected at line 42",
    "Unsafe eval() usage at line 15"
  ],
  "bug_explanations": [
    {
      "line": 42,
      "message": "API key committed to source code",
      "severity": "high"
    },
    {
      "line": 15,
      "message": "Input evaluation without sanitization",
      "severity": "medium"
    }
  ]
}
```

### 📈 Output to GitHub PR

When the pipeline completes, a comment is posted to the GitHub PR containing:

- **Verdict badge**: APPROVE (green) or BLOCK (red)
- **Performance metrics**: p99 latency, throughput, memory usage
- **Security findings**: List of detected issues with line references
- **AI comments**: Line-level bug explanations and remediation advice
- **Execution summary**: Link to logs and resource usage metrics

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
git clone https://github.com/novo-org/mergecheck.git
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

### 🏃 Running Locally

```bash
# Build the Go binary
go build -o mergecheck ./cmd/mergecheck

# Start the server
./mergecheck

# The server will be available at http://localhost:8080
# - Health check: http://localhost:8080/healthz
# - Dashboard: Open http://localhost:8080 in your browser
# - API: POST http://localhost:8080/api/pr to submit a PR

# For development with auto-reload:
go run ./cmd/mergecheck
```

## 📊 Diagrams

### Architecture Diagram

For the complete architecture flow diagram, see the `docs/architecture.mmd` file which illustrates the system flow from Git PR triggers through the Go control plane, Kubernetes ephemeral jobs, AI analysis, and GitHub integration.

### State Transition Diagram

For the state transition diagram visualizing the PR processing workflow, see `docs/state-diagram.mmd` which shows the states from idle through PR submission, sandbox creation, load testing, security scanning, AI verdict, and results posting.

## 📁 Project Structure

```text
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
├── CHANGELOG.md             # Keep a Changelog format
└── README.md                # This file
```

## 🤝 Contributing

1. Fork the repository
2. Create your feature branch (`git checkout -b feature/amazing-feature`)
3. Commit your changes using conventional commits format
4. Push to the branch (`git push origin feature/amazing-feature`)
5. Open a Pull Request

## 📄 License

This project is licensed under the MIT License - see the [LICENSE](LICENSE) file for details.

## 🙏 Acknowledgments

- Built on experience from Nokia internship reviewing AI-generated code
- Uses Gemini AI for structured code review
- Built with Go, Kubernetes, Traefik, and Harbor

## 📞 Contact

**Your Name** - [your-email@example.com](mailto:your-email@example.com)

**Project Link**: [https://github.com/novo-org/mergecheck](https://github.com/novo-org/mergecheck)

**Dashboard**: [http://localhost:8080](http://localhost:8080) (local development)
