// Package db owns the SQLite connection and schema migrations.
//
// We use modernc.org/sqlite (pure Go, no CGO) so the same binaries — server
// and CLI — cross-compile cleanly for every platform we ship.
package db

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"github.com/gump/cotask/server/migrations"
	_ "modernc.org/sqlite"
)

// Open opens (creating if needed) the SQLite database at path, applies pragmas
// tuned for a local single-writer workload, and runs outstanding migrations.
func Open(path string) (*sql.DB, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)", path)
	d, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// WAL + a single connection keeps writes serialized and avoids
	// "database is locked" churn for this single-user app.
	d.SetMaxOpenConns(1)
	if err := d.Ping(); err != nil {
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	if err := migrate(d, ""); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

// migrate applies every embedded .sql migration that has not yet run, in
// lexical filename order, recording each in schema_migrations. A non-empty
// upTo stops after the migration of that name; tests use it to make a
// database of an older schema.
func migrate(d *sql.DB, upTo string) error {
	if _, err := d.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		name TEXT PRIMARY KEY,
		applied_at TEXT NOT NULL DEFAULT (datetime('now'))
	)`); err != nil {
		return fmt.Errorf("create migrations table: %w", err)
	}

	entries, err := migrations.FS.ReadDir(".")
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	if err := checkLedger(d, names); err != nil {
		return err
	}
	for _, name := range names {
		if upTo != "" && name > upTo {
			break
		}
		if name == routeFile {
			if err := migrateRoutes(d, nil); err != nil {
				return err
			}
			continue
		}
		var exists int
		if err := d.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE name = ?`, name).Scan(&exists); err != nil {
			return fmt.Errorf("check migration %s: %w", name, err)
		}
		if exists > 0 {
			continue
		}
		body, err := migrations.FS.ReadFile(name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", name, err)
		}
		if _, err := d.Exec(string(body)); err != nil {
			return fmt.Errorf("apply migration %s: %w", name, err)
		}
		if _, err := d.Exec(`INSERT INTO schema_migrations(name) VALUES (?)`, name); err != nil {
			return fmt.Errorf("record migration %s: %w", name, err)
		}
	}
	return nil
}

// A missing marker in the middle of an applied sequence is not a new migration.
func checkLedger(d *sql.DB, names []string) error {
	rows, err := d.Query("SELECT name FROM schema_migrations ORDER BY name")
	if err != nil {
		return err
	}
	defer rows.Close()
	i := 0
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		if i >= len(names) || names[i] != name {
			return fmt.Errorf("migration version mismatch at %s", name)
		}
		i++
	}
	return rows.Err()
}
