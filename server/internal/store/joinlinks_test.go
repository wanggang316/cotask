package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/models"
)

func joinFixture(t *testing.T) (*Store, string, string) {
	t.Helper()
	s := openStore(t)
	owner, team, err := s.RegisterUser(context.Background(), "o@example.com", "O", "hash", "Acme")
	if err != nil {
		t.Fatal(err)
	}
	return s, team.ID, owner.ID
}

func newUser(t *testing.T, s *Store, email string) string {
	t.Helper()
	u, err := s.CreateUser(context.Background(), email, email, "hash")
	if err != nil {
		t.Fatal(err)
	}
	return u.ID
}

func intp(n int) *int { return &n }

func TestAJoinLinkHasALongRandomCodeAndNoOwnerRole(t *testing.T) {
	s, team, owner := joinFixture(t)
	ctx := context.Background()
	a, err := s.CreateJoinLink(ctx, team, owner, JoinLinkInput{Role: models.RoleMember})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.CreateJoinLink(ctx, team, owner, JoinLinkInput{Role: models.RoleAdmin})
	// 192 bits in base64 without padding is 32 characters.
	if len(a.Code) != 32 || a.Code == b.Code || a.UseCount != 0 || a.CreatedBy == nil || *a.CreatedBy != owner {
		t.Fatalf("links: %+v %+v", a, b)
	}
	for name, in := range map[string]JoinLinkInput{
		"owner":   {Role: models.RoleOwner},
		"unknown": {Role: "guest"},
		"no uses": {Role: models.RoleMember, MaxUses: intp(0)},
		"past":    {Role: models.RoleMember, ExpiresAt: ptr(time.Now().Add(-time.Minute))},
	} {
		if _, err := s.CreateJoinLink(ctx, team, owner, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	links, err := s.ListJoinLinks(ctx, team)
	if err != nil || len(links) != 2 || links[0].ID != b.ID {
		t.Fatalf("list: %+v %v", links, err)
	}
}

func ptr[T any](v T) *T { return &v }

func TestAJoinLinkIsNotFoundWhenExpiredUsedUpOrDisabled(t *testing.T) {
	s, team, owner := joinFixture(t)
	ctx := context.Background()

	expired, _ := s.CreateJoinLink(ctx, team, owner, JoinLinkInput{Role: models.RoleMember, ExpiresAt: ptr(time.Now().Add(time.Hour))})
	if _, err := s.DB().Exec(`UPDATE join_links SET expires_at = ? WHERE id = ?`, linkTime(time.Now().Add(-time.Millisecond)), expired.ID); err != nil {
		t.Fatal(err)
	}
	usedUp, _ := s.CreateJoinLink(ctx, team, owner, JoinLinkInput{Role: models.RoleMember, MaxUses: intp(1)})
	if _, err := s.JoinTeam(ctx, usedUp.Code, newUser(t, s, "first@example.com")); err != nil {
		t.Fatal(err)
	}
	disabled, _ := s.CreateJoinLink(ctx, team, owner, JoinLinkInput{Role: models.RoleMember})
	if _, err := s.DisableJoinLink(ctx, team, disabled.ID); err != nil {
		t.Fatal(err)
	}

	late := newUser(t, s, "late@example.com")
	for name, code := range map[string]string{"expired": expired.Code, "used up": usedUp.Code, "disabled": disabled.Code, "unknown": "nope", "empty": ""} {
		if _, _, err := s.ActiveJoinLink(ctx, code); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: active: %v", name, err)
		}
		if _, err := s.JoinTeam(ctx, code, late); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: join: %v", name, err)
		}
		if _, _, err := s.RegisterUserWithJoinLink(ctx, name+"@example.com", "N", "hash", code); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: register: %v", name, err)
		}
	}
	// A refused registration makes no user.
	if _, err := s.GetUserByEmailWithHash(ctx, "expired@example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a user of a refused registration: %v", err)
	}
	if _, err := s.MemberRole(ctx, team, late); !errors.Is(err, ErrNotFound) {
		t.Fatalf("late is a member: %v", err)
	}
	if _, err := s.DisableJoinLink(ctx, "another-team", usedUp.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("disable in another team: %v", err)
	}
}

