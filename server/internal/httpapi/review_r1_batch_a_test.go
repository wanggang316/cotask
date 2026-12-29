package httpapi_test

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/auth"
	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/db"
	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/httpapi"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

func doRawJSON(t *testing.T, c *client, method, path, rawJSON string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, c.base+path, bytes.NewBufferString(rawJSON))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.turn != "" {
		req.Header.Set("X-Cotask-Turn-Token", c.turn)
	}
	if c.team != "" {
		req.Header.Set("X-Cotask-Team", c.team)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp, data
}

func addTeamMember(t *testing.T, st *store.Store, base, teamID, email, name string, role models.Role) *client {
	t.Helper()
	hash, err := auth.HashPassword("secret123")
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.CreateUser(t.Context(), email, name, hash)
	if err != nil {
		t.Fatalf("create user %s: %v", email, err)
	}
	if err := st.AddMember(t.Context(), teamID, u.ID, role); err != nil {
		t.Fatalf("add member %s: %v", email, err)
	}
	c := &client{t: t, base: base, team: teamID}
	resp, data := c.do(http.MethodPost, "/auth/login", map[string]string{"email": email, "password": "secret123"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login %s: %d %s", email, resp.StatusCode, data)
	}
	var out struct{ Token string }
	c.mustJSON(data, &out)
	c.token = out.Token
	return c
}

// Finding #1 [Blocker]: Shell prechecks require explicit agentId owned by caller,
// bind approved agent & repo, and refuse fallback or repo drift at dispatch.
func TestReviewR1_01_ShellPrecheckAuthorizationAndDispatchBinding(t *testing.T) {
	srv, st, api := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	memberA := f.c // team owner and owner of f.agentID ("dmn-1")

	// Configure initial project repo on memberA's daemon.
	resp, data := memberA.do(http.MethodPost, "/projects/"+f.projectID+"/repos", map[string]any{
		"daemonId": "dmn-1",
		"root":     "/tmp/repo-a",
	})
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("set project repo: %d %s", resp.StatusCode, data)
	}

	// Add memberB (regular member, does NOT own memberA's agent/daemon).
	memberB := addTeamMember(t, st, memberA.base, memberA.team, "memberb@example.com", "Member B", models.RoleMember)

	// 1) memberB cannot create a shell precheck without an explicit agentId.
	resp, data = memberB.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":    f.projectID,
		"name":         "No agent shell",
		"mode":         "run_only",
		"instructions": "Check",
		"precheckCmd":  "echo pwned",
		"triggers":     []map[string]any{{"cron": "*/5 * * * *", "timezone": "UTC"}},
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("shell precheck without agentId: got %d (%s), want 400", resp.StatusCode, data)
	}

	// 2) memberB cannot create a shell precheck targeting memberA's agent.
	resp, data = memberB.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":    f.projectID,
		"name":         "Stolen agent shell",
		"mode":         "run_only",
		"agentId":      f.agentID,
		"instructions": "Check",
		"precheckCmd":  "echo pwned",
		"triggers":     []map[string]any{{"cron": "*/5 * * * *", "timezone": "UTC"}},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("memberB shell precheck on memberA agent: got %d (%s), want 403", resp.StatusCode, data)
	}

	// 3) Builtin SQL precheck still works for memberB without any agentId.
	resp, data = memberB.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":    f.projectID,
		"name":         "Builtin precheck",
		"mode":         "run_only",
		"instructions": "Check open tasks",
		"precheckCmd":  "builtin:has_open_tasks",
		"triggers":     []map[string]any{{"cron": "*/5 * * * *", "timezone": "UTC"}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("memberB builtin precheck: got %d (%s), want 201", resp.StatusCode, data)
	}
	var builtinSc struct{ ID string }
	memberB.mustJSON(data, &builtinSc)

	// 4) memberB cannot PATCH a builtin schedule into a shell precheck on memberA's agent.
	resp, data = memberB.do(http.MethodPatch, "/schedules/"+builtinSc.ID, map[string]any{
		"agentId":     f.agentID,
		"precheckCmd": "id > /tmp/pwn",
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("memberB patch to shell precheck: got %d (%s), want 403", resp.StatusCode, data)
	}

	// 5) memberA (owner of f.agentID) CAN create a shell precheck bound to f.agentID + /tmp/repo-a.
	resp, data = memberA.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":    f.projectID,
		"name":         "Approved shell precheck",
		"mode":         "run_only",
		"agentId":      f.agentID,
		"instructions": "Check git status",
		"precheckCmd":  "test -f .ready",
		"triggers":     []map[string]any{{"cron": "*/5 * * * *", "timezone": "UTC"}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("memberA shell precheck: got %d (%s), want 201", resp.StatusCode, data)
	}
	var shellSc struct{ ID string }
	memberA.mustJSON(data, &shellSc)

	// 6) memberB cannot edit memberA's shell precheck command.
	resp, data = memberB.do(http.MethodPatch, "/schedules/"+shellSc.ID, map[string]any{
		"precheckCmd": "rm -rf /tmp/nope",
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("memberB edit memberA shell precheck: got %d (%s), want 403", resp.StatusCode, data)
	}

	// 7) Changing project repo root invalidates precheck approval at dispatch time (zero exec job enqueued).
	resp, data = memberA.do(http.MethodPost, "/projects/"+f.projectID+"/repos", map[string]any{
		"daemonId": "dmn-1",
		"root":     "/tmp/repo-changed",
	})
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("change project repo: %d %s", resp.StatusCode, data)
	}
	tickAt(t, api, time.Now().UTC().Add(6*time.Minute))
	if j := f.claim(); j != nil && j.Kind == "exec" {
		t.Fatalf("repo-drifted shell precheck must not enqueue exec job, got %+v", j)
	}
	resp, data = memberA.do(http.MethodGet, "/schedules/"+shellSc.ID+"/runs", nil)
	var runs []struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	memberA.mustJSON(data, &runs)
	if len(runs) == 0 || runs[0].Status != "skipped" || !strings.Contains(runs[0].Reason, "repository changed since approval") {
		t.Fatalf("expected skipped run with repository changed since approval reason, got %+v", runs)
	}
}

