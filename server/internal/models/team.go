package models

import "time"

// Role is the role of a member in a team.
type Role string

const (
	RoleOwner  Role = "owner"
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
)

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
