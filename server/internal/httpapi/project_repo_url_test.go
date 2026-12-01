package httpapi_test

import (
	"net/http"
	"testing"
)

// A project names its repository by URL; the workspace of a task on a machine
// without a path of the repository asks the daemon to clone it. A path on the
// machine wins over the URL.
func TestProjectRepositoryURL(t *testing.T) {
	f := newRoomFixture(t)
	c := f.c

	if resp, data := c.do(http.MethodPatch, "/projects/"+f.projectID, map[string]string{"repoUrl": "file:///etc"}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("a URL that is not a repository must be refused: %d %s", resp.StatusCode, data)
	}
	resp, data := c.do(http.MethodPatch, "/projects/"+f.projectID, map[string]string{"repoUrl": "acme/shop", "repoBranch": "develop"})
	var p struct{ RepoURL, RepoBranch string }
	c.mustJSON(data, &p)
	if resp.StatusCode != http.StatusOK || p.RepoURL != "https://github.com/acme/shop" || p.RepoBranch != "develop" {
		t.Fatalf("set the repository: %d %s", resp.StatusCode, data)
	}

	resp, data = c.do(http.MethodPost, "/tasks", map[string]any{
		"title": "Add CSV export", "projectId": f.projectID, "stateId": f.states["Todo"],
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create task: %d %s", resp.StatusCode, data)
	}
	ws := f.mustClaim("workspace")
	if ws.Workspace == nil || ws.Workspace.Root != "" || ws.Workspace.URL != "https://github.com/acme/shop" ||
		ws.Workspace.Base != "develop" || ws.Workspace.Branch != "cotask/eng-1" {
		t.Fatalf("workspace job: %+v", ws.Workspace)
	}

	// The path of this machine wins.
	if resp, data := c.do(http.MethodPost, "/projects/"+f.projectID+"/repos", map[string]string{
		"daemonId": "dmn-1", "root": "/src/shop", "baseBranch": "main",
	}); resp.StatusCode != http.StatusOK {
		t.Fatalf("set the path: %d %s", resp.StatusCode, data)
	}
	resp, _ = c.do(http.MethodPost, "/tasks", map[string]any{
		"title": "Second", "projectId": f.projectID, "stateId": f.states["Todo"],
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatal("create the second task")
	}
	ws = f.mustClaim("workspace")
	if ws.Workspace.Root != "/src/shop" || ws.Workspace.URL != "" || ws.Workspace.Base != "main" {
		t.Fatalf("workspace job with a path: %+v", ws.Workspace)
	}

	// An empty URL removes the repository.
	_, data = c.do(http.MethodPatch, "/projects/"+f.projectID, map[string]string{"repoUrl": ""})
	c.mustJSON(data, &p)
	if p.RepoURL != "" {
		t.Fatalf("remove the repository: %s", data)
	}
}
