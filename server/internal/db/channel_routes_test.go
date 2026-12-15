package db

import (
	"database/sql"
	"io"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gump/cotask/server/migrations"
)

func legacyRoutes(t *testing.T) *sql.DB {
	d := openAt(t, beforeRoutes(t))
	exec(t, d, "INSERT INTO teams (id,name,slug,created_at,updated_at) VALUES ('t','Team','team',?,?)", now, now)
	exec(t, d, "INSERT INTO projects (id,team_id,key,name,created_at,updated_at) VALUES ('p','t','ENG','Engineering',?,?)", now, now)
	exec(t, d, `WITH RECURSIVE series(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM series WHERE i<1100)
 INSERT INTO project_events SELECT 'p',i,'message',json_object('text','request '||i),datetime('now') FROM series`)
	exec(t, d, "INSERT INTO channel_parts SELECT project_id,seq,1,'issue-'||seq,'handed_off' FROM project_events WHERE seq<=1001")
	return d
}

func rejectMarker(t *testing.T, d *sql.DB) {
	exec(t, d, `CREATE TRIGGER reject_marker BEFORE INSERT ON schema_migrations WHEN NEW.name LIKE '0035%'
 BEGIN SELECT raise(abort,'marker rejected'); END`)
	if err := migrate(d, ""); err == nil || !strings.Contains(err.Error(), "marker rejected") {
		t.Fatalf("marker injection: %v", err)
	}
	exec(t, d, "DROP TRIGGER reject_marker")
}

func TestChannelMarkerRecovery(t *testing.T) {
	d := legacyRoutes(t)
	rejectMarker(t, d)
	if count(t, d, "SELECT count(*) FROM pragma_table_info('channel_parts')") != 5 || count(t, d, "SELECT count(*) FROM schema_migrations WHERE name LIKE '0035%'") != 0 {
		t.Fatal("partial swap after marker failure")
	}
	exec(t, d, "INSERT INTO channel_parts VALUES ('p',1002,1,'late','backlog')")
	exec(t, d, "UPDATE channel_parts SET handling='started' WHERE source_seq=1")
	exec(t, d, "DELETE FROM channel_parts WHERE source_seq=2")
	if err := migrate(d, ""); err != nil {
		t.Fatal(err)
	}
	exec(t, d, "INSERT INTO channel_parts(project_id,source_seq,part,task_id,handling) VALUES ('p',1003,1,'old','backlog')")
	if count(t, d, `SELECT count(*) FROM channel_parts WHERE
 (source_seq=1 AND task_id='issue-1' AND handling='started') OR
 (source_seq=1002 AND task_id='late' AND source_text='request 1002') OR
 (source_seq=1003 AND task_id='old' AND source_text='request 1003')`) != 3 || count(t, d, "SELECT count(*) FROM channel_parts WHERE source_seq=2") != 0 {
		t.Fatal("lost old write")
	}
	if err := migrate(d, ""); err != nil {
		t.Fatal(err)
	}
}

func TestChannelMigrationMismatch(t *testing.T) {
	for name, q := range map[string]string{
		"version": "INSERT INTO schema_migrations(name) VALUES ('0035_channel_routes.sql')",
		"gap":     "DELETE FROM schema_migrations WHERE name LIKE '0029%'",
		"schema":  "ALTER TABLE channel_parts ADD COLUMN unknown TEXT",
		"partial": "ALTER TABLE channel_parts RENAME TO draft_parts",
		"binding": "UPDATE channel_parts SET task_id='' WHERE source_seq=2",
	} {
		t.Run(name, func(t *testing.T) {
			d := legacyRoutes(t)
			exec(t, d, q)
			for range 2 {
				if err := migrate(d, ""); err == nil {
					t.Fatal("accepted mismatch")
				}
			}
		})
	}
}

