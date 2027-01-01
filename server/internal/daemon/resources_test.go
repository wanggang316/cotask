//go:build unix

package daemon

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gump/cotask/server/internal/models"
)

func initMultiDirRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "services", "api"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "services", "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# root\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "services", "api", "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "services", "web", "app.ts"), []byte("export {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "docs", "guide.md"), []byte("guide\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, dir, "git", "init", "-q", "-b", "main")
	run(t, dir, "git", "add", ".")
	run(t, dir, "git", "commit", "-q", "-m", "initial")
}

func TestWorkspaceSparseCheckoutCone(t *testing.T) {
	tmp := t.TempDir()
	wsBase := filepath.Join(tmp, "ws")
	t.Setenv("COTASK_WORKSPACES", wsBase)

	repo := filepath.Join(tmp, "mono")
	initMultiDirRepo(t, repo)

	op := &models.WorkspaceOp{
		Op:            "provision",
		Name:          "ENG-10",
		Root:          repo,
		Base:          "main",
		Branch:        "cotask/eng-10",
		SparsePaths:   []string{"services/api"},
		ExecutionMode: models.ExecutionModeWorktree,
		Resources: []models.WorkspaceResource{
			{
				ID:            "res-1",
				Kind:          models.ResourceKindLocalDirectory,
				Name:          "mono",
				LocalPath:     repo,
				BaseBranch:    "main",
				SparsePaths:   []string{"services/api"},
				ExecutionMode: models.ExecutionModeWorktree,
				IsPrimary:     true,
			},
		},
	}
	ws, err := provisionWorkspace(context.Background(), op)
	if err != nil {
		t.Fatalf("provisionWorkspace: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ws.Path, "services", "api", "main.go")); err != nil {
		t.Fatalf("expected sparse path file services/api/main.go: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ws.Path, "services", "web")); !os.IsNotExist(err) {
		t.Fatalf("services/web should be excluded by cone sparse-checkout, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(ws.Path, "docs")); !os.IsNotExist(err) {
		t.Fatalf("docs should be excluded by cone sparse-checkout, stat err = %v", err)
	}
	if st := run(t, ws.Path, "git", "status", "--porcelain"); st != "" {
		t.Fatalf("expected clean git status in sparse worktree, got %q", st)
	}
	wantManifest := filepath.Join(wsBase, ".meta", "ENG-10", "resources.json")
	if ws.ManifestPath != wantManifest {
		t.Fatalf("ManifestPath = %q, want %q", ws.ManifestPath, wantManifest)
	}
	if _, err := os.Stat(wantManifest); err != nil {
		t.Fatalf("manifest missing at %s: %v", wantManifest, err)
	}

	// Cleanup removes worktree and .meta/ENG-10.
	if err := cleanupWorkspace(context.Background(), &models.WorkspaceOp{
		Op: "cleanup", Name: "ENG-10", Root: repo, Path: ws.Path, ExecutionMode: models.ExecutionModeWorktree,
	}); err != nil {
		t.Fatalf("cleanupWorkspace: %v", err)
	}
	if _, err := os.Stat(ws.Path); !os.IsNotExist(err) {
		t.Fatalf("worktree should be removed")
	}
	if _, err := os.Stat(filepath.Dir(wantManifest)); !os.IsNotExist(err) {
		t.Fatalf(".meta/ENG-10 should be removed")
	}
}

func TestWorkspaceInPlacePreservesDirectoryAndCleanGitStatus(t *testing.T) {
	tmp := t.TempDir()
	wsBase := filepath.Join(tmp, "ws")
	t.Setenv("COTASK_WORKSPACES", wsBase)

	repo := filepath.Join(tmp, "local-repo")
	initMultiDirRepo(t, repo)

	// Reject filesystem root for in_place.
	if _, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
		Op: "provision", Name: "ENG-ROOT", Root: "/", ExecutionMode: models.ExecutionModeInPlace,
	}); err == nil {
		t.Fatal("in_place on filesystem root must fail")
	}

	op := &models.WorkspaceOp{
		Op:            "provision",
		Name:          "ENG-20",
		Root:          repo,
		Base:          "main",
		ExecutionMode: models.ExecutionModeInPlace,
		Resources: []models.WorkspaceResource{
			{
				ID:            "res-local",
				Kind:          models.ResourceKindLocalDirectory,
				Name:          "local-repo",
				LocalPath:     repo,
				BaseBranch:    "main",
				ExecutionMode: models.ExecutionModeInPlace,
				IsPrimary:     true,
			},
		},
	}
	ws, err := provisionWorkspace(context.Background(), op)
	if err != nil {
		t.Fatalf("provisionWorkspace in_place: %v", err)
	}
	if ws.Path != repo || ws.ExecutionMode != models.ExecutionModeInPlace || !ws.Git {
		t.Fatalf("unexpected in_place workspace result: %+v", ws)
	}
	// Manifest must live outside the repo at <wsBase>/.meta/ENG-20/resources.json.
	wantManifest := filepath.Join(wsBase, ".meta", "ENG-20", "resources.json")
	if ws.ManifestPath != wantManifest {
		t.Fatalf("ManifestPath = %q, want %q", ws.ManifestPath, wantManifest)
	}
	raw, err := os.ReadFile(wantManifest)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	var manifest workspaceManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	if manifest.ExecutionMode != models.ExecutionModeInPlace || len(manifest.Resources) != 1 || manifest.Resources[0].Path != repo {
		t.Fatalf("unexpected manifest content: %+v", manifest)
	}
	// git status --porcelain must remain completely clean!
	if st := run(t, repo, "git", "status", "--porcelain"); st != "" {
		t.Fatalf("in_place repo git status dirty: %q", st)
	}

	// Write a sentinel file inside repo to verify cleanupWorkspace NEVER deletes or touches it.
	sentinel := filepath.Join(repo, "keep-me.txt")
	if err := os.WriteFile(sentinel, []byte("precious\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := cleanupWorkspace(context.Background(), &models.WorkspaceOp{
		Op: "cleanup", Name: "ENG-20", Root: repo, Path: repo, ExecutionMode: models.ExecutionModeInPlace,
	}); err != nil {
		t.Fatalf("cleanupWorkspace in_place: %v", err)
	}
	// Directory and sentinel file must survive untouched.
	got, err := os.ReadFile(sentinel)
	if err != nil || string(got) != "precious\n" {
		t.Fatalf("in_place file damaged by cleanup: %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(repo, "services", "api", "main.go")); err != nil {
		t.Fatalf("tracked file missing after in_place cleanup: %v", err)
	}
	// Only .meta/ENG-20 should be removed.
	if _, err := os.Stat(filepath.Dir(wantManifest)); !os.IsNotExist(err) {
		t.Fatalf(".meta/ENG-20 should be cleaned up")
	}
}

func TestWorkspaceSecondaryGitRepoWithSparsePaths(t *testing.T) {
	tmp := t.TempDir()
	wsBase := filepath.Join(tmp, "ws")
	t.Setenv("COTASK_WORKSPACES", wsBase)

	primaryDir := filepath.Join(tmp, "primary-dir")
	initMultiDirRepo(t, primaryDir)

	secSrc := filepath.Join(tmp, "sec-src")
	initMultiDirRepo(t, secSrc)
	secBare := filepath.Join(tmp, "sec-origin.git")
	run(t, tmp, "git", "clone", "--bare", "-q", secSrc, secBare)

	op := &models.WorkspaceOp{
		Op:            "provision",
		Name:          "ENG-30",
		Root:          primaryDir,
		Base:          "main",
		ExecutionMode: models.ExecutionModeInPlace,
		Resources: []models.WorkspaceResource{
			{
				ID:            "res-primary",
				Kind:          models.ResourceKindLocalDirectory,
				Name:          "primary",
				LocalPath:     primaryDir,
				BaseBranch:    "main",
				ExecutionMode: models.ExecutionModeInPlace,
				IsPrimary:     true,
			},
			{
				ID:            "res-docs",
				Kind:          models.ResourceKindGitRepo,
				Name:          "shared-docs",
				RepoURL:       secBare,
				BaseBranch:    "main",
				SparsePaths:   []string{"docs"},
				ExecutionMode: models.ExecutionModeWorktree,
				IsPrimary:     false,
			},
		},
	}
	ws, err := provisionWorkspace(context.Background(), op)
	if err != nil {
		t.Fatalf("provisionWorkspace with secondary repo: %v", err)
	}
	if len(ws.Resources) != 2 {
		t.Fatalf("expected 2 provisioned resources, got %+v", ws.Resources)
	}
	secPath := ws.Resources[1].Path
	if secPath == "" || strings.HasPrefix(secPath, primaryDir) {
		t.Fatalf("secondary repo path %q must be outside primary dir %q", secPath, primaryDir)
	}
	if _, err := os.Stat(filepath.Join(secPath, "docs", "guide.md")); err != nil {
		t.Fatalf("secondary sparse file docs/guide.md missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(secPath, "services")); !os.IsNotExist(err) {
		t.Fatalf("secondary repo should exclude services/ under cone sparse-checkout")
	}
	if st := run(t, primaryDir, "git", "status", "--porcelain"); st != "" {
		t.Fatalf("primary in_place repo git status dirty: %q", st)
	}
	if st := run(t, secPath, "git", "status", "--porcelain"); st != "" {
		t.Fatalf("secondary worktree git status dirty: %q", st)
	}

	// Cleanup removes secondary worktree and .meta, leaving primaryDir intact.
	if err := cleanupWorkspace(context.Background(), &models.WorkspaceOp{
		Op: "cleanup", Name: "ENG-30", Root: primaryDir, Path: primaryDir, ExecutionMode: models.ExecutionModeInPlace, Resources: op.Resources,
	}); err != nil {
		t.Fatalf("cleanupWorkspace: %v", err)
	}
	if _, err := os.Stat(filepath.Join(primaryDir, "README.md")); err != nil {
		t.Fatalf("primaryDir must survive cleanup: %v", err)
	}
	if _, err := os.Stat(secPath); !os.IsNotExist(err) {
		t.Fatalf("secondary worktree %q should be removed on cleanup", secPath)
	}
	if _, err := os.Stat(filepath.Dir(ws.ManifestPath)); !os.IsNotExist(err) {
		t.Fatalf("meta dir should be removed on cleanup")
	}
}

func TestRunExecPassesProjectResourcesEnv(t *testing.T) {
	tmp := t.TempDir()
	wsBase := filepath.Join(tmp, "ws")
	t.Setenv("COTASK_WORKSPACES", wsBase)

	repo := filepath.Join(tmp, "inplace-repo")
	initMultiDirRepo(t, repo)

	ws, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
		Op:            "provision",
		Name:          "ENG-40",
		Root:          repo,
		Base:          "main",
		ExecutionMode: models.ExecutionModeInPlace,
		Resources: []models.WorkspaceResource{
			{
				ID:            "res-1",
				Kind:          models.ResourceKindLocalDirectory,
				Name:          "inplace-repo",
				LocalPath:     repo,
				BaseBranch:    "main",
				ExecutionMode: models.ExecutionModeInPlace,
				IsPrimary:     true,
			},
		},
	})
	if err != nil {
		t.Fatalf("provisionWorkspace: %v", err)
	}

	outputs := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/complete") {
			var req models.CompleteRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			outputs <- req.Output
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	d := daemonRun{client: newAPIClient(srv.URL, ""), logger: log.Default()}
	d.runExec(context.Background(), &models.ClaimedTask{
		ID:      "exec-1",
		Kind:    "exec",
		WorkDir: ws.Path,
		Env:     map[string]string{"COTASK_PROJECT_RESOURCES": ws.ManifestPath},
		Script:  `printf '%s' "$COTASK_PROJECT_RESOURCES" > "$STEP_OUT"`,
	})
	select {
	case got := <-outputs:
		want := filepath.Join(wsBase, ".meta", "ENG-40", "resources.json")
		if got != want {
			t.Fatalf("COTASK_PROJECT_RESOURCES = %q, want %q", got, want)
		}
	default:
		t.Fatal("exec job did not complete")
	}
	if st := run(t, repo, "git", "status", "--porcelain"); st != "" {
		t.Fatalf("git status after exec dirty: %q", st)
	}
}
