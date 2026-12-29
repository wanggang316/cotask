package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
)

const (
	maxFactRunes      = 240
	maxTopicChars     = 16384
	maxCharterSection = 4000
	maxPromptFacts    = 50
	maxSearchMatches  = 20
)

var (
	reTopicSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	// High-confidence secret patterns rejected before writing to durable memory.
	secretPatterns = []*regexp.Regexp{
		regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9_]{16,}\b`),
		regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}\b`),
		regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}\b`),
		regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
		regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`),
		regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`),
		regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._-]{20,}`),
	}
)

// containsSecret reports whether text contains a high-confidence credential or
// token that must never be stored in bot memory.
func containsSecret(s string) bool {
	for _, re := range secretPatterns {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

// BotCharterPatch updates selected fields of a project's bot charter.
type BotCharterPatch struct {
	Purpose             *string
	HowIWork            *string
	NeverRules          *string
	TrustedGitHubLogins *[]string
	OnboardingState     *string
}

func defaultOnboardingState(ctx context.Context, q dbtx, projectID string) (string, error) {
	var hasEvents int
	if err := q.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM project_events WHERE project_id = ?)`, projectID).Scan(&hasEvents); err != nil {
		return "pending", err
	}
	if hasEvents == 1 {
		return "done", nil
	}
	return "pending", nil
}

func ensureBotSettings(ctx context.Context, q dbtx, projectID string) error {
	var exists int
	if err := q.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM project_bot_settings WHERE project_id = ?)`, projectID).Scan(&exists); err != nil {
		return err
	}
	if exists == 1 {
		return nil
	}
	onboarding, err := defaultOnboardingState(ctx, q, projectID)
	if err != nil {
		return err
	}
	now := nowStr()
	_, err = q.ExecContext(ctx,
		`INSERT OR IGNORE INTO project_bot_settings (project_id, onboarding_state, created_at, updated_at)
		 VALUES (?, ?, ?, ?)`,
		projectID, onboarding, now, now)
	return err
}

func getBotCharter(ctx context.Context, q dbtx, projectID string) (*models.BotCharter, error) {
	var c models.BotCharter
	c.ProjectID = projectID
	c.TrustedGitHubLogins = []string{}
	var updatedAt, updatedBy sql.NullString
	var trustedJSON string
	err := q.QueryRowContext(ctx,
		`SELECT purpose, how_i_work, never_rules, trusted_github_logins, charter_version, onboarding_state, charter_updated_at, charter_updated_by
		   FROM project_bot_settings WHERE project_id = ?`, projectID).
		Scan(&c.Purpose, &c.HowIWork, &c.NeverRules, &trustedJSON, &c.Version, &c.OnboardingState, &updatedAt, &updatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		onboarding, oerr := defaultOnboardingState(ctx, q, projectID)
		if oerr != nil {
			return nil, oerr
		}
		c.Version = 1
		c.OnboardingState = onboarding
		return &c, nil
	}
	if err != nil {
		return nil, err
	}
	if trustedJSON != "" {
		_ = json.Unmarshal([]byte(trustedJSON), &c.TrustedGitHubLogins)
		if c.TrustedGitHubLogins == nil {
			c.TrustedGitHubLogins = []string{}
		}
	}
	c.UpdatedAt = parseTimePtr(updatedAt)
	c.UpdatedBy = strPtr(updatedBy)
	return &c, nil
}

// GetBotCharter returns the per-project bot charter (or defaults when unset).
func (s *Store) GetBotCharter(ctx context.Context, projectID string) (*models.BotCharter, error) {
	return getBotCharter(ctx, s.db, projectID)
}