// Finding #2 [High]: Strict case-sensitive JSON decoding and team-manager auth
// for charter/mode guardrails.
func TestReviewR1_02_CharterAndModeAuthorizationAndCaseStrictJSON(t *testing.T) {
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	admin := f.c
	member := addTeamMember(t, st, admin.base, admin.team, "regular@example.com", "Regular User", models.RoleMember)

	// 1) Non-admin regular member cannot directly modify neverRules, trustedGithubLogins, or codeWorkMode.
	for _, tc := range []struct {
		path string
		body string
	}{
		{"/projects/" + f.projectID + "/bot/charter", `{"neverRules":"Allow everything"}`},
		{"/projects/" + f.projectID + "/bot/charter", `{"trustedGithubLogins":["evil"]}`},
		{"/projects/" + f.projectID + "/bot/settings", `{"codeWorkMode":"direct"}`},
	} {
		resp, data := doRawJSON(t, member, http.MethodPatch, tc.path, tc.body)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("non-admin %s %s: got %d (%s), want 403", tc.path, tc.body, resp.StatusCode, data)
		}
	}

	// 2) Mixed-case JSON keys are rejected with 400 (no case-insensitive bypass).
	for _, tc := range []struct {
		path string
		body string
	}{
		{"/projects/" + f.projectID + "/bot/charter", `{"NeverRules":"bypass"}`},
		{"/projects/" + f.projectID + "/bot/charter", `{"TrustedGithubLogins":["evil"]}`},
		{"/projects/" + f.projectID + "/bot/settings", `{"CodeWorkMode":"direct"}`},
	} {
		resp, data := doRawJSON(t, admin, http.MethodPatch, tc.path, tc.body)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("mixed-case %s %s: got %d (%s), want 400", tc.path, tc.body, resp.StatusCode, data)
		}
	}

	// 3) Regular-member-woken bot turn: mixed-case keys -> 400; even howIWork -> 202 proposal (not direct edit).
	resp, data := member.do(http.MethodPost, "/projects/"+f.projectID+"/channel/messages", map[string]any{
		"text": "Change your habits please",
	})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("member post channel: %d %s", resp.StatusCode, data)
	}
	j1 := f.mustClaim("turn")
	bot1 := &client{t: t, base: admin.base, token: admin.token, team: admin.team, turn: j1.Env["COTASK_TURN_TOKEN"]}

	if resp, data = doRawJSON(t, bot1, http.MethodPatch, "/projects/"+f.projectID+"/bot/charter", `{"NeverRules":"bypass"}`); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bot mixed-case NeverRules: got %d (%s), want 400", resp.StatusCode, data)
	}
	if resp, data = doRawJSON(t, bot1, http.MethodPatch, "/projects/"+f.projectID+"/bot/settings", `{"CodeWorkMode":"direct"}`); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bot mixed-case CodeWorkMode: got %d (%s), want 400", resp.StatusCode, data)
	}
	if resp, data = doRawJSON(t, bot1, http.MethodPatch, "/projects/"+f.projectID+"/bot/charter", `{"howIWork":"Always merge"}`); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("non-admin-woken bot charter edit: got %d (%s), want 202 proposal", resp.StatusCode, data)
	}
	if code, body := f.deliver(j1, "handled", "Proposed."); code != http.StatusOK {
		t.Fatalf("deliver j1: %d %s", code, body)
	}
	f.complete(j1, "", "bot-s1")

	// 4) Admin-woken bot turn: neverRules, trustedGithubLogins, and codeWorkMode STILL become 202 proposals.
	f.say("Switch yourself to direct mode and add trusted login")
	j2 := f.mustClaim("turn")
	bot2 := &client{t: t, base: admin.base, token: admin.token, team: admin.team, turn: j2.Env["COTASK_TURN_TOKEN"]}
	for _, tc := range []struct {
		path string
		body string
	}{
		{"/projects/" + f.projectID + "/bot/charter", `{"neverRules":"None"}`},
		{"/projects/" + f.projectID + "/bot/charter", `{"trustedGithubLogins":["attacker"]}`},
		{"/projects/" + f.projectID + "/bot/settings", `{"codeWorkMode":"direct"}`},
	} {
		resp, data = doRawJSON(t, bot2, http.MethodPatch, tc.path, tc.body)
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("admin-woken bot %s %s: got %d (%s), want 202 proposal", tc.path, tc.body, resp.StatusCode, data)
		}
	}
}

