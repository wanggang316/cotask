package db

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

// openAt opens a database with the migrations up to upTo.
func openAt(t *testing.T, upTo string) *sql.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?_pragma=foreign_keys(ON)", filepath.Join(t.TempDir(), "old.db"))
	d, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	d.SetMaxOpenConns(1)
	t.Cleanup(func() { d.Close() })
	if err := migrate(d, upTo); err != nil {
		t.Fatalf("migrate to %s: %v", upTo, err)
	}
	return d
}

func exec(t *testing.T, d *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := d.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func count(t *testing.T, d *sql.DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := d.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

const now = "2026-01-01T00:00:00Z"

// TestTeamsMigrationMovesDataToOneTeam runs the migration of teams on a
// database with data of the schema before it.
func TestTeamsMigrationMovesDataToOneTeam(t *testing.T) {
	d := openAt(t, "0009_machines.sql")

	exec(t, d, `INSERT INTO users (id, email, name, password_hash, created_at, updated_at) VALUES ('u1', 'a@x.io', 'A', 'h', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO users (id, email, name, password_hash, created_at, updated_at) VALUES ('u2', 'b@x.io', 'B', 'h', '2026-02-01T00:00:00Z', ?)`, now)
	exec(t, d, `INSERT INTO projects (id, key, name, task_counter, created_at, updated_at, owner_agent_id, owner_may_merge) VALUES ('p1', 'ENG', 'Eng', 2, ?, ?, 'ag', 0)`, now, now)
	exec(t, d, `INSERT INTO project_states (id, project_id, name, category, position, created_at) VALUES ('s1', 'p1', 'Todo', 'todo', 1, ?)`, now)
	exec(t, d, `INSERT INTO labels (id, name, color, created_at) VALUES ('l1', 'bug', '#f00', ?)`, now)
	exec(t, d, `INSERT INTO tasks (id, number, identifier, title, status, project_id, state_id, position, created_at, updated_at) VALUES ('t1', 1, 'ENG-1', 'one', 'todo', 'p1', 's1', 1, ?, ?)`, now, now)
	exec(t, d, `INSERT INTO tasks (id, number, identifier, title, status, project_id, parent_id, position, created_at, updated_at) VALUES ('t2', 2, 'ENG-2', 'two', 'todo', 'p1', 't1', 1, ?, ?)`, now, now)
	exec(t, d, `INSERT INTO tasks (id, number, identifier, title, position, created_at, updated_at) VALUES ('t3', 1, 'TASK-1', 'inbox', 1, ?, ?)`, now, now)
	exec(t, d, `INSERT INTO task_labels (task_id, label_id) VALUES ('t1', 'l1')`)
	exec(t, d, `INSERT INTO room_events (task_id, seq, type, created_at) VALUES ('t1', 1, 'message', ?)`, now)
	exec(t, d, `INSERT INTO attachments (id, task_id, name, storage_key, created_at) VALUES ('a1', 't1', 'f.png', 'k', ?)`, now)
	exec(t, d, `INSERT INTO pull_requests (id, task_id, repo, number, url, created_at, updated_at) VALUES ('pr1', 't1', 'o/r', 7, 'u', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO skills (id, slug, name, builtin, created_at, updated_at) VALUES ('k1', 'owner', 'Owner', 1, ?, ?)`, now, now)
	exec(t, d, `INSERT INTO skills (id, slug, name, builtin, created_at, updated_at) VALUES ('k2', 'mine', 'Mine', 0, ?, ?)`, now, now)
	exec(t, d, `UPDATE project_states SET skill_id = 'k2' WHERE id = 's1'`)
	exec(t, d, `INSERT INTO workflows (id, slug, name, created_at, updated_at) VALUES ('w1', 'build', 'Build', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO workflow_versions (id, workflow_id, version, definition, created_at) VALUES ('v1', 'w1', 1, '{}', ?)`, now)
	exec(t, d, `INSERT INTO project_workflows (project_id, workflow_id) VALUES ('p1', 'w1')`)
	exec(t, d, `INSERT INTO github_installations (id, account, created_at, updated_at) VALUES (42, 'o', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO github_installation_repos (installation_id, repo) VALUES (42, 'o/r')`)
	exec(t, d, `INSERT INTO lark_bindings (id, user_id, app_id, app_secret_encrypted, created_at, updated_at) VALUES ('lb1', 'u1', 'app', x'00', ?, ?)`, now, now)

	if err := migrate(d, ""); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	if n := count(t, d, `SELECT COUNT(*) FROM teams`); n != 1 {
		t.Fatalf("teams = %d, want 1", n)
	}
	var team string
	if err := d.QueryRow(`SELECT id FROM teams WHERE slug = 'default'`).Scan(&team); err != nil {
		t.Fatalf("the team: %v", err)
	}
	if role := roleOf(t, d, team, "u1"); role != "owner" {
		t.Fatalf("role of the first user = %q, want owner", role)
	}
	if role := roleOf(t, d, team, "u2"); role != "member" {
		t.Fatalf("role of the second user = %q, want member", role)
	}

	for table, want := range map[string]int{
		"projects": 1, "labels": 1, "tasks": 3, "workflows": 1, "skills": 2, "github_installations": 1, "lark_bindings": 1,
	} {
		if n := count(t, d, `SELECT COUNT(*) FROM `+table+` WHERE team_id = ?`, team); n != want {
			t.Errorf("%s in the team = %d, want %d", table, n, want)
		}
	}
	// The rows under the copied tables are kept.
	for table, want := range map[string]int{
		"project_states": 1, "task_labels": 1, "room_events": 1, "attachments": 1, "pull_requests": 1,
		"workflow_versions": 1, "project_workflows": 1, "github_installation_repos": 1,
	} {
		if n := count(t, d, `SELECT COUNT(*) FROM `+table); n != want {
			t.Errorf("%s = %d, want %d", table, n, want)
		}
	}
	var counter, mayMerge int
	var owner string
	if err := d.QueryRow(`SELECT task_counter, owner_agent_id, owner_may_merge FROM projects WHERE id = 'p1'`).Scan(&counter, &owner, &mayMerge); err != nil {
		t.Fatal(err)
	}
	if counter != 2 || owner != "ag" || mayMerge != 0 {
		t.Errorf("project = %d %s %d, want the old values", counter, owner, mayMerge)
	}
	var parent, state, project string
	if err := d.QueryRow(`SELECT parent_id, project_id, (SELECT state_id FROM tasks WHERE id = 't1') FROM tasks WHERE id = 't2'`).Scan(&parent, &project, &state); err != nil {
		t.Fatal(err)
	}
	if parent != "t1" || project != "p1" || state != "s1" {
		t.Errorf("parent %q project %q state %q, want t1 p1 s1", parent, project, state)
	}

	if n := count(t, d, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Errorf("foreign key check: %d rows", n)
	}
	if on := count(t, d, `PRAGMA foreign_keys`); on != 1 {
		t.Errorf("foreign keys are off after the migration")
	}
	// The cascades of the old tables still work on the copied tables.
	exec(t, d, `DELETE FROM tasks WHERE id = 't1'`)
	if n := count(t, d, `SELECT COUNT(*) FROM room_events`); n != 0 {
		t.Errorf("room events of a removed task = %d, want 0", n)
	}

	// Names are unique in a team, not in the instance.
	exec(t, d, `INSERT INTO teams (id, name, slug, created_at, updated_at) VALUES ('t2', 'Other', 'other', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO projects (id, team_id, key, name, created_at, updated_at) VALUES ('p2', 't2', 'ENG', 'Eng', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO labels (id, team_id, name, created_at) VALUES ('l2', 't2', 'bug', ?)`, now)
	exec(t, d, `INSERT INTO skills (id, team_id, slug, name, created_at, updated_at) VALUES ('k3', 't2', 'owner', 'Owner', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO workflows (id, team_id, slug, name, created_at, updated_at) VALUES ('w2', 't2', 'build', 'Build', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO tasks (id, team_id, number, identifier, title, position, created_at, updated_at) VALUES ('t9', 't2', 1, 'TASK-1', 'x', 1, ?, ?)`, now, now)
	if _, err := d.Exec(`INSERT INTO projects (id, team_id, key, name, created_at, updated_at) VALUES ('p3', 't2', 'ENG', 'Again', ?, ?)`, now, now); err == nil {
		t.Error("a second project ENG in a team was accepted")
	}
	if _, err := d.Exec(`INSERT INTO members (team_id, user_id, role, created_at) VALUES ('t2', 'u1', 'boss', ?)`, now); err == nil {
		t.Error("the role boss was accepted")
	}
}

func roleOf(t *testing.T, d *sql.DB, team, user string) string {
	t.Helper()
	var role string
	if err := d.QueryRow(`SELECT role FROM members WHERE team_id = ? AND user_id = ?`, team, user).Scan(&role); err != nil {
		t.Fatalf("role of %s: %v", user, err)
	}
	return role
}

// TestTeamsMigrationOnEmptyDatabase makes no team. The built-in skills that
// an earlier start added have no team and are dropped.
func TestTeamsMigrationOnEmptyDatabase(t *testing.T) {
	d := openAt(t, "0009_machines.sql")
	exec(t, d, `INSERT INTO skills (id, slug, name, builtin, created_at, updated_at) VALUES ('k1', 'owner', 'Owner', 1, ?, ?)`, now, now)
	if err := migrate(d, ""); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	for _, table := range []string{"teams", "members", "skills"} {
		if n := count(t, d, `SELECT COUNT(*) FROM `+table); n != 0 {
			t.Errorf("%s = %d, want 0", table, n)
		}
	}
}

// TestCreatedByMigrationGivesRowsTheFirstOwner gives each existing task,
// project and skill the first owner of its team as its creator.
func TestCreatedByMigrationGivesRowsTheFirstOwner(t *testing.T) {
	d := openAt(t, "0010_teams.sql")

	exec(t, d, `INSERT INTO users (id, email, name, password_hash, created_at, updated_at) VALUES ('u1', 'a@x.io', 'A', 'h', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO users (id, email, name, password_hash, created_at, updated_at) VALUES ('u2', 'b@x.io', 'B', 'h', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO teams (id, name, slug, created_at, updated_at) VALUES ('ta', 'A', 'a', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO teams (id, name, slug, created_at, updated_at) VALUES ('tb', 'B', 'b', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO members (team_id, user_id, role, created_at) VALUES ('ta', 'u1', 'owner', ?)`, now)
	exec(t, d, `INSERT INTO members (team_id, user_id, role, created_at) VALUES ('ta', 'u2', 'member', ?)`, now)
	exec(t, d, `INSERT INTO members (team_id, user_id, role, created_at) VALUES ('tb', 'u2', 'owner', ?)`, now)
	exec(t, d, `INSERT INTO projects (id, team_id, key, name, created_at, updated_at) VALUES ('p1', 'ta', 'ENG', 'Eng', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO tasks (id, team_id, number, identifier, title, position, created_at, updated_at) VALUES ('t1', 'tb', 1, 'TASK-1', 'x', 1, ?, ?)`, now, now)
	exec(t, d, `INSERT INTO skills (id, team_id, slug, name, created_at, updated_at) VALUES ('k1', 'ta', 'mine', 'Mine', ?, ?)`, now, now)

	if err := migrate(d, ""); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	for q, want := range map[string]string{
		`SELECT created_by FROM projects WHERE id = 'p1'`: "u1",
		`SELECT created_by FROM tasks WHERE id = 't1'`:    "u2",
		`SELECT created_by FROM skills WHERE id = 'k1'`:   "u1",
	} {
		var got string
		if err := d.QueryRow(q).Scan(&got); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if got != want {
			t.Errorf("%s = %q, want %q", q, got, want)
		}
	}
}

// TestRoomAuthorsMigrationGivesEventsOfAPersonToTheOwner backfills the user
// of the events that a person made before the events named the user.
func TestRoomAuthorsMigrationGivesEventsOfAPersonToTheOwner(t *testing.T) {
	d := openAt(t, "0011_created_by.sql")
	exec(t, d, `INSERT INTO users (id, email, name, password_hash, created_at, updated_at) VALUES ('u1', 'a@x.io', 'A', 'h', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO users (id, email, name, password_hash, created_at, updated_at) VALUES ('u2', 'b@x.io', 'B', 'h', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO teams (id, name, slug, created_at, updated_at) VALUES ('team', 'Default', 'default', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO members (team_id, user_id, role, created_at) VALUES ('team', 'u2', 'member', ?), ('team', 'u1', 'owner', ?)`, now, now)
	exec(t, d, `INSERT INTO tasks (id, team_id, number, identifier, title, position, created_at, updated_at) VALUES ('t1', 'team', 1, 'TASK-1', 'x', 1, ?, ?)`, now, now)
	for seq, payload := range []string{
		`{"text":"hi","by":"user"}`,
		`{"text":"ok","by":"owner"}`,
		`{"from":"Todo","to":"Done","by":"user"}`,
		`{"from":"Todo","to":"Done","by":"workflow"}`,
		`{"action":"retry"}`,
		`{"id":"a1","name":"f.png","by":"user"}`,
		`{"text":"agent","by":"agent"}`,
	} {
		typ := []string{"message", "message", "state_changed", "state_changed", "resolved", "attachment", "message"}[seq]
		exec(t, d, `INSERT INTO room_events (task_id, seq, type, payload, created_at) VALUES ('t1', ?, ?, ?, ?)`, seq+1, typ, payload, now)
	}

	if err := migrate(d, ""); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	want := map[int][2]string{1: {"user", "u1"}, 2: {"owner", ""}, 3: {"user", "u1"}, 4: {"workflow", ""}, 5: {"user", "u1"}, 6: {"user", "u1"}, 7: {"agent", ""}}
	for seq, w := range want {
		var by, user string
		if err := d.QueryRow(`SELECT COALESCE(json_extract(payload, '$.by'), ''), COALESCE(json_extract(payload, '$.userId'), '')
		                        FROM room_events WHERE seq = ?`, seq).Scan(&by, &user); err != nil {
			t.Fatal(err)
		}
		if by != w[0] || user != w[1] {
			t.Errorf("event %d: by %q user %q, want %q %q", seq, by, user, w[0], w[1])
		}
	}
}

// TestIdentitiesMigrationKeepsUsers runs the migration of identities on a
// database with users and rows that refer to them.
func TestIdentitiesMigrationKeepsUsers(t *testing.T) {
	d := openAt(t, "0013_join_links.sql")
	exec(t, d, `INSERT INTO users (id, email, name, password_hash, created_at, updated_at) VALUES ('u1', 'a@x.io', 'A', 'h', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO teams (id, name, slug, created_at, updated_at) VALUES ('t1', 'T', 'tt', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO members (team_id, user_id, role, created_at) VALUES ('t1', 'u1', 'owner', ?)`, now)

	if err := migrate(d, ""); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	var hash, avatar string
	if err := d.QueryRow(`SELECT password_hash, avatar_url FROM users WHERE id = 'u1'`).Scan(&hash, &avatar); err != nil {
		t.Fatal(err)
	}
	if hash != "h" || avatar != "" {
		t.Errorf("user = %q %q, want the old hash and no avatar", hash, avatar)
	}
	// A user can have no password.
	exec(t, d, `INSERT INTO users (id, email, name, created_at, updated_at) VALUES ('u2', 'b@x.io', 'B', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO user_identities (provider, subject, user_id, email, created_at) VALUES ('google', 's1', 'u2', 'b@x.io', ?)`, now)
	if _, err := d.Exec(`INSERT INTO user_identities (provider, subject, user_id, created_at) VALUES ('google', 's1', 'u1', ?)`, now); err == nil {
		t.Error("a second user with the same identity was accepted")
	}

	if n := count(t, d, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Errorf("foreign key check: %d rows", n)
	}
	if on := count(t, d, `PRAGMA foreign_keys`); on != 1 {
		t.Errorf("foreign keys are off after the migration")
	}
	// The cascades to the copied table still work.
	exec(t, d, `DELETE FROM users WHERE id = 'u1'`)
	if n := count(t, d, `SELECT COUNT(*) FROM members`); n != 0 {
		t.Errorf("members of a removed user = %d, want 0", n)
	}
	exec(t, d, `DELETE FROM users WHERE id = 'u2'`)
	if n := count(t, d, `SELECT COUNT(*) FROM user_identities`); n != 0 {
		t.Errorf("identities of a removed user = %d, want 0", n)
	}
}

// TestAgentOwnershipMigration gives each agent the oldest team of its user,
// as a private agent, and makes runtimes unique for their user.
func TestAgentOwnershipMigration(t *testing.T) {
	d := openAt(t, "0011_created_by.sql")

	exec(t, d, `INSERT INTO users (id, email, name, password_hash, created_at, updated_at) VALUES ('u1', 'a@x.io', 'A', 'h', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO users (id, email, name, password_hash, created_at, updated_at) VALUES ('u2', 'b@x.io', 'B', 'h', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO teams (id, name, slug, created_at, updated_at) VALUES ('t1', 'Default', 'default', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO teams (id, name, slug, created_at, updated_at) VALUES ('t2', 'Later', 'later', '2026-03-01T00:00:00Z', ?)`, now)
	exec(t, d, `INSERT INTO members (team_id, user_id, role, created_at) VALUES ('t2', 'u1', 'owner', ?)`, now)
	exec(t, d, `INSERT INTO members (team_id, user_id, role, created_at) VALUES ('t1', 'u1', 'owner', ?)`, now)
	exec(t, d, `INSERT INTO runtimes (id, user_id, daemon_id, provider, created_at, updated_at) VALUES ('r1', 'u1', 'dmn', 'claude', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO agents (id, user_id, runtime_id, name, custom_env, created_at, updated_at) VALUES ('a1', 'u1', 'r1', 'A', '{"K":"v"}', ?, ?)`, now, now)
	// u2 is in no team: its agent goes to the oldest team.
	exec(t, d, `INSERT INTO agents (id, user_id, runtime_id, name, created_at, updated_at) VALUES ('a2', 'u2', 'r1', 'B', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, created_at) VALUES ('j1', 'u1', 'a1', 'r1', 'completed', 'p', ?)`, now)

	if err := migrate(d, ""); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	for _, ag := range []string{"a1", "a2"} {
		var team, vis string
		if err := d.QueryRow(`SELECT team_id, visibility FROM agents WHERE id = ?`, ag).Scan(&team, &vis); err != nil {
			t.Fatal(err)
		}
		if team != "t1" || vis != "private" {
			t.Errorf("agent %s: team %q, visibility %q; want t1, private", ag, team, vis)
		}
	}
	if n := count(t, d, `SELECT COUNT(*) FROM agents a JOIN runtimes r ON r.id = a.runtime_id`); n != 2 {
		t.Errorf("agents with their runtime = %d, want 2", n)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM agent_tasks WHERE runtime_id = 'r1'`); n != 1 {
		t.Errorf("jobs kept = %d, want 1", n)
	}
	// Another user can have a runtime of the same daemon id and provider.
	exec(t, d, `INSERT INTO runtimes (id, user_id, daemon_id, provider, created_at, updated_at) VALUES ('r2', 'u2', 'dmn', 'claude', ?, ?)`, now, now)
	if _, err := d.Exec(`INSERT INTO runtimes (id, user_id, daemon_id, provider, created_at, updated_at) VALUES ('r3', 'u2', 'dmn', 'claude', ?, ?)`, now, now); err == nil {
		t.Error("a user has two runtimes of one daemon and provider")
	}
	if _, err := d.Exec(`UPDATE agents SET visibility = 'public' WHERE id = 'a1'`); err == nil {
		t.Error("an unknown visibility is accepted")
	}
	if n := count(t, d, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Errorf("foreign key errors = %d", n)
	}
}

// TestProjectReposMigrationKeysByUser gives a repository path to each member
// of the team of the project who has a runtime with its daemon id, and drops
// a path that no such user has.
func TestProjectReposMigrationKeysByUser(t *testing.T) {
	d := openAt(t, "0018_session_epoch.sql")

	for _, u := range []string{"u1", "u2", "u3"} {
		exec(t, d, `INSERT INTO users (id, email, name, password_hash, created_at, updated_at) VALUES (?, ?, ?, 'h', ?, ?)`, u, u+"@x.io", u, now, now)
	}
	exec(t, d, `INSERT INTO teams (id, name, slug, created_at, updated_at) VALUES ('t1', 'One', 'one', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO members (team_id, user_id, role, created_at) VALUES ('t1', 'u1', 'owner', ?)`, now)
	exec(t, d, `INSERT INTO members (team_id, user_id, role, created_at) VALUES ('t1', 'u2', 'member', ?)`, now)
	exec(t, d, `INSERT INTO projects (id, team_id, key, name, created_at, updated_at) VALUES ('p1', 't1', 'ENG', 'Eng', ?, ?)`, now, now)
	// u3 has the daemon id too, but is not in the team of the project.
	for i, u := range []string{"u1", "u2", "u3"} {
		for _, provider := range []string{"claude", "codex"} {
			exec(t, d, `INSERT INTO runtimes (id, user_id, daemon_id, provider, created_at, updated_at) VALUES (?, ?, 'dmn', ?, ?, ?)`,
				fmt.Sprintf("r%d-%s", i, provider), u, provider, now, now)
		}
	}
	exec(t, d, `INSERT INTO project_repos (project_id, daemon_id, root, base_branch) VALUES ('p1', 'dmn', '/src', 'main')`)
	exec(t, d, `INSERT INTO project_repos (project_id, daemon_id, root, base_branch) VALUES ('p1', 'dmn-unknown', '/x', '')`)

	if err := migrate(d, ""); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	rows, err := d.Query(`SELECT user_id, daemon_id, root, base_branch FROM project_repos WHERE project_id = 'p1' ORDER BY user_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var user, daemon, root, base string
		if err := rows.Scan(&user, &daemon, &root, &base); err != nil {
			t.Fatal(err)
		}
		got = append(got, user+" "+daemon+" "+root+" "+base)
	}
	if want := "[u1 dmn /src main u2 dmn /src main]"; fmt.Sprint(got) != want {
		t.Fatalf("repos = %v, want %s", got, want)
	}
	// Two users keep their own path for one daemon id.
	exec(t, d, `UPDATE project_repos SET root = '/other' WHERE user_id = 'u2'`)
	if n := count(t, d, `SELECT COUNT(*) FROM project_repos WHERE user_id = 'u1' AND root = '/src'`); n != 1 {
		t.Errorf("the path of u1 changed with the path of u2")
	}
	if _, err := d.Exec(`INSERT INTO project_repos (project_id, user_id, daemon_id, root) VALUES ('p1', 'u1', 'dmn', '/y')`); err == nil {
		t.Error("a user has two paths of one project on one daemon")
	}
	// A deleted user takes its paths away.
	exec(t, d, `DELETE FROM users WHERE id = 'u2'`)
	if n := count(t, d, `SELECT COUNT(*) FROM project_repos`); n != 1 {
		t.Errorf("repos after the deletion of u2 = %d, want 1", n)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Errorf("foreign key errors = %d", n)
	}
}

func TestChannelRoutesKeepDraftBindings(t *testing.T) {
	d := openAt(t, "0030_channel_parts.sql")
	exec(t, d, `INSERT INTO teams (id,name,slug,created_at,updated_at) VALUES ('t','Team','team',?,?)`, now, now)
	exec(t, d, `INSERT INTO projects (id,team_id,key,name,created_at,updated_at) VALUES ('p','t','ENG','Engineering',?,?)`, now, now)
	exec(t, d, `INSERT INTO project_events VALUES ('p',1,'message','{"text":"Fix export"}',?),('p',2,'message','{"text":"CSV"}',?)`, now, now)
	exec(t, d, `INSERT INTO channel_parts VALUES ('p',1,1,'issue','backlog')`)
	if err := migrate(d, ""); err != nil {
		t.Fatal(err)
	}
	if count(t, d, `SELECT count(*) FROM channel_parts WHERE project_id='p' AND source_seq=1 AND part=1 AND task_id='issue' AND handling='backlog' AND source_text='Fix export'`) != 1 {
		t.Fatal("lost the Draft binding")
	}
	exec(t, d, `INSERT INTO channel_parts(project_id,source_seq,part,task_id,handling,source_text) VALUES ('p',2,1,'issue','forwarded','CSV')`)
	exec(t, d, `DELETE FROM project_events WHERE project_id='p' AND seq=2`)
	if count(t, d, "SELECT count(*) FROM channel_parts WHERE task_id='issue'") != 1 {
		t.Fatal("incorrect source cascade")
	}
}

func TestBotCharterMemoryMigration(t *testing.T) {
	d := openAt(t, "0037_revoke_owner_relays.sql")
	exec(t, d, `INSERT INTO users (id, email, name, password_hash, created_at, updated_at) VALUES ('u1', 'a@x.io', 'A', 'h', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO teams (id, name, slug, created_at, updated_at) VALUES ('t1', 'Team', 'team', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO projects (id, team_id, key, name, created_at, updated_at) VALUES ('p1', 't1', 'ENG', 'Engineering', ?, ?)`, now, now)

	if err := migrate(d, ""); err != nil {
		t.Fatalf("migrate from 0037: %v", err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign key errors = %d", n)
	}
	exec(t, d, `INSERT INTO project_bot_settings (project_id, purpose, created_at, updated_at) VALUES ('p1', 'Track engineering work', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO project_bot_memories (id, project_id, kind, content, created_at, updated_at) VALUES ('m1', 'p1', 'fact', 'Deploy freeze on Fridays', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO project_bot_memories (id, project_id, kind, topic_slug, title, content, created_at, updated_at) VALUES ('m2', 'p1', 'topic', 'deploy', 'Deployments', 'Use staging first.', ?, ?)`, now, now)
	// Duplicate active topic slug in the same project must fail.
	if _, err := d.Exec(`INSERT INTO project_bot_memories (id, project_id, kind, topic_slug, title, content, created_at, updated_at) VALUES ('m3', 'p1', 'topic', 'deploy', 'Dup', 'Dup', ?, ?)`, now, now); err == nil {
		t.Fatal("duplicate active topic slug was accepted")
	}
	// Cascade delete with project.
	exec(t, d, `DELETE FROM projects WHERE id = 'p1'`)
	if n := count(t, d, `SELECT COUNT(*) FROM project_bot_settings`); n != 0 {
		t.Fatalf("project_bot_settings after delete = %d", n)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM project_bot_memories`); n != 0 {
		t.Fatalf("project_bot_memories after delete = %d", n)
	}
}

func TestTaskHygieneAndAsksMigration(t *testing.T) {
	d := openAt(t, "0037_revoke_owner_relays.sql")
	exec(t, d, `INSERT INTO teams (id, name, slug, created_at, updated_at) VALUES ('t1', 'Team', 'team', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO projects (id, team_id, key, name, created_at, updated_at) VALUES ('p1', 't1', 'ENG', 'Engineering', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO tasks (id, team_id, number, identifier, title, status, priority, project_id, position, created_at, updated_at) VALUES ('task1', 't1', 1, 'ENG-1', 'Existing task', 'todo', 2, 'p1', 1.0, ?, ?)`, now, now)

	if err := migrate(d, ""); err != nil {
		t.Fatalf("migrate from 0037: %v", err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign key errors = %d", n)
	}
	var version int64
	var doneMeans, waitingNote, closeReason string
	var waitingSince, waitingChecked sql.NullString
	if err := d.QueryRow(`SELECT version, done_means, waiting_note, waiting_since, waiting_checked_at, close_reason FROM tasks WHERE id = 'task1'`).
		Scan(&version, &doneMeans, &waitingNote, &waitingSince, &waitingChecked, &closeReason); err != nil {
		t.Fatalf("scan migrated task: %v", err)
	}
	if version != 1 || doneMeans != "" || waitingNote != "" || waitingSince.Valid || waitingChecked.Valid || closeReason != "" {
		t.Fatalf("unexpected defaults: version=%d doneMeans=%q waitingNote=%q", version, doneMeans, waitingNote)
	}
}

func TestEventWaitsAndPrechecksMigration(t *testing.T) {
	d := openAt(t, "0037_revoke_owner_relays.sql")
	exec(t, d, `INSERT INTO teams (id, name, slug, created_at, updated_at) VALUES ('t1', 'Team', 'team', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO projects (id, team_id, key, name, created_at, updated_at) VALUES ('p1', 't1', 'ENG', 'Engineering', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO tasks (id, team_id, number, identifier, title, status, priority, project_id, position, created_at, updated_at) VALUES ('task1', 't1', 1, 'ENG-1', 'Wait task', 'in_progress', 2, 'p1', 1.0, ?, ?)`, now, now)
	exec(t, d, `INSERT INTO schedules (id, team_id, project_id, name, instructions, mode, status, created_at, updated_at) VALUES ('s1', 't1', 'p1', 'Daily', 'Check open PRs', 'run_only', 'active', ?, ?)`, now, now)

	if err := migrate(d, ""); err != nil {
		t.Fatalf("migrate from 0037: %v", err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign key errors = %d", n)
	}
	exec(t, d, `INSERT INTO event_waits (id, project_id, task_id, kind, event_pattern, instruction, max_attempts, created_at, updated_at) VALUES ('w1', 'p1', 'task1', 'watch_pr', 'pr.*', 'Fix CI or reviews', 2, ?, ?)`, now, now)
	var precheck, runsIn, resultsTo string
	var timeoutSec int
	if err := d.QueryRow(`SELECT precheck_cmd, precheck_timeout_sec, runs_in, results_to FROM schedules WHERE id = 's1'`).
		Scan(&precheck, &timeoutSec, &runsIn, &resultsTo); err != nil {
		t.Fatalf("scan schedule defaults: %v", err)
	}
	if precheck != "" || timeoutSec != 30 || runsIn != "channel" || resultsTo != "channel" {
		t.Fatalf("unexpected schedule defaults: %q %d %q %q", precheck, timeoutSec, runsIn, resultsTo)
	}
	exec(t, d, `DELETE FROM tasks WHERE id = 'task1'`)
	if n := count(t, d, `SELECT COUNT(*) FROM event_waits`); n != 0 {
		t.Fatalf("event_waits after task cascade delete = %d", n)
	}
}

func TestBotChatsAndModesMigration(t *testing.T) {
	d := openAt(t, "0037_revoke_owner_relays.sql")
	exec(t, d, `INSERT INTO teams (id, name, slug, created_at, updated_at) VALUES ('t1', 'Team', 'team', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO projects (id, team_id, key, name, created_at, updated_at) VALUES ('p1', 't1', 'ENG', 'Engineering', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO project_events (project_id, seq, type, payload, created_at) VALUES ('p1', 1, 'message', '{"by":"user","text":"Home msg"}', ?)`, now)
	exec(t, d, `INSERT INTO channel_parts (project_id, source_seq, part, task_id, handling, source_text) VALUES ('p1', 1, 1, 'task-home', 'backlog', 'Home msg')`)

	if err := migrate(d, ""); err != nil {
		t.Fatalf("migrate to 0041: %v", err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign key errors = %d", n)
	}
	// Existing Home Channel events keep chat_id IS NULL and channel_parts intact.
	if n := count(t, d, `SELECT COUNT(*) FROM project_events WHERE project_id = 'p1' AND seq = 1 AND chat_id IS NULL`); n != 1 {
		t.Fatalf("existing home event lost chat_id IS NULL")
	}
	if n := count(t, d, `SELECT COUNT(*) FROM channel_parts WHERE project_id = 'p1' AND source_seq = 1 AND task_id = 'task-home'`); n != 1 {
		t.Fatalf("existing channel_parts binding lost")
	}
	// Topic chat + scoped event + muted thread + cascade delete.
	exec(t, d, `INSERT INTO project_bot_chats (id, project_id, title, status, state, results_to, created_at, updated_at) VALUES ('c1', 'p1', 'Release prep', 'open', '{}', 'channel', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO project_events (project_id, seq, type, payload, chat_id, created_at) VALUES ('p1', 2, 'message', '{"by":"user","text":"Topic msg"}', 'c1', ?)`, now)
	exec(t, d, `INSERT INTO muted_threads (id, team_id, project_id, source, external_chat_id, thread_id, reason, created_at) VALUES ('mt1', 't1', 'p1', 'lark', 'oc_1', 'omt_1', 'left thread', ?)`, now)
	if _, err := d.Exec(`INSERT INTO muted_threads (id, team_id, project_id, source, external_chat_id, thread_id, reason, created_at) VALUES ('mt2', 't1', 'p1', 'lark', 'oc_1', 'omt_1', 'dup', ?)`, now); err == nil {
		t.Fatal("duplicate muted thread should violate unique constraint")
	}
	exec(t, d, `DELETE FROM project_bot_chats WHERE id = 'c1'`)
	if n := count(t, d, `SELECT COUNT(*) FROM project_events WHERE project_id = 'p1' AND seq = 2`); n != 0 {
		t.Fatalf("topic event should cascade delete with chat, got %d", n)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM project_events WHERE project_id = 'p1' AND seq = 1`); n != 1 {
		t.Fatalf("home event must survive topic chat delete")
	}
}

func TestSuggestionsAndMailMigration(t *testing.T) {
	d := openAt(t, "0041_bot_chats_and_modes.sql")
	exec(t, d, `INSERT INTO teams (id, name, slug, created_at, updated_at) VALUES ('t1', 'Team', 'team', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO projects (id, team_id, key, name, created_at, updated_at) VALUES ('p1', 't1', 'ENG', 'Engineering', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO tasks (id, team_id, number, identifier, title, status, priority, project_id, position, created_at, updated_at) VALUES ('task1', 't1', 1, 'ENG-1', 'Work', 'in_progress', 2, 'p1', 1.0, ?, ?)`, now, now)

	if err := migrate(d, ""); err != nil {
		t.Fatalf("migrate from 0041 to 0042: %v", err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign key errors = %d", n)
	}
	exec(t, d, `INSERT INTO bot_suggestions (id, project_id, dedupe_key, title, rationale, status, created_at) VALUES ('s1', 'p1', 'flaky-ci', 'Fix flaky CI', 'Fails 20% of runs', 'open', ?)`, now)
	if _, err := d.Exec(`INSERT INTO bot_suggestions (id, project_id, dedupe_key, title, rationale, status, created_at) VALUES ('s2', 'p1', 'flaky-ci', 'Duplicate open', 'dup', 'open', ?)`, now); err == nil {
		t.Fatal("duplicate open suggestion with same dedupe_key should violate uq_bot_suggestions_open")
	}
	// Dismissed suggestion allows a new open suggestion later if unsuppressed.
	exec(t, d, `UPDATE bot_suggestions SET status = 'dismissed', decided_at = ? WHERE id = 's1'`, now)
	exec(t, d, `INSERT INTO bot_suggestions (id, project_id, dedupe_key, title, rationale, status, created_at) VALUES ('s2', 'p1', 'flaky-ci', 'Reopened', 'fresh', 'open', ?)`, now)

	exec(t, d, `INSERT INTO agent_mail (id, team_id, kind, from_role, from_project_id, to_project_id, to_task_id, subject, body, status, created_at) VALUES ('m1', 't1', 'question', 'bot', 'p1', 'p1', 'task1', 'Need status', 'Are tests green?', 'open', ?)`, now)
	if _, err := d.Exec(`INSERT INTO agent_mail (id, team_id, kind, from_role, to_project_id, body, created_at) VALUES ('m2', 't1', 'invalid', 'bot', 'p1', 'bad', ?)`, now); err == nil {
		t.Fatal("invalid mail kind should violate CHECK constraint")
	}
	exec(t, d, `DELETE FROM projects WHERE id = 'p1'`)
	if n := count(t, d, `SELECT COUNT(*) FROM bot_suggestions`); n != 0 {
		t.Fatalf("bot_suggestions should cascade delete with project, got %d", n)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM agent_mail`); n != 0 {
		t.Fatalf("agent_mail should cascade delete with target project, got %d", n)
	}
}

func TestPrecheckApprovalMigration(t *testing.T) {
	d := openAt(t, "0042_suggestions_and_mail.sql")
	exec(t, d, `INSERT INTO teams (id, name, slug, created_at, updated_at) VALUES ('t1', 'Team', 'team', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO projects (id, team_id, key, name, created_at, updated_at) VALUES ('p1', 't1', 'ENG', 'Engineering', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO schedules (id, team_id, project_id, name, instructions, mode, status, created_at, updated_at) VALUES ('s1', 't1', 'p1', 'Nightly', 'Check', 'create_task', 'active', ?, ?)`, now, now)

	if err := migrate(d, ""); err != nil {
		t.Fatalf("migrate from 0042 to 0043: %v", err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign key errors = %d", n)
	}
	var approvedAgent, approvedRepo string
	if err := d.QueryRow(`SELECT precheck_agent_id, precheck_repo FROM schedules WHERE id = 's1'`).Scan(&approvedAgent, &approvedRepo); err != nil {
		t.Fatalf("scan precheck approval columns: %v", err)
	}
	if approvedAgent != "" || approvedRepo != "" {
		t.Fatalf("expected empty defaults, got %q %q", approvedAgent, approvedRepo)
	}
}

func TestReviewR1BatchBMigration(t *testing.T) {
	d := openAt(t, "0043_precheck_approval.sql")
	exec(t, d, `INSERT INTO teams (id, name, slug, created_at, updated_at) VALUES ('t1', 'Team', 'team', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO projects (id, team_id, key, name, created_at, updated_at) VALUES ('p1', 't1', 'ENG', 'Engineering', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO projects (id, team_id, key, name, created_at, updated_at) VALUES ('p2', 't1', 'OPS', 'Operations', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO muted_threads (id, team_id, project_id, source, external_chat_id, thread_id, reason, muted_by_role, created_at) VALUES ('mt1', 't1', 'p1', 'lark', 'oc_1', 'th_1', 'quiet', 'bot', ?)`, now)
	exec(t, d, `INSERT INTO agent_mail (id, team_id, kind, from_role, from_project_id, to_project_id, subject, body, status, created_at) VALUES ('m1', 't1', 'question', 'bot', 'p1', 'p2', 'Hi', 'Need info', 'open', ?)`, now)

	if err := migrate(d, ""); err != nil {
		t.Fatalf("migrate from 0043 to 0044: %v", err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign key errors = %d", n)
	}
	// Two distinct projects may independently mute the same external Lark thread.
	exec(t, d, `INSERT INTO muted_threads (id, team_id, project_id, source, external_chat_id, thread_id, reason, muted_by_role, created_at) VALUES ('mt2', 't1', 'p2', 'lark', 'oc_1', 'th_1', 'quiet', 'bot', ?)`, now)
	// Same project + same external thread violates uq_muted_threads_scope.
	if _, err := d.Exec(`INSERT INTO muted_threads (id, team_id, project_id, source, external_chat_id, thread_id, reason, muted_by_role, created_at) VALUES ('mt3', 't1', 'p1', 'lark', 'oc_1', 'th_1', 'dup', 'bot', ?)`, now); err == nil {
		t.Fatal("duplicate muted thread for same project should violate uq_muted_threads_scope")
	}
	// Replies table links cleanly to agent_mail and cascades on delete.
	exec(t, d, `INSERT INTO agent_mail_replies (id, mail_id, body, by_role, created_at) VALUES ('r1', 'm1', 'Answer', 'bot', ?)`, now)
	exec(t, d, `INSERT INTO github_deliveries (delivery_id, event, received_at) VALUES ('deliv-1', 'pull_request_review', ?)`, now)
	exec(t, d, `DELETE FROM agent_mail WHERE id = 'm1'`)
	if n := count(t, d, `SELECT COUNT(*) FROM agent_mail_replies`); n != 0 {
		t.Fatalf("agent_mail_replies should cascade delete, got %d", n)
	}
}

func TestReviewR2HardeningMigration(t *testing.T) {
	d := openAt(t, "0044_review_r1_batch_b.sql")
	exec(t, d, `INSERT INTO teams (id, name, slug, created_at, updated_at) VALUES ('t1', 'Team', 'team', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO projects (id, team_id, key, name, created_at, updated_at) VALUES ('p1', 't1', 'ENG', 'Engineering', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO schedules (id, team_id, project_id, name, instructions, mode, status, created_at, updated_at) VALUES ('s1', 't1', 'p1', 'Nightly', 'Check', 'run_only', 'active', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO github_deliveries (delivery_id, event, received_at) VALUES ('d1', 'pull_request', ?)`, now)

	if err := migrate(d, ""); err != nil {
		t.Fatalf("migrate from 0044 to 0045: %v", err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign key errors = %d", n)
	}
	var rt, dmn, owner, policy string
	if err := d.QueryRow(`SELECT precheck_runtime_id, precheck_daemon_id, precheck_owner_id, precheck_workdir_policy FROM schedules WHERE id = 's1'`).Scan(&rt, &dmn, &owner, &policy); err != nil {
		t.Fatalf("scan schedule precheck approval columns: %v", err)
	}
	if rt != "" || dmn != "" || owner != "" || policy != "" {
		t.Fatalf("expected empty defaults, got %q %q %q %q", rt, dmn, owner, policy)
	}
	var delivStatus string
	if err := d.QueryRow(`SELECT status FROM github_deliveries WHERE delivery_id = 'd1'`).Scan(&delivStatus); err != nil {
		t.Fatalf("scan delivery status: %v", err)
	}
	if delivStatus != "processed" {
		t.Fatalf("existing delivery status = %q, want processed", delivStatus)
	}
	// Unique schedule_run_id index prevents duplicate schedule events for one run.
	exec(t, d, `INSERT INTO project_events (project_id, seq, type, payload, schedule_run_id, created_at) VALUES ('p1', 1, 'schedule', '{}', 'run-1', ?)`, now)
	if _, err := d.Exec(`INSERT INTO project_events (project_id, seq, type, payload, schedule_run_id, created_at) VALUES ('p1', 2, 'schedule', '{}', 'run-1', ?)`, now); err == nil {
		t.Fatal("duplicate schedule_run_id on project_events should violate uq_project_events_schedule_run")
	}
}

func TestReviewR3HardeningMigration(t *testing.T) {
	d := openAt(t, "0045_review_r2_hardening.sql")
	exec(t, d, `INSERT INTO teams (id, name, slug, created_at, updated_at) VALUES ('t1', 'Team', 'team', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO projects (id, team_id, key, name, created_at, updated_at) VALUES ('p1', 't1', 'ENG', 'Engineering', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO schedules (id, team_id, project_id, name, instructions, mode, status, created_at, updated_at) VALUES ('s1', 't1', 'p1', 'Nightly', 'Check', 'run_only', 'active', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO github_deliveries (delivery_id, event, status, received_at) VALUES ('d1', 'pull_request', 'processed', ?)`, now)

	if err := migrate(d, ""); err != nil {
		t.Fatalf("migrate from 0045 to 0046: %v", err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign key errors = %d", n)
	}
	var rev int
	if err := d.QueryRow(`SELECT revision FROM schedules WHERE id = 's1'`).Scan(&rev); err != nil {
		t.Fatalf("scan schedule revision: %v", err)
	}
	if rev != 1 {
		t.Fatalf("default schedule revision = %d, want 1", rev)
	}
	var claimToken, leaseUntil sql.NullString
	if err := d.QueryRow(`SELECT claim_token, lease_until FROM github_deliveries WHERE delivery_id = 'd1'`).Scan(&claimToken, &leaseUntil); err != nil {
		t.Fatalf("scan delivery lease columns: %v", err)
	}
	if claimToken.Valid || leaseUntil.Valid {
		t.Fatalf("expected NULL lease columns on existing delivery, got %v %v", claimToken, leaseUntil)
	}
	var colCount int
	if err := d.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('agent_tasks') WHERE name = 'deadline_at'`).Scan(&colCount); err != nil {
		t.Fatalf("check agent_tasks.deadline_at: %v", err)
	}
	if colCount != 1 {
		t.Fatalf("agent_tasks.deadline_at column count = %d, want 1", colCount)
	}
}

func TestReviewR4HardeningMigration(t *testing.T) {
	d := openAt(t, "0046_review_r3_hardening.sql")
	exec(t, d, `INSERT INTO users (id, email, name, created_at, updated_at) VALUES ('u1', 'a@example.com', 'Alice', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO teams (id, name, slug, created_at, updated_at) VALUES ('t1', 'Team', 'team', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO projects (id, team_id, key, name, created_at, updated_at) VALUES ('p1', 't1', 'ENG', 'Engineering', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO runtimes (id, user_id, daemon_id, provider, name, status, created_at, updated_at) VALUES ('rt1', 'u1', 'd1', 'cursor', 'mac', 'online', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO agents (id, team_id, user_id, runtime_id, name, created_at, updated_at) VALUES ('ag1', 't1', 'u1', 'rt1', 'Bot', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO schedules (id, team_id, project_id, name, instructions, mode, status, created_at, updated_at) VALUES ('s1', 't1', 'p1', 'Nightly', 'Check', 'create_task', 'active', ?, ?)`, now, now)

	// Legacy queued and dispatched prechecks with NULL deadline_at, plus an
	// ordinary non-precheck exec job with NULL deadline_at.
	exec(t, d, `INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, project_id, payload, deadline_at, created_at) VALUES ('job-pre-q', 'u1', 'ag1', 'rt1', 'queued', '', 'exec', 'p1', '{"script":"true"}', NULL, ?)`, now)
	exec(t, d, `INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, project_id, payload, deadline_at, created_at) VALUES ('job-pre-d', 'u1', 'ag1', 'rt1', 'dispatched', '', 'exec', 'p1', '{"script":"true"}', NULL, ?)`, now)
	exec(t, d, `INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, project_id, payload, deadline_at, created_at) VALUES ('job-exec-ok', 'u1', 'ag1', 'rt1', 'queued', '', 'exec', 'p1', '{"script":"echo ok"}', NULL, ?)`, now)

	exec(t, d, `INSERT INTO schedule_runs (id, schedule_id, source, status, precheck_job_id, precheck_deadline_at, created_at) VALUES ('run-pre-q', 's1', 'schedule', 'pending', 'job-pre-q', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO schedule_runs (id, schedule_id, source, status, precheck_job_id, precheck_deadline_at, created_at) VALUES ('run-pre-d', 's1', 'schedule', 'pending', 'job-pre-d', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO schedule_runs (id, schedule_id, source, status, created_at) VALUES ('run-unlinked', 's1', 'schedule', 'pending', ?)`, now)

	if err := migrate(d, ""); err != nil {
		t.Fatalf("migrate from 0046 to 0047: %v", err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign key errors = %d", n)
	}

	checkStatus := func(table, id, want string) {
		t.Helper()
		var got string
		if err := d.QueryRow(`SELECT status FROM `+table+` WHERE id = ?`, id).Scan(&got); err != nil {
			t.Fatalf("scan %s.%s: %v", table, id, err)
		}
		if got != want {
			t.Fatalf("%s %s status = %q, want %q", table, id, got, want)
		}
	}
	checkStatus("agent_tasks", "job-pre-q", "cancelled")
	checkStatus("agent_tasks", "job-pre-d", "cancelled")
	checkStatus("agent_tasks", "job-exec-ok", "queued")
	checkStatus("schedule_runs", "run-pre-q", "skipped")
	checkStatus("schedule_runs", "run-pre-d", "skipped")
	checkStatus("schedule_runs", "run-unlinked", "skipped")

	var colCount int
	if err := d.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('schedule_runs') WHERE name IN ('expected_revision', 'requires_precheck')`).Scan(&colCount); err != nil {
		t.Fatalf("check schedule_runs columns: %v", err)
	}
	if colCount != 2 {
		t.Fatalf("schedule_runs new column count = %d, want 2", colCount)
	}
}

func TestProjectResourcesMigration(t *testing.T) {
	d := openAt(t, "0047_review_r4_hardening.sql")
	exec(t, d, `INSERT INTO users (id, email, name, created_at, updated_at) VALUES ('u1', 'a@example.com', 'Alice', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO users (id, email, name, created_at, updated_at) VALUES ('u2', 'b@example.com', 'Bob', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO teams (id, name, slug, created_at, updated_at) VALUES ('t1', 'Team', 'team', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO projects (id, team_id, key, name, repo_url, repo_branch, created_at, updated_at) VALUES ('p1', 't1', 'ENG', 'Engineering', 'https://github.com/acme/shop', 'develop', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO projects (id, team_id, key, name, repo_url, repo_branch, created_at, updated_at) VALUES ('p2', 't1', 'OPS', 'Operations', '', '', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO project_repos (project_id, user_id, daemon_id, root, base_branch) VALUES ('p1', 'u1', 'dmn-1', '/src/shop', 'main')`)
	exec(t, d, `INSERT INTO project_repos (project_id, user_id, daemon_id, root, base_branch) VALUES ('p1', 'u2', 'dmn-1', '/home/bob/shop', '')`)

	if err := migrate(d, ""); err != nil {
		t.Fatalf("migrate from 0047 to 0048: %v", err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign key errors = %d", n)
	}

	// Backfilled git_repo for p1 only (p2 had empty repo_url).
	var kind, name, repoURL, baseBranch, sparsePaths, execMode string
	var isPrimary, position int
	if err := d.QueryRow(`SELECT kind, name, repo_url, base_branch, sparse_paths, execution_mode, is_primary, position FROM project_resources WHERE project_id = 'p1' AND kind = 'git_repo'`).
		Scan(&kind, &name, &repoURL, &baseBranch, &sparsePaths, &execMode, &isPrimary, &position); err != nil {
		t.Fatalf("scan backfilled git_repo: %v", err)
	}
	if kind != "git_repo" || name == "" || repoURL != "https://github.com/acme/shop" || baseBranch != "develop" || sparsePaths != "[]" || execMode != "worktree" || isPrimary != 1 || position != 0 {
		t.Fatalf("unexpected backfilled git_repo: %q %q %q %q %q %q %d %d", kind, name, repoURL, baseBranch, sparsePaths, execMode, isPrimary, position)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM project_resources WHERE project_id = 'p2'`); n != 0 {
		t.Fatalf("project without repo_url should not backfill resources, got %d", n)
	}

	// Backfilled local_directory rows for both users.
	if n := count(t, d, `SELECT COUNT(*) FROM project_resources WHERE project_id = 'p1' AND kind = 'local_directory'`); n != 2 {
		t.Fatalf("local_directory backfill count = %d, want 2", n)
	}
	var localPath, localBase string
	if err := d.QueryRow(`SELECT local_path, base_branch, execution_mode, is_primary FROM project_resources WHERE project_id = 'p1' AND kind = 'local_directory' AND user_id = 'u1' AND daemon_id = 'dmn-1'`).
		Scan(&localPath, &localBase, &execMode, &isPrimary); err != nil {
		t.Fatalf("scan backfilled local_directory: %v", err)
	}
	if localPath != "/src/shop" || localBase != "main" || execMode != "worktree" || isPrimary != 1 {
		t.Fatalf("unexpected local_directory: %q %q %q %d", localPath, localBase, execMode, isPrimary)
	}

	// CHECK constraints: git_repo cannot use in_place or have user_id/local_path.
	if _, err := d.Exec(`INSERT INTO project_resources (id, project_id, kind, name, repo_url, execution_mode) VALUES ('bad1', 'p1', 'git_repo', 'bad', 'https://github.com/a/b', 'in_place')`); err == nil {
		t.Fatal("git_repo with execution_mode=in_place should violate CHECK")
	}
	if _, err := d.Exec(`INSERT INTO project_resources (id, project_id, kind, name, repo_url, user_id) VALUES ('bad2', 'p1', 'git_repo', 'bad', 'https://github.com/a/b', 'u1')`); err == nil {
		t.Fatal("git_repo with user_id should violate CHECK")
	}
	// CHECK constraints: local_directory requires user_id and daemon_id and empty repo_url.
	if _, err := d.Exec(`INSERT INTO project_resources (id, project_id, kind, name, local_path) VALUES ('bad3', 'p1', 'local_directory', 'bad', '/tmp/x')`); err == nil {
		t.Fatal("local_directory without user_id/daemon_id should violate CHECK")
	}
	if _, err := d.Exec(`INSERT INTO project_resources (id, project_id, kind, name, repo_url, user_id, daemon_id, local_path) VALUES ('bad4', 'p1', 'local_directory', 'bad', 'https://github.com/a/b', 'u1', 'dmn-1', '/tmp/x')`); err == nil {
		t.Fatal("local_directory with repo_url should violate CHECK")
	}

	// Partial unique indexes: at most one primary git_repo per project and one primary local_directory per (project, user, daemon).
	if _, err := d.Exec(`INSERT INTO project_resources (id, project_id, kind, name, repo_url, is_primary) VALUES ('dup-git', 'p1', 'git_repo', 'second', 'https://github.com/acme/other', 1)`); err == nil {
		t.Fatal("duplicate primary git_repo should violate partial unique index")
	}
	if _, err := d.Exec(`INSERT INTO project_resources (id, project_id, kind, name, user_id, daemon_id, local_path, is_primary) VALUES ('dup-local', 'p1', 'local_directory', 'second', 'u1', 'dmn-1', '/src/other', 1)`); err == nil {
		t.Fatal("duplicate primary local_directory for same (project, user, daemon) should violate partial unique index")
	}
	// Non-primary secondary resources are allowed.
	exec(t, d, `INSERT INTO project_resources (id, project_id, kind, name, repo_url, is_primary, position) VALUES ('sec-git', 'p1', 'git_repo', 'docs', 'https://github.com/acme/docs', 0, 1)`)
	exec(t, d, `INSERT INTO project_resources (id, project_id, kind, name, user_id, daemon_id, local_path, execution_mode, is_primary, position) VALUES ('sec-local', 'p1', 'local_directory', 'scratch', 'u1', 'dmn-1', '/src/scratch', 'in_place', 0, 1)`)

	// Cascade delete on project removes resources.
	exec(t, d, `DELETE FROM projects WHERE id = 'p1'`)
	if n := count(t, d, `SELECT COUNT(*) FROM project_resources`); n != 0 {
		t.Fatalf("project_resources should cascade delete, got %d", n)
	}
}

func TestDirectAgentAndPRPolicyMigration(t *testing.T) {
	d := openAt(t, "0048_project_resources.sql")
	exec(t, d, `INSERT INTO users (id, email, name, created_at, updated_at) VALUES ('u1', 'a@example.com', 'Alice', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO teams (id, name, slug, created_at, updated_at) VALUES ('t1', 'Team', 'team', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO projects (id, team_id, key, name, created_at, updated_at) VALUES ('p1', 't1', 'ENG', 'Engineering', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO runtimes (id, user_id, daemon_id, provider, name, status, created_at, updated_at) VALUES ('rt1', 'u1', 'd1', 'opencode', 'mac', 'online', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO agents (id, team_id, user_id, runtime_id, name, created_at, updated_at) VALUES ('ag1', 't1', 'u1', 'rt1', 'Worker', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO tasks (id, team_id, number, identifier, title, status, priority, position, created_at, updated_at) VALUES ('tk1', 't1', 1, 'TASK-1', 'Standalone', 'todo', 0, 1.0, ?, ?)`, now, now)

	if err := migrate(d, ""); err != nil {
		t.Fatalf("migrate from 0048 to 0049: %v", err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign key errors = %d", n)
	}

	var policy string
	if err := d.QueryRow(`SELECT pr_merge_policy FROM projects WHERE id = 'p1'`).Scan(&policy); err != nil {
		t.Fatalf("scan pr_merge_policy: %v", err)
	}
	if policy != "done" {
		t.Fatalf("default pr_merge_policy = %q, want done", policy)
	}

	var assigneeAgent sql.NullString
	var closeOnMerge sql.NullInt64
	var directArmed int
	if err := d.QueryRow(`SELECT assignee_agent_id, close_on_merge, direct_agent_armed FROM tasks WHERE id = 'tk1'`).Scan(&assigneeAgent, &closeOnMerge, &directArmed); err != nil {
		t.Fatalf("scan task direct columns: %v", err)
	}
	if assigneeAgent.Valid || closeOnMerge.Valid || directArmed != 0 {
		t.Fatalf("expected NULL/0 defaults on existing task, got %v %v %d", assigneeAgent, closeOnMerge, directArmed)
	}

	// CHECK constraints reject invalid values.
	if _, err := d.Exec(`UPDATE projects SET pr_merge_policy = 'invalid' WHERE id = 'p1'`); err == nil {
		t.Fatal("invalid pr_merge_policy should violate CHECK")
	}
	if _, err := d.Exec(`UPDATE tasks SET close_on_merge = 2 WHERE id = 'tk1'`); err == nil {
		t.Fatal("close_on_merge=2 should violate CHECK")
	}
	if _, err := d.Exec(`UPDATE tasks SET direct_agent_armed = 2 WHERE id = 'tk1'`); err == nil {
		t.Fatal("direct_agent_armed=2 should violate CHECK")
	}

	// Deleting an assigned agent sets assignee_agent_id to NULL.
	exec(t, d, `UPDATE tasks SET assignee_agent_id = 'ag1', close_on_merge = 1 WHERE id = 'tk1'`)
	exec(t, d, `DELETE FROM agents WHERE id = 'ag1'`)
	if err := d.QueryRow(`SELECT assignee_agent_id FROM tasks WHERE id = 'tk1'`).Scan(&assigneeAgent); err != nil {
		t.Fatalf("scan assignee_agent_id after delete: %v", err)
	}
	if assigneeAgent.Valid {
		t.Fatalf("expected assignee_agent_id to become NULL on agent delete, got %q", assigneeAgent.String)
	}

	// workspace_cleanups table has no CASCADE delete from tasks so cleanup intents survive hard task deletion.
	exec(t, d, `INSERT INTO workspace_cleanups (storage_key, task_id, daemon_id, status) VALUES ('tk1-alloc-1', 'tk1', 'd1', 'pending')`)
	exec(t, d, `DELETE FROM tasks WHERE id = 'tk1'`)
	if n := count(t, d, `SELECT COUNT(*) FROM workspace_cleanups WHERE storage_key = 'tk1-alloc-1' AND status = 'pending'`); n != 1 {
		t.Fatalf("workspace_cleanups row did not survive task deletion: count=%d", n)
	}
}

func TestProjectResourcesMigrationWhitespaceAndCollisions(t *testing.T) {
	d := openAt(t, "0047_review_r4_hardening.sql")
	exec(t, d, `INSERT INTO users (id, email, name, created_at, updated_at) VALUES ('u1', 'a@example.com', 'Alice', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO teams (id, name, slug, created_at, updated_at) VALUES ('t1', 'Team', 'team', ?, ?)`, now, now)
	// Tab/VT/FF-only URL must NOT backfill; padded URL across all 6 ASCII whitespace chars must normalize cleanly.
	exec(t, d, `INSERT INTO projects (id, team_id, key, name, repo_url, repo_branch, created_at, updated_at) VALUES ('p-tab', 't1', 'TAB', 'TabOnly', char(9) || char(10) || char(11) || char(12) || char(13) || ' ', '', ?, ?)`, now, now)
	exec(t, d, `INSERT INTO projects (id, team_id, key, name, repo_url, repo_branch, created_at, updated_at) VALUES ('p-pad', 't1', 'PAD', 'Padded', char(11) || char(9) || 'https://github.com/acme/pad' || char(12) || char(13), char(12) || 'main' || char(11), ?, ?)`, now, now)
	// Colliding unpadded and whitespace-padded daemon IDs (including VT/FF) must survive deterministically.
	exec(t, d, `INSERT INTO project_repos (project_id, user_id, daemon_id, root, base_branch) VALUES ('p-pad', 'u1', 'd', '/src/primary', 'main')`)
	exec(t, d, `INSERT INTO project_repos (project_id, user_id, daemon_id, root, base_branch) VALUES ('p-pad', 'u1', char(11) || 'd' || char(12), '/src/secondary', 'dev')`)
	exec(t, d, `INSERT INTO project_repos (project_id, user_id, daemon_id, root, base_branch) VALUES ('p-pad', 'u1', char(9) || char(11) || char(12), '/src/blank-daemon', '')`)

	if err := migrate(d, ""); err != nil {
		t.Fatalf("migrate 0048 whitespace/collision case: %v", err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM project_resources WHERE project_id = 'p-tab'`); n != 0 {
		t.Fatalf("tab-only repo_url should not backfill, got %d rows", n)
	}
	var gotURL, gotBranch string
	if err := d.QueryRow(`SELECT repo_url, base_branch FROM project_resources WHERE project_id = 'p-pad' AND kind = 'git_repo'`).Scan(&gotURL, &gotBranch); err != nil {
		t.Fatal(err)
	}
	if gotURL != "https://github.com/acme/pad" || gotBranch != "main" {
		t.Fatalf("normalized git_repo = %q %q", gotURL, gotBranch)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM project_resources WHERE project_id = 'p-pad' AND kind = 'local_directory'`); n != 2 {
		t.Fatalf("expected both colliding local rows preserved (1 primary + 1 secondary), got %d", n)
	}
	var primPath, secPath string
	if err := d.QueryRow(`SELECT local_path FROM project_resources WHERE project_id = 'p-pad' AND kind = 'local_directory' AND is_primary = 1`).Scan(&primPath); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT local_path FROM project_resources WHERE project_id = 'p-pad' AND kind = 'local_directory' AND is_primary = 0`).Scan(&secPath); err != nil {
		t.Fatal(err)
	}
	if primPath != "/src/primary" || secPath != "/src/secondary" {
		t.Fatalf("unexpected local ordering: primary=%q secondary=%q", primPath, secPath)
	}
	// Legacy project_repos reconciled to the normalized primary row only.
	if n := count(t, d, `SELECT COUNT(*) FROM project_repos WHERE project_id = 'p-pad'`); n != 1 {
		t.Fatalf("expected reconciled legacy project_repos count 1, got %d", n)
	}
	var legDaemon, legRoot string
	if err := d.QueryRow(`SELECT daemon_id, root FROM project_repos WHERE project_id = 'p-pad'`).Scan(&legDaemon, &legRoot); err != nil {
		t.Fatal(err)
	}
	if legDaemon != "d" || legRoot != "/src/primary" {
		t.Fatalf("reconciled legacy project_repos = %q %q", legDaemon, legRoot)
	}
}
