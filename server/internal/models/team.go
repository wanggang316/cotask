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
	AvatarURL string    `json:"avatarUrl,omitempty"`
	Role      Role      `json:"role"`
	CreatedAt time.Time `json:"createdAt"`
}

// JoinLink lets a person join a team with its role. The code is the secret
// of the link. A link is valid until it expires, is used up or is disabled.
type JoinLink struct {
	ID         string     `json:"id"`
	TeamID     string     `json:"teamId"`
	Code       string     `json:"code"`
	Role       Role       `json:"role"`
	CreatedBy  *string    `json:"createdBy"`
	ExpiresAt  *time.Time `json:"expiresAt"`
	MaxUses    *int       `json:"maxUses"`
	UseCount   int        `json:"useCount"`
	DisabledAt *time.Time `json:"disabledAt"`
	CreatedAt  time.Time  `json:"createdAt"`
}

// ValidLinkRole reports whether a join link can give the role. A link never
// makes an owner.
func ValidLinkRole(r Role) bool { return r == RoleAdmin || r == RoleMember }
