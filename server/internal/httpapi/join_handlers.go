package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

// errJoinLink is the error of a join link that is unknown, expired, used up
// or disabled. The cases are not told apart.
const errJoinLink = "the join link is not valid"

type joinLinkView struct {
	TeamName string      `json:"teamName"`
	Role     models.Role `json:"role"`
}

// handleGetJoinLink tells a visitor the team and the role of a valid link.
func (a *API) handleGetJoinLink(w http.ResponseWriter, r *http.Request) {
	l, team, err := a.store.ActiveJoinLink(r.Context(), chi.URLParam(r, "code"))
	if err != nil {
		writeJoinErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, joinLinkView{TeamName: team, Role: l.Role})
}

// handleJoin makes the caller a member of the team of the link and returns
// the team. A member of the team stays as it is.
func (a *API) handleJoin(w http.ResponseWriter, r *http.Request) {
	ctx, userID := r.Context(), userIDFrom(r.Context())
	teamID, err := a.store.JoinTeam(ctx, chi.URLParam(r, "code"), userID)
	if err != nil {
		writeJoinErr(w, err)
		return
	}
	team, err := a.store.MemberTeam(ctx, userID, teamID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, team)
}

func writeJoinErr(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, errJoinLink)
		return
	}
	writeStoreErr(w, err)
}

func (a *API) handleListJoinLinks(w http.ResponseWriter, r *http.Request) {
	links, err := a.store.ListJoinLinks(r.Context(), teamIDFrom(r.Context()))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, links)
}

type joinLinkCreateRequest struct {
	Role      models.Role `json:"role"`
	ExpiresAt *time.Time  `json:"expiresAt"`
	MaxUses   *int        `json:"maxUses"`
}

// handleCreateJoinLink makes a join link of the team. A link never makes an
// owner, so an admin cannot give more than its own role.
func (a *API) handleCreateJoinLink(w http.ResponseWriter, r *http.Request) {
	var req joinLinkCreateRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Role == "" {
		req.Role = models.RoleMember
	}
	l, err := a.store.CreateJoinLink(r.Context(), teamIDFrom(r.Context()), userIDFrom(r.Context()),
		store.JoinLinkInput{Role: req.Role, ExpiresAt: req.ExpiresAt, MaxUses: req.MaxUses})
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, l)
}

func (a *API) handleDisableJoinLink(w http.ResponseWriter, r *http.Request) {
	l, err := a.store.DisableJoinLink(r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "linkId"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}
