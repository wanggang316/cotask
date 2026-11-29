package auth

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// GoogleJWKSURL is where Google publishes the keys that sign its ID tokens.
const GoogleJWKSURL = "https://www.googleapis.com/oauth2/v3/certs"

// ErrInvalidGoogleToken refuses an ID token that is not a valid Google ID
// token for one of the client IDs.
var ErrInvalidGoogleToken = errors.New("invalid Google ID token")

// ErrGoogleKeys tells that the server could not get the keys of Google, so
// that it could not verify a token.
var ErrGoogleKeys = errors.New("cannot get the Google keys")

var googleIssuers = []string{"accounts.google.com", "https://accounts.google.com"}

const (
	// jwksDefaultTTL is how long the keys stay in the cache when the
	// response does not tell it.
	jwksDefaultTTL = time.Hour
	// jwksMinRefresh is the shortest time between two fetches of the keys
	// for a token of an unknown key, so that bad tokens cannot make the
	// server fetch the keys for each request.
	jwksMinRefresh = time.Minute
)

// GoogleClaims are the claims of a verified Google ID token.
type GoogleClaims struct {
	jwt.RegisteredClaims
	Email         string   `json:"email"`
	EmailVerified flexBool `json:"email_verified"`
	Name          string   `json:"name"`
	Picture       string   `json:"picture"`
}

// flexBool reads a JSON boolean, or the string form that some Google
// tokens have.
type flexBool bool

func (b *flexBool) UnmarshalJSON(data []byte) error {
	s := strings.Trim(string(data), `"`)
	v, err := strconv.ParseBool(s)
	if err != nil {
		return fmt.Errorf("email_verified: %w", err)
	}
	*b = flexBool(v)
	return nil
}

// GoogleVerifier verifies Google ID tokens against the keys of a JWKS,
// which it keeps in a cache.
type GoogleVerifier struct {
	clientIDs []string
	jwksURL   string
	client    *http.Client

	mu        sync.Mutex
	keys      map[string]*rsa.PublicKey
	expires   time.Time
	fetchedAt time.Time
}

// NewGoogleVerifier returns a verifier that accepts a token for one of the
// client IDs. An empty jwksURL is GoogleJWKSURL.
func NewGoogleVerifier(clientIDs []string, jwksURL string) *GoogleVerifier {
	if jwksURL == "" {
		jwksURL = GoogleJWKSURL
	}
	return &GoogleVerifier{clientIDs: clientIDs, jwksURL: jwksURL, client: &http.Client{Timeout: 10 * time.Second}}
}

// Verify checks the signature, the issuer, the audience and the expiry of
// the token, and that Google verified the email. Each failure of the token
// wraps ErrInvalidGoogleToken.
func (v *GoogleVerifier) Verify(ctx context.Context, raw string) (*GoogleClaims, error) {
	claims := &GoogleClaims{}
	_, err := jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		return v.key(ctx, kid)
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithExpirationRequired(), jwt.WithLeeway(30*time.Second))
	if errors.Is(err, ErrGoogleKeys) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidGoogleToken, err)
	}
	switch {
	case !slices.Contains(googleIssuers, claims.Issuer):
		return nil, fmt.Errorf("%w: issuer %q", ErrInvalidGoogleToken, claims.Issuer)
	case !slices.ContainsFunc(claims.Audience, func(a string) bool { return slices.Contains(v.clientIDs, a) }):
		return nil, fmt.Errorf("%w: audience %v", ErrInvalidGoogleToken, claims.Audience)
	case claims.Subject == "":
		return nil, fmt.Errorf("%w: no subject", ErrInvalidGoogleToken)
	case claims.Email == "" || !bool(claims.EmailVerified):
		return nil, fmt.Errorf("%w: the email is not verified", ErrInvalidGoogleToken)
	}
	return claims, nil
}

// key returns the key of the id, from the cache or from a new fetch of the
// JWKS.
func (v *GoogleVerifier) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := time.Now()
	if k, ok := v.keys[kid]; ok && now.Before(v.expires) {
		return k, nil
	}
	if now.Before(v.expires) && now.Sub(v.fetchedAt) < jwksMinRefresh {
		return nil, fmt.Errorf("unknown key %q", kid)
	}
	keys, ttl, err := v.fetch(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrGoogleKeys, err)
	}
	v.keys, v.expires, v.fetchedAt = keys, now.Add(ttl), now
	if k, ok := keys[kid]; ok {
		return k, nil
	}
	return nil, fmt.Errorf("unknown key %q", kid)
}

func (v *GoogleVerifier) fetch(ctx context.Context) (map[string]*rsa.PublicKey, time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.jwksURL, nil)
	if err != nil {
		return nil, 0, err
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("fetch the Google keys: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("fetch the Google keys: status %d", resp.StatusCode)
	}
	var set struct {
		Keys []struct {
			Kty, Kid, N, E string
		} `json:"keys"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&set); err != nil {
		return nil, 0, fmt.Errorf("decode the Google keys: %w", err)
	}
	keys := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		if k.Kty != "RSA" {
			continue
		}
		n, errN := base64.RawURLEncoding.DecodeString(k.N)
		e, errE := base64.RawURLEncoding.DecodeString(k.E)
		if errN != nil || errE != nil || len(e) == 0 || len(e) > 4 {
			continue
		}
		keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	return keys, maxAge(resp.Header.Get("Cache-Control")), nil
}

// maxAge reads max-age from a Cache-Control header.
func maxAge(cacheControl string) time.Duration {
	for _, part := range strings.Split(cacheControl, ",") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(part), "max-age="); ok {
			if s, err := strconv.Atoi(v); err == nil && s > 0 {
				return time.Duration(s) * time.Second
			}
		}
	}
	return jwksDefaultTTL
}
