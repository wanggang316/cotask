package httpapi

import (
	"context"
	"net/http"

	"github.com/gump/cotask/server/internal/auth"
	"github.com/gump/cotask/server/internal/store"
)

// authenticate returns the user of a bearer: the token of a machine, or the
// JWT of a login of the current session epoch of the user.
func (a *API) authenticate(ctx context.Context, token string) (string, error) {
	if store.IsMachineToken(token) {
		return a.store.MachineTokenUser(ctx, token)
	}
	userID, epoch, err := a.issuer.Verify(token)
	if err != nil {
		return "", err
	}
	current, err := a.store.SessionEpoch(ctx, userID)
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
			writeErr(w, http.StatusUnauthorized, "invalid or expired token")
			return
		}
		ctx := context.WithValue(r.Context(), userIDKey, userID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
