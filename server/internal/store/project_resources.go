package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
)

// ProjectResourceInput carries validated fields to create a project resource.
type ProjectResourceInput struct {
	Kind          string
	Name          string
	RepoURL       string
	BaseBranch    string
	SparsePaths   []string
	UserID        string
	DaemonID      string
	LocalPath     string
	ExecutionMode string
	IsPrimary     *bool
	Position      *int
}

// ProjectResourcePatch carries optional updates for an existing resource.
type ProjectResourcePatch struct {
	Name          *string
	RepoURL       *string
	BaseBranch    *string
	SparsePaths   *[]string
	DaemonID      *string
	LocalPath     *string
	ExecutionMode *string
	IsPrimary     *bool
	Position      *int
}

const projectResourceSelect = `SELECT id, project_id, kind, name, repo_url, base_branch, sparse_paths,
       user_id, daemon_id, local_path, execution_mode, is_primary, position, created_at, updated_at
  FROM project_resources`

func scanProjectResource(scan func(...any) error) (*models.ProjectResource, error) {
	var r models.ProjectResource
	var sparseJSON, created, updated string
	var userID, daemonID sql.NullString
	var isPrimary int
	if err := scan(
		&r.ID, &r.ProjectID, &r.Kind, &r.Name, &r.RepoURL, &r.BaseBranch, &sparseJSON,
		&userID, &daemonID, &r.LocalPath, &r.ExecutionMode, &isPrimary, &r.Position, &created, &updated,
	); err != nil {
		return nil, err
	}
	r.UserID = strPtr(userID)
	r.DaemonID = strPtr(daemonID)
	r.IsPrimary = isPrimary != 0
	r.SparsePaths = decodeSparsePaths(sparseJSON)
	r.CreatedAt = parseTime(created)
	r.UpdatedAt = parseTime(updated)
	return &r, nil
}

func decodeSparsePaths(raw string) []string {
	var out []string
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	if out == nil {
		return []string{}
	}
	return out
}

func encodeSparsePaths(paths []string) string {
	if len(paths) == 0 {
		return "[]"
	}
	b, err := json.Marshal(paths)
	if err != nil {
		return "[]"
	}
	return string(b)
}

