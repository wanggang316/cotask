package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gump/cotask/server/internal/auth"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

type authResponse struct {
	Token string       `json:"token"`
	User  *models.User `json:"user"`
	// PasswordRemoved tells that this sign-in with an identity removed the
	// password of the account, which never had an identity before. The
	// person signs in with the identity from now on.
	PasswordRemoved bool `json:"passwordRemoved,omitempty"`
}

type registerRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Name     string `json:"name"`
	// JoinCode is the code of a join link. A valid code lets the person
	// sign up when the policy does not, and makes the person a member of
	// the team of the link.
	JoinCode string `json:"joinCode"`
}

// handleRegister makes an account. The first user of an empty instance can
// always sign up, and owns the first team. A later user signs up with a
// valid join code, or when the sign-up policy allows the email; such a user
// is a member of the team of the link, or of no team.
func (a *API) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req registerRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	req.Email = strings.TrimSpace(strings.ToLower(req.Email))
	req.Name = strings.TrimSpace(req.Name)
	req.JoinCode = strings.TrimSpace(req.JoinCode)
	if req.Email == "" || len(req.Password) < 6 {
		writeErr(w, http.StatusBadRequest, "email required and password must be at least 6 characters")
		return
	}

	n, err := a.store.CountUsers(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if n > 0 && req.JoinCode == "" && !a.cfg.Signup.Allows(req.Email) {
		writeErr(w, http.StatusForbidden, "sign-up is not open for this email; ask a team for a join link")
		return
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to hash password")
		return
	}
	var user *models.User
	switch {
	case n == 0:
		// The first user owns the first team, which holds the data of the
		// instance, as the migration of teams does for an older instance.
		user, _, err = a.store.RegisterUser(r.Context(), req.Email, req.Name, hash, "Default")
	case req.JoinCode != "":
		user, _, err = a.store.RegisterUserWithJoinLink(r.Context(), req.Email, req.Name, hash, req.JoinCode)
	default:
		user, err = a.store.CreateUser(r.Context(), req.Email, req.Name, hash)
	}
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, errJoinLink)
		return
	}
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	// A new user has the first epoch.
	a.issueAndRespond(w, authResponse{User: user}, 0)
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (a *API) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	req.Email = strings.TrimSpace(strings.ToLower(req.Email))

	row, err := a.store.GetUserByEmailWithHash(r.Context(), req.Email)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusUnauthorized, "invalid email or password")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !auth.CheckPassword(row.PasswordHash, req.Password) {
		writeErr(w, http.StatusUnauthorized, "invalid email or password")
		return
	}
	// The epoch comes from the row of the password, so that a password that
	// a link removes at the same time gives a token of the old epoch.
	user := row.User
	a.issueAndRespond(w, authResponse{User: &user}, row.SessionEpoch)
}

// handleAuthStatus reports whether the instance has been initialized, so
// clients can route between login and first-run registration, and the mode
// of sign-up, so that clients offer sign-up only when it can succeed.
func (a *API) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	n, err := a.store.CountUsers(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"initialized": n > 0, "signup": a.cfg.Signup.EffectiveMode()})
}

func (a *API) handleMe(w http.ResponseWriter, r *http.Request) {
	user, err := a.store.GetUser(r.Context(), userIDFrom(r.Context()))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, user)
}

func (a *API) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := a.store.ListUsers(r.Context(), teamIDFrom(r.Context()))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, users)
}

// issueAndRespond writes the response with a new session token of the user
// for the epoch.
func (a *API) issueAndRespond(w http.ResponseWriter, resp authResponse, epoch int64) {
	token, _, err := a.issuer.Issue(resp.User.ID, epoch)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to issue token")
		return
	}
	resp.Token = token
	writeJSON(w, http.StatusOK, resp)
}

func (a *API) handleHealth(w http.ResponseWriter, r *http.Request) {
	if err := a.store.DB().PingContext(r.Context()); err != nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
