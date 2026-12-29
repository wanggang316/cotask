package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gump/cotask/server/internal/models"
)

// EventWaitInput defines a new event-driven wait or watch-pr loop.
type EventWaitInput struct {
	ProjectID    string
	TaskID       *string
	Kind         string
	EventPattern string
	Filter       map[string]string
	Instruction  string
	DeadlineAt   *time.Time
	MaxAttempts  int
	CreatedRole  string
	CreatedBy    string
}

// EventWaitMatch reports an event wait triggered by an inbound event.
type EventWaitMatch struct {
	Wait   models.EventWait
	Action string // fired | settled | remediate | escalate_budget | escalate_untrusted
}

const eventWaitSelect = `SELECT id, project_id, task_id, kind, event_pattern, filter_json, instruction,
	deadline_at, status, max_attempts, attempt_count, last_event_summary, created_role, created_by, created_at, updated_at
  FROM event_waits`

func scanEventWait(scan func(...any) error) (*models.EventWait, error) {
	var w models.EventWait
	var taskID, filterJSON, deadlineAt, createdBy sql.NullString
	var created, updated string
	if err := scan(&w.ID, &w.ProjectID, &taskID, &w.Kind, &w.EventPattern, &filterJSON, &w.Instruction,
		&deadlineAt, &w.Status, &w.MaxAttempts, &w.AttemptCount, &w.LastEventSummary,
		&w.CreatedRole, &createdBy, &created, &updated); err != nil {
		return nil, err
	}
	w.TaskID = strPtr(taskID)
	w.DeadlineAt = parseTimePtr(deadlineAt)
	w.CreatedBy = strPtr(createdBy)
	w.CreatedAt = parseTime(created)
	w.UpdatedAt = parseTime(updated)
	if filterJSON.Valid && filterJSON.String != "" && filterJSON.String != "{}" {
		_ = json.Unmarshal([]byte(filterJSON.String), &w.Filter)
	}
	return &w, nil
}

// CreateEventWait stores an active one-shot event wait or bounded watch-pr loop.
func (s *Store) CreateEventWait(ctx context.Context, in EventWaitInput) (*models.EventWait, error) {
	in.EventPattern = strings.TrimSpace(in.EventPattern)
	if in.EventPattern == "" {
		return nil, fmt.Errorf("%w: eventPattern is required", ErrInvalid)
	}
	if in.Kind == "" {
		in.Kind = models.WaitKindEvent
	}
	if in.Kind != models.WaitKindEvent && in.Kind != models.WaitKindWatchPR {
		return nil, fmt.Errorf("%w: invalid wait kind", ErrInvalid)
	}
	if in.Kind == models.WaitKindWatchPR {
		if in.MaxAttempts == 0 {
			in.MaxAttempts = 2
		}
		if in.MaxAttempts < 1 || in.MaxAttempts > 2 {
			return nil, fmt.Errorf("%w: watch-pr maxAttempts must be between 1 and 2", ErrInvalid)
		}
	} else if in.MaxAttempts <= 0 {
		in.MaxAttempts = 1
	}
	if in.CreatedRole == "" {
		in.CreatedRole = "user"
	}
	filterStr := "{}"
	if len(in.Filter) > 0 {
		b, err := json.Marshal(in.Filter)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid filter", ErrInvalid)
		}
		filterStr = string(b)
	}
	id, now := newID(), nowStr()
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO event_waits (id, project_id, task_id, kind, event_pattern, filter_json, instruction, deadline_at,
		                         status, max_attempts, attempt_count, last_event_summary, created_role, created_by, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'active', ?, 0, '', ?, ?, ?, ?)`,
		id, in.ProjectID, nullStr(in.TaskID), in.Kind, in.EventPattern, filterStr, strings.TrimSpace(in.Instruction),
		nullTime(in.DeadlineAt), in.MaxAttempts, in.CreatedRole, nullIfEmpty(in.CreatedBy), now, now); err != nil {
		return nil, err
	}
	return s.GetEventWait(ctx, id)
}

func (s *Store) GetEventWait(ctx context.Context, id string) (*models.EventWait, error) {
	w, err := scanEventWait(s.db.QueryRowContext(ctx, eventWaitSelect+` WHERE id = ?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return w, err
}