// UserOwnsDaemon reports whether daemonID is registered to userID via runtimes
// or an active machine token.
func (s *Store) UserOwnsDaemon(ctx context.Context, userID, daemonID string) (bool, error) {
	userID = strings.TrimSpace(userID)
	daemonID = strings.TrimSpace(daemonID)
	if userID == "" || daemonID == "" {
		return false, nil
	}
	var ok bool
	err := s.db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM runtimes WHERE user_id = ? AND daemon_id = ?)
		    OR EXISTS (SELECT 1 FROM machine_tokens WHERE user_id = ? AND daemon_id = ? AND revoked_at IS NULL)`,
		userID, daemonID, userID, daemonID).Scan(&ok)
	return ok, err
}

// ListProjectResources returns all git_repo resources of projectID, plus
// local_directory resources belonging to callerUserID when includeLocal is true.
func (s *Store) ListProjectResources(ctx context.Context, projectID, callerUserID string, includeLocal bool) ([]models.ProjectResource, error) {
	var rows *sql.Rows
	var err error
	if includeLocal && strings.TrimSpace(callerUserID) != "" {
		rows, err = s.db.QueryContext(ctx,
			projectResourceSelect+`
			 WHERE project_id = ?
			   AND (kind = 'git_repo' OR (kind = 'local_directory' AND user_id = ?))
			 ORDER BY position ASC, id ASC`,
			projectID, callerUserID)
	} else {
		rows, err = s.db.QueryContext(ctx,
			projectResourceSelect+`
			 WHERE project_id = ? AND kind = 'git_repo'
			 ORDER BY position ASC, id ASC`,
			projectID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.ProjectResource{}
	for rows.Next() {
		r, err := scanProjectResource(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// GetProjectResource fetches a single resource scoped strictly to projectID.
func (s *Store) GetProjectResource(ctx context.Context, projectID, resourceID string) (*models.ProjectResource, error) {
	return getProjectResourceTx(ctx, s.db, projectID, resourceID)
}

func getProjectResourceTx(ctx context.Context, q dbtx, projectID, resourceID string) (*models.ProjectResource, error) {
	r, err := scanProjectResource(q.QueryRowContext(ctx,
		projectResourceSelect+` WHERE id = ? AND project_id = ?`, resourceID, projectID).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return r, err
}

func (s *Store) CreateProjectResource(ctx context.Context, projectID string, in ProjectResourceInput) (*models.ProjectResource, error) {
	if !models.ValidResourceKind(in.Kind) {
		return nil, fmt.Errorf("%w: kind must be git_repo or local_directory", ErrInvalid)
	}
	name, err := models.ValidateResourceName(in.Name)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	sparse, err := models.NormalizeSparsePaths(in.SparsePaths)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	mode := strings.TrimSpace(in.ExecutionMode)
	if mode == "" {
		mode = models.ExecutionModeWorktree
	}
	if !models.ValidExecutionMode(mode) {
		return nil, fmt.Errorf("%w: executionMode must be worktree or in_place", ErrInvalid)
	}
	if err := models.ValidateResourceExecutionModeSparsePaths(mode, sparse); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	baseBranch := strings.TrimSpace(in.BaseBranch)

	var repoURL, localPath string
	var userIDArg, daemonIDArg any
	switch in.Kind {
	case models.ResourceKindGitRepo:
		if mode == models.ExecutionModeInPlace {
			return nil, fmt.Errorf("%w: git_repo resources only support worktree executionMode", ErrInvalid)
		}
		if strings.TrimSpace(in.LocalPath) != "" {
			return nil, fmt.Errorf("%w: git_repo resources must not set localPath", ErrInvalid)
		}
		u, err := models.NormalizeRepoURL(in.RepoURL)
		if err != nil || u == "" {
			if err == nil {
				err = errors.New("repoUrl is required for git_repo resources")
			}
			return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		repoURL = u
	case models.ResourceKindLocalDirectory:
		if strings.TrimSpace(in.RepoURL) != "" {
			return nil, fmt.Errorf("%w: local_directory resources must not set repoUrl", ErrInvalid)
		}
		uid := strings.TrimSpace(in.UserID)
		did := strings.TrimSpace(in.DaemonID)
		if uid == "" || did == "" {
			return nil, fmt.Errorf("%w: daemonId is required for local_directory resources", ErrInvalid)
		}
		lp, err := models.ValidateLocalPath(in.LocalPath)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		localPath = lp
		userIDArg = uid
		daemonIDArg = did
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	pos := 0
	if in.Position != nil {
		pos = *in.Position
	} else {
		var maxPos sql.NullInt64
		_ = tx.QueryRowContext(ctx, `SELECT MAX(position) FROM project_resources WHERE project_id = ?`, projectID).Scan(&maxPos)
		if maxPos.Valid {
			pos = int(maxPos.Int64) + 1
		}
	}

	isPrimary := false
	if in.IsPrimary != nil {
		isPrimary = *in.IsPrimary
	} else {
		hasPrim, err := hasPrimaryResourceTx(ctx, tx, projectID, in.Kind, strings.TrimSpace(in.UserID), strings.TrimSpace(in.DaemonID))
		if err != nil {
			return nil, err
		}
		isPrimary = !hasPrim
	}

	now := nowStr()
	if isPrimary {
		if err := demotePrimaryResourceTx(ctx, tx, projectID, in.Kind, strings.TrimSpace(in.UserID), strings.TrimSpace(in.DaemonID), "", now); err != nil {
			return nil, err
		}
	}

	id := newID()
	primInt := 0
	if isPrimary {
		primInt = 1
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO project_resources (
			id, project_id, kind, name, repo_url, base_branch, sparse_paths,
			user_id, daemon_id, local_path, execution_mode, is_primary, position, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, projectID, in.Kind, name, repoURL, baseBranch, encodeSparsePaths(sparse),
		userIDArg, daemonIDArg, localPath, mode, primInt, pos, now, now); err != nil {
		return nil, err
	}

	if in.Kind == models.ResourceKindGitRepo {
		if err := syncLegacyGitRepoTx(ctx, tx, projectID, false, now); err != nil {
			return nil, err
		}
	} else {
		if err := syncLegacyLocalRepoTx(ctx, tx, projectID, strings.TrimSpace(in.UserID), strings.TrimSpace(in.DaemonID), false, now); err != nil {
			return nil, err
		}
	}

	out, err := getProjectResourceTx(ctx, tx, projectID, id)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) UpdateProjectResource(ctx context.Context, projectID, resourceID string, in ProjectResourcePatch) (*models.ProjectResource, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	cur, err := getProjectResourceTx(ctx, tx, projectID, resourceID)
	if err != nil {
		return nil, err
	}

	oldDaemon := ""
	if cur.DaemonID != nil {
		oldDaemon = *cur.DaemonID
	}
	userID := ""
	if cur.UserID != nil {
		userID = *cur.UserID
	}
	wasPrimary := cur.IsPrimary

	name := cur.Name
	if in.Name != nil {
		name, err = models.ValidateResourceName(*in.Name)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
	}
	baseBranch := cur.BaseBranch
	if in.BaseBranch != nil {
		baseBranch = strings.TrimSpace(*in.BaseBranch)
	}
	sparse := cur.SparsePaths
	if in.SparsePaths != nil {
		sparse, err = models.NormalizeSparsePaths(*in.SparsePaths)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
	}
	mode := cur.ExecutionMode
	if in.ExecutionMode != nil {
		mode = strings.TrimSpace(*in.ExecutionMode)
		if !models.ValidExecutionMode(mode) {
			return nil, fmt.Errorf("%w: executionMode must be worktree or in_place", ErrInvalid)
		}
	}
	pos := cur.Position
	if in.Position != nil {
		pos = *in.Position
	}
	isPrimary := cur.IsPrimary
	if in.IsPrimary != nil {
		isPrimary = *in.IsPrimary
	}

	repoURL := cur.RepoURL
	localPath := cur.LocalPath
	daemonID := oldDaemon

	switch cur.Kind {
	case models.ResourceKindGitRepo:
		if mode == models.ExecutionModeInPlace {
			return nil, fmt.Errorf("%w: git_repo resources only support worktree executionMode", ErrInvalid)
		}
		if in.LocalPath != nil && strings.TrimSpace(*in.LocalPath) != "" {
			return nil, fmt.Errorf("%w: git_repo resources must not set localPath", ErrInvalid)
		}
		if in.DaemonID != nil && strings.TrimSpace(*in.DaemonID) != "" {
			return nil, fmt.Errorf("%w: git_repo resources must not set daemonId", ErrInvalid)
		}
		if in.RepoURL != nil {
			u, err := models.NormalizeRepoURL(*in.RepoURL)
			if err != nil || u == "" {
				if err == nil {
					err = errors.New("repoUrl is required for git_repo resources")
				}
				return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
			}
			repoURL = u
		}
	case models.ResourceKindLocalDirectory:
		if in.RepoURL != nil && strings.TrimSpace(*in.RepoURL) != "" {
			return nil, fmt.Errorf("%w: local_directory resources must not set repoUrl", ErrInvalid)
		}
		if in.DaemonID != nil {
			did := strings.TrimSpace(*in.DaemonID)
			if did == "" {
				return nil, fmt.Errorf("%w: daemonId is required for local_directory resources", ErrInvalid)
			}
			daemonID = did
		}
		if in.LocalPath != nil {
			lp, err := models.ValidateLocalPath(*in.LocalPath)
			if err != nil {
				return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
			}
			localPath = lp
		}
	}

	if err := models.ValidateResourceExecutionModeSparsePaths(mode, sparse); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}

	now := nowStr()
	if isPrimary {
		if err := demotePrimaryResourceTx(ctx, tx, projectID, cur.Kind, userID, daemonID, resourceID, now); err != nil {
			return nil, err
		}
	}

	primInt := 0
	if isPrimary {
		primInt = 1
	}
	var daemonArg any
	if cur.Kind == models.ResourceKindLocalDirectory {
		daemonArg = daemonID
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE project_resources
		   SET name = ?, repo_url = ?, base_branch = ?, sparse_paths = ?,
		       daemon_id = ?, local_path = ?, execution_mode = ?, is_primary = ?, position = ?, updated_at = ?
		 WHERE id = ? AND project_id = ?`,
		name, repoURL, baseBranch, encodeSparsePaths(sparse),
		daemonArg, localPath, mode, primInt, pos, now, resourceID, projectID); err != nil {
		return nil, err
	}

	if cur.Kind == models.ResourceKindGitRepo {
		if err := syncLegacyGitRepoTx(ctx, tx, projectID, false, now); err != nil {
			return nil, err
		}
	} else {
		if oldDaemon != daemonID {
			if err := syncLegacyLocalRepoTx(ctx, tx, projectID, userID, oldDaemon, wasPrimary, now); err != nil {
				return nil, err
			}
		}
		if err := syncLegacyLocalRepoTx(ctx, tx, projectID, userID, daemonID, false, now); err != nil {
			return nil, err
		}
	}

	out, err := getProjectResourceTx(ctx, tx, projectID, resourceID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) DeleteProjectResource(ctx context.Context, projectID, resourceID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	cur, err := getProjectResourceTx(ctx, tx, projectID, resourceID)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM project_resources WHERE id = ? AND project_id = ?`, resourceID, projectID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}

	now := nowStr()
	if cur.Kind == models.ResourceKindGitRepo {
		if err := syncLegacyGitRepoTx(ctx, tx, projectID, cur.IsPrimary, now); err != nil {
			return err
		}
	} else if cur.UserID != nil && cur.DaemonID != nil {
		if err := syncLegacyLocalRepoTx(ctx, tx, projectID, *cur.UserID, *cur.DaemonID, cur.IsPrimary, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func hasPrimaryResourceTx(ctx context.Context, tx *sql.Tx, projectID, kind, userID, daemonID string) (bool, error) {
	var exists bool
	var err error
	if kind == models.ResourceKindGitRepo {
		err = tx.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM project_resources WHERE project_id = ? AND kind = 'git_repo' AND is_primary = 1)`,
			projectID).Scan(&exists)
	} else {
		err = tx.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM project_resources WHERE project_id = ? AND kind = 'local_directory' AND user_id = ? AND daemon_id = ? AND is_primary = 1)`,
			projectID, userID, daemonID).Scan(&exists)
	}
	return exists, err
}

func demotePrimaryResourceTx(ctx context.Context, tx *sql.Tx, projectID, kind, userID, daemonID, exceptID, now string) error {
	if kind == models.ResourceKindGitRepo {
		_, err := tx.ExecContext(ctx,
			`UPDATE project_resources SET is_primary = 0, updated_at = ?
			  WHERE project_id = ? AND kind = 'git_repo' AND is_primary = 1 AND id <> ?`,
			now, projectID, exceptID)
		return err
	}
	_, err := tx.ExecContext(ctx,
		`UPDATE project_resources SET is_primary = 0, updated_at = ?
		  WHERE project_id = ? AND kind = 'local_directory' AND user_id = ? AND daemon_id = ? AND is_primary = 1 AND id <> ?`,
		now, projectID, userID, daemonID, exceptID)
	return err
}

// syncLegacyGitRepoTx mirrors the current primary git_repo resource onto
// projects.repo_url and projects.repo_branch. When promoteIfMissing is true and
// no primary exists, the first ordered git_repo is promoted.
func syncLegacyGitRepoTx(ctx context.Context, tx *sql.Tx, projectID string, promoteIfMissing bool, now string) error {
	var id, repoURL, baseBranch string
	err := tx.QueryRowContext(ctx,
		`SELECT id, repo_url, base_branch FROM project_resources
		  WHERE project_id = ? AND kind = 'git_repo' AND is_primary = 1 LIMIT 1`, projectID).
		Scan(&id, &repoURL, &baseBranch)
	if errors.Is(err, sql.ErrNoRows) && promoteIfMissing {
		err = tx.QueryRowContext(ctx,
			`SELECT id, repo_url, base_branch FROM project_resources
			  WHERE project_id = ? AND kind = 'git_repo'
			  ORDER BY position ASC, id ASC LIMIT 1`, projectID).
			Scan(&id, &repoURL, &baseBranch)
		if err == nil {
			if _, uerr := tx.ExecContext(ctx,
				`UPDATE project_resources SET is_primary = 1, updated_at = ? WHERE id = ?`, now, id); uerr != nil {
				return uerr
			}
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.ExecContext(ctx,
			`UPDATE projects SET repo_url = '', repo_branch = '', updated_at = ? WHERE id = ?`, now, projectID)
		return err
	}
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx,
		`UPDATE projects SET repo_url = ?, repo_branch = ?, updated_at = ? WHERE id = ?`,
		repoURL, baseBranch, now, projectID)
	return err
}

// syncLegacyLocalRepoTx mirrors the current primary local_directory for
// (projectID, userID, daemonID) onto project_repos.
func syncLegacyLocalRepoTx(ctx context.Context, tx *sql.Tx, projectID, userID, daemonID string, promoteIfMissing bool, now string) error {
	var id, localPath, baseBranch string
	err := tx.QueryRowContext(ctx,
		`SELECT id, local_path, base_branch FROM project_resources
		  WHERE project_id = ? AND kind = 'local_directory' AND user_id = ? AND daemon_id = ? AND is_primary = 1 LIMIT 1`,
		projectID, userID, daemonID).
		Scan(&id, &localPath, &baseBranch)
	if errors.Is(err, sql.ErrNoRows) && promoteIfMissing {
		err = tx.QueryRowContext(ctx,
			`SELECT id, local_path, base_branch FROM project_resources
			  WHERE project_id = ? AND kind = 'local_directory' AND user_id = ? AND daemon_id = ?
			  ORDER BY position ASC, id ASC LIMIT 1`,
			projectID, userID, daemonID).
			Scan(&id, &localPath, &baseBranch)
		if err == nil {
			if _, uerr := tx.ExecContext(ctx,
				`UPDATE project_resources SET is_primary = 1, updated_at = ? WHERE id = ?`, now, id); uerr != nil {
				return uerr
			}
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.ExecContext(ctx,
			`DELETE FROM project_repos WHERE project_id = ? AND user_id = ? AND daemon_id = ?`,
			projectID, userID, daemonID)
		return err
	}
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO project_repos (project_id, user_id, daemon_id, root, base_branch) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(project_id, user_id, daemon_id) DO UPDATE SET root = excluded.root, base_branch = excluded.base_branch`,
		projectID, userID, daemonID, localPath, baseBranch)
	return err
}

