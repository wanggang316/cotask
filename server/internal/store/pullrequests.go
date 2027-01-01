package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
)

const prSelect = `SELECT id, task_id, repo, number, url, title, state, draft, head_ref, base_ref, head_sha, additions, deletions, live, created_at, updated_at FROM pull_requests`

func scanPR(scan func(...any) error) (*models.PullRequest, error) {
	var pr models.PullRequest
	var created, updated string
	if err := scan(&pr.ID, &pr.TaskID, &pr.Repo, &pr.Number, &pr.URL, &pr.Title, &pr.State, &pr.Draft,
		&pr.HeadRef, &pr.BaseRef, &pr.HeadSHA, &pr.Additions, &pr.Deletions, &pr.Live, &created, &updated); err != nil {
		return nil, err
	}
	pr.CreatedAt, pr.UpdatedAt = parseTime(created), parseTime(updated)
	pr.FailedChecks = []string{}
	return &pr, nil
}

// PullRequestInput is what a webhook event or a link says about a pull
// request. An empty field of an update keeps the stored value.
type PullRequestInput struct {
	Repo      string
	Number    int
	URL       string
	Title     string
	State     string
	Draft     *bool
	HeadRef   string
	BaseRef   string
	HeadSHA   string
	Additions *int
	Deletions *int
	Live      bool
}

// UpsertPullRequestTx stores or updates a pull request inside an existing
// write transaction and returns the updated row (including its checks), prior
// state, and whether the row was newly inserted.
func UpsertPullRequestTx(ctx context.Context, tx *sql.Tx, taskID string, in PullRequestInput) (pr *models.PullRequest, before string, created bool, err error) {
	cur, err := scanPR(tx.QueryRowContext(ctx, prSelect+` WHERE repo = ? COLLATE NOCASE AND number = ?`, in.Repo, in.Number).Scan)
	now := nowStr()
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if taskID == "" {
			return nil, "", false, ErrNotFound
		}
		state := in.State
		if state == "" {
			state = "open"
		}
		id := newID()
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO pull_requests (id, task_id, repo, number, url, title, state, draft, head_ref, base_ref, head_sha, additions, deletions, live, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, taskID, in.Repo, in.Number, in.URL, in.Title, state, in.Draft != nil && *in.Draft,
			in.HeadRef, in.BaseRef, in.HeadSHA, intOr(in.Additions, 0), intOr(in.Deletions, 0), in.Live, now, now); err != nil {
			return nil, "", false, err
		}
		created = true
		cur = &models.PullRequest{ID: id}
	case err != nil:
		return nil, "", false, err
	default:
		if taskID != "" && cur.TaskID != taskID {
			var same int
			if err := tx.QueryRowContext(ctx,
				`SELECT COUNT(*) FROM tasks a JOIN tasks b ON a.team_id = b.team_id WHERE a.id = ? AND b.id = ?`,
				cur.TaskID, taskID).Scan(&same); err != nil {
				return nil, "", false, err
			}
			if same == 0 {
				return nil, "", false, fmt.Errorf("%w: a task of another team has the pull request", ErrConflict)
			}
		}
		before = cur.State
		keep := func(dst *string, src string) {
			if src != "" {
				*dst = src
			}
		}
		keep(&cur.URL, in.URL)
		keep(&cur.Title, in.Title)
		keep(&cur.State, in.State)
		keep(&cur.HeadRef, in.HeadRef)
		keep(&cur.BaseRef, in.BaseRef)
		keep(&cur.HeadSHA, in.HeadSHA)
		if in.Draft != nil {
			cur.Draft = *in.Draft
		}
		cur.Additions, cur.Deletions = intOr(in.Additions, cur.Additions), intOr(in.Deletions, cur.Deletions)
		if _, err := tx.ExecContext(ctx,
			`UPDATE pull_requests SET url = ?, title = ?, state = ?, draft = ?, head_ref = ?, base_ref = ?, head_sha = ?,
			        additions = ?, deletions = ?, live = live OR ?, updated_at = ? WHERE id = ?`,
			cur.URL, cur.Title, cur.State, cur.Draft, cur.HeadRef, cur.BaseRef, cur.HeadSHA,
			cur.Additions, cur.Deletions, in.Live, now, cur.ID); err != nil {
			return nil, "", false, err
		}
	}
	pr, err = GetPullRequestTx(ctx, tx, cur.ID)
	return pr, before, created, err
}

