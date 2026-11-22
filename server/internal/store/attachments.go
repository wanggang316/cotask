package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/gump/cotask/server/internal/models"
)

const attachmentSelect = `SELECT id, task_id, name, content_type, size, storage_key, created_by, created_at FROM attachments`

func scanAttachment(scan func(...any) error) (*models.Attachment, error) {
	var a models.Attachment
	var created string
	if err := scan(&a.ID, &a.TaskID, &a.Name, &a.ContentType, &a.Size, &a.StorageKey, &a.CreatedBy, &created); err != nil {
		return nil, err
	}
	a.CreatedAt = parseTime(created)
	return &a, nil
}

// NewAttachmentID returns the id of a new attachment. The caller needs it
// for the storage key before the row exists.
func NewAttachmentID() string { return newID() }

// CreateAttachment records a file whose content is already in the storage.
func (s *Store) CreateAttachment(ctx context.Context, a models.Attachment) (*models.Attachment, error) {
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO attachments (id, task_id, name, content_type, size, storage_key, created_by, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.TaskID, a.Name, a.ContentType, a.Size, a.StorageKey, a.CreatedBy, nowStr()); err != nil {
		return nil, err
	}
	return s.GetAttachment(ctx, a.ID)
}

func (s *Store) GetAttachment(ctx context.Context, id string) (*models.Attachment, error) {
	a, err := scanAttachment(s.db.QueryRowContext(ctx, attachmentSelect+` WHERE id = ?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return a, err
}

// ListAttachments returns the files of a task, oldest first.
func (s *Store) ListAttachments(ctx context.Context, taskID string) ([]models.Attachment, error) {
	rows, err := s.db.QueryContext(ctx, attachmentSelect+` WHERE task_id = ? ORDER BY created_at, id`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Attachment{}
	for rows.Next() {
		a, err := scanAttachment(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

func (s *Store) DeleteAttachment(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM attachments WHERE id = ?`, id)
	return err
}
