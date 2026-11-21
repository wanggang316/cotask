-- cotask: files of tasks. The content is in a storage (local disk or S3);
-- this table has the name, the type and the key of each file.
CREATE TABLE IF NOT EXISTS attachments (
    id           TEXT PRIMARY KEY,
    task_id      TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    content_type TEXT NOT NULL DEFAULT 'application/octet-stream',
    size         INTEGER NOT NULL DEFAULT 0,
    storage_key  TEXT NOT NULL,
    created_by   TEXT NOT NULL DEFAULT 'user', -- user | owner | agent
    created_at   TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_attachments_task ON attachments(task_id, created_at);
