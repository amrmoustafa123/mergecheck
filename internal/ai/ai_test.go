package ai

import "testing"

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
