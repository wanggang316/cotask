package store

import (
	"context"
	"errors"
	"testing"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
)

func TestFinishMergedTaskTxPolicyMatrixAndProjectLess(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	user, team, err := s.RegisterUser(ctx, "a@example.com", "Alice", "hash", "Acme")
	if err != nil {
		t.Fatal(err)
	}

	bTrue, bFalse := true, false

	// 1. Project-less tasks: close_on_merge = nil/true closes to done; false keeps open.
	plCases := []struct {
		name      string
		close     *bool
		wantMoved bool
	}{
		{"project-less nil", nil, true},
		{"project-less true", &bTrue, true},
		{"project-less false", &bFalse, false},
	}
	for i, tc := range plCases {
		task, _, err := s.CreateTask(ctx, team.ID, TaskInput{
			Title:        tc.name,
			Status:       models.StatusInProgress,
			CloseOnMerge: tc.close,
			CreatedBy:    user.ID,
		})
		if err != nil {
			t.Fatal(err)
		}
		pr, _, _, err := s.UpsertPullRequest(ctx, task.ID, PullRequestInput{
			Repo: "acme/standalone", Number: 100 + i, URL: "https://github.com/acme/standalone/pull/100", State: "merged",
		})
		if err != nil {
			t.Fatal(err)
		}
		tx, err := s.beginTaskWrite(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, moved, err := FinishMergedTaskTx(ctx, tx, pr)
		if err != nil {
			tx.Rollback()
			t.Fatalf("%s: FinishMergedTaskTx err: %v", tc.name, err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		if moved != tc.wantMoved {
			t.Fatalf("%s: moved = %v, want %v", tc.name, moved, tc.wantMoved)
		}
		after, err := s.GetTask(ctx, task.ID)
		if err != nil {
			t.Fatal(err)
		}
		if tc.wantMoved && (after.Status != models.StatusDone || after.CompletedAt == nil) {
			t.Fatalf("%s: expected done with completedAt, got %s %v", tc.name, after.Status, after.CompletedAt)
		}
		if !tc.wantMoved && after.Status != models.StatusInProgress {
			t.Fatalf("%s: expected in_progress, got %s", tc.name, after.Status)
		}
	}

	// 2. Project tasks: 9-cell matrix (done / wake_owner / none x nil / true / false).
	matrix := []struct {
		projPolicy string
		close      *bool
		wantMoved  bool
	}{
		{models.PRMergePolicyDone, nil, true},
		{models.PRMergePolicyDone, &bTrue, true},
		{models.PRMergePolicyDone, &bFalse, false},
		{models.PRMergePolicyWakeOwner, nil, false},
		{models.PRMergePolicyWakeOwner, &bTrue, true},
		{models.PRMergePolicyWakeOwner, &bFalse, false},
		{models.PRMergePolicyNone, nil, false},
		{models.PRMergePolicyNone, &bTrue, true},
		{models.PRMergePolicyNone, &bFalse, false},
	}
	for i, tc := range matrix {
		proj, err := s.CreateProject(ctx, team.ID, ProjectInput{
			Key:           "P" + string(rune('A'+i)),
			Name:          "Proj " + tc.projPolicy,
			PRMergePolicy: tc.projPolicy,
			CreatedBy:     user.ID,
		})
		if err != nil {
			t.Fatal(err)
		}
		task, _, err := s.CreateTask(ctx, team.ID, TaskInput{
			ProjectID:    &proj.ID,
			Title:        "Matrix task",
			Status:       models.StatusInProgress,
			CloseOnMerge: tc.close,
			CreatedBy:    user.ID,
		})
		if err != nil {
			t.Fatal(err)
		}
		pr, _, _, err := s.UpsertPullRequest(ctx, task.ID, PullRequestInput{
			Repo: "acme/app", Number: 200 + i, URL: "https://github.com/acme/app/pull/200", State: "merged",
		})
		if err != nil {
			t.Fatal(err)
		}
		tx, err := s.beginTaskWrite(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, moved, err := FinishMergedTaskTx(ctx, tx, pr)
		if err != nil {
			tx.Rollback()
			t.Fatalf("matrix[%d]: %v", i, err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		if moved != tc.wantMoved {
			t.Fatalf("matrix[%d] (policy=%s, close=%v): moved = %v, want %v", i, tc.projPolicy, tc.close, moved, tc.wantMoved)
		}
	}
}

func TestProjectsForRepoMatchesSecondaryGitRepoAndDeduplicates(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	user, team, err := s.RegisterUser(ctx, "b@example.com", "Bob", "hash", "Acme")
	if err != nil {
		t.Fatal(err)
	}
	proj, err := s.CreateProject(ctx, team.ID, ProjectInput{
		Key:       "ENG",
		Name:      "Engineering",
		RepoURL:   "https://github.com/acme/primary",
		CreatedBy: user.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	isPrim := false
	if _, err := s.CreateProjectResource(ctx, proj.ID, ProjectResourceInput{
		Kind:      models.ResourceKindGitRepo,
		Name:      "secondary-sdk",
		RepoURL:   "acme/sdk",
		IsPrimary: &isPrim,
	}); err != nil {
		t.Fatal(err)
	}

	// Matches primary (deduplicated even though both projects.repo_url and project_resources match).
	primIDs, err := s.ProjectsForRepo(ctx, team.ID, "ACME/PRIMARY")
	if err != nil || len(primIDs) != 1 || primIDs[0] != proj.ID {
		t.Fatalf("ProjectsForRepo primary = %v, %v; want [%s]", primIDs, err, proj.ID)
	}
	// Matches secondary git_repo resource.
	secIDs, err := s.ProjectsForRepo(ctx, team.ID, "acme/sdk")
	if err != nil || len(secIDs) != 1 || secIDs[0] != proj.ID {
		t.Fatalf("ProjectsForRepo secondary = %v, %v; want [%s]", secIDs, err, proj.ID)
	}
}

func TestEngineTxProjectLessStateAndSweep(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	user, team, err := s.RegisterUser(ctx, "c@example.com", "Carol", "hash", "Acme")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegisterRuntimes(ctx, user.ID, "dmn-1", "Mac", []models.RuntimeRegister{{Provider: "opencode", Version: "1"}}); err != nil {
		t.Fatal(err)
	}
	agents, err := s.ListAgents(ctx, team.ID, user.ID, false, false)
	if err != nil || len(agents) == 0 {
		t.Fatalf("agents: %+v %v", agents, err)
	}
	agentID := agents[0].ID

	task, _, err := s.CreateTask(ctx, team.ID, TaskInput{
		Title:           "Standalone direct task",
		Status:          models.StatusTodo,
		AssigneeAgentID: &agentID,
		CreatedBy:       user.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := s.EngineTx(ctx, func(tx engine.Tx) error {
		et, err := tx.Task(ctx, task.ID)
		if err != nil {
			return err
		}
		if et.State != "todo" || et.Category != "todo" || et.AssigneeAgentID != agentID {
			t.Fatalf("unexpected project-less engine.Task: %+v", et)
		}
		ids, err := tx.SweepTaskIDs(ctx)
		if err != nil {
			return err
		}
		found := false
		for _, id := range ids {
			if id == task.ID {
				found = true
			}
		}
		if !found {
			t.Fatalf("SweepTaskIDs did not include direct-agent task %s: %v", task.ID, ids)
		}
		if err := tx.SetTaskState(ctx, task.ID, "in_progress"); err != nil {
			return err
		}
		et, err = tx.Task(ctx, task.ID)
		if err != nil {
			return err
		}
		if et.State != "in_progress" || et.Category != "in_progress" {
			t.Fatalf("SetTaskState in_progress failed: %+v", et)
		}
		if err := tx.SetTaskState(ctx, task.ID, "done"); err != nil {
			return err
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	doneTask, err := s.GetTask(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if doneTask.Status != models.StatusDone || doneTask.CompletedAt == nil {
		t.Fatalf("expected done task with completedAt, got %+v", doneTask)
	}
}

func TestProjectsForRepoTrailingSlashAndUpperGitSuffix(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	user, team, err := s.RegisterUser(ctx, "norm@example.com", "Norm", "hash", "Acme")
	if err != nil {
		t.Fatal(err)
	}
	p1, err := s.CreateProject(ctx, team.ID, ProjectInput{Key: "P1", Name: "Slash", CreatedBy: user.ID})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := s.CreateProject(ctx, team.ID, ProjectInput{Key: "P2", Name: "Upper", CreatedBy: user.ID})
	if err != nil {
		t.Fatal(err)
	}
	// Seed persisted legacy variants directly to exercise normalization on read.
	if _, err := s.db.ExecContext(ctx, `UPDATE projects SET repo_url = 'https://github.com/O/R.git/' WHERE id = ?`, p1.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO project_resources (id, project_id, kind, name, repo_url, execution_mode, is_primary, position) VALUES ('res-upper', ?, 'git_repo', 'upper', 'git@github.com:O/R.GIT', 'worktree', 1, 0)`, p2.ID); err != nil {
		t.Fatal(err)
	}
	// Also add duplicate match on p1 via project_resources to verify dedup.
	if _, err := s.db.ExecContext(ctx, `INSERT INTO project_resources (id, project_id, kind, name, repo_url, execution_mode, is_primary, position) VALUES ('res-dup', ?, 'git_repo', 'dup', 'https://github.com/o/r/', 'worktree', 1, 0)`, p1.ID); err != nil {
		t.Fatal(err)
	}

	got, err := s.ProjectsForRepo(ctx, team.ID, "o/r")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("ProjectsForRepo(o/r) = %v, want 2 deduplicated projects (%s, %s)", got, p1.ID, p2.ID)
	}
	// Also verify query with trailing slash / .GIT suffix matches.
	got2, err := s.ProjectsForRepo(ctx, team.ID, "https://github.com/O/R.GIT/")
	if err != nil {
		t.Fatal(err)
	}
	if len(got2) != 2 {
		t.Fatalf("ProjectsForRepo(URL variant) = %v, want 2", got2)
	}
}

func TestInPlaceSparsePathsRejectedAndEngineTxRepoFailClosed(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	user, team, err := s.RegisterUser(ctx, "sec@example.com", "Sec", "hash", "Acme")
	if err != nil {
		t.Fatal(err)
	}
	proj, err := s.CreateProject(ctx, team.ID, ProjectInput{Key: "SEC", Name: "Sec", CreatedBy: user.ID})
	if err != nil {
		t.Fatal(err)
	}
	// F12: creating in_place with sparsePaths fails.
	if _, err := s.CreateProjectResource(ctx, proj.ID, ProjectResourceInput{
		Kind:          models.ResourceKindLocalDirectory,
		Name:          "bad-inplace",
		UserID:        user.ID,
		DaemonID:      "d1",
		LocalPath:     "/tmp/sec-repo",
		SparsePaths:   []string{"src"},
		ExecutionMode: models.ExecutionModeInPlace,
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for in_place + sparsePaths on create, got %v", err)
	}
	// Create worktree with sparsePaths, then PATCH executionMode -> in_place must fail on merged state.
	res, err := s.CreateProjectResource(ctx, proj.ID, ProjectResourceInput{
		Kind:          models.ResourceKindLocalDirectory,
		Name:          "wt",
		UserID:        user.ID,
		DaemonID:      "d1",
		LocalPath:     "/tmp/sec-repo",
		SparsePaths:   []string{"src"},
		ExecutionMode: models.ExecutionModeWorktree,
	})
	if err != nil {
		t.Fatal(err)
	}
	inPlace := models.ExecutionModeInPlace
	if _, err := s.UpdateProjectResource(ctx, proj.ID, res.ID, ProjectResourcePatch{
		ExecutionMode: &inPlace,
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid when switching worktree+sparsePaths to in_place, got %v", err)
	}
	// Switching to in_place while simultaneously clearing sparsePaths succeeds.
	empty := []string{}
	if _, err := s.UpdateProjectResource(ctx, proj.ID, res.ID, ProjectResourcePatch{
		ExecutionMode: &inPlace,
		SparsePaths:   &empty,
	}); err != nil {
		t.Fatalf("clearing sparsePaths while switching to in_place failed: %v", err)
	}

	// Coverage note: engineTx.Repo with empty userID fails closed (nil, nil).
	if err := s.EngineTx(ctx, func(tx engine.Tx) error {
		got, err := tx.Repo(ctx, proj.ID, "", "d1")
		if err != nil {
			return err
		}
		if got != nil {
			t.Fatalf("engineTx.Repo with empty userID returned %+v, want nil (fail closed)", got)
		}
		gotOwned, err := tx.Repo(ctx, proj.ID, user.ID, "d1")
		if err != nil {
			return err
		}
		if gotOwned == nil || gotOwned.Root != "/tmp/sec-repo" {
			t.Fatalf("engineTx.Repo with owner userID returned %+v", gotOwned)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