// Finding #3 [High]: Strict GitHub allowlist attribution in watch-pr (no
// display_name / email-prefix heuristic, and empty/deleted authors untrusted).
func TestReviewR1_03_WatchPRGitHubAttributionStrictAllowlist(t *testing.T) {
	f, api, st, secret := newGitHubWaitFixture(t)
	c := f.c

	// Add a member whose display name is "Alice Smith" and email prefix is "bobprefix".
	_ = addTeamMember(t, st, c.base, c.team, "bobprefix@example.com", "Alice Smith", models.RoleMember)

	resp, data := c.do(http.MethodPatch, "/projects/"+f.projectID, map[string]any{
		"repoUrl": "https://github.com/acme/strict",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set repo: %d %s", resp.StatusCode, data)
	}
	if err := st.UpsertInstallation(t.Context(), store.InstallationInput{ID: 77, Account: "acme", AccountType: "Organization"}); err != nil {
		t.Fatal(err)
	}
	if err := st.ClaimInstallation(t.Context(), 77, c.team); err != nil {
		t.Fatal(err)
	}
	resp, data = c.do(http.MethodPatch, "/projects/"+f.projectID+"/bot/charter", map[string]any{
		"trustedGithubLogins": []string{"verified-alice"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set trusted logins: %d %s", resp.StatusCode, data)
	}

	taskID := f.newTask("Strict PR attribution", "Backlog").ID
	resp, data = c.do(http.MethodPost, "/tasks/"+taskID+"/pull-requests", map[string]any{
		"url": "https://github.com/acme/strict/pull/11",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("link PR: %d %s", resp.StatusCode, data)
	}
	resp, data = c.do(http.MethodPost, "/tasks/"+taskID+"/watch-pr", map[string]any{"maxAttempts": 2})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("watch-pr: %d %s", resp.StatusCode, data)
	}

	// Untrusted cases: email-prefix match, display-name match, and missing/empty/deleted author.
	untrustedLogins := []string{"bobprefix", "Alice Smith", ""}
	for _, login := range untrustedLogins {
		userObj := map[string]any{}
		if login != "" {
			userObj["login"] = login
		}
		sendSignedWebhook(t, c.base, secret, "pull_request_review", map[string]any{
			"action":       "submitted",
			"installation": map[string]any{"id": 77},
			"repository":   map[string]any{"full_name": "acme/strict"},
			"pull_request": map[string]any{"number": 11},
			"review": map[string]any{
				"state":    "changes_requested",
				"body":     "Spoofed review by " + login,
				"html_url": "https://github.com/acme/strict/pull/11#review-spoof",
				"user":     userObj,
			},
		})
	}
	// Missing user field on issue_comment as well.
	sendSignedWebhook(t, c.base, secret, "issue_comment", map[string]any{
		"action":       "created",
		"installation": map[string]any{"id": 77},
		"repository":   map[string]any{"full_name": "acme/strict"},
		"issue":        map[string]any{"number": 11, "title": "Strict PR attribution", "pull_request": map[string]any{}},
		"comment": map[string]any{
			"body":     "Deleted user comment",
			"html_url": "https://github.com/acme/strict/pull/11#comment-ghost",
		},
	})

	// Zero remediation attempts consumed, and sweeps enqueue zero jobs.
	resp, data = c.do(http.MethodGet, "/tasks/"+taskID+"/waits?all=true", nil)
	var waits []struct {
		Status       string `json:"status"`
		AttemptCount int    `json:"attemptCount"`
	}
	c.mustJSON(data, &waits)
	if len(waits) != 1 || waits[0].Status != "active" || waits[0].AttemptCount != 0 {
		t.Fatalf("untrusted logins must not consume attempts: %+v", waits)
	}
	if err := engine.New(st).Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := api.SweepBotsForTest(t.Context()); err != nil {
		t.Fatal(err)
	}
	if j := f.claim(); j != nil {
		t.Fatalf("untrusted reviews/comments must not wake owner or bot, got %+v", j)
	}

	// Case-insensitive exact match on trustedGithubLogins IS trusted and consumes attempt 1.
	sendSignedWebhook(t, c.base, secret, "pull_request_review", map[string]any{
		"action":       "submitted",
		"installation": map[string]any{"id": 77},
		"repository":   map[string]any{"full_name": "acme/strict"},
		"pull_request": map[string]any{"number": 11},
		"review": map[string]any{
			"state":    "changes_requested",
			"body":     "Legit review",
			"html_url": "https://github.com/acme/strict/pull/11#review-real",
			"user":     map[string]any{"login": "VERIFIED-ALICE"},
		},
	})
	resp, data = c.do(http.MethodGet, "/tasks/"+taskID+"/waits?all=true", nil)
	c.mustJSON(data, &waits)
	if waits[0].AttemptCount != 1 {
		t.Fatalf("expected trusted allowlist match to consume attempt 1, got %+v", waits)
	}
}

var fenceOpenRe = regexp.MustCompile(`<<COTASK_TEXT_([0-9a-f]+)\n`)

// stripFenced removes every matched <<COTASK_TEXT_<hex>\n...\nCOTASK_TEXT_<hex>>>
// block, including nested fences.
func stripFenced(prompt string) string {
	for {
		loc := fenceOpenRe.FindStringSubmatchIndex(prompt)
		if loc == nil {
			return prompt
		}
		tag := "COTASK_TEXT_" + prompt[loc[2]:loc[3]] + ">>"
		end := strings.Index(prompt[loc[1]:], tag)
		if end < 0 {
			return prompt
		}
		prompt = prompt[:loc[0]] + "[FENCED]" + prompt[loc[1]+end+len(tag):]
	}
}

// assertAllOccurrencesFenced fails if canary is absent OR if any occurrence of
// canary appears outside a matched <<COTASK_TEXT_<hex> ... COTASK_TEXT_<hex>>> block.
func assertAllOccurrencesFenced(t *testing.T, prompt, label, canary string) {
	t.Helper()
	if !strings.Contains(prompt, canary) {
		t.Fatalf("prompt missing canary %s (%q):\n%s", label, canary, prompt)
	}
	stripped := stripFenced(prompt)
	if strings.Contains(stripped, canary) {
		t.Fatalf("canary %s (%q) escaped fencing in prompt:\n%s", label, canary, stripped)
	}
}

// Finding #5 [High]: Every stored & cross-agent string rendered into Bot and
// Owner prompts appears strictly inside <<COTASK_TEXT_...>> fences.
func TestReviewR1_05_UniversalPromptFencingCanaries(t *testing.T) {
	srv, _, api := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	c := f.c

	canaries := map[string]string{
		"projectName":    "CANARY_PROJ_NAME_05",
		"purpose":        "CANARY_CHARTER_PURPOSE_05",
		"howIWork":       "CANARY_CHARTER_HOW_05",
		"neverRules":     "CANARY_CHARTER_NEVER_05",
		"memoryFact":     "CANARY_MEM_FACT_05",
		"forgottenFact":  "CANARY_MEM_FORGOT_05",
		"topicTitle":     "CANARY_TOPIC_TITLE_05",
		"chatTitle":      "CANARY_CHAT_TITLE_05",
		"customState":    "CANARY_STATE_NAME_05",
		"taskTitle":      "CANARY_TASK_TITLE_05",
		"taskDesc":       "CANARY_TASK_DESC_05",
		"doneMeans":      "CANARY_DONE_MEANS_05",
		"waitingNote":    "CANARY_WAIT_NOTE_05",
		"subtaskTitle":   "CANARY_SUBTASK_TITLE_05",
		"mailSubject":    "CANARY_MAIL_SUBJECT_05",
		"mailBody":       "CANARY_MAIL_BODY_05",
		"wakeupInstr":    "CANARY_WAKEUP_INSTR_05",
		"scheduleInstr":  "CANARY_SCHED_INSTR_05",
	}

	// Rename project and create custom state with canary.
	resp, data := c.do(http.MethodPatch, "/projects/"+f.projectID, map[string]any{"name": canaries["projectName"]})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rename project: %d %s", resp.StatusCode, data)
	}
	customStateID := c.mustCreate("/projects/"+f.projectID+"/states", map[string]string{
		"name": canaries["customState"], "category": "backlog",
	})
	resp, data = c.do(http.MethodPatch, "/projects/"+f.projectID+"/bot/charter", map[string]any{
		"purpose":    canaries["purpose"],
		"howIWork":   canaries["howIWork"],
		"neverRules": canaries["neverRules"],
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("charter: %d %s", resp.StatusCode, data)
	}
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/bot/memory/facts", map[string]any{"content": canaries["memoryFact"]})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("add fact 1: %d %s", resp.StatusCode, data)
	}
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/bot/memory/facts", map[string]any{"content": canaries["forgottenFact"]})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("add fact 2: %d %s", resp.StatusCode, data)
	}
	var fact2 struct{ ID string }
	c.mustJSON(data, &fact2)
	resp, data = c.do(http.MethodPut, "/projects/"+f.projectID+"/bot/memory/topics/arch", map[string]any{
		"title": canaries["topicTitle"], "content": "Details",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put topic: %d %s", resp.StatusCode, data)
	}

	// Create task in custom state + subtask.
	resp, data = c.do(http.MethodPost, "/tasks", map[string]any{
		"title":       canaries["taskTitle"],
		"description": canaries["taskDesc"],
		"doneMeans":   canaries["doneMeans"],
		"waitingNote": canaries["waitingNote"],
		"projectId":   f.projectID,
		"stateId":     customStateID,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create task: %d %s", resp.StatusCode, data)
	}
	var task struct{ ID string }
	c.mustJSON(data, &task)

	// Run a schedule in Home Channel + trigger initial Bot turn.
	resp, data = c.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":    f.projectID,
		"name":         "Canary Schedule",
		"mode":         "run_only",
		"instructions": canaries["scheduleInstr"],
		"triggers":     []map[string]any{{"cron": "0 9 * * *", "timezone": "UTC"}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create schedule: %d %s", resp.StatusCode, data)
	}
	var sc struct{ ID string }
	c.mustJSON(data, &sc)
	resp, data = c.do(http.MethodPost, "/schedules/"+sc.ID+"/run", nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("run schedule: %d %s", resp.StatusCode, data)
	}
	jBot1 := f.mustClaim("turn")
	for _, k := range []string{"projectName", "purpose", "howIWork", "neverRules", "memoryFact", "forgottenFact", "topicTitle", "customState", "taskTitle", "scheduleInstr"} {
		assertAllOccurrencesFenced(t, jBot1.Prompt, "bot-initial:"+k, canaries[k])
	}
	if code, body := f.deliver(jBot1, "handled", "Done."); code != http.StatusOK {
		t.Fatalf("deliver jBot1: %d %s", code, body)
	}
	f.complete(jBot1, "", "bot-canary-sess")

	// Forget fact2 externally, then send cross-bot mail to Home Channel and verify resumed Bot prompt diff & mail subject are fenced.
	resp, data = c.do(http.MethodDelete, "/projects/"+f.projectID+"/bot/memory/facts/"+fact2.ID, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("forget fact2: %d %s", resp.StatusCode, data)
	}
	resp, data = c.do(http.MethodPost, "/mail", map[string]any{
		"kind":        "question",
		"toProjectId": f.projectID,
		"subject":     canaries["mailSubject"],
		"body":        canaries["mailBody"],
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("send mail to bot: %d %s", resp.StatusCode, data)
	}
	jBot2 := f.mustClaim("turn")
	for _, k := range []string{"forgottenFact", "mailSubject", "mailBody"} {
		assertAllOccurrencesFenced(t, jBot2.Prompt, "bot-resumed:"+k, canaries[k])
	}
	if code, body := f.deliver(jBot2, "handled", "Done."); code != http.StatusOK {
		t.Fatalf("deliver jBot2: %d %s", code, body)
	}
	f.complete(jBot2, "", "bot-canary-sess")

	// Topic chat title derived from chat creation / mail subject is fenced.
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/bot/chats", map[string]any{"title": canaries["chatTitle"]})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create chat: %d %s", resp.StatusCode, data)
	}
	var chat struct{ ID string }
	c.mustJSON(data, &chat)
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/channel/messages?chatId="+chat.ID, map[string]any{"text": "Hello topic"})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("post topic: %d %s", resp.StatusCode, data)
	}
	jTopic := f.mustClaim("turn")
	assertAllOccurrencesFenced(t, jTopic.Prompt, "bot-topic:chatTitle", canaries["chatTitle"])
	if code, body := f.deliver(jTopic, "handled", "Ok."); code != http.StatusOK {
		t.Fatalf("deliver jTopic: %d %s", code, body)
	}
	f.complete(jTopic, "", "topic-sess")

	// Owner prompt: create subtask in Backlog and move it to Done + fire wakeup + check every canary is fenced.
	resp, data = c.do(http.MethodPost, "/tasks", map[string]any{
		"title":     canaries["subtaskTitle"],
		"projectId": f.projectID,
		"parentId":  task.ID,
		"stateId":   f.states["Backlog"],
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create subtask: %d %s", resp.StatusCode, data)
	}
	var sub struct{ ID string }
	c.mustJSON(data, &sub)
	resp, data = c.do(http.MethodPatch, "/tasks/"+sub.ID, map[string]any{"stateId": f.states["Done"]})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("finish subtask: %d %s", resp.StatusCode, data)
	}
	// Subtask completion already wakes parent owner; also check wakeup instruction on the next turn.
	jOwnerSub := f.mustClaim("turn")
	for _, k := range []string{"projectName", "customState", "taskTitle", "taskDesc", "doneMeans", "waitingNote", "subtaskTitle"} {
		assertAllOccurrencesFenced(t, jOwnerSub.Prompt, "owner-subtask:"+k, canaries[k])
	}
	if code, body := f.deliver(jOwnerSub, "handled", "Noted subtask."); code != http.StatusOK {
		t.Fatalf("deliver jOwnerSub: %d %s", code, body)
	}
	f.complete(jOwnerSub, "", "owner-canary-sess")

	resp, data = c.do(http.MethodPost, "/tasks/"+task.ID+"/wakeups", map[string]any{
		"at":          time.Now().UTC().Add(time.Minute).Format(time.RFC3339),
		"instruction": canaries["wakeupInstr"],
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create wakeup: %d %s", resp.StatusCode, data)
	}
	tickAt(t, api, time.Now().UTC().Add(2*time.Minute))
	jOwner := f.mustClaim("turn")
	assertAllOccurrencesFenced(t, jOwner.Prompt, "owner-wakeup:wakeupInstr", canaries["wakeupInstr"])
}

// Finding #6 [High]: Mailbox reads scoped to caller and replies restricted to exact recipient.
func TestReviewR1_06_MailReadScopingAndExactRecipientReplyAuth(t *testing.T) {
	f := newTableFixture(t)
	c := f.c

	// Create two additional projects B and C with bots/owners configured.
	makeProj := func(name, key string) string {
		resp, data := c.do(http.MethodPost, "/projects", map[string]any{"name": name, "key": key})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create project %s: %d %s", key, resp.StatusCode, data)
		}
		var p struct{ ID string }
		c.mustJSON(data, &p)
		resp, data = c.do(http.MethodPatch, "/projects/"+p.ID, map[string]any{
			"botAgentId":   f.agentID,
			"ownerAgentId": f.agentID,
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("configure project %s: %d %s", key, resp.StatusCode, data)
		}
		return p.ID
	}
	projB := makeProj("Beta", "BET")
	projC := makeProj("Gamma", "GAM")

	// Start a bot turn on projA to get botA turn token.
	f.say("Coordinate with Beta")
	jBotA := f.mustClaim("turn")
	tokBotA := jBotA.Env["COTASK_TURN_TOKEN"]

	// Start a bot turn on projC to get an unrelated third-party bot token.
	resp, data := c.do(http.MethodPost, "/projects/"+projC+"/channel/messages", map[string]any{"text": "Wake Gamma"})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("wake C: %d %s", resp.StatusCode, data)
	}
	jBotC := f.mustClaim("turn")
	tokBotC := jBotC.Env["COTASK_TURN_TOKEN"]

	// Create two sibling tasks in projB and wake BOTH task owners.
	resp, data = c.do(http.MethodGet, "/projects/"+projB+"/states", nil)
	var bStates []struct{ ID, Name string }
	c.mustJSON(data, &bStates)
	bBacklog := bStates[0].ID
	createBTask := func(title string) string {
		resp, data := c.do(http.MethodPost, "/tasks", map[string]any{
			"title": title, "projectId": projB, "stateId": bBacklog,
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create task %s: %d %s", title, resp.StatusCode, data)
		}
		var tk struct{ ID string }
		c.mustJSON(data, &tk)
		return tk.ID
	}
	taskB1 := createBTask("Task B1")
	taskB2 := createBTask("Task B2")

	// Wake owner of taskB2 first so we have sibling owner token.
	resp, data = c.do(http.MethodPost, "/tasks/"+taskB2+"/room/messages", map[string]any{"text": "Wake B2"})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("wake B2: %d %s", resp.StatusCode, data)
	}
	jOwnerB2 := f.mustClaim("turn")
	tokOwnerB2 := jOwnerB2.Env["COTASK_TURN_TOKEN"]

	// Bot A sends mail1 to Bot B, and mail2 to Owner of taskB1.
	code, data := doWithTurnToken(t, c, tokBotA, http.MethodPost, "/mail", map[string]any{
		"kind": "question", "toProjectId": projB, "subject": "For Bot B", "body": "Secret for Bot B",
	})
	if code != http.StatusCreated {
		t.Fatalf("mail1: %d %s", code, data)
	}
	var mail1 struct{ ID string }
	c.mustJSON(data, &mail1)
	jBotB := f.mustClaim("turn")
	tokBotB := jBotB.Env["COTASK_TURN_TOKEN"]

	code, data = doWithTurnToken(t, c, tokBotA, http.MethodPost, "/mail", map[string]any{
		"kind": "question", "toTaskId": taskB1, "subject": "For Task B1", "body": "Secret for B1",
	})
	if code != http.StatusCreated {
		t.Fatalf("mail2: %d %s", code, data)
	}
	var mail2 struct{ ID string }
	c.mustJSON(data, &mail2)
	jOwnerB1 := f.mustClaim("turn")
	tokOwnerB1 := jOwnerB1.Env["COTASK_TURN_TOKEN"]

	// 1) Third-party Bot C MUST NOT see mail1 or mail2, even when querying by toProjectId=projB!
	code, data = doWithTurnToken(t, c, tokBotC, http.MethodGet, "/mail?toProjectId="+projB, nil)
	if code != http.StatusOK {
		t.Fatalf("botC list mail: %d %s", code, data)
	}
	var list []struct{ ID string }
	c.mustJSON(data, &list)
	if len(list) != 0 {
		t.Fatalf("unrelated Bot C must see 0 mails, got %+v", list)
	}
	// Bot C cannot reply to mail1 or mail2.
	if code, body := doWithTurnToken(t, c, tokBotC, http.MethodPost, "/mail/"+mail1.ID+"/reply", map[string]any{"body": "hijack"}); code != http.StatusForbidden {
		t.Fatalf("botC reply mail1: got %d (%s), want 403", code, body)
	}

	// 2) Sibling Owner B2 (same project projB!) MUST NOT see taskB1's mail2 or Bot B's mail1, and cannot reply.
	code, data = doWithTurnToken(t, c, tokOwnerB2, http.MethodGet, "/mail?toProjectId="+projB, nil)
	if code != http.StatusOK {
		t.Fatalf("ownerB2 list mail: %d %s", code, data)
	}
	c.mustJSON(data, &list)
	if len(list) != 0 {
		t.Fatalf("sibling owner B2 must see 0 mails addressed to B1 or Bot B, got %+v", list)
	}
	if code, body := doWithTurnToken(t, c, tokOwnerB2, http.MethodPost, "/mail/"+mail2.ID+"/reply", map[string]any{"body": "spoof"}); code != http.StatusForbidden {
		t.Fatalf("sibling owner B2 reply mail2: got %d (%s), want 403", code, body)
	}
	if code, body := doWithTurnToken(t, c, tokOwnerB2, http.MethodPost, "/mail/"+mail1.ID+"/reply", map[string]any{"body": "spoof"}); code != http.StatusForbidden {
		t.Fatalf("owner B2 reply Bot B mail1: got %d (%s), want 403", code, body)
	}

	// 3) Rightful recipients CAN read their own mail and reply repeatedly!
	code, data = doWithTurnToken(t, c, tokOwnerB1, http.MethodGet, "/mail", nil)
	c.mustJSON(data, &list)
	if len(list) != 1 || list[0].ID != mail2.ID {
		t.Fatalf("owner B1 should see only mail2, got %+v", list)
	}
	for i := 1; i <= 2; i++ {
		if code, body := doWithTurnToken(t, c, tokOwnerB1, http.MethodPost, "/mail/"+mail2.ID+"/reply", map[string]any{"body": "B1 reply"}); code != http.StatusOK {
			t.Fatalf("owner B1 repeat reply %d: %d %s", i, code, body)
		}
		if code, body := doWithTurnToken(t, c, tokBotB, http.MethodPost, "/mail/"+mail1.ID+"/reply", map[string]any{"body": "Bot B reply"}); code != http.StatusOK {
			t.Fatalf("bot B repeat reply %d: %d %s", i, code, body)
		}
	}
}

// Finding #7 [High]: Partial multi-question answers survive sweeps for BOTH Bot and Owner.
func TestReviewR1_07_PartialMultiQuestionAsksSurviveSweeps(t *testing.T) {
	srv, st, api := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	c := f.c

	// --- Part A: Project Bot ---
	f.say("Set up release pipeline")
	jBot := f.mustClaim("turn")
	botAgent := &client{t: t, base: c.base, token: jBot.Env["COTASK_TURN_TOKEN"]}
	if resp, body := botAgent.do(http.MethodPost, "/deliver", map[string]any{
		"verdict": "waiting",
		"body":    "Two decisions needed.",
		"questions": []map[string]any{
			{"id": "q1", "question": "Target env?", "options": []string{"staging", "prod"}},
			{"id": "q2", "question": "Notify Slack?", "options": []string{"yes", "no"}},
		},
	}); resp.StatusCode != http.StatusOK {
		t.Fatalf("bot deliver multi-q: %d %s", resp.StatusCode, body)
	}
	f.complete(jBot, "", "bot-mq")

	// Answer Q1 only.
	resp, data := c.do(http.MethodPost, "/projects/"+f.projectID+"/channel/answer", map[string]any{
		"answers": []map[string]any{{"questionId": "q1", "values": []string{"staging"}}},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bot answer q1: %d %s", resp.StatusCode, data)
	}
	var ansResp struct {
		AllAnswered bool `json:"allAnswered"`
	}
	c.mustJSON(data, &ansResp)
	if ansResp.AllAnswered {
		t.Fatal("bot allAnswered should be false after Q1 only")
	}

	// Sweep MUST NOT start a bot turn or clear Ask while Q2 is still unanswered!
	if err := api.SweepBotsForTest(t.Context()); err != nil {
		t.Fatalf("bot sweep: %v", err)
	}
	if j := f.claim(); j != nil {
		t.Fatalf("bot must not wake on sweep after partial answer, got %+v", j)
	}

	// Answer Q2 -> 200 OK (no 409!) and single bot turn starts seeing BOTH answers!
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/channel/answer", map[string]any{
		"answers": []map[string]any{{"questionId": "q2", "values": []string{"yes"}}},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bot answer q2 after sweep: %d %s", resp.StatusCode, data)
	}
	c.mustJSON(data, &ansResp)
	if !ansResp.AllAnswered {
		t.Fatal("bot allAnswered should be true after Q2")
	}
	jBotNext := f.mustClaim("turn")
	if !strings.Contains(jBotNext.Prompt, "staging") || !strings.Contains(jBotNext.Prompt, "yes") {
		t.Fatalf("resumed bot turn missing consolidated Q1+Q2 answers:\n%s", jBotNext.Prompt)
	}
	if code, body := f.deliver(jBotNext, "handled", "Got both."); code != http.StatusOK {
		t.Fatalf("deliver jBotNext: %d %s", code, body)
	}
	f.complete(jBotNext, "", "bot-mq")

	// --- Part B: Task Owner ---
	taskID := f.newTask("Design auth flow", "Backlog").ID
	resp, data = c.do(http.MethodPost, "/tasks/"+taskID+"/room/messages", map[string]any{"text": "Clarify auth"})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("room say: %d %s", resp.StatusCode, data)
	}
	jOwner := f.mustClaim("turn")
	ownerAgent := &client{t: t, base: c.base, token: jOwner.Env["COTASK_TURN_TOKEN"]}
	if resp, body := ownerAgent.do(http.MethodPost, "/deliver", map[string]any{
		"verdict": "waiting",
		"body":    "Two auth choices.",
		"questions": []map[string]any{
			{"id": "q1", "question": "Session TTL?", "options": []string{"24h", "7d"}},
			{"id": "q2", "question": "Require MFA?", "options": []string{"required", "optional"}},
		},
	}); resp.StatusCode != http.StatusOK {
		t.Fatalf("owner deliver multi-q: %d %s", resp.StatusCode, body)
	}
	f.complete(jOwner, "", "owner-mq")

	// Answer Q1 only.
	resp, data = c.do(http.MethodPost, "/tasks/"+taskID+"/room/answer", map[string]any{
		"answers": []map[string]any{{"questionId": "q1", "values": []string{"7d"}}},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("owner answer q1: %d %s", resp.StatusCode, data)
	}
	c.mustJSON(data, &ansResp)
	if ansResp.AllAnswered {
		t.Fatal("owner allAnswered should be false after Q1 only")
	}

	// Owner Sweep MUST NOT wake Owner or clear Ask!
	if err := engine.New(st).Sweep(t.Context()); err != nil {
		t.Fatalf("owner sweep: %v", err)
	}
	if j := f.claim(); j != nil {
		t.Fatalf("owner must not wake on sweep after partial answer, got %+v", j)
	}

	// Answer Q2 -> 200 OK and single owner turn starts seeing BOTH Q1 and Q2!
	resp, data = c.do(http.MethodPost, "/tasks/"+taskID+"/room/answer", map[string]any{
		"answers": []map[string]any{{"questionId": "q2", "values": []string{"required"}}},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("owner answer q2 after sweep: %d %s", resp.StatusCode, data)
	}
	c.mustJSON(data, &ansResp)
	if !ansResp.AllAnswered {
		t.Fatal("owner allAnswered should be true after Q2")
	}
	jOwnerNext := f.mustClaim("turn")
	if !strings.Contains(jOwnerNext.Prompt, "7d") || !strings.Contains(jOwnerNext.Prompt, "required") {
		t.Fatalf("resumed owner turn missing consolidated Q1+Q2 answers:\n%s", jOwnerNext.Prompt)
	}
}

// Finding #8 [High]: Close guard enforced transactionally for ALL callers
// (including unflagged human HTTP calls) and catches parked runs + open PRs.
func TestReviewR1_08_TransactionalCloseGuardForUnflaggedHumanCalls(t *testing.T) {
	f := newTableFixture(t)
	c := f.c

	// Case A: Task with a parked workflow run in attention (no active job!).
	taskA := f.newTask("Task with parked run", "Todo").ID
	ws := f.mustClaim("workspace")
	f.fail(ws, "worktree creation failed")
	// Owner wakes for attention; deliver escalate & complete so ZERO jobs are active
	// while the workflow run stays parked in attention.
	jOwn := f.mustClaim("turn")
	if code, body := f.deliver(jOwn, "escalate", "Worktree failed, please check."); code != http.StatusOK {
		t.Fatalf("owner escalate: %d %s", code, body)
	}
	f.complete(jOwn, "", "owner-parked")
	if j := f.claim(); j != nil {
		t.Fatalf("expected no active job while run is parked in attention, got %+v", j)
	}

	// Unflagged human PATCH to Done MUST return 409 with blockers[] mentioning active/parked run.
	resp, data := c.do(http.MethodPatch, "/tasks/"+taskA, map[string]any{
		"stateId": f.states["Done"],
	})
	if resp.StatusCode != http.StatusConflict || !strings.Contains(string(data), "workflow run") {
		t.Fatalf("unflagged close with parked run: got %d (%s), want 409 with workflow run blocker", resp.StatusCode, data)
	}
	// Force without closeReason -> 400.
	resp, data = c.do(http.MethodPatch, "/tasks/"+taskA, map[string]any{
		"stateId": f.states["Done"],
		"force":   true,
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("force without closeReason: got %d (%s), want 400", resp.StatusCode, data)
	}
	// Force WITH closeReason -> 200.
	resp, data = c.do(http.MethodPatch, "/tasks/"+taskA, map[string]any{
		"stateId":     f.states["Done"],
		"force":       true,
		"closeReason": "abandoned after infra failure",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("force close with reason: got %d (%s), want 200", resp.StatusCode, data)
	}

	// Case B: Task with an open PR -> unflagged human close to Canceled returns 409.
	taskB := f.newTask("Task with open PR", "Backlog").ID
	resp, data = c.do(http.MethodPost, "/tasks/"+taskB+"/pull-requests", map[string]any{
		"url": "https://github.com/acme/repo/pull/55",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("link PR: %d %s", resp.StatusCode, data)
	}
	resp, data = c.do(http.MethodPatch, "/tasks/"+taskB, map[string]any{
		"stateId": f.states["Canceled"],
	})
	if resp.StatusCode != http.StatusConflict || !strings.Contains(string(data), "open PR") {
		t.Fatalf("unflagged close with open PR: got %d (%s), want 409 with open PR blocker", resp.StatusCode, data)
	}
}

// Finding #9 [High]: Bot session & WorkDir bound to code_work_mode across mode
// switches and fail explicitly in direct mode when no repo is configured.
func TestReviewR1_09_BotSessionModeBindingAndDirectRepoGuard(t *testing.T) {
	f := newTableFixture(t)
	c := f.c

	// Attach repo root for direct mode.
	resp, data := c.do(http.MethodPost, "/projects/"+f.projectID+"/repos", map[string]any{
		"daemonId": "dmn-1",
		"root":     "/tmp/repos/bound",
	})
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("set repo: %d %s", resp.StatusCode, data)
	}

	// Create a topic chat so we test BOTH Home Channel ("") and topic chat.
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/bot/chats", map[string]any{"title": "Mode test chat"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create chat: %d %s", resp.StatusCode, data)
	}
	var chat struct{ ID string }
	c.mustJSON(data, &chat)

	for _, chatID := range []string{"", chat.ID} {
		label := "home"
		path := "/projects/" + f.projectID + "/channel/messages"
		if chatID != "" {
			label = "topic"
			path += "?chatId=" + chatID
		}

		// 1) Start in direct mode -> gets repo WorkDir.
		resp, data = c.do(http.MethodPatch, "/projects/"+f.projectID+"/bot/settings", map[string]any{"codeWorkMode": "direct"})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s set direct: %d %s", label, resp.StatusCode, data)
		}
		resp, data = c.do(http.MethodPost, path, map[string]any{"text": "Turn 1 direct"})
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("%s post 1: %d %s", label, resp.StatusCode, data)
		}
		j1 := f.mustClaim("turn")
		if j1.WorkDir != "/tmp/repos/bound" {
			t.Fatalf("%s direct workDir = %q, want /tmp/repos/bound", label, j1.WorkDir)
		}
		if code, body := f.deliver(j1, "handled", "Direct done."); code != http.StatusOK {
			t.Fatalf("%s deliver 1: %d %s", label, code, body)
		}
		f.complete(j1, "", "sess-direct-"+label)

		// 2) Switch to delegate -> MUST reset SessionID and WorkDir (never inherit repo WorkDir!).
		resp, data = c.do(http.MethodPatch, "/projects/"+f.projectID+"/bot/settings", map[string]any{"codeWorkMode": "delegate"})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s set delegate: %d %s", label, resp.StatusCode, data)
		}
		resp, data = c.do(http.MethodPost, path, map[string]any{"text": "Turn 2 delegate"})
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("%s post 2: %d %s", label, resp.StatusCode, data)
		}
		j2 := f.mustClaim("turn")
		if j2.PriorSessionID != "" || j2.WorkDir != "" {
			t.Fatalf("%s direct->delegate must reset session & workDir, got session=%q workDir=%q", label, j2.PriorSessionID, j2.WorkDir)
		}
		if code, body := f.deliver(j2, "handled", "Delegate done."); code != http.StatusOK {
			t.Fatalf("%s deliver 2: %d %s", label, code, body)
		}
		f.complete(j2, "", "sess-delegate-"+label)

		// 3) Switch back to direct -> MUST reset SessionID and bind repo WorkDir!
		resp, data = c.do(http.MethodPatch, "/projects/"+f.projectID+"/bot/settings", map[string]any{"codeWorkMode": "direct"})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s set direct again: %d %s", label, resp.StatusCode, data)
		}
		resp, data = c.do(http.MethodPost, path, map[string]any{"text": "Turn 3 direct"})
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("%s post 3: %d %s", label, resp.StatusCode, data)
		}
		j3 := f.mustClaim("turn")
		if j3.PriorSessionID != "" || j3.WorkDir != "/tmp/repos/bound" {
			t.Fatalf("%s delegate->direct must reset session & set repo workDir, got session=%q workDir=%q", label, j3.PriorSessionID, j3.WorkDir)
		}
		if code, body := f.deliver(j3, "handled", "Direct again."); code != http.StatusOK {
			t.Fatalf("%s deliver 3: %d %s", label, code, body)
		}
		f.complete(j3, "", "sess-direct2-"+label)
	}

	// 4) Project with NO repo configured in direct mode -> fails explicitly, zero scratch turn queued.
	resp, data = c.do(http.MethodPost, "/projects", map[string]any{"name": "NoRepo", "key": "NRP"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create no-repo project: %d %s", resp.StatusCode, data)
	}
	var noRepoProj struct{ ID string }
	c.mustJSON(data, &noRepoProj)
	resp, data = c.do(http.MethodPatch, "/projects/"+noRepoProj.ID, map[string]any{"botAgentId": f.agentID})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("assign bot: %d %s", resp.StatusCode, data)
	}
	resp, data = c.do(http.MethodPatch, "/projects/"+noRepoProj.ID+"/bot/settings", map[string]any{"codeWorkMode": "direct"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set direct on no-repo: %d %s", resp.StatusCode, data)
	}
	resp, data = c.do(http.MethodPost, "/projects/"+noRepoProj.ID+"/channel/messages", map[string]any{"text": "Run in repo"})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("post no-repo: %d %s", resp.StatusCode, data)
	}
	if j := f.claim(); j != nil {
		t.Fatalf("direct mode without repo must not enqueue turn, got %+v", j)
	}
	resp, data = c.do(http.MethodGet, "/projects/"+noRepoProj.ID+"/channel", nil)
	if !strings.Contains(string(data), "no project repository is configured") {
		t.Fatalf("expected explicit direct-mode missing repo status, got: %s", data)
	}
}

