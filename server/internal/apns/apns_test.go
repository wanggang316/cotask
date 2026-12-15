package apns

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func testKey(t *testing.T) (*ecdsa.PrivateKey, string) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return k, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func TestParseKeyReadsPEMBase64AndFile(t *testing.T) {
	k, p := testKey(t)
	path := filepath.Join(t.TempDir(), "AuthKey.p8")
	if err := os.WriteFile(path, []byte(p), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, in := range map[string]string{
		"pem": p, "base64": base64.StdEncoding.EncodeToString([]byte(p)), "path": path,
	} {
		got, err := ParseKey(in)
		if err != nil || !got.Equal(k) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := ParseKey("not a key"); err == nil {
		t.Fatal("a value that is no key")
	}
}

type seen struct {
	path, auth, topic, pushType, collapse string
	body                                  map[string]any
}

// TestSendTalksHTTP2ToAPNs sends to a fake APNs over HTTP/2 and checks the
// request, the provider token and the errors.
func TestSendTalksHTTP2ToAPNs(t *testing.T) {
	k, _ := testKey(t)
	var mu sync.Mutex
	var got []seen
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 {
			t.Errorf("protocol %s", r.Proto)
		}
		var body map[string]any
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		mu.Lock()
		got = append(got, seen{r.URL.Path, r.Header.Get("authorization"), r.Header.Get("apns-topic"),
			r.Header.Get("apns-push-type"), r.Header.Get("apns-collapse-id"), body})
		mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/dead"):
			w.WriteHeader(http.StatusGone)
			_, _ = w.Write([]byte(`{"reason":"Unregistered"}`))
		case strings.HasSuffix(r.URL.Path, "/busy"):
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"reason":"ServiceUnavailable"}`))
		}
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()

	c := &Client{KeyID: "KEY123", TeamID: "TEAM42", Topic: "com.gumpw.cotask", Key: k,
		HTTP: srv.Client(), ProductionURL: srv.URL, DevelopmentURL: srv.URL + "/sandbox"}
	ctx := context.Background()
	err := c.Send(ctx, Notification{DeviceToken: "abcd", CollapseID: "task1",
		Payload: map[string]any{"aps": map[string]any{"alert": "hi"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Send(ctx, Notification{DeviceToken: "abcd", Development: true, Payload: map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	if got[0].path != "/3/device/abcd" || got[1].path != "/sandbox/3/device/abcd" {
		t.Fatalf("paths: %q %q", got[0].path, got[1].path)
	}
	if got[0].topic != "com.gumpw.cotask" || got[0].pushType != "alert" || got[0].collapse != "task1" || got[1].collapse != "" {
		t.Fatalf("headers: %+v", got[0])
	}
	// One provider token for both, signed with the key, with kid and iss.
	if got[0].auth != got[1].auth || !strings.HasPrefix(got[0].auth, "bearer ") {
		t.Fatalf("auth: %q %q", got[0].auth, got[1].auth)
	}
	tok, err := jwt.Parse(strings.TrimPrefix(got[0].auth, "bearer "), func(*jwt.Token) (any, error) { return &k.PublicKey, nil },
		jwt.WithValidMethods([]string{"ES256"}))
	if err != nil || tok.Header["kid"] != "KEY123" {
		t.Fatalf("token: %v %v", err, tok.Header)
	}
	if iss, _ := tok.Claims.GetIssuer(); iss != "TEAM42" {
		t.Fatalf("iss %q", iss)
	}

	var e *Error
	err = c.Send(ctx, Notification{DeviceToken: "dead", Payload: map[string]any{}})
	if !errors.As(err, &e) || !e.DeadToken() || e.Retryable() {
		t.Fatalf("dead token: %v", err)
	}
	err = c.Send(ctx, Notification{DeviceToken: "busy", Payload: map[string]any{}})
	if !errors.As(err, &e) || e.DeadToken() || !e.Retryable() {
		t.Fatalf("busy: %v", err)
	}

	// After 50 minutes a new token.
	now := time.Now().Add(51 * time.Minute)
	c.now = func() time.Time { return now }
	_ = c.Send(ctx, Notification{DeviceToken: "abcd", Payload: map[string]any{}})
	if got[len(got)-1].auth == got[0].auth {
		t.Fatal("the token was not renewed")
	}
}
