package ai

import "testing"

func TestParse(t *testing.T) {
	r, err := parse(`{"verdict":"block","summary":"x","comments":[{"file":"a.go","line":3,"severity":"weird","message":"m","blocking":true,"suggestion":"return nil"}]}`)
	if err != nil || r.Verdict != "BLOCK" || r.Comments[0].Severity != "low" {
		t.Fatalf("%+v %v", r, err)
	}
	if r.Comments[0].Suggestion != "return nil" {
		t.Fatalf("suggestion was not parsed: %+v", r.Comments[0])
	}
	if !r.Comments[0].Blocking {
		t.Fatalf("blocking flag was not parsed: %+v", r.Comments[0])
	}
	if _, err := parse(`{"verdict":"MAYBE"}`); err == nil {
		t.Fatal("invalid verdict accepted")
	}
	if _, err := parse(`nope`); err == nil {
		t.Fatal("invalid json accepted")
	}
}
