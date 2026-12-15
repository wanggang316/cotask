ALTER TABLE projects ADD COLUMN owner_generation INTEGER NOT NULL DEFAULT 0;

-- A later grant to the same agent must not restore unpublished deliveries.
CREATE TRIGGER revoke_owner_relays
AFTER UPDATE OF owner_agent_id ON projects
WHEN OLD.owner_agent_id IS NOT NULL AND NEW.owner_agent_id IS NOT OLD.owner_agent_id
BEGIN
    UPDATE projects SET owner_generation = owner_generation + 1 WHERE id = OLD.id;
    DELETE FROM owner_relays WHERE project_id = OLD.id;
END;

ALTER TABLE tasks ADD COLUMN transfer_generation INTEGER NOT NULL DEFAULT 0;

-- A return to the same project must not restore an earlier turn or post.
CREATE TRIGGER revoke_transferred_relays
AFTER UPDATE OF project_id ON tasks
WHEN NEW.project_id IS NOT OLD.project_id
BEGIN
    UPDATE tasks SET transfer_generation = transfer_generation + 1 WHERE id = OLD.id;
    DELETE FROM owner_relays WHERE task_id = OLD.id;
END;