// ListEventWaits returns waits for a project (optionally narrowed to a task).
func (s *Store) ListEventWaits(ctx context.Context, projectID, taskID string, includeAll bool) ([]models.EventWait, error) {
	where := []string{}
	args := []any{}
	if projectID != "" {
		where = append(where, "project_id = ?")
		args = append(args, projectID)
	}
	if taskID != "" {
		where = append(where, "task_id = ?")
		args = append(args, taskID)
	}
	if !includeAll {
		where = append(where, "status = 'active'")
	}
	q := eventWaitSelect
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY created_at DESC"
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.EventWait{}
	for rows.Next() {
		w, err := scanEventWait(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *w)
	}
	return out, rows.Err()
}

// CancelEventWait marks an active wait as canceled.
func (s *Store) CancelEventWait(ctx context.Context, id, projectID, taskID string) error {
	where := "id = ? AND status = 'active'"
	args := []any{nowStr(), id}
	if projectID != "" {
		where += " AND project_id = ?"
		args = append(args, projectID)
	}
	if taskID != "" {
		where += " AND task_id = ?"
		args = append(args, taskID)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE event_waits SET status = 'canceled', updated_at = ? WHERE `+where, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// CancelEndedEventWaits cancels active waits attached to done/canceled tasks.
func (s *Store) CancelEndedEventWaits(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE event_waits SET status = 'canceled', updated_at = ?
		 WHERE status = 'active'
		   AND task_id IS NOT NULL
		   AND task_id IN (SELECT id FROM tasks WHERE status IN ('done', 'canceled'))`, nowStr())
	return err
}

