package ai

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Verdict is the structured AI response for a PR review.
type Verdict struct {
	Decision         string   `json:"decision"` // "APPROVE" or "BLOCK"
	Confidence       float64  `json:"confidence"`
	Summary          string   `json:"summary"`
	PerformanceNotes []string `json:"performance_notes"`
	BugExplanations  []string `json:"bug_explanations"`
	LineLevelIssues  []struct {
		File  string `json:"file"`
		Line  int    `json:"line"`
		Issue string `json:"issue"`
		Fix   string `json:"fix"`
	} `json:"line_level_issues"`
}

// Engine feeds execution evidence into Gemini and returns a structured verdict.
type Engine struct {
	apiKey string
	model  string
	client *http.Client
}

// NewVerdictEngine creates an AI verdict engine.
func NewVerdictEngine(apiKey, model string) *Engine {
	return &Engine{
		apiKey: apiKey,
		model:  model,
		client: &http.Client{Timeout: 60 * time.Second},
	}
}

// ReviewPR sends the PR diff, load test metrics, and security findings to Gemini
// and returns a structured APPROVE/BLOCK verdict.
func (e *Engine) ReviewPR(diff string, metrics map[string]interface{}, securityFindings []map[string]interface{}, logs string) (*Verdict, error) {
	if e.apiKey == "" {
		// Fallback: return a deterministic local verdict when no API key is configured
		return &Verdict{
			Decision:   "APPROVE",
			Confidence: 0.5,
			Summary:    "No Gemini API key configured - defaulting to APPROVE for local testing",
		}, nil
	}

	payload := map[string]interface{}{
		"model": e.model,
		"contents": []map[string]interface{}{
			{
				"parts": []map[string]interface{}{
					{
						"text": fmt.Sprintf(
							`You are a code review AI. Analyze this Pull Request using execution evidence:
DIFF: %s
METRICS: %v
SECURITY_FINDINGS: %v
LOGS: %s
Return a JSON verdict with fields: decision (APPROVE or BLOCK), confidence (0-1), summary, performance_notes, bug_explanations, line_level_issues (array of {file, line, issue, fix}).`,
							diff, metrics, securityFindings, logs,
						),
					},
				},
			},
		},
		"generation_config": map[string]interface{}{
			"temperature":     0.1,
			"maxOutputTokens": 2048,
		},
	}

	body, _ := json.Marshal(payload)
	url := fmt.Sprintf("https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent?key=%s", e.model, e.apiKey)

	req, err := http.NewRequest("POST", url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := e.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("calling Gemini: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Gemini API error: %s", string(respBody))
	}

	var parsed struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return nil, fmt.Errorf("parsing Gemini response: %w", err)
	}

	if len(parsed.Candidates) == 0 || len(parsed.Candidates[0].Content.Parts) == 0 {
		return nil, fmt.Errorf("no candidates in Gemini response")
	}

	text := parsed.Candidates[0].Content.Parts[0].Text
	return parseVerdict(text)
}

// parseVerdict extracts the JSON verdict from Gemini's response text.
func parseVerdict(text string) (*Verdict, error) {
	// Strip markdown code fences if present
	text = stripCodeFences(text)

	var v Verdict
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		return nil, fmt.Errorf("parsing verdict JSON: %w", err)
	}
	return &v, nil
}

func stripCodeFences(text string) string {
	text = strings.TrimSpace(text)
	text = strings.TrimPrefix(text, "```json")
	text = strings.TrimPrefix(text, "```")
	text = strings.TrimSuffix(text, "```")
	return strings.TrimSpace(text)
}
