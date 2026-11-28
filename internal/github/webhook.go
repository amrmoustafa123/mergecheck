package github

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"

	"mergecheck/internal/config"
	"mergecheck/internal/k8s"
)

// Handler processes GitHub webhook events for Pull Requests.
type Handler struct {
	webhookSecret string
	k8sClient     *k8s.Client
	k8sInitialized bool
	cfg            *config.Config
	githubClient   *Client
}

// Client handles GitHub API operations.
type Client struct {
	BaseURL    string
	APIToken   string
	HTTPClient *http.Client
}

// NewClient creates a new GitHub API client.
func NewClient(webhookSecret string) *Client {
	return &Client{
		BaseURL:    "https://api.github.com",
		APIToken:   "",
		HTTPClient: &http.Client{Timeout: 30 * time.Second},
	}
}

// NewHandler creates a new GitHub webhook handler.
func NewHandler(k8sClient *k8s.Client, k8sInitialized bool, githubClient *Client, cfg *config.Config) *Handler {
	return &Handler{
		webhookSecret: cfg.GitHubWebhookSecret,
		k8sClient:     k8sClient,
		k8sInitialized: k8sInitialized,
		cfg:           cfg,
		githubClient:  githubClient,
	}
}

// HandlePRWebhook processes incoming GitHub webhook events.
func (h *Handler) HandlePRWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	payload, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "failed to read body", http.StatusBadRequest)
		return
	}

	// Verify HMAC signature
	signature := r.Header.Get("X-Hub-Signature-256")
	if !verifySignature(payload, signature, h.webhookSecret) {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}

	eventType := r.Header.Get("X-GitHub-Event")
	log.Printf("received GitHub event: %s", eventType)

	switch eventType {
	case "ping":
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, "pong")
	case "pull_request":
		h.handlePullRequest(w, r, payload)
	default:
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, "ignored event: %s", eventType)
	}
}

// handlePullRequest processes a Pull Request webhook event.
func (h *Handler) handlePullRequest(w http.ResponseWriter, r *http.Request, payload []byte) {
	var event struct {
		Action       string `json:"action"`
		Number       int    `json:"number"`
		PullRequest  struct {
			Head struct {
				Ref string `json:"ref"`
			} `json:"head"`
			Repo struct {
				Owner struct {
					Login string `json:"login"`
				} `json:"owner"`
				Name string `json:"name"`
			} `json:"repo"`
		} `json:"pull_request"`
	}

	if err := json.Unmarshal(payload, &event); err != nil {
		http.Error(w, "invalid payload", http.StatusBadRequest)
		return
	}

	// Only act on opened, reopened, or synchronize events
	action := event.Action
	if action != "opened" && action != "reopened" && action != "synchronize" {
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, "ignored action: %s", action)
		return
	}

	pr := event.PullRequest
	jobName := fmt.Sprintf("mergecheck-pr-%d", event.Number)

	spec := k8s.JobSpec{
		JobName:           jobName,
		PRNumber:          event.Number,
		RepoOwner:         pr.Repo.Owner.Login,
		RepoName:          pr.Repo.Name,
		PRBranch:          pr.Head.Ref,
		GitHubToken:       "", // Populated from GitHub App installation token at runtime
		Image:             h.cfg.JobImage,
		ActiveDeadlineSec: h.cfg.JobActiveDeadlineSec,
		CPURequest:        h.cfg.JobCPURequest,
		CPULimit:          h.cfg.JobCPULimit,
		MemoryRequest:     h.cfg.JobMemoryRequest,
		MemoryLimit:       h.cfg.JobMemoryLimit,
	}

	ctx := r.Context()
	prNumberStr := fmt.Sprintf("%d", event.Number)
	if h.k8sInitialized && h.k8sClient != nil {
		if _, err := h.k8sClient.CreatePRJob(ctx, spec); err != nil {
			log.Printf("failed to create Job for PR #%d: %v", event.Number, err)
			// Post a comment about the failure using the GitHub client
			h.githubClient.postPRComment(prNumberStr, pr.Repo.Owner.Login, pr.Repo.Name,
				"⚠️ **Sandbox creation failed** - k8s Job could not be created. "+
					"This may be because no Kubernetes cluster is configured. "+
					"Check the MergeCheck logs for details.", "error")
		}
	} else {
		log.Printf("k8s not initialized - skipping Job creation for PR #%d", event.Number)
		// Post a comment explaining the demo mode using the GitHub client
		h.githubClient.postPRComment(prNumberStr, pr.Repo.Owner.Login, pr.Repo.Name,
			"🟡 **Demo Mode** - No Kubernetes cluster configured. "+
				"Sandbox Job creation is disabled. MergeCheck runs in demonstration mode. "+
				"Configure KUBECONFIG to enable full functionality.", "info")
	}

	// Post initial status comment on the PR using the GitHub client
	h.githubClient.postPRComment(prNumberStr, pr.Repo.Owner.Login, pr.Repo.Name,
		fmt.Sprintf("🚀 **MergeCheck pipeline started** for PR #%d. "+
			"Sandbos will be created in isolation to run tests, load benchmarks, and AI-powered analysis.", event.Number),
		"status")

	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "sandbox Job created for PR #%d", event.Number)
}

// verifySignature verifies the GitHub webhook HMAC signature.
func verifySignature(payload []byte, signature, secret string) bool {
	if signature == "" || secret == "" {
		return false
	}

	// Strip "sha256=" prefix
	sig := strings.TrimPrefix(signature, "sha256=")
	decoded, err := hex.DecodeString(sig)
	if err != nil {
		return false
	}

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	expected := mac.Sum(nil)

	return hmac.Equal(decoded, expected)
}

// postPRComment posts a comment to a GitHub Pull Request.
func (c *Client) postPRComment(prNumber, owner, repo, commentBody, contextType string) error {
	if c.APIToken == "" {
		log.Printf("GitHub API token not set - skipping comment on %s/%s", owner, repo)
		return nil
	}

	commentAPI := fmt.Sprintf("/repos/%s/%s/pulls/%s/comments", owner, repo, prNumber)
	payload := map[string]string{
		"body": commentBody,
	}

	jsonPayload, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequest("POST", c.BaseURL+commentAPI, bytes.NewReader(jsonPayload))
	if err != nil {
		return err
	}

	req.Header.Set("Authorization", "Bearer "+c.APIToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		log.Printf("Successfully posted comment to PR #%s/%s", prNumber, owner)
		return nil
	}

	body, _ := io.ReadAll(resp.Body)
	return fmt.Errorf("GitHub API error: %s (status %d)", string(body), resp.StatusCode)
}
