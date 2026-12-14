-- Many replies can point to one task. Only its original Draft owns its lifecycle.
ALTER TABLE channel_parts RENAME TO draft_parts;
CREATE TABLE channel_parts (
    project_id TEXT NOT NULL,
    source_seq INTEGER NOT NULL,
    part INTEGER NOT NULL,
    task_id TEXT,
    handling TEXT NOT NULL,
    source_text TEXT NOT NULL,
    candidates TEXT,
    PRIMARY KEY (project_id, source_seq, part),
    FOREIGN KEY (project_id, source_seq) REFERENCES project_events(project_id, seq) ON DELETE CASCADE
);
INSERT INTO channel_parts
SELECT d.*, COALESCE(json_extract(e.payload,'$.text'),''), NULL
FROM draft_parts d JOIN project_events e ON e.project_id=d.project_id AND e.seq=d.source_seq;
DROP TABLE draft_parts;
CREATE UNIQUE INDEX channel_draft ON channel_parts(task_id) WHERE handling != 'forwarded';
