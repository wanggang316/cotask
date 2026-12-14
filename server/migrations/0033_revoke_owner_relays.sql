ALTER TABLE projects ADD COLUMN owner_generation INTEGER NOT NULL DEFAULT 0;

-- A later grant to the same agent must not restore unpublished deliveries.
CREATE TRIGGER revoke_owner_relays
AFTER UPDATE OF owner_agent_id ON projects
WHEN OLD.owner_agent_id IS NOT NULL AND NEW.owner_agent_id IS NOT OLD.owner_agent_id
BEGIN
    UPDATE projects SET owner_generation = owner_generation + 1 WHERE id = OLD.id;
    DELETE FROM owner_relays WHERE project_id = OLD.id;
END;
