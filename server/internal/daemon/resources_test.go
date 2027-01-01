//go:build unix

package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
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

func canonTempDir(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(d); err == nil {
		return resolved
	}
	return d
}

func TestWorkspaceSparseCheckoutCone(t *testing.T) {
	tmp := canonTempDir(t)
	wsBase := filepath.Join(tmp, "ws")
	t.Setenv("COTASK_WORKSPACES", wsBase)

	repo := filepath.Join(tmp, "mono")
	initMultiDirRepo(t, repo)

	op := &models.WorkspaceOp{
		Op:            "provision",
		Name:          "ENG-10",
		TaskID:        "task-eng-10",
		StorageKey:    "ENG-10",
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
		Op: "cleanup", Name: "ENG-10", TaskID: "task-eng-10", StorageKey: ws.StorageKey, Root: repo, Path: ws.Path, ExecutionMode: models.ExecutionModeWorktree,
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
	tmp := canonTempDir(t)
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
		TaskID:        "task-eng-20",
		StorageKey:    "ENG-20",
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
		Op: "cleanup", TaskID: "task-eng-20", Name: "ENG-20", StorageKey: ws.StorageKey, Root: repo, Path: repo, ExecutionMode: models.ExecutionModeInPlace,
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
	tmp := canonTempDir(t)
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
		TaskID:        "task-eng-30",
		StorageKey:    "ENG-30",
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
		Op: "cleanup", TaskID: "task-eng-30", Name: "ENG-30", StorageKey: ws.StorageKey, Root: primaryDir, Path: primaryDir, ExecutionMode: models.ExecutionModeInPlace, Resources: op.Resources,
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
	tmp := canonTempDir(t)
	wsBase := filepath.Join(tmp, "ws")
	t.Setenv("COTASK_WORKSPACES", wsBase)

	repo := filepath.Join(tmp, "inplace-repo")
	initMultiDirRepo(t, repo)

	ws, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
		Op:            "provision",
		Name:          "ENG-40",
		TaskID:        "task-eng-40",
		StorageKey:    "ENG-40",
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

func TestReviewR1_Batch4_DaemonSafetyIsolationAndUnwind(t *testing.T) {
	t.Run("F2_F7_symlink_root_and_overlap_and_meta_escape_rejected", func(t *testing.T) {
		tmp := canonTempDir(t)
		wsBase := filepath.Join(tmp, "ws")
		t.Setenv("COTASK_WORKSPACES", wsBase)

		// F7: primary symlink pointing to / is rejected.
		rootLink := filepath.Join(tmp, "rootlink")
		if err := os.Symlink("/", rootLink); err != nil {
			t.Fatal(err)
		}
		if _, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "provision", Name: "ENG-1", StorageKey: "task-root-g1", Root: rootLink, ExecutionMode: models.ExecutionModeInPlace,
		}); err == nil {
			t.Fatal("primary symlink to / must be rejected")
		}

		// F7: secondary symlink pointing to / is rejected before creating scratch dir.
		if _, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "provision", Name: "ENG-2", StorageKey: "task-secroot-g1",
			Resources: []models.WorkspaceResource{
				{ID: "r-sec", Kind: models.ResourceKindLocalDirectory, Name: "sec-root", LocalPath: rootLink, ExecutionMode: models.ExecutionModeInPlace},
			},
		}); err == nil {
			t.Fatal("secondary symlink to / must be rejected")
		}
		if _, err := os.Stat(filepath.Join(wsBase, "scratch", "task-secroot-g1")); !os.IsNotExist(err) {
			t.Fatalf("scratch dir should not be created when secondary preflight fails: %v", err)
		}

		// F2: in_place directory overlapping workspaceBase in either direction is rejected,
		// AND cleanup refuses to delete an in_place directory parked inside .secondary/<key>/owned.
		nestedInPlace := filepath.Join(wsBase, ".secondary", "task-nested-g1", "owned")
		if err := os.MkdirAll(nestedInPlace, 0o755); err != nil {
			t.Fatal(err)
		}
		sentinel := filepath.Join(nestedInPlace, "keep")
		if err := os.WriteFile(sentinel, []byte("keep\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "provision", Name: "TASK-2", StorageKey: "task-nested-g1", Root: nestedInPlace, ExecutionMode: models.ExecutionModeInPlace,
		}); err == nil {
			t.Fatal("in_place inside workspaceBase must be rejected on provision")
		}
		if err := cleanupWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "cleanup", Name: "TASK-2", StorageKey: "task-nested-g1", Path: nestedInPlace, Root: nestedInPlace, ExecutionMode: models.ExecutionModeInPlace,
		}); err == nil {
			t.Fatal("cleanup must refuse when in_place overlaps daemon workspaceBase")
		}
		if got, err := os.ReadFile(sentinel); err != nil || string(got) != "keep\n" {
			t.Fatalf("nested in_place sentinel was damaged by cleanup: %q %v", got, err)
		}

		// F2: in_place ancestor of workspaceBase is also rejected.
		if _, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "provision", Name: "TASK-3", StorageKey: "task-anc-g1", Root: tmp, ExecutionMode: models.ExecutionModeInPlace,
		}); err == nil {
			t.Fatal("in_place ancestor of workspaceBase must be rejected")
		}

		// F2: symlinked .meta pointing outside workspaceBase is refused on write AND on cleanup!
		wsBase2 := filepath.Join(tmp, "ws2")
		t.Setenv("COTASK_WORKSPACES", wsBase2)
		outside := filepath.Join(tmp, "outside-meta")
		outsideSub := filepath.Join(outside, "task-esc-g1")
		if err := os.MkdirAll(outsideSub, 0o755); err != nil {
			t.Fatal(err)
		}
		outsideSentinel := filepath.Join(outsideSub, "precious.txt")
		if err := os.WriteFile(outsideSentinel, []byte("untouched\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(wsBase2, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(wsBase2, ".meta")); err != nil {
			t.Fatal(err)
		}
		repo := filepath.Join(tmp, "clean-repo")
		initMultiDirRepo(t, repo)
		if _, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "provision", Name: "TASK-1", StorageKey: "task-esc-g1", Root: repo, ExecutionMode: models.ExecutionModeInPlace,
		}); err == nil {
			t.Fatal("provision must refuse symlinked .meta directory")
		}
		if _, err := os.Stat(filepath.Join(outsideSub, "resources.json")); !os.IsNotExist(err) {
			t.Fatalf("manifest escaped through .meta symlink: %v", err)
		}
		if err := cleanupWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "cleanup", Name: "TASK-1", StorageKey: "task-esc-g1", Path: repo, Root: repo, ExecutionMode: models.ExecutionModeInPlace,
		}); err == nil {
			t.Fatal("cleanup must refuse symlinked .meta directory")
		}
		if got, err := os.ReadFile(outsideSentinel); err != nil || string(got) != "untouched\n" {
			t.Fatalf("external directory damaged through .meta symlink: %q %v", got, err)
		}
	})

	t.Run("F3_storage_key_isolation_and_branch_collision_safety", func(t *testing.T) {
		tmp := canonTempDir(t)
		wsBase := filepath.Join(tmp, "ws")
		t.Setenv("COTASK_WORKSPACES", wsBase)

		// Two teams with identical identifier TASK-1 get separate scratch directories via StorageKey.
		ws1, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "provision", Name: "TASK-1", TaskID: "teamA-task1", StorageKey: "teamA-task1-g1",
		})
		if err != nil {
			t.Fatal(err)
		}
		ws2, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "provision", Name: "TASK-1", TaskID: "teamB-task1", StorageKey: "teamB-task1-g1",
		})
		if err != nil {
			t.Fatal(err)
		}
		if ws1.Path == ws2.Path {
			t.Fatalf("distinct tasks collided on scratch path: %q", ws1.Path)
		}
		sentinel2 := filepath.Join(ws2.Path, "b.txt")
		if err := os.WriteFile(sentinel2, []byte("teamB\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		// Closing team A's task must NOT remove team B's scratch workspace.
		if err := cleanupWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "cleanup", Name: "TASK-1", TaskID: "teamA-task1", StorageKey: "teamA-task1-g1", Path: ws1.Path,
		}); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(sentinel2); err != nil || string(got) != "teamB\n" {
			t.Fatalf("team B workspace damaged by team A cleanup: %q %v", got, err)
		}

		// Two projects sharing the same repo and identical key ENG-1 get separate worktrees and branches.
		repo := filepath.Join(tmp, "shared-repo")
		initMultiDirRepo(t, repo)
		wt1, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "provision", Name: "ENG-1", TaskID: "proj1-eng1", StorageKey: "proj1-eng1-g1", Root: repo, Base: "main", Branch: "cotask/eng-1",
		})
		if err != nil {
			t.Fatal(err)
		}
		wt2, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "provision", Name: "ENG-1", TaskID: "proj2-eng1", StorageKey: "proj2-eng1-g1", Root: repo, Base: "main", Branch: "cotask/eng-1",
		})
		if err != nil {
			t.Fatal(err)
		}
		if wt1.Path == wt2.Path || wt1.Branch == wt2.Branch || wt1.ManifestPath == wt2.ManifestPath {
			t.Fatalf("shared-repo equal-key tasks collided: wt1=%+v wt2=%+v", wt1, wt2)
		}
	})

	t.Run("F12_F13_sparse_in_place_rejected_and_partial_provision_unwinds", func(t *testing.T) {
		tmp := canonTempDir(t)
		wsBase := filepath.Join(tmp, "ws")
		t.Setenv("COTASK_WORKSPACES", wsBase)

		repo := filepath.Join(tmp, "repo")
		initMultiDirRepo(t, repo)

		// F12: daemon rejects in_place + non-empty sparsePaths.
		if _, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "provision", Name: "ENG-1", TaskID: "t-sp-1", StorageKey: "sp-inplace-g1", Root: repo, SparsePaths: []string{"src"}, ExecutionMode: models.ExecutionModeInPlace,
		}); err == nil {
			t.Fatal("daemon must reject in_place with non-empty sparsePaths")
		}
		// F12: daemon rejects flag-like sparse paths.
		if _, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "provision", Name: "ENG-2", TaskID: "t-sp-2", StorageKey: "sp-flags-g1", Root: repo, Branch: "cotask/eng-2", SparsePaths: []string{"-x", "--upload-pack"}, ExecutionMode: models.ExecutionModeWorktree,
		}); err == nil {
			t.Fatal("daemon must reject leading-hyphen sparsePaths")
		}

		// F13: partial failure after primary scratch creation unwinds newly created scratch dir.
		_, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "provision", Name: "ENG-3", TaskID: "t-unwind", StorageKey: "unwind-g1",
			Resources: []models.WorkspaceResource{
				{ID: "r-bad-git", Kind: models.ResourceKindGitRepo, Name: "bad-sec", RepoURL: filepath.Join(tmp, "nonexistent.git"), ExecutionMode: models.ExecutionModeWorktree},
			},
		})
		if err == nil {
			t.Fatal("expected provision failure on nonexistent secondary git repo")
		}
		if _, statErr := os.Stat(filepath.Join(wsBase, "scratch", "unwind-g1")); !os.IsNotExist(statErr) {
			t.Fatalf("failed provision left orphaned scratch dir: %v", statErr)
		}
		if _, statErr := os.Stat(filepath.Join(wsBase, ".secondary", "unwind-g1")); !os.IsNotExist(statErr) {
			t.Fatalf("failed provision left orphaned .secondary dir: %v", statErr)
		}
	})
}