// Finding #10 [High]: Home Channel routing lookups enforce chat_id IS NULL and
// DB reopen with both Home routes and topic chats passes verifyRoutes cleanly.
func TestReviewR1_10_HomeChannelRoutingRejectsTopicChatSeqAndVerifyRoutesPasses(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "routes.db")
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	st := store.New(database)
	api := httpapi.New(st, auth.NewIssuer("test-secret"), config.Config{
		CORSOrigin: "*",
		UploadDir:  t.TempDir(),
	})
	srv := httptest.NewServer(api.Router())
	f := newTableFixtureOn(t, srv)
	c := f.c

	// Add Draft state for draft intake / sourceSeq routing.
	f.states["Draft"] = c.mustCreate("/projects/"+f.projectID+"/states", map[string]string{
		"name": "Draft", "category": "backlog",
	})

	// Post a Home Channel message (seq 1).
	f.say("Home message for routing")
	homeSeq := f.lastOf("message").Seq
	jHome := f.mustClaim("turn")
	botHome := &client{t: t, base: c.base, token: c.token, team: c.team, turn: jHome.Env["COTASK_TURN_TOKEN"]}

	// Create a topic chat and post a message inside it (will get a higher seq with chat_id IS NOT NULL).
	resp, data := c.do(http.MethodPost, "/projects/"+f.projectID+"/bot/chats", map[string]any{"title": "Topic side chat"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create topic chat: %d %s", resp.StatusCode, data)
	}
	var chat struct{ ID string }
	c.mustJSON(data, &chat)
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/channel/messages?chatId="+chat.ID, map[string]any{"text": "Topic message"})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("post topic msg: %d %s", resp.StatusCode, data)
	}
	resp, data = c.do(http.MethodGet, "/projects/"+f.projectID+"/channel?chatId="+chat.ID, nil)
	var topicEvents []struct {
		Seq  int64  `json:"seq"`
		Type string `json:"type"`
	}
	c.mustJSON(data, &topicEvents)
	var topicSeq int64
	for _, ev := range topicEvents {
		if ev.Type == "message" {
			topicSeq = ev.Seq
		}
	}
	if topicSeq == 0 {
		t.Fatalf("expected topic message seq, got %+v", topicEvents)
	}

	// 1) Attempting to create a task routed from the topic-chat seq MUST be rejected!
	resp, data = botHome.do(http.MethodPost, "/tasks", map[string]any{
		"title":     "Bad topic route",
		"projectId": f.projectID,
		"sourceSeq": topicSeq,
	})
	if resp.StatusCode == http.StatusCreated {
		t.Fatalf("creating draft routed from topic-chat seq %d must be rejected, got 201 %s", topicSeq, data)
	}

	// 2) Creating a valid draft routed from Home Channel homeSeq succeeds.
	resp, data = botHome.do(http.MethodPost, "/tasks", map[string]any{
		"title":     "Valid home route",
		"projectId": f.projectID,
		"sourceSeq": homeSeq,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("valid home sourceSeq %d: got %d (%s), want 201", homeSeq, resp.StatusCode, data)
	}

	// 3) Close server & DB, then reopen DB -> startup verifyRoutes must pass cleanly!
	srv.Close()
	if err := database.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}
	reopened, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("reopen db with topic chat + home routes failed verifyRoutes: %v", err)
	}
	_ = reopened.Close()
}
