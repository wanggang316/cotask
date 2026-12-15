// Package config loads server configuration from environment variables with
// sensible local-development defaults.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/gump/cotask/server/internal/secrets"
)

type Config struct {
	Addr          string // listen address, e.g. ":8080"
	DBPath        string // sqlite file path
	JWTSecret     string // HMAC secret for session tokens
	CORSOrigin    string // allowed web origin(s), comma-separated; "*" for any
	AppURL        string // public base URL of the deployment, e.g. https://cotask.gumpw.com
	LarkSecretKey string // base64 32-byte NaCl secretbox key encrypting Lark app secrets
	// Env is "production" on a deployment. Production refuses to start
	// without the keys that protect secrets.
	Env string
	// SecretsKey is the base64 32-byte AES key that encrypts the secrets in
	// the database, such as the environment of an agent.
	SecretsKey string

	// Files of tasks go to S3 when S3Bucket is set, else to UploadDir.
	UploadDir    string // directory of the local file storage
	S3Bucket     string
	S3Prefix     string // key prefix in the bucket
	S3Region     string
	S3Endpoint   string // only for an S3-compatible service
	S3AccessKey  string
	S3SecretKey  string
	S3Session    string
	S3PathStyle  bool
	GitHubSecret string // secret of the webhook of the GitHub App
	GitHubApp    string // name of the GitHub App in its URL: github.com/apps/<name>
	// The OAuth client of the GitHub App. The setup URL uses it to verify
	// that the person who installed the App can access the installation.
	GitHubClientID     string
	GitHubClientSecret string
	GitHubURL          string // base URL of the web of GitHub; empty is https://github.com
	GitHubAPIURL       string // base URL of the REST API of GitHub; empty is https://api.github.com

	Signup SignupPolicy // who can sign up without a join link

	// GoogleClientIDs are the OAuth client IDs whose Google ID tokens the
	// server accepts: the web client first, then the iOS client. Empty turns
	// Google sign-in off.
	GoogleClientIDs []string
	GoogleJWKSURL   string // the keys of Google; empty is the URL of Google

	// APNs: pushes to the iOS app. Without a key the server sends none.
	APNsKeyID  string
	APNsTeamID string
	APNsKey    string // the .p8 key: PEM text, base64 PEM, or a path
	APNsTopic  string // the bundle ID of the app
}

// PushEnabled tells if the server sends pushes to iOS.
func (c Config) PushEnabled() bool {
	return c.APNsKeyID != "" && c.APNsTeamID != "" && c.APNsKey != ""
}

// GoogleWebClientID is the client ID that the web app uses: the first one.
func (c Config) GoogleWebClientID() string {
	if len(c.GoogleClientIDs) == 0 {
		return ""
	}
	return c.GoogleClientIDs[0]
}

// Load reads the configuration. It fails on a value that it cannot use.
func Load() (Config, error) {
	signup, err := ParseSignupPolicy(os.Getenv("COTASK_SIGNUP"),
		os.Getenv("COTASK_ALLOWED_EMAILS"), os.Getenv("COTASK_ALLOWED_EMAIL_DOMAINS"))
	if err != nil {
		return Config{}, err
	}
	c := Config{
		Signup:        signup,
		Addr:          getenv("COTASK_ADDR", ":8080"),
		DBPath:        getenv("COTASK_DB", defaultDBPath()),
		JWTSecret:     os.Getenv("COTASK_JWT_SECRET"),
		CORSOrigin:    getenv("COTASK_CORS_ORIGIN", "http://localhost:5173"),
		AppURL:        strings.TrimRight(os.Getenv("COTASK_APP_URL"), "/"),
		LarkSecretKey: os.Getenv("COTASK_LARK_SECRET_KEY"),
		Env:           os.Getenv("COTASK_ENV"),
		SecretsKey:    os.Getenv("COTASK_SECRETS_KEY"),

		UploadDir:    os.Getenv("COTASK_UPLOAD_DIR"),
		S3Bucket:     os.Getenv("S3_BUCKET"),
		S3Prefix:     getenv("S3_PREFIX", "cotask/"),
		S3Region:     getenv("AWS_REGION", getenv("AWS_DEFAULT_REGION", "us-east-1")),
		S3Endpoint:   getenv("AWS_ENDPOINT_URL_S3", os.Getenv("AWS_ENDPOINT_URL")),
		S3AccessKey:  os.Getenv("AWS_ACCESS_KEY_ID"),
		S3SecretKey:  os.Getenv("AWS_SECRET_ACCESS_KEY"),
		S3Session:    os.Getenv("AWS_SESSION_TOKEN"),
		S3PathStyle:  os.Getenv("S3_USE_PATH_STYLE") == "true",
		GitHubSecret: os.Getenv("COTASK_GITHUB_WEBHOOK_SECRET"),
		GitHubApp:    os.Getenv("COTASK_GITHUB_APP_SLUG"),

		GitHubClientID:     os.Getenv("COTASK_GITHUB_CLIENT_ID"),
		GitHubClientSecret: os.Getenv("COTASK_GITHUB_CLIENT_SECRET"),
		GitHubURL:          os.Getenv("COTASK_GITHUB_URL"),
		GitHubAPIURL:       os.Getenv("COTASK_GITHUB_API_URL"),

		GoogleClientIDs: splitList(os.Getenv("COTASK_GOOGLE_CLIENT_IDS")),
		GoogleJWKSURL:   os.Getenv("COTASK_GOOGLE_JWKS_URL"),

		APNsKeyID:  strings.TrimSpace(os.Getenv("COTASK_APNS_KEY_ID")),
		APNsTeamID: strings.TrimSpace(os.Getenv("COTASK_APNS_TEAM_ID")),
		APNsKey:    os.Getenv("COTASK_APNS_KEY"),
		APNsTopic:  getenv("COTASK_APNS_TOPIC", "com.gumpw.cotask"),
	}
	if c.UploadDir == "" {
		c.UploadDir = filepath.Join(filepath.Dir(c.DBPath), "uploads")
	}
	if c.JWTSecret == "" {
		// Ephemeral secret for dev: tokens won't survive a restart, which is
		// fine locally. Production deployments must set COTASK_JWT_SECRET.
		c.JWTSecret = randomHex(32)
	}
	return c, nil
}

// Production tells if the server runs as a deployment.
func (c Config) Production() bool { return strings.EqualFold(strings.TrimSpace(c.Env), "production") }

// Secrets returns the box that encrypts the secrets in the database. Without
// a key it returns nil outside production, and the secrets stay plain text;
// in production it is an error. A key that is not valid is always an error.
func (c Config) Secrets() (*secrets.Box, error) {
	if strings.TrimSpace(c.SecretsKey) == "" {
		if c.Production() {
			return nil, errors.New("COTASK_SECRETS_KEY is required in production; make one with: openssl rand -base64 32")
		}
		return nil, nil
	}
	box, err := secrets.New(c.SecretsKey)
	if err != nil {
		return nil, errors.New("COTASK_SECRETS_KEY: " + err.Error())
	}
	return box, nil
}

// CORSOrigins returns the configured origins as a slice.
func (c Config) CORSOrigins() []string {
	out := splitList(c.CORSOrigin)
	if len(out) == 0 {
		out = []string{"*"}
	}
	return out
}

// splitList returns the non-empty parts of a comma-separated list.
func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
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