func TestReviewR2_DaemonStorageBranchAndLedgerHardening(t *testing.T) {
	t.Run("R2_2_leaf_symlink_repos_hijack_preexisting_dir_and_case_overlap", func(t *testing.T) {
		tmp := canonTempDir(t)
		wsBase := filepath.Join(tmp, "Storage")
		t.Setenv("COTASK_WORKSPACES", wsBase)
		if err := os.MkdirAll(wsBase, 0o755); err != nil {
			t.Fatal(err)
		}

		// 1) Pre-existing scratch dir with sentinel must fail closed and remain intact.
		preScratch := filepath.Join(wsBase, "scratch", "pre-existing-key")
		if err := os.MkdirAll(preScratch, 0o755); err != nil {
			t.Fatal(err)
		}
		sentinel := filepath.Join(preScratch, "sentinel.txt")
		if err := os.WriteFile(sentinel, []byte("do-not-delete\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "provision", Name: "TASK-1", TaskID: "t-pre", StorageKey: "pre-existing-key",
		}); err == nil {
			t.Fatal("provision must refuse pre-existing unmanaged scratch directory")
		}
		if got, err := os.ReadFile(sentinel); err != nil || string(got) != "do-not-delete\n" {
			t.Fatalf("pre-existing scratch sentinel damaged: %q %v", got, err)
		}

		// 2) Leaf symlink at worktree target must be rejected.
		repo := filepath.Join(tmp, "repo-leaf")
		initMultiDirRepo(t, repo)
		outsideTarget := filepath.Join(tmp, "outside-leaf")
		if err := os.MkdirAll(outsideTarget, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(wsBase, "repo-leaf"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outsideTarget, filepath.Join(wsBase, "repo-leaf", "leaf-sym-key")); err != nil {
			t.Fatal(err)
		}
		if _, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "provision", Name: "TASK-1", TaskID: "t-leaf", StorageKey: "leaf-sym-key", Root: repo, Branch: "cotask/task-1",
		}); err == nil {
			t.Fatal("provision must reject leaf symlink at worktree path")
		}

		// 3) Pre-existing unmanaged directory in .repos without .cotask-managed-clone must be refused without deletion or set-url.
		origin := filepath.Join(tmp, "origin.git")
		run(t, tmp, "git", "init", "-q", "--bare", "-b", "main", origin)
		unmanagedClone := clonePath(wsBase, origin)
		if err := os.MkdirAll(unmanagedClone, 0o755); err != nil {
			t.Fatal(err)
		}
		unmanagedFile := filepath.Join(unmanagedClone, "keep.txt")
		if err := os.WriteFile(unmanagedFile, []byte("unmanaged\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := ensureClone(context.Background(), wsBase, origin); err == nil {
			t.Fatal("ensureClone must refuse pre-existing directory without managed marker")
		}
		if got, err := os.ReadFile(unmanagedFile); err != nil || string(got) != "unmanaged\n" {
			t.Fatalf("unmanaged .repos directory was modified or deleted: %q %v", got, err)
		}

		// 4) Symlinked .repos directory must be rejected.
		wsSymRepos := filepath.Join(tmp, "ws-sym-repos")
		if err := os.MkdirAll(wsSymRepos, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outsideTarget, filepath.Join(wsSymRepos, ".repos")); err != nil {
			t.Fatal(err)
		}
		if _, err := ensureClone(context.Background(), wsSymRepos, origin); err == nil {
			t.Fatal("ensureClone must reject symlinked .repos directory")
		}

		// 5) Case-insensitive overlap (Storage vs storage/child) on case-insensitive FS must be caught via os.SameFile.
		lowerBase := filepath.Join(tmp, "storage")
		fiUpper, uerr := os.Stat(wsBase)
		fiLower, lerr := os.Stat(lowerBase)
		if uerr == nil && lerr == nil && os.SameFile(fiUpper, fiLower) {
			child := filepath.Join(lowerBase, "child")
			if err := os.MkdirAll(child, 0o755); err != nil {
				t.Fatal(err)
			}
			if _, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
				Op: "provision", Name: "CASE-1", StorageKey: "case-overlap-key", Root: child, ExecutionMode: models.ExecutionModeInPlace,
			}); err == nil {
				t.Fatal("in_place child via case-insensitive alias of workspaceBase must be rejected")
			}
		}
	})

	t.Run("R2_3_sequential_task_branch_isolation_and_concurrent_provisions", func(t *testing.T) {
		tmp := canonTempDir(t)
		wsBase := filepath.Join(tmp, "ws")
		t.Setenv("COTASK_WORKSPACES", wsBase)

		repo := filepath.Join(tmp, "shared-repo")
		initMultiDirRepo(t, repo)
		baseHead := run(t, repo, "git", "rev-parse", "HEAD")

		// Task 1 provisions, commits on cotask/task-1, and cleans up.
		ws1, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "provision", Name: "TASK-1", TaskID: "task-alpha", StorageKey: "task-alpha-u1", Root: repo, Branch: "cotask/task-1",
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(ws1.Path, "alpha.txt"), []byte("alpha-only\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		run(t, ws1.Path, "git", "add", "alpha.txt")
		run(t, ws1.Path, "git", "commit", "-q", "-m", "alpha work")
		if err := cleanupWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "cleanup", TaskID: "task-alpha", StorageKey: ws1.StorageKey,
		}); err != nil {
			t.Fatal(err)
		}

		// Task 2 with the SAME display identifier TASK-1 must NOT inherit Task 1's branch or commits!
		ws2, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "provision", Name: "TASK-1", TaskID: "task-beta", StorageKey: "task-beta-u1", Root: repo, Branch: "cotask/task-1",
		})
		if err != nil {
			t.Fatal(err)
		}
		if ws2.Branch == ws1.Branch {
			t.Fatalf("Task 2 reused Task 1's branch %q", ws2.Branch)
		}
		if gotHead := run(t, ws2.Path, "git", "rev-parse", "HEAD"); gotHead != baseHead {
			t.Fatalf("Task 2 inherited Task 1's commits: head=%s want base=%s", gotHead, baseHead)
		}
		if _, err := os.Stat(filepath.Join(ws2.Path, "alpha.txt")); !os.IsNotExist(err) {
			t.Fatal("Task 2 worktree contains Task 1's file")
		}

		// Concurrent provisions on the same shared repo must succeed without ref lock errors.
		const workers = 4
		errs := make(chan error, workers)
		branches := make(chan string, workers)
		for i := 0; i < workers; i++ {
			idx := i
			go func() {
				res, perr := provisionWorkspace(context.Background(), &models.WorkspaceOp{
					Op:         "provision",
					Name:       "TASK-1",
					TaskID:     fmt.Sprintf("conc-task-%d", idx),
					StorageKey: fmt.Sprintf("conc-key-%d", idx),
					Root:       repo,
					Branch:     "cotask/task-1",
				})
				if perr != nil {
					errs <- perr
					return
				}
				branches <- res.Branch
				errs <- nil
			}()
		}
		seen := map[string]bool{}
		for i := 0; i < workers; i++ {
			if perr := <-errs; perr != nil {
				t.Fatalf("concurrent provision failed: %v", perr)
			}
		}
		close(branches)
		for b := range branches {
			if seen[b] {
				t.Fatalf("concurrent provisions collided on branch %q", b)
			}
			seen[b] = true
		}
	})

	t.Run("R2_4_R2_7_pathless_cleanup_via_ledger_and_tombstone_aborts_late_provision", func(t *testing.T) {
		tmp := canonTempDir(t)
		wsBase := filepath.Join(tmp, "ws")
		t.Setenv("COTASK_WORKSPACES", wsBase)

		repo := filepath.Join(tmp, "ledger-repo")
		initMultiDirRepo(t, repo)

		// 1) Pathless cleanup removes recorded git worktree and ledger cleanly.
		ws, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "provision", Name: "ENG-99", TaskID: "t-ledger", StorageKey: "t-ledger-ulid1", Root: repo, Branch: "cotask/eng-99",
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := cleanupWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "cleanup", TaskID: "t-ledger", StorageKey: "t-ledger-ulid1", Path: "",
		}); err != nil {
			t.Fatalf("pathless cleanup failed: %v", err)
		}
		if _, err := os.Stat(ws.Path); !os.IsNotExist(err) {
			t.Fatalf("pathless cleanup left worktree behind: %s", ws.Path)
		}
		if wt := run(t, repo, "git", "worktree", "list", "--porcelain"); strings.Contains(wt, "t-ledger-ulid1") {
			t.Fatalf("git worktree list still references cleaned worktree:\n%s", wt)
		}

		// 2) Cleanup before provision writes tombstone; late provision aborts without creating orphans.
		tombKey := "t-raced-ulid2"
		if err := cleanupWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "cleanup", TaskID: "t-raced", StorageKey: tombKey,
		}); err != nil {
			t.Fatalf("pre-provision cleanup tombstone failed: %v", err)
		}
		if _, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
			Op: "provision", Name: "ENG-100", TaskID: "t-raced", StorageKey: tombKey, Root: repo, Branch: "cotask/eng-100",
		}); err == nil {
			t.Fatal("late provision after tombstone must abort")
		}
		if _, err := os.Stat(filepath.Join(wsBase, "ledger-repo", tombKey)); !os.IsNotExist(err) {
			t.Fatal("late provision created orphaned worktree despite tombstone")
		}
	})
}

func TestR3Ledger(t *testing.T) {
	tmp := canonTempDir(t)
	wsBase := filepath.Join(tmp, "ws")
	t.Setenv("COTASK_WORKSPACES", wsBase)

	// 1) Replacement directory swapped at a recorded scratch path must fail closed and preserve contents.
	ws, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
		Op: "provision", Name: "TASK-1", TaskID: "task-orig", StorageKey: "alloc-swap-1",
	})
	if err != nil {
		t.Fatalf("provision scratch: %v", err)
	}
	aside := filepath.Join(tmp, "orig-aside")
	if err := os.Rename(ws.Path, aside); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ws.Path, 0o755); err != nil {
		t.Fatal(err)
	}
	keepFile := filepath.Join(ws.Path, "keep")
	if err := os.WriteFile(keepFile, []byte("precious\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cleanupWorkspace(context.Background(), &models.WorkspaceOp{
		Op: "cleanup", TaskID: "task-orig", StorageKey: "alloc-swap-1",
	}); err == nil {
		t.Fatal("cleanup must quarantine and fail when directory (Dev, Ino) was replaced")
	}
	if got, err := os.ReadFile(keepFile); err != nil || string(got) != "precious\n" {
		t.Fatalf("replacement directory sentinel damaged: %q %v", got, err)
	}

	// 2) Keyless / empty TaskID provision and keyless cleanup are refused without touching files.
	if _, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
		Op: "provision", Name: "TASK-1", TaskID: "task-no-key", StorageKey: "",
	}); err == nil {
		t.Fatal("provision without StorageKey must fail")
	}
	if _, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
		Op: "provision", Name: "TASK-1", TaskID: "", StorageKey: "key-no-task",
	}); err == nil {
		t.Fatal("provision without TaskID must fail")
	}
	if err := cleanupWorkspace(context.Background(), &models.WorkspaceOp{
		Op: "cleanup", Name: "TASK-1", Path: ws.Path,
	}); err == nil {
		t.Fatal("cleanup without StorageKey must refuse to delete unverified path")
	}

	// 3) Cleanup with mismatched TaskID for an existing StorageKey must fail without touching files.
	wsOwned, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
		Op: "provision", Name: "TASK-2", TaskID: "task-owner-A", StorageKey: "alloc-owned-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	ownedSentinel := filepath.Join(wsOwned.Path, "owned.txt")
	if err := os.WriteFile(ownedSentinel, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cleanupWorkspace(context.Background(), &models.WorkspaceOp{
		Op: "cleanup", TaskID: "task-owner-B", StorageKey: "alloc-owned-1",
	}); err == nil {
		t.Fatal("cleanup with mismatched TaskID must fail")
	}
	if got, err := os.ReadFile(ownedSentinel); err != nil || string(got) != "mine\n" {
		t.Fatalf("mismatched cleanup damaged owner files: %q %v", got, err)
	}
}

