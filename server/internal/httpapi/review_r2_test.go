package httpapi_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

func assertAllCanariesFenced(t *testing.T, prompt, canary string) {
	t.Helper()
	if !strings.Contains(prompt, canary) {
		t.Fatalf("expected canary %q to appear in prompt, got:\n%s", canary, prompt)
	}
	idx := 0
	for {
		pos := strings.Index(prompt[idx:], canary)
		if pos < 0 {
			break
		}
		abs := idx + pos
		before := prompt[:abs]
		openIdx := strings.LastIndex(before, "<<COTASK_TEXT_")
		if openIdx < 0 {
			t.Fatalf("canary %q at offset %d appears before any fence:\n%s", canary, abs, prompt)
		}
		endLine := strings.Index(prompt[openIdx:], ">>")
		if endLine < 0 {
			t.Fatalf("malformed fence before canary %q", canary)
		}
		openTag := prompt[openIdx : openIdx+endLine]
		// Engine fences open with <<COTASK_TEXT_<hex>\n and close with \nCOTASK_TEXT_<hex>>>.
		closeTag := strings.TrimPrefix(openTag, "<<") + ">>"
		if nl := strings.IndexByte(closeTag, '\n'); nl >= 0 {
			closeTag = closeTag[:nl] + ">>"
		}
		closeBefore := strings.LastIndex(before, closeTag)
		if closeBefore > openIdx {
			t.Fatalf("canary %q at offset %d appears outside fence (%s already closed):\n%s", canary, abs, closeTag, prompt)
		}
		if strings.Index(prompt[abs:], closeTag) < 0 {
			t.Fatalf("fence %s not closed after canary %q", closeTag, canary)
		}
		idx = abs + len(canary)
	}
}

func currentUserID(t *testing.T, c *client) string {
	t.Helper()
	resp, data := c.do(http.MethodGet, "/auth/me", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("auth/me: %d %s", resp.StatusCode, data)
	}
	var u struct{ ID string }
	c.mustJSON(data, &u)
	return u.ID
}

func claimOnRuntime(t *testing.T, c *client, runtimeID string) *claimedJob {
	t.Helper()
	resp, data := c.do(http.MethodPost, "/daemon/runtimes/"+runtimeID+"/tasks/claim", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("claim on %s: %d %s", runtimeID, resp.StatusCode, data)
	}
	var out struct {
		Task *claimedJob `json:"task"`
	}
	c.mustJSON(data, &out)
	return out.Task
}

func TestReviewR2_01_ShellApprovalInvalidatedOnAgentRuntimeSwitch(t *testing.T) {
	srv, st, api := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	owner := f.c

	// Register a second online runtime/daemon owned by the same user.
	resp, data := owner.do(http.MethodPost, "/daemon/register", map[string]any{
		"daemonId": "dmn-2", "deviceName": "Second Host", "cliVersion": "0.0.1",
		"runtimes": []map[string]string{{"provider": "claude", "version": "1.0", "name": "claude-2"}},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("register second daemon: %d %s", resp.StatusCode, data)
	}
	var reg2 struct {
		Runtimes []struct{ ID string } `json:"runtimes"`
	}
	owner.mustJSON(data, &reg2)
	rt2ID := reg2.Runtimes[0].ID

	// Case A: No project repository configured (scratch-only policy).
	resp, data = owner.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":    f.projectID,
		"name":         "Scratch Precheck",
		"instructions": "Run check",
		"mode":         "run_only",
		"agentId":      f.agentID,
		"precheckCmd":  "echo ok",
		"triggers":     []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create scratch shell schedule: %d %s", resp.StatusCode, data)
	}
	var scScratch models.Schedule
	owner.mustJSON(data, &scScratch)

	// Switch the owned agent to the second runtime/daemon via PATCH /agents/{id}.
	resp, data = owner.do(http.MethodPatch, "/agents/"+f.agentID, map[string]any{"runtimeId": rt2ID})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("switch agent runtime: %d %s", resp.StatusCode, data)
	}

	// Tick past next run: must refuse to enqueue exec job on dmn-2.
	if err := api.TickSchedules(t.Context(), scScratch.NextRunAt.Add(time.Minute)); err != nil {
		t.Fatalf("tick after runtime switch: %v", err)
	}
	if j := claimOnRuntime(t, owner, rt2ID); j != nil {
		t.Fatalf("expected no exec job on second runtime after switch, got %+v", j)
	}
	runs, err := st.ListScheduleRuns(t.Context(), scScratch.ID, 5)
	if err != nil || len(runs) != 1 || runs[0].Status != models.RunSkipped {
		t.Fatalf("expected skipped run after runtime switch, got %+v (err=%v)", runs, err)
	}

	// Case B: Identical repo path registered on both dmn-1 and dmn-2.
	sharedRepo := filepath.Join(t.TempDir(), "shared-repo")
	if err := os.MkdirAll(sharedRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, dmn := range []string{"dmn-1", "dmn-2"} {
		resp, data = owner.do(http.MethodPost, "/projects/"+f.projectID+"/repos", map[string]any{
			"daemonId": dmn, "root": sharedRepo, "baseBranch": "main",
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("set repo on %s: %d %s", dmn, resp.StatusCode, data)
		}
	}
	// Approve shell precheck while agent is on rt2 (dmn-2).
	resp, data = owner.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":    f.projectID,
		"name":         "Same Repo Path Precheck",
		"instructions": "Run check",
		"mode":         "run_only",
		"agentId":      f.agentID,
		"precheckCmd":  "test -d .",
		"triggers":     []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create repo shell schedule: %d %s", resp.StatusCode, data)
	}
	var scRepo models.Schedule
	owner.mustJSON(data, &scRepo)

	// Switch agent back to first runtime (dmn-1), which has the identical repo path.
	resp, data = owner.do(http.MethodPatch, "/agents/"+f.agentID, map[string]any{"runtimeId": f.runtimeID})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("switch agent back to rt1: %d %s", resp.StatusCode, data)
	}
	if err := api.TickSchedules(t.Context(), scRepo.NextRunAt.Add(time.Minute)); err != nil {
		t.Fatalf("tick repo schedule after switch: %v", err)
	}
	if j := f.claim(); j != nil {
		t.Fatalf("expected no exec job on first runtime with identical repo path after switch, got %+v", j)
	}
	runs, err = st.ListScheduleRuns(t.Context(), scRepo.ID, 5)
	if err != nil || len(runs) != 1 || runs[0].Status != models.RunSkipped {
		t.Fatalf("expected skipped run for identical-path runtime switch, got %+v (err=%v)", runs, err)
	}
}

