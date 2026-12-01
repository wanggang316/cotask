package store

import (
	"context"
	"errors"
	"testing"
	"time"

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
	res, err := s.SignInWithIdentity(ctx, googleID("s1", "O@Example.com"))
	if err != nil || res.User.ID != owner || res.User.Name != "O" || res.User.AvatarURL != "https://img.example/s1" {
		t.Fatalf("link: %+v %v", res, err)
	}
	// The subject finds the user, also when the email at Google changed.
	res, err = s.SignInWithIdentity(ctx, googleID("s1", "new@example.com"))
	if err != nil || res.User.ID != owner {
		t.Fatalf("by subject: %+v %v", res, err)
	}
}

func TestTheFirstLinkRemovesThePasswordAndEndsTheSessions(t *testing.T) {
	s, _, owner := joinFixture(t)
	ctx := context.Background()
	code, _, err := s.CreateConnectCode(ctx, owner, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	machine, _, err := s.ConnectMachine(ctx, code, "daemon-1", "laptop")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegisterRuntimes(ctx, owner, "daemon-1", "laptop", []models.RuntimeRegister{{Provider: "claude"}}); err != nil {
		t.Fatal(err)
	}
	unused, _, err := s.CreateConnectCode(ctx, owner, time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	res, err := s.SignInWithIdentity(ctx, googleID("s1", "o@example.com"))
	if err != nil || !res.PasswordRemoved || res.SessionEpoch != 1 {
		t.Fatalf("link: %+v %v", res, err)
	}
	row, err := s.GetUserByEmailWithHash(ctx, "o@example.com")
	if err != nil || row.PasswordHash != "" || row.SessionEpoch != 1 {
		t.Fatalf("the user after the link: %+v %v", row, err)
	}
	if epoch, err := s.SessionEpoch(ctx, owner); err != nil || epoch != 1 {
		t.Fatalf("epoch: %d %v", epoch, err)
	}
	if _, err := s.MachineTokenUser(ctx, machine); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the machine token: %v, want not found", err)
	}
	// The runtimes of the machine show offline at once.
	runtimes, err := s.ListRuntimes(ctx, owner)
	if err != nil || len(runtimes) != 1 || runtimes[0].LastSeenAt != nil || runtimes[0].Status != "offline" {
		t.Fatalf("the runtimes after the link: %+v %v", runtimes, err)
	}
	if _, _, err := s.ConnectMachine(ctx, unused, "daemon-2", "desktop"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unused connect code: %v, want not found", err)
	}

	// The user has an identity now: a later sign-in or link ends nothing.
	res, err = s.SignInWithIdentity(ctx, googleID("s1", "o@example.com"))
	if err != nil || res.PasswordRemoved || res.SessionEpoch != 1 {
		t.Fatalf("a later sign-in: %+v %v", res, err)
	}
	res, err = s.SignInWithIdentity(ctx, googleID("s9", "o@example.com"))
	if err != nil || res.PasswordRemoved || res.SessionEpoch != 1 {
		t.Fatalf("a second identity: %+v %v", res, err)
	}
}

func TestTheLinkOfAUserWithoutAPasswordEndsNothing(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	u, err := s.CreateUser(ctx, "nopw@example.com", "N", "")
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.SignInWithIdentity(ctx, googleID("s1", "nopw@example.com"))
	if err != nil || res.User.ID != u.ID || res.PasswordRemoved || res.SessionEpoch != 0 {
		t.Fatalf("link: %+v %v", res, err)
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
	if again, err := s.SignInWithIdentity(ctx, googleID("s2", "x@example.com")); err != nil || again.User.ID != u.ID {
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

func TestSignInWithIdentityKeepsTheAvatarOfTheUser(t *testing.T) {
	s, team, owner := joinFixture(t)
	ctx := context.Background()

	// A user who set an avatar keeps it at the sign-in with Google.
	mine := "https://img.example/mine"
	if _, err := s.UpdateSettings(ctx, owner, SettingsPatch{AvatarURL: NullStr{Present: true, Value: &mine}}); err != nil {
		t.Fatal(err)
	}
	res, err := s.SignInWithIdentity(ctx, googleID("s1", "o@example.com"))
	if err != nil || res.User.AvatarURL != mine {
		t.Fatalf("set avatar: %+v %v", res, err)
	}
	// A user who cleared the avatar gets the one of Google at the next
	// sign-in.
	if _, err := s.UpdateSettings(ctx, owner, SettingsPatch{AvatarURL: NullStr{Present: true}}); err != nil {
		t.Fatal(err)
	}
	if u, err := s.GetUser(ctx, owner); err != nil || u.AvatarURL != "" {
		t.Fatalf("cleared: %+v %v", u, err)
	}
	res, err = s.SignInWithIdentity(ctx, googleID("s1", "o@example.com"))
	if err != nil || res.User.AvatarURL != "https://img.example/s1" {
		t.Fatalf("filled: %+v %v", res, err)
	}
	// The members of the team show the avatar.
	members, err := s.ListMembers(ctx, team)
	if err != nil || len(members) != 1 || members[0].AvatarURL != "https://img.example/s1" {
		t.Fatalf("members: %+v %v", members, err)
	}
}
