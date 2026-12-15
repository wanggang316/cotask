// Package apns sends notifications to Apple devices over the HTTP/2 API of
// the Apple Push Notification service, with token-based (.p8) auth.
package apns

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// The hosts of APNs.
const (
	ProductionURL  = "https://api.push.apple.com"
	DevelopmentURL = "https://api.sandbox.push.apple.com"
)

// tokenLife is how long a provider token is used. APNs accepts one for an
// hour and refuses a new one more often than every 20 minutes.
const tokenLife = 50 * time.Minute

// Client sends notifications. It is safe for concurrent use.
type Client struct {
	KeyID  string
	TeamID string
	Topic  string // the bundle ID of the app
	Key    *ecdsa.PrivateKey

	// HTTP is the client of the requests; nil is an HTTP/2 client.
	HTTP *http.Client
	// The base URLs of the environments; empty are the hosts of Apple.
	ProductionURL, DevelopmentURL string

	mu      sync.Mutex
	token   string
	tokenAt time.Time
	now     func() time.Time
}

// Notification is one notification to one device.
type Notification struct {
	DeviceToken string
	// Development sends to the sandbox, for a Debug build of the app.
	Development bool
	// CollapseID makes a new notification replace an older one with the same
	// ID on the device.
	CollapseID string
	Payload    any
}

// Error is a refusal of APNs.
type Error struct {
	Status int
	Reason string
}

func (e *Error) Error() string { return fmt.Sprintf("apns: %d %s", e.Status, e.Reason) }

// DeadToken reports whether the device token will never work again: the app
// was removed, or the token is not one of this app.
func (e *Error) DeadToken() bool {
	switch e.Reason {
	case "BadDeviceToken", "Unregistered", "DeviceTokenNotForTopic":
		return true
	}
	return e.Status == http.StatusGone
}

// Retryable reports whether a later attempt can succeed.
func (e *Error) Retryable() bool {
	if e.DeadToken() {
		return false
	}
	switch e.Reason {
	case "ExpiredProviderToken", "InvalidProviderToken", "TooManyProviderTokenUpdates", "TooManyRequests":
		return true
	}
	return e.Status == http.StatusTooManyRequests || e.Status >= 500
}

// ParseKey reads an APNs auth key: the PEM text of the .p8 file, its base64,
// or the path of the file.
func ParseKey(s string) (*ecdsa.PrivateKey, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("apns: empty key")
	}
	data := []byte(s)
	if !strings.Contains(s, "-----BEGIN") {
		if b, err := base64.StdEncoding.DecodeString(s); err == nil && bytes.Contains(b, []byte("-----BEGIN")) {
			data = b
		} else if b, err := os.ReadFile(s); err == nil {
			data = b
		} else {
			return nil, errors.New("apns: the key is neither PEM text, base64 PEM nor a readable file")
		}
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("apns: the key has no PEM block")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("apns: parse key: %w", err)
	}
	ek, ok := k.(*ecdsa.PrivateKey)
	if !ok {
		return nil, errors.New("apns: the key is not an ECDSA key")
	}
	return ek, nil
}

func (c *Client) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// providerToken returns the JWT of the requests, made again after tokenLife
// or when force is set.
func (c *Client) providerToken(force bool) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.clock()
	if !force && c.token != "" && now.Sub(c.tokenAt) < tokenLife {
		return c.token, nil
	}
	t := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{"iss": c.TeamID, "iat": now.Unix()})
	t.Header["kid"] = c.KeyID
	signed, err := t.SignedString(c.Key)
	if err != nil {
		return "", err
	}
	c.token, c.tokenAt = signed, now
	return signed, nil
}

func (c *Client) httpClient() *http.Client {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.HTTP == nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.ForceAttemptHTTP2 = true
		c.HTTP = &http.Client{Transport: tr, Timeout: 30 * time.Second}
	}
	return c.HTTP
}

// Send sends a notification. A refusal of APNs is an *Error.
func (c *Client) Send(ctx context.Context, n Notification) error {
	body, err := json.Marshal(n.Payload)
	if err != nil {
		return err
	}
	base := c.ProductionURL
	if base == "" {
		base = ProductionURL
	}
	if n.Development {
		base = c.DevelopmentURL
		if base == "" {
			base = DevelopmentURL
		}
	}
	err = c.send(ctx, base, n, body, false)
	var e *Error
	if errors.As(err, &e) && e.Reason == "ExpiredProviderToken" {
		// The clock of the server may be off: one more time with a new
		// token.
		err = c.send(ctx, base, n, body, true)
	}
	return err
}

func (c *Client) send(ctx context.Context, base string, n Notification, body []byte, newToken bool) error {
	token, err := c.providerToken(newToken)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(base, "/")+"/3/device/"+n.DeviceToken, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("authorization", "bearer "+token)
	req.Header.Set("apns-topic", c.Topic)
	req.Header.Set("apns-push-type", "alert")
	req.Header.Set("apns-priority", "10")
	req.Header.Set("content-type", "application/json")
	if n.CollapseID != "" {
		req.Header.Set("apns-collapse-id", n.CollapseID)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	var r struct {
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&r)
	return &Error{Status: resp.StatusCode, Reason: r.Reason}
}
