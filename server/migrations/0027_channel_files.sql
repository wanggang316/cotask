-- cotask: files of the channel of a project. A person adds them to a message
-- for the bot, the way a file is added to the room of a task. A file has a
-- task or, in the channel, a project; SQLite cannot drop the NOT NULL of
-- task_id, so the table is made again.

BEGIN;

CREATE TABLE attachments_new (
    id           TEXT PRIMARY KEY,
    task_id      TEXT REFERENCES tasks(id) ON DELETE CASCADE,
    project_id   TEXT REFERENCES projects(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    content_type TEXT NOT NULL DEFAULT 'application/octet-stream',
    size         INTEGER NOT NULL DEFAULT 0,
    storage_key  TEXT NOT NULL,
    created_by   TEXT NOT NULL DEFAULT 'user', -- user | owner | agent
    created_at   TEXT NOT NULL,
    CHECK (task_id IS NOT NULL OR project_id IS NOT NULL)
);
INSERT INTO attachments_new (id, task_id, name, content_type, size, storage_key, created_by, created_at)
    SELECT id, task_id, name, content_type, size, storage_key, created_by, created_at FROM attachments;
DROP TABLE attachments;
ALTER TABLE attachments_new RENAME TO attachments;
CREATE INDEX idx_attachments_task ON attachments(task_id, created_at);
CREATE INDEX idx_attachments_project ON attachments(project_id, created_at);

COMMIT;
