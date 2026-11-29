// Package cli implements the cotask command-line client. It contains the cobra
// command tree, a small typed HTTP client against the backend REST API, and the
// rendering helpers used to produce Linear-style terminal output.
package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Config is the persisted CLI configuration. It is stored as JSON under
// os.UserConfigDir()/cotask/config.json — i.e. $XDG_CONFIG_HOME (or ~/.config)
// on Linux and ~/Library/Application Support on macOS.
type Config struct {
	APIURL string `json:"apiUrl"`
	Token  string `json:"token"`
	// Team is the slug of the team of team-scoped commands.
	Team string `json:"team,omitempty"`

	// path is the file the config was loaded from; not serialized.
	path string `json:"-"`
}

// DefaultAPIURL is used when nothing is configured via flag, env or file.
const DefaultAPIURL = "http://localhost:8080/api"

// configPath returns the on-disk location of the config file, honoring
// os.UserConfigDir (which respects $HOME / XDG_CONFIG_HOME on Unix).
func configPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "cotask", "config.json"), nil
}

// LoadConfig reads the config file if present. A missing file is not an error;
// it yields a zero-value Config with the resolved path attached so a later Save
// knows where to write.
func LoadConfig() (*Config, error) {
	path, err := configPath()
	if err != nil {
		return nil, err
	}
	cfg := &Config{path: path}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	cfg.path = path
	return cfg, nil
}

// Save writes the config to disk, creating parent directories as needed. The
// file is written with 0600 permissions because it holds an auth token.
func (c *Config) Save() error {
	path := c.path
	if path == "" {
		p, err := configPath()
		if err != nil {
			return err
		}
		path = p
		c.path = p
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

// resolveAPIURL applies precedence: explicit flag > COTASK_API env > config
// file > built-in default.
func resolveAPIURL(flagVal string, cfg *Config) string {
	if flagVal != "" {
		return flagVal
	}
	if v := os.Getenv("COTASK_API"); v != "" {
		return v
	}
	if cfg != nil && cfg.APIURL != "" {
		return cfg.APIURL
	}
	return DefaultAPIURL
}

// resolveToken applies precedence: COTASK_TOKEN env > config file.
func resolveToken(cfg *Config) string {
	if v := os.Getenv("COTASK_TOKEN"); v != "" {
		return v
	}
	if cfg != nil {
		return cfg.Token
	}
	return ""
}

// teamHeader selects the team of a request on the server.
const teamHeader = "X-Cotask-Team"

// resolveTeam applies precedence: explicit flag > COTASK_TEAM env > config
// file. The daemon sets COTASK_TEAM for a turn to the team of its task.
func resolveTeam(flagVal string, cfg *Config) string {
	if v := strings.TrimSpace(flagVal); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("COTASK_TEAM")); v != "" {
		return v
	}
	if cfg != nil {
		return cfg.Team
	}
	return ""
}