func TestReviewR2_02_ScanWorkspaceRespectsDelegateModeAndReadOnlyDirect(t *testing.T) {
	srv, _, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	owner := f.c

	repoDir := t.TempDir()
	resp, data := owner.do(http.MethodPost, "/projects/"+f.projectID+"/repos", map[string]any{
		"daemonId": "dmn-1", "root": repoDir, "baseBranch": "main",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set repo: %d %s", resp.StatusCode, data)
	}

	// Default delegate mode: look-around scan must use private non-repo scratch workDir
	// and explicitly mark ReadOnly so the daemon isolates it in a 0700 scratch dir.
	resp, data = owner.do(http.MethodPost, "/projects/"+f.projectID+"/bot/look-around/run", map[string]any{
		"focus": "stale issues",
	})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("run look-around in delegate mode: %d %s", resp.StatusCode, data)
	}
	job := f.claim()
	if job == nil {
		t.Fatal("expected bot_scan job in delegate mode")
	}
	if job.WorkDir != "" || !job.ReadOnly {
		t.Fatalf("delegate look-around must use empty workDir with ReadOnly=true, got WorkDir=%q ReadOnly=%v", job.WorkDir, job.ReadOnly)
	}
	f.complete(job, "", "")

	// Switch to direct mode: look-around scan receives repoDir with ReadOnly=true.
	resp, data = owner.do(http.MethodPatch, "/projects/"+f.projectID+"/bot/settings", map[string]any{
		"codeWorkMode": "direct",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("switch to direct mode: %d %s", resp.StatusCode, data)
	}
	resp, data = owner.do(http.MethodPost, "/projects/"+f.projectID+"/bot/look-around/run", map[string]any{
		"focus": "code hygiene",
	})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("run look-around in direct mode: %d %s", resp.StatusCode, data)
	}
	jobDirect := f.claim()
	if jobDirect == nil {
		t.Fatal("expected bot_scan job in direct mode")
	}
	if jobDirect.WorkDir != repoDir || !jobDirect.ReadOnly {
		t.Fatalf("direct look-around expected WorkDir=%q ReadOnly=true, got WorkDir=%q ReadOnly=%v", repoDir, jobDirect.WorkDir, jobDirect.ReadOnly)
	}
}

