-- A receipt is a project event. Keep its part identity even after task deletion.
CREATE TABLE channel_parts (
    project_id TEXT NOT NULL,
    source_seq INTEGER NOT NULL,
    part INTEGER NOT NULL,
    task_id TEXT NOT NULL UNIQUE,
    handling TEXT NOT NULL,
    PRIMARY KEY (project_id, source_seq, part),
    FOREIGN KEY (project_id, source_seq) REFERENCES project_events(project_id, seq) ON DELETE CASCADE
);
