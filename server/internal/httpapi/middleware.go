package httpapi

import (
	"context"
	"net/http"

	"github.com/gump/cotask/server/internal/store"
)

// authenticate returns the user of a bearer: the token of a machine, or the
// JWT of a login.
func (a *API) authenticate(ctx context.Context, token string) (string, error) {
	if store.IsMachineToken(token) {
		return a.store.MachineTokenUser(ctx, token)
	}
	return a.issuer.Verify(token)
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
