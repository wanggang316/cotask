package cli

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fileServer answers the content route of one attachment like the API: it
// needs the team header and redirects to the storage. It records the headers
// of the API request and of the storage request.
func fileServer(t *testing.T) (*httptest.Server, *http.Header, *http.Header) {
	t.Helper()
	var api, storage http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/attachments/01FILE/content":
			api = r.Header.Clone()
			if r.Header.Get("X-Cotask-Team") == "" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"select a team with the header X-Cotask-Team"}`))
				return
			}
			http.Redirect(w, r, "/storage/image.png", http.StatusFound)
		case "/storage/image.png":
			storage = r.Header.Clone()
			w.Header().Set("Content-Disposition", `inline; filename="image.png"`)
			_, _ = w.Write([]byte("PNGDATA"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &api, &storage
}

func TestFilesGetSendsTheTeam(t *testing.T) {
	cases := []struct {
		name       string
		envTeam    string
		turnToken  string
		configTeam string
		want       string
	}{
		{name: "agent turn", envTeam: "gumpw", turnToken: "turn-tok", want: "gumpw"},
		{name: "signed-in user", configTeam: "alpha", want: "alpha"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", home)
			t.Setenv("COTASK_TOKEN", "tok")
			t.Setenv("COTASK_TEAM", tc.envTeam)
			t.Setenv("COTASK_TURN_TOKEN", tc.turnToken)
			srv, api, storage := fileServer(t)
			t.Setenv("COTASK_API", srv.URL+"/api")
			if tc.configTeam != "" {
				if err := (&Config{Team: tc.configTeam}).Save(); err != nil {
					t.Fatal(err)
				}
			}

			dst := filepath.Join(t.TempDir(), "out.png")
			out, err := runCLI("files", "get", "01FILE", "-o", dst)
			if err != nil {
				t.Fatalf("files get: %v (%s)", err, out)
			}
			if got := api.Get("X-Cotask-Team"); got != tc.want {
				t.Errorf("team header = %q, want %q", got, tc.want)
			}
			if got := api.Get("X-Cotask-Turn-Token"); got != tc.turnToken {
				t.Errorf("turn token header = %q, want %q", got, tc.turnToken)
			}
			if got := api.Get("Authorization"); got != "Bearer tok" {
				t.Errorf("authorization = %q", got)
			}
			if *storage == nil {
				t.Fatal("the storage was not requested")
			}
			data, err := os.ReadFile(dst)
			if err != nil || string(data) != "PNGDATA" {
				t.Fatalf("saved file = %q, %v", data, err)
			}
			if !strings.Contains(out, "saved "+dst) {
				t.Errorf("output = %q", out)
			}
		})
	}
}

func TestFilesGetWithoutTeamTellsHowToSelectOne(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("COTASK_TOKEN", "tok")
	t.Setenv("COTASK_TEAM", "")
	t.Setenv("COTASK_TURN_TOKEN", "")
	srv, _, _ := fileServer(t)
	t.Setenv("COTASK_API", srv.URL+"/api")

	_, err := runCLI("files", "get", "01FILE", "-o", filepath.Join(t.TempDir(), "out.png"))
	if err == nil || !strings.Contains(err.Error(), "cotask team use") {
		t.Fatalf("err = %v, want the hint to select a team", err)
	}
}
