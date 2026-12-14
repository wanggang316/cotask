-- Pending publication. Removing a row and appending the post are atomic.
CREATE TABLE owner_relays (
    job_id TEXT PRIMARY KEY,
    task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    room_seq INTEGER NOT NULL,
    UNIQUE (task_id, room_seq)
);
