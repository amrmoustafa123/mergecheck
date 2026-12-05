// Package github is a small GitHub REST client (pull requests, comments, statuses).
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const Marker = "<!-- mergecheck -->"

var prRe = regexp.MustCompile(`^https?://github\.com/([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)/pull/(\d+)`)

func ParsePRURL(s string) (owner, repo string, num int, err error) {
	m := prRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return "", "", 0, fmt.Errorf("not a GitHub pull request URL (expected https://github.com/owner/repo/pull/123)")
	}
	num, _ = strconv.Atoi(m[3])
	return m[1], strings.TrimSuffix(m[2], ".git"), num, nil
}

// APIError carries the HTTP status so callers can tell transient failures from permanent ones.
type APIError struct {
	Status int
	Msg    string
}

func (e *APIError) Error() string { return e.Msg }

// Transient reports whether retrying could help: network errors, 5xx and rate limits.
func Transient(err error) bool {
	if err == nil {
		return false
	}
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Status >= 500 || ae.Status == 429
	}
	return true // transport-level failure
}

// IsNotFound reports a 404 from the API.
func IsNotFound(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == 404
}

type Client struct {
	Token string
	Base  string
	HTTP  *http.Client
}

func New(token string) *Client {
	return &Client{Token: token, Base: "https://api.github.com", HTTP: &http.Client{Timeout: 30 * time.Second}}
}

func (c *Client) HasToken() bool { return c.Token != "" }

// WithToken returns a copy of the client that authenticates with token.
func (c *Client) WithToken(token string) *Client {
	cp := *c
	cp.Token = token
	return &cp
}

type PR struct {
	Owner, Repo, Title, Author, HeadSHA, BaseRef, URL, State string
	Number                                                   int
	Draft                                                    bool
}

func (c *Client) do(ctx context.Context, method, path, accept string, body any) ([]byte, error) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, rd)
	if err != nil {
		return nil, err
	}
	if accept == "" {
		accept = "application/vnd.github+json"
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "mergecheck")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(data))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return nil, &APIError{Status: resp.StatusCode, Msg: fmt.Sprintf("github %s %s: %s %s", method, path, resp.Status, msg)}
	}
	return data, nil
}

