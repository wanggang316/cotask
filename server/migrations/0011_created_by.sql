-- cotask: the creator of a task, a project and a skill. A member can delete
-- what the member created; the roles are in ADR 0013.
--
-- An existing row gets the first owner of its team. A row whose creator is
-- removed from the instance keeps no creator; then only an owner or an admin
-- can manage it.

BEGIN;

ALTER TABLE tasks ADD COLUMN created_by TEXT REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE projects ADD COLUMN created_by TEXT REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE skills ADD COLUMN created_by TEXT REFERENCES users(id) ON DELETE SET NULL;

UPDATE tasks SET created_by = (
    SELECT m.user_id FROM members m
     WHERE m.team_id = tasks.team_id AND m.role = 'owner'
     ORDER BY m.created_at, m.user_id LIMIT 1);
UPDATE projects SET created_by = (
    SELECT m.user_id FROM members m
     WHERE m.team_id = projects.team_id AND m.role = 'owner'
     ORDER BY m.created_at, m.user_id LIMIT 1);
UPDATE skills SET created_by = (
    SELECT m.user_id FROM members m
     WHERE m.team_id = skills.team_id AND m.role = 'owner'
     ORDER BY m.created_at, m.user_id LIMIT 1);

COMMIT;