func TestReviewR2_03_AuthorDisplayNameAndMirroredTopicTitleFenced(t *testing.T) {
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	owner := f.c

	const authorCanary = "AUTHOR_CANARY_9911"
	const topicCanary = "TOPIC_CANARY_8822"
	adversary := addTeamMember(t, st, owner.base, owner.team, "adv@example.com", authorCanary, models.RoleMember)

	// 1) Topic chat titled TOPIC_CANARY mirrors a handled reply into Home Channel.
	resp, data := owner.do(http.MethodPost, "/projects/"+f.projectID+"/bot/chats", map[string]any{
		"title":     topicCanary,
		"resultsTo": "channel",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create topic chat: %d %s", resp.StatusCode, data)
	}
	var chat models.BotChat
	owner.mustJSON(data, &chat)

	resp, data = adversary.do(http.MethodPost, "/projects/"+f.projectID+"/channel/messages", map[string]any{
		"text":   "check status",
		"chatId": chat.ID,
	})
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusCreated {
		t.Fatalf("post to topic chat: %d %s", resp.StatusCode, data)
	}
	topicJob := f.claim()
	if topicJob == nil {
		t.Fatal("expected topic chat bot job")
	}
	assertAllCanariesFenced(t, topicJob.Prompt, authorCanary)

	// Deliver handled reply in topic chat -> mirrors "[TOPIC_CANARY]" into Home Channel.
	if code, body := f.deliver(topicJob, "handled", "Topic summary complete."); code != http.StatusOK {
		t.Fatalf("deliver topic reply: %d %s", code, body)
	}
	f.complete(topicJob, "", "")

	// Follow-up Home message wakes Home bot with both mirrored topic title and author display name.
	resp, data = adversary.do(http.MethodPost, "/projects/"+f.projectID+"/channel/messages", map[string]any{
		"text": "follow up in home",
	})
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusCreated {
		t.Fatalf("post to home channel: %d %s", resp.StatusCode, data)
	}
	homeJob := f.claim()
	if homeJob == nil {
		t.Fatal("expected home bot job")
	}
	assertAllCanariesFenced(t, homeJob.Prompt, authorCanary)
	assertAllCanariesFenced(t, homeJob.Prompt, topicCanary)
	f.complete(homeJob, "Handled.", "")

	// 2) Adversary posts in a task room -> Owner prompt must fence AUTHOR_CANARY everywhere.
	task := f.newTask("Check fencing in room", "")
	if firstOwnerJob := f.claim(); firstOwnerJob != nil {
		f.complete(firstOwnerJob, "Ready", "")
	}
	resp, data = adversary.do(http.MethodPost, "/tasks/"+task.ID+"/room/messages", map[string]any{
		"text": "please review this",
	})
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusCreated {
		t.Fatalf("post room message: %d %s", resp.StatusCode, data)
	}
	ownerJob := f.claim()
	if ownerJob == nil {
		t.Fatal("expected owner job after room message")
	}
	assertAllCanariesFenced(t, ownerJob.Prompt, authorCanary)
}

func TestReviewR2_04_StateCategoryTerminalChangeEnforcesCloseGuardAndVersion(t *testing.T) {
	srv, _, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	owner := f.c

	task := f.newTask("Blocked state change", "")
	// Complete initial owner turn so only the wakeup blocks close.
	if j := f.claim(); j != nil {
		f.complete(j, "triaged", "")
	}

	resp, data := owner.do(http.MethodPatch, "/tasks/"+task.ID, map[string]any{
		"waitingNote": "Waiting on external vendor",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set waitingNote: %d %s", resp.StatusCode, data)
	}
	var updated models.Task
	owner.mustJSON(data, &updated)
	versionBefore := updated.Version

	resp, data = owner.do(http.MethodPost, "/tasks/"+task.ID+"/wakeups", map[string]any{
		"at":          time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339),
		"instruction": "check vendor reply",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create wakeup: %d %s", resp.StatusCode, data)
	}
	var wk models.Wakeup
	owner.mustJSON(data, &wk)

	if updated.StateID == nil || *updated.StateID == "" {
		t.Fatal("expected task to have stateId")
	}
	backlogStateID := *updated.StateID

	// Attempt to convert Backlog state category to terminal 'done' while wakeup is active -> 409 with blockers.
	resp, data = owner.do(http.MethodPatch, "/states/"+backlogStateID, map[string]any{
		"category": "done",
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 closing state with active wakeup, got %d %s", resp.StatusCode, data)
	}
	var blockResp struct {
		Error    string   `json:"error"`
		Blockers []string `json:"blockers"`
	}
	owner.mustJSON(data, &blockResp)
	if len(blockResp.Blockers) == 0 {
		t.Fatalf("expected blockers list on 409, got %s", data)
	}

	// Cancel the wakeup, then retry PATCH /states/{id} category -> done.
	resp, _ = owner.do(http.MethodDelete, "/tasks/"+task.ID+"/wakeups/"+wk.ID, nil)
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		t.Fatalf("cancel wakeup: %d", resp.StatusCode)
	}
	resp, data = owner.do(http.MethodPatch, "/states/"+backlogStateID, map[string]any{
		"category": "done",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected state category change to succeed after clearing blockers, got %d %s", resp.StatusCode, data)
	}

	// Task version must have bumped and waitingNote must be cleared.
	resp, data = owner.do(http.MethodGet, "/tasks/"+task.ID, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get task: %d %s", resp.StatusCode, data)
	}
	var after models.Task
	owner.mustJSON(data, &after)
	if after.Version <= versionBefore {
		t.Fatalf("expected version > %d after state category transition, got %d", versionBefore, after.Version)
	}
	if after.WaitingNote != "" {
		t.Fatalf("expected waitingNote cleared after terminal state transition, got %q", after.WaitingNote)
	}

	// Stale expectedVersion must be rejected with 409.
	resp, data = owner.do(http.MethodPatch, "/tasks/"+task.ID, map[string]any{
		"title":           "Stale edit",
		"expectedVersion": versionBefore,
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 for stale expectedVersion %d, got %d %s", versionBefore, resp.StatusCode, data)
	}

	// Ordinary terminal PATCH with explicit non-empty waitingNote must still clear waitingNote.
	resp, data = owner.do(http.MethodPatch, "/tasks/"+task.ID, map[string]any{
		"waitingNote": "Should be cleared on terminal task",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("terminal task patch: %d %s", resp.StatusCode, data)
	}
	var terminalPatched models.Task
	owner.mustJSON(data, &terminalPatched)
	if terminalPatched.WaitingNote != "" {
		t.Fatalf("terminal task patch must unconditionally clear waitingNote, got %q", terminalPatched.WaitingNote)
	}
}

func TestReviewR2_05_SchedulePrecheckBodyExecutionIdempotentUnderFault(t *testing.T) {
	srv, st, api := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	owner := f.c

	// 1) run_only schedule with async shell precheck.
	resp, data := owner.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":    f.projectID,
		"name":         "Fault RunOnly",
		"instructions": "Run digest",
		"mode":         "run_only",
		"agentId":      f.agentID,
		"precheckCmd":  "echo yes",
		"triggers":     []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create run_only schedule: %d %s", resp.StatusCode, data)
	}
	var scRunOnly models.Schedule
	owner.mustJSON(data, &scRunOnly)

	tickAt := scRunOnly.NextRunAt.Add(time.Minute)
	if err := api.TickSchedules(t.Context(), tickAt); err != nil {
		t.Fatalf("initial tick: %v", err)
	}
	job := f.claim()
	if job == nil || job.Kind != "exec" {
		t.Fatalf("expected exec precheck job, got %+v", job)
	}
	f.complete(job, "ok", "")

	// Inject SQLite BEFORE UPDATE trigger aborting schedule_runs completion.
	_, err := st.DB().ExecContext(t.Context(), `
		CREATE TEMP TRIGGER abort_schedule_run_update
		BEFORE UPDATE ON schedule_runs
		WHEN NEW.status IN ('running', 'completed')
		BEGIN
			SELECT RAISE(ABORT, 'injected run completion fault');
		END`)
	if err != nil {
		t.Fatalf("create fault trigger: %v", err)
	}

	if err := api.TickSchedules(t.Context(), tickAt.Add(time.Second)); err == nil {
		t.Fatal("expected TickSchedules to return error when run completion update aborts")
	}
	var schedEventCount int
	if err := st.DB().QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM project_events WHERE project_id = ? AND type = 'schedule'`, f.projectID).Scan(&schedEventCount); err != nil {
		t.Fatal(err)
	}
	if schedEventCount != 0 {
		t.Fatalf("aborted schedule_runs update leaked %d schedule events", schedEventCount)
	}

	// Remove fault trigger and tick again -> exactly 1 schedule event created.
	if _, err := st.DB().ExecContext(t.Context(), `DROP TRIGGER abort_schedule_run_update`); err != nil {
		t.Fatal(err)
	}
	if err := api.TickSchedules(t.Context(), tickAt.Add(2*time.Second)); err != nil {
		t.Fatalf("recovery tick: %v", err)
	}
	if err := st.DB().QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM project_events WHERE project_id = ? AND type = 'schedule'`, f.projectID).Scan(&schedEventCount); err != nil {
		t.Fatal(err)
	}
	if schedEventCount != 1 {
		t.Fatalf("expected exactly 1 schedule event after recovery, got %d", schedEventCount)
	}
	if j := f.claim(); j != nil {
		f.complete(j, "Digest complete.", "")
	}

	// 2) create_task schedule with the same fault probe.
	resp, data = owner.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":    f.projectID,
		"name":         "Fault CreateTask",
		"instructions": "Build weekly item",
		"mode":         "create_task",
		"agentId":      f.agentID,
		"precheckCmd":  "echo yes",
		"triggers":     []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create create_task schedule: %d %s", resp.StatusCode, data)
	}
	var scTask models.Schedule
	owner.mustJSON(data, &scTask)

	tickAt2 := scTask.NextRunAt.Add(time.Minute)
	if err := api.TickSchedules(t.Context(), tickAt2); err != nil {
		t.Fatalf("tick create_task schedule: %v", err)
	}
	job2 := f.claim()
	if job2 == nil || job2.Kind != "exec" {
		t.Fatalf("expected exec precheck job 2, got %+v", job2)
	}
	f.complete(job2, "ok", "")

	_, err = st.DB().ExecContext(t.Context(), `
		CREATE TEMP TRIGGER abort_schedule_run_update2
		BEFORE UPDATE ON schedule_runs
		WHEN NEW.status IN ('running', 'completed')
		BEGIN
			SELECT RAISE(ABORT, 'injected task run fault');
		END`)
	if err != nil {
		t.Fatal(err)
	}
	if err := api.TickSchedules(t.Context(), tickAt2.Add(time.Second)); err == nil {
		t.Fatal("expected error when create_task run completion update aborts")
	}
	var taskCount int
	if err := st.DB().QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM tasks WHERE project_id = ? AND title LIKE 'Fault CreateTask%'`, f.projectID).Scan(&taskCount); err != nil {
		t.Fatal(err)
	}
	if taskCount != 0 {
		t.Fatalf("aborted create_task run leaked %d tasks", taskCount)
	}

	if _, err := st.DB().ExecContext(t.Context(), `DROP TRIGGER abort_schedule_run_update2`); err != nil {
		t.Fatal(err)
	}
	if err := api.TickSchedules(t.Context(), tickAt2.Add(2*time.Second)); err != nil {
		t.Fatalf("recovery tick create_task: %v", err)
	}
	if err := st.DB().QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM tasks WHERE project_id = ? AND title LIKE 'Fault CreateTask%'`, f.projectID).Scan(&taskCount); err != nil {
		t.Fatal(err)
	}
	if taskCount != 1 {
		t.Fatalf("expected exactly 1 task after recovery, got %d", taskCount)
	}
}

func TestReviewR2_06_MailDestinationContradictionAndAtomicReplyRollback(t *testing.T) {
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	owner := f.c

	resp, data := owner.do(http.MethodPost, "/projects", map[string]any{"name": "Beta", "key": "BET"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create project B: %d %s", resp.StatusCode, data)
	}
	var projB models.Project
	owner.mustJSON(data, &projB)
	resp, data = owner.do(http.MethodPatch, "/projects/"+projB.ID, map[string]any{"botAgentId": f.agentID})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set bot B: %d %s", resp.StatusCode, data)
	}
	taskA := f.newTask("Mail target task", "")
	if j := f.claim(); j != nil {
		f.complete(j, "Digest complete.", "")
	}

	// 1) Reject contradictory toTaskId + toChatId with 400.
	resp, data = owner.do(http.MethodPost, "/mail", map[string]any{
		"kind":        "question",
		"toProjectId": f.projectID,
		"toTaskId":    taskA.ID,
		"toChatId":    "new",
		"subject":     "Ambiguous destination",
		"body":        "Which target?",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for contradictory toTaskId + toChatId, got %d %s", resp.StatusCode, data)
	}

	// 2) Send a question from Project A bot to Project B bot.
	resp, _ = owner.do(http.MethodPost, "/projects/"+f.projectID+"/channel/messages", map[string]any{"text": "ask beta"})
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusCreated {
		t.Fatalf("wake bot A: %d", resp.StatusCode)
	}
	botAJob := f.claim()
	if botAJob == nil {
		t.Fatal("expected bot A job")
	}
	botA := &client{t: t, base: owner.base, token: owner.token, team: owner.team, turn: botAJob.Env["COTASK_TURN_TOKEN"]}
	resp, data = botA.do(http.MethodPost, "/mail", map[string]any{
		"kind":        "question",
		"toProjectId": projB.ID,
		"subject":     "Need release date",
		"body":        "When do we ship?",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("send question mail: %d %s", resp.StatusCode, data)
	}
	var mail models.AgentMail
	owner.mustJSON(data, &mail)
	f.complete(botAJob, "", "")

	// Inject a trigger aborting notice insertion into project_events during reply.
	_, err := st.DB().ExecContext(t.Context(), `
		CREATE TEMP TRIGGER abort_mail_reply_notice
		BEFORE INSERT ON project_events
		WHEN NEW.type = 'notice'
		BEGIN
			SELECT RAISE(ABORT, 'injected notice insert failure');
		END`)
	if err != nil {
		t.Fatal(err)
	}

	// Reply must fail 500 and roll back both the reply row and mail status.
	resp, data = owner.do(http.MethodPost, "/mail/"+mail.ID+"/reply", map[string]any{
		"body": "Friday at noon.",
	})
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("expected 500 when reply notice fails, got %d %s", resp.StatusCode, data)
	}
	got, err := st.GetAgentMail(t.Context(), owner.team, mail.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "open" || len(got.Replies) != 0 {
		t.Fatalf("failed reply must roll back atomically, got status=%s replies=%d", got.Status, len(got.Replies))
	}

	// Drop trigger and retry -> 200, replied, notice persisted.
	if _, err := st.DB().ExecContext(t.Context(), `DROP TRIGGER abort_mail_reply_notice`); err != nil {
		t.Fatal(err)
	}
	resp, data = owner.do(http.MethodPost, "/mail/"+mail.ID+"/reply", map[string]any{
		"body": "Friday at noon.",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("retry reply after fault cleared: %d %s", resp.StatusCode, data)
	}
	got, err = st.GetAgentMail(t.Context(), owner.team, mail.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "replied" || len(got.Replies) != 1 {
		t.Fatalf("expected replied mail with 1 reply, got status=%s replies=%d", got.Status, len(got.Replies))
	}
}

func TestReviewR2_07_GitHubWebhookFailedDeliveryAbortsAndAllowsRetry(t *testing.T) {
	const ghSecret = "whsec-r2-test"
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{GitHubSecret: ghSecret})
	f := newTableFixtureOn(t, srv)
	owner := f.c

	if err := st.UpsertInstallation(t.Context(), store.InstallationInput{ID: 7701, Account: "acme", AccountType: "Organization"}); err != nil {
		t.Fatal(err)
	}
	if err := st.ClaimInstallation(t.Context(), 7701, owner.team); err != nil {
		t.Fatal(err)
	}

	task := f.newTask("PR webhook durability", "")
	if j := f.claim(); j != nil {
		f.complete(j, "Digest complete.", "")
	}
	resp, data := owner.do(http.MethodPost, "/tasks/"+task.ID+"/pull-requests", map[string]any{
		"url": "https://github.com/acme/repo/pull/42",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("link PR: %d %s", resp.StatusCode, data)
	}
	resp, data = owner.do(http.MethodPost, "/tasks/"+task.ID+"/watch-pr", map[string]any{
		"prNumber": 42, "repo": "acme/repo",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("watch PR: %d %s", resp.StatusCode, data)
	}

	payload := map[string]any{
		"action":       "submitted",
		"installation": map[string]any{"id": 7701},
		"repository":   map[string]any{"full_name": "acme/repo"},
		"pull_request": map[string]any{"number": 42},
		"review": map[string]any{
			"state":    "changes_requested",
			"body":     "Please add tests.",
			"html_url": "https://github.com/acme/repo/pull/42#pullrequestreview-1",
			"user":     map[string]any{"login": "stranger"},
		},
	}

	// Inject transient failure on room_events insert.
	_, err := st.DB().ExecContext(t.Context(), `
		CREATE TEMP TRIGGER abort_gh_room_event
		BEFORE INSERT ON room_events
		WHEN NEW.type = 'pull_request'
		BEGIN
			SELECT RAISE(ABORT, 'transient room insert fault');
		END`)
	if err != nil {
		t.Fatal(err)
	}

	// First attempt must return 500 and abort the pending delivery record.
	code, body := sendSignedWebhookWithDelivery(t, owner.base, ghSecret, "pull_request_review", "del-r2-07", payload)
	if code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on failed webhook processing, got %d %s", code, body)
	}

	// Remove fault trigger and resend the exact same delivery ID -> 200 ok (not duplicate).
	if _, err := st.DB().ExecContext(t.Context(), `DROP TRIGGER abort_gh_room_event`); err != nil {
		t.Fatal(err)
	}
	code, body = sendSignedWebhookWithDelivery(t, owner.base, ghSecret, "pull_request_review", "del-r2-07", payload)
	if code != http.StatusOK || !strings.Contains(string(body), `"ok"`) {
		t.Fatalf("expected retry of aborted delivery to process cleanly with status ok, got %d %s", code, body)
	}

	// Third send of the already-processed delivery ID -> 200 duplicate.
	code, body = sendSignedWebhookWithDelivery(t, owner.base, ghSecret, "pull_request_review", "del-r2-07", payload)
	if code != http.StatusOK || !strings.Contains(string(body), `"duplicate"`) {
		t.Fatalf("expected duplicate suppression after processed delivery, got %d %s", code, body)
	}
}

func TestReviewR2_08_PrecheckLateCompletionMidFlightEditAndConcurrencyCap(t *testing.T) {
	srv, st, api := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	owner := f.c

	// 1) Late completion after deadline must skip body execution.
	resp, data := owner.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":          f.projectID,
		"name":               "Late Precheck",
		"instructions":       "Run late check",
		"mode":               "run_only",
		"agentId":            f.agentID,
		"precheckCmd":        "echo ok",
		"precheckTimeoutSec": 5,
		"triggers":           []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create late schedule: %d %s", resp.StatusCode, data)
	}
	var scLate models.Schedule
	owner.mustJSON(data, &scLate)

	tickAt := scLate.NextRunAt.Add(time.Minute)
	if err := api.TickSchedules(t.Context(), tickAt); err != nil {
		t.Fatal(err)
	}
	jobLate := f.claim()
	if jobLate == nil || jobLate.TimeoutSec != 5 {
		t.Fatalf("expected exec job with TimeoutSec=5, got %+v", jobLate)
	}
	lateTime := tickAt.Add(30 * time.Second).UTC().Format(time.RFC3339Nano)
	if _, err := st.DB().ExecContext(t.Context(),
		`UPDATE agent_tasks SET status = 'completed', output = 'ok', completed_at = ? WHERE id = ?`, lateTime, jobLate.ID); err != nil {
		t.Fatal(err)
	}
	if err := api.TickSchedules(t.Context(), tickAt.Add(31*time.Second)); err != nil {
		t.Fatal(err)
	}
	runs, err := st.ListScheduleRuns(t.Context(), scLate.ID, 5)
	if err != nil || len(runs) != 1 || runs[0].Status != models.RunSkipped || !strings.Contains(runs[0].Reason, "timed out") {
		t.Fatalf("expected late precheck completion to be skipped as timed out, got %+v", runs)
	}

	// 2) Mid-flight schedule edit invalidates completed precheck.
	resp, data = owner.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":    f.projectID,
		"name":         "Midflight Edit",
		"instructions": "Original instructions",
		"mode":         "run_only",
		"agentId":      f.agentID,
		"precheckCmd":  "echo ok",
		"triggers":     []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create midflight schedule: %d %s", resp.StatusCode, data)
	}
	var scMid models.Schedule
	owner.mustJSON(data, &scMid)

	tickMid := scMid.NextRunAt.Add(time.Minute)
	if err := api.TickSchedules(t.Context(), tickMid); err != nil {
		t.Fatal(err)
	}
	jobMid := f.claim()
	if jobMid == nil {
		t.Fatal("expected midflight exec job")
	}
	resp, data = owner.do(http.MethodPatch, "/schedules/"+scMid.ID, map[string]any{
		"instructions": "Changed instructions mid-flight",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("edit midflight schedule: %d %s", resp.StatusCode, data)
	}
	earlyTime := tickMid.Add(time.Second).UTC().Format(time.RFC3339Nano)
	if _, err := st.DB().ExecContext(t.Context(),
		`UPDATE agent_tasks SET status = 'completed', output = 'ok', completed_at = ? WHERE id = ?`, earlyTime, jobMid.ID); err != nil {
		t.Fatal(err)
	}
	if err := api.TickSchedules(t.Context(), tickMid.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	runs, err = st.ListScheduleRuns(t.Context(), scMid.ID, 5)
	if err != nil || len(runs) != 1 || runs[0].Status != models.RunSkipped {
		t.Fatalf("expected mid-flight edited schedule run to skip cleanly, got %+v", runs)
	}

	// 3) Per-runtime concurrency cap (max 2 active exec prechecks per runtime).
	var capSchedules []models.Schedule
	for i := 0; i < 3; i++ {
		resp, data = owner.do(http.MethodPost, "/schedules", map[string]any{
			"projectId":    f.projectID,
			"name":         "Cap " + string(rune('A'+i)),
			"instructions": "Check cap",
			"mode":         "run_only",
			"agentId":      f.agentID,
			"precheckCmd":  "echo cap",
			"triggers":     []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create cap schedule %d: %d %s", i, resp.StatusCode, data)
		}
		var sc models.Schedule
		owner.mustJSON(data, &sc)
		capSchedules = append(capSchedules, sc)
	}
	tickCap := capSchedules[0].NextRunAt.Add(time.Minute)
	if err := api.TickSchedules(t.Context(), tickCap); err != nil {
		t.Fatal(err)
	}
	var activeExecs int
	if err := st.DB().QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM agent_tasks WHERE runtime_id = ? AND kind = 'exec' AND status IN ('queued', 'dispatched', 'running')`,
		f.runtimeID).Scan(&activeExecs); err != nil {
		t.Fatal(err)
	}
	if activeExecs != 2 {
		t.Fatalf("expected concurrency cap of 2 active exec jobs, got %d", activeExecs)
	}
	skippedBusy := 0
	for _, sc := range capSchedules {
		rs, _ := st.ListScheduleRuns(t.Context(), sc.ID, 5)
		if len(rs) == 1 && rs[0].Status == models.RunSkipped && strings.Contains(rs[0].Reason, "concurrency limit") {
			skippedBusy++
		}
	}
	if skippedBusy != 1 {
		t.Fatalf("expected exactly 1 schedule skipped for concurrency limit, got %d", skippedBusy)
	}
}

func TestReviewR2_09_ImplicitTopicCompletionMirrorsToHomeAndRespectsQuiet(t *testing.T) {
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	owner := f.c

	// 1) run_only schedule with runsIn=new_chat and resultsTo=channel; bot finishes
	// with plain text output without calling /deliver.
	resp, data := owner.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":    f.projectID,
		"name":         "Implicit Mirror",
		"instructions": "Summarize metrics",
		"mode":         "run_only",
		"runsIn":       "new_chat",
		"resultsTo":    "channel",
		"triggers":     []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create schedule: %d %s", resp.StatusCode, data)
	}
	var scMirror models.Schedule
	owner.mustJSON(data, &scMirror)
	resp, data = owner.do(http.MethodPost, "/schedules/"+scMirror.ID+"/run", nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("run schedule: %d %s", resp.StatusCode, data)
	}
	job := f.claim()
	if job == nil {
		t.Fatal("expected bot job for new_chat schedule")
	}
	// Complete with plain text (no explicit /deliver call).
	f.complete(job, "Implicit topic digest: all metrics green.", "")

	// Home Channel must contain the mirrored reply.
	resp, data = owner.do(http.MethodGet, "/projects/"+f.projectID+"/channel", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get home channel: %d %s", resp.StatusCode, data)
	}
	if !strings.Contains(string(data), "Implicit topic digest: all metrics green.") {
		t.Fatalf("expected implicit topic completion to mirror into Home Channel, got: %s", data)
	}

	// 2) run_only schedule with runsIn=channel and resultsTo=none; implicit plain
	// text completion must suppress visible Home Channel message and record quiet.
	resp, data = owner.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":    f.projectID,
		"name":         "Implicit Quiet",
		"instructions": "Background check",
		"mode":         "run_only",
		"runsIn":       "channel",
		"resultsTo":    "none",
		"triggers":     []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create quiet schedule: %d %s", resp.StatusCode, data)
	}
	var scQuiet models.Schedule
	owner.mustJSON(data, &scQuiet)
	resp, data = owner.do(http.MethodPost, "/schedules/"+scQuiet.ID+"/run", nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("run quiet schedule: %d %s", resp.StatusCode, data)
	}
	jobQuiet := f.claim()
	if jobQuiet == nil {
		t.Fatal("expected bot job for quiet home schedule")
	}
	const hiddenOutput = "HIDDEN_QUIET_OUTPUT_7744"
	f.complete(jobQuiet, hiddenOutput, "")

	var visibleCount int
	if err := st.DB().QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM project_events WHERE project_id = ? AND chat_id IS NULL AND type = 'message' AND payload LIKE ?`,
		f.projectID, "%"+hiddenOutput+"%").Scan(&visibleCount); err != nil {
		t.Fatal(err)
	}
	if visibleCount != 0 {
		t.Fatalf("expected resultsTo=none implicit completion to publish 0 visible messages, got %d", visibleCount)
	}
}

func TestReviewR2_10_LarkSharedAgentAmbiguousFailClosedAndNoNameFallback(t *testing.T) {
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	owner := f.c
	ownerID := currentUserID(t, owner)

	resp, data := owner.do(http.MethodPost, "/projects", map[string]any{"name": "Shared Two", "key": "SH2"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create project B: %d %s", resp.StatusCode, data)
	}
	var projB models.Project
	owner.mustJSON(data, &projB)
	resp, data = owner.do(http.MethodPatch, "/projects/"+projB.ID, map[string]any{"botAgentId": f.agentID})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bind shared bot on project B: %d %s", resp.StatusCode, data)
	}

	for _, pid := range []string{f.projectID, projB.ID} {
		resp, data = owner.do(http.MethodPost, "/projects/"+pid+"/bot/muted-threads", map[string]any{
			"source": "lark", "externalChatId": "oc_r2_10", "threadId": "th_r2_10", "reason": "leave thread",
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("mute thread on %s: %d %s", pid, resp.StatusCode, data)
		}
	}

	postLark := func(appID, eventID, text string, mentions []map[string]any) {
		contentBytes, _ := json.Marshal(map[string]string{"text": text})
		body := map[string]any{
			"schema": "2.0",
			"header": map[string]any{
				"event_id":   eventID,
				"event_type": "im.message.receive_v1",
				"app_id":     appID,
			},
			"event": map[string]any{
				"message": map[string]any{
					"chat_id":      "oc_r2_10",
					"thread_id":    "th_r2_10",
					"message_type": "text",
					"content":      string(contentBytes),
					"mentions":     mentions,
				},
			},
		}
		raw, _ := json.Marshal(body)
		r, err := http.Post(srv.URL+"/api/lark/events", "application/json", strings.NewReader(string(raw)))
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusOK {
			t.Fatalf("lark webhook %s: %d", eventID, r.StatusCode)
		}
	}

	// 1) Unpinned shared-agent binding (project_id = NULL) must fail closed and
	// never unmute either project.
	if _, err := st.CreateLarkBinding(t.Context(), ownerID, owner.team, store.LarkBindingInput{
		Name: "Cotask Bot", AppID: "cli_ambiguous", AppSecretEncrypted: []byte("enc"),
		VerificationToken: "vt1", BotOpenID: "ou_exact_bot", Region: "feishu", AgentID: &f.agentID,
	}); err != nil {
		t.Fatal(err)
	}
	postLark("cli_ambiguous", "ev-amb-1", "@_user_1 wake up", []map[string]any{
		{"key": "@_user_1", "name": "Cotask Bot", "id": map[string]any{"open_id": "ou_exact_bot"}},
	})
	if m, _ := st.IsLarkThreadMutedForProject(t.Context(), owner.team, f.projectID, "oc_r2_10", "th_r2_10"); !m {
		t.Fatal("ambiguous shared-agent binding must not unmute project A")
	}
	if m, _ := st.IsLarkThreadMutedForProject(t.Context(), owner.team, projB.ID, "oc_r2_10", "th_r2_10"); !m {
		t.Fatal("ambiguous shared-agent binding must not unmute project B")
	}
	if j := f.claim(); j != nil {
		t.Fatalf("ambiguous muted thread must not enqueue job, got %+v", j)
	}

	// 2) Pinned binding with empty BotOpenID must not unmute by display-name fallback.
	if _, err := st.CreateLarkBinding(t.Context(), ownerID, owner.team, store.LarkBindingInput{
		Name: "Cotask Bot", AppID: "cli_no_openid", AppSecretEncrypted: []byte("enc"),
		VerificationToken: "vt2", BotOpenID: "", Region: "feishu", AgentID: &f.agentID, ProjectID: &f.projectID,
	}); err != nil {
		t.Fatal(err)
	}
	postLark("cli_no_openid", "ev-noname-1", "@_user_1 wake up", []map[string]any{
		{"key": "@_user_1", "name": "Cotask Bot", "id": map[string]any{"open_id": "ou_spoof"}},
	})
	if m, _ := st.IsLarkThreadMutedForProject(t.Context(), owner.team, f.projectID, "oc_r2_10", "th_r2_10"); !m {
		t.Fatal("empty BotOpenID must not fall back to display name matching")
	}

	// 3) Pinned binding with verified BotOpenID unmutes only its pinned project (A),
	// leaving Project B's mute intact.
	if _, err := st.CreateLarkBinding(t.Context(), ownerID, owner.team, store.LarkBindingInput{
		Name: "Cotask Bot", AppID: "cli_pinned_a", AppSecretEncrypted: []byte("enc"),
		VerificationToken: "vt3", BotOpenID: "ou_exact_bot", Region: "feishu", AgentID: &f.agentID, ProjectID: &f.projectID,
	}); err != nil {
		t.Fatal(err)
	}
	postLark("cli_pinned_a", "ev-pin-a-1", "@_user_1 resume project A", []map[string]any{
		{"key": "@_user_1", "name": "Cotask Bot", "id": map[string]any{"open_id": "ou_exact_bot"}},
	})
	if m, _ := st.IsLarkThreadMutedForProject(t.Context(), owner.team, f.projectID, "oc_r2_10", "th_r2_10"); m {
		t.Fatal("pinned project A should have been unmuted by verified BotOpenID mention")
	}
	if m, _ := st.IsLarkThreadMutedForProject(t.Context(), owner.team, projB.ID, "oc_r2_10", "th_r2_10"); !m {
		t.Fatal("project B mute must remain intact when project A is unmuted")
	}
	if j := f.claim(); j == nil {
		t.Fatal("expected chat job after verified pinned unmute")
	}
}

func TestReviewR2_11_RunOnlyShellPrecheckClearedInSinglePatch(t *testing.T) {
	srv, _, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	owner := f.c

	resp, data := owner.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":    f.projectID,
		"name":         "Clearable Shell",
		"instructions": "Run triage",
		"mode":         "run_only",
		"agentId":      f.agentID,
		"precheckCmd":  "echo ok",
		"triggers":     []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create run_only shell schedule: %d %s", resp.StatusCode, data)
	}
	var sc models.Schedule
	owner.mustJSON(data, &sc)
	if sc.AgentID == nil || *sc.AgentID != f.agentID {
		t.Fatalf("expected agentId=%s, got %+v", f.agentID, sc.AgentID)
	}

	resp, data = owner.do(http.MethodPatch, "/schedules/"+sc.ID, map[string]any{
		"precheckCmd": "",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 clearing run_only shell precheck in one PATCH, got %d %s", resp.StatusCode, data)
	}
	var updated models.Schedule
	owner.mustJSON(data, &updated)
	if updated.PrecheckCmd != "" || updated.AgentID != nil {
		t.Fatalf("expected empty precheckCmd and nil agentId, got cmd=%q agentId=%v", updated.PrecheckCmd, updated.AgentID)
	}
}
