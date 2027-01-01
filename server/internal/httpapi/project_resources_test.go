package httpapi_test

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/gump/cotask/server/internal/models"
)

func TestProjectResourcesAPIAndTwoWaySync(t *testing.T) {
	f := newTableFixture(t)
	c := f.c

	// Create a second project to verify cross-project 404 isolation.
	resp, data := c.do(http.MethodPost, "/projects", map[string]any{"name": "Other", "key": "OTH"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create second project: %d %s", resp.StatusCode, data)
	}
	var otherProj struct{ ID string }
	c.mustJSON(data, &otherProj)

	// 1. POST git_repo resource with sparsePaths.
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/resources", map[string]any{
		"kind":        "git_repo",
		"name":        "core-mono",
		"repoUrl":     "acme/core",
		"baseBranch":  "main",
		"sparsePaths": []string{"services/api/", "libs/common", "services/api"},
		"isPrimary":   true,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create git_repo: %d %s", resp.StatusCode, data)
	}
	var res1 models.ProjectResource
	c.mustJSON(data, &res1)
	if res1.RepoURL != "https://github.com/acme/core" || !res1.IsPrimary || len(res1.SparsePaths) != 2 || res1.SparsePaths[0] != "services/api" {
		t.Fatalf("unexpected res1: %+v", res1)
	}
	// Legacy project fields synced.
	_, data = c.do(http.MethodGet, "/projects/"+f.projectID, nil)
	var proj struct{ RepoURL, RepoBranch string }
	c.mustJSON(data, &proj)
	if proj.RepoURL != "https://github.com/acme/core" || proj.RepoBranch != "main" {
		t.Fatalf("legacy project fields not synced: %+v", proj)
	}

	// Reject invalid sparsePaths and in_place on git_repo.
	for _, bad := range []map[string]any{
		{"kind": "git_repo", "name": "bad-sparse", "repoUrl": "acme/x", "sparsePaths": []string{"../escape"}},
		{"kind": "git_repo", "name": "bad-git", "repoUrl": "acme/x", "sparsePaths": []string{".git/config"}},
		{"kind": "git_repo", "name": "bad-mode", "repoUrl": "acme/x", "executionMode": "in_place"},
	} {
		if resp, data := c.do(http.MethodPost, "/projects/"+f.projectID+"/resources", bad); resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for %+v, got %d %s", bad, resp.StatusCode, data)
		}
	}

	// 2. Add a second git_repo and promote it on delete of first.
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/resources", map[string]any{
		"kind":       "git_repo",
		"name":       "docs-repo",
		"repoUrl":    "acme/docs",
		"baseBranch": "docs-main",
		"isPrimary":  false,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create second git_repo: %d %s", resp.StatusCode, data)
	}
	var res2 models.ProjectResource
	c.mustJSON(data, &res2)

	// Cross-project PATCH / DELETE returns 404.
	if resp, _ := c.do(http.MethodPatch, "/projects/"+otherProj.ID+"/resources/"+res1.ID, map[string]any{"name": "hijack"}); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-project PATCH = %d, want 404", resp.StatusCode)
	}
	if resp, _ := c.do(http.MethodDelete, "/projects/"+otherProj.ID+"/resources/"+res1.ID, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-project DELETE = %d, want 404", resp.StatusCode)
	}

	// Delete primary git_repo -> second becomes primary and projects.repo_url updates.
	if resp, data := c.do(http.MethodDelete, "/projects/"+f.projectID+"/resources/"+res1.ID, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete res1: %d %s", resp.StatusCode, data)
	}
	_, data = c.do(http.MethodGet, "/projects/"+f.projectID, nil)
	c.mustJSON(data, &proj)
	if proj.RepoURL != "https://github.com/acme/docs" || proj.RepoBranch != "docs-main" {
		t.Fatalf("legacy repo not promoted: %+v", proj)
	}

	// 3. Create local_directory for caller's daemon (dmn-1) in in_place mode.
	if resp, data := c.do(http.MethodPost, "/projects/"+f.projectID+"/resources", map[string]any{
		"kind":          "local_directory",
		"name":          "bad-root",
		"daemonId":      "dmn-1",
		"localPath":     "/",
		"executionMode": "in_place",
	}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("root path should be rejected: %d %s", resp.StatusCode, data)
	}
	if resp, data := c.do(http.MethodPost, "/projects/"+f.projectID+"/resources", map[string]any{
		"kind":          "local_directory",
		"name":          "unowned-daemon",
		"daemonId":      "dmn-not-mine",
		"localPath":     "/tmp/local-checkout",
		"executionMode": "in_place",
	}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("unowned daemon should be 403: %d %s", resp.StatusCode, data)
	}

	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/resources", map[string]any{
		"kind":          "local_directory",
		"name":          "laptop-main",
		"daemonId":      "dmn-1",
		"localPath":     "/Users/gump/dev/secret-local-path",
		"baseBranch":    "main",
		"executionMode": "in_place",
		"isPrimary":     true,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create local_directory: %d %s", resp.StatusCode, data)
	}
	var localRes models.ProjectResource
	c.mustJSON(data, &localRes)
	if localRes.ExecutionMode != "in_place" || localRes.LocalPath != "/Users/gump/dev/secret-local-path" {
		t.Fatalf("unexpected localRes: %+v", localRes)
	}
	// Legacy /repos reflects primary local_directory.
	_, data = c.do(http.MethodGet, "/projects/"+f.projectID+"/repos", nil)
	var legacyRepos []models.ProjectRepo
	c.mustJSON(data, &legacyRepos)
	if len(legacyRepos) != 1 || legacyRepos[0].Root != "/Users/gump/dev/secret-local-path" {
		t.Fatalf("legacy /repos not synced: %+v", legacyRepos)
	}

	// 4. Cross-user privacy: another team member does NOT see owner's local_path on GET or in prompts.
	resp, data = c.do(http.MethodPost, "/teams/"+c.team+"/join-links", map[string]any{"role": "member"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create join link: %d %s", resp.StatusCode, data)
	}
	var jl struct{ Code string }
	c.mustJSON(data, &jl)
	member := &client{t: t, base: c.base}
	resp, data = member.do(http.MethodPost, "/auth/register", map[string]any{
		"email": "member@example.com", "name": "Member", "password": "password123", "joinCode": jl.Code,
	})
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("register member: %d %s", resp.StatusCode, data)
	}
	var authRes struct{ Token string }
	member.mustJSON(data, &authRes)
	member.token = authRes.Token
	if resp, data := member.do(http.MethodPost, "/join/"+jl.Code, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("member join team: %d %s", resp.StatusCode, data)
	}
	member.team = c.team

	// Member cannot create git_repo (403).
	if resp, data := member.do(http.MethodPost, "/projects/"+f.projectID+"/resources", map[string]any{
		"kind": "git_repo", "name": "unauthorized", "repoUrl": "acme/unauth",
	}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("member git_repo create = %d %s, want 403", resp.StatusCode, data)
	}

	// Member GET /resources sees git_repo but NOT owner's local_directory.
	resp, data = member.do(http.MethodGet, "/projects/"+f.projectID+"/resources", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("member GET resources: %d %s", resp.StatusCode, data)
	}
	if strings.Contains(string(data), "/Users/gump/dev/secret-local-path") {
		t.Fatalf("cross-user local_path leaked on GET: %s", data)
	}
	var memberList []models.ProjectResource
	member.mustJSON(data, &memberList)
	if len(memberList) != 1 || memberList[0].Kind != "git_repo" {
		t.Fatalf("member resources = %+v, want only 1 git_repo", memberList)
	}

	// Member cannot spoof userId on local_directory creation.
	if resp, data := member.do(http.MethodPost, "/projects/"+f.projectID+"/resources", map[string]any{
		"kind":      "local_directory",
		"name":      "spoof",
		"userId":    *localRes.UserID,
		"daemonId":  "dmn-1",
		"localPath": "/tmp/spoof",
	}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("spoofed userId = %d %s, want 403", resp.StatusCode, data)
	}

	// 5. Bot prompt NEVER includes local_path even when local_directory exists.
	_, _ = c.do(http.MethodPatch, "/projects/"+f.projectID, map[string]any{"description": "Project Alpha overview."})
	f.say("What repositories do we have?")
	botJob := f.mustClaim("turn")
	if !strings.Contains(botJob.Prompt, "## Project overview") || !strings.Contains(botJob.Prompt, "Project Alpha overview.") || !strings.Contains(botJob.Prompt, "https://github.com/acme/docs") {
		t.Fatalf("bot prompt missing Project overview:\n%s", botJob.Prompt)
	}
	if strings.Contains(botJob.Prompt, "/Users/gump/dev/secret-local-path") {
		t.Fatalf("bot prompt leaked local_path:\n%s", botJob.Prompt)
	}

	// 6. Bot authorization: git_repo -> 202 Proposal (+ applier works); local_directory -> 403.
	bot := &client{t: t, base: c.base, token: c.token, turn: botJob.Env["COTASK_TURN_TOKEN"]}

	// Bot GET /resources hides local_directory paths.
	resp, data = bot.do(http.MethodGet, "/projects/"+f.projectID+"/resources", nil)
	if resp.StatusCode != http.StatusOK || strings.Contains(string(data), "/Users/gump/dev/secret-local-path") {
		t.Fatalf("bot GET resources leaked local_path or failed: %d %s", resp.StatusCode, data)
	}

	// Bot POST local_directory -> 403.
	if resp, data := bot.do(http.MethodPost, "/projects/"+f.projectID+"/resources", map[string]any{
		"kind": "local_directory", "name": "bot-local", "daemonId": "dmn-1", "localPath": "/tmp/bot",
	}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("bot POST local_directory = %d %s, want 403", resp.StatusCode, data)
	}
	// Bot PATCH local_directory -> 403.
	if resp, data := bot.do(http.MethodPatch, "/projects/"+f.projectID+"/resources/"+localRes.ID, map[string]any{
		"name": "rename-local",
	}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("bot PATCH local_directory = %d %s, want 403", resp.StatusCode, data)
	}
	// Bot DELETE local_directory -> 403.
	if resp, data := bot.do(http.MethodDelete, "/projects/"+f.projectID+"/resources/"+localRes.ID, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("bot DELETE local_directory = %d %s, want 403", resp.StatusCode, data)
	}

	// Bot POST git_repo -> 202 Proposal.
	resp, data = bot.do(http.MethodPost, "/projects/"+f.projectID+"/resources", map[string]any{
		"kind":        "git_repo",
		"name":        "sdk-repo",
		"repoUrl":     "acme/sdk",
		"baseBranch":  "main",
		"sparsePaths": []string{"packages/sdk"},
	})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("bot POST git_repo = %d %s, want 202", resp.StatusCode, data)
	}
	var prop struct {
		Status   string `json:"status"`
		Proposal int64  `json:"proposal"`
	}
	bot.mustJSON(data, &prop)
	if prop.Status != "proposed" || prop.Proposal <= 0 {
		t.Fatalf("unexpected proposal response: %+v", prop)
	}
	// Admin applies the proposal -> resource is created.
	if resp, data := c.do(http.MethodPost, "/projects/"+f.projectID+"/channel/proposals/"+strconv.FormatInt(prop.Proposal, 10)+"/apply", nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("apply git_repo proposal: %d %s", resp.StatusCode, data)
	}
	_, data = c.do(http.MethodGet, "/projects/"+f.projectID+"/resources", nil)
	var allRes []models.ProjectResource
	c.mustJSON(data, &allRes)
	var sdkID string
	for _, r := range allRes {
		if r.Name == "sdk-repo" && r.RepoURL == "https://github.com/acme/sdk" {
			sdkID = r.ID
		}
	}
	if sdkID == "" {
		t.Fatalf("applied proposal did not create sdk-repo: %+v", allRes)
	}

	// Bot PATCH & DELETE git_repo -> 202 Proposal, and applier works.
	resp, data = bot.do(http.MethodPatch, "/projects/"+f.projectID+"/resources/"+sdkID, map[string]any{"baseBranch": "v2"})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("bot PATCH git_repo = %d %s, want 202", resp.StatusCode, data)
	}
	bot.mustJSON(data, &prop)
	if resp, data := c.do(http.MethodPost, "/projects/"+f.projectID+"/channel/proposals/"+strconv.FormatInt(prop.Proposal, 10)+"/apply", nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("apply PATCH git_repo proposal: %d %s", resp.StatusCode, data)
	}

	resp, data = bot.do(http.MethodDelete, "/projects/"+f.projectID+"/resources/"+sdkID, nil)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("bot DELETE git_repo = %d %s, want 202", resp.StatusCode, data)
	}
	bot.mustJSON(data, &prop)
	if resp, data := c.do(http.MethodPost, "/projects/"+f.projectID+"/channel/proposals/"+strconv.FormatInt(prop.Proposal, 10)+"/apply", nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("apply DELETE git_repo proposal: %d %s", resp.StatusCode, data)
	}
	_, data = c.do(http.MethodGet, "/projects/"+f.projectID+"/resources", nil)
	c.mustJSON(data, &allRes)
	for _, r := range allRes {
		if r.ID == sdkID {
			t.Fatalf("sdk-repo should have been deleted by applied proposal")
		}
	}

	// 7. Daemon task claim payload delivers resolved resources (git_repo + caller daemon's local_directory).
	resp, data = c.do(http.MethodPost, "/tasks", map[string]any{
		"title": "Run with resources", "projectId": f.projectID, "stateId": f.states["Todo"],
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create task: %d %s", resp.StatusCode, data)
	}
	ws := f.mustClaim("workspace")
	if ws.Workspace == nil || ws.Workspace.ExecutionMode != "in_place" || ws.Workspace.Root != "/Users/gump/dev/secret-local-path" {
		t.Fatalf("workspace op did not pick in_place local_directory: %+v", ws.Workspace)
	}
	if len(ws.ProjectResources) != 2 {
		t.Fatalf("claimed task ProjectResources len = %d, want 2: %+v", len(ws.ProjectResources), ws.ProjectResources)
	}
}