func TestChannelCopyBatches(t *testing.T) {
	d := legacyRoutes(t)
	copies := 0
	err := migrateRoutes(d, func(phase string) error {
		if phase != "copy" {
			return nil
		}
		copies++
		switch copies {
		case 1:
			if count(t, d, "SELECT count(*) FROM route_stage") != routeBatch {
				t.Fatal("first batch was not bounded")
			}
			exec(t, d, "UPDATE channel_parts SET handling='started' WHERE source_seq IN (1,900)")
			exec(t, d, "DELETE FROM channel_parts WHERE source_seq IN (2,901)")
			exec(t, d, "INSERT INTO channel_parts VALUES ('p',1002,1,'old','backlog')")
		case 2:
			if count(t, d, "SELECT count(*) FROM route_stage") != 1000 {
				t.Fatal("second batch lost mirrored writes")
			}
		}
		return nil
	})
	if err != nil || copies != 2 {
		t.Fatalf("copy steps %d: %v", copies, err)
	}
	if count(t, d, "SELECT count(*) FROM channel_parts WHERE source_seq IN (1,900) AND handling='started'") != 2 ||
		count(t, d, "SELECT count(*) FROM channel_parts WHERE source_seq IN (2,901)") != 0 ||
		count(t, d, "SELECT count(*) FROM channel_parts WHERE task_id='old' AND source_text='request 1002'") != 1 {
		t.Fatal("incorrect mirrored rows")
	}
}

func TestChannelResumeMismatch(t *testing.T) {
	for name, q := range map[string]string{
		"missing":           "DELETE FROM route_stage WHERE source_seq=1",
		"wrong task":        "UPDATE route_stage SET task_id='other' WHERE source_seq=10",
		"handling":          "UPDATE route_stage SET handling='started' WHERE source_seq=5",
		"wrong text":        "UPDATE route_stage SET source_text='changed' WHERE source_seq=1",
		"missing mirror":    "DROP TRIGGER mirror_insert",
		"wrong index":       "DROP INDEX channel_draft; CREATE INDEX channel_draft ON route_stage(task_id)",
		"extra table":       "CREATE TABLE draft_parts AS SELECT * FROM channel_parts",
		"unexpected marker": "INSERT INTO schema_migrations(name) VALUES ('0035_partial.sql')",
	} {
		t.Run(name, func(t *testing.T) {
			d := legacyRoutes(t)
			rejectMarker(t, d)
			exec(t, d, q)
			for range 2 {
				if err := migrate(d, ""); err == nil {
					t.Fatal("mismatch silently repaired")
				}
				if count(t, d, "SELECT count(*) FROM channel_parts") != 1001 || count(t, d, "SELECT count(*) FROM schema_migrations WHERE name=?", routeFile) != 0 {
					t.Fatal("changed live bindings or marker")
				}
			}
		})
	}
}

func TestChannelFreshAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fresh.db")
	for range 2 {
		d, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if count(t, d, "SELECT count(*) FROM sqlite_schema WHERE name IN ('route_stage','draft_parts','route_copy','mirror_insert','mirror_update','mirror_delete')") != 0 ||
			count(t, d, "SELECT count(*) FROM pragma_foreign_key_check") != 0 || count(t, d, "SELECT count(*) FROM pragma_integrity_check WHERE integrity_check='ok'") != 1 {
			t.Fatal("inconsistent installed schema")
		}
		d.Close()
	}
}

func TestChannelInstalledMismatch(t *testing.T) {
	for name, q := range map[string]string{
		"unmarked":            "DELETE FROM schema_migrations WHERE name='0035_channel_routes.sql'",
		"removed index":       "DROP INDEX channel_draft",
		"missing trigger":     "DROP TRIGGER legacy_source",
		"missing destination": "UPDATE channel_parts SET task_id=NULL WHERE source_seq=1",
		"wrong source":        "UPDATE channel_parts SET source_text='wrong' WHERE source_seq=1",
	} {
		t.Run(name, func(t *testing.T) {
			d := legacyRoutes(t)
			if err := migrate(d, ""); err != nil {
				t.Fatal(err)
			}
			exec(t, d, q)
			for range 2 {
				if err := migrate(d, ""); err == nil {
					t.Fatal("accepted inconsistent installed database")
				}
			}
		})
	}
}

