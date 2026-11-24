package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/gump/cotask/server/internal/db"
)

func openStore(t *testing.T) *Store {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	return New(database)
}

func TestRegisterUserMakesTheUserItsTeamAndTheOwner(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	user, team, err := s.RegisterUser(ctx, "g@example.com", "Gump", "hash", "Default")
	if err != nil {
		t.Fatal(err)
	}
	if team.Role != "owner" || team.Slug != "default" {
		t.Fatalf("team: %+v", team)
	}
	teams, err := s.ListTeams(ctx, user.ID)
	if err != nil || len(teams) != 1 || teams[0].ID != team.ID {
		t.Fatalf("teams of the user: %+v %v", teams, err)
	}
}

// A failure leaves no user without a team.
func TestRegisterUserFailsAsAWhole(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	if _, _, err := s.RegisterUser(ctx, "g@example.com", "Gump", "hash", " "); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a team without a name: %v", err)
	}
	if n, err := s.CountUsers(ctx); err != nil || n != 0 {
		t.Fatalf("users after a failed registration: %d %v", n, err)
	}
}
