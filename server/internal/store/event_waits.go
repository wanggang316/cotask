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
	matches, err := MatchAndConsumeEventWaitsTx(ctx, tx, projectID, taskID, eventType, attrs, summary, trustedRequester)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return matches, nil
}

// MatchAndConsumeEventWaitsTx runs event-wait matching and consumption inside
// an existing SQLite write transaction so wait updates, durable wake events,
// and webhook delivery finalization commit atomically together.
func MatchAndConsumeEventWaitsTx(
	ctx context.Context,
	tx *sql.Tx,
	projectID, taskID, eventType string,
	attrs map[string]string,
	summary string,
	trustedRequester bool,
) ([]EventWaitMatch, error) {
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

// normalizeRepoSlug extracts a normalized lowercase "owner/repo" slug from a
// repository URL or short reference, trimming trailing slashes and ".git".
func normalizeRepoSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	if idx := strings.Index(s, "://"); idx >= 0 {
		rest := s[idx+3:]
		slash := strings.IndexByte(rest, '/')
		if slash < 0 {
			return ""
		}
		s = rest[slash+1:]
	} else if colon := strings.IndexByte(s, ':'); colon >= 0 {
		s = s[colon+1:]
	}
	s = strings.TrimLeft(s, "/")
	s = strings.TrimRight(s, "/")
	s = strings.TrimSuffix(s, ".git")
	s = strings.TrimRight(s, "/")
	return s
}

// ProjectsForRepo returns project IDs in teamID whose repo_url or git_repo
// project_resources match owner/name.
func (s *Store) ProjectsForRepo(ctx context.Context, teamID, repo string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.id, p.repo_url
		  FROM projects p
		 WHERE p.team_id = ? AND p.status = 'active' AND p.repo_url != ''
		UNION
		SELECT p.id, pr.repo_url
		  FROM projects p
		  JOIN project_resources pr ON pr.project_id = p.id
		 WHERE p.team_id = ? AND p.status = 'active' AND pr.kind = 'git_repo' AND pr.repo_url != ''`,
		teamID, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	want := normalizeRepoSlug(repo)
	if want == "" {
		return nil, nil
	}
	seen := map[string]bool{}
	var out []string
	for rows.Next() {
		var id, repoURL string
		if err := rows.Scan(&id, &repoURL); err != nil {
			return nil, err
		}
		if normalizeRepoSlug(repoURL) == want {
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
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

// WebhookLeaseTTL bounds how long an in-flight webhook delivery claim blocks
// retries if a server process crashes before finalizing or aborting.
const WebhookLeaseTTL = 60 * time.Second

// BeginGitHubDelivery claims a webhook delivery ID with a bounded lease and
// unique claim token. Processed deliveries return "duplicate". Active live
// leases return "in_progress". Expired or legacy NULL leases are atomically
// taken over with a fresh claim token.
func (s *Store) BeginGitHubDelivery(ctx context.Context, deliveryID, event string) (state, claimToken string, err error) {
	return s.BeginGitHubDeliveryAt(ctx, deliveryID, event, time.Now().UTC())
}

// BeginGitHubDeliveryAt claims a webhook delivery ID at an explicit timestamp.
func (s *Store) BeginGitHubDeliveryAt(ctx context.Context, deliveryID, event string, now time.Time) (state, claimToken string, err error) {
	deliveryID = strings.TrimSpace(deliveryID)
	if deliveryID == "" {
		return "acquired", "", nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback()

	token := newID()
	nowLink := linkTime(now.UTC())
	leaseUntil := linkTime(now.UTC().Add(WebhookLeaseTTL))

	res, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO github_deliveries (delivery_id, event, status, claim_token, lease_until, received_at)
		 VALUES (?, ?, 'pending', ?, ?, ?)`,
		deliveryID, strings.TrimSpace(event), token, leaseUntil, nowLink)
	if err != nil {
		return "", "", err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		if err := tx.Commit(); err != nil {
			return "", "", err
		}
		return "acquired", token, nil
	}

	var status string
	var existingLease sql.NullString
	if err := tx.QueryRowContext(ctx,
		`SELECT status, lease_until FROM github_deliveries WHERE delivery_id = ?`, deliveryID).
		Scan(&status, &existingLease); err != nil {
		return "", "", err
	}
	if status == "processed" {
		if err := tx.Commit(); err != nil {
			return "", "", err
		}
		return "duplicate", "", nil
	}
	if !existingLease.Valid || existingLease.String <= nowLink {
		takeRes, err := tx.ExecContext(ctx,
			`UPDATE github_deliveries
			    SET event = ?, status = 'pending', claim_token = ?, lease_until = ?, received_at = ?
			  WHERE delivery_id = ? AND status = 'pending' AND (lease_until IS NULL OR lease_until <= ?)`,
			strings.TrimSpace(event), token, leaseUntil, nowLink, deliveryID, nowLink)
		if err != nil {
			return "", "", err
		}
		if n, _ := takeRes.RowsAffected(); n == 1 {
			if err := tx.Commit(); err != nil {
				return "", "", err
			}
			return "acquired", token, nil
		}
	}
	if err := tx.Commit(); err != nil {
		return "", "", err
	}
	return "in_progress", "", nil
}

// FinishGitHubDeliveryTx marks a claimed webhook delivery as processed inside
// tx, verifying the caller still holds the active claim_token.
func FinishGitHubDeliveryTx(ctx context.Context, tx *sql.Tx, deliveryID, claimToken string) error {
	deliveryID = strings.TrimSpace(deliveryID)
	if deliveryID == "" {
		return nil
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE github_deliveries
		    SET status = 'processed', lease_until = NULL
		  WHERE delivery_id = ? AND status = 'pending' AND claim_token = ?`,
		deliveryID, claimToken)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("%w: webhook delivery claim %s is no longer active", ErrConflict, deliveryID)
	}
	return nil
}

// FinishGitHubDelivery marks a claimed webhook delivery as processed.
func (s *Store) FinishGitHubDelivery(ctx context.Context, deliveryID, claimToken string) error {
	deliveryID = strings.TrimSpace(deliveryID)
	if deliveryID == "" {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := FinishGitHubDeliveryTx(ctx, tx, deliveryID, claimToken); err != nil {
		return err
	}
	return tx.Commit()
}

// ProcessGitHubDeliveryAtomic executes durable webhook effects and transitions
// the claimed delivery to processed inside one atomic SQLite write transaction.
func (s *Store) ProcessGitHubDeliveryAtomic(ctx context.Context, deliveryID, claimToken string, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if fn != nil {
		if err := fn(tx); err != nil {
			return err
		}
	}
	if deliveryID != "" {
		if err := FinishGitHubDeliveryTx(ctx, tx, deliveryID, claimToken); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// AbortGitHubDelivery removes a pending delivery record owned by claimToken
// after a retryable error so GitHub can deliver the event again cleanly.
func (s *Store) AbortGitHubDelivery(ctx context.Context, deliveryID, claimToken string) error {
	deliveryID = strings.TrimSpace(deliveryID)
	if deliveryID == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM github_deliveries WHERE delivery_id = ? AND status = 'pending' AND claim_token = ?`,
		deliveryID, claimToken)
	return err
}

// PruneGitHubDeliveries removes recorded webhook delivery IDs older than cutoff.
func (s *Store) PruneGitHubDeliveries(ctx context.Context, cutoff time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM github_deliveries WHERE received_at < ?`, linkTime(cutoff))
	return err
}
