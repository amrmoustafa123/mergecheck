// Package testpg provides isolated schemas for Postgres integration tests.
package testpg

import (
	"crypto/rand"
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"github.com/lib/pq"
)

// SchemaDSN creates a private schema and returns a DSN that selects it on every
// connection. The test role must have CREATE privilege on the database.
func SchemaDSN(t *testing.T, dsn string) string {
	t.Helper()
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		var err error
		dsn, err = pq.ParseURL(dsn)
		if err != nil {
			t.Fatal("invalid Postgres test URL")
		}
	}

	var suffix [16]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		t.Fatalf("generate Postgres test schema name: %v", err)
	}
	schema := fmt.Sprintf("mergecheck_test_%x", suffix)
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("open Postgres test database: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	// nosemgrep -- generated schema name is random and identifier-quoted
	if _, err := db.Exec("CREATE SCHEMA " + pq.QuoteIdentifier(schema)); err != nil {
		t.Fatalf("create Postgres test schema: %v", err)
	}
	t.Cleanup(func() {
		// nosemgrep -- generated schema name is random and identifier-quoted
		if _, err := db.Exec("DROP SCHEMA " + pq.QuoteIdentifier(schema) + " CASCADE"); err != nil {
			t.Errorf("drop Postgres test schema: %v", err)
		}
	})

	return dsn + " search_path=" + schema
}
