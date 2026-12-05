// Package pgtest provides isolated PostgreSQL fixtures for integration tests.
package pgtest

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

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
	t.Cleanup(func() { db.Close() })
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
		query.Set("options", appendSearchPath(strings.Join(query["options"], " "), schema))
		u.RawQuery = query.Encode()
		return u.String(), nil
	}
	dsn = strings.TrimSpace(dsn)
	options, start, end, found, err := keywordOption(dsn, "options")
	if err != nil {
		return "", fmt.Errorf("parse PostgreSQL connection options: %w", err)
	}
	options = appendSearchPath(options, schema)
	quoted := quoteKeywordValue(options)
	if found {
		return dsn[:start] + quoted + dsn[end:], nil
	}
	return dsn + " options=" + quoted, nil
}

func appendSearchPath(options, schema string) string {
	options = strings.TrimSpace(options)
	if options != "" {
		options += " "
	}
	return options + "-c search_path=" + schema
}

func quoteKeywordValue(value string) string {
	value = strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(value)
	return "'" + value + "'"
}

func keywordOption(dsn, wanted string) (value string, start, end int, found bool, err error) {
	skipSpaces := func(pos int) int {
		for pos < len(dsn) {
			r, size := utf8.DecodeRuneInString(dsn[pos:])
			if !unicode.IsSpace(r) {
				break
			}
			pos += size
		}
		return pos
	}

	for pos := skipSpaces(0); pos < len(dsn); {
		keyStart := pos
		for pos < len(dsn) {
			r, size := utf8.DecodeRuneInString(dsn[pos:])
			if unicode.IsSpace(r) || r == '=' {
				break
			}
			pos += size
		}
		key := dsn[keyStart:pos]
		if key == "" {
			return "", 0, 0, false, fmt.Errorf("empty parameter name")
		}
		pos = skipSpaces(pos)
		if pos >= len(dsn) || dsn[pos] != '=' {
			return "", 0, 0, false, fmt.Errorf("missing '=' after %q", key)
		}
		pos = skipSpaces(pos + 1)
		valueStart := pos
		var parsed strings.Builder
		quoted := pos < len(dsn) && dsn[pos] == '\''
		if quoted {
			pos++
			closed := false
			for pos < len(dsn) {
				r, size := utf8.DecodeRuneInString(dsn[pos:])
				pos += size
				switch r {
				case '\'':
					closed = true
				case '\\':
					if pos >= len(dsn) {
						return "", 0, 0, false, fmt.Errorf("trailing escape in %q", key)
					}
					r, size = utf8.DecodeRuneInString(dsn[pos:])
					pos += size
					parsed.WriteRune(r)
				default:
					parsed.WriteRune(r)
				}
				if closed {
					break
				}
			}
			if !closed {
				return "", 0, 0, false, fmt.Errorf("unterminated quoted value for %q", key)
			}
			if pos < len(dsn) {
				r, _ := utf8.DecodeRuneInString(dsn[pos:])
				if !unicode.IsSpace(r) {
					return "", 0, 0, false, fmt.Errorf("unexpected character after %q value", key)
				}
			}
		} else {
			for pos < len(dsn) {
				r, size := utf8.DecodeRuneInString(dsn[pos:])
				if unicode.IsSpace(r) {
					break
				}
				pos += size
				if r == '\\' {
					if pos >= len(dsn) {
						return "", 0, 0, false, fmt.Errorf("trailing escape in %q", key)
					}
					r, size = utf8.DecodeRuneInString(dsn[pos:])
					pos += size
				}
				parsed.WriteRune(r)
			}
		}
		if key == wanted {
			value, start, end, found = parsed.String(), valueStart, pos, true
		}
		pos = skipSpaces(pos)
	}
	return value, start, end, found, nil
}