func TestChannelInterruptedCopy(t *testing.T) {
	d := legacyRoutes(t)
	err := migrateRoutes(d, func(phase string) error {
		if phase == "copy" {
			return io.EOF
		}
		return nil
	})
	if err != io.EOF {
		t.Fatal(err)
	}
	exec(t, d, "INSERT INTO channel_parts VALUES ('p',1002,1,'late','backlog')")
	if err := migrate(d, ""); err != nil {
		t.Fatal(err)
	}
	if count(t, d, "SELECT count(*) FROM channel_parts") != 1002 {
		t.Fatal("lost a binding after interrupted copy")
	}
}

func TestChannelCoordinator(t *testing.T) {
	d := legacyRoutes(t)
	var path string
	if err := d.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path); err != nil {
		t.Fatal(err)
	}
	if err := MigrateChannelRoutes(path, func(phase string) error {
		if phase == "copy" {
			return io.EOF
		}
		return nil
	}); err != io.EOF {
		t.Fatal(err)
	}
	if count(t, d, "SELECT count(*) FROM route_stage") != 500 {
		t.Fatal("expected one batch")
	}
	exec(t, d, "INSERT INTO channel_parts VALUES ('p',1002,1,'late','backlog')")
	if err := MigrateChannelRoutes(path, func(phase string) error {
		if phase == "swap" {
			exec(t, d, "DELETE FROM schema_migrations WHERE name=?", legacyFile)
		}
		return nil
	}); err == nil {
		t.Fatal("accepted ledger drift")
	}
	if count(t, d, "SELECT count(*) FROM pragma_table_info('channel_parts')") != 5 {
		t.Fatal("unexpected cutover")
	}
	exec(t, d, "INSERT INTO schema_migrations(name) VALUES (?)", legacyFile)
	if err := MigrateChannelRoutes(path, nil); err != nil {
		t.Fatal(err)
	}
	if count(t, d, "SELECT count(*) FROM channel_parts WHERE task_id='late' AND source_text='request 1002'") != 1 {
		t.Fatal("lost the late write")
	}
}

func TestChannelActiveBindingMismatch(t *testing.T) {
	d := legacyRoutes(t)
	exec(t, d, `INSERT INTO tasks(id,team_id,number,identifier,title,project_id,position,created_at,updated_at)
 VALUES ('issue-1','t',1,'ENG-1','Export','p',1,?,?)`, now, now)
	exec(t, d, `INSERT INTO room_events(task_id,seq,type,payload,created_at)
 VALUES ('issue-1',1,'message','{"by":"user","sourceSeq":9,"text":"request 9"}',?)`, now)
	if err := migrate(d, ""); err == nil {
		t.Fatal("accepted a binding to another source")
	}
}

func liveHandoff(t *testing.T) *sql.DB {
	t.Helper()
	d := legacyRoutes(t)
	exec(t, d, `INSERT INTO tasks(id,team_id,number,identifier,title,project_id,position,via_bot,created_at,updated_at)
 VALUES ('issue-1','t',1,'ENG-1','Export','p',1,1,?,?)`, now, now)
	exec(t, d, `INSERT INTO project_events VALUES ('p',1101,'action',
 '{"action":"handoff","identifier":"ENG-1","sourceSeq":1,"part":1}',?)`, now)
	exec(t, d, `INSERT INTO room_events(task_id,seq,type,payload,created_at) VALUES
 ('issue-1',1,'message','{"by":"user","sourceSeq":1,"text":"request 1"}',?),
 ('issue-1',6,'message','{"by":"owner","status":"escalate","text":"late-help"}',?),
 ('issue-1',7,'message','{"by":"owner","status":"escalate","text":"late-help"}',?),
 ('issue-1',8,'message','{"by":"owner","status":"escalate","text":"late-help"}',?)`, now, now, now, now)
	return d
}

