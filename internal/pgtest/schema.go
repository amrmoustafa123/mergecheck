// Package pgtest provides isolated PostgreSQL fixtures for integration tests.
package pgtest

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"net/url"
	"strings"
	"testing"

	"github.com/lib/pq"
)

// SchemaDSN creates a schema for one test and returns a DSN that selects it
// on every connection. The test role must be able to create schemas.
func SchemaDSN(t *testing.T, dsn string) string {
	t.Helper()

	var suffix [16]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		t.Fatalf("generate PostgreSQL test schema name: %v", err)
	}
	schema := "mc_test_" + hex.EncodeToString(suffix[:])

	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("open PostgreSQL test database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	// nosemgrep: go.lang.security.audit.sqli.gosql-sqli,go.lang.security.audit.sqli.string-formatted-query -- schema is random and identifier-quoted
	if _, err := db.Exec("CREATE SCHEMA " + pq.QuoteIdentifier(schema)); err != nil {
		t.Fatalf("create PostgreSQL test schema: %v", err)
	}
	t.Cleanup(func() {
		// nosemgrep: go.lang.security.audit.sqli.gosql-sqli,go.lang.security.audit.sqli.string-formatted-query -- schema is random and identifier-quoted
		if _, err := db.Exec("DROP SCHEMA " + pq.QuoteIdentifier(schema) + " CASCADE"); err != nil {
			t.Errorf("drop PostgreSQL test schema: %v", err)
		}
	})

	connectionDSN, err := withSearchPath(dsn, schema)
	if err != nil {
		t.Fatalf("configure PostgreSQL test schema: %v", err)
	}
	return connectionDSN
}

func withSearchPath(dsn, schema string) (string, error) {
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, err := url.Parse(dsn)
		if err != nil {
			return "", err
		}
		query := u.Query()
		query.Set("options", strings.TrimSpace(query.Get("options")+" -c search_path="+schema))
		u.RawQuery = query.Encode()
		return u.String(), nil
	}
	return strings.TrimSpace(dsn) + " options='-c search_path=" + schema + "'", nil
}