func TestJoiningGivesTheRoleOfTheLinkOnceOnly(t *testing.T) {
	s, team, owner := joinFixture(t)
	ctx := context.Background()
	link, _ := s.CreateJoinLink(ctx, team, owner, JoinLinkInput{Role: models.RoleAdmin, MaxUses: intp(5)})
	u := newUser(t, s, "u@example.com")
	for range 2 {
		got, err := s.JoinTeam(ctx, link.Code, u)
		if err != nil || got != team {
			t.Fatalf("join: %q %v", got, err)
		}
	}
	// The owner is a member already: no use, the role stays.
	if _, err := s.JoinTeam(ctx, link.Code, owner); err != nil {
		t.Fatal(err)
	}
	if role, _ := s.MemberRole(ctx, team, u); role != models.RoleAdmin {
		t.Fatalf("role: %q", role)
	}
	if role, _ := s.MemberRole(ctx, team, owner); role != models.RoleOwner {
		t.Fatalf("role of the owner: %q", role)
	}
	if l, _, _ := s.ActiveJoinLink(ctx, link.Code); l.UseCount != 1 {
		t.Fatalf("uses: %d", l.UseCount)
	}

	user, joined, err := s.RegisterUserWithJoinLink(ctx, "new@example.com", "New", "hash", link.Code)
	if err != nil || joined != team {
		t.Fatalf("register: %v", err)
	}
	if teams, _ := s.ListTeams(ctx, user.ID); len(teams) != 1 || teams[0].ID != team || teams[0].Role != models.RoleAdmin {
		t.Fatalf("teams of the new user: %+v", teams)
	}
	if _, _, err := s.RegisterUserWithJoinLink(ctx, "new@example.com", "New", "hash", link.Code); !errors.Is(err, ErrConflict) {
		t.Fatalf("the same email again: %v", err)
	}
	if l, _, _ := s.ActiveJoinLink(ctx, link.Code); l.UseCount != 2 {
		t.Fatalf("uses after the registrations: %d", l.UseCount)
	}

	// A member opens a link that is no longer valid: still no change.
	if _, err := s.DisableJoinLink(ctx, team, link.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := s.JoinTeam(ctx, link.Code, user.ID); err != nil || got != team {
		t.Fatalf("a member with a disabled link: %q %v", got, err)
	}
}

// Many people use a link at the same time: no more than max_uses join.
func TestConcurrentUseStopsAtMaxUses(t *testing.T) {
	s, team, owner := joinFixture(t)
	ctx := context.Background()
	const maxUses, people = 3, 12
	link, _ := s.CreateJoinLink(ctx, team, owner, JoinLinkInput{Role: models.RoleMember, MaxUses: intp(maxUses)})
	users := make([]string, people)
	for i := range users {
		users[i] = newUser(t, s, fmt.Sprintf("p%d@example.com", i))
	}

	var wg sync.WaitGroup
	errs := make([]error, people)
	for i, u := range users {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i%2 == 0 {
				_, errs[i] = s.JoinTeam(ctx, link.Code, u)
			} else {
				_, _, errs[i] = s.RegisterUserWithJoinLink(ctx, fmt.Sprintf("r%d@example.com", i), "R", "hash", link.Code)
			}
		}()
	}
	wg.Wait()

	joined := 0
	for i, err := range errs {
		switch {
		case err == nil:
			joined++
		case !errors.Is(err, ErrNotFound):
			t.Errorf("person %d: %v", i, err)
		}
	}
	var useCount, members int
	if err := s.DB().QueryRow(`SELECT use_count FROM join_links WHERE id = ?`, link.ID).Scan(&useCount); err != nil {
		t.Fatal(err)
	}
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM members WHERE team_id = ?`, team).Scan(&members); err != nil {
		t.Fatal(err)
	}
	if joined != maxUses || useCount != maxUses || members != maxUses+1 {
		t.Fatalf("joined %d, use_count %d, members %d; want %d", joined, useCount, members, maxUses)
	}
}

// A user whose machine is registered can work in the team at once after a
// join: the join gives the user a private default agent there.
func TestJoiningGivesTheMachinesOfTheUserAnAgentInTheTeam(t *testing.T) {
	s, team, owner := joinFixture(t)
	ctx := context.Background()
	u := newUser(t, s, "u@example.com")
	rts, err := s.RegisterRuntimes(ctx, u, "dmn-u", "Mac", []models.RuntimeRegister{{Provider: "claude"}})
	if err != nil || len(rts) != 1 {
		t.Fatalf("register: %v %v", rts, err)
	}
	link, _ := s.CreateJoinLink(ctx, team, owner, JoinLinkInput{Role: models.RoleMember})
	if _, err := s.JoinTeam(ctx, link.Code, u); err != nil {
		t.Fatal(err)
	}
	agents, err := s.ListAgents(ctx, team, u, false, false)
	if err != nil || len(agents) != 1 || agents[0].RuntimeID != rts[0].ID || agents[0].Visibility != models.AgentPrivate {
		t.Fatalf("agents of the user in the team: %+v %v", agents, err)
	}
	// A second join adds nothing.
	if _, err := s.JoinTeam(ctx, link.Code, u); err != nil {
		t.Fatal(err)
	}
	if all, _ := s.ListAgents(ctx, team, u, false, true); len(all) != 1 {
		t.Fatalf("agents after a second join: %d", len(all))
	}
}