func TestChannelReverseBinding(t *testing.T) {
	for _, phase := range []string{"legacy", "swap", "installed"} {
		for name, damage := range map[string]string{
			"missing":    "DELETE FROM channel_parts WHERE source_seq=1",
			"dangling":   "UPDATE channel_parts SET task_id='missing-id' WHERE source_seq=1",
			"reply only": `UPDATE room_events SET payload='{"by":"owner","sourceSeq":1,"text":"request 1"}' WHERE seq=1`,
		} {
			t.Run(phase+"/"+name, func(t *testing.T) {
				d := liveHandoff(t)
				if phase == "installed" {
					if err := migrate(d, ""); err != nil {
						t.Fatal(err)
					}
				}
				if phase != "swap" {
					exec(t, d, damage)
				}
				err := migrateRoutes(d, func(step string) error {
					if phase == "swap" && step == "swap" {
						exec(t, d, damage)
					}
					return nil
				})
				if err == nil || migrate(d, "") == nil {
					t.Fatal("accepted damaged handoff")
				}
				if (count(t, d, "SELECT count(*) FROM schema_migrations WHERE name=?", routeFile) == 1) != (phase == "installed") {
					t.Fatal("changed marker")
				}
			})
		}
	}
}

func TestChannelMovedAndDeleted(t *testing.T) {
	d := liveHandoff(t)
	exec(t, d, "UPDATE channel_parts SET handling='started' WHERE source_seq=1")
	exec(t, d, "UPDATE tasks SET project_id=NULL")
	if err := migrate(d, ""); err != nil {
		t.Fatal(err)
	}
	exec(t, d, "DELETE FROM tasks")
	if err := migrate(d, ""); err != nil {
		t.Fatal(err)
	}
	if count(t, d, "SELECT count(*) FROM channel_parts WHERE task_id='issue-1'") != 1 {
		t.Fatal("lost receipt")
	}
}

func TestChannelPendingRestart(t *testing.T) {
	d := liveHandoff(t)
	if err := migrate(d, ""); err != nil {
		t.Fatal(err)
	}
	exec(t, d, "UPDATE tasks SET project_id=NULL")
	exec(t, d, `INSERT INTO channel_parts(project_id,source_seq,part,handling,source_text,candidates)
 VALUES ('p',1002,1,'pending','request 1002','["issue-1","deleted"]')`)
	var path string
	if err := d.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path); err != nil {
		t.Fatal(err)
	}
	valid, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	valid.Close()
	for _, raw := range []any{nil, "malformed", "null", "{}", "[]", `"issue"`, `[""]`, `[" "]`, `["id",null]`, `["id",1]`, `["id","id"]`} {
		exec(t, d, "UPDATE channel_parts SET candidates=? WHERE handling='pending'", raw)
		for range 2 {
			if reopened, err := Open(path); err == nil {
				reopened.Close()
				t.Errorf("accepted invalid pending candidates %v", raw)
			} else if !strings.Contains(err.Error(), "pending candidates") {
				t.Fatalf("unexpected startup error: %v", err)
			}
		}
	}
}