// UpsertPullRequest stores a pull request. taskID links a new pull request;
// a stored one keeps its task. created is true for a new row, and before is
// the state the pull request had. A pull request that a task of another team
// than the team of taskID has is ErrConflict; without a taskID, every stored
// pull request is updated.
func (s *Store) UpsertPullRequest(ctx context.Context, taskID string, in PullRequestInput) (pr *models.PullRequest, before string, created bool, err error) {
	tx, err := s.beginTaskWrite(ctx)
	if err != nil {
		return nil, "", false, err
	}
	defer tx.Rollback()
	pr, before, created, err = UpsertPullRequestTx(ctx, tx, taskID, in)
	if err != nil {
		return nil, "", false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, "", false, err
	}
	return pr, before, created, nil
}

func intOr(p *int, fallback int) int {
	if p == nil {
		return fallback
	}
	return *p
}

// PullRequestTeamTx returns the team of the task of a stored pull request
// inside tx, or "" when no task owns the pull request.
func PullRequestTeamTx(ctx context.Context, tx *sql.Tx, repo string, number int) (string, error) {
	var team string
	err := tx.QueryRowContext(ctx,
		`SELECT t.team_id FROM pull_requests pr JOIN tasks t ON t.id = pr.task_id
		  WHERE pr.repo = ? COLLATE NOCASE AND pr.number = ?`, repo, number).Scan(&team)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return team, err
}

// PullRequestTeam returns the team of the task of a stored pull request, or
// "" when no task has the pull request.
func (s *Store) PullRequestTeam(ctx context.Context, repo string, number int) (string, error) {
	var team string
	err := s.db.QueryRowContext(ctx,
		`SELECT t.team_id FROM pull_requests pr JOIN tasks t ON t.id = pr.task_id
		  WHERE pr.repo = ? COLLATE NOCASE AND pr.number = ?`, repo, number).Scan(&team)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return team, err
}

