package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParsePRURL(t *testing.T) {
	o, r, n, err := ParsePRURL(" https://github.com/octocat/Hello-World/pull/42/files ")
	if err != nil || o != "octocat" || r != "Hello-World" || n != 42 {
		t.Fatalf("got %q %q %d %v", o, r, n, err)
	}
	for _, bad := range []string{"", "https://gitlab.com/a/b/pull/1", "https://github.com/a/b/issues/1"} {
		if _, _, _, err := ParsePRURL(bad); err == nil {
			t.Errorf("%q should fail", bad)
		}
	}
}

func TestUpsertReviewCommentsUpdatesExistingBotSuggestion(t *testing.T) {
	var existing []map[string]any
	reviewPosts, patches := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/repos/o/r/pulls/4/comments":
			_ = json.NewEncoder(w).Encode(existing)
		case r.Method == "POST" && r.URL.Path == "/repos/o/r/pulls/4/reviews":
			var request ReviewRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode review: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			reviewPosts++
			for _, comment := range request.Comments {
				existing = append(existing, map[string]any{
					"id": 71, "body": comment.Body, "user": map[string]string{"type": "Bot"},
				})
			}
			_, _ = w.Write([]byte(`{"id":1}`))
		case r.Method == "PATCH" && r.URL.Path == "/repos/o/r/pulls/comments/71":
			var update map[string]string
			if err := json.NewDecoder(r.Body).Decode(&update); err != nil {
				t.Errorf("decode update: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			existing[0]["body"] = update["body"]
			patches++
			_, _ = w.Write([]byte(`{}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := New("token")
	client.Base = srv.URL
	request := ReviewRequest{CommitID: "abc", Event: "COMMENT", Comments: []InlineComment{{
		Path: "a.go", Line: 3, Side: "RIGHT", Marker: "<!-- mergecheck-suggestion -->",
		Body: "first suggestion\n<!-- mergecheck-suggestion -->",
	}}}
	if err := client.UpsertReviewComments(context.Background(), "o", "r", 4, request); err != nil {
		t.Fatal(err)
	}
	request.Comments[0].Body = "updated suggestion\n<!-- mergecheck-suggestion -->"
	if err := client.UpsertReviewComments(context.Background(), "o", "r", 4, request); err != nil {
		t.Fatal(err)
	}
	if reviewPosts != 1 || patches != 1 || existing[0]["body"] != request.Comments[0].Body {
		t.Fatalf("expected one review and one update, posts=%d patches=%d comments=%+v", reviewPosts, patches, existing)
	}
}
