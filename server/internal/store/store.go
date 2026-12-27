// Package store is the data-access layer over SQLite. It exposes typed CRUD
// and query methods for users, projects, labels and tasks. Handlers and the
// CLI talk to the store; nothing else touches SQL.
package store

import (
	"database/sql"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/gump/cotask/server/internal/secrets"
)

// Store wraps the database connection.
type Store struct {
	db *sql.DB
	// secrets encrypts the secrets of the database. Without it (development
	// without COTASK_SECRETS_KEY) they are stored as plain text.
	secrets *secrets.Box
	// pushKick wakes the push worker after a commit that may have queued
	// a push.
	pushKick chan struct{}
}

func New(db *sql.DB) *Store { return &Store{db: db, pushKick: make(chan struct{}, 1)} }

// UseSecrets sets the box that encrypts the secrets of the database.
func (s *Store) UseSecrets(box *secrets.Box) { s.secrets = box }

// DB exposes the underlying handle for health checks.
func (s *Store) DB() *sql.DB { return s.db }

// newID returns a lexicographically sortable ULID (time-ordered), which doubles
// as a natural default ordering for rows created over time.
func newID() string { return ulid.Make().String() }

// rfc3339 is the canonical timestamp format we store as TEXT in SQLite.
const rfc3339 = time.RFC3339Nano

func nowStr() string { return time.Now().UTC().Format(rfc3339) }

// nowPosition seeds a new row's manual-ordering position with a monotonic
// timestamp. Drag-and-drop later overwrites it with a fractional midpoint
// between neighbours, so the absolute value only matters for initial order.
func nowPosition() float64 { return float64(time.Now().UnixMicro()) }

// parseTime parses a stored timestamp; zero value on empty/invalid input.
func parseTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(rfc3339, s)
	if err != nil {
		// Fall back to plain RFC3339 (no sub-second) for resilience.
		if t2, err2 := time.Parse(time.RFC3339, s); err2 == nil {
			return t2
		}
		return time.Time{}
	}
	return t
}

func parseTimePtr(ns sql.NullString) *time.Time {
	if !ns.Valid || ns.String == "" {
		return nil
	}
	t := parseTime(ns.String)
	return &t
}

func strPtr(ns sql.NullString) *string {
	if !ns.Valid {
		return nil
	}
	v := ns.String
	return &v
}

func intPtr(ni sql.NullInt64) *int {
	if !ni.Valid {
		return nil
	}
	v := int(ni.Int64)
	return &v
}