// GetPullRequestTx loads a pull request and its check aggregate inside tx.
func GetPullRequestTx(ctx context.Context, tx *sql.Tx, id string) (*models.PullRequest, error) {
	pr, err := scanPR(tx.QueryRowContext(ctx, prSelect+` WHERE id = ?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return pr, attachChecksOn(ctx, tx, []*models.PullRequest{pr})
}

func (s *Store) GetPullRequest(ctx context.Context, id string) (*models.PullRequest, error) {
	pr, err := scanPR(s.db.QueryRowContext(ctx, prSelect+` WHERE id = ?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return pr, attachChecksOn(ctx, s.db, []*models.PullRequest{pr})
}

// ListPullRequests returns the pull requests of a task, newest first.
func (s *Store) ListPullRequests(ctx context.Context, taskID string) ([]models.PullRequest, error) {
	byTask, err := s.pullRequestsOf(ctx, []string{taskID})
	if err != nil {
		return nil, err
	}
	if list := byTask[taskID]; list != nil {
		return list, nil
	}
	return []models.PullRequest{}, nil
}

// pullRequestsOf returns the pull requests of the tasks, by task id.
func (s *Store) pullRequestsOf(ctx context.Context, taskIDs []string) (map[string][]models.PullRequest, error) {
	out := map[string][]models.PullRequest{}
	if len(taskIDs) == 0 {
		return out, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(taskIDs)), ",")
	args := make([]any, len(taskIDs))
	for i, id := range taskIDs {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, prSelect+` WHERE task_id IN (`+ph+`) ORDER BY created_at DESC, id DESC`, args...)
	if err != nil {
		return nil, err
	}
	var all []*models.PullRequest
	for rows.Next() {
		pr, err := scanPR(rows.Scan)
		if err != nil {
			rows.Close()
			return nil, err
		}
		all = append(all, pr)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.attachChecks(ctx, all); err != nil {
		return nil, err
	}
	for _, pr := range all {
		out[pr.TaskID] = append(out[pr.TaskID], *pr)
	}
	return out, nil
}

// attachChecks sets the result of the checks of the head commit of each
// pull request: failure when a check failed, pending when one still runs,
// success when all passed, "" when there is no check.
func (s *Store) attachChecks(ctx context.Context, prs []*models.PullRequest) error {
	return attachChecksOn(ctx, s.db, prs)
}

func attachChecksOn(ctx context.Context, q dbtx, prs []*models.PullRequest) error {
	for _, pr := range prs {
		if pr.HeadSHA == "" {
			continue
		}
		rows, err := q.QueryContext(ctx,
			`SELECT name, status FROM pull_request_checks WHERE pull_request_id = ? AND sha = ? ORDER BY name`, pr.ID, pr.HeadSHA)
		if err != nil {
			return err
		}
		pending, total := false, 0
		for rows.Next() {
			var name, status string
			if err := rows.Scan(&name, &status); err != nil {
				rows.Close()
				return err
			}
			total++
			switch status {
			case "failure":
				pr.FailedChecks = append(pr.FailedChecks, name)
			case "pending":
				pending = true
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		switch {
		case len(pr.FailedChecks) > 0:
			pr.Checks = "failure"
		case pending:
			pr.Checks = "pending"
		case total > 0:
			pr.Checks = "success"
		}
	}
	return nil
}

// SetCheckTx records one check status for every matching team pull request
// inside tx and returns the before/after aggregate transitions.
func SetCheckTx(ctx context.Context, tx *sql.Tx, teamID, repo, sha, name, status string) (changed []CheckChange, err error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT pr.id FROM pull_requests pr JOIN tasks t ON t.id = pr.task_id
		  WHERE pr.repo = ? COLLATE NOCASE AND pr.head_sha = ? AND t.team_id = ?`, repo, sha, teamID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, id := range ids {
		old, err := GetPullRequestTx(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO pull_request_checks (pull_request_id, sha, name, status) VALUES (?, ?, ?, ?)
			 ON CONFLICT(pull_request_id, sha, name) DO UPDATE SET status = excluded.status`, id, sha, name, status); err != nil {
			return nil, err
		}
		pr, err := GetPullRequestTx(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		changed = append(changed, CheckChange{PR: pr, Before: old.Checks})
	}
	return changed, nil
}

// SetCheck records the status of one check of a commit, for every pull
// request of the team whose head is that commit. It returns those pull
// requests with the result of their checks before and after.
func (s *Store) SetCheck(ctx context.Context, teamID, repo, sha, name, status string) (changed []CheckChange, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	changed, err = SetCheckTx(ctx, tx, teamID, repo, sha, name, status)
	if err != nil {
		return nil, err
	}
	return changed, tx.Commit()
}

// CheckChange is a pull request after a check changed, with the result of
// its checks before.
type CheckChange struct {
	PR     *models.PullRequest
	Before string
}

func (s *Store) DeletePullRequest(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM pull_requests WHERE id = ?`, id)
	return err
}

// identifierPattern finds task identifiers such as ENG-12 in a text.
var identifierPattern = regexp.MustCompile(`\b[A-Za-z][A-Za-z0-9]*-[0-9]+\b`)

// workspaceBranch is the prefix of the branch of a task's workspace.
const workspaceBranch = "cotask/"

// TaskForPullRequest finds the task of the team that a pull request belongs
// to: the task whose workspace branch is the head branch, else the first
// task that the branch, the title or the body names.
func (s *Store) TaskForPullRequest(ctx context.Context, teamID, headRef, title, body string) (*models.Task, error) {
	if id, ok := strings.CutPrefix(headRef, workspaceBranch); ok {
		if t, err := s.GetTaskByIdentifier(ctx, teamID, id); err == nil {
			return t, nil
		} else if !errors.Is(err, ErrNotFound) {
			return nil, err
		}
	}
	for _, text := range []string{headRef, title, body} {
		for _, id := range identifierPattern.FindAllString(text, 20) {
			t, err := s.GetTaskByIdentifier(ctx, teamID, id)
			if err == nil {
				return t, nil
			}
			if !errors.Is(err, ErrNotFound) {
				return nil, err
			}
		}
	}
	return nil, ErrNotFound
}

// attachPullRequests sets the pull requests of each task.
func (s *Store) attachPullRequests(ctx context.Context, tasks []*models.Task) error {
	ids := make([]string, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
		t.PullRequests = []models.PullRequest{}
	}
	byTask, err := s.pullRequestsOf(ctx, ids)
	if err != nil {
		return err
	}
	for _, t := range tasks {
		if list := byTask[t.ID]; list != nil {
			t.PullRequests = list
		}
	}
	return nil
}

// FirstStateOf returns the id of the first state of a category in a project.
func (s *Store) FirstStateOf(ctx context.Context, projectID string, category models.TaskStatus) (string, error) {
	st, err := firstStateOf(ctx, s.db, projectID, category)
	if err != nil {
		return "", err
	}
	return st.id, nil
}

// HasActiveTurn reports whether an agent works on the task now.
// TaskIDForPullRequestTx finds the task ID in teamID referenced by a pull
// request's branch, title, or body inside tx.
func TaskIDForPullRequestTx(ctx context.Context, tx *sql.Tx, teamID, headRef, title, body string) (string, error) {
	lookup := func(identifier string) (string, error) {
		var id string
		err := tx.QueryRowContext(ctx,
			`SELECT id FROM tasks WHERE team_id = ? AND identifier = ? COLLATE NOCASE`,
			teamID, identifier).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrNotFound
		}
		return id, err
	}
	if id, ok := strings.CutPrefix(headRef, workspaceBranch); ok {
		if taskID, err := lookup(id); err == nil {
			return taskID, nil
		} else if !errors.Is(err, ErrNotFound) {
			return "", err
		}
	}
	for _, text := range []string{headRef, title, body} {
		for _, id := range identifierPattern.FindAllString(text, 20) {
			taskID, err := lookup(id)
			if err == nil {
				return taskID, nil
			}
			if !errors.Is(err, ErrNotFound) {
				return "", err
			}
		}
	}
	return "", ErrNotFound
}

// TaskProjectIDTx returns the project ID of taskID inside tx, or "" when unset.
func TaskProjectIDTx(ctx context.Context, tx *sql.Tx, taskID string) (string, error) {
	var pid sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT project_id FROM tasks WHERE id = ?`, taskID).Scan(&pid)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(pid.String), nil
}

// FinishMergedTaskTx moves a merged pull request's task to done inside tx when
// the effective PR merge policy is "done", no handler turn is active, and no
// other PR is open. Supports both project tasks and project-less tasks.
func FinishMergedTaskTx(ctx context.Context, tx *sql.Tx, pr *models.PullRequest) (parentID string, moved bool, err error) {
	var statusStr, curStateName, projPolicy string
	var projectID sql.NullString
	var closeOnMerge sql.NullInt64
	err = tx.QueryRowContext(ctx,
		`SELECT t.status, t.project_id, COALESCE(ps.name, t.status), t.close_on_merge, COALESCE(p.pr_merge_policy, 'done')
		   FROM tasks t
		   LEFT JOIN project_states ps ON ps.id = t.state_id
		   LEFT JOIN projects p ON p.id = t.project_id
		  WHERE t.id = ?`, pr.TaskID).Scan(&statusStr, &projectID, &curStateName, &closeOnMerge, &projPolicy)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if models.TaskStatus(statusStr).Terminal() {
		return "", false, nil
	}
	hasProject := projectID.Valid && projectID.String != ""
	if models.EffectivePRMergePolicy(projPolicy, hasProject, boolPtr(closeOnMerge)) != models.PRMergePolicyDone {
		return "", false, nil
	}
	var activeTurns int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM agent_tasks WHERE room_task_id = ? AND kind = 'turn' AND role != 'owner'
		    AND status IN ('queued', 'dispatched', 'running')`, pr.TaskID).Scan(&activeTurns); err != nil {
		return "", false, err
	}
	if activeTurns > 0 {
		return "", false, nil
	}
	var otherOpen int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pull_requests WHERE task_id = ? AND id != ? AND state = 'open'`,
		pr.TaskID, pr.ID).Scan(&otherOpen); err != nil {
		return "", false, err
	}
	if otherOpen > 0 {
		return "", false, nil
	}
	now := nowStr()
	var nextStateName string
	if hasProject {
		doneRef, err := firstStateOf(ctx, tx, projectID.String, models.StatusDone)
		if errors.Is(err, ErrNotFound) {
			return "", false, nil
		}
		if err != nil {
			return "", false, err
		}
		if err := tx.QueryRowContext(ctx, `SELECT name FROM project_states WHERE id = ?`, doneRef.id).Scan(&nextStateName); err != nil {
			return "", false, err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE tasks
			    SET state_id = ?, status = ?, version = version + 1,
			        waiting_note = '', waiting_since = NULL, waiting_checked_at = NULL,
			        completed_at = COALESCE(completed_at, ?), updated_at = ?
			  WHERE id = ?`,
			doneRef.id, string(doneRef.category), now, now, pr.TaskID); err != nil {
			return "", false, err
		}
	} else {
		nextStateName = string(models.StatusDone)
		curStateName = statusStr
		if _, err := tx.ExecContext(ctx,
			`UPDATE tasks
			    SET state_id = NULL, status = 'done', version = version + 1,
			        waiting_note = '', waiting_since = NULL, waiting_checked_at = NULL,
			        completed_at = COALESCE(completed_at, ?), updated_at = ?
			  WHERE id = ?`,
			now, now, pr.TaskID); err != nil {
			return "", false, err
		}
	}
	if err := cancelTerminalTaskWaitsTx(ctx, tx, pr.TaskID, now); err != nil {
		return "", false, err
	}
	ev := engine.Event{Type: engine.EventStateChanged, Payload: map[string]any{
		"from": curStateName, "to": nextStateName, "by": "github",
		"comment": "The pull request #" + strconv.Itoa(pr.Number) + " is merged.",
	}}
	if err := appendRoomEvent(ctx, tx, pr.TaskID, ev); err != nil {
		return "", false, err
	}
	parentID, err = noteParent(ctx, tx, pr.TaskID)
	if err != nil {
		return "", false, err
	}
	return parentID, true, nil
}

// HasActiveTurn reports whether a non-owner agent turn is active on taskID.
func (s *Store) HasActiveTurn(ctx context.Context, taskID string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM agent_tasks WHERE room_task_id = ? AND kind = 'turn' AND role != 'owner'
		    AND status IN ('queued', 'dispatched', 'running')`, taskID).Scan(&n)
	return n > 0, err
}