// UpdateBotCharter updates the project's bot charter and bumps charter_version.
func (s *Store) UpdateBotCharter(ctx context.Context, projectID string, patch BotCharterPatch, userID string) (*models.BotCharter, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if err := ensureBotSettings(ctx, tx, projectID); err != nil {
		return nil, err
	}
	cur, err := getBotCharter(ctx, tx, projectID)
	if err != nil {
		return nil, err
	}
	purpose, howIWork, neverRules, onboarding := cur.Purpose, cur.HowIWork, cur.NeverRules, cur.OnboardingState
	trusted := append([]string{}, cur.TrustedGitHubLogins...)
	changed := false
	if patch.Purpose != nil {
		v := strings.TrimSpace(*patch.Purpose)
		if len([]rune(v)) > maxCharterSection {
			return nil, fmt.Errorf("%w: purpose is at most %d characters", ErrInvalid, maxCharterSection)
		}
		if v != purpose {
			purpose, changed = v, true
		}
	}
	if patch.HowIWork != nil {
		v := strings.TrimSpace(*patch.HowIWork)
		if len([]rune(v)) > maxCharterSection {
			return nil, fmt.Errorf("%w: howIWork is at most %d characters", ErrInvalid, maxCharterSection)
		}
		if v != howIWork {
			howIWork, changed = v, true
		}
	}
	if patch.NeverRules != nil {
		v := strings.TrimSpace(*patch.NeverRules)
		if len([]rune(v)) > maxCharterSection {
			return nil, fmt.Errorf("%w: neverRules is at most %d characters", ErrInvalid, maxCharterSection)
		}
		if v != neverRules {
			neverRules, changed = v, true
		}
	}
	if patch.TrustedGitHubLogins != nil {
		seen := map[string]bool{}
		clean := []string{}
		for _, login := range *patch.TrustedGitHubLogins {
			l := strings.TrimPrefix(strings.TrimSpace(login), "@")
			if l == "" {
				continue
			}
			low := strings.ToLower(l)
			if seen[low] {
				continue
			}
			seen[low] = true
			clean = append(clean, l)
		}
		trusted = clean
		changed = true
	}
	if patch.OnboardingState != nil {
		v := strings.TrimSpace(*patch.OnboardingState)
		if v != "pending" && v != "greeted" && v != "done" {
			return nil, fmt.Errorf("%w: onboardingState must be pending, greeted, or done", ErrInvalid)
		}
		onboarding = v
	}

	trustedBytes, _ := json.Marshal(trusted)
	now := nowStr()
	nextVersion := cur.Version
	if changed {
		nextVersion++
	}
	_, err = tx.ExecContext(ctx,
		`UPDATE project_bot_settings
		    SET purpose = ?, how_i_work = ?, never_rules = ?, trusted_github_logins = ?, charter_version = ?,
		        onboarding_state = ?, charter_updated_at = ?, charter_updated_by = ?, updated_at = ?
		  WHERE project_id = ?`,
		purpose, howIWork, neverRules, string(trustedBytes), nextVersion, onboarding, now, nullIfEmpty(userID), now, projectID)
	if err != nil {
		return nil, err
	}
	out, err := getBotCharter(ctx, tx, projectID)
	if err != nil {
		return nil, err
	}
	return out, tx.Commit()
}

