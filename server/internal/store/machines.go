package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

const (
	// ConnectCodePrefix and MachineTokenPrefix tell the two secrets apart
	// from each other and from a JWT.
	ConnectCodePrefix  = "ctc_"
	MachineTokenPrefix = "ctm_"

	// ConnectCodeTTL is how long a connect command works.
	ConnectCodeTTL = 15 * time.Minute

	// A token records its use at most one time in this interval, so that a
	// request of the daemon does not write to the database each time.
	machineTokenTouch = time.Minute
)

// newSecret returns a random secret with the prefix. The database keeps only
// its hash.
func newSecret(prefix string) (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(buf), nil
}

func hashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// CreateConnectCode makes a connect code of the user that expires after ttl.
func (s *Store) CreateConnectCode(ctx context.Context, userID string, ttl time.Duration) (string, time.Time, error) {
	code, err := newSecret(ConnectCodePrefix)
	if err != nil {
		return "", time.Time{}, err
	}
	now := time.Now().UTC()
	expires := now.Add(ttl)
	// Codes that nobody used stay only until the next code is made.
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM connect_codes WHERE expires_at < ?`, now.Format(rfc3339)); err != nil {
		return "", time.Time{}, err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO connect_codes (code_hash, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)`,
		hashSecret(code), userID, now.Format(rfc3339), expires.Format(rfc3339))
	if err != nil {
		return "", time.Time{}, err
	}
	return code, expires, nil
}

// ConnectMachine exchanges a connect code for the token of the machine. The
// code is used up. A token that the machine had before is revoked. An unknown,
// used or expired code gives ErrNotFound.
func (s *Store) ConnectMachine(ctx context.Context, code, daemonID, name string) (token, userID string, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback()

	now := nowStr()
	res, err := tx.ExecContext(ctx,
		`UPDATE connect_codes SET used_at = ? WHERE code_hash = ? AND used_at IS NULL AND expires_at > ?`,
		now, hashSecret(code), now)
	if err != nil {
		return "", "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", "", ErrNotFound
	}
	if err := tx.QueryRowContext(ctx,
		`SELECT user_id FROM connect_codes WHERE code_hash = ?`, hashSecret(code)).Scan(&userID); err != nil {
		return "", "", err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE machine_tokens SET revoked_at = ? WHERE user_id = ? AND daemon_id = ? AND revoked_at IS NULL`,
		now, userID, daemonID); err != nil {
		return "", "", err
	}
	if token, err = newSecret(MachineTokenPrefix); err != nil {
		return "", "", err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO machine_tokens (id, user_id, token_hash, daemon_id, name, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		newID(), userID, hashSecret(token), daemonID, name, now); err != nil {
		return "", "", err
	}
	return token, userID, tx.Commit()
}

// IsMachineToken reports if the bearer is the token of a machine and not a JWT.
func IsMachineToken(token string) bool { return strings.HasPrefix(token, MachineTokenPrefix) }

// MachineTokenUser returns the user of a machine token that is not revoked,
// and records that the token was used.
func (s *Store) MachineTokenUser(ctx context.Context, token string) (string, error) {
	var id, userID string
	var lastUsed sql.NullString
	err := s.db.QueryRowContext(ctx,
		`SELECT id, user_id, last_used_at FROM machine_tokens WHERE token_hash = ? AND revoked_at IS NULL`,
		hashSecret(token)).Scan(&id, &userID, &lastUsed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if used := parseTimePtr(lastUsed); used == nil || time.Since(*used) > machineTokenTouch {
		_, _ = s.db.ExecContext(ctx, `UPDATE machine_tokens SET last_used_at = ? WHERE id = ?`, nowStr(), id)
	}
	return userID, nil
}

// DisconnectMachine revokes the token of a machine and shows its runtimes as
// offline. ErrNotFound means that the machine has no token.
func (s *Store) DisconnectMachine(ctx context.Context, userID, daemonID string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE machine_tokens SET revoked_at = ? WHERE user_id = ? AND daemon_id = ? AND revoked_at IS NULL`,
		nowStr(), userID, daemonID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	_, err = s.db.ExecContext(ctx,
		`UPDATE runtimes SET last_seen_at = NULL WHERE user_id = ? AND daemon_id = ?`, userID, daemonID)
	return err
}

// MaxMachineNameLen is the longest name that a person can give a machine.
const MaxMachineNameLen = 80

// RenameMachine gives a machine of the user a name that wins over the device
// name that its daemon reports. An empty name goes back to the device name.
// ErrNotFound means that the user has no runtime on that machine.
func (s *Store) RenameMachine(ctx context.Context, userID, daemonID, name string) error {
	var exists bool
	if err := s.db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM runtimes WHERE user_id = ? AND daemon_id = ?)`, userID, daemonID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	name = strings.TrimSpace(name)
	if name == "" {
		_, err := s.db.ExecContext(ctx,
			`DELETE FROM machine_names WHERE user_id = ? AND daemon_id = ?`, userID, daemonID)
		return err
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO machine_names (user_id, daemon_id, name, updated_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT(user_id, daemon_id) DO UPDATE SET name = excluded.name, updated_at = excluded.updated_at`,
		userID, daemonID, name, nowStr())
	return err
}