// COT-54 round 4: channel 19 reached room 7. Room 19 only quotes it.
func TestChannelForwardedOriginal(t *testing.T) {
	for _, tc := range []struct {
		name   string
		quote  bool
		change string
		valid  bool
	}{
		{"intact", false, "", true},
		{"with quote", true, "", true},
		{"quote only", true, "DELETE FROM room_events WHERE seq=7", false},
		{"damaged with quote", true, "UPDATE room_events SET payload=json_set(payload,'$.text','wrong') WHERE seq=7", false},
		{"wrong project", false, "UPDATE room_events SET payload=json_set(payload,'$.sourceProject','other') WHERE seq=7", false},
		{"neither", false, "DELETE FROM room_events WHERE seq=7", false},
		{"moved", true, "UPDATE tasks SET project_id=NULL", true},
		{"deleted", true, "DELETE FROM tasks", true},
		{"legacy moved", true, "UPDATE room_events SET payload=json_remove(payload,'$.sourceProject') WHERE seq=7; UPDATE tasks SET project_id=NULL", true},
		{"legacy without action", false, "UPDATE room_events SET payload=json_remove(payload,'$.sourceProject') WHERE seq=7; DELETE FROM project_events WHERE seq=23", false},
		{"missing part", false, "UPDATE room_events SET payload=json_remove(payload,'$.part') WHERE seq=7", false},
		{"legacy wrong sender", false, "UPDATE room_events SET payload=json_set(json_remove(payload,'$.sourceProject'),'$.userId','other') WHERE seq=7", false},
		{"wrong part", true, "UPDATE room_events SET payload=json_set(payload,'$.part',2) WHERE seq=7", false},
		{"wrong sequence", true, "UPDATE room_events SET payload=json_set(payload,'$.sourceSeq',7) WHERE seq=7", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := forwardedRoom(t, tc.quote)
			if tc.change != "" {
				exec(t, d, tc.change)
			}
			checkForwardInputs(t, d, tc.valid)
		})
	}
}

func forwardedRoom(t *testing.T, quote bool) *sql.DB {
	t.Helper()
	d := openAt(t, routeFile)
	exec(t, d, `INSERT INTO teams(id,name,slug,created_at,updated_at) VALUES ('t','Team','team',?,?);
 INSERT INTO projects(id,team_id,key,name,created_at,updated_at) VALUES ('p','t','ENG','Engineering',?,?);
 INSERT INTO tasks(id,team_id,number,identifier,title,project_id,position,created_at,updated_at)
 VALUES ('target','t',1,'ENG-1','Export','p',1,?,?);
 INSERT INTO project_events VALUES
 ('p',19,'message','{"by":"user","text":"Which export?","userId":"u"}',?),
 ('p',23,'action','{"action":"route","handling":"forwarded","identifier":"ENG-1","part":1,"sourceSeq":19}',?);
 INSERT INTO channel_parts(project_id,source_seq,part,task_id,handling,source_text)
 VALUES ('p',19,1,'target','forwarded','Which export?');
 INSERT INTO room_events(task_id,seq,type,payload,created_at) VALUES
 ('target',7,'message','{"by":"user","part":1,"sourceProject":"p","sourceSeq":19,"text":"Which export?","userId":"u"}',?)`, now, now, now, now, now, now, now, now, now)
	if quote {
		exec(t, d, `INSERT INTO room_events(task_id,seq,type,payload,created_at) VALUES
 ('target',19,'message','{"by":"user","part":1,"replyTo":19,"quote":"Which export?","sourceProject":"p","sourceSeq":19,"text":"Which export?","userId":"u"}',?)`, now)
	}

	return d
}

func checkForwardInputs(t *testing.T, d *sql.DB, valid bool) {
	t.Helper()
	var path string
	if err := d.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path); err != nil {
		t.Fatal(err)
	}
	check := func(entry string, err error) {
		if (err == nil) != valid || err != nil && !strings.Contains(err.Error(), "channel binding does not match room input") {
			t.Errorf("%s: expected valid=%v, got %v", entry, valid, err)
		}
	}
	check("coordinator", MigrateChannelRoutes(path, nil))
	reopened, err := Open(path)
	if reopened != nil {
		reopened.Close()
	}
	check("startup", err)
}

