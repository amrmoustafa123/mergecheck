package ai

import "testing"

func TestParse(t *testing.T) {
	r, err := parse(`{"verdict":"block","summary":"x","comments":[{"file":"a.go","line":3,"severity":"weird","message":"m","blocking":true,"confidence":"high","suggestion":"return nil"}]}`)
	if err != nil || r.Verdict != "BLOCK" || r.Comments[0].Severity != "low" {
		t.Fatalf("%+v %v", r, err)
	}
	if r.Comments[0].Suggestion != "return nil" {
		t.Fatalf("suggestion was not parsed: %+v", r.Comments[0])
	}
	if !r.Comments[0].Blocking {
		t.Fatalf("blocking flag was not parsed: %+v", r.Comments[0])
	}
	low, err := parse(`{"verdict":"BLOCK","summary":"speculative","comments":[{"file":"a.go","line":3,"severity":"medium","message":"maybe","blocking":true,"confidence":"low","suggestion":""}]}`)
	if err != nil || low.Comments[0].Blocking || low.Comments[0].Confidence != "low" {
		t.Fatalf("low-confidence finding should not block: %+v %v", low, err)
	}
	if _, err := parse(`{"verdict":"MAYBE"}`); err == nil {
		t.Fatal("invalid verdict accepted")
	}
	if _, err := parse(`nope`); err == nil {
		t.Fatal("invalid json accepted")
	}
}
