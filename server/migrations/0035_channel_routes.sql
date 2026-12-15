CREATE TABLE route_stage (
    project_id TEXT NOT NULL,
    source_seq INTEGER NOT NULL,
    part INTEGER NOT NULL,
    task_id TEXT,
    handling TEXT NOT NULL,
    source_text TEXT NOT NULL DEFAULT '',
    candidates TEXT,
    PRIMARY KEY (project_id, source_seq, part),
    FOREIGN KEY (project_id, source_seq) REFERENCES project_events(project_id, seq) ON DELETE CASCADE
);

CREATE UNIQUE INDEX channel_draft ON route_stage(task_id) WHERE handling != 'forwarded';

CREATE TABLE route_copy (
    id INTEGER PRIMARY KEY CHECK (id=1),
    cursor INTEGER NOT NULL,
    ceiling INTEGER NOT NULL CHECK (ceiling>=cursor)
);

CREATE TRIGGER mirror_insert AFTER INSERT ON channel_parts BEGIN
    INSERT INTO route_stage(project_id,source_seq,part,task_id,handling,source_text)
    VALUES (NEW.project_id,NEW.source_seq,NEW.part,NEW.task_id,NEW.handling,
        (SELECT coalesce(json_extract(payload,'$.text'),'') FROM project_events
         WHERE project_id=NEW.project_id AND seq=NEW.source_seq));
END;

CREATE TRIGGER mirror_update AFTER UPDATE ON channel_parts BEGIN
    DELETE FROM route_stage WHERE project_id=OLD.project_id AND source_seq=OLD.source_seq AND part=OLD.part;
    INSERT INTO route_stage(project_id,source_seq,part,task_id,handling,source_text)
    VALUES (NEW.project_id,NEW.source_seq,NEW.part,NEW.task_id,NEW.handling,
        (SELECT coalesce(json_extract(payload,'$.text'),'') FROM project_events
         WHERE project_id=NEW.project_id AND seq=NEW.source_seq));
END;

CREATE TRIGGER mirror_delete AFTER DELETE ON channel_parts BEGIN
    DELETE FROM route_stage WHERE project_id=OLD.project_id AND source_seq=OLD.source_seq AND part=OLD.part;
END;

-- Cutover
DROP TRIGGER mirror_insert;
DROP TRIGGER mirror_update;
DROP TRIGGER mirror_delete;
DROP TABLE route_copy;
DROP TABLE channel_parts;
ALTER TABLE route_stage RENAME TO channel_parts;

CREATE TRIGGER legacy_source AFTER INSERT ON channel_parts WHEN NEW.source_text='' BEGIN
    UPDATE channel_parts SET source_text=(SELECT coalesce(json_extract(payload,'$.text'),'')
        FROM project_events WHERE project_id=NEW.project_id AND seq=NEW.source_seq)
    WHERE project_id=NEW.project_id AND source_seq=NEW.source_seq AND part=NEW.part;
END;
