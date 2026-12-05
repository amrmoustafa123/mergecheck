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
	var posted []ReviewRequest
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
			posted = append(posted, request)
			for _, comment := range request.Comments {
				existing = append(existing, map[string]any{
					"id": 71, "body": comment.Body, "path": comment.Path, "line": comment.Line,
					"user": map[string]string{"type": "Bot"},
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
	request := ReviewRequest{CommitID: "abc", Comments: []InlineComment{{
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
	if reviewPosts != 1 || patches != 1 || existing[0]["body"] != request.Comments[0].Body ||
		len(posted[0].Comments) != 1 {
		t.Fatalf("expected one review and one update, posts=%d patches=%d comments=%+v", reviewPosts, patches, existing)
	}
}

func TestUpsertReviewCommentsSubmitsSummaryWithoutNewInlineComments(t *testing.T) {
	const marker = "<!-- mergecheck-suggestion -->"
	reviewPosts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/repos/o/r/pulls/4/comments":
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"id": 71, "body": "same suggestion\n" + marker, "path": "a.go", "line": 3,
				"user": map[string]string{"type": "Bot"},
			}})
		case r.Method == "POST" && r.URL.Path == "/repos/o/r/pulls/4/reviews":
			var request ReviewRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode review: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			reviewPosts++
			if request.Body != "Blocking issues remain" || request.Event != "REQUEST_CHANGES" || len(request.Comments) != 0 {
				t.Errorf("summary review was not preserved: %+v", request)
			}
			_, _ = w.Write([]byte(`{"id":1}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := New("token")
	client.Base = srv.URL
	request := ReviewRequest{
		CommitID: "abc", Body: "Blocking issues remain", Event: "REQUEST_CHANGES",
		Comments: []InlineComment{{Path: "a.go", Line: 3, Side: "RIGHT", Marker: marker, Body: "same suggestion\n" + marker}},
	}
	if err := client.UpsertReviewComments(context.Background(), "o", "r", 4, request); err != nil {
		t.Fatal(err)
	}
	if reviewPosts != 1 {
		t.Fatalf("expected summary review to be submitted, got %d posts", reviewPosts)
	}
}

func TestUpsertReviewCommentsPaginatesAndUpdatesDuplicateMarkers(t *testing.T) {
	const marker = "<!-- mergecheck-suggestion -->"
	getPages, patches, posts := 0, 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/repos/o/r/pulls/4/comments":
			getPages++
			var comments []map[string]any
			if r.URL.Query().Get("page") == "6" {
				comments = []map[string]any{
					{"id": 701, "body": "old\n" + marker, "path": "a.go", "line": 3, "user": map[string]string{"type": "Bot"}},
					{"id": 702, "body": "older\n" + marker, "path": "a.go", "line": 3, "user": map[string]string{"type": "Bot"}},
				}
			} else {
				for i := 0; i < 100; i++ {
					comments = append(comments, map[string]any{
						"id": i + 1, "body": "human comment", "user": map[string]string{"type": "User"},
					})
				}
			}
			_ = json.NewEncoder(w).Encode(comments)
		case r.Method == "PATCH" && (r.URL.Path == "/repos/o/r/pulls/comments/701" || r.URL.Path == "/repos/o/r/pulls/comments/702"):
			patches++
			_, _ = w.Write([]byte(`{}`))
		case r.Method == "POST" && r.URL.Path == "/repos/o/r/pulls/4/reviews":
			posts++
			_, _ = w.Write([]byte(`{"id":1}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := New("token")
	client.Base = srv.URL
	request := ReviewRequest{Comments: []InlineComment{{
		Path: "a.go", Line: 3, Side: "RIGHT", Marker: marker, Body: "new\n" + marker,
	}}}
	if err := client.UpsertReviewComments(context.Background(), "o", "r", 4, request); err != nil {
		t.Fatal(err)
	}
	if getPages != 6 || patches != 2 || posts != 0 {
		t.Fatalf("expected paginated duplicate updates without a new review, pages=%d patches=%d posts=%d", getPages, patches, posts)
	}
}

func TestUpsertReviewCommentsDistinguishesSameMarkerByLocation(t *testing.T) {
	const marker = "<!-- mergecheck-suggestion -->"
	patched := map[string]string{}
	reviewPosts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/repos/o/r/pulls/4/comments":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": 71, "body": "old first\n" + marker, "path": "a.go", "line": 3, "user": map[string]string{"type": "Bot"}},
				{"id": 72, "body": "old second\n" + marker, "path": "b.go", "line": 7, "user": map[string]string{"type": "Bot"}},
			})
		case r.Method == "PATCH":
			var update map[string]string
			if err := json.NewDecoder(r.Body).Decode(&update); err != nil {
				t.Errorf("decode update: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			patched[r.URL.Path] = update["body"]
			_, _ = w.Write([]byte(`{}`))
		case r.Method == "POST" && r.URL.Path == "/repos/o/r/pulls/4/reviews":
			reviewPosts++
			_, _ = w.Write([]byte(`{"id":1}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := New("token")
	client.Base = srv.URL
	request := ReviewRequest{Comments: []InlineComment{
		{Path: "a.go", Line: 3, Marker: marker, Body: "new first\n" + marker},
		{Path: "b.go", Line: 7, Marker: marker, Body: "new second\n" + marker},
	}}
	if err := client.UpsertReviewComments(context.Background(), "o", "r", 4, request); err != nil {
		t.Fatal(err)
	}
	if reviewPosts != 0 || len(patched) != 2 ||
		patched["/repos/o/r/pulls/comments/71"] != request.Comments[0].Body ||
		patched["/repos/o/r/pulls/comments/72"] != request.Comments[1].Body {
		t.Fatalf("same marker must update comments by location, posts=%d patches=%v", reviewPosts, patched)
	}
}

func TestUpsertReviewCommentsSkipsEmptyCommentReview(t *testing.T) {
	reviewPosts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/repos/o/r/pulls/4/comments":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": 71, "body": "suggestion already applied\n<!-- mergecheck-suggestion -->",
					"path": "a.go", "line": 3, "user": map[string]string{"type": "Bot"}},
			})
		case r.Method == "POST" && r.URL.Path == "/repos/o/r/pulls/4/reviews":
			reviewPosts++
			w.WriteHeader(http.StatusUnprocessableEntity)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := New("token")
	client.Base = srv.URL
	request := ReviewRequest{
		CommitID: "abc",
		Event:    "COMMENT",
		Comments: []InlineComment{{
			Path: "a.go", Line: 3, Side: "RIGHT", Marker: "<!-- mergecheck-suggestion -->",
			Body: "suggestion already applied\n<!-- mergecheck-suggestion -->",
		}},
	}
	if err := client.UpsertReviewComments(context.Background(), "o", "r", 4, request); err != nil {
		t.Fatal(err)
	}
	if reviewPosts != 0 {
		t.Fatalf("empty comment review should be skipped, got %d review posts", reviewPosts)
	}
}
