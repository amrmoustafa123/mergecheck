package demo

import (
	"database/sql"
	"fmt"
)

// FindUserByName demonstrates an unsafe SQL query that MergeCheck should flag.
func FindUserByName(db *sql.DB, username string) (*sql.Rows, error) {
	query := fmt.Sprintf("SELECT id, email FROM users WHERE username = \x27%s\x27", username)
	return db.Query(query)
}
