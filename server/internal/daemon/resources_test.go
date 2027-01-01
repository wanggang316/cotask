//go:build unix

package daemon

import (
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
