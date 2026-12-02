package github

import "testing"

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
