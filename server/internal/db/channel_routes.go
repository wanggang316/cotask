package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"path/filepath"
	"strings"
	"sync"

	"github.com/gump/cotask/server/migrations"
)

const (
	legacyFile = "0030_channel_parts.sql"
	routeFile  = "0035_channel_routes.sql"
	routeBatch = 500
)

// Ask the same SQLite engine to render the expected DDL. This includes
// constraints, indexes and trigger bodies, even after ALTER TABLE RENAME.
type routePlan struct {
	setup, swap               string
	legacy, staged, installed string
}

func routeSchema(tx *sql.Tx) (string, error) {
	var schema string
	err := tx.QueryRow(`SELECT json_group_array(sql ORDER BY name) FROM sqlite_schema WHERE sql IS NOT NULL AND
 (tbl_name IN ('draft_parts','channel_parts','route_stage','route_copy')
 OR name IN ('channel_draft','legacy_source','mirror_insert','mirror_update','mirror_delete'))`).Scan(&schema)
	return schema, err
}

var channelPlan = sync.OnceValues(func() (routePlan, error) {
	var plan routePlan
	legacy, err := migrations.FS.ReadFile(legacyFile)
	if err != nil {
		return plan, err
	}
	raw, err := migrations.FS.ReadFile(routeFile)
	if err != nil {
		return plan, err
	}
	var ok bool
	plan.setup, plan.swap, ok = strings.Cut(string(raw), "-- Cutover\n")
	if !ok {
		return plan, fmt.Errorf("missing cutover SQL")
	}
	ref, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return plan, err
	}
	defer ref.Close()
	tx, err := ref.Begin()
	if err != nil {
		return plan, err
	}
	defer tx.Rollback()
	for _, step := range []struct {
		ddl  string
		want *string
	}{
		{string(legacy), &plan.legacy}, {plan.setup, &plan.staged}, {plan.swap, &plan.installed},
	} {
		if _, err = tx.Exec(step.ddl); err != nil {
			return plan, err
		}
		if *step.want, err = routeSchema(tx); err != nil {
			return plan, err
		}
	}
	return plan, nil
})

// Candidates are a snapshot. A move or deletion can make a valid ID
// unavailable, so check the stored list without resolving current tasks.
func verifyPending(tx *sql.Tx) error {
	rows, err := tx.Query("SELECT candidates FROM channel_parts WHERE handling='pending'")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		var ids []string
		if json.Unmarshal(raw, &ids) != nil || len(ids) == 0 {
			return fmt.Errorf("invalid pending candidates")
		}
		seen := make(map[string]bool, len(ids))
		for _, id := range ids {
			if strings.TrimSpace(id) == "" || seen[id] {
				return fmt.Errorf("invalid pending candidates")
			}
			seen[id] = true
		}
	}
	return rows.Err()
}