// IsTrustedGitHubLogin reports whether login is explicitly listed in the
// project's trusted_github_logins or matches a team member's name/email prefix.
func (s *Store) IsTrustedGitHubLogin(ctx context.Context, teamID, projectID, login string) (bool, error) {
	login = strings.TrimPrefix(strings.TrimSpace(login), "@")
	if login == "" {
		return false, nil
	}
	ch, err := s.GetBotCharter(ctx, projectID)
	if err != nil {
		return false, err
	}
	for _, allowed := range ch.TrustedGitHubLogins {
		if strings.EqualFold(allowed, login) {
			return true, nil
		}
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT u.name, u.email
		  FROM members m JOIN users u ON u.id = m.user_id
		 WHERE m.team_id = ?`, teamID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var name, email string
		if err := rows.Scan(&name, &email); err != nil {
			return false, err
		}
		if strings.EqualFold(strings.TrimSpace(name), login) {
			return true, nil
		}
		if local, _, ok := strings.Cut(email, "@"); ok && strings.EqualFold(local, login) {
			return true, nil
		}
	}
	return false, rows.Err()
}

func bumpMemoryVersion(ctx context.Context, q dbtx, projectID string) error {
	if err := ensureBotSettings(ctx, q, projectID); err != nil {
		return err
	}
	_, err := q.ExecContext(ctx,
		`UPDATE project_bot_settings SET memory_version = memory_version + 1, updated_at = ? WHERE project_id = ?`,
		nowStr(), projectID)
	return err
}

func memoryVersion(ctx context.Context, q dbtx, projectID string) (int64, error) {
	var v int64
	err := q.QueryRowContext(ctx,
		`SELECT memory_version FROM project_bot_settings WHERE project_id = ?`, projectID).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return v, err
}

// AddBotMemoryFact records one durable dated fact for a project bot.
func (s *Store) AddBotMemoryFact(ctx context.Context, projectID, content, sourceRef, role, userID string) (*models.BotMemoryFact, error) {
	clean := strings.Join(strings.Fields(strings.TrimSpace(content)), " ")
	if clean == "" {
		return nil, fmt.Errorf("%w: fact content is required", ErrInvalid)
	}
	if len([]rune(clean)) > maxFactRunes {
		return nil, fmt.Errorf("%w: fact content must be at most %d characters", ErrInvalid, maxFactRunes)
	}
	if containsSecret(clean) {
		return nil, fmt.Errorf("%w: memory must not store secrets or tokens", ErrInvalid)
	}
	if role == "" {
		role = "user"
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	id := newID()
	now := nowStr()
	_, err = tx.ExecContext(ctx,
		`INSERT INTO project_bot_memories (id, project_id, kind, topic_slug, title, content, source_ref, created_by_role, created_by_id, created_at, updated_at)
		 VALUES (?, ?, 'fact', '', '', ?, ?, ?, ?, ?, ?)`,
		id, projectID, clean, strings.TrimSpace(sourceRef), role, nullIfEmpty(userID), now, now)
	if err != nil {
		return nil, err
	}
	if err := bumpMemoryVersion(ctx, tx, projectID); err != nil {
		return nil, err
	}
	fact, err := getBotMemoryFact(ctx, tx, projectID, id)
	if err != nil {
		return nil, err
	}
	return fact, tx.Commit()
}

func getBotMemoryFact(ctx context.Context, q dbtx, projectID, factID string) (*models.BotMemoryFact, error) {
	var f models.BotMemoryFact
	var createdBy, forgottenAt, forgottenBy sql.NullString
	var created, updated string
	err := q.QueryRowContext(ctx,
		`SELECT id, project_id, content, source_ref, created_by_role, created_by_id, created_at, updated_at, forgotten_at, forgotten_by
		   FROM project_bot_memories
		  WHERE project_id = ? AND id = ? AND kind = 'fact'`, projectID, factID).
		Scan(&f.ID, &f.ProjectID, &f.Content, &f.SourceRef, &f.CreatedByRole, &createdBy, &created, &updated, &forgottenAt, &forgottenBy)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	f.CreatedByID = strPtr(createdBy)
	f.CreatedAt = parseTime(created)
	f.UpdatedAt = parseTime(updated)
	f.ForgottenAt = parseTimePtr(forgottenAt)
	f.ForgottenBy = forgottenBy.String
	return &f, nil
}

// ForgetBotMemoryFact soft-deletes a durable fact and optionally inserts a
// replacement fact in the same transaction.
func (s *Store) ForgetBotMemoryFact(ctx context.Context, projectID, factID, replaceWith, role, userID string) (*models.BotMemoryFact, error) {
	cleanReplace := strings.Join(strings.Fields(strings.TrimSpace(replaceWith)), " ")
	if cleanReplace != "" {
		if len([]rune(cleanReplace)) > maxFactRunes {
			return nil, fmt.Errorf("%w: replacement fact must be at most %d characters", ErrInvalid, maxFactRunes)
		}
		if containsSecret(cleanReplace) {
			return nil, fmt.Errorf("%w: memory must not store secrets or tokens", ErrInvalid)
		}
	}
	if role == "" {
		role = "user"
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	now := nowStr()
	by := role
	if userID != "" {
		by = userID
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE project_bot_memories
		    SET forgotten_at = ?, forgotten_by = ?, updated_at = ?
		  WHERE project_id = ? AND id = ? AND kind = 'fact' AND forgotten_at IS NULL`,
		now, by, now, projectID, factID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	var replacement *models.BotMemoryFact
	if cleanReplace != "" {
		newFactID := newID()
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO project_bot_memories (id, project_id, kind, topic_slug, title, content, source_ref, created_by_role, created_by_id, created_at, updated_at)
			 VALUES (?, ?, 'fact', '', '', ?, ?, ?, ?, ?, ?)`,
			newFactID, projectID, cleanReplace, "replaces:"+factID, role, nullIfEmpty(userID), now, now); err != nil {
			return nil, err
		}
		replacement, err = getBotMemoryFact(ctx, tx, projectID, newFactID)
		if err != nil {
			return nil, err
		}
	}
	if err := bumpMemoryVersion(ctx, tx, projectID); err != nil {
		return nil, err
	}
	return replacement, tx.Commit()
}

// GetBotMemoryTopic returns one active topic note by slug.
func (s *Store) GetBotMemoryTopic(ctx context.Context, projectID, slug string) (*models.BotMemoryTopic, error) {
	return getBotMemoryTopic(ctx, s.db, projectID, strings.ToLower(strings.TrimSpace(slug)))
}

func getBotMemoryTopic(ctx context.Context, q dbtx, projectID, slug string) (*models.BotMemoryTopic, error) {
	var t models.BotMemoryTopic
	var createdBy sql.NullString
	var created, updated string
	err := q.QueryRowContext(ctx,
		`SELECT id, project_id, topic_slug, title, content, source_ref, created_by_role, created_by_id, created_at, updated_at
		   FROM project_bot_memories
		  WHERE project_id = ? AND kind = 'topic' AND topic_slug = ? AND forgotten_at IS NULL`,
		projectID, slug).
		Scan(&t.ID, &t.ProjectID, &t.Slug, &t.Title, &t.Content, &t.SourceRef, &t.CreatedByRole, &createdBy, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t.CreatedByID = strPtr(createdBy)
	t.CreatedAt = parseTime(created)
	t.UpdatedAt = parseTime(updated)
	return &t, nil
}

// UpsertBotMemoryTopic creates or updates a durable topic note for a project bot.
func (s *Store) UpsertBotMemoryTopic(ctx context.Context, projectID, slug, title, content, sourceRef, role, userID string) (*models.BotMemoryTopic, error) {
	slug = strings.ToLower(strings.TrimSpace(slug))
	if !reTopicSlug.MatchString(slug) {
		return nil, fmt.Errorf("%w: topic slug must match [a-z0-9][a-z0-9_-]{0,63}", ErrInvalid)
	}
	content = strings.TrimSpace(content)
	if content == "" {
		return nil, fmt.Errorf("%w: topic content is required", ErrInvalid)
	}
	if len([]rune(content)) > maxTopicChars {
		return nil, fmt.Errorf("%w: topic content must be at most %d characters", ErrInvalid, maxTopicChars)
	}
	if containsSecret(content) || containsSecret(title) {
		return nil, fmt.Errorf("%w: memory must not store secrets or tokens", ErrInvalid)
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = slug
	}
	if role == "" {
		role = "user"
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	now := nowStr()
	var existingID string
	err = tx.QueryRowContext(ctx,
		`SELECT id FROM project_bot_memories WHERE project_id = ? AND kind = 'topic' AND topic_slug = ? AND forgotten_at IS NULL`,
		projectID, slug).Scan(&existingID)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.ExecContext(ctx,
			`INSERT INTO project_bot_memories (id, project_id, kind, topic_slug, title, content, source_ref, created_by_role, created_by_id, created_at, updated_at)
			 VALUES (?, ?, 'topic', ?, ?, ?, ?, ?, ?, ?, ?)`,
			newID(), projectID, slug, title, content, strings.TrimSpace(sourceRef), role, nullIfEmpty(userID), now, now)
	} else if err == nil {
		_, err = tx.ExecContext(ctx,
			`UPDATE project_bot_memories SET title = ?, content = ?, source_ref = ?, updated_at = ? WHERE id = ?`,
			title, content, strings.TrimSpace(sourceRef), now, existingID)
	}
	if err != nil {
		return nil, err
	}
	if err := bumpMemoryVersion(ctx, tx, projectID); err != nil {
		return nil, err
	}
	topic, err := getBotMemoryTopic(ctx, tx, projectID, slug)
	if err != nil {
		return nil, err
	}
	return topic, tx.Commit()
}

// DeleteBotMemoryTopic soft-deletes a topic note by slug.
func (s *Store) DeleteBotMemoryTopic(ctx context.Context, projectID, slug, role, userID string) error {
	slug = strings.ToLower(strings.TrimSpace(slug))
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	now := nowStr()
	by := role
	if userID != "" {
		by = userID
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE project_bot_memories
		    SET forgotten_at = ?, forgotten_by = ?, updated_at = ?
		  WHERE project_id = ? AND kind = 'topic' AND topic_slug = ? AND forgotten_at IS NULL`,
		now, by, now, projectID, slug)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if err := bumpMemoryVersion(ctx, tx, projectID); err != nil {
		return err
	}
	return tx.Commit()
}

// ListBotMemory returns active facts (newest first), topic index, and optional
// bounded search matches across facts, topics, and closed project task rooms.
func (s *Store) ListBotMemory(ctx context.Context, projectID, query string, limit int) (*models.BotMemorySnapshot, error) {
	if limit <= 0 || limit > maxSearchMatches {
		limit = maxSearchMatches
	}
	ver, err := memoryVersion(ctx, s.db, projectID)
	if err != nil {
		return nil, err
	}
	snap := &models.BotMemorySnapshot{
		Version: ver,
		Facts:   []models.BotMemoryFact{},
		Topics:  []models.BotMemoryTopicSummary{},
	}

	rows, err := s.db.QueryContext(ctx,
		`SELECT id, project_id, content, source_ref, created_by_role, created_by_id, created_at, updated_at
		   FROM project_bot_memories
		  WHERE project_id = ? AND kind = 'fact' AND forgotten_at IS NULL
		  ORDER BY created_at DESC, rowid DESC
		  LIMIT 100`, projectID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var f models.BotMemoryFact
		var createdBy sql.NullString
		var created, updated string
		if err := rows.Scan(&f.ID, &f.ProjectID, &f.Content, &f.SourceRef, &f.CreatedByRole, &createdBy, &created, &updated); err != nil {
			rows.Close()
			return nil, err
		}
		f.CreatedByID = strPtr(createdBy)
		f.CreatedAt = parseTime(created)
		f.UpdatedAt = parseTime(updated)
		snap.Facts = append(snap.Facts, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	trows, err := s.db.QueryContext(ctx,
		`SELECT topic_slug, title, updated_at
		   FROM project_bot_memories
		  WHERE project_id = ? AND kind = 'topic' AND forgotten_at IS NULL
		  ORDER BY topic_slug ASC`, projectID)
	if err != nil {
		return nil, err
	}
	for trows.Next() {
		var ts models.BotMemoryTopicSummary
		var updated string
		if err := trows.Scan(&ts.Slug, &ts.Title, &updated); err != nil {
			trows.Close()
			return nil, err
		}
		ts.UpdatedAt = parseTime(updated)
		snap.Topics = append(snap.Topics, ts)
	}
	trows.Close()
	if err := trows.Err(); err != nil {
		return nil, err
	}

	if q := strings.TrimSpace(query); q != "" {
		matches, err := s.searchBotMemory(ctx, projectID, q, limit)
		if err != nil {
			return nil, err
		}
		snap.Matches = matches
	}
	return snap, nil
}

func (s *Store) searchBotMemory(ctx context.Context, projectID, query string, limit int) ([]models.BotMemoryMatch, error) {
	terms := strings.Fields(strings.ToLower(query))
	if len(terms) == 0 {
		return nil, nil
	}
	if len(terms) > 5 {
		terms = terms[:5]
	}
	likeArgs := make([]string, len(terms))
	for i, term := range terms {
		likeArgs[i] = "%" + term + "%"
	}
	matches := []models.BotMemoryMatch{}

	// 1. Active facts and topics matching any term.
	var clauses []string
	args := []any{projectID}
	for _, pat := range likeArgs {
		clauses = append(clauses, `(LOWER(content) LIKE ? OR LOWER(title) LIKE ? OR LOWER(topic_slug) LIKE ?)`)
		args = append(args, pat, pat, pat)
	}
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, kind, topic_slug, title, content, updated_at
		   FROM project_bot_memories
		  WHERE project_id = ? AND forgotten_at IS NULL AND (`+strings.Join(clauses, " OR ")+`)
		  ORDER BY updated_at DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, kind, slug, title, content, updated string
		if err := rows.Scan(&id, &kind, &slug, &title, &content, &updated); err != nil {
			rows.Close()
			return nil, err
		}
		ref := id
		if kind == "topic" {
			ref = slug
		}
		matches = append(matches, models.BotMemoryMatch{
			Kind:      kind,
			ID:        id,
			Ref:       ref,
			Title:     title,
			Snippet:   snippet(content),
			UpdatedAt: parseTime(updated),
		})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// 2. Closed tasks (and their room messages) in this project matching any term.
	remaining := limit - len(matches)
	if remaining <= 0 {
		return matches, nil
	}
	tClauses := make([]string, 0, len(likeArgs))
	tArgs := []any{projectID}
	for _, pat := range likeArgs {
		tClauses = append(tClauses, `(LOWER(t.title) LIKE ? OR LOWER(t.description) LIKE ? OR EXISTS (
			SELECT 1 FROM room_events e WHERE e.task_id = t.id AND e.type = 'message' AND LOWER(COALESCE(json_extract(e.payload, '$.text'), '')) LIKE ?
		))`)
		tArgs = append(tArgs, pat, pat, pat)
	}
	tArgs = append(tArgs, remaining)
	crows, err := s.db.QueryContext(ctx,
		`SELECT t.id, t.identifier, t.title, t.description, COALESCE(t.completed_at, t.updated_at)
		   FROM tasks t
		  WHERE t.project_id = ? AND t.status IN ('done', 'canceled') AND (`+strings.Join(tClauses, " OR ")+`)
		  ORDER BY COALESCE(t.completed_at, t.updated_at) DESC LIMIT ?`, tArgs...)
	if err != nil {
		return nil, err
	}
	defer crows.Close()
	for crows.Next() {
		var id, ident, title, desc, updated string
		if err := crows.Scan(&id, &ident, &title, &desc, &updated); err != nil {
			return nil, err
		}
		matches = append(matches, models.BotMemoryMatch{
			Kind:      "task",
			ID:        id,
			Ref:       ident,
			Title:     title,
			Snippet:   snippet(desc),
			UpdatedAt: parseTime(updated),
		})
	}
	return matches, crows.Err()
}

// ── Engine BotTx methods ────────────────────────────────────────────────────

func (e *engineTx) BotCharter(ctx context.Context, projectID string) (*engine.BotCharterData, error) {
	c, err := getBotCharter(ctx, e.tx, projectID)
	if err != nil {
		return nil, err
	}
	return &engine.BotCharterData{
		Purpose:         c.Purpose,
		HowIWork:        c.HowIWork,
		NeverRules:      c.NeverRules,
		Version:         c.Version,
		OnboardingState: c.OnboardingState,
	}, nil
}

func (e *engineTx) SetBotOnboardingState(ctx context.Context, projectID, state string) error {
	if err := ensureBotSettings(ctx, e.tx, projectID); err != nil {
		return err
	}
	_, err := e.tx.ExecContext(ctx,
		`UPDATE project_bot_settings SET onboarding_state = ?, updated_at = ? WHERE project_id = ?`,
		state, nowStr(), projectID)
	return err
}

func (e *engineTx) BotMemoryPrompt(ctx context.Context, projectID string, since time.Time) (*engine.BotMemoryPromptData, error) {
	ver, err := memoryVersion(ctx, e.tx, projectID)
	if err != nil {
		return nil, err
	}
	out := &engine.BotMemoryPromptData{Version: ver}

	rows, err := e.tx.QueryContext(ctx,
		`SELECT id, content, created_at FROM project_bot_memories
		  WHERE project_id = ? AND kind = 'fact' AND forgotten_at IS NULL
		  ORDER BY created_at DESC, rowid DESC LIMIT ?`, projectID, maxPromptFacts)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var item engine.BotMemoryFactItem
		var created string
		if err := rows.Scan(&item.ID, &item.Content, &created); err != nil {
			rows.Close()
			return nil, err
		}
		item.CreatedAt = parseTime(created)
		out.Facts = append(out.Facts, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	trows, err := e.tx.QueryContext(ctx,
		`SELECT topic_slug, title FROM project_bot_memories
		  WHERE project_id = ? AND kind = 'topic' AND forgotten_at IS NULL
		  ORDER BY topic_slug ASC LIMIT 50`, projectID)
	if err != nil {
		return nil, err
	}
	for trows.Next() {
		var t engine.BotMemoryTopicItem
		if err := trows.Scan(&t.Slug, &t.Title); err != nil {
			trows.Close()
			return nil, err
		}
		out.Topics = append(out.Topics, t)
	}
	trows.Close()
	if err := trows.Err(); err != nil {
		return nil, err
	}

	if !since.IsZero() {
		from := since.UTC().Format("2006-01-02T15:04:05")
		drows, err := e.tx.QueryContext(ctx,
			`SELECT id, content, created_at, forgotten_at FROM project_bot_memories
			  WHERE project_id = ? AND kind = 'fact'
			    AND (created_at >= ? OR (forgotten_at IS NOT NULL AND forgotten_at >= ?))
			  ORDER BY updated_at DESC LIMIT 30`, projectID, from, from)
		if err != nil {
			return nil, err
		}
		for drows.Next() {
			var id, content, created string
			var forgotten sql.NullString
			if err := drows.Scan(&id, &content, &created, &forgotten); err != nil {
				drows.Close()
				return nil, err
			}
			if forgotten.Valid {
				if ft := parseTime(forgotten.String); ft.After(since) {
					out.ForgottenSince = append(out.ForgottenSince, engine.BotMemoryFactItem{ID: id, Content: content, CreatedAt: ft})
					continue
				}
			}
			if ct := parseTime(created); ct.After(since) && !forgotten.Valid {
				out.AddedSince = append(out.AddedSince, engine.BotMemoryFactItem{ID: id, Content: content, CreatedAt: ct})
			}
		}
		drows.Close()
		if err := drows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}
