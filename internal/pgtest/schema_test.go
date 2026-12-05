package pgtest

import (
	"net/url"
	"testing"
)

func TestWithSearchPathURL(t *testing.T) {
	const schema = "mc_test_123"
	dsn, err := withSearchPath("postgres://user:pass@localhost/db?sslmode=disable&options=-c%20statement_timeout%3D30", schema)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if u.Query().Get("sslmode") != "disable" ||
		u.Query().Get("options") != "-c statement_timeout=30 -c search_path="+schema {
		t.Fatalf("unexpected DSN parameters: %s", u.RawQuery)
	}
}

func TestWithSearchPathKeywordDSN(t *testing.T) {
	got, err := withSearchPath("host=localhost dbname=test", "mc_test_123")
	if err != nil || got != "host=localhost dbname=test options='-c search_path=mc_test_123'" {
		t.Fatalf("DSN=%q err=%v", got, err)
	}
}

func TestWithSearchPathKeywordDSNPreservesExistingOptions(t *testing.T) {
	got, err := withSearchPath("host=localhost options='-c statement_timeout=30' dbname=test", "mc_test_123")
	want := "host=localhost options='-c statement_timeout=30 -c search_path=mc_test_123' dbname=test"
	if err != nil || got != want {
		t.Fatalf("DSN=%q err=%v, want %q", got, err, want)
	}
}
