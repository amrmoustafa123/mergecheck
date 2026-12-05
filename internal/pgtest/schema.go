// Package pgtest provides isolated PostgreSQL fixtures for integration tests.
package pgtest

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/lib/pq"
)

// SchemaDSN creates a schema for one test and returns a DSN that selects it
// on every connection. The test role must be able to create schemas.
func SchemaDSN(t *testing.T, dsn string) string {
	t.Helper()

	// Normalize URL DSNs so the search_path override works with either
	// lib/pq connection string format.
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		var err error
		dsn, err = pq.ParseURL(dsn)
		if err != nil {
			t.Fatal("invalid PostgreSQL test URL")
		}
	}

	var suffix [16]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		t.Fatalf("generate PostgreSQL test schema name: %v", err)
	}
	schema := "mc_test_" + hex.EncodeToString(suffix[:])

	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("open PostgreSQL test database: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	// nosemgrep -- generated schema name is random and identifier-quoted
	if _, err := db.Exec("CREATE SCHEMA " + pq.QuoteIdentifier(schema)); err != nil {
		t.Fatalf("create PostgreSQL test schema: %v", err)
	}
	t.Cleanup(func() {
		if _, err := db.Exec("DROP SCHEMA " + pq.QuoteIdentifier(schema) + " CASCADE"); err != nil {
			t.Errorf("drop PostgreSQL test schema: %v", err)
		}
	})

	return dsn + " search_path=" + schema
}