func tableHasColumn(tx *sql.Tx, table, column string) (bool, error) {
	var ok bool
	err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info(?) WHERE name = ?)`, table, column).Scan(&ok)
	return ok, err
}

// Missing tasks are allowed. A receipt outlives a deleted issue.
func verifyRoutes(tx *sql.Tx, installed bool) error {
	hasChatID, err := tableHasColumn(tx, "project_events", "chat_id")
	if err != nil {
		return err
	}
	invalid := `p.part<>1 OR p.task_id='' OR p.handling NOT IN ('handed_off','backlog','started','canceled')`
	if installed {
		if err := verifyPending(tx); err != nil {
			return err
		}
		invalid = `p.part<1 OR p.task_id='' OR (p.task_id IS NULL)<>(p.handling IN ('failed','pending'))
 OR p.handling NOT IN ('handed_off','backlog','started','canceled','forwarded','failed','pending')
 OR instr(coalesce(json_extract(e.payload,'$.text'),''),p.source_text)=0`
	}
	homeOnlyBinding := ""
	homeOnlyAction := ""
	if hasChatID {
		homeOnlyBinding = " OR e.chat_id IS NOT NULL"
		homeOnlyAction = " AND a.chat_id IS NULL"
	}
	var bad bool
	err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM channel_parts p LEFT JOIN project_events e
 ON p.project_id=e.project_id AND p.source_seq=e.seq WHERE e.type IS NOT 'message'` + homeOnlyBinding + ` OR ` + invalid + ")").Scan(&bad)
	if err != nil {
		return err
	}
	if bad {
		return fmt.Errorf("invalid channel binding")
	}
	// Check the action side as well. A lost receipt cannot be found by
	// scanning channel_parts. Task keys survive moves within a team.
	err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM project_events a
 JOIN projects j ON j.id=a.project_id
 LEFT JOIN tasks t ON t.team_id=j.team_id AND t.identifier=json_extract(a.payload,'$.identifier')
 LEFT JOIN channel_parts p ON p.project_id=a.project_id
 AND p.source_seq=json_extract(a.payload,'$.sourceSeq') AND p.part=coalesce(json_extract(a.payload,'$.part'),1)
 WHERE a.type='action'` + homeOnlyAction + ` AND (json_extract(a.payload,'$.action')='handoff'
 OR (json_extract(a.payload,'$.action')='route' AND json_extract(a.payload,'$.handling')='forwarded'))
 AND (p.task_id IS NULL OR (t.id IS NOT NULL AND p.task_id<>t.id)
 OR (p.handling='forwarded')<>(json_extract(a.payload,'$.action')='route')))`).Scan(&bad)
	if err != nil {
		return err
	}
	if bad {
		return fmt.Errorf("channel action does not match its binding")
	}
	// A Draft starts the room. Its first input belongs to that receipt.
	text := "coalesce(json_extract(e.payload,'$.text'),'')"
	if installed {
		text = "p.source_text"
	}
	err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM channel_parts p
 JOIN tasks t ON t.id=p.task_id
 JOIN project_events e ON e.project_id=p.project_id AND e.seq=p.source_seq
 WHERE p.handling<>'forwarded' AND NOT EXISTS(SELECT 1 FROM room_events r
 WHERE r.task_id=t.id AND r.seq=1 AND r.type='message'
 AND json_extract(r.payload,'$.by')='user'
 AND json_type(r.payload,'$.replyTo') IS NULL AND json_type(r.payload,'$.quote') IS NULL
 AND json_extract(r.payload,'$.sourceSeq')=p.source_seq
 AND coalesce(json_extract(r.payload,'$.part'),1)=p.part
 AND (json_type(r.payload,'$.sourceProject') IS NULL OR json_extract(r.payload,'$.sourceProject')=p.project_id)
 AND coalesce(json_extract(r.payload,'$.text'),'')=` + text + "))").Scan(&bad)
	if installed && err == nil && !bad {
		bad, err = missingForwardInput(tx)
	}
	if err != nil {
		return err
	}
	if bad {
		return fmt.Errorf("channel binding does not match room input")
	}
	return nil
}

