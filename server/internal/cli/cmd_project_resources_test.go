package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProjectResourcesCLI(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("COTASK_TOKEN", "tok")
	t.Setenv("COTASK_TEAM", "alpha")
	t.Setenv("COTASK_TURN_TOKEN", "")

	var lastMethod, lastPath string
	var lastBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastMethod = r.Method
		lastPath = r.URL.Path
		lastBody = nil
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&lastBody)
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/projects":
			_, _ = w.Write([]byte(`[{"id":"p1","key":"ENG","name":"Engineering","status":"active"}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/projects/p1/resources":
			_, _ = w.Write([]byte(`[{"id":"r1","projectId":"p1","kind":"git_repo","name":"core","repoUrl":"https://github.com/acme/core","baseBranch":"main","sparsePaths":["services/api"],"executionMode":"worktree","isPrimary":true}]`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/projects/p1/resources":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"r2","projectId":"p1","kind":"local_directory","name":"laptop","daemonId":"dmn-1","localPath":"/src/app","executionMode":"in_place","isPrimary":true}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/projects/p1/resources/r2":
			_, _ = w.Write([]byte(`{"id":"r2","projectId":"p1","kind":"local_directory","name":"laptop-v2","daemonId":"dmn-1","localPath":"/src/app","executionMode":"in_place","isPrimary":true}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/projects/p1/resources/r2":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	t.Setenv("COTASK_API", srv.URL+"/api")

	out, err := runCLI("project", "resources", "list", "ENG")
	if err != nil {
		t.Fatalf("list: %v\n%s", err, out)
	}
	if !strings.Contains(out, "core") || !strings.Contains(out, "services/api") {
		t.Fatalf("unexpected list output:\n%s", out)
	}

	out, err = runCLI("project", "resources", "add", "ENG",
		"--kind", "local_directory", "--name", "laptop", "--daemon", "dmn-1",
		"--path", "/src/app", "--mode", "in_place", "--primary")
	if err != nil {
		t.Fatalf("add: %v\n%s", err, out)
	}
	if lastMethod != http.MethodPost || lastPath != "/api/projects/p1/resources" || lastBody["executionMode"] != "in_place" || lastBody["isPrimary"] != true {
		t.Fatalf("unexpected add request: %s %s %+v", lastMethod, lastPath, lastBody)
	}

	out, err = runCLI("project", "resources", "update", "ENG", "r2", "--name", "laptop-v2", "--primary", "false")
	if err != nil {
		t.Fatalf("update: %v\n%s", err, out)
	}
	if lastMethod != http.MethodPatch || lastPath != "/api/projects/p1/resources/r2" || lastBody["isPrimary"] != false {
		t.Fatalf("unexpected update request: %s %s %+v", lastMethod, lastPath, lastBody)
	}

	out, err = runCLI("project", "resources", "rm", "ENG", "r2")
	if err != nil {
		t.Fatalf("rm: %v\n%s", err, out)
	}
	if lastMethod != http.MethodDelete || lastPath != "/api/projects/p1/resources/r2" {
		t.Fatalf("unexpected rm request: %s %s", lastMethod, lastPath)
	}
}