// ExpireDueEventWaits atomically expires active waits whose deadline_at <= now.
func (s *Store) ExpireDueEventWaits(ctx context.Context, now time.Time) ([]models.EventWait, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	cutoff := linkTime(now)
	rows, err := tx.QueryContext(ctx, eventWaitSelect+`
		WHERE status = 'active' AND deadline_at IS NOT NULL AND deadline_at <= ?
		ORDER BY deadline_at ASC`, cutoff)
	if err != nil {
		return nil, err
	}
	var due []models.EventWait
	for rows.Next() {
		w, err := scanEventWait(rows.Scan)
		if err != nil {
			rows.Close()
			return nil, err
		}
		due = append(due, *w)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(due) == 0 {
		return nil, nil
	}
	nowS := nowStr()
	for i := range due {
		if _, err := tx.ExecContext(ctx, `UPDATE event_waits SET status = 'expired', updated_at = ? WHERE id = ? AND status = 'active'`, nowS, due[i].ID); err != nil {
			return nil, err
		}
		due[i].Status = models.WaitStatusExpired
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return due, nil
}

// MatchAndConsumeEventWaits atomically matches active event waits for an inbound
// event, updating one-shot waits to fired and advancing/re-arming watch-pr waits.
func (s *Store) MatchAndConsumeEventWaits(
	ctx context.Context,
	projectID, taskID, eventType string,
	attrs map[string]string,
	summary string,
	trustedRequester bool,
) ([]EventWaitMatch, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	nowUTC := time.Now().UTC()
	cutoff := linkTime(nowUTC)
	rows, err := tx.QueryContext(ctx,
		eventWaitSelect+` WHERE project_id = ? AND status = 'active' AND (deadline_at IS NULL OR deadline_at > ?) ORDER BY created_at ASC`,
		projectID, cutoff)
	if err != nil {
		return nil, err
	}
	var active []models.EventWait
	for rows.Next() {
		w, err := scanEventWait(rows.Scan)
		if err != nil {
			rows.Close()
			return nil, err
		}
		active = append(active, *w)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	nowS := nowStr()
	var matches []EventWaitMatch
	for _, w := range active {
		if w.TaskID != nil && *w.TaskID != "" && taskID != "" && *w.TaskID != taskID {
			continue
		}
		if w.TaskID != nil && *w.TaskID != "" && taskID == "" {
			continue
		}
		if !eventWaitMatches(w.EventPattern, w.Filter, eventType, attrs) {
			continue
		}
		action := "fired"
		nextStatus := models.WaitStatusFired
		nextAttempts := w.AttemptCount + 1

		if w.Kind == models.WaitKindWatchPR {
			switch {
			case eventType == "pr.merged" || eventType == "pr.closed":
				action = "settled"
				nextStatus = models.WaitStatusFired
				nextAttempts = w.AttemptCount
			case eventType == "pr.ci_finished" && attrs["checks"] == "success":
				action = "settled"
				nextStatus = models.WaitStatusFired
				nextAttempts = w.AttemptCount
			case (eventType == "pr.review" || eventType == "pr.comment") && !trustedRequester:
				// Unauthorized requester: escalate to human without consuming
				// an auto-fix attempt or waking code workers.
				action = "escalate_untrusted"
				nextStatus = models.WaitStatusActive
				nextAttempts = w.AttemptCount
			case eventType == "pr.review" && strings.EqualFold(attrs["review_state"], "approved"):
				action = "settled"
				nextStatus = models.WaitStatusFired
				nextAttempts = w.AttemptCount
			case eventType == "pr.review" && (strings.EqualFold(attrs["review_state"], "dismissed") || (strings.EqualFold(attrs["review_state"], "commented") && strings.TrimSpace(attrs["body"]) == "")):
				// Non-remediation review event: keep active without consuming attempts.
				continue
			case eventType == "pr.synchronized":
				// New commit push is not a remediation failure; keep active without consuming attempts.
				continue
			default:
				if w.AttemptCount < w.MaxAttempts {
					action = "remediate"
					nextStatus = models.WaitStatusActive
					nextAttempts = w.AttemptCount + 1
				} else {
					action = "escalate_budget"
					nextStatus = models.WaitStatusFired
					nextAttempts = w.AttemptCount
				}
			}
		}

		res, err := tx.ExecContext(ctx,
			`UPDATE event_waits SET status = ?, attempt_count = ?, last_event_summary = ?, updated_at = ?
			  WHERE id = ? AND status = 'active'`,
			nextStatus, nextAttempts, summary, nowS, w.ID)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue
		}
		w.Status = nextStatus
		w.AttemptCount = nextAttempts
		w.LastEventSummary = summary
		matches = append(matches, EventWaitMatch{Wait: w, Action: action})
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return matches, nil
}

// eventWaitMatches evaluates comma-separated patterns (with optional wildcard
// suffix '*' and optional '[k=v]' predicate) plus filter map equality.
func eventWaitMatches(pattern string, filter map[string]string, eventType string, attrs map[string]string) bool {
	matchedPattern := false
	for _, raw := range strings.Split(pattern, ",") {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		predKey, predVal := "", ""
		if lb := strings.IndexByte(p, '['); lb >= 0 && strings.HasSuffix(p, "]") {
			inner := p[lb+1 : len(p)-1]
			p = strings.TrimSpace(p[:lb])
			if k, v, ok := strings.Cut(inner, "="); ok {
				predKey, predVal = strings.TrimSpace(k), strings.TrimSpace(v)
			}
		}
		ok := false
		if p == "*" || strings.EqualFold(p, eventType) {
			ok = true
		} else if strings.HasSuffix(p, "*") && strings.HasPrefix(strings.ToLower(eventType), strings.ToLower(strings.TrimSuffix(p, "*"))) {
			ok = true
		}
		if !ok {
			continue
		}
		if predKey != "" && !strings.EqualFold(attrs[predKey], predVal) {
			continue
		}
		matchedPattern = true
		break
	}
	if !matchedPattern {
		return false
	}
	for k, want := range filter {
		if want == "" {
			continue
		}
		if !strings.EqualFold(attrs[k], want) {
			return false
		}
	}
	return true
}

// ProjectsForRepo returns project IDs in teamID whose repo_url matches owner/name.
func (s *Store) ProjectsForRepo(ctx context.Context, teamID, repo string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, repo_url FROM projects WHERE team_id = ? AND status = 'active' AND repo_url != ''`, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	want := strings.ToLower(strings.TrimSpace(repo))
	var out []string
	for rows.Next() {
		var id, repoURL string
		if err := rows.Scan(&id, &repoURL); err != nil {
			return nil, err
		}
		norm := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(repoURL), ".git"))
		if norm == want || strings.HasSuffix(norm, "/"+want) || strings.HasSuffix(norm, ":"+want) {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

// FindPullRequestByRepoNumber finds a stored pull request for a team by repo and number.
func (s *Store) FindPullRequestByRepoNumber(ctx context.Context, teamID, repo string, number int) (*models.PullRequest, string, error) {
	var id string
	var projectID sql.NullString
	err := s.db.QueryRowContext(ctx, `
		SELECT pr.id, t.project_id
		  FROM pull_requests pr JOIN tasks t ON t.id = pr.task_id
		 WHERE t.team_id = ? AND pr.repo = ? COLLATE NOCASE AND pr.number = ?`, teamID, repo, number).Scan(&id, &projectID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", err
	}
	pr, err := s.GetPullRequest(ctx, id)
	if err != nil {
		return nil, "", err
	}
	return pr, projectID.String, nil
}

// BeginGitHubDelivery claims a webhook delivery ID in status='pending' so
// duplicate processed deliveries are suppressed while failed deliveries can be
// aborted and retried cleanly by GitHub.
// Returns "acquired", "duplicate", or "in_progress".
func (s *Store) BeginGitHubDelivery(ctx context.Context, deliveryID, event string) (string, error) {
	deliveryID = strings.TrimSpace(deliveryID)
	if deliveryID == "" {
		return "acquired", nil
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO github_deliveries (delivery_id, event, status, received_at) VALUES (?, ?, 'pending', ?)`,
		deliveryID, strings.TrimSpace(event), nowStr())
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return "acquired", nil
	}
	var status string
	if err := s.db.QueryRowContext(ctx, `SELECT status FROM github_deliveries WHERE delivery_id = ?`, deliveryID).Scan(&status); err != nil {
		return "", err
	}
	if status == "processed" {
		return "duplicate", nil
	}
	return "in_progress", nil
}

// FinishGitHubDelivery marks a claimed webhook delivery as processed.
func (s *Store) FinishGitHubDelivery(ctx context.Context, deliveryID string) error {
	deliveryID = strings.TrimSpace(deliveryID)
	if deliveryID == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `UPDATE github_deliveries SET status = 'processed' WHERE delivery_id = ?`, deliveryID)
	return err
}

// AbortGitHubDelivery removes a pending delivery record after a retryable error
// so GitHub can deliver the event again cleanly.
func (s *Store) AbortGitHubDelivery(ctx context.Context, deliveryID string) error {
	deliveryID = strings.TrimSpace(deliveryID)
	if deliveryID == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM github_deliveries WHERE delivery_id = ? AND status = 'pending'`, deliveryID)
	return err
}

// PruneGitHubDeliveries removes recorded webhook delivery IDs older than cutoff.
func (s *Store) PruneGitHubDeliveries(ctx context.Context, cutoff time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM github_deliveries WHERE received_at < ?`, linkTime(cutoff))
	return err
}
