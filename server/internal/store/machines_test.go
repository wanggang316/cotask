package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/db"
)

func TestAConnectCodeExpires(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	s := New(database)
	ctx := context.Background()
	user, err := s.CreateUser(ctx, "g@example.com", "Gump", "hash")
	if err != nil {
		t.Fatal(err)
	}

	old, _, err := s.CreateConnectCode(ctx, user.ID, -time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ConnectMachine(ctx, old, "daemon-1", "box"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an expired code: %v", err)
	}

	code, _, err := s.CreateConnectCode(ctx, user.ID, ConnectCodeTTL)
	if err != nil {
		t.Fatal(err)
	}
	token, userID, err := s.ConnectMachine(ctx, code, "daemon-1", "box")
	if err != nil || userID != user.ID {
		t.Fatalf("connect: %v", err)
	}
	if got, err := s.MachineTokenUser(ctx, token); err != nil || got != user.ID {
		t.Fatalf("the user of the token: %q, %v", got, err)
	}
	// The database has the hash, not the secret.
	var n int
	_ = database.QueryRow(`SELECT COUNT(*) FROM machine_tokens WHERE token_hash = ?`, token).Scan(&n)
	if n != 0 {
		t.Fatal("the token is in the database as plain text")
	}
}
