package main

import (
	"database/sql"
	"errors"
	"regexp"
	"strings"
)

// Startup repeats ADD COLUMN IF NOT EXISTS and CREATE INDEX IF NOT EXISTS.
// PostgreSQL takes a lock that conflicts with the call-cleanup delete even when
// the column or index is already there, and the new process then never finishes
// starting. A catalog read is enough to see that the change is already applied.

var (
	addColumnIfNotExists   = regexp.MustCompile(`(?is)^\s*ALTER\s+TABLE\s+(?:IF\s+EXISTS\s+)?(?:"([^"]+)"|([A-Za-z_][A-Za-z0-9_]*))\s+ADD\s+COLUMN\s+IF\s+NOT\s+EXISTS\s+(?:"([^"]+)"|([A-Za-z_][A-Za-z0-9_]*))`)
	dropColumnIfExists     = regexp.MustCompile(`(?is)^\s*ALTER\s+TABLE\s+(?:IF\s+EXISTS\s+)?(?:"([^"]+)"|([A-Za-z_][A-Za-z0-9_]*))\s+DROP\s+COLUMN\s+IF\s+EXISTS\s+(?:"([^"]+)"|([A-Za-z_][A-Za-z0-9_]*))`)
	createIndexIfNotExists = regexp.MustCompile(`(?is)^\s*CREATE\s+(?:UNIQUE\s+)?INDEX\s+(?:CONCURRENTLY\s+)?IF\s+NOT\s+EXISTS\s+(?:"([^"]+)"|([A-Za-z_][A-Za-z0-9_]*))`)
	createTableIfNotExists = regexp.MustCompile(`(?is)^\s*CREATE\s+TABLE\s+IF\s+NOT\s+EXISTS\s+(?:"([^"]+)"|([A-Za-z_][A-Za-z0-9_]*))`)
)

type schemaSkipResult struct{}

func (schemaSkipResult) LastInsertId() (int64, error) {
	return 0, errors.New("schema change already applied")
}

func (schemaSkipResult) RowsAffected() (int64, error) { return 0, nil }

// Exec runs a statement, skipping schema changes that are already in place.
func (db *Database) Exec(query string, args ...any) (sql.Result, error) {
	if len(args) == 0 {
		skip, err := db.schemaChangeAlreadyApplied(query)
		if err != nil {
			return nil, err
		}
		if skip {
			return schemaSkipResult{}, nil
		}
	}
	return db.Sql.Exec(query, args...)
}

func (db *Database) schemaChangeAlreadyApplied(query string) (bool, error) {
	if db == nil || db.Sql == nil {
		return false, nil
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return false, nil
	}

	if table, column, ok := matchTableColumn(addColumnIfNotExists, query); ok {
		return db.columnExists(table, column)
	}
	if table, column, ok := matchTableColumn(dropColumnIfExists, query); ok {
		exists, err := db.columnExists(table, column)
		if err != nil {
			return false, err
		}
		return !exists, nil
	}
	if name, ok := matchName(createIndexIfNotExists, query); ok {
		return db.relationExists(name, "i")
	}
	if name, ok := matchName(createTableIfNotExists, query); ok {
		return db.relationExists(name, "r")
	}
	return false, nil
}

func matchTableColumn(re *regexp.Regexp, query string) (table, column string, ok bool) {
	m := re.FindStringSubmatch(query)
	if m == nil {
		return "", "", false
	}
	table = m[1]
	if table == "" {
		table = m[2]
	}
	column = m[3]
	if column == "" {
		column = m[4]
	}
	if table == "" || column == "" {
		return "", "", false
	}
	return table, column, true
}

func matchName(re *regexp.Regexp, query string) (string, bool) {
	m := re.FindStringSubmatch(query)
	if m == nil {
		return "", false
	}
	if m[1] != "" {
		return m[1], true
	}
	if m[2] != "" {
		return m[2], true
	}
	return "", false
}

func (db *Database) columnExists(table, column string) (bool, error) {
	var exists bool
	err := db.Sql.QueryRow(`SELECT EXISTS (
		SELECT 1 FROM information_schema.columns
		WHERE table_schema = current_schema()
		  AND table_name = $1
		  AND column_name = $2
	)`, table, column).Scan(&exists)
	return exists, err
}

func (db *Database) relationExists(name, relkind string) (bool, error) {
	var exists bool
	err := db.Sql.QueryRow(`SELECT EXISTS (
		SELECT 1 FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = current_schema()
		  AND c.relname = $1
		  AND c.relkind = $2
	)`, name, relkind).Scan(&exists)
	return exists, err
}