func (c *Client) GetPR(ctx context.Context, owner, repo string, num int) (*PR, error) {
	data, err := c.do(ctx, "GET", fmt.Sprintf("/repos/%s/%s/pulls/%d", owner, repo, num), "", nil)
	if err != nil {
		return nil, err
	}
	var raw struct {
		Title   string `json:"title"`
		State   string `json:"state"`
		Draft   bool   `json:"draft"`
		HTMLURL string `json:"html_url"`
		User    struct {
			Login string `json:"login"`
		} `json:"user"`
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
		Base struct {
			Ref string `json:"ref"`
		} `json:"base"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	return &PR{Owner: owner, Repo: repo, Number: num, Title: raw.Title, Author: raw.User.Login,
		HeadSHA: raw.Head.SHA, BaseRef: raw.Base.Ref, URL: raw.HTMLURL, State: raw.State, Draft: raw.Draft}, nil
}

func (c *Client) GetDiff(ctx context.Context, owner, repo string, num int) (string, error) {
	data, err := c.do(ctx, "GET", fmt.Sprintf("/repos/%s/%s/pulls/%d", owner, repo, num), "application/vnd.github.v3.diff", nil)
	return string(data), err
}

// UpsertComment edits MergeCheck's existing comment on the PR, or creates one,
// so a PR that gets new commits keeps a single up-to-date report.
func (c *Client) UpsertComment(ctx context.Context, owner, repo string, num int, body string) (string, error) {
	var existing int64
	for page := 1; page <= 5 && existing == 0; page++ {
		data, err := c.do(ctx, "GET", fmt.Sprintf("/repos/%s/%s/issues/%d/comments?per_page=100&page=%d", owner, repo, num, page), "", nil)
		if err != nil {
			return "", err
		}
		var list []struct {
			ID   int64  `json:"id"`
			Body string `json:"body"`
		}
		if json.Unmarshal(data, &list) != nil || len(list) == 0 {
			break
		}
		for _, cm := range list {
			if strings.Contains(cm.Body, Marker) {
				existing = cm.ID
				break
			}
		}
	}
	method, path := "POST", fmt.Sprintf("/repos/%s/%s/issues/%d/comments", owner, repo, num)
	if existing != 0 {
		method, path = "PATCH", fmt.Sprintf("/repos/%s/%s/issues/comments/%d", owner, repo, existing)
	}
	data, err := c.do(ctx, method, path, "", map[string]string{"body": body})
	if err != nil {
		return "", err
	}
	var out struct {
		HTMLURL string `json:"html_url"`
	}
	_ = json.Unmarshal(data, &out)
	return out.HTMLURL, nil
}

type InlineComment struct {
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Side   string `json:"side"`
	Body   string `json:"body"`
	Marker string `json:"-"`
}

type ReviewRequest struct {
	CommitID string          `json:"commit_id"`
	Body     string          `json:"body"`
	Event    string          `json:"event"`
	Comments []InlineComment `json:"comments"`
}

// CreateReview posts inline review comments on the pull request.
func (c *Client) CreateReview(ctx context.Context, owner, repo string, num int, review ReviewRequest) error {
	path := fmt.Sprintf("/repos/%s/%s/pulls/%d/reviews", owner, repo, num)
	_, err := c.do(ctx, "POST", path, "", review)
	return err
}

// UpsertReviewComments updates this bot's matching inline comments or creates a review for new ones.
func (c *Client) UpsertReviewComments(ctx context.Context, owner, repo string, num int, review ReviewRequest) error {
	type existingComment struct {
		id   int64
		body string
	}
	type commentKey struct {
		marker string
		path   string
		line   int
	}
	existing := map[commentKey][]existingComment{}
	seenExisting := map[commentKey]map[int64]bool{}
	const maxPages = 100
	for page := 1; page <= maxPages; page++ {
		path := fmt.Sprintf("/repos/%s/%s/pulls/%d/comments?per_page=100&page=%d", owner, repo, num, page)
		data, err := c.do(ctx, "GET", path, "", nil)
		if err != nil {
			return err
		}
		var list []struct {
			ID           int64  `json:"id"`
			Body         string `json:"body"`
			Path         string `json:"path"`
			Line         int    `json:"line"`
			OriginalLine int    `json:"original_line"`
			User         struct {
				Type string `json:"type"`
			} `json:"user"`
		}
		if err := json.Unmarshal(data, &list); err != nil {
			return err
		}
		for _, current := range list {
			if current.User.Type != "Bot" {
				continue
			}
			for _, desired := range review.Comments {
				line := current.Line
				if line == 0 {
					line = current.OriginalLine
				}
				key := commentKey{marker: desired.Marker, path: desired.Path, line: desired.Line}
				if desired.Marker != "" && current.Path == desired.Path && line == desired.Line &&
					strings.Contains(current.Body, desired.Marker) {
					if seenExisting[key] == nil {
						seenExisting[key] = map[int64]bool{}
					}
					if !seenExisting[key][current.ID] {
						existing[key] = append(existing[key], existingComment{id: current.ID, body: current.Body})
						seenExisting[key][current.ID] = true
					}
				}
			}
		}
		if len(list) < 100 {
			break
		}
		if page == maxPages {
			return fmt.Errorf("pull request has too many review comments to safely upsert")
		}
	}

	var newComments []InlineComment
	seenDesired := map[commentKey]bool{}
	for _, desired := range review.Comments {
		if desired.Marker == "" {
			newComments = append(newComments, desired)
			continue
		}
		key := commentKey{marker: desired.Marker, path: desired.Path, line: desired.Line}
		if seenDesired[key] {
			continue
		}
		seenDesired[key] = true
		currentComments := existing[key]
		if len(currentComments) == 0 {
			newComments = append(newComments, desired)
			continue
		}
		for _, current := range currentComments {
			if current.body != desired.Body {
				path := fmt.Sprintf("/repos/%s/%s/pulls/comments/%d", owner, repo, current.id)
				if _, err := c.do(ctx, "PATCH", path, "", map[string]string{"body": desired.Body}); err != nil {
					return err
				}
			}
		}
	}
	review.Comments = newComments
	if len(newComments) == 0 && review.Body == "" && (review.Event == "" || review.Event == "COMMENT") {
		return nil
	}
	return c.CreateReview(ctx, owner, repo, num, review)
}

// SetStatus sets the "mergecheck" commit status (pending|success|failure|error).
func (c *Client) SetStatus(ctx context.Context, owner, repo, sha, state, desc, target string) error {
	if len(desc) > 140 {
		desc = desc[:139] + "…"
	}
	_, err := c.do(ctx, "POST", fmt.Sprintf("/repos/%s/%s/statuses/%s", owner, repo, sha), "", map[string]string{
		"state": state, "description": desc, "context": "mergecheck", "target_url": target,
	})
	return err
}

// GetFile returns a file's raw contents at a ref ("" for the default branch).
func (c *Client) GetFile(ctx context.Context, owner, repo, path, ref string) ([]byte, error) {
	return c.do(ctx, "GET", contentsPath(owner, repo, path, ref), "application/vnd.github.raw", nil)
}

func (c *Client) UpdatePRBody(ctx context.Context, owner, repo string, num int, body string) error {
	_, err := c.do(ctx, "PATCH", fmt.Sprintf("/repos/%s/%s/pulls/%d", owner, repo, num), "", map[string]string{"body": body})
	return err
}

// ListDir returns the entry names of a directory at a ref.
func (c *Client) ListDir(ctx context.Context, owner, repo, path, ref string) ([]string, error) {
	data, err := c.do(ctx, "GET", contentsPath(owner, repo, path, ref), "", nil)
	if err != nil {
		return nil, err
	}
	var list []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("%s is not a directory", path)
	}
	out := make([]string, len(list))
	for i, e := range list {
		out[i] = e.Name
	}
	return out, nil
}

func contentsPath(owner, repo, path, ref string) string {
	p := fmt.Sprintf("/repos/%s/%s/contents/%s", owner, repo, strings.Trim(path, "/"))
	if ref != "" {
		p += "?ref=" + url.QueryEscape(ref)
	}
	return p
}
