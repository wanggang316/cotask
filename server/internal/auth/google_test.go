package auth_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/gump/cotask/server/internal/auth"
	"github.com/gump/cotask/server/internal/auth/googletest"
)

const webID, iosID = "web.apps.googleusercontent.com", "ios.apps.googleusercontent.com"

func TestGoogleVerifierChecksTheIDToken(t *testing.T) {
	iss := googletest.New(t)
	v := auth.NewGoogleVerifier([]string{webID, iosID}, iss.URL)
	ctx := context.Background()

	for _, aud := range []string{webID, iosID} {
		c, err := v.Verify(ctx, iss.Sign(t, googletest.Claims(aud, "sub-1", "Ada@Example.com")))
		if err != nil {
			t.Fatalf("aud %s: %v", aud, err)
		}
		if c.Subject != "sub-1" || c.Email != "Ada@Example.com" || c.Name != "Google sub-1" || c.Picture == "" {
			t.Fatalf("claims: %+v", c)
		}
	}

	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	cases := map[string]func(jwt.MapClaims) string{
		"wrong aud":   func(c jwt.MapClaims) string { c["aud"] = "other.apps.googleusercontent.com"; return iss.Sign(t, c) },
		"wrong iss":   func(c jwt.MapClaims) string { c["iss"] = "https://evil.example"; return iss.Sign(t, c) },
		"expired":     func(c jwt.MapClaims) string { c["exp"] = time.Now().Add(-time.Hour).Unix(); return iss.Sign(t, c) },
		"no exp":      func(c jwt.MapClaims) string { delete(c, "exp"); return iss.Sign(t, c) },
		"unverified":  func(c jwt.MapClaims) string { c["email_verified"] = false; return iss.Sign(t, c) },
		"no email":    func(c jwt.MapClaims) string { delete(c, "email"); return iss.Sign(t, c) },
		"no subject":  func(c jwt.MapClaims) string { delete(c, "sub"); return iss.Sign(t, c) },
		"garbage":     func(jwt.MapClaims) string { return "not.a.token" },
		"unknown key": func(c jwt.MapClaims) string { return signWith(t, other, c) },
		"hmac": func(c jwt.MapClaims) string {
			s, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString([]byte("secret"))
			return s
		},
	}
	for name, token := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := v.Verify(ctx, token(googletest.Claims(webID, "sub-1", "a@example.com")))
			if !errors.Is(err, auth.ErrInvalidGoogleToken) {
				t.Fatalf("err = %v, want ErrInvalidGoogleToken", err)
			}
		})
	}
}

// The string form of email_verified that older tokens have is accepted.
func TestGoogleVerifierAcceptsEmailVerifiedAsAString(t *testing.T) {
	iss := googletest.New(t)
	v := auth.NewGoogleVerifier([]string{webID}, iss.URL)
	c := googletest.Claims(webID, "s", "a@example.com")
	c["email_verified"] = "true"
	if _, err := v.Verify(context.Background(), iss.Sign(t, c)); err != nil {
		t.Fatal(err)
	}
}

func TestGoogleVerifierCachesTheKeys(t *testing.T) {
	iss := googletest.New(t)
	v := auth.NewGoogleVerifier([]string{webID}, iss.URL)
	ctx := context.Background()
	for range 3 {
		if _, err := v.Verify(ctx, iss.Sign(t, googletest.Claims(webID, "s", "a@example.com"))); err != nil {
			t.Fatal(err)
		}
	}
	// Tokens of an unknown key do not make the verifier get the JWKS again
	// within a minute of the last fetch.
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	for range 3 {
		_, _ = v.Verify(ctx, signWith(t, other, googletest.Claims(webID, "s", "a@example.com")))
	}
	if n := iss.Fetches(); n != 1 {
		t.Fatalf("JWKS fetches = %d, want 1", n)
	}
}

// signWith signs with a key that is not in the JWKS, under an unknown id.
func signWith(t *testing.T, key *rsa.PrivateKey, c jwt.MapClaims) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, c)
	tok.Header["kid"] = "unknown"
	s, err := tok.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
