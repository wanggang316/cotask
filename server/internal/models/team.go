package models

import "time"

// Role is the role of a member in a team.
type Role string

const (
	RoleOwner  Role = "owner"
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
)

// roleRank orders the roles: a higher role can do all that a lower one can.
var roleRank = map[Role]int{RoleMember: 1, RoleAdmin: 2, RoleOwner: 3}

// Valid reports whether r is a known role.
func (r Role) Valid() bool { return roleRank[r] > 0 }

// AtLeast reports whether r is min or a higher role. An unknown role is
// below every role.
func (r Role) AtLeast(min Role) bool { return roleRank[r] > 0 && roleRank[r] >= roleRank[min] }

// Team is the tenant: it holds projects, labels, skills, workflows and
// integrations. A user sees the data of the teams that the user is a member
// of.
type Team struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Slug      string    `json:"slug"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	// Role is the role of the caller, in a list of the caller's teams.
	Role Role `json:"role,omitempty"`
}

// Member is a user in a team, with a role.
type Member struct {
	TeamID    string    `json:"teamId"`
	UserID    string    `json:"userId"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	Role      Role      `json:"role"`
	CreatedAt time.Time `json:"createdAt"`
}
