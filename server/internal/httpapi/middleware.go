package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/gump/cotask/server/internal/auth"
	"github.com/gump/cotask/server/internal/store"
)

// authenticate returns the user of a bearer: the token of a machine, or the
// JWT of a login of the current session epoch of the user. It returns
// auth.ErrInvalidToken for a bearer that is not valid, and another error
// when the store fails.
func (a *API) authenticate(ctx context.Context, token string) (string, error) {
	if store.IsMachineToken(token) {
		userID, err := a.store.MachineTokenUser(ctx, token)
		if errors.Is(err, store.ErrNotFound) {
			return "", auth.ErrInvalidToken
		}
		return userID, err
	}
	userID, epoch, err := a.issuer.Verify(token)
	if err != nil {
		return "", err
	}
	current, err := a.store.SessionEpoch(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return "", auth.ErrInvalidToken
	}
	if err != nil {
		return "", err
	}
	if epoch != current {
		return "", auth.ErrInvalidToken
	}
	return userID, nil
}

// requireAuth validates the bearer token and injects the user id into context.
func (a *API) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r)
		if token == "" {
			writeErr(w, http.StatusUnauthorized, "missing authorization token")
			return
		}
		userID, err := a.authenticate(r.Context(), token)
		if err != nil {
			writeAuthErr(w, err)
			return
		}
		ctx := context.WithValue(r.Context(), userIDKey, userID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// writeAuthErr answers a failed authenticate. A 401 signs the client out, so
// only a bearer that is not valid gets one; a failure of the store gets 500.
func writeAuthErr(w http.ResponseWriter, err error) {
	if errors.Is(err, auth.ErrInvalidToken) {
		writeErr(w, http.StatusUnauthorized, "invalid or expired token")
		return
	}
	slog.Error("authenticate", "err", err)
	writeErr(w, http.StatusInternalServerError, "internal error")
}
