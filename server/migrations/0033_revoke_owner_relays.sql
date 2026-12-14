-- A later grant to the same agent must not restore unpublished deliveries.
CREATE TRIGGER revoke_owner_relays
AFTER UPDATE OF owner_agent_id ON projects
WHEN OLD.owner_agent_id IS NOT NULL AND NEW.owner_agent_id IS NOT OLD.owner_agent_id
BEGIN
    DELETE FROM owner_relays
    WHERE task_id IN (SELECT task_id FROM channel_parts WHERE project_id = OLD.id);
END;
