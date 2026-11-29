package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gump/cotask/server/internal/auth"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

const errGoogleOff = "Google sign-in is not configured"

// errSignupRefused is the refusal of a sign-up by the policy.
var errSignupRefused = errors.New("sign-up is not open for this email; ask a team for a join link")

type googleRequest struct {
	IDToken string `json:"idToken"`
	// JoinCode lets a new person sign up when the policy does not, as for
	// /auth/register. A person who has an account does not need it.
	JoinCode string `json:"joinCode"`
}

// handleGoogleSignIn signs a person in with a Google ID token. It finds the
// user of the Google account, else links the account to the user with the
// same email, else makes a user without a password under the sign-up
// policy. The response is the one of /auth/login.
func (a *API) handleGoogleSignIn(w http.ResponseWriter, r *http.Request) {
	if a.google == nil {
		writeErr(w, http.StatusNotFound, errGoogleOff)
		return
	}
	var req googleRequest
	if err := decode(r, &req); err != nil || strings.TrimSpace(req.IDToken) == "" {
		writeErr(w, http.StatusBadRequest, "idToken required")
		return
	}
	claims, err := a.google.Verify(r.Context(), strings.TrimSpace(req.IDToken))
	if errors.Is(err, auth.ErrGoogleKeys) {
		slog.Warn("verify a Google ID token", "err", err)
		writeErr(w, http.StatusServiceUnavailable, "cannot get the keys of Google; try again")
		return
	}
	if err != nil {
		writeErr(w, http.StatusUnauthorized, auth.ErrInvalidGoogleToken.Error())
		return
	}
	id := store.Identity{
		Provider:  store.ProviderGoogle,
		Subject:   claims.Subject,
		Email:     strings.ToLower(strings.TrimSpace(claims.Email)),
		Name:      claims.Name,
		AvatarURL: claims.Picture,
	}

	res, err := a.signInWithIdentity(r, id, strings.TrimSpace(req.JoinCode))
	if errors.Is(err, errSignupRefused) {
		writeErr(w, http.StatusForbidden, err.Error())
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, errJoinLink)
		return
	}
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	a.issueAndRespond(w, authResponse{User: res.User, PasswordRemoved: res.PasswordRemoved}, res.SessionEpoch)
}

// signInWithIdentity finds or makes the user of the identity. Two first
// sign-ins of a person at the same time both find no user, and the second
// one to make the user gets a conflict. That one then finds the user that
// the first one made.
func (a *API) signInWithIdentity(r *http.Request, id store.Identity, joinCode string) (*store.IdentitySignIn, error) {
	res, err := a.signInOrRegister(r, id, joinCode)
	if errors.Is(err, store.ErrEmailTaken) || errors.Is(err, store.ErrIdentityTaken) {
		res, err = a.store.SignInWithIdentity(r.Context(), id)
	}
	return res, err
}

func (a *API) signInOrRegister(r *http.Request, id store.Identity, joinCode string) (*store.IdentitySignIn, error) {
	res, err := a.store.SignInWithIdentity(r.Context(), id)
	if !errors.Is(err, store.ErrNotFound) {
		return res, err
	}
	user, err := a.registerWithIdentity(r, id, joinCode)
	if err != nil {
		return nil, err
	}
	return &store.IdentitySignIn{User: user}, nil
}

// registerWithIdentity makes the user of a new identity under the rules of
// handleRegister.
func (a *API) registerWithIdentity(r *http.Request, id store.Identity, joinCode string) (*models.User, error) {
	n, err := a.store.CountUsers(r.Context())
	if err != nil {
		return nil, err
	}
	switch {
	case n == 0:
		return a.store.RegisterWithIdentity(r.Context(), id, "Default", "")
	case joinCode != "":
		return a.store.RegisterWithIdentity(r.Context(), id, "", joinCode)
	case a.cfg.Signup.Allows(id.Email):
		return a.store.RegisterWithIdentity(r.Context(), id, "", "")
	}
	return nil, errSignupRefused
}

// handleGoogleConfig gives clients the web client ID. It is 404 when Google
// sign-in is off, and clients then hide the Google button.
func (a *API) handleGoogleConfig(w http.ResponseWriter, r *http.Request) {
	if a.google == nil {
		writeErr(w, http.StatusNotFound, errGoogleOff)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"clientId": a.cfg.GoogleWebClientID()})
}
