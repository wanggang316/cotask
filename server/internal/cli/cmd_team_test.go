package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// teamServer answers the team routes and the label list, and records the
// team header of each label request.
func teamServer(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	teams := []map[string]string{
		{"id": "01TEAMA", "name": "Alpha", "slug": "alpha", "role": "owner"},
		{"id": "01TEAMB", "name": "Beta", "slug": "beta", "role": "member"},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/auth/login":
			_, _ = w.Write([]byte(`{"token":"tok","user":{"name":"Gump"}}`))
		case r.URL.Path == "/api/teams":
			_ = json.NewEncoder(w).Encode(teams)
		case strings.HasPrefix(r.URL.Path, "/api/teams/"):
			ref := strings.TrimPrefix(r.URL.Path, "/api/teams/")
			for _, tm := range teams {
				if tm["id"] == ref || tm["slug"] == ref {
					_ = json.NewEncoder(w).Encode(tm)
					return
				}
			}
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
		case r.URL.Path == "/api/labels":
			team := r.Header.Get("X-Cotask-Team")
			mu.Lock()
			seen = append(seen, team)
			mu.Unlock()
			if team == "" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"select a team with the header X-Cotask-Team"}`))
				return
			}
			_, _ = w.Write([]byte(`[]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), seen...)
	}
}

func runCLI(args ...string) (string, error) {
	root := NewRootCmd("test")
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

func TestTeamUseSavesTheTeamAndFlagAndEnvOverrideIt(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("COTASK_TOKEN", "tok")
	t.Setenv("COTASK_TEAM", "")
	t.Setenv("COTASK_TURN_TOKEN", "")
	srv, seen := teamServer(t)
	t.Setenv("COTASK_API", srv.URL+"/api")

	// No team: the error tells how to select one.
	if _, err := runCLI("label", "list"); err == nil || !strings.Contains(err.Error(), "cotask team use") {
		t.Fatalf("a command without a team: %v", err)
	}

	out, err := runCLI("team", "list")
	if err != nil || !strings.Contains(out, "alpha") || !strings.Contains(out, "Beta") || !strings.Contains(out, "member") {
		t.Fatalf("team list: %q, %v", out, err)
	}

	if _, err := runCLI("team", "use", "gamma"); err == nil {
		t.Fatalf("use of a team that the user is not a member of: no error")
	}
	out, err = runCLI("team", "use", "beta")
	if err != nil || !strings.Contains(out, "Beta") {
		t.Fatalf("team use: %q, %v", out, err)
	}
	cfg, err := LoadConfig()
	if err != nil || cfg.Team != "beta" {
		t.Fatalf("config after team use: %+v, %v", cfg, err)
	}
	out, err = runCLI("team", "list")
	if err != nil || !strings.Contains(out, "* ") || strings.Index(out, "* ") > strings.Index(out, "beta") || strings.Index(out, "* ") < strings.Index(out, "alpha") {
		t.Fatalf("team list marks the current team: %q, %v", out, err)
	}

	if _, err := runCLI("label", "list"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COTASK_TEAM", "alpha")
	if _, err := runCLI("label", "list"); err != nil {
		t.Fatal(err)
	}
	if _, err := runCLI("label", "list", "--team", "01TEAMB"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(seen(), ","); got != ",beta,alpha,01TEAMB" {
		t.Fatalf("team headers: %q", got)
	}
}

func TestLoginKeepsATeamOfTheUserAndDropsAnother(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("COTASK_TOKEN", "")
	t.Setenv("COTASK_TEAM", "")
	t.Setenv("COTASK_API", "")
	srv, _ := teamServer(t)
	api := srv.URL + "/api"

	cfg := &Config{Team: "beta"}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	out, err := runCLI("login", "--api", api, "--email", "a@example.com", "--password", "secret123")
	if err != nil || !strings.Contains(out, "Using team beta") {
		t.Fatalf("login keeps the team: %q, %v", out, err)
	}

	cfg, _ = LoadConfig()
	cfg.Team = "gone"
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	if out, err = runCLI("login", "--api", api, "--email", "a@example.com", "--password", "secret123"); err != nil || strings.Contains(out, "Using team") {
		t.Fatalf("login with two teams selects none: %q, %v", out, err)
	}
	if cfg, _ = LoadConfig(); cfg.Team != "" {
		t.Fatalf("a team that the user is not a member of stays: %q", cfg.Team)
	}
}
