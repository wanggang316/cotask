package store

import (
	"context"
	"errors"
	"testing"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
)

func TestProjectResourcesTwoWaySync(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	u1, team, err := s.RegisterUser(ctx, "alice@example.com", "Alice", "hash", "Acme")
	if err != nil {
		t.Fatal(err)
	}
	u2, _, err := s.RegisterUser(ctx, "bob@example.com", "Bob", "hash", "BobTeam")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddMember(ctx, team.ID, u2.ID, models.RoleMember); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegisterRuntimes(ctx, u1.ID, "dmn-1", "Mac1", []models.RuntimeRegister{{Provider: "opencode", Version: "1"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegisterRuntimes(ctx, u2.ID, "dmn-1", "Mac2", []models.RuntimeRegister{{Provider: "opencode", Version: "1"}}); err != nil {
		t.Fatal(err)
	}

	// Legacy CreateProject with repoUrl creates primary git_repo resource.
	proj, err := s.CreateProject(ctx, team.ID, ProjectInput{
		Key:         "ENG",
		Name:        "Engineering",
		Description: "Core services",
		RepoURL:     "https://github.com/acme/core",
		RepoBranch:  "main",
		CreatedBy:   u1.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.ListProjectResources(ctx, proj.ID, u1.ID, true)
	if err != nil || len(list) != 1 {
		t.Fatalf("expected 1 backfilled git_repo, got %+v %v", list, err)
	}
	if list[0].Kind != models.ResourceKindGitRepo || list[0].RepoURL != "https://github.com/acme/core" || !list[0].IsPrimary {
		t.Fatalf("unexpected git_repo: %+v", list[0])
	}

	// Legacy UpdateProject updates primary git_repo.
	if _, err := s.UpdateProject(ctx, team.ID, proj.ID, map[string]any{
		"repo_url":    "https://github.com/acme/core-v2",
		"repo_branch": "develop",
	}); err != nil {
		t.Fatal(err)
	}
	list, _ = s.ListProjectResources(ctx, proj.ID, u1.ID, true)
	if len(list) != 1 || list[0].RepoURL != "https://github.com/acme/core-v2" || list[0].BaseBranch != "develop" {
		t.Fatalf("legacy UpdateProject did not sync primary git_repo: %+v", list)
	}

	// Adding a second git_repo with isPrimary=true demotes the first and updates projects.repo_url.
	isPrim := true
	pos1 := 1
	sec, err := s.CreateProjectResource(ctx, proj.ID, ProjectResourceInput{
		Kind:        models.ResourceKindGitRepo,
		Name:        "monorepo",
		RepoURL:     "https://github.com/acme/mono",
		BaseBranch:  "trunk",
		SparsePaths: []string{"services/api", "libs/shared"},
		IsPrimary:   &isPrim,
		Position:    &pos1,
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.GetProject(ctx, team.ID, proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.RepoURL != "https://github.com/acme/mono" || p.RepoBranch != "trunk" {
		t.Fatalf("projects legacy fields not synced on new primary git_repo: %q %q", p.RepoURL, p.RepoBranch)
	}

	// Deleting the primary git_repo promotes the remaining git_repo and updates projects.repo_url.
	if err := s.DeleteProjectResource(ctx, proj.ID, sec.ID); err != nil {
		t.Fatal(err)
	}
	p, _ = s.GetProject(ctx, team.ID, proj.ID)
	if p.RepoURL != "https://github.com/acme/core-v2" || p.RepoBranch != "develop" {
		t.Fatalf("projects legacy fields not promoted after deleting primary: %q %q", p.RepoURL, p.RepoBranch)
	}

	// Deleting the last git_repo clears projects.repo_url and projects.repo_branch.
	if err := s.DeleteProjectResource(ctx, proj.ID, list[0].ID); err != nil {
		t.Fatal(err)
	}
	p, _ = s.GetProject(ctx, team.ID, proj.ID)
	if p.RepoURL != "" || p.RepoBranch != "" {
		t.Fatalf("projects legacy fields not cleared after deleting last git_repo: %q %q", p.RepoURL, p.RepoBranch)
	}

	// Legacy SetProjectRepo creates primary local_directory for (project, u1, dmn-1).
	if err := s.SetProjectRepo(ctx, models.ProjectRepo{
		ProjectID: proj.ID, UserID: u1.ID, DaemonID: "dmn-1", Root: "/Users/alice/core", BaseBranch: "main",
	}); err != nil {
		t.Fatal(err)
	}
	u1Res, err := s.ListProjectResources(ctx, proj.ID, u1.ID, true)
	if err != nil || len(u1Res) != 1 || u1Res[0].LocalPath != "/Users/alice/core" || !u1Res[0].IsPrimary {
		t.Fatalf("legacy SetProjectRepo did not sync local_directory: %+v %v", u1Res, err)
	}
	// User 2 must NOT see User 1's local_directory.
	u2Res, err := s.ListProjectResources(ctx, proj.ID, u2.ID, true)
	if err != nil || len(u2Res) != 0 {
		t.Fatalf("u2 should not see u1 local_directory, got %+v %v", u2Res, err)
	}

	// Adding a second local_directory for u1 with isPrimary=true demotes first and syncs project_repos.
	local2, err := s.CreateProjectResource(ctx, proj.ID, ProjectResourceInput{
		Kind:          models.ResourceKindLocalDirectory,
		Name:          "in-place-dir",
		UserID:        u1.ID,
		DaemonID:      "dmn-1",
		LocalPath:     "/Users/alice/inplace",
		BaseBranch:    "dev",
		ExecutionMode: models.ExecutionModeInPlace,
		IsPrimary:     &isPrim,
	})
	if err != nil {
		t.Fatal(err)
	}
	repos, err := s.ListProjectRepos(ctx, proj.ID)
	if err != nil || len(repos) != 1 || repos[0].Root != "/Users/alice/inplace" || repos[0].BaseBranch != "dev" {
		t.Fatalf("project_repos not synced to new primary local_directory: %+v %v", repos, err)
	}

	// Engine Repo() selects primary local_directory with executionMode=in_place.
	var gotRepo *engine.Repo
	if err := s.EngineTx(ctx, func(tx engine.Tx) error {
		var e error
		gotRepo, e = tx.Repo(ctx, proj.ID, u1.ID, "dmn-1")
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if gotRepo == nil || gotRepo.Root != "/Users/alice/inplace" || gotRepo.ExecutionMode != models.ExecutionModeInPlace {
		t.Fatalf("EngineTx.Repo = %+v, want in_place /Users/alice/inplace", gotRepo)
	}

	// Deleting primary local_directory promotes the earlier local_directory and updates project_repos.
	if err := s.DeleteProjectResource(ctx, proj.ID, local2.ID); err != nil {
		t.Fatal(err)
	}
	repos, _ = s.ListProjectRepos(ctx, proj.ID)
	if len(repos) != 1 || repos[0].Root != "/Users/alice/core" {
		t.Fatalf("project_repos not promoted after deleting primary local_directory: %+v", repos)
	}

	// Deleting wrong project returns ErrNotFound.
	if err := s.DeleteProjectResource(ctx, "other-project", u1Res[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-project delete err = %v, want ErrNotFound", err)
	}

	// Deleting last local_directory deletes project_repos row.
	if err := s.DeleteProjectResource(ctx, proj.ID, u1Res[0].ID); err != nil {
		t.Fatal(err)
	}
	repos, _ = s.ListProjectRepos(ctx, proj.ID)
	if len(repos) != 0 {
		t.Fatalf("project_repos should be empty after deleting last local_directory, got %+v", repos)
	}
}