func TestR3Retry(t *testing.T) {
	tmp := canonTempDir(t)
	wsBase := filepath.Join(tmp, "ws")
	t.Setenv("COTASK_WORKSPACES", wsBase)

	// 1) Rejected StartTask (409 Conflict) aborts before provisionWorkspace or cleanupWorkspace executes.
	var completedOrFailed int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/start"):
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"job cancelled"}`))
		case strings.HasSuffix(r.URL.Path, "/complete"), strings.HasSuffix(r.URL.Path, "/fail"):
			completedOrFailed++
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()
	d := daemonRun{client: newAPIClient(srv.URL, ""), logger: log.Default()}
	d.runWorkspace(context.Background(), &models.ClaimedTask{
		ID:   "ws-job-409",
		Kind: "workspace",
		Workspace: &models.WorkspaceOp{
			Op: "provision", Name: "TASK-409", TaskID: "t-409", StorageKey: "t-409-a1",
		},
	})
	if completedOrFailed != 0 {
		t.Fatalf("expected 0 complete/fail calls after rejected StartTask, got %d", completedOrFailed)
	}
	if _, err := os.Stat(filepath.Join(wsBase, "scratch", "t-409-a1")); !os.IsNotExist(err) {
		t.Fatal("provisionWorkspace ran despite rejected StartTask")
	}

	// 2) Canceled cleanup leaves ledger intact and returns error while worktree stays registered;
	// retry succeeds (including pruning stale git registration), writes terminal tombstone before
	// removing ledger, and permanently blocks re-allocating the same storageKey.
	repo := filepath.Join(tmp, "retry-repo")
	initMultiDirRepo(t, repo)
	ws, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
		Op: "provision", Name: "ENG-77", TaskID: "t-77", StorageKey: "t-77-a1", Root: repo, Branch: "cotask/eng-77",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Verify no .tmp-* leftovers exist in .allocations after atomic ledger write.
	allocEntries, err := os.ReadDir(filepath.Join(wsBase, ".allocations"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range allocEntries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Fatalf("unexpected temp ledger leftover: %s", e.Name())
		}
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := cleanupWorkspace(canceledCtx, &models.WorkspaceOp{
		Op: "cleanup", TaskID: "t-77", StorageKey: "t-77-a1",
	}); err == nil {
		t.Fatal("canceled cleanup must return an error")
	}
	// Ledger must remain intact for retry and worktree still registered.
	if _, err := os.Stat(filepath.Join(wsBase, ".allocations", "t-77-a1.json")); err != nil {
		t.Fatalf("canceled cleanup removed ledger prematurely: %v", err)
	}
	if wt := run(t, repo, "git", "worktree", "list", "--porcelain"); !strings.Contains(wt, "t-77-a1") {
		t.Fatalf("expected worktree still registered after canceled cleanup:\n%s", wt)
	}

	// Simulate directory removed externally while git registration remains stale -> retry prunes cleanly!
	if err := os.RemoveAll(ws.Path); err != nil {
		t.Fatal(err)
	}
	if err := cleanupWorkspace(context.Background(), &models.WorkspaceOp{
		Op: "cleanup", TaskID: "t-77", StorageKey: "t-77-a1",
	}); err != nil {
		t.Fatalf("retry cleanup after stale git registration failed: %v", err)
	}
	if wt := run(t, repo, "git", "worktree", "list", "--porcelain"); strings.Contains(wt, "t-77-a1") {
		t.Fatalf("stale git worktree registration survived retry cleanup:\n%s", wt)
	}
	// Ledger unlinked and terminal tombstone present.
	if _, err := os.Stat(filepath.Join(wsBase, ".allocations", "t-77-a1.json")); !os.IsNotExist(err) {
		t.Fatal("ledger should be unlinked after successful cleanup")
	}
	if _, err := os.Stat(filepath.Join(wsBase, ".allocations", "t-77-a1.tombstone")); err != nil {
		t.Fatalf("terminal tombstone missing after successful cleanup: %v", err)
	}
	// Replaying provision of the cleaned storageKey must fail closed permanently.
	if _, err := provisionWorkspace(context.Background(), &models.WorkspaceOp{
		Op: "provision", Name: "ENG-77", TaskID: "t-77", StorageKey: "t-77-a1", Root: repo, Branch: "cotask/eng-77",
	}); err == nil {
		t.Fatal("reprovisioning a cleaned storageKey must fail closed due to terminal tombstone")
	}
}

func TestR2Concurrent(t *testing.T) {
	// Cold-start concurrency on a brand-new base directory with zero warm-up.
	tmp := canonTempDir(t)
	wsBase := filepath.Join(tmp, "cold-ws")
	t.Setenv("COTASK_WORKSPACES", wsBase)

	repo := filepath.Join(tmp, "cold-repo")
	initMultiDirRepo(t, repo)

	const workers = 6
	start := make(chan struct{})
	errs := make(chan error, workers)
	branches := make(chan string, workers)
	for i := 0; i < workers; i++ {
		idx := i
		go func() {
			<-start
			res, perr := provisionWorkspace(context.Background(), &models.WorkspaceOp{
				Op:         "provision",
				Name:       "TASK-1",
				TaskID:     fmt.Sprintf("cold-task-%d", idx),
				StorageKey: fmt.Sprintf("cold-key-%d", idx),
				Root:       repo,
				Branch:     "cotask/task-1",
			})
			if perr != nil {
				errs <- perr
				return
			}
			branches <- res.Branch
			errs <- nil
		}()
	}
	close(start)
	for i := 0; i < workers; i++ {
		if err := <-errs; err != nil {
			t.Fatalf("cold-start concurrent provision failed: %v", err)
		}
	}
	close(branches)
	seen := map[string]bool{}
	for b := range branches {
		if seen[b] {
			t.Fatalf("concurrent cold provisions collided on branch %q", b)
		}
		seen[b] = true
	}
}

func TestR4FallbackAndFileIdentity(t *testing.T) {
	provider := agentBinaries[1].provider

	t.Run("R4_1_fallback_manifest_quarantines_replaced_directory", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		wsBase := filepath.Join(home, "cotask_workspaces")
		workDir := t.TempDir()
		bin := filepath.Join(t.TempDir(), "fake-agent.sh")
		if err := os.WriteFile(bin, []byte("#!/bin/sh\necho '{\"type\":\"turn.completed\",\"usage\":{}}'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))
		defer srv.Close()

		metaDir := filepath.Join(wsBase, ".meta", "r4-job")
		asideDir := filepath.Join(t.TempDir(), "aside")
		keepFile := filepath.Join(metaDir, "keep")
		d := daemonRun{
			client: newAPIClient(srv.URL, ""),
			logger: log.Default(),
			turnWarning: func(context.Context, string, string) string {
				if err := os.Rename(metaDir, asideDir); err != nil {
					t.Errorf("swap aside: %v", err)
					return ""
				}
				if err := os.MkdirAll(metaDir, 0o755); err != nil {
					t.Errorf("create replacement meta dir: %v", err)
					return ""
				}
				if err := os.WriteFile(keepFile, []byte("keep-me"), 0o600); err != nil {
					t.Errorf("write keep: %v", err)
				}
				return ""
			},
		}
		d.runTask(t.Context(), managedRuntime{provider: provider, execPath: bin}, &models.ClaimedTask{
			ID:      "r4-job",
			Kind:    "turn",
			Role:    "implementer",
			WorkDir: workDir,
			Prompt:  "hello",
			ProjectResources: []models.WorkspaceResource{
				{ID: "r1", Kind: models.ResourceKindGitRepo, Name: "primary", RepoURL: "https://example.com/org/repo.git", IsPrimary: true},
			},
		})
		if _, err := os.Stat(keepFile); err != nil {
			t.Fatalf("fallback manifest cleanup deleted replacement keep file: %v", err)
		}
	})

	t.Run("R4_1_unavailable_fileIdentity_fails_closed", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		res, err := provisionWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "provision",
			TaskID:        "task-noid",
			Name:          "NOID-1",
			StorageKey:    "task-noid-k1",
			ExecutionMode: models.ExecutionModeWorktree,
		})
		if err != nil {
			t.Fatalf("provision scratch: %v", err)
		}
		keep := filepath.Join(res.Path, "keep")
		if err := os.WriteFile(keep, []byte("precious"), 0o600); err != nil {
			t.Fatal(err)
		}
		orig := fileIdentityFunc
		fileIdentityFunc = func(os.FileInfo) (uint64, uint64, bool) { return 0, 0, false }
		defer func() { fileIdentityFunc = orig }()

		err = cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "task-noid",
			StorageKey:    "task-noid-k1",
			ExecutionMode: models.ExecutionModeWorktree,
		})
		if err == nil || !strings.Contains(err.Error(), "identity unavailable") {
			t.Fatalf("expected fail-closed identity unavailable error, got %v", err)
		}
		if _, statErr := os.Stat(keep); statErr != nil {
			t.Fatalf("keep file must survive fail-closed cleanup: %v", statErr)
		}
	})
}

func TestR4CleanupOwnerAndModeValidation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	wsBase := filepath.Join(home, "cotask_workspaces")

	res, err := provisionWorkspace(t.Context(), &models.WorkspaceOp{
		Op:            "provision",
		TaskID:        "task-owner",
		Name:          "OWN-1",
		StorageKey:    "task-owner-k1",
		ExecutionMode: models.ExecutionModeWorktree,
	})
	if err != nil {
		t.Fatalf("provision scratch: %v", err)
	}
	keep := filepath.Join(res.Path, "keep")
	if err := os.WriteFile(keep, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	ledgerPath := filepath.Join(wsBase, ".allocations", "task-owner-k1.json")

	// Empty TaskID must fail, keep files untouched, and preserve retryable ledger.
	if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
		Op:            "cleanup",
		TaskID:        "",
		StorageKey:    "task-owner-k1",
		ExecutionMode: models.ExecutionModeWorktree,
	}); err == nil {
		t.Fatal("expected error for cleanup with empty taskId")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("empty taskId cleanup deleted keep: %v", err)
	}
	if _, err := os.Stat(ledgerPath); err != nil {
		t.Fatalf("empty taskId cleanup removed ledger: %v", err)
	}

	// Mismatched ExecutionMode must fail, keep files untouched, and preserve ledger.
	if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
		Op:            "cleanup",
		TaskID:        "task-owner",
		StorageKey:    "task-owner-k1",
		ExecutionMode: models.ExecutionModeInPlace,
	}); err == nil {
		t.Fatal("expected error for cleanup with mismatched executionMode")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("mismatched mode cleanup deleted keep: %v", err)
	}
	if _, err := os.Stat(ledgerPath); err != nil {
		t.Fatalf("mismatched mode cleanup removed ledger: %v", err)
	}

	// Matching TaskID and mode cleans up cleanly and retires the ledger.
	if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
		Op:            "cleanup",
		TaskID:        "task-owner",
		StorageKey:    "task-owner-k1",
		ExecutionMode: models.ExecutionModeWorktree,
	}); err != nil {
		t.Fatalf("valid cleanup failed: %v", err)
	}
	if _, err := os.Stat(res.Path); !os.IsNotExist(err) {
		t.Fatalf("expected scratch removed after valid cleanup, stat err=%v", err)
	}
}

func TestR4ProvisionUnwindPreservesLedger(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	wsBase := filepath.Join(home, "cotask_workspaces")

	primaryRepo := t.TempDir()
	initMultiDirRepo(t, primaryRepo)
	badSecondary := t.TempDir() // real directory, NOT a git repo

	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("locate git: %v", err)
	}
	shimDir := t.TempDir()
	failFlag := filepath.Join(shimDir, "fail-remove")
	if err := os.WriteFile(failFlag, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	shimPath := filepath.Join(shimDir, "git")
	shimScript := fmt.Sprintf(`#!/bin/sh
if [ -f %q ]; then
  case " $* " in
    *" worktree remove "*)
      echo "simulated worktree remove failure" >&2
      exit 1
      ;;
  esac
fi
exec %q "$@"
`, failFlag, realGit)
	if err := os.WriteFile(shimPath, []byte(shimScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	_, err = provisionWorkspace(t.Context(), &models.WorkspaceOp{
		Op:            "provision",
		TaskID:        "task-unwind",
		Name:          "UNW-1",
		Branch:        "cotask/unw-1",
		StorageKey:    "task-unwind-k1",
		Root:          primaryRepo,
		ExecutionMode: models.ExecutionModeWorktree,
		Resources: []models.WorkspaceResource{
			{ID: "r1", Kind: models.ResourceKindLocalDirectory, Name: "primary", LocalPath: primaryRepo, ExecutionMode: models.ExecutionModeWorktree, IsPrimary: true},
			{ID: "r2", Kind: models.ResourceKindLocalDirectory, Name: "bad-sec", LocalPath: badSecondary, ExecutionMode: models.ExecutionModeWorktree, IsPrimary: false},
		},
	})
	if err == nil {
		t.Fatal("expected provision failure on non-git secondary resource")
	}

	// Because rollback failed to remove the primary git worktree, the ledger MUST survive!
	ledgerPath := filepath.Join(wsBase, ".allocations", "task-unwind-k1.json")
	if _, statErr := os.Stat(ledgerPath); statErr != nil {
		t.Fatalf("failed rollback discarded allocation ledger: %v", statErr)
	}

	// Lift the simulated failure and run normal cleanup -> must clean FS AND git registration!
	if err := os.Remove(failFlag); err != nil {
		t.Fatal(err)
	}
	if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
		Op:            "cleanup",
		TaskID:        "task-unwind",
		StorageKey:    "task-unwind-k1",
		Root:          primaryRepo,
		ExecutionMode: models.ExecutionModeWorktree,
	}); err != nil {
		t.Fatalf("retry cleanup after failed rollback: %v", err)
	}
	wtList, gerr := git(t.Context(), primaryRepo, "worktree", "list", "--porcelain")
	if gerr != nil {
		t.Fatalf("git worktree list: %v", gerr)
	}
	if strings.Contains(wtList, "task-unwind-k1") || strings.Contains(wtList, "cotask/unw-1") {
		t.Fatalf("git worktree registration leaked after retry cleanup:\n%s", wtList)
	}
}

func TestR5Swap(t *testing.T) {
	t.Run("scratch_swap_inside_fileIdentityFunc_preserves_replacement", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		res, err := provisionWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "provision",
			TaskID:        "owner-swap",
			Name:          "SWP-1",
			StorageKey:    "swap-scratch-k1",
			ExecutionMode: models.ExecutionModeWorktree,
		})
		if err != nil {
			t.Fatalf("provision scratch: %v", err)
		}
		keepFile := filepath.Join(res.Path, "keep")
		origFn := fileIdentityFunc
		swapped := false
		fileIdentityFunc = func(fi os.FileInfo) (uint64, uint64, bool) {
			if !swapped {
				swapped = true
				// Simulate a concurrent replacement installed at res.Path while
				// identity verification runs. Because stage-then-verify already
				// moved the original into .trash/, res.Path is distinct and must
				// never be touched by deletion.
				if err := os.MkdirAll(res.Path, 0o755); err != nil {
					t.Errorf("mkdir replacement: %v", err)
				}
				if err := os.WriteFile(keepFile, []byte("keep-replacement"), 0o600); err != nil {
					t.Errorf("write keep: %v", err)
				}
			}
			return origFn(fi)
		}
		defer func() { fileIdentityFunc = origFn }()

		if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "owner-swap",
			StorageKey:    "swap-scratch-k1",
			ExecutionMode: models.ExecutionModeWorktree,
		}); err != nil {
			t.Fatalf("cleanupWorkspace failed: %v", err)
		}
		if !swapped {
			t.Fatal("expected fileIdentityFunc hook to execute")
		}
		if data, err := os.ReadFile(keepFile); err != nil || string(data) != "keep-replacement" {
			t.Fatalf("replacement keep file was deleted or damaged: %q err=%v", data, err)
		}
	})

	t.Run("scratch_pre_stage_swap_restores_replacement_and_preserves_ledger", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		wsBase := filepath.Join(home, "cotask_workspaces")
		res, err := provisionWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "provision",
			TaskID:        "owner-pre",
			Name:          "SWP-2",
			StorageKey:    "swap-pre-k1",
			ExecutionMode: models.ExecutionModeWorktree,
		})
		if err != nil {
			t.Fatalf("provision scratch: %v", err)
		}
		aside := filepath.Join(t.TempDir(), "orig-aside")
		if err := os.Rename(res.Path, aside); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(res.Path, 0o755); err != nil {
			t.Fatal(err)
		}
		keepFile := filepath.Join(res.Path, "keep")
		if err := os.WriteFile(keepFile, []byte("keep-me"), 0o600); err != nil {
			t.Fatal(err)
		}

		err = cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "owner-pre",
			StorageKey:    "swap-pre-k1",
			ExecutionMode: models.ExecutionModeWorktree,
		})
		if err == nil || !strings.Contains(err.Error(), "identity mismatch") {
			t.Fatalf("expected identity mismatch error, got %v", err)
		}
		if data, rerr := os.ReadFile(keepFile); rerr != nil || string(data) != "keep-me" {
			t.Fatalf("pre-stage replacement keep must survive restored at original path: %q err=%v", data, rerr)
		}
		if _, lerr := os.Stat(filepath.Join(wsBase, ".allocations", "swap-pre-k1.json")); lerr != nil {
			t.Fatalf("retryable ledger must remain on mismatch: %v", lerr)
		}
	})

	t.Run("git_worktree_swap_inside_fileIdentityFunc_preserves_replacement", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		repo := t.TempDir()
		initMultiDirRepo(t, repo)

		res, err := provisionWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "provision",
			TaskID:        "owner-wt",
			Name:          "SWT-1",
			Branch:        "cotask/swt-1",
			StorageKey:    "swap-wt-k1",
			Root:          repo,
			ExecutionMode: models.ExecutionModeWorktree,
		})
		if err != nil {
			t.Fatalf("provision worktree: %v", err)
		}
		keepFile := filepath.Join(res.Path, "keep")
		origFn := fileIdentityFunc
		swapped := false
		fileIdentityFunc = func(fi os.FileInfo) (uint64, uint64, bool) {
			if !swapped {
				if _, serr := os.Stat(res.Path); os.IsNotExist(serr) {
					swapped = true
					if err := os.MkdirAll(res.Path, 0o755); err != nil {
						t.Errorf("mkdir replacement worktree dir: %v", err)
					}
					if err := os.WriteFile(keepFile, []byte("keep-wt"), 0o600); err != nil {
						t.Errorf("write keep: %v", err)
					}
				}
			}
			return origFn(fi)
		}
		defer func() { fileIdentityFunc = origFn }()

		err = cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "owner-wt",
			StorageKey:    "swap-wt-k1",
			Root:          repo,
			ExecutionMode: models.ExecutionModeWorktree,
		})
		// Non-recursive container removal returns directory not empty because the
		// replacement directory now occupies the vacated wt slot inside the container.
		if err == nil {
			t.Fatal("expected non-empty container error preserving replacement at original wt path")
		}
		if data, rerr := os.ReadFile(keepFile); rerr != nil || string(data) != "keep-wt" {
			t.Fatalf("replacement at original worktree path was deleted: %q err=%v", data, rerr)
		}
		wtList, gerr := git(t.Context(), repo, "worktree", "list", "--porcelain")
		if gerr != nil {
			t.Fatal(gerr)
		}
		if strings.Contains(wtList, "swap-wt-k1") || strings.Contains(wtList, "cotask/swt-1") {
			t.Fatalf("git worktree registration remained after staged removal:\n%s", wtList)
		}
	})
}

func TestR5FallbackSwap(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	canonBase, err := canonicalWorkspaceBase()
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(canonBase)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	mpath, dirID, fileID, err := writeWorkspaceManifest(root, canonBase, "fb-job", workspaceManifest{
		TaskName:      "fb-job",
		WorkspacePath: t.TempDir(),
		ExecutionMode: models.ExecutionModeWorktree,
	})
	if err != nil {
		t.Fatalf("writeWorkspaceManifest: %v", err)
	}
	origFn := fileIdentityFunc
	swapped := false
	fileIdentityFunc = func(fi os.FileInfo) (uint64, uint64, bool) {
		if !swapped && !fi.IsDir() {
			swapped = true
			if err := os.WriteFile(mpath, []byte("keep-replacement-manifest"), 0o600); err != nil {
				t.Errorf("write replacement manifest: %v", err)
			}
		}
		return origFn(fi)
	}
	defer func() { fileIdentityFunc = origFn }()

	// Cleanup stages & deletes only the original resources.json; the replacement
	// written at mpath makes .meta/fb-job non-empty so directory removal also
	// fails closed and restores .meta/fb-job with the replacement intact.
	_ = cleanupVerifiedManifest(root, dirID, fileID)
	if !swapped {
		t.Fatal("expected fileIdentityFunc hook to fire for resources.json")
	}
	data, rerr := os.ReadFile(mpath)
	if rerr != nil || string(data) != "keep-replacement-manifest" {
		t.Fatalf("replacement manifest file must survive cleanup: %q err=%v", data, rerr)
	}
}

func TestR5GitHook(t *testing.T) {
	installFailingPostCheckout := func(t *testing.T, repo string) {
		t.Helper()
		hookPath := filepath.Join(repo, ".git", "hooks", "post-checkout")
		if err := os.WriteFile(hookPath, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("primary_post_checkout_failure_cleans_worktree_registration", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		repo := t.TempDir()
		initMultiDirRepo(t, repo)
		installFailingPostCheckout(t, repo)

		_, err := provisionWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "provision",
			TaskID:        "task-hook-pri",
			Name:          "HK-1",
			Branch:        "cotask/hk-1",
			StorageKey:    "hook-pri-k1",
			Root:          repo,
			ExecutionMode: models.ExecutionModeWorktree,
		})
		if err == nil {
			t.Fatal("expected provisionWorkspace error when post-checkout hook exits 1")
		}
		if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "task-hook-pri",
			StorageKey:    "hook-pri-k1",
			Root:          repo,
			ExecutionMode: models.ExecutionModeWorktree,
		}); err != nil {
			t.Fatalf("cleanupWorkspace after hook failure: %v", err)
		}
		wtList, gerr := git(t.Context(), repo, "worktree", "list", "--porcelain")
		if gerr != nil {
			t.Fatal(gerr)
		}
		if strings.Contains(wtList, "hook-pri-k1") || strings.Contains(wtList, "cotask/hk-1") {
			t.Fatalf("failed post-checkout worktree leaked in git worktree list:\n%s", wtList)
		}
	})

	t.Run("primary_hook_failure_with_rollback_fault_persists_ledger_and_recovers", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		wsBase := filepath.Join(home, "cotask_workspaces")
		repo := t.TempDir()
		initMultiDirRepo(t, repo)
		installFailingPostCheckout(t, repo)

		realGit, err := exec.LookPath("git")
		if err != nil {
			t.Fatal(err)
		}
		shimDir := t.TempDir()
		failFlag := filepath.Join(shimDir, "fail-remove")
		if err := os.WriteFile(failFlag, []byte("1"), 0o600); err != nil {
			t.Fatal(err)
		}
		shimScript := fmt.Sprintf(`#!/bin/sh
