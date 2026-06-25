// Package config loads server configuration from environment variables with
// sensible local-development defaults.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
)

type Config struct {
	Addr          string // listen address, e.g. ":8080"
	DBPath        string // sqlite file path
	JWTSecret     string // HMAC secret for session tokens
	CORSOrigin    string // allowed web origin(s), comma-separated; "*" for any
	AppURL        string // public base URL of the deployment, e.g. https://cotask.gumpw.com
	LarkSecretKey string // base64 32-byte NaCl secretbox key encrypting Lark app secrets
}

func Load() Config {
	c := Config{
		Addr:          getenv("COTASK_ADDR", ":8080"),
		DBPath:        getenv("COTASK_DB", defaultDBPath()),
		JWTSecret:     os.Getenv("COTASK_JWT_SECRET"),
		CORSOrigin:    getenv("COTASK_CORS_ORIGIN", "http://localhost:5173"),
		AppURL:        strings.TrimRight(os.Getenv("COTASK_APP_URL"), "/"),
		LarkSecretKey: os.Getenv("COTASK_LARK_SECRET_KEY"),
	}
	if c.JWTSecret == "" {
		// Ephemeral secret for dev: tokens won't survive a restart, which is
		// fine locally. Production deployments must set COTASK_JWT_SECRET.
		c.JWTSecret = randomHex(32)
	}
	return c
}

// CORSOrigins returns the configured origins as a slice.
func (c Config) CORSOrigins() []string {
	parts := strings.Split(c.CORSOrigin, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		out = []string{"*"}
	}
	return out
}

func defaultDBPath() string {
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "cotask", "cotask.db")
	}
	return "cotask.db"
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
