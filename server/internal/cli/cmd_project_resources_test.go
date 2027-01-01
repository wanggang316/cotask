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

func TestDirectAgentAndPRMergePolicyCLI(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("COTASK_TOKEN", "tok")
	t.Setenv("COTASK_TEAM", "alpha")
	t.Setenv("COTASK_TURN_TOKEN", "")

	var lastMethod, lastPath, lastTasksQuery string
	var lastBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastMethod = r.Method
		lastPath = r.URL.Path
		if r.URL.Path == "/api/tasks" {
			lastTasksQuery = r.URL.RawQuery
		}
		lastBody = nil
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&lastBody)
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/projects":
			_, _ = w.Write([]byte(`[{"id":"p1","key":"ENG","name":"Engineering","status":"active","prMergePolicy":"done"}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/projects/p1":
			_, _ = w.Write([]byte(`{"id":"p1","key":"ENG","name":"Engineering","status":"active","prMergePolicy":"done"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/projects/p1/states":
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/agents":
			_, _ = w.Write([]byte(`[{"id":"ag1","name":"Builder"}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/users":
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/skills":
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/projects/p1":
			_, _ = w.Write([]byte(`{"id":"p1","key":"ENG","prMergePolicy":"wake_owner"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/tasks":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"tk1","identifier":"TASK-1","title":"Direct work","status":"todo","assigneeAgentId":"ag1","closeOnMerge":false}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/tasks":
			_, _ = w.Write([]byte(`[{"id":"tk1","identifier":"TASK-1","title":"Direct work","status":"todo","assigneeAgentId":"ag1"}]`))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/tasks/tk1":
			_, _ = w.Write([]byte(`{"id":"tk1","identifier":"TASK-1","title":"Direct work","status":"todo"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	t.Setenv("COTASK_API", srv.URL+"/api")

	// task create with --assignee-agent and --close-on-merge false
	if out, err := runCLI("task", "create", "Direct work", "--status", "todo", "--assignee-agent", "Builder", "--close-on-merge", "false"); err != nil {
		t.Fatalf("task create: %v\n%s", err, out)
	}
	if lastMethod != http.MethodPost || lastPath != "/api/tasks" || lastBody["assigneeAgentId"] != "ag1" || lastBody["closeOnMerge"] != false {
		t.Fatalf("unexpected task create: %s %s %+v", lastMethod, lastPath, lastBody)
	}

	// task list with --assignee-agent filter
	if out, err := runCLI("task", "list", "--assignee-agent", "Builder"); err != nil {
		t.Fatalf("task list: %v\n%s", err, out)
	}
	if !strings.Contains(lastTasksQuery, "assigneeAgentId=ag1") {
		t.Fatalf("expected assigneeAgentId=ag1 in query, got %q", lastTasksQuery)
	}

	// task update clearing assignee-agent (none) and close-on-merge (inherit)
	if out, err := runCLI("task", "update", "TASK-1", "--assignee-agent", "none", "--close-on-merge", "inherit"); err != nil {
		t.Fatalf("task update: %v\n%s", err, out)
	}
	if lastMethod != http.MethodPatch || lastPath != "/api/tasks/tk1" {
		t.Fatalf("unexpected task update: %s %s", lastMethod, lastPath)
	}
	if v, ok := lastBody["assigneeAgentId"]; !ok || v != nil {
		t.Fatalf("expected assigneeAgentId=null in patch body, got %+v", lastBody)
	}
	if v, ok := lastBody["closeOnMerge"]; !ok || v != nil {
		t.Fatalf("expected closeOnMerge=null in patch body, got %+v", lastBody)
	}

	// project set --pr-merge-policy wake_owner
	if out, err := runCLI("project", "set", "ENG", "--pr-merge-policy", "wake_owner"); err != nil {
		t.Fatalf("project set: %v\n%s", err, out)
	}
	if lastMethod != http.MethodPatch || lastPath != "/api/projects/p1" || lastBody["prMergePolicy"] != "wake_owner" {
		t.Fatalf("unexpected project set: %s %s %+v", lastMethod, lastPath, lastBody)
	}
}
