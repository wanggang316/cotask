package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/gump/cotask/server/internal/models"
)

const attachmentSelect = `SELECT id, COALESCE(task_id, ''), COALESCE(project_id, ''), name, content_type, size, storage_key, created_by, created_at FROM attachments`

func scanAttachment(scan func(...any) error) (*models.Attachment, error) {
	var a models.Attachment
	var created string
	if err := scan(&a.ID, &a.TaskID, &a.ProjectID, &a.Name, &a.ContentType, &a.Size, &a.StorageKey, &a.CreatedBy, &created); err != nil {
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
		`INSERT INTO attachments (id, task_id, project_id, name, content_type, size, storage_key, created_by, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, nullIfEmpty(a.TaskID), nullIfEmpty(a.ProjectID), a.Name, a.ContentType, a.Size, a.StorageKey, a.CreatedBy, nowStr()); err != nil {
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

// AttachmentProject returns the project of a file: the project of the
// channel that has it, or the project of its task ("" for none).
func (s *Store) AttachmentProject(ctx context.Context, id string) (string, error) {
	var pid string
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(a.project_id, t.project_id, '') FROM attachments a LEFT JOIN tasks t ON t.id = a.task_id WHERE a.id = ?`, id).Scan(&pid)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return pid, err
}

func (s *Store) DeleteAttachment(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM attachments WHERE id = ?`, id)
	return err
}

// IsReceiptFile checks the original receipt, since channel files belong to
// the project and have no task ID.
func (s *Store) IsReceiptFile(ctx context.Context, taskID, fileID string) (bool, error) {
	var allowed bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (
        SELECT 1 FROM channel_parts c
        JOIN project_events e ON e.project_id=c.project_id AND e.seq=c.source_seq
        JOIN json_each(e.payload,'$.files') f
        WHERE c.task_id=? AND json_extract(f.value,'$.id')=?)`, taskID, fileID).Scan(&allowed)
	return allowed, err
}
