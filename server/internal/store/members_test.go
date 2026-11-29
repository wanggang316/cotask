package store

import (
	"context"
	"errors"
	"testing"

	"github.com/gump/cotask/server/internal/models"
)

// adminMayChange is the rule of an admin: it cannot change or remove an
// owner.
func adminMayChange(current models.Role) bool { return current != models.RoleOwner }

// teamWithTarget makes a team with two owners and a target with the role
// member. It returns the team and the target.
func teamWithTarget(t *testing.T, s *Store) (string, string) {
	t.Helper()
	ctx := context.Background()
	_, team, err := s.RegisterUser(ctx, "owner@example.com", "Owner", "hash", "Team")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateUser(ctx, "other@example.com", "Other", "hash")
	if err != nil {
		t.Fatal(err)
	}
	target, err := s.CreateUser(ctx, "target@example.com", "Target", "hash")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddMember(ctx, team.ID, other.ID, models.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if err := s.AddMember(ctx, team.ID, target.ID, models.RoleMember); err != nil {
		t.Fatal(err)
	}
	return team.ID, target.ID
}

// The rule sees the role at the time of the write: an owner promotes the
// target after the admin read the role member, and the admin is refused.
func TestSetMemberRoleChecksTheRoleAtTheWrite(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	team, target := teamWithTarget(t, s)
	if role, err := s.MemberRole(ctx, team, target); err != nil || role != models.RoleMember {
		t.Fatalf("first read: %q %v", role, err)
	}
	if _, err := s.SetMemberRole(ctx, team, target, models.RoleOwner, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetMemberRole(ctx, team, target, models.RoleMember, adminMayChange); !errors.Is(err, ErrForbidden) {
		t.Fatalf("an admin demotes an owner: %v", err)
	}
	if role, _ := s.MemberRole(ctx, team, target); role != models.RoleOwner {
		t.Fatalf("role after the refused change: %q", role)
	}
}

func TestRemoveMemberChecksTheRoleAtTheWrite(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	team, target := teamWithTarget(t, s)
	if role, err := s.MemberRole(ctx, team, target); err != nil || role != models.RoleMember {
		t.Fatalf("first read: %q %v", role, err)
	}
	if _, err := s.SetMemberRole(ctx, team, target, models.RoleOwner, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RemoveMember(ctx, team, target, adminMayChange); !errors.Is(err, ErrForbidden) {
		t.Fatalf("an admin removes an owner: %v", err)
	}
	if role, _ := s.MemberRole(ctx, team, target); role != models.RoleOwner {
		t.Fatalf("role after the refused removal: %q", role)
	}
}

// The rule passes for a member, and the change happens.
func TestMemberChangesPassTheRule(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	team, target := teamWithTarget(t, s)
	if m, err := s.SetMemberRole(ctx, team, target, models.RoleAdmin, adminMayChange); err != nil || m.Role != models.RoleAdmin {
		t.Fatalf("an admin promotes a member: %+v %v", m, err)
	}
	if _, err := s.RemoveMember(ctx, team, target, adminMayChange); err != nil {
		t.Fatalf("an admin removes an admin: %v", err)
	}
	if _, err := s.MemberRole(ctx, team, target); !errors.Is(err, ErrNotFound) {
		t.Fatalf("role after the removal: %v", err)
	}
}