// syncPrimaryGitFromLegacyTx mirrors legacy projects.repo_url / repo_branch
// mutations onto the primary git_repo row in project_resources.
func syncPrimaryGitFromLegacyTx(ctx context.Context, tx *sql.Tx, projectID, repoURL, repoBranch, now string) error {
	repoURL = strings.TrimSpace(repoURL)
	repoBranch = strings.TrimSpace(repoBranch)
	if repoURL == "" {
		_, err := tx.ExecContext(ctx,
			`DELETE FROM project_resources WHERE project_id = ? AND kind = 'git_repo' AND is_primary = 1`, projectID)
		return err
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE project_resources SET repo_url = ?, base_branch = ?, updated_at = ?
		  WHERE project_id = ? AND kind = 'git_repo' AND is_primary = 1`,
		repoURL, repoBranch, now, projectID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO project_resources (
			id, project_id, kind, name, repo_url, base_branch, sparse_paths,
			user_id, daemon_id, local_path, execution_mode, is_primary, position, created_at, updated_at
		) VALUES (?, ?, 'git_repo', 'primary', ?, ?, '[]', NULL, NULL, '', 'worktree', 1, 0, ?, ?)`,
		newID(), projectID, repoURL, repoBranch, now, now)
	return err
}

// syncPrimaryLocalFromLegacyTx mirrors legacy project_repos mutations onto the
// primary local_directory row in project_resources for (projectID, userID, daemonID).
func syncPrimaryLocalFromLegacyTx(ctx context.Context, tx *sql.Tx, projectID, userID, daemonID, root, baseBranch, now string) error {
	root = strings.TrimSpace(root)
	baseBranch = strings.TrimSpace(baseBranch)
	if root == "" {
		_, err := tx.ExecContext(ctx,
			`DELETE FROM project_resources
			  WHERE project_id = ? AND kind = 'local_directory' AND user_id = ? AND daemon_id = ? AND is_primary = 1`,
			projectID, userID, daemonID)
		return err
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE project_resources SET local_path = ?, base_branch = ?, updated_at = ?
		  WHERE project_id = ? AND kind = 'local_directory' AND user_id = ? AND daemon_id = ? AND is_primary = 1`,
		root, baseBranch, now, projectID, userID, daemonID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO project_resources (
			id, project_id, kind, name, repo_url, base_branch, sparse_paths,
			user_id, daemon_id, local_path, execution_mode, is_primary, position, created_at, updated_at
		) VALUES (?, ?, 'local_directory', 'local', '', ?, '[]', ?, ?, ?, 'worktree', 1, 0, ?, ?)`,
		newID(), projectID, baseBranch, userID, daemonID, root, now, now)
	return err
}