// A project stamp identifies a single receipt by its primary key. Remove
// those matches first. Within each remaining group the same unstamped inputs
// are eligible for every receipt, so their count must cover the whole group.
// Each legacy receipt also needs its own route in the original project.
func missingForwardInput(tx *sql.Tx) (bool, error) {
	var bad bool
	err := tx.QueryRow(`WITH unmatched AS (
 SELECT p.project_id,p.source_seq,p.part,p.task_id,p.source_text,t.identifier,
        json_extract(e.payload,'$.userId') AS sender,json_extract(e.payload,'$.clientId') AS client,
        count(r.task_id) FILTER (WHERE json_type(r.payload,'$.sourceProject') IS NULL) AS originals
 FROM channel_parts p
 JOIN tasks t ON t.id=p.task_id
 JOIN project_events e ON e.project_id=p.project_id AND e.seq=p.source_seq
 LEFT JOIN room_events r ON r.task_id=p.task_id AND r.type='message'
 AND json_extract(r.payload,'$.by')='user'
 AND json_type(r.payload,'$.replyTo') IS NULL AND json_type(r.payload,'$.quote') IS NULL
 AND json_extract(r.payload,'$.sourceSeq')=p.source_seq AND json_extract(r.payload,'$.part')=p.part
 AND json_extract(r.payload,'$.text')=p.source_text
 AND json_extract(r.payload,'$.userId') IS json_extract(e.payload,'$.userId')
 AND json_extract(r.payload,'$.clientId') IS json_extract(e.payload,'$.clientId')
 AND (r.seq<>1 OR NOT EXISTS(SELECT 1 FROM channel_parts d WHERE d.task_id=p.task_id AND d.handling!='forwarded'))
 WHERE p.handling='forwarded'
 GROUP BY p.project_id,p.source_seq,p.part
 HAVING count(*) FILTER (WHERE json_extract(r.payload,'$.sourceProject')=p.project_id)=0
)
SELECT EXISTS(SELECT 1 FROM unmatched
 GROUP BY task_id,source_seq,part,source_text,sender,client
 HAVING count(*)>min(originals))
 OR EXISTS(SELECT 1 FROM unmatched WHERE (project_id,source_seq,part,identifier) IN (
 SELECT a.project_id,json_extract(a.payload,'$.sourceSeq'),json_extract(a.payload,'$.part'),
        json_extract(a.payload,'$.identifier')
 FROM project_events a WHERE a.type='action' AND json_extract(a.payload,'$.action')='route'
 AND json_extract(a.payload,'$.handling')='forwarded') IS NOT TRUE)`).Scan(&bad)
	return bad, err
}

// Every staged row must match, even beyond the cursor (a concurrent write).
// A missing row below the cursor cannot be repaired by resuming the scan.
func verifyCopy(tx *sql.Tx, cursor, ceiling int64) error {
	var bad bool
	err := tx.QueryRow(`SELECT EXISTS(
 SELECT 1 FROM route_stage s LEFT JOIN channel_parts p USING(project_id,source_seq,part)
 LEFT JOIN project_events e ON e.project_id=s.project_id AND e.seq=s.source_seq
 WHERE p.rowid IS NULL OR s.task_id IS NOT p.task_id OR s.handling<>p.handling
 OR s.source_text<>coalesce(json_extract(e.payload,'$.text'),'') OR s.candidates IS NOT NULL)
 OR EXISTS(SELECT 1 FROM channel_parts p LEFT JOIN route_stage s USING(project_id,source_seq,part)
 WHERE (p.rowid<=? OR p.rowid>?) AND s.rowid IS NULL)`, cursor, ceiling).Scan(&bad)
	if err != nil {
		return err
	}
	if bad {
		return fmt.Errorf("staged channel binding mismatch")
	}
	return nil
}

func copyBatch(tx *sql.Tx, cursor, ceiling int64) error {
	var last int64
	if err := tx.QueryRow(`SELECT coalesce(max(id),?) FROM (SELECT rowid AS id FROM channel_parts
 WHERE rowid>? AND rowid<=? ORDER BY rowid LIMIT ?)`, ceiling, cursor, ceiling, routeBatch).Scan(&last); err != nil {
		return err
	}
	_, err := tx.Exec(`INSERT INTO route_stage(project_id,source_seq,part,task_id,handling,source_text)
 SELECT p.project_id,p.source_seq,p.part,p.task_id,p.handling,coalesce(json_extract(e.payload,'$.text'),'')
 FROM channel_parts p JOIN project_events e ON e.project_id=p.project_id AND e.seq=p.source_seq
 WHERE p.rowid>? AND p.rowid<=? ON CONFLICT(project_id,source_seq,part) DO NOTHING`, cursor, last)
	if err != nil {
		return err
	}
	_, err = tx.Exec("UPDATE route_copy SET cursor=? WHERE id=1", last)
	return err
}

