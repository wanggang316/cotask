-- cotask: the person of a room event. An event that a person makes (a
-- message, a move, a choice on the run, a file) names the user in
-- payload.userId. Before teams had more than one person, these events had
-- only "by": "user". They are given to the owner of the team of the task, who
-- was the only user. A choice on the run had no "by"; only a person made it.

UPDATE room_events
   SET payload = json_set(payload, '$.by', 'user')
 WHERE type = 'resolved' AND json_extract(payload, '$.by') IS NULL;

UPDATE room_events
   SET payload = json_set(payload, '$.userId', (
         SELECT m.user_id FROM tasks t JOIN members m ON m.team_id = t.team_id AND m.role = 'owner'
          WHERE t.id = room_events.task_id
          ORDER BY m.created_at, m.user_id LIMIT 1))
 WHERE type IN ('message', 'state_changed', 'resolved', 'attachment')
   AND json_extract(payload, '$.by') = 'user'
   AND json_extract(payload, '$.userId') IS NULL
   AND EXISTS (SELECT 1 FROM tasks t JOIN members m ON m.team_id = t.team_id AND m.role = 'owner'
                WHERE t.id = room_events.task_id);