// projectResourceSummariesTx loads prompt-safe metadata for all resources of
// projectID. It never selects local_path or user_id.
func projectResourceSummariesTx(ctx context.Context, q dbtx, projectID string) ([]engine.ProjectResourceSummary, error) {
	if projectID == "" {
		return nil, nil
	}
	rows, err := q.QueryContext(ctx, `
		SELECT id, kind, name, repo_url, base_branch, sparse_paths, execution_mode, is_primary
		  FROM project_resources
		 WHERE project_id = ?
		 ORDER BY position ASC, id ASC`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engine.ProjectResourceSummary
	for rows.Next() {
		var r engine.ProjectResourceSummary
		var sparseJSON string
		var isPrimary int
		if err := rows.Scan(&r.ID, &r.Kind, &r.Name, &r.RepoURL, &r.BaseBranch, &sparseJSON, &r.ExecutionMode, &isPrimary); err != nil {
			return nil, err
		}
		r.SparsePaths = decodeSparsePaths(sparseJSON)
		r.IsPrimary = isPrimary != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

// projectResourcesForDaemonTx returns all git_repo resources plus, when
// includeLocal is true and userID/daemonID are non-empty, local_directory
// resources strictly matching (projectID, userID, daemonID).
func projectResourcesForDaemonTx(ctx context.Context, q dbtx, projectID, userID, daemonID string, includeLocal bool) ([]engine.WorkspaceResource, error) {
	if projectID == "" {
		return nil, nil
	}
	var rows *sql.Rows
	var err error
	if includeLocal && strings.TrimSpace(userID) != "" && strings.TrimSpace(daemonID) != "" {
		rows, err = q.QueryContext(ctx, `
			SELECT id, kind, name, repo_url, base_branch, sparse_paths, local_path, execution_mode, is_primary
			  FROM project_resources
			 WHERE project_id = ?
			   AND (kind = 'git_repo' OR (kind = 'local_directory' AND user_id = ? AND daemon_id = ?))
			 ORDER BY position ASC, id ASC`, projectID, userID, daemonID)
	} else {
		rows, err = q.QueryContext(ctx, `
			SELECT id, kind, name, repo_url, base_branch, sparse_paths, local_path, execution_mode, is_primary
			  FROM project_resources
			 WHERE project_id = ? AND kind = 'git_repo'
			 ORDER BY position ASC, id ASC`, projectID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engine.WorkspaceResource
	for rows.Next() {
		var r engine.WorkspaceResource
		var sparseJSON string
		var isPrimary int
		if err := rows.Scan(&r.ID, &r.Kind, &r.Name, &r.RepoURL, &r.BaseBranch, &sparseJSON, &r.LocalPath, &r.ExecutionMode, &isPrimary); err != nil {
			return nil, err
		}
		r.SparsePaths = decodeSparsePaths(sparseJSON)
		r.IsPrimary = isPrimary != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

func modelWorkspaceResources(in []engine.WorkspaceResource) []models.WorkspaceResource {
	if len(in) == 0 {
		return nil
	}
	out := make([]models.WorkspaceResource, len(in))
	for i, r := range in {
		out[i] = models.WorkspaceResource{
			ID:            r.ID,
			Kind:          r.Kind,
			Name:          r.Name,
			RepoURL:       r.RepoURL,
			BaseBranch:    r.BaseBranch,
			SparsePaths:   r.SparsePaths,
			LocalPath:     r.LocalPath,
			ExecutionMode: r.ExecutionMode,
			IsPrimary:     r.IsPrimary,
		}
	}
	return out
}
