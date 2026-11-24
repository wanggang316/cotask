package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/gump/cotask/server/internal/models"
)

func (s *Store) CreateLabel(ctx context.Context, teamID, name, color string) (*models.Label, error) {
	if color == "" {
		color = "#8a8f98"
	}
	id := newID()
	now := nowStr()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO labels (id, team_id, name, color, created_at) VALUES (?, ?, ?, ?, ?)`, id, teamID, name, color, now)
	if err != nil {
		return nil, err
	}
	return s.GetLabel(ctx, id)
}

func (s *Store) GetLabel(ctx context.Context, id string) (*models.Label, error) {
	var l models.Label
	var created string
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, color, created_at FROM labels WHERE id = ?`, id).
		Scan(&l.ID, &l.Name, &l.Color, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	l.CreatedAt = parseTime(created)
	return &l, nil
}

func (s *Store) ListLabels(ctx context.Context, teamID string) ([]models.Label, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, color, created_at FROM labels WHERE team_id = ? ORDER BY name`, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Label{}
	for rows.Next() {
		var l models.Label
		var created string
		if err := rows.Scan(&l.ID, &l.Name, &l.Color, &created); err != nil {
			return nil, err
		}
		l.CreatedAt = parseTime(created)
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Store) DeleteLabel(ctx context.Context, teamID, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM labels WHERE id = ? AND team_id = ?`, id, teamID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// setTaskLabelsTx replaces the full label set for a task within a transaction.
// A label of another team is skipped.
func setTaskLabelsTx(ctx context.Context, tx *sql.Tx, taskID string, labelIDs []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM task_labels WHERE task_id = ?`, taskID); err != nil {
		return err
	}
	for _, lid := range labelIDs {
		if strings.TrimSpace(lid) == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO task_labels (task_id, label_id)
			 SELECT t.id, l.id FROM tasks t JOIN labels l ON l.team_id = t.team_id WHERE t.id = ? AND l.id = ?`, taskID, lid); err != nil {
			return err
		}
	}
	return nil
}
