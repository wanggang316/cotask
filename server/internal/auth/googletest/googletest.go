// Package googletest is a fake Google issuer for tests: it serves a JWKS
// and signs ID tokens with its key.
package googletest

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// KeyID is the id of the key of the issuer in its JWKS.
const KeyID = "test-key"

// Issuer serves a JWKS at URL and signs ID tokens with the key of the JWKS.
type Issuer struct {
	URL     string
	Key     *rsa.PrivateKey
	fetches atomic.Int32
}

// New starts an issuer that stops at the end of the test.
func New(t testing.TB) *Issuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	iss := &Issuer{Key: key}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		iss.fetches.Add(1)
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "alg": "RS256", "use": "sig", "kid": KeyID,
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	}))
	t.Cleanup(srv.Close)
	iss.URL = srv.URL
	return iss
}

// Fetches is how many times a client got the JWKS.
func (i *Issuer) Fetches() int { return int(i.fetches.Load()) }

// Claims returns the claims of a valid ID token of the subject for the
// audience. A test changes them to make a token that is not valid.
func Claims(aud, sub, email string) jwt.MapClaims {
	now := time.Now()
	return jwt.MapClaims{
		"iss": "https://accounts.google.com", "aud": aud, "sub": sub,
		"email": email, "email_verified": true, "name": "Google " + sub,
		"picture": "https://lh3.example/" + sub,
		"iat":     now.Unix(), "exp": now.Add(time.Hour).Unix(),
	}
}

// Sign returns the ID token of the claims, signed with the key of the JWKS.
func (i *Issuer) Sign(t testing.TB, claims jwt.MapClaims) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = KeyID
	s, err := tok.SignedString(i.Key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