// MigrateChannelRoutes advances only 0035 on an existing database. The
// coordinator admits a single transaction at a time without starting workers.
func MigrateChannelRoutes(path string, before func(string) error) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(absolute), RawQuery: "mode=rw&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)"}
	d, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return err
	}
	defer d.Close()
	d.SetMaxOpenConns(1)
	return migrateRoutes(d, before)
}

// Each step releases the writer between batches. A failed swap leaves the
// last committed cursor and live mirrors available for a verified restart.
func migrateRoutes(d *sql.DB, before func(string) error) error {
	plan, err := channelPlan()
	if err != nil {
		return err
	}
	phase := "check"
	for phase != "done" {
		if before != nil {
			if err := before(phase); err != nil {
				return err
			}
		}
		tx, err := d.Begin()
		if err != nil {
			return err
		}
		next, err := plan.step(tx, phase)
		if err != nil {
			tx.Rollback()
			return fmt.Errorf("0035 %s: %w", phase, err)
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		phase = next
	}
	return nil
}

func (plan routePlan) step(tx *sql.Tx, phase string) (string, error) {
	names, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		return "", err
	}
	if err := checkLedger(tx, names); err != nil {
		return "", err
	}
	// Every earlier migration must be recorded, or recording this one would
	// leave a gap that checkLedger rejects on the next start.
	var earlier, applied int
	for _, name := range names {
		if name < routeFile {
			earlier++
		}
	}
	if err := tx.QueryRow("SELECT count(*) FROM schema_migrations WHERE name<?", routeFile).Scan(&applied); err != nil {
		return "", err
	}
	if applied != earlier {
		return "", fmt.Errorf("apply the migrations before %s first", routeFile)
	}
	var legacy, installed bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE name=?),EXISTS(SELECT 1 FROM schema_migrations WHERE name=?)", legacyFile, routeFile).Scan(&legacy, &installed); err != nil {
		return "", err
	}
	if !legacy || (installed && phase != "check") {
		return "", fmt.Errorf("unexpected migration version")
	}

	actual, err := routeSchema(tx)
	if err != nil {
		return "", err
	}
	staged := actual == plan.staged
	if (installed && actual != plan.installed) || (!installed && !staged && actual != plan.legacy) {
		return "", fmt.Errorf("channel schema mismatch, stop and inspect the database")
	}
	if phase == "check" || phase == "swap" {
		if err := verifyRoutes(tx, installed); err != nil {
			return "", err
		}
	}
	if installed {
		return "done", nil
	}
	if !staged {
		if phase != "check" {
			return "", fmt.Errorf("missing staging table")
		}
		if _, err := tx.Exec(plan.setup); err != nil {
			return "", err
		}
		if _, err := tx.Exec(`INSERT INTO route_copy SELECT 1,0,coalesce(max(rowid),0) FROM channel_parts`); err != nil {
			return "", err
		}
	}
	var cursor, ceiling int64
	if err := tx.QueryRow("SELECT cursor,ceiling FROM route_copy WHERE id=1").Scan(&cursor, &ceiling); err != nil {
		return "", err
	}
	if phase == "check" || phase == "swap" {
		if err := verifyCopy(tx, cursor, ceiling); err != nil {
			return "", err
		}
	}
	if cursor < ceiling {
		return "copy", copyBatch(tx, cursor, ceiling)
	}
	if phase != "swap" {
		return "swap", nil
	}
	if _, err := tx.Exec(plan.swap); err != nil {
		return "", err
	}
	if _, err = tx.Exec("INSERT INTO schema_migrations(name) VALUES (?)", routeFile); err != nil {
		return "", err
	}
	var recorded int
	if err := tx.QueryRow("SELECT count(*) FROM schema_migrations WHERE name=?", routeFile).Scan(&recorded); err != nil {
		return "", err
	}
	actual, err = routeSchema(tx)
	if err != nil {
		return "", err
	}
	if recorded != 1 || actual != plan.installed {
		return "", fmt.Errorf("incomplete channel cutover")
	}
	return "done", nil
}
