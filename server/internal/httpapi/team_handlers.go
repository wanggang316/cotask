package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

// teamHeader selects the team of a request, by id or slug. A browser that
// cannot set a header (an image, an event stream) sends ?team= instead.
const teamHeader = "X-Cotask-Team"

const (
	teamIDKey ctxKey = "teamID"
	taskIDKey ctxKey = "taskID"
)

func teamIDFrom(ctx context.Context) string {
	v, _ := ctx.Value(teamIDKey).(string)
	return v
}

// taskIDFrom returns the id of the task of a /tasks/{id} route, which
// teamTask found in the team of the request.
func taskIDFrom(r *http.Request) string {
	v, _ := r.Context().Value(taskIDKey).(string)
	return v
}

// errNoTeam is the error of a team-scoped request that selects no team.
var errNoTeam = errors.New("select a team with the header " + teamHeader)

// requestTeam returns the team of a request by the user, with the role of
// the user. The team of the task of a turn token wins over the header: an
// agent works in the team of its task. A team that the user is not a member
// of is not found.
func (a *API) requestTeam(r *http.Request, userID string) (*models.Team, error) {
	ctx := r.Context()
	ref := ""
	if _, taskID, ok := a.store.TurnActor(ctx, r.Header.Get("X-Cotask-Turn-Token")); ok && taskID != "" {
		if team, err := a.store.TeamOfTask(ctx, taskID); err == nil {
			ref = team
		}
	}
	if ref == "" {
		ref = strings.TrimSpace(r.Header.Get(teamHeader))
	}
	if ref == "" {
		ref = strings.TrimSpace(r.URL.Query().Get("team"))
	}
	if ref == "" {
		team, err := a.fallbackTeam(r, userID)
		if err != nil {
			return nil, err
		}
		ref = team
	}
	return a.store.MemberTeam(ctx, userID, ref)
}

// fallbackTeam is the team of a request that names no team: the only team
// of the user. A user of zero or several teams must name one.
//
// It is temporary: the web app, iOS and the CLI do not send the team yet.
// COT-10 (S2) makes the clients send it and removes this fallback.
func (a *API) fallbackTeam(r *http.Request, userID string) (string, error) {
	team, err := a.store.OnlyTeam(r.Context(), userID)
	if err != nil {
		return "", err
	}
	if team == "" {
		return "", errNoTeam
	}
	return team, nil
}

// writeTeamErr maps the error of requestTeam.
func writeTeamErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errNoTeam):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "team not found")
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

// requireTeam puts the team of the request into the context. It runs after
// the authentication.
func (a *API) requireTeam(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		team, err := a.requestTeam(r, userIDFrom(r.Context()))
		if err != nil {
			writeTeamErr(w, err)
			return
		}
		next.ServeHTTP(w, withTeam(r, team))
	})
}

// inTeam refuses a route whose {id} names a resource of the kind that is
// not in the team of the request. Another team's resource is not found, so
// that its existence is not told.
func (a *API) inTeam(kind string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := a.store.InTeam(r.Context(), kind, teamIDFrom(r.Context()), chi.URLParam(r, "id")); err != nil {
				writeStoreErr(w, err)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// teamTask finds the task of a /tasks/{id} route, by id or identifier, in
// the team of the request, and puts its id into the context.
func (a *API) teamTask(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t, err := a.store.TeamTask(r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "id"))
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), taskIDKey, t.ID)))
	})
}

func (a *API) handleListTeams(w http.ResponseWriter, r *http.Request) {
	teams, err := a.store.ListTeams(r.Context(), userIDFrom(r.Context()))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, teams)
}

type teamCreateRequest struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// handleCreateTeam makes a team with the caller as its owner.
func (a *API) handleCreateTeam(w http.ResponseWriter, r *http.Request) {
	var req teamCreateRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeErr(w, http.StatusBadRequest, "name is required")
		return
	}
	team, err := a.store.CreateTeam(r.Context(), userIDFrom(r.Context()), req.Name, strings.ToLower(strings.TrimSpace(req.Slug)))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, team)
}

// pathTeam selects the team of a /teams/{id} route, by id or slug, for a
// member of it. Another team is not found.
func (a *API) pathTeam(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		team, err := a.store.MemberTeam(r.Context(), userIDFrom(r.Context()), chi.URLParam(r, "id"))
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		next.ServeHTTP(w, withTeam(r, team))
	})
}

func (a *API) writeTeam(w http.ResponseWriter, r *http.Request, status int) {
	team, err := a.store.MemberTeam(r.Context(), userIDFrom(r.Context()), teamIDFrom(r.Context()))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, status, team)
}

func (a *API) handleGetTeam(w http.ResponseWriter, r *http.Request) {
	a.writeTeam(w, r, http.StatusOK)
}

type teamUpdateRequest struct {
	Name *string `json:"name"`
	Slug *string `json:"slug"`
}

// handleUpdateTeam changes the name or the slug of the team.
func (a *API) handleUpdateTeam(w http.ResponseWriter, r *http.Request) {
	var req teamUpdateRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Slug != nil {
		slug := strings.ToLower(strings.TrimSpace(*req.Slug))
		req.Slug = &slug
	}
	if err := a.store.UpdateTeam(r.Context(), teamIDFrom(r.Context()), req.Name, req.Slug); err != nil {
		writeStoreErr(w, err)
		return
	}
	a.writeTeam(w, r, http.StatusOK)
}

// handleDeleteTeam removes the team and all its data.
func (a *API) handleDeleteTeam(w http.ResponseWriter, r *http.Request) {
	if err := a.store.DeleteTeam(r.Context(), teamIDFrom(r.Context())); err != nil {
		writeStoreErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleListMembers(w http.ResponseWriter, r *http.Request) {
	members, err := a.store.ListMembers(r.Context(), teamIDFrom(r.Context()))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, members)
}

type memberUpdateRequest struct {
	Role models.Role `json:"role"`
}

// handleUpdateMember gives a member another role.
func (a *API) handleUpdateMember(w http.ResponseWriter, r *http.Request) {
	var req memberUpdateRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !req.Role.Valid() {
		writeErr(w, http.StatusBadRequest, "role must be owner, admin or member")
		return
	}
	ctx, team, user := r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "userId")
	current, err := a.store.MemberRole(ctx, team, user)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if !canChangeMember(ctx, current, req.Role) {
		writeForbidden(w)
		return
	}
	m, err := a.store.SetMemberRole(ctx, team, user, req.Role)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

// handleRemoveMember removes a member from the team.
func (a *API) handleRemoveMember(w http.ResponseWriter, r *http.Request) {
	ctx, team, user := r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "userId")
	current, err := a.store.MemberRole(ctx, team, user)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if user != userIDFrom(ctx) && !canChangeMember(ctx, current, "") {
		writeForbidden(w)
		return
	}
	a.removeMember(w, r, user)
}

// handleLeaveTeam removes the caller from the team.
func (a *API) handleLeaveTeam(w http.ResponseWriter, r *http.Request) {
	a.removeMember(w, r, userIDFrom(r.Context()))
}

func (a *API) removeMember(w http.ResponseWriter, r *http.Request, userID string) {
	tasks, err := a.store.RemoveMember(r.Context(), teamIDFrom(r.Context()), userID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	for _, taskID := range tasks {
		a.reconcile(r, taskID)
	}
	w.WriteHeader(http.StatusNoContent)
}