func TestChannelDistinctForwardInputs(t *testing.T) {
	for _, client := range []string{"absent", "equal"} {
		for _, tc := range []struct {
			name, change string
			valid        bool
		}{
			{"legacy first", "", true},
			{"stamp first", "UPDATE room_events SET payload=json_set(payload,'$.sourceProject','p') WHERE seq=7; UPDATE room_events SET payload=json_remove(payload,'$.sourceProject') WHERE seq=20", true},
			{"two legacy", "UPDATE room_events SET payload=json_remove(payload,'$.sourceProject') WHERE seq=20", true},
			{"both stamped", "UPDATE room_events SET payload=json_set(payload,'$.sourceProject','p') WHERE seq=7", true},
			{"missing second", "DELETE FROM room_events WHERE seq=20", false},
			{"missing first", "DELETE FROM room_events WHERE seq=7", false},
			{"one legacy left", "DELETE FROM room_events WHERE seq=7; UPDATE room_events SET payload=json_remove(payload,'$.sourceProject') WHERE seq=20", false},
			{"wrong client", "UPDATE room_events SET payload=json_set(payload,'$.clientId','other') WHERE seq=7", false},
			{"missing legacy action", "DELETE FROM project_events WHERE seq=23 AND project_id='p'", false},
			{"draft input only", `UPDATE channel_parts SET handling='started' WHERE project_id='p';
 UPDATE project_events SET payload=json_set(payload,'$.action','handoff') WHERE project_id='p' AND seq=23;
 UPDATE room_events SET seq=1 WHERE seq=7;
 DELETE FROM room_events WHERE seq=20`, false},
			{"duplicate stamp", "UPDATE room_events SET payload=json_set(payload,'$.sourceProject','p2') WHERE seq=7", false},
		} {
			t.Run(client+"/"+tc.name, func(t *testing.T) {
				d := forwardedRoom(t, true)
				exec(t, d, `INSERT INTO projects(id,team_id,key,name,created_at,updated_at) VALUES ('p2','t','OPS','Ops',?,?);
 UPDATE tasks SET project_id='p2';
 INSERT INTO project_events SELECT 'p2',seq,type,payload,created_at FROM project_events WHERE project_id='p';
 INSERT INTO channel_parts SELECT 'p2',source_seq,part,task_id,handling,source_text,candidates FROM channel_parts WHERE project_id='p';
 UPDATE room_events SET payload=json_remove(payload,'$.sourceProject') WHERE seq=7;
 INSERT INTO room_events(task_id,seq,type,payload,created_at)
 SELECT task_id,20,type,json_set(payload,'$.sourceProject','p2'),created_at FROM room_events WHERE seq=7`, now, now)
				if client == "equal" {
					exec(t, d, `UPDATE project_events SET payload=json_set(payload,'$.clientId','same') WHERE seq=19;
 UPDATE room_events SET payload=json_set(payload,'$.clientId','same')`)
				}
				if tc.change != "" {
					exec(t, d, tc.change)
				}
				checkForwardInputs(t, d, tc.valid)
			})
		}
	}
}

// Production applied 0034_push.sql before the channel routes migration
// existed. The ledger must stay a prefix of the files so the next start works.
func TestChannelRoutesAfterLaterMigration(t *testing.T) {
	d := openAt(t, beforeRoutes(t))
	if err := migrate(d, ""); err != nil {
		t.Fatalf("upgrade after 0034: %v", err)
	}
	if count(t, d, "SELECT count(*) FROM schema_migrations WHERE name=?", routeFile) != 1 {
		t.Fatal("routes migration not recorded")
	}
	if err := migrate(d, ""); err != nil {
		t.Fatalf("restart: %v", err)
	}
}

// The standalone command must not record 0035 while an earlier file is missing.
func TestChannelRoutesRequireEarlierMigrations(t *testing.T) {
	d := openAt(t, legacyFile)
	if err := migrateRoutes(d, nil); err == nil || !strings.Contains(err.Error(), "first") {
		t.Fatalf("want refusal, got %v", err)
	}
	if count(t, d, "SELECT count(*) FROM schema_migrations WHERE name=?", routeFile) != 0 {
		t.Fatal("routes migration recorded with a gap")
	}
}

// beforeRoutes names the migration just before the routes migration, which is
// where an existing database stands when it upgrades.
func beforeRoutes(t *testing.T) string {
	t.Helper()
	names, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	prev := ""
	for _, name := range names {
		if name == routeFile {
			return prev
		}
		prev = name
	}
	t.Fatal("routes migration missing")
	return ""
}
