package store

import (
	"context"
	"errors"
	"testing"

	"github.com/gump/cotask/server/internal/models"
)

func googleID(sub, email string) Identity {
	return Identity{Provider: ProviderGoogle, Subject: sub, Email: email, Name: "Google Name", AvatarURL: "https://img.example/" + sub}
}

func TestSignInWithIdentityLinksTheUserWithTheEmail(t *testing.T) {
	s, _, owner := joinFixture(t)
	ctx := context.Background()

	if _, err := s.SignInWithIdentity(ctx, googleID("s0", "nobody@example.com")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unknown email: %v, want not found", err)
	}
	// The email matches without regard to case; the name of the user stays.
	u, err := s.SignInWithIdentity(ctx, googleID("s1", "O@Example.com"))
	if err != nil || u.ID != owner || u.Name != "O" || u.AvatarURL != "https://img.example/s1" {
		t.Fatalf("link: %+v %v", u, err)
	}
	// The subject finds the user, also when the email at Google changed.
	u, err = s.SignInWithIdentity(ctx, googleID("s1", "new@example.com"))
	if err != nil || u.ID != owner {
		t.Fatalf("by subject: %+v %v", u, err)
	}
	// A user with a password keeps it.
	row, err := s.GetUserByEmailWithHash(ctx, "o@example.com")
	if err != nil || row.PasswordHash != "hash" {
		t.Fatalf("hash: %+v %v", row, err)
	}
}

func TestRegisterWithIdentityMakesAUserWithoutAPassword(t *testing.T) {
	s, team, owner := joinFixture(t)
	ctx := context.Background()
	link, err := s.CreateJoinLink(ctx, team, owner, JoinLinkInput{Role: models.RoleMember})
	if err != nil {
		t.Fatal(err)
	}

	u, err := s.RegisterWithIdentity(ctx, googleID("s2", "Ada@Example.com"), "", link.Code)
	if err != nil || u.Email != "ada@example.com" || u.Name != "Google Name" || u.AvatarURL == "" {
		t.Fatalf("register: %+v %v", u, err)
	}
	if role, err := s.MemberRole(ctx, team, u.ID); err != nil || role != models.RoleMember {
		t.Fatalf("role: %v %v", role, err)
	}
	row, err := s.GetUserByEmailWithHash(ctx, "ada@example.com")
	if err != nil || row.PasswordHash != "" {
		t.Fatalf("a user without a password: %+v %v", row, err)
	}
	if again, err := s.SignInWithIdentity(ctx, googleID("s2", "x@example.com")); err != nil || again.ID != u.ID {
		t.Fatalf("sign in: %+v %v", again, err)
	}

	// A link that is not valid makes no user.
	if _, err := s.RegisterWithIdentity(ctx, googleID("s3", "eve@example.com"), "", "no-such-code"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a bad code: %v", err)
	}
	if _, err := s.GetUserByEmailWithHash(ctx, "eve@example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a user of a bad code: %v", err)
	}
	// A taken subject or email makes no second user.
	if _, err := s.RegisterWithIdentity(ctx, googleID("s2", "other@example.com"), "", ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("a taken subject: %v", err)
	}
	if _, err := s.RegisterWithIdentity(ctx, googleID("s4", "ada@example.com"), "", ""); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("a taken email: %v", err)
	}
}