if [ -f %q ]; then
  case " $* " in
    *" worktree remove "*)
      echo "simulated worktree remove failure" >&2
      exit 1
      ;;
  esac
fi
exec %q "$@"
`, failFlag, realGit)
		if err := os.WriteFile(filepath.Join(shimDir, "git"), []byte(shimScript), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))

		_, err = provisionWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "provision",
			TaskID:        "task-hook-rec",
			Name:          "HK-2",
			Branch:        "cotask/hk-2",
			StorageKey:    "hook-rec-k1",
			Root:          repo,
			ExecutionMode: models.ExecutionModeWorktree,
		})
		if err == nil {
			t.Fatal("expected provisionWorkspace error")
		}
		ledgerPath := filepath.Join(wsBase, ".allocations", "hook-rec-k1.json")
		if _, serr := os.Stat(ledgerPath); serr != nil {
			t.Fatalf("expected ledger persisted when hook rollback fails: %v", serr)
		}
		if err := os.Remove(failFlag); err != nil {
			t.Fatal(err)
		}
		if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "task-hook-rec",
			StorageKey:    "hook-rec-k1",
			Root:          repo,
			ExecutionMode: models.ExecutionModeWorktree,
		}); err != nil {
			t.Fatalf("recovery cleanupWorkspace: %v", err)
		}
		wtList, gerr := git(t.Context(), repo, "worktree", "list", "--porcelain")
		if gerr != nil {
			t.Fatal(gerr)
		}
		if strings.Contains(wtList, "hook-rec-k1") || strings.Contains(wtList, "cotask/hk-2") {
			t.Fatalf("git worktree registration leaked after recovery cleanup:\n%s", wtList)
		}
	})

	t.Run("secondary_post_checkout_failure_cleans_primary_and_secondary", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		primaryRepo := t.TempDir()
		initMultiDirRepo(t, primaryRepo)
		secondaryRepo := t.TempDir()
		initMultiDirRepo(t, secondaryRepo)
		installFailingPostCheckout(t, secondaryRepo)

		_, err := provisionWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "provision",
			TaskID:        "task-hook-sec",
			Name:          "HK-3",
			Branch:        "cotask/hk-3",
			StorageKey:    "hook-sec-k1",
			Root:          primaryRepo,
			ExecutionMode: models.ExecutionModeWorktree,
			Resources: []models.WorkspaceResource{
				{ID: "r1", Kind: models.ResourceKindLocalDirectory, Name: "primary", LocalPath: primaryRepo, ExecutionMode: models.ExecutionModeWorktree, IsPrimary: true},
				{ID: "r2", Kind: models.ResourceKindLocalDirectory, Name: "sec-hook", LocalPath: secondaryRepo, ExecutionMode: models.ExecutionModeWorktree, IsPrimary: false},
			},
		})
		if err == nil {
			t.Fatal("expected provisionWorkspace error when secondary post-checkout hook exits 1")
		}
		for label, r := range map[string]string{"primary": primaryRepo, "secondary": secondaryRepo} {
			wtList, gerr := git(t.Context(), r, "worktree", "list", "--porcelain")
			if gerr != nil {
				t.Fatal(gerr)
			}
			if strings.Contains(wtList, "hook-sec-k1") || strings.Contains(wtList, "cotask/hk-3") {
				t.Fatalf("%s repo leaked worktree registration after secondary hook failure:\n%s", label, wtList)
			}
		}
	})

	t.Run("pending_worktree_quarantines_foreign_directory", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		canonBase, err := canonicalWorkspaceBase()
		if err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(canonBase)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		repo := t.TempDir()
		initMultiDirRepo(t, repo)

		// Place an unrelated non-git directory at the pending target path.
		foreignDir := filepath.Join(canonBase, "foreign-repo", "pending-k1")
		if err := os.MkdirAll(foreignDir, 0o755); err != nil {
			t.Fatal(err)
		}
		keepFile := filepath.Join(foreignDir, "keep")
		if err := os.WriteFile(keepFile, []byte("foreign"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := writeAllocationLedger(root, "pending-k1", &allocationLedger{
			StorageKey:    "pending-k1",
			TaskID:        "task-foreign",
			ExecutionMode: models.ExecutionModeWorktree,
			PendingWorktrees: []pendingWorktreeRecord{{
				RepoRoot: repo,
				Rel:      "foreign-repo/pending-k1",
				AbsPath:  foreignDir,
				Branch:   "cotask/foreign",
				Primary:  true,
			}},
		}); err != nil {
			t.Fatal(err)
		}
		if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "task-foreign",
			StorageKey:    "pending-k1",
			ExecutionMode: models.ExecutionModeWorktree,
		}); err == nil || !strings.Contains(err.Error(), "quarantining") {
			t.Fatalf("expected quarantine error for foreign directory, got %v", err)
		}
		if data, rerr := os.ReadFile(keepFile); rerr != nil || string(data) != "foreign" {
			t.Fatalf("foreign directory file must survive pending quarantine: %q err=%v", data, rerr)
		}
	})

	t.Run("existing_branch_post_checkout_failure_cleans_registration", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		repo := t.TempDir()
		initMultiDirRepo(t, repo)

		// First provision + cleanup leaves owned branch cotask/hk-4 on the repo.
		if _, err := provisionWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "provision",
			TaskID:        "task-hook-reuse",
			Name:          "HK-4",
			Branch:        "cotask/hk-4",
			StorageKey:    "hook-reuse-k1",
			Root:          repo,
			ExecutionMode: models.ExecutionModeWorktree,
		}); err != nil {
			t.Fatalf("initial provision: %v", err)
		}
		if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "task-hook-reuse",
			StorageKey:    "hook-reuse-k1",
			Root:          repo,
			ExecutionMode: models.ExecutionModeWorktree,
		}); err != nil {
			t.Fatalf("initial cleanup: %v", err)
		}

		// Now install failing post-checkout hook and re-provision the same branch.
		installFailingPostCheckout(t, repo)
		if _, err := provisionWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "provision",
			TaskID:        "task-hook-reuse",
			Name:          "HK-4",
			Branch:        "cotask/hk-4",
			StorageKey:    "hook-reuse-k2",
			Root:          repo,
			ExecutionMode: models.ExecutionModeWorktree,
		}); err == nil {
			t.Fatal("expected provisionWorkspace error on existing-branch hook failure")
		}
		wtList, gerr := git(t.Context(), repo, "worktree", "list", "--porcelain")
		if gerr != nil {
			t.Fatal(gerr)
		}
		if strings.Contains(wtList, "hook-reuse-k2") || strings.Contains(wtList, "cotask/hk-4") {
			t.Fatalf("existing-branch hook failure leaked registration:\n%s", wtList)
		}
	})

	t.Run("cleanup_joins_ledger_rewrite_error", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		wsBase := filepath.Join(home, "cotask_workspaces")
		res, err := provisionWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "provision",
			TaskID:        "task-rwerr",
			Name:          "RWE-1",
			StorageKey:    "rwerr-k1",
			ExecutionMode: models.ExecutionModeWorktree,
		})
		if err != nil {
			t.Fatal(err)
		}
		// Replace scratch dir so cleanupLedgerLocked fails with identity mismatch.
		aside := filepath.Join(t.TempDir(), "aside")
		if err := os.Rename(res.Path, aside); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(res.Path, 0o755); err != nil {
			t.Fatal(err)
		}
		// Make .allocations read-only right when identity mismatch triggers so
		// staging intent succeeds first, then cleanup joins identity mismatch + ledger rewrite error!
		allocDir := filepath.Join(wsBase, ".allocations")
		origFn := fileIdentityFunc
		fileIdentityFunc = func(fi os.FileInfo) (uint64, uint64, bool) {
			_ = os.Chmod(allocDir, 0o500)
			return origFn(fi)
		}
		defer func() {
			fileIdentityFunc = origFn
			_ = os.Chmod(allocDir, 0o700)
		}()

		err = cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "task-rwerr",
			StorageKey:    "rwerr-k1",
			ExecutionMode: models.ExecutionModeWorktree,
		})
		if err == nil || !strings.Contains(err.Error(), "identity mismatch") || !strings.Contains(err.Error(), "write allocation ledger") {
			t.Fatalf("expected joined identity mismatch + ledger rewrite error, got %v", err)
		}
	})
}

func TestR5Tomb(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	wsBase := filepath.Join(home, "cotask_workspaces")

	if _, err := provisionWorkspace(t.Context(), &models.WorkspaceOp{
		Op:            "provision",
		TaskID:        "owner",
		Name:          "TMB-1",
		StorageKey:    "tomb-k1",
		ExecutionMode: models.ExecutionModeWorktree,
	}); err != nil {
		t.Fatalf("provision: %v", err)
	}
	if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
		Op:            "cleanup",
		TaskID:        "owner",
		StorageKey:    "tomb-k1",
		ExecutionMode: models.ExecutionModeWorktree,
	}); err != nil {
		t.Fatalf("initial owner cleanup: %v", err)
	}

	// Replay as a different task owner MUST fail.
	if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
		Op:            "cleanup",
		TaskID:        "other",
		StorageKey:    "tomb-k1",
		ExecutionMode: models.ExecutionModeWorktree,
	}); err == nil {
		t.Fatal("expected error replaying tombstone cleanup as different owner")
	}
	// Replay with empty TaskID MUST fail.
	if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
		Op:            "cleanup",
		TaskID:        "",
		StorageKey:    "tomb-k1",
		ExecutionMode: models.ExecutionModeWorktree,
	}); err == nil {
		t.Fatal("expected error replaying tombstone cleanup with empty taskId")
	}
	// Replay as original owner succeeds idempotently.
	if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
		Op:            "cleanup",
		TaskID:        "owner",
		StorageKey:    "tomb-k1",
		ExecutionMode: models.ExecutionModeWorktree,
	}); err != nil {
		t.Fatalf("owner tombstone replay should succeed: %v", err)
	}

	// Corrupted tombstone MUST fail replay AND still block reprovision.
	tombPath := filepath.Join(wsBase, ".allocations", "tomb-k1.tombstone")
	if err := os.WriteFile(tombPath, []byte("not-valid-json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
		Op:            "cleanup",
		TaskID:        "owner",
		StorageKey:    "tomb-k1",
		ExecutionMode: models.ExecutionModeWorktree,
	}); err == nil {
		t.Fatal("expected error on corrupted tombstone replay")
	}
	if _, err := provisionWorkspace(t.Context(), &models.WorkspaceOp{
		Op:            "provision",
		TaskID:        "owner",
		Name:          "TMB-1",
		StorageKey:    "tomb-k1",
		ExecutionMode: models.ExecutionModeWorktree,
	}); err == nil {
		t.Fatal("expected tombstone to continue blocking reprovision")
	}
}

func TestR6Secondary(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	wsBase := filepath.Join(home, "cotask_workspaces")
	primaryRepo := t.TempDir()
	initMultiDirRepo(t, primaryRepo)
	secRepo := t.TempDir()
	initMultiDirRepo(t, secRepo)

	res, err := provisionWorkspace(t.Context(), &models.WorkspaceOp{
		Op:            "provision",
		TaskID:        "owner-r6-sec",
		Name:          "R6S-1",
		Branch:        "cotask/r6s-1",
		StorageKey:    "r6-sec-k1",
		Root:          primaryRepo,
		ExecutionMode: models.ExecutionModeWorktree,
		Resources: []models.WorkspaceResource{
			{ID: "r1", Kind: models.ResourceKindLocalDirectory, Name: "primary", LocalPath: primaryRepo, ExecutionMode: models.ExecutionModeWorktree, IsPrimary: true},
			{ID: "r2", Kind: models.ResourceKindLocalDirectory, Name: "secondary", LocalPath: secRepo, ExecutionMode: models.ExecutionModeWorktree, IsPrimary: false},
		},
	})
	if err != nil {
		t.Fatalf("provision primary+secondary: %v", err)
	}
	var secWtPath string
	for _, r := range res.Resources {
		if !r.IsPrimary {
			secWtPath = r.Path
		}
	}
	if secWtPath == "" {
		t.Fatal("missing secondary resource path")
	}
	keepFile := filepath.Join(secWtPath, "keep")
	origFn := fileIdentityFunc
	swapped := false
	fileIdentityFunc = func(fi os.FileInfo) (uint64, uint64, bool) {
		if !swapped {
			if _, serr := os.Stat(secWtPath); os.IsNotExist(serr) {
				swapped = true
				// Install a replacement directory with keep at the vacated secondary child path!
				if err := os.MkdirAll(secWtPath, 0o755); err != nil {
					t.Errorf("mkdir replacement secondary child: %v", err)
				}
				if err := os.WriteFile(keepFile, []byte("keep-r6-secondary"), 0o600); err != nil {
					t.Errorf("write keep: %v", err)
				}
			}
		}
		return origFn(fi)
	}
	defer func() { fileIdentityFunc = origFn }()

	err = cleanupWorkspace(t.Context(), &models.WorkspaceOp{
		Op:            "cleanup",
		TaskID:        "owner-r6-sec",
		StorageKey:    "r6-sec-k1",
		Root:          primaryRepo,
		ExecutionMode: models.ExecutionModeWorktree,
	})
	if !swapped {
		t.Fatal("expected fileIdentityFunc hook to install replacement secondary child")
	}
	if err == nil {
		t.Fatal("expected non-empty container error when replacement exists inside secondary container")
	}
	if data, rerr := os.ReadFile(keepFile); rerr != nil || string(data) != "keep-r6-secondary" {
		t.Fatalf("non-recursive secondary container cleanup deleted replacement keep: %q err=%v", data, rerr)
	}
	if _, lerr := os.Stat(filepath.Join(wsBase, ".allocations", "r6-sec-k1.json")); lerr != nil {
		t.Fatalf("retryable ledger must remain after container ENOTEMPTY: %v", lerr)
	}
}

func TestR6Pending(t *testing.T) {
	t.Run("unrelated_checkout_on_wrong_branch_is_quarantined_untouched", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		canonBase, err := canonicalWorkspaceBase()
		if err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(canonBase)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		repo := t.TempDir()
		initMultiDirRepo(t, repo)

		// Create exclusive container + authenticated owner marker, then write PendingWorktree
		// expecting branch "cotask/intended".
		containerID, err := mkdirExclusiveNoFollow(root, 0o755, "repo", "r6-pend-k1")
		if err != nil {
			t.Fatal(err)
		}
		nonce := "0123456789abcdef0123456789abcdef"
		markerRel := containerID.Rel + "/" + worktreeOwnerMarkerFile
		markerJSON, _ := json.Marshal(worktreeOwnerMarker{StorageKey: "r6-pend-k1", TaskID: "owner-pend", Nonce: nonce})
		if err := writeAtomicRootFile(root, markerRel, append(markerJSON, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		markerID, err := captureFileIdentity(root, markerRel)
		if err != nil {
			t.Fatal(err)
		}
		wtRel := containerID.Rel + "/wt"
		wtAbs := filepath.Join(canonBase, filepath.FromSlash(wtRel))
		wtID, err := mkdirExclusiveNoFollow(root, 0o755, "repo", "r6-pend-k1", "wt")
		if err != nil {
			t.Fatal(err)
		}

		if err := writeAllocationLedger(root, "r6-pend-k1", &allocationLedger{
			StorageKey:    "r6-pend-k1",
			TaskID:        "owner-pend",
			ExecutionMode: models.ExecutionModeWorktree,
			PendingWorktrees: []pendingWorktreeRecord{{
				RepoRoot:  canonicalRepoPath(repo),
				Container: containerID,
				Marker:    markerID,
				Nonce:     nonce,
				Rel:       wtRel,
				AbsPath:   wtAbs,
				Branch:    "cotask/intended",
				Primary:   true,
				Worktree:  wtID,
			}},
		}); err != nil {
			t.Fatal(err)
		}

		// Someone else creates a real Git worktree of the SAME repo on branch "unrelated"
		// with untracked "keep" inside wtAbs!
		if _, gerr := git(t.Context(), repo, "worktree", "add", "-b", "unrelated", wtAbs, "main"); gerr != nil {
			t.Fatalf("create unrelated worktree: %v", gerr)
		}
		keepFile := filepath.Join(wtAbs, "keep")
		if err := os.WriteFile(keepFile, []byte("unrelated-keep"), 0o600); err != nil {
			t.Fatal(err)
		}

		err = cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "owner-pend",
			StorageKey:    "r6-pend-k1",
			ExecutionMode: models.ExecutionModeWorktree,
		})
		if err == nil || !strings.Contains(err.Error(), "branch mismatch") {
			t.Fatalf("expected quarantine branch mismatch error, got %v", err)
		}
		if data, rerr := os.ReadFile(keepFile); rerr != nil || string(data) != "unrelated-keep" {
			t.Fatalf("unrelated checkout keep file was deleted: %q err=%v", data, rerr)
		}
		wtList, gerr := git(t.Context(), repo, "worktree", "list", "--porcelain")
		if gerr != nil {
			t.Fatal(gerr)
		}
		if !strings.Contains(wtList, "refs/heads/unrelated") {
			t.Fatalf("unrelated worktree registration must remain untouched:\n%s", wtList)
		}
	})

	t.Run("legacy_pending_record_without_nonce_is_quarantined", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		canonBase, err := canonicalWorkspaceBase()
		if err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(canonBase)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		repo := t.TempDir()
		initMultiDirRepo(t, repo)

		if err := writeAllocationLedger(root, "r6-leg-k1", &allocationLedger{
			StorageKey:    "r6-leg-k1",
			TaskID:        "owner-leg",
			ExecutionMode: models.ExecutionModeWorktree,
			PendingWorktrees: []pendingWorktreeRecord{{
				RepoRoot: canonicalRepoPath(repo),
				Rel:      "repo/r6-leg-k1",
				AbsPath:  filepath.Join(canonBase, "repo", "r6-leg-k1"),
				Branch:   "cotask/leg",
			}},
		}); err != nil {
			t.Fatal(err)
		}
		if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "owner-leg",
			StorageKey:    "r6-leg-k1",
			ExecutionMode: models.ExecutionModeWorktree,
		}); err == nil || !strings.Contains(err.Error(), "ambiguous legacy pending worktree") {
			t.Fatalf("expected quarantine error for legacy pending record, got %v", err)
		}
	})
}

func TestR6Interrupted(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	canonBase, err := canonicalWorkspaceBase()
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	initMultiDirRepo(t, repo)

	if _, err := provisionWorkspace(t.Context(), &models.WorkspaceOp{
		Op:            "provision",
		TaskID:        "owner-int",
		Name:          "INT-1",
		Branch:        "cotask/int-1",
		StorageKey:    "r6-int-k1",
		Root:          repo,
		ExecutionMode: models.ExecutionModeWorktree,
	}); err != nil {
		t.Fatalf("provision: %v", err)
	}

	root, err := os.OpenRoot(canonBase)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	rec, found, err := readAllocationLedger(root, "r6-int-k1")
	if err != nil || !found || rec.PrimaryWorktree == nil {
		t.Fatalf("read ledger: found=%v err=%v rec=%+v", found, err, rec)
	}

	// Simulate an interruption right after stageForVerifiedDeletion + git worktree repair,
	// BEFORE git worktree remove executes!
	persist := func() error { return writeAllocationLedger(root, "r6-int-k1", rec) }
	_, stagedRel, staged, err := stageForVerifiedDeletion(root, rec.PrimaryWorktree, true, persist)
	if err != nil || !staged {
		t.Fatalf("stage worktree: staged=%v err=%v", staged, err)
	}
	stagedAbs := filepath.Join(canonBase, filepath.FromSlash(stagedRel))
	if _, gerr := git(t.Context(), repo, "worktree", "repair", stagedAbs); gerr != nil {
		t.Fatalf("git worktree repair: %v", gerr)
	}

	// Now invoke cleanupWorkspace from the persisted ledger -> must finish cleaning
	// the staged worktree, unregister it from Git, and retire the ledger!
	if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
		Op:            "cleanup",
		TaskID:        "owner-int",
		StorageKey:    "r6-int-k1",
		Root:          repo,
		ExecutionMode: models.ExecutionModeWorktree,
	}); err != nil {
		t.Fatalf("cleanupWorkspace resume after interruption: %v", err)
	}
	if _, serr := os.Stat(stagedAbs); !os.IsNotExist(serr) {
		t.Fatalf("staged worktree dir remained after retry cleanup: %v", serr)
	}
	wtList, gerr := git(t.Context(), repo, "worktree", "list", "--porcelain")
	if gerr != nil {
		t.Fatal(gerr)
	}
	if strings.Contains(wtList, ".trash/") || strings.Contains(wtList, "cotask/int-1") {
		t.Fatalf("staged worktree remained registered in git after retry cleanup:\n%s", wtList)
	}

	// Atomic no-replace rename must refuse to overwrite an occupied target.
	if err := os.MkdirAll(filepath.Join(canonBase, "nr-src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(canonBase, "nr-dst"), 0o755); err != nil {
		t.Fatal(err)
	}
	dstKeep := filepath.Join(canonBase, "nr-dst", "keep")
	if err := os.WriteFile(dstKeep, []byte("occupied"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := renameNoReplaceInRoot(root, "nr-src", "nr-dst"); err == nil {
		t.Fatal("expected atomic no-replace rename to fail when destination exists")
	}
	if data, rerr := os.ReadFile(dstKeep); rerr != nil || string(data) != "occupied" {
		t.Fatalf("occupied destination was overwritten: %q err=%v", data, rerr)
	}
}

func TestR6Tomb(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	wsBase := filepath.Join(home, "cotask_workspaces")

	if _, err := provisionWorkspace(t.Context(), &models.WorkspaceOp{
		Op:            "provision",
		TaskID:        "owner",
		Name:          "R6T-1",
		StorageKey:    "r6-tomb-k1",
		ExecutionMode: models.ExecutionModeWorktree,
	}); err != nil {
		t.Fatal(err)
	}
	if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
		Op:            "cleanup",
		TaskID:        "owner",
		StorageKey:    "r6-tomb-k1",
		ExecutionMode: models.ExecutionModeWorktree,
	}); err != nil {
		t.Fatal(err)
	}

	tombPath := filepath.Join(wsBase, ".allocations", "r6-tomb-k1.tombstone")
	origBytes, err := os.ReadFile(tombPath)
	if err != nil {
		t.Fatal(err)
	}

	for _, suffix := range []string{
		"junk\n",
		`{"storageKey":"r6-tomb-k1","taskId":"other"}` + "\n",
	} {
		if err := os.WriteFile(tombPath, append(append([]byte(nil), origBytes...), []byte(suffix)...), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "owner",
			StorageKey:    "r6-tomb-k1",
			ExecutionMode: models.ExecutionModeWorktree,
		}); err == nil {
			t.Fatalf("expected error on tombstone with trailing %q", suffix)
		}
		if _, err := provisionWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "provision",
			TaskID:        "owner",
			Name:          "R6T-1",
			StorageKey:    "r6-tomb-k1",
			ExecutionMode: models.ExecutionModeWorktree,
		}); err == nil {
			t.Fatalf("tombstone with trailing %q must still block reprovision", suffix)
		}
	}
}

func TestR7Pending(t *testing.T) {
	setupPending := func(t *testing.T, key, taskID, branch string) (canonBase string, root *os.Root, repo string, pw pendingWorktreeRecord) {
		t.Helper()
		home := t.TempDir()
		t.Setenv("HOME", home)
		var err error
		canonBase, err = canonicalWorkspaceBase()
		if err != nil {
			t.Fatal(err)
		}
		root, err = os.OpenRoot(canonBase)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = root.Close() })
		repo = t.TempDir()
		initMultiDirRepo(t, repo)

		containerID, err := mkdirExclusiveNoFollow(root, 0o755, "repo", key)
		if err != nil {
			t.Fatal(err)
		}
		nonce := "fedcba9876543210fedcba9876543210"
		markerRel := containerID.Rel + "/" + worktreeOwnerMarkerFile
		markerJSON, _ := json.Marshal(worktreeOwnerMarker{StorageKey: key, TaskID: taskID, Nonce: nonce})
		if err := writeAtomicRootFile(root, markerRel, append(markerJSON, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		markerID, err := captureFileIdentity(root, markerRel)
		if err != nil {
			t.Fatal(err)
		}
		wtID, err := mkdirExclusiveNoFollow(root, 0o755, "repo", key, "wt")
		if err != nil {
			t.Fatal(err)
		}
		wtRel := containerID.Rel + "/wt"
		wtAbs := filepath.Join(canonBase, filepath.FromSlash(wtRel))
		pw = pendingWorktreeRecord{
			RepoRoot:  canonicalRepoPath(repo),
			Container: containerID,
			Marker:    markerID,
			Nonce:     nonce,
			Rel:       wtRel,
			AbsPath:   wtAbs,
			Branch:    branch,
			Primary:   true,
			Worktree:  wtID,
		}
		if err := writeAllocationLedger(root, key, &allocationLedger{
			StorageKey:       key,
			TaskID:           taskID,
			ExecutionMode:    models.ExecutionModeWorktree,
			PendingWorktrees: []pendingWorktreeRecord{pw},
		}); err != nil {
			t.Fatal(err)
		}
		return canonBase, root, repo, pw
	}

	t.Run("replaced", func(t *testing.T) {
		canonBase, _, repo, pw := setupPending(t, "r7-rep-k1", "owner-r7", "cotask/intended")
		// Populate pre-reserved wt via Git, move it aside, then add a DIFFERENT
		// worktree on the SAME branch with untracked keep at pw.AbsPath!
		if _, err := git(t.Context(), repo, "worktree", "add", "-b", pw.Branch, pw.AbsPath, "main"); err != nil {
			t.Fatalf("git worktree add: %v", err)
		}
		aside := filepath.Join(canonBase, "aside")
		if _, err := git(t.Context(), repo, "worktree", "move", pw.AbsPath, aside); err != nil {
			t.Fatalf("git worktree move: %v", err)
		}
		if _, err := git(t.Context(), repo, "worktree", "add", "--force", pw.AbsPath, pw.Branch); err != nil {
			t.Fatalf("git worktree add replacement: %v", err)
		}
		keepFile := filepath.Join(pw.AbsPath, "keep")
		if err := os.WriteFile(keepFile, []byte("keep-replaced"), 0o600); err != nil {
			t.Fatal(err)
		}

		err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "owner-r7",
			StorageKey:    "r7-rep-k1",
			ExecutionMode: models.ExecutionModeWorktree,
		})
		if err == nil || !strings.Contains(err.Error(), "identity mismatch") {
			t.Fatalf("expected identity mismatch error for same-branch replaced worktree, got %v", err)
		}
		if data, rerr := os.ReadFile(keepFile); rerr != nil || string(data) != "keep-replaced" {
			t.Fatalf("replaced same-branch checkout keep file was deleted: %q err=%v", data, rerr)
		}
		if _, lerr := os.Stat(filepath.Join(canonBase, ".allocations", "r7-rep-k1.json")); lerr != nil {
			t.Fatalf("ledger must remain after mismatch: %v", lerr)
		}
	})

	t.Run("same", func(t *testing.T) {
		canonBase, _, repo, pw := setupPending(t, "r7-same-k1", "owner-r7", "cotask/same")
		// Remove empty pre-reserved wt and replace with an independent same-branch
		// checkout (different inode) containing keep before child completion!
		if err := os.Remove(pw.AbsPath); err != nil {
			t.Fatal(err)
		}
		if _, err := git(t.Context(), repo, "worktree", "add", "-b", pw.Branch, pw.AbsPath, "main"); err != nil {
			t.Fatalf("add independent same-branch checkout: %v", err)
		}
		keepFile := filepath.Join(pw.AbsPath, "keep")
		if err := os.WriteFile(keepFile, []byte("keep-same"), 0o600); err != nil {
			t.Fatal(err)
		}

		err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "owner-r7",
			StorageKey:    "r7-same-k1",
			ExecutionMode: models.ExecutionModeWorktree,
		})
		if err == nil || !strings.Contains(err.Error(), "identity mismatch") {
			t.Fatalf("expected identity mismatch error for independent same-branch checkout, got %v", err)
		}
		if data, rerr := os.ReadFile(keepFile); rerr != nil || string(data) != "keep-same" {
			t.Fatalf("independent same-branch checkout keep file was deleted: %q err=%v", data, rerr)
		}
		if _, lerr := os.Stat(filepath.Join(canonBase, ".allocations", "r7-same-k1.json")); lerr != nil {
			t.Fatalf("ledger must remain after mismatch: %v", lerr)
		}
	})

	t.Run("interrupted", func(t *testing.T) {
		canonBase, root, repo, pw := setupPending(t, "r7-int-k1", "owner-r7", "cotask/int")
		if _, err := git(t.Context(), repo, "worktree", "add", "-b", pw.Branch, pw.AbsPath, "main"); err != nil {
			t.Fatal(err)
		}
		// Clean child checkout via Phase 1 manually (simulating transition to Phase 2),
		// then stage pw.Marker with real ledger persistence callback and stop!
		rec, found, err := readAllocationLedger(root, "r7-int-k1")
		if err != nil || !found {
			t.Fatalf("read ledger: found=%v err=%v", found, err)
		}
		persist := func() error { return writeAllocationLedger(root, "r7-int-k1", rec) }
		if err := removeVerifiedWorktreeWithID(t.Context(), root, canonBase, rec.PendingWorktrees[0].RepoRoot, rec.PendingWorktrees[0].Worktree, nil, persist); err != nil {
			t.Fatalf("clean child: %v", err)
		}
		rec.PendingWorktrees[0].CheckoutCleaned = true
		rec.PendingWorktrees[0].Worktree = nil
		if err := persist(); err != nil {
			t.Fatal(err)
		}
		opRel, _, staged, err := stageForVerifiedDeletion(root, rec.PendingWorktrees[0].Marker, false, persist)
		if err != nil || !staged {
			t.Fatalf("stage marker: staged=%v err=%v", staged, err)
		}

		// Retry cleanupWorkspace -> must resume marker removal, remove .trash/op-*,
		// remove empty container, and retire the ledger!
		if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "owner-r7",
			StorageKey:    "r7-int-k1",
			ExecutionMode: models.ExecutionModeWorktree,
		}); err != nil {
			t.Fatalf("retry cleanup after interrupted marker stage: %v", err)
		}
		if _, serr := os.Stat(filepath.Join(canonBase, filepath.FromSlash(opRel))); !os.IsNotExist(serr) {
			t.Fatalf("staging op dir %s remained after retry: %v", opRel, serr)
		}
		if _, serr := os.Stat(filepath.Join(canonBase, ".allocations", "r7-int-k1.json")); !os.IsNotExist(serr) {
			t.Fatalf("ledger was not retired after Phase 2 completion: %v", serr)
		}
		if _, serr := os.Stat(filepath.Join(canonBase, filepath.FromSlash(pw.Container.Rel))); !os.IsNotExist(serr) {
			t.Fatalf("container remained after retry: %v", serr)
		}
	})

	t.Run("nonempty", func(t *testing.T) {
		canonBase, _, repo, pw := setupPending(t, "r7-ne-k1", "owner-r7", "cotask/ne")
		if _, err := git(t.Context(), repo, "worktree", "add", "-b", pw.Branch, pw.AbsPath, "main"); err != nil {
			t.Fatal(err)
		}
		extra := filepath.Join(canonBase, filepath.FromSlash(pw.Container.Rel), "extra")
		if err := os.WriteFile(extra, []byte("blocker"), 0o600); err != nil {
			t.Fatal(err)
		}

		// First cleanup cleans child & marker, then fails ENOTEMPTY on container.
		if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "owner-r7",
			StorageKey:    "r7-ne-k1",
			ExecutionMode: models.ExecutionModeWorktree,
		}); err == nil {
			t.Fatal("expected ENOTEMPTY error on first cleanup")
		}
		// Remove extra file; retry MUST succeed without demanding the deleted marker!
		if err := os.Remove(extra); err != nil {
			t.Fatal(err)
		}
		if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "owner-r7",
			StorageKey:    "r7-ne-k1",
			ExecutionMode: models.ExecutionModeWorktree,
		}); err != nil {
			t.Fatalf("retry cleanup after removing extra file failed: %v", err)
		}
		if _, serr := os.Stat(filepath.Join(canonBase, ".allocations", "r7-ne-k1.json")); !os.IsNotExist(serr) {
			t.Fatalf("ledger was not retired on retry: %v", serr)
		}
	})

	t.Run("padded", func(t *testing.T) {
		canonBase, root, _, pw := setupPending(t, "r7-pad-k1", "owner-r7", "cotask/pad")
		markerAbs := filepath.Join(canonBase, filepath.FromSlash(pw.Marker.Rel))
		validJSON, err := os.ReadFile(markerAbs)
		if err != nil {
			t.Fatal(err)
		}

		// 1. Exact maxMarkerFileBytes (8192) padded single JSON succeeds.
		exactPad := append(append([]byte(nil), validJSON...), []byte(strings.Repeat(" ", maxMarkerFileBytes-len(validJSON)))...)
		if err := os.WriteFile(markerAbs, exactPad, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := verifyContainerAndMarker(root, pw.Container, pw.Marker, "r7-pad-k1", "owner-r7", pw.Nonce); err != nil {
			t.Fatalf("exact limit (%d bytes) marker should succeed: %v", len(exactPad), err)
		}

		// 2. Limit+1 (8193) bytes fails overflow check.
		overPad := append(append([]byte(nil), exactPad...), ' ')
		if err := os.WriteFile(markerAbs, overPad, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := verifyContainerAndMarker(root, pw.Container, pw.Marker, "r7-pad-k1", "owner-r7", pw.Nonce); err == nil {
			t.Fatal("limit+1 marker must fail overflow check")
		}

		// 3. 8192 spaces + hidden second JSON object fails both verify and cleanup!
		hidden := append(append([]byte(nil), validJSON...), []byte(strings.Repeat(" ", maxMarkerFileBytes)+`{"storageKey":"r7-pad-k1","taskId":"other","nonce":"x"}`)...)
		if err := os.WriteFile(markerAbs, hidden, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := verifyContainerAndMarker(root, pw.Container, pw.Marker, "r7-pad-k1", "owner-r7", pw.Nonce); err == nil {
			t.Fatal("padded marker with hidden second JSON object must fail verifyContainerAndMarker")
		}
		if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "owner-r7",
			StorageKey:    "r7-pad-k1",
			ExecutionMode: models.ExecutionModeWorktree,
		}); err == nil {
			t.Fatal("padded marker with hidden second JSON object must fail cleanupWorkspace")
		}
	})
}

func TestR8Pending(t *testing.T) {
	setupPending := func(t *testing.T, key, taskID, branch string) (string, *os.Root, string, pendingWorktreeRecord) {
		t.Helper()
		home := t.TempDir()
		t.Setenv("HOME", home)
		base := filepath.Join(home, "cotask_workspaces")
		if err := os.MkdirAll(base, 0o755); err != nil {
			t.Fatal(err)
		}
		canonBase, err := filepath.EvalSymlinks(base)
		if err != nil {
			t.Fatal(err)
		}
		canonBase = filepath.Clean(canonBase)
		repo := t.TempDir()
		initMultiDirRepo(t, repo)
		root, err := os.OpenRoot(canonBase)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = root.Close() })

		containerRel := "repo/" + key
		containerID, err := mkdirExclusiveNoFollow(root, 0o755, "repo", key)
		if err != nil {
			t.Fatal(err)
		}
		nonce := "r8-nonce-" + key
		markerRel := containerRel + "/" + worktreeOwnerMarkerFile
		markerBytes, _ := json.Marshal(worktreeOwnerMarker{
			StorageKey: key,
			TaskID:     taskID,
			Nonce:      nonce,
		})
		if err := writeAtomicRootFile(root, markerRel, append(markerBytes, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		markerID, err := captureFileIdentity(root, markerRel)
		if err != nil {
			t.Fatal(err)
		}
		wtID, err := mkdirExclusiveNoFollow(root, 0o755, "repo", key, "wt")
		if err != nil {
			t.Fatal(err)
		}
		pw := pendingWorktreeRecord{
			RepoRoot:  repo,
			Container: containerID,
			Marker:    markerID,
			Nonce:     nonce,
			Rel:       containerRel + "/wt",
			AbsPath:   filepath.Join(canonBase, "repo", key, "wt"),
			Branch:    branch,
			Primary:   true,
			Worktree:  wtID,
		}
		if err := writeAllocationLedger(root, key, &allocationLedger{
			StorageKey:       key,
			TaskID:           taskID,
			ExecutionMode:    models.ExecutionModeWorktree,
			PendingWorktrees: []pendingWorktreeRecord{pw},
		}); err != nil {
			t.Fatal(err)
		}
		return canonBase, root, repo, pw
	}

	t.Run("partialMissing", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			zeroDev bool
			zeroIno bool
		}{
			{name: "zero_dev_absent", zeroDev: true},
			{name: "zero_ino_absent", zeroIno: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				key := "r8-pm-" + tc.name
				canonBase, root, _, pw := setupPending(t, key, "owner-r8", "cotask/"+tc.name)
				// Remove the empty reserved wt directory so the target path is absent on disk.
				if err := os.Remove(pw.AbsPath); err != nil {
					t.Fatal(err)
				}
				rec, found, err := readAllocationLedger(root, key)
				if err != nil || !found {
					t.Fatalf("read ledger: found=%v err=%v", found, err)
				}
				if tc.zeroDev {
					rec.PendingWorktrees[0].Worktree.Dev = 0
				}
				if tc.zeroIno {
					rec.PendingWorktrees[0].Worktree.Ino = 0
				}
				if err := writeAllocationLedger(root, key, rec); err != nil {
					t.Fatal(err)
				}
				if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
					Op:            "cleanup",
					TaskID:        "owner-r8",
					StorageKey:    key,
					ExecutionMode: models.ExecutionModeWorktree,
				}); err == nil {
					t.Fatalf("expected fail-closed error for partial identity (%s) on absent path", tc.name)
				}
				if _, lerr := os.Stat(filepath.Join(canonBase, ".allocations", key+".json")); lerr != nil {
					t.Fatalf("ledger must remain after partial identity rejection: %v", lerr)
				}
			})
		}
	})

	t.Run("zeroDev", func(t *testing.T) {
		canonBase, root, repo, pw := setupPending(t, "r8-zdev", "owner-r8", "cotask/zdev")
		if _, err := git(t.Context(), repo, "worktree", "add", "-b", pw.Branch, pw.AbsPath, "main"); err != nil {
			t.Fatal(err)
		}
		keepFile := filepath.Join(pw.AbsPath, "keep")
		if err := os.WriteFile(keepFile, []byte("keep-zdev"), 0o600); err != nil {
			t.Fatal(err)
		}
		// Match both recorded Dev=0 and simulated filesystem Dev=0 (ok=true) so
		// only an explicit nonzero-component guard can block deletion.
		rec, found, err := readAllocationLedger(root, "r8-zdev")
		if err != nil || !found {
			t.Fatalf("read ledger: found=%v err=%v", found, err)
		}
		origDev, origIno := pw.Worktree.Dev, pw.Worktree.Ino
		rec.PendingWorktrees[0].Worktree.Dev = 0
		if err := writeAllocationLedger(root, "r8-zdev", rec); err != nil {
			t.Fatal(err)
		}
		origFn := fileIdentityFunc
		fileIdentityFunc = func(fi os.FileInfo) (uint64, uint64, bool) {
			dev, ino, ok := origFn(fi)
			if ok && dev == origDev && ino == origIno {
				return 0, ino, true
			}
			return dev, ino, ok
		}
		defer func() { fileIdentityFunc = origFn }()

		if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "owner-r8",
			StorageKey:    "r8-zdev",
			ExecutionMode: models.ExecutionModeWorktree,
		}); err == nil {
			t.Fatal("expected fail-closed error when fileIdentityFunc returns dev=0 with ok=true")
		}
		if data, rerr := os.ReadFile(keepFile); rerr != nil || string(data) != "keep-zdev" {
			t.Fatalf("keep file must remain intact on zeroDev: %q err=%v", data, rerr)
		}
		if _, lerr := os.Stat(filepath.Join(canonBase, ".allocations", "r8-zdev.json")); lerr != nil {
			t.Fatalf("ledger must remain on zeroDev: %v", lerr)
		}
	})

	t.Run("zeroIno", func(t *testing.T) {
		canonBase, root, repo, pw := setupPending(t, "r8-zino", "owner-r8", "cotask/zino")
		if _, err := git(t.Context(), repo, "worktree", "add", "-b", pw.Branch, pw.AbsPath, "main"); err != nil {
			t.Fatal(err)
		}
		keepFile := filepath.Join(pw.AbsPath, "keep")
		if err := os.WriteFile(keepFile, []byte("keep-zino"), 0o600); err != nil {
			t.Fatal(err)
		}
		// Match both recorded Ino=0 and simulated filesystem Ino=0 (ok=true) so
		// only an explicit nonzero-component guard can block deletion.
		rec, found, err := readAllocationLedger(root, "r8-zino")
		if err != nil || !found {
			t.Fatalf("read ledger: found=%v err=%v", found, err)
		}
		origDev, origIno := pw.Worktree.Dev, pw.Worktree.Ino
		rec.PendingWorktrees[0].Worktree.Ino = 0
		if err := writeAllocationLedger(root, "r8-zino", rec); err != nil {
			t.Fatal(err)
		}
		origFn := fileIdentityFunc
		fileIdentityFunc = func(fi os.FileInfo) (uint64, uint64, bool) {
			dev, ino, ok := origFn(fi)
			if ok && dev == origDev && ino == origIno {
				return dev, 0, true
			}
			return dev, ino, ok
		}
		defer func() { fileIdentityFunc = origFn }()

		if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "owner-r8",
			StorageKey:    "r8-zino",
			ExecutionMode: models.ExecutionModeWorktree,
		}); err == nil {
			t.Fatal("expected fail-closed error when fileIdentityFunc returns ino=0 with ok=true")
		}
		if data, rerr := os.ReadFile(keepFile); rerr != nil || string(data) != "keep-zino" {
			t.Fatalf("keep file must remain intact on zeroIno: %q err=%v", data, rerr)
		}
		if _, lerr := os.Stat(filepath.Join(canonBase, ".allocations", "r8-zino.json")); lerr != nil {
			t.Fatalf("ledger must remain on zeroIno: %v", lerr)
		}
	})

	t.Run("captureRejectsZeroComponents", func(t *testing.T) {
		_, root, _, pw := setupPending(t, "r8-cap", "owner-r8", "cotask/cap")
		for _, tc := range []struct {
			name string
			fn   func(os.FileInfo) (uint64, uint64, bool)
		}{
			{name: "not_ok", fn: func(os.FileInfo) (uint64, uint64, bool) { return 0, 0, false }},
			{name: "zero_dev", fn: func(os.FileInfo) (uint64, uint64, bool) { return 0, 42, true }},
			{name: "zero_ino", fn: func(os.FileInfo) (uint64, uint64, bool) { return 7, 0, true }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				orig := fileIdentityFunc
				fileIdentityFunc = tc.fn
				defer func() { fileIdentityFunc = orig }()
				if _, err := captureDirIdentity(root, pw.Rel); err == nil {
					t.Fatalf("captureDirIdentity(%s) must fail closed", tc.name)
				}
				if _, err := captureFileIdentity(root, pw.Marker.Rel); err == nil {
					t.Fatalf("captureFileIdentity(%s) must fail closed", tc.name)
				}
			})
		}
	})

	t.Run("stagedEmpty", func(t *testing.T) {
		for _, withFlag := range []bool{true, false} {
			name := "persisted_flag"
			key := "r8-se-flag"
			if !withFlag {
				name = "pre_staged_unflagged"
				key = "r8-se-plain"
			}
			t.Run(name, func(t *testing.T) {
				canonBase, root, _, pw := setupPending(t, key, "owner-r8", "cotask/"+key)
				// Simulate interruption right after an unpopulated empty reserved wt is staged.
				rec, found, err := readAllocationLedger(root, key)
				if err != nil || !found {
					t.Fatalf("read ledger: found=%v err=%v", found, err)
				}
				rec.PendingWorktrees[0].StagedAsEmptyDir = withFlag
				persist := func() error { return writeAllocationLedger(root, key, rec) }
				opRel, _, staged, err := stageForVerifiedDeletion(root, rec.PendingWorktrees[0].Worktree, true, persist)
				if err != nil || !staged {
					t.Fatalf("stage empty wt: staged=%v err=%v", staged, err)
				}

				// A single retry must remove the staged empty dir without invoking git worktree
				// repair/remove and retire the ledger cleanly on the first attempt.
				if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
					Op:            "cleanup",
					TaskID:        "owner-r8",
					StorageKey:    key,
					ExecutionMode: models.ExecutionModeWorktree,
				}); err != nil {
					t.Fatalf("single retry for staged empty reservation failed: %v", err)
				}
				if _, serr := os.Stat(filepath.Join(canonBase, filepath.FromSlash(opRel))); !os.IsNotExist(serr) {
					t.Fatalf("staging op dir %s remained: %v", opRel, serr)
				}
				if _, serr := os.Stat(filepath.Join(canonBase, filepath.FromSlash(pw.Container.Rel))); !os.IsNotExist(serr) {
					t.Fatalf("container remained after retry: %v", serr)
				}
				if _, serr := os.Stat(filepath.Join(canonBase, ".allocations", key+".json")); !os.IsNotExist(serr) {
					t.Fatalf("ledger was not retired on single retry: %v", serr)
				}
			})
		}
	})
}

func TestR8Limits(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	base := filepath.Join(home, "cotask_workspaces")
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}
	canonBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		t.Fatal(err)
	}
	canonBase = filepath.Clean(canonBase)
	root, err := os.OpenRoot(canonBase)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if _, err := ensureNoFollowSubDir(root, 0o700, ".allocations"); err != nil {
		t.Fatal(err)
	}

	// Tombstone boundaries: exact maxTombstoneFileBytes succeeds, +1 fails, trailing {} fails.
	tombJSON, err := json.Marshal(allocationTombstone{StorageKey: "lim-tomb", TaskID: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	tombRel := tombstoneRel("lim-tomb")
	exactTomb := append(append([]byte(nil), tombJSON...), []byte(strings.Repeat(" ", maxTombstoneFileBytes-len(tombJSON)))...)
	if err := writeAtomicRootFile(root, tombRel, exactTomb, 0o600); err != nil {
		t.Fatal(err)
	}
	if tomb, found, err := readAllocationTombstone(root, "lim-tomb"); err != nil || !found || tomb.TaskID != "t1" {
		t.Fatalf("exact-limit tombstone failed: found=%v tomb=%+v err=%v", found, tomb, err)
	}
	overTomb := append(append([]byte(nil), exactTomb...), ' ')
	if err := writeAtomicRootFile(root, tombRel, overTomb, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readAllocationTombstone(root, "lim-tomb"); err == nil {
		t.Fatal("limit+1 tombstone must fail bounded read")
	}
	trailingTomb := append(append([]byte(nil), tombJSON...), []byte(" {}")...)
	if err := writeAtomicRootFile(root, tombRel, trailingTomb, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readAllocationTombstone(root, "lim-tomb"); err == nil {
		t.Fatal("tombstone with trailing JSON object within limit must fail")
	}
	if err := writeAllocationTombstone(root, "lim-tomb-big", strings.Repeat("x", maxTombstoneFileBytes)); err == nil {
		t.Fatal("oversized tombstone write must be rejected before writing")
	}
	if _, err := root.Lstat(tombstoneRel("lim-tomb-big")); !os.IsNotExist(err) {
		t.Fatalf("oversized tombstone must not be written to disk: %v", err)
	}

	// Ledger boundaries: exact maxLedgerFileBytes succeeds, +1 fails, trailing {} fails.
	ledgerJSON, err := json.Marshal(&allocationLedger{
		StorageKey:    "lim-ledg",
		TaskID:        "t1",
		ExecutionMode: models.ExecutionModeWorktree,
	})
	if err != nil {
		t.Fatal(err)
	}
	ledgerRel := allocationRel("lim-ledg")
	exactLedger := append(append([]byte(nil), ledgerJSON...), []byte(strings.Repeat(" ", maxLedgerFileBytes-len(ledgerJSON)))...)
	if err := writeAtomicRootFile(root, ledgerRel, exactLedger, 0o600); err != nil {
		t.Fatal(err)
	}
	if rec, found, err := readAllocationLedger(root, "lim-ledg"); err != nil || !found || rec.TaskID != "t1" {
		t.Fatalf("exact-limit ledger failed: found=%v rec=%+v err=%v", found, rec, err)
	}
	overLedger := append(append([]byte(nil), exactLedger...), ' ')
	if err := writeAtomicRootFile(root, ledgerRel, overLedger, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readAllocationLedger(root, "lim-ledg"); err == nil {
		t.Fatal("limit+1 ledger must fail bounded read")
	}
	trailingLedger := append(append([]byte(nil), ledgerJSON...), []byte(" {}")...)
	if err := writeAtomicRootFile(root, ledgerRel, trailingLedger, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readAllocationLedger(root, "lim-ledg"); err == nil {
		t.Fatal("ledger with trailing JSON object within limit must fail")
	}
	if err := writeAllocationLedger(root, "lim-ledg-big", &allocationLedger{
		StorageKey:    "lim-ledg-big",
		TaskID:        strings.Repeat("x", maxLedgerFileBytes),
		ExecutionMode: models.ExecutionModeWorktree,
	}); err == nil {
		t.Fatal("oversized ledger write must be rejected before writing")
	}
	if _, err := root.Lstat(allocationRel("lim-ledg-big")); !os.IsNotExist(err) {
		t.Fatalf("oversized ledger must not be written to disk: %v", err)
	}
}

func TestR9Pending(t *testing.T) {
	setupPending := func(t *testing.T, key, taskID, branch string) (string, *os.Root, string, pendingWorktreeRecord) {
		t.Helper()
		home := t.TempDir()
		t.Setenv("HOME", home)
		canonBase, err := canonicalWorkspaceBase()
		if err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(canonBase)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = root.Close() })
		repo := t.TempDir()
		initMultiDirRepo(t, repo)

		containerID, err := mkdirExclusiveNoFollow(root, 0o755, "repo", key)
		if err != nil {
			t.Fatal(err)
		}
		nonce := "99887766554433221100aabbccddeeff"
		markerRel := containerID.Rel + "/" + worktreeOwnerMarkerFile
		markerJSON, _ := json.Marshal(worktreeOwnerMarker{StorageKey: key, TaskID: taskID, Nonce: nonce})
		if err := writeAtomicRootFile(root, markerRel, append(markerJSON, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		markerID, err := captureFileIdentity(root, markerRel)
		if err != nil {
			t.Fatal(err)
		}
		wtID, err := mkdirExclusiveNoFollow(root, 0o755, "repo", key, "wt")
		if err != nil {
			t.Fatal(err)
		}
		wtRel := containerID.Rel + "/wt"
		wtAbs := filepath.Join(canonBase, filepath.FromSlash(wtRel))
		pw := pendingWorktreeRecord{
			RepoRoot:  canonicalRepoPath(repo),
			Container: containerID,
			Marker:    markerID,
			Nonce:     nonce,
			Rel:       wtRel,
			AbsPath:   wtAbs,
			Branch:    branch,
			Primary:   true,
			Worktree:  wtID,
		}
		if err := writeAllocationLedger(root, key, &allocationLedger{
			StorageKey:       key,
			TaskID:           taskID,
			ExecutionMode:    models.ExecutionModeWorktree,
			PendingWorktrees: []pendingWorktreeRecord{pw},
		}); err != nil {
			t.Fatal(err)
		}
		return canonBase, root, repo, pw
	}

	t.Run("trace", func(t *testing.T) {
		canonBase, root, _, pw := setupPending(t, "r9-trace", "owner-r9", "cotask/r9-trace")
		rec, found, err := readAllocationLedger(root, "r9-trace")
		if err != nil || !found {
			t.Fatalf("read ledger: found=%v err=%v", found, err)
		}
		rec.PendingWorktrees[0].StagedAsEmptyDir = true
		persist := func() error { return writeAllocationLedger(root, "r9-trace", rec) }
		opRel, _, staged, err := stageForVerifiedDeletion(root, rec.PendingWorktrees[0].Worktree, true, persist)
		if err != nil || !staged {
			t.Fatalf("stage empty wt: staged=%v err=%v", staged, err)
		}

		// Wrap git via a PATH shim that counts every git invocation.
		shimDir := t.TempDir()
		countFile := filepath.Join(shimDir, "git-count.log")
		shimScript := "#!/bin/sh\necho call >> " + countFile + "\nexit 99\n"
		if err := os.WriteFile(filepath.Join(shimDir, "git"), []byte(shimScript), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", shimDir)

		if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "owner-r9",
			StorageKey:    "r9-trace",
			ExecutionMode: models.ExecutionModeWorktree,
		}); err != nil {
			t.Fatalf("flagged StagedAsEmptyDir resume failed: %v", err)
		}
		if data, rerr := os.ReadFile(countFile); rerr == nil && len(bytes.TrimSpace(data)) > 0 {
			t.Fatalf("expected 0 git invocations on persisted StagedAsEmptyDir resume, got:\n%s", string(data))
		}
		if _, serr := os.Stat(filepath.Join(canonBase, filepath.FromSlash(opRel))); !os.IsNotExist(serr) {
			t.Fatalf("staging op dir %s remained: %v", opRel, serr)
		}
		if _, serr := os.Stat(filepath.Join(canonBase, filepath.FromSlash(pw.Container.Rel))); !os.IsNotExist(serr) {
			t.Fatalf("container remained: %v", serr)
		}
		if _, found, err := readAllocationLedger(root, "r9-trace"); err != nil || found {
			t.Fatalf("ledger was not retired: found=%v err=%v", found, err)
		}
	})

	t.Run("nogit", func(t *testing.T) {
		_, root, _, _ := setupPending(t, "r9-nogit", "owner-r9", "cotask/r9-nogit")
		rec, found, err := readAllocationLedger(root, "r9-nogit")
		if err != nil || !found {
			t.Fatalf("read ledger: found=%v err=%v", found, err)
		}
		rec.PendingWorktrees[0].StagedAsEmptyDir = true
		persist := func() error { return writeAllocationLedger(root, "r9-nogit", rec) }
		if _, _, staged, err := stageForVerifiedDeletion(root, rec.PendingWorktrees[0].Worktree, true, persist); err != nil || !staged {
			t.Fatalf("stage empty wt: staged=%v err=%v", staged, err)
		}

		// Empty PATH: git binary is completely absent.
		t.Setenv("PATH", t.TempDir())
		if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "owner-r9",
			StorageKey:    "r9-nogit",
			ExecutionMode: models.ExecutionModeWorktree,
		}); err != nil {
			t.Fatalf("cleanup with persisted StagedAsEmptyDir failed without git in PATH: %v", err)
		}
		if _, found, err := readAllocationLedger(root, "r9-nogit"); err != nil || found {
			t.Fatalf("ledger was not retired: found=%v err=%v", found, err)
		}
	})

	t.Run("nearLimit", func(t *testing.T) {
		// 1. Largest admissible pending allocation (padded right up to maxLedgerAdmissionBytes)
		// must survive interrupted staging and full cleanup to .tombstone.
		_, root, repo, _ := setupPending(t, "r9-near", "owner-r9", "cotask/r9-near")
		rec, found, err := readAllocationLedger(root, "r9-near")
		if err != nil || !found {
			t.Fatalf("read ledger: found=%v err=%v", found, err)
		}
		realRepo := canonicalRepoPath(repo)
		padSeg := strings.Repeat("a", 120)
		// Build realistic secondary entries referencing the real repository with
		// multi-segment non-existent paths under .secondary/ so cleanup retires all
		// entries cleanly to .tombstone.
		for i := 0; i < 60; i++ {
			baseRel := fmt.Sprintf(".secondary/r9-near/s-%03d/%s/%s/%s/%s/%s/%s/%s/%s", i, padSeg, padSeg, padSeg, padSeg, padSeg, padSeg, padSeg, padSeg)
			r := secondaryWorktreeRecord{
				RepoRoot:  realRepo,
				Dir:       dirIdentity{Rel: baseRel + "/wt", Dev: 1, Ino: uint64(i + 1)},
				Container: &dirIdentity{Rel: baseRel, Dev: 1, Ino: uint64(i + 501)},
				Marker:    &dirIdentity{Rel: baseRel + "/.cotask-owner", Dev: 1, Ino: uint64(i + 1001)},
			}
			rec.SecondaryWorktrees = append(rec.SecondaryWorktrees, r)
		}
		raw, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		pad := maxLedgerAdmissionBytes - len(raw) - 1
		if pad <= 0 {
			t.Fatalf("expected positive admission headroom pad, got %d (raw=%d)", pad, len(raw))
		}
		// Pad Branch on PendingWorktrees[0] to hit exact maxLedgerAdmissionBytes.
		rec.PendingWorktrees[0].Branch += "-" + strings.Repeat("b", pad-1)
		if err := writeAllocationLedger(root, "r9-near", rec); err != nil {
			t.Fatalf("admit max-size ledger: %v", err)
		}
		fi, err := root.Stat(allocationRel("r9-near"))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Size() != maxLedgerAdmissionBytes {
			t.Fatalf("admitted ledger size = %d, want exact maxLedgerAdmissionBytes (%d)", fi.Size(), maxLedgerAdmissionBytes)
		}
		// One byte past maxLedgerAdmissionBytes must be rejected at admission.
		overRec := *rec
		overRec.PendingWorktrees = append([]pendingWorktreeRecord(nil), rec.PendingWorktrees...)
		overRec.PendingWorktrees[0].Branch += "z"
		if err := writeAllocationLedger(root, "r9-near-over", &overRec); err == nil {
			t.Fatal("ledger exceeding maxLedgerAdmissionBytes must be rejected at admission")
		}

		// Simulate interrupted staging on the max-admissible pending allocation, then clean up.
		rec.PendingWorktrees[0].StagedAsEmptyDir = true
		cleanupPersist := func() error { return writeAllocationLedgerForCleanup(root, "r9-near", rec) }
		if _, _, staged, err := stageForVerifiedDeletion(root, rec.PendingWorktrees[0].Worktree, true, cleanupPersist); err != nil || !staged {
			t.Fatalf("stage max-admissible pending wt: staged=%v err=%v", staged, err)
		}
		if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "owner-r9",
			StorageKey:    "r9-near",
			ExecutionMode: models.ExecutionModeWorktree,
		}); err != nil {
			t.Fatalf("cleanup max-admissible ledger failed: %v", err)
		}
		if _, found, err := readAllocationLedger(root, "r9-near"); err != nil || found {
			t.Fatalf("max-admissible ledger was not retired: found=%v err=%v", found, err)
		}
		if tomb, found, err := readAllocationTombstone(root, "r9-near"); err != nil || !found || tomb.TaskID != "owner-r9" {
			t.Fatalf("expected tombstone after cleanup, got found=%v tomb=%+v err=%v", found, tomb, err)
		}
	})

	t.Run("legacyIndentedExactLimit", func(t *testing.T) {
		// An already-accepted legacy indented 262144-byte ledger on disk must
		// compactly rewrite during cleanup and retire cleanly to .tombstone.
		_, root, repo, _ := setupPending(t, "r9-ind", "owner-r9", "cotask/r9-ind")
		rec, found, err := readAllocationLedger(root, "r9-ind")
		if err != nil || !found {
			t.Fatalf("read ledger: found=%v err=%v", found, err)
		}
		realRepo := canonicalRepoPath(repo)
		padSeg := strings.Repeat("a", 120)
		for i := 0; i < 40; i++ {
			baseRel := fmt.Sprintf(".secondary/r9-ind/s-%03d/%s/%s/%s/%s/%s", i, padSeg, padSeg, padSeg, padSeg, padSeg)
			rec.SecondaryWorktrees = append(rec.SecondaryWorktrees, secondaryWorktreeRecord{
				RepoRoot:  realRepo,
				Dir:       dirIdentity{Rel: baseRel + "/wt", Dev: 1, Ino: uint64(i + 1)},
				Container: &dirIdentity{Rel: baseRel, Dev: 1, Ino: uint64(i + 501)},
				Marker:    &dirIdentity{Rel: baseRel + "/.cotask-owner", Dev: 1, Ino: uint64(i + 1001)},
			})
		}
		raw, err := json.MarshalIndent(rec, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		pad := maxLedgerFileBytes - len(raw) - 1
		if pad <= 0 {
			t.Fatalf("expected positive pad for indented fixture, got %d", pad)
		}
		raw = append(raw, []byte(strings.Repeat(" ", pad))...)
		raw = append(raw, '\n')
		if len(raw) != maxLedgerFileBytes {
			t.Fatalf("fixture size = %d, want %d", len(raw), maxLedgerFileBytes)
		}
		if err := writeAtomicRootFile(root, allocationRel("r9-ind"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "owner-r9",
			StorageKey:    "r9-ind",
			ExecutionMode: models.ExecutionModeWorktree,
		}); err != nil {
			t.Fatalf("cleanup of exact-limit legacy indented ledger failed: %v", err)
		}
		if _, found, err := readAllocationLedger(root, "r9-ind"); err != nil || found {
			t.Fatalf("legacy indented ledger was not retired: found=%v err=%v", found, err)
		}
		if tomb, found, err := readAllocationTombstone(root, "r9-ind"); err != nil || !found || tomb.TaskID != "owner-r9" {
			t.Fatalf("expected tombstone after legacy ledger cleanup, got found=%v tomb=%+v err=%v", found, tomb, err)
		}
	})
}

func TestR10Pending(t *testing.T) {
	setupFlagOnlyPending := func(t *testing.T, key, taskID, branch string) (string, *os.Root, pendingWorktreeRecord) {
		t.Helper()
		home := t.TempDir()
		t.Setenv("HOME", home)
		canonBase, err := canonicalWorkspaceBase()
		if err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(canonBase)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = root.Close() })
		repo := t.TempDir()
		initMultiDirRepo(t, repo)

		containerID, err := mkdirExclusiveNoFollow(root, 0o755, "repo", key)
		if err != nil {
			t.Fatal(err)
		}
		nonce := "10101010101010101010101010101010"
		markerRel := containerID.Rel + "/" + worktreeOwnerMarkerFile
		markerJSON, _ := json.Marshal(worktreeOwnerMarker{StorageKey: key, TaskID: taskID, Nonce: nonce})
		if err := writeAtomicRootFile(root, markerRel, append(markerJSON, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		markerID, err := captureFileIdentity(root, markerRel)
		if err != nil {
			t.Fatal(err)
		}
		wtID, err := mkdirExclusiveNoFollow(root, 0o755, "repo", key, "wt")
		if err != nil {
			t.Fatal(err)
		}
		wtRel := containerID.Rel + "/wt"
		wtAbs := filepath.Join(canonBase, filepath.FromSlash(wtRel))
		// Durable interruption between persisting StagedAsEmptyDir=true and
		// staging wt (Worktree.StagedRel == "", CheckoutCleaned == false).
		pw := pendingWorktreeRecord{
			RepoRoot:         canonicalRepoPath(repo),
			Container:        containerID,
			Marker:           markerID,
			Nonce:            nonce,
			Rel:              wtRel,
			AbsPath:          wtAbs,
			Branch:           branch,
			Primary:          true,
			Worktree:         wtID,
			StagedAsEmptyDir: true,
		}
		if err := writeAllocationLedger(root, key, &allocationLedger{
			StorageKey:       key,
			TaskID:           taskID,
			ExecutionMode:    models.ExecutionModeWorktree,
			PendingWorktrees: []pendingWorktreeRecord{pw},
		}); err != nil {
			t.Fatal(err)
		}
		return canonBase, root, pw
	}

	t.Run("flagTrace", func(t *testing.T) {
		canonBase, root, pw := setupFlagOnlyPending(t, "r10-ftrace", "owner-r10", "cotask/r10-ftrace")
		shimDir := t.TempDir()
		countFile := filepath.Join(shimDir, "git-count.log")
		shimScript := "#!/bin/sh\necho call >> " + countFile + "\nexit 99\n"
		if err := os.WriteFile(filepath.Join(shimDir, "git"), []byte(shimScript), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", shimDir)

		if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "owner-r10",
			StorageKey:    "r10-ftrace",
			ExecutionMode: models.ExecutionModeWorktree,
		}); err != nil {
			t.Fatalf("cleanup with StagedAsEmptyDir && empty StagedRel failed: %v", err)
		}
		if data, rerr := os.ReadFile(countFile); rerr == nil && len(bytes.TrimSpace(data)) > 0 {
			t.Fatalf("expected 0 git invocations on StagedAsEmptyDir before StagedRel, got:\n%s", string(data))
		}
		if _, serr := os.Stat(filepath.Join(canonBase, filepath.FromSlash(pw.Container.Rel))); !os.IsNotExist(serr) {
			t.Fatalf("container remained: %v", serr)
		}
		if _, found, err := readAllocationLedger(root, "r10-ftrace"); err != nil || found {
			t.Fatalf("ledger was not retired: found=%v err=%v", found, err)
		}
		if tomb, found, err := readAllocationTombstone(root, "r10-ftrace"); err != nil || !found || tomb.TaskID != "owner-r10" {
			t.Fatalf("expected verified tombstone, got found=%v tomb=%+v err=%v", found, tomb, err)
		}
	})

	t.Run("flagOnly", func(t *testing.T) {
		_, root, _ := setupFlagOnlyPending(t, "r10-fonly", "owner-r10", "cotask/r10-fonly")
		t.Setenv("PATH", "")

		if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "owner-r10",
			StorageKey:    "r10-fonly",
			ExecutionMode: models.ExecutionModeWorktree,
		}); err != nil {
			t.Fatalf("cleanup with StagedAsEmptyDir && empty StagedRel && PATH=\"\" failed: %v", err)
		}
		if _, found, err := readAllocationLedger(root, "r10-fonly"); err != nil || found {
			t.Fatalf("ledger was not retired in single call: found=%v err=%v", found, err)
		}
		if tomb, found, err := readAllocationTombstone(root, "r10-fonly"); err != nil || !found || tomb.TaskID != "owner-r10" {
			t.Fatalf("expected verified tombstone, got found=%v tomb=%+v err=%v", found, tomb, err)
		}
	})

	t.Run("flagMismatch", func(t *testing.T) {
		_, root, pw := setupFlagOnlyPending(t, "r10-fmis", "owner-r10", "cotask/r10-fmis")
		// Replace empty wt with a different directory containing a foreign file.
		if err := os.Remove(pw.AbsPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(pw.AbsPath, 0o755); err != nil {
			t.Fatal(err)
		}
		keepFile := filepath.Join(pw.AbsPath, "keep")
		if err := os.WriteFile(keepFile, []byte("foreign"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", "")

		if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "owner-r10",
			StorageKey:    "r10-fmis",
			ExecutionMode: models.ExecutionModeWorktree,
		}); err == nil {
			t.Fatal("expected fail-closed identity mismatch error for replaced wt")
		}
		if data, rerr := os.ReadFile(keepFile); rerr != nil || string(data) != "foreign" {
			t.Fatalf("foreign file in replaced wt was deleted: %q err=%v", data, rerr)
		}
		if _, found, err := readAllocationLedger(root, "r10-fmis"); err != nil || !found {
			t.Fatalf("ledger must remain after mismatch: found=%v err=%v", found, err)
		}
	})

	t.Run("flagNonEmpty", func(t *testing.T) {
		_, root, pw := setupFlagOnlyPending(t, "r10-fne", "owner-r10", "cotask/r10-fne")
		keepFile := filepath.Join(pw.AbsPath, "keep")
		if err := os.WriteFile(keepFile, []byte("nonempty"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", "")

		if err := cleanupWorkspace(t.Context(), &models.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        "owner-r10",
			StorageKey:    "r10-fne",
			ExecutionMode: models.ExecutionModeWorktree,
		}); err == nil {
			t.Fatal("expected ENOTEMPTY error for non-empty wt")
		}
		if data, rerr := os.ReadFile(keepFile); rerr != nil || string(data) != "nonempty" {
			t.Fatalf("foreign file inside wt was deleted: %q err=%v", data, rerr)
		}
		if _, found, err := readAllocationLedger(root, "r10-fne"); err != nil || !found {
			t.Fatalf("ledger must remain after ENOTEMPTY: found=%v err=%v", found, err)
		}
	})
}
