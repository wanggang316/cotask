package httpapi

import (
	"context"
	"net/http"

	"github.com/gump/cotask/server/internal/models"
)

// The roles of a team decide what a member can do. The matrix is in
// docs/adrs/0014-roles-of-a-team.md. The router enforces the checks that
// depend only on the role, with requireRole. A handler enforces the checks
// that depend on the resource, with the can* helpers below. No other code
// compares roles.

const roleKey ctxKey = "teamRole"

// roleFrom returns the role of the user in the team of the request.
func roleFrom(ctx context.Context) models.Role {
	v, _ := ctx.Value(roleKey).(models.Role)
	return v
}

// withTeam puts the team of the request and the role of the user in it into
// the context.
func withTeam(r *http.Request, team *models.Team) *http.Request {
	ctx := context.WithValue(r.Context(), teamIDKey, team.ID)
	return r.WithContext(context.WithValue(ctx, roleKey, team.Role))
}

// requireRole refuses with 403 a request of a member whose role is lower
// than min. It runs after the middleware that selects the team.
func (a *API) requireRole(min models.Role) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !roleFrom(r.Context()).AtLeast(min) {
				writeForbidden(w)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func writeForbidden(w http.ResponseWriter) {
	writeErr(w, http.StatusForbidden, "your role in the team does not allow this")
}

// canManageTeam: change roles and remove members, change the team, its
// integrations and the settings of its projects.
func canManageTeam(ctx context.Context) bool {
	return roleFrom(ctx).AtLeast(models.RoleAdmin)
}

// canManageCreated: change or delete a task, a project or a skill. An owner
// or an admin can; a member can when the member created it.
func canManageCreated(ctx context.Context, createdBy *string) bool {
	if canManageTeam(ctx) {
		return true
	}
	return createdBy != nil && *createdBy == userIDFrom(ctx)
}

// canChangeMember: give the member with the role target the role to, or
// remove the member when to is "". Only an owner makes an owner, or changes
// or removes one.
func canChangeMember(ctx context.Context, target, to models.Role) bool {
	actor := roleFrom(ctx)
	if actor == models.RoleOwner {
		return true
	}
	return actor == models.RoleAdmin && target != models.RoleOwner && to != models.RoleOwner
}

// canManageAgent: change, archive or restore an agent, see and set its
// environment, see and cancel its jobs. Its owner can, and an owner or an
// admin of the team.
func canManageAgent(ctx context.Context, ag *models.Agent) bool {
	return ag.OwnerID == userIDFrom(ctx) || canManageTeam(ctx)
}

// canShareAgent: set the visibility of an agent. Only its owner can: the
// visibility is the consent of the owner that the team runs its work on the
// owner's machine, so an owner or an admin of the team, who can edit the
// agent, cannot share it in the name of its owner.
func canShareAgent(ctx context.Context, ag *models.Agent) bool {
	return ag.OwnerID == userIDFrom(ctx)
}

// canBindAgent: make the agent the handler of a state, a role of a workflow
// or the owner of a project. Its owner can; when its visibility is "team",
// an owner or an admin of the team can too. A task then runs only on the
// machine of the owner of the agent.
func canBindAgent(ctx context.Context, ag *models.Agent) bool {
	if ag.OwnerID == userIDFrom(ctx) {
		return true
	}
	return ag.Visibility == models.AgentTeam && canManageTeam(ctx)
}
