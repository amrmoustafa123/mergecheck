package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReviewSendsSystematicBugReviewInstructions(t *testing.T) {
	var request struct {
		SystemInstruction struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"systemInstruction"`
		Contents []struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"contents"`
		GenerationConfig struct {
			Temperature float64 `json:"temperature"`
		} `json:"generationConfig"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode review request: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"{\"verdict\":\"BLOCK\",\"summary\":\"Found a defect.\",\"comments\":[]}"}]}}]}`))
	}))
	defer server.Close()

	client := New("test-key", "test-model")
	client.Endpoint = server.URL
	client.HTTP = server.Client()
	if _, err := client.Review(context.Background(), Input{Title: "change", AnnotatedDiff: "12 + changed behavior"}); err != nil {
		t.Fatalf("Review() error = %v", err)
	}

	if len(request.SystemInstruction.Parts) == 0 {
		t.Fatal("review system instructions were not sent")
	}
	instructions := request.SystemInstruction.Parts[0].Text
	for _, phrase := range []string{
		"Review every changed file",
		"trace important data and control flow",
		"realistic edge cases",
		"concrete triggering scenario and its consequence",
		"Do not reveal private chain-of-thought",
	} {
		if !strings.Contains(instructions, phrase) {
			t.Errorf("system instructions do not include %q", phrase)
		}
	}
	if len(request.Contents) == 0 || !strings.Contains(request.Contents[0].Parts[0].Text, "12 + changed behavior") {
		t.Fatal("annotated diff was not sent to reviewer")
	}
	if request.GenerationConfig.Temperature != 0.1 {
		t.Errorf("temperature = %v, want 0.1", request.GenerationConfig.Temperature)
	}
}

func TestParse(t *testing.T) {
	r, err := parse(`{"verdict":"block","summary":"x","comments":[{"file":"a.go","line":3,"severity":"weird","message":"m"}]}`)
	if err != nil || r.Verdict != "BLOCK" || r.Comments[0].Severity != "low" {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := parse(`{"verdict":"MAYBE"}`); err == nil {
		t.Fatal("invalid verdict accepted")
	}
	if _, err := parse(`nope`); err == nil {
		t.Fatal("invalid json accepted")
	}
}
