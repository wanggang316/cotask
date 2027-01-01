package httpapi_test

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
)

func TestDirectAgentValidationFilterAndExecutionAPI(t *testing.T) {
	f := newTableFixture(t)
	c := f.c

	// Create a second team with its own agent to test cross-team rejection.
	teamB := c.createTeam("Other Team", "other-team")
	cOther := &client{t: t, base: c.base, token: c.token, team: teamB.ID}
	resp, data := cOther.do(http.MethodPost, "/agents", map[string]any{
		"name": "OtherAgent", "runtimeId": f.runtimeID,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create other-team agent: %d %s", resp.StatusCode, data)
	}
	var otherAgent struct{ ID string }
	cOther.mustJSON(data, &otherAgent)

	// Create an archived agent in the primary team.
	resp, data = c.do(http.MethodPost, "/agents", map[string]any{
		"name": "OldAgent", "runtimeId": f.runtimeID,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create archived candidate: %d %s", resp.StatusCode, data)
	}
	var archivedAgent struct{ ID string }
	c.mustJSON(data, &archivedAgent)
	if resp, data := c.do(http.MethodPost, "/agents/"+archivedAgent.ID+"/archive", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("archive agent: %d %s", resp.StatusCode, data)
	}

	// Reject missing, cross-team, and archived assigneeAgentId with 400.
	for _, badID := range []string{"nonexistent-agent", otherAgent.ID, archivedAgent.ID} {
		if resp, data := c.do(http.MethodPost, "/tasks", map[string]any{
			"title": "Bad assign", "status": "todo", "assigneeAgentId": badID,
		}); resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("create with bad assigneeAgentId=%q: got %d %s, want 400", badID, resp.StatusCode, data)
		}
	}

	// Create project-less task assigned to f.agentID in todo -> transitions to in_progress & queues workspace!
	bFalse := false
	resp, data = c.do(http.MethodPost, "/tasks", map[string]any{
		"title":           "Standalone direct task",
		"status":          "todo",
		"assigneeAgentId": f.agentID,
		"closeOnMerge":    bFalse,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create direct task: %d %s", resp.StatusCode, data)
	}
	var task models.Task
	c.mustJSON(data, &task)
	if task.ProjectID != nil || task.AssigneeAgentID == nil || *task.AssigneeAgentID != f.agentID {
		t.Fatalf("unexpected direct task: %+v", task)
	}
	if task.CloseOnMerge == nil || *task.CloseOnMerge {
		t.Fatalf("expected closeOnMerge=false, got %v", task.CloseOnMerge)
	}
	if task.Status != models.StatusInProgress {
		t.Fatalf("direct task should have transitioned to in_progress, got %s", task.Status)
	}
	ws := f.mustClaim("workspace")
	if ws.Workspace == nil || ws.Workspace.Op != "provision" || ws.Workspace.Root != "" {
		t.Fatalf("unexpected direct scratch workspace job: %+v", ws.Workspace)
	}

	// Filter GET /tasks?assigneeAgentId=...
	resp, data = c.do(http.MethodGet, "/tasks?assigneeAgentId="+f.agentID, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list by assigneeAgentId: %d %s", resp.StatusCode, data)
	}
	var filtered []models.Task
	c.mustJSON(data, &filtered)
	if len(filtered) != 1 || filtered[0].ID != task.ID {
		t.Fatalf("assigneeAgentId filter = %+v, want [%s]", filtered, task.ID)
	}

	// Update with invalid/archived agent -> 400.
	if resp, data := c.do(http.MethodPatch, "/tasks/"+task.ID, map[string]any{"assigneeAgentId": archivedAgent.ID}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("update with archived agent = %d %s, want 400", resp.StatusCode, data)
	}

	// Clear assigneeAgentId via null and closeOnMerge via null -> succeeds and records field changes.
	resp, data = c.do(http.MethodPatch, "/tasks/"+task.ID, map[string]any{
		"assigneeAgentId": nil,
		"closeOnMerge":    nil,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("clear assigneeAgentId and closeOnMerge: %d %s", resp.StatusCode, data)
	}
	c.mustJSON(data, &task)
	if task.AssigneeAgentID != nil || task.CloseOnMerge != nil {
		t.Fatalf("expected cleared fields, got %v %v", task.AssigneeAgentID, task.CloseOnMerge)
	}

	// Verify room recorded field_changed events for assigneeAgentId and closeOnMerge.
	resp, data = c.do(http.MethodGet, "/tasks/"+task.ID+"/room/events", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("room events: %d %s", resp.StatusCode, data)
	}
	var evs []struct {
		Type    string         `json:"type"`
		Payload map[string]any `json:"payload"`
	}
	c.mustJSON(data, &evs)
	seenAgentField, seenCloseField := false, false
	for _, ev := range evs {
		if ev.Type == "field_changed" {
			if ev.Payload["field"] == "assigneeAgentId" {
				seenAgentField = true
			}
			if ev.Payload["field"] == "closeOnMerge" {
				seenCloseField = true
			}
		}
	}
	if !seenAgentField || !seenCloseField {
		t.Fatalf("missing field_changed events (agent=%v, close=%v): %+v", seenAgentField, seenCloseField, evs)
	}
}

func TestProjectPRMergePolicyAPIAndBotProposal(t *testing.T) {
	f := newTableFixture(t)
	c := f.c

	// Default prMergePolicy is "done".
	_, data := c.do(http.MethodGet, "/projects/"+f.projectID, nil)
	var proj models.Project
	c.mustJSON(data, &proj)
	if proj.PRMergePolicy != models.PRMergePolicyDone {
		t.Fatalf("default prMergePolicy = %q, want done", proj.PRMergePolicy)
	}

	// Invalid value returns 400.
	if resp, data := c.do(http.MethodPatch, "/projects/"+f.projectID, map[string]any{"prMergePolicy": "auto"}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid prMergePolicy = %d %s, want 400", resp.StatusCode, data)
	}

	// Admin updates prMergePolicy to wake_owner.
	resp, data := c.do(http.MethodPatch, "/projects/"+f.projectID, map[string]any{"prMergePolicy": "wake_owner"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("update prMergePolicy: %d %s", resp.StatusCode, data)
	}
	c.mustJSON(data, &proj)
	if proj.PRMergePolicy != models.PRMergePolicyWakeOwner {
		t.Fatalf("updated prMergePolicy = %q, want wake_owner", proj.PRMergePolicy)
	}

	// Bot proposing prMergePolicy -> 202 Proposal and admin apply works.
	f.say("Switch PR merge policy to none.")
	botJob := f.mustClaim("turn")
	bot := &client{t: t, base: c.base, token: c.token, turn: botJob.Env["COTASK_TURN_TOKEN"]}
	resp, data = bot.do(http.MethodPatch, "/projects/"+f.projectID, map[string]any{"prMergePolicy": "none"})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("bot PATCH prMergePolicy = %d %s, want 202", resp.StatusCode, data)
	}
	var prop struct {
		Status   string `json:"status"`
		Proposal int64  `json:"proposal"`
	}
	bot.mustJSON(data, &prop)
	if resp, data := c.do(http.MethodPost, "/projects/"+f.projectID+"/channel/proposals/"+strconv.FormatInt(prop.Proposal, 10)+"/apply", nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("apply prMergePolicy proposal: %d %s", resp.StatusCode, data)
	}
	_, data = c.do(http.MethodGet, "/projects/"+f.projectID, nil)
	c.mustJSON(data, &proj)
	if proj.PRMergePolicy != models.PRMergePolicyNone {
		t.Fatalf("applied prMergePolicy = %q, want none", proj.PRMergePolicy)
	}
}

func TestReviewR1_Batch2_BindAuthzStrictDecodeLegacyReposAndFirstMergedPR(t *testing.T) {
	t.Run("F1_and_F15_canBindAgent_and_strict_decode", func(t *testing.T) {
		srv, st := newTestServerAndStore(t, githubConfig(t))
		f := newTableFixtureOn(t, srv)
		owner := f.c
		member := addTeamMember(t, st, owner.base, owner.team, "m-f1@example.com", "MemberF1", models.RoleMember)

		// Owner's agent is private by default; even if shared to team, a regular member cannot bind it.
		if resp, data := member.do(http.MethodPost, "/tasks", map[string]any{
			"title":           "Member hijack private",
			"status":          "todo",
			"assigneeAgentId": f.agentID,
		}); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("member POST with owner's private agent = %d %s, want 403", resp.StatusCode, data)
		}

		// Owner shares agent to team: still only owners/admins can bind, NOT regular members.
		if resp, data := owner.do(http.MethodPatch, "/agents/"+f.agentID, map[string]any{"visibility": "team"}); resp.StatusCode != http.StatusOK {
			t.Fatalf("share agent: %d %s", resp.StatusCode, data)
		}
		if resp, data := member.do(http.MethodPost, "/tasks", map[string]any{
			"title":           "Member hijack team-shared",
			"status":          "todo",
			"assigneeAgentId": f.agentID,
		}); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("member POST with team-shared agent = %d %s, want 403", resp.StatusCode, data)
		}

		// Owner creates a project-less task assigned to its agent.
		resp, data := owner.do(http.MethodPost, "/tasks", map[string]any{
			"title":           "Owner direct task",
			"status":          "backlog",
			"assigneeAgentId": f.agentID,
			"closeOnMerge":    false,
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("owner POST task: %d %s", resp.StatusCode, data)
		}
		var task models.Task
		owner.mustJSON(data, &task)

		// Member can perform unrelated edits (title) and can clear assigneeAgentId,
		// but cannot reassign to another user's agent.
		if resp, data := member.do(http.MethodPatch, "/tasks/"+task.ID, map[string]any{
			"title": "Member renamed",
		}); resp.StatusCode != http.StatusOK {
			t.Fatalf("member unrelated edit = %d %s, want 200", resp.StatusCode, data)
		}

		// F15: malformed JSON types return 400 and do NOT mutate existing assignment.
		for _, bad := range []map[string]any{
			{"assigneeAgentId": 123},
			{"assigneeAgentId": true},
			{"assigneeAgentId": []string{f.agentID}},
			{"assigneeAgentId": map[string]string{"id": f.agentID}},
			{"closeOnMerge": "yes"},
			{"closeOnMerge": 1},
		} {
			if resp, data := owner.do(http.MethodPatch, "/tasks/"+task.ID, bad); resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("malformed PATCH %+v = %d %s, want 400", bad, resp.StatusCode, data)
			}
		}
		_, data = owner.do(http.MethodGet, "/tasks/"+task.ID, nil)
		owner.mustJSON(data, &task)
		if task.AssigneeAgentID == nil || *task.AssigneeAgentID != f.agentID || task.CloseOnMerge == nil || *task.CloseOnMerge {
			t.Fatalf("malformed PATCH mutated task: %+v", task)
		}

		// Member clears assignment -> 200, then tries to re-assign owner's agent -> 403.
		if resp, data := member.do(http.MethodPatch, "/tasks/"+task.ID, map[string]any{"assigneeAgentId": ""}); resp.StatusCode != http.StatusOK {
			t.Fatalf("member clear assigneeAgentId = %d %s, want 200", resp.StatusCode, data)
		}
		if resp, data := member.do(http.MethodPatch, "/tasks/"+task.ID, map[string]any{"assigneeAgentId": f.agentID}); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("member reassign disallowed agent = %d %s, want 403", resp.StatusCode, data)
		}

		// Bot turn token cannot bind an agent directly on POST or PATCH -> 403.
		f.say("Check task creation.")
		botJob := f.mustClaim("turn")
		bot := &client{t: t, base: owner.base, token: owner.token, turn: botJob.Env["COTASK_TURN_TOKEN"]}
		if resp, data := bot.do(http.MethodPost, "/tasks", map[string]any{
			"title":           "Bot direct task",
			"projectId":       f.projectID,
			"assigneeAgentId": f.agentID,
		}); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("bot POST with assigneeAgentId = %d %s, want 403", resp.StatusCode, data)
		}
	})

	t.Run("F4_F5_F6_legacy_repos_bot_claim_and_member_repoUrl", func(t *testing.T) {
		srv, st := newTestServerAndStore(t, githubConfig(t))
		f := newTableFixtureOn(t, srv)
		owner := f.c
		member := addTeamMember(t, st, owner.base, owner.team, "m-f4@example.com", "MemberF4", models.RoleMember)

		// Owner adds a private local_directory resource.
		resp, data := owner.do(http.MethodPost, "/projects/"+f.projectID+"/resources", map[string]any{
			"kind":          "local_directory",
			"name":          "secret-laptop",
			"daemonId":      "dmn-1",
			"localPath":     "/Users/owner/super-secret-path",
			"executionMode": "in_place",
			"isPrimary":     true,
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create local_directory: %d %s", resp.StatusCode, data)
		}
		var localRes models.ProjectResource
		owner.mustJSON(data, &localRes)

		// F4: member GET /repos sees empty [] (no owner path leak).
		resp, data = member.do(http.MethodGet, "/projects/"+f.projectID+"/repos", nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("member GET /repos: %d %s", resp.StatusCode, data)
		}
		if strings.Contains(string(data), "super-secret-path") || strings.TrimSpace(string(data)) != "[]" {
			t.Fatalf("member GET /repos leaked private path: %s", data)
		}

		// F4 & F5: bot GET /repos returns [], bot POST /repos returns 403 (not 202),
		// and bot claim excludes local_directory rows.
		f.say("Inspect repos.")
		botJob := f.mustClaim("turn")
		for _, r := range botJob.ProjectResources {
			if r.Kind == models.ResourceKindLocalDirectory || strings.Contains(r.LocalPath, "super-secret-path") {
				t.Fatalf("bot claim leaked local_directory resource: %+v", r)
			}
		}
		bot := &client{t: t, base: owner.base, token: owner.token, turn: botJob.Env["COTASK_TURN_TOKEN"]}
		resp, data = bot.do(http.MethodGet, "/projects/"+f.projectID+"/repos", nil)
		if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(data)) != "[]" {
			t.Fatalf("bot GET /repos = %d %s, want 200 []", resp.StatusCode, data)
		}
		if resp, data := bot.do(http.MethodPost, "/projects/"+f.projectID+"/repos", map[string]any{
			"daemonId": "dmn-1", "root": "/tmp/bot-hijack",
		}); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("bot POST /repos = %d %s, want 403", resp.StatusCode, data)
		}

		// F4: PATCH /resources/{id} omitting daemonId revalidates effective daemon ownership.
		if _, err := st.DB().Exec(`DELETE FROM runtimes WHERE daemon_id = 'dmn-1'`); err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB().Exec(`DELETE FROM machine_tokens WHERE daemon_id = 'dmn-1'`); err != nil {
			t.Fatal(err)
		}
		if resp, data := owner.do(http.MethodPatch, "/projects/"+f.projectID+"/resources/"+localRes.ID, map[string]any{
			"name": "renamed-after-disconnect",
		}); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("PATCH local_directory after losing daemon ownership = %d %s, want 403", resp.StatusCode, data)
		}

		// F6: member cannot set repoUrl/repoBranch on POST /projects or PATCH /projects/{id},
		// while still allowed to create and edit non-repo fields of their own project.
		if resp, data := member.do(http.MethodPost, "/projects", map[string]any{
			"name": "MemberRepo", "key": "MRP", "repoUrl": "acme/repo",
		}); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("member POST /projects with repoUrl = %d %s, want 403", resp.StatusCode, data)
		}
		resp, data = member.do(http.MethodPost, "/projects", map[string]any{
			"name": "MemberPlain", "key": "MPL",
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("member POST plain project = %d %s, want 201", resp.StatusCode, data)
		}
		var mProj models.Project
		member.mustJSON(data, &mProj)
		if resp, data := member.do(http.MethodPatch, "/projects/"+mProj.ID, map[string]any{
			"description": "Updated by creator",
		}); resp.StatusCode != http.StatusOK {
			t.Fatalf("member PATCH own project description = %d %s, want 200", resp.StatusCode, data)
		}
		if resp, data := member.do(http.MethodPatch, "/projects/"+mProj.ID, map[string]any{
			"repoUrl": "acme/repo",
		}); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("member PATCH own project repoUrl = %d %s, want 403", resp.StatusCode, data)
		}
		if resp, data := member.do(http.MethodPatch, "/projects/"+mProj.ID, map[string]any{
			"repoBranch": "main",
		}); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("member PATCH own project repoBranch = %d %s, want 403", resp.StatusCode, data)
		}
	})

	t.Run("F10_first_observed_merged_PR_webhook_done_and_wake_owner", func(t *testing.T) {
		cfg := githubConfig(t)
		srv, st := newTestServerAndStore(t, cfg)
		f := newTableFixtureOn(t, srv)
		c := f.c

		// Link installation 900 to the test team.
		if code := hook(t, c.base, "installation", hookSecret, map[string]any{
			"action":       "created",
			"installation": map[string]any{"id": 900, "account": map[string]any{"login": "acme"}},
		}); code != http.StatusOK {
			t.Fatalf("install webhook = %d", code)
		}
		claim(t, c, 900)
		_ = st

		// Case 1: prMergePolicy = done -> first-observed merged webhook closes task.
		resp, data := c.do(http.MethodPost, "/tasks", map[string]any{
			"title":     "Merge-first done task",
			"projectId": f.projectID,
			"status":    "backlog",
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create task1: %d %s", resp.StatusCode, data)
		}
		var t1 models.Task
		c.mustJSON(data, &t1)

		ev1 := prEvent("closed", "closed", true, "sha-merged-1")
		ev1["pull_request"].(map[string]any)["number"] = 101
		ev1["pull_request"].(map[string]any)["html_url"] = "https://github.com/acme/app/pull/101"
		ev1["pull_request"].(map[string]any)["head"] = map[string]any{"ref": "cotask/" + strings.ToLower(t1.Identifier), "sha": "sha-merged-1"}
		if code := hook(t, c.base, "pull_request", hookSecret, ev1); code != http.StatusOK {
			t.Fatalf("merge-first done webhook = %d", code)
		}
		_, data = c.do(http.MethodGet, "/tasks/"+t1.ID, nil)
		c.mustJSON(data, &t1)
		if t1.Status != models.StatusDone {
			t.Fatalf("merge-first done task status = %q, want done", t1.Status)
		}

		// Case 2: prMergePolicy = wake_owner -> stays open and wakes project Owner.
		if resp, data := c.do(http.MethodPatch, "/projects/"+f.projectID, map[string]any{
			"prMergePolicy": "wake_owner",
		}); resp.StatusCode != http.StatusOK {
			t.Fatalf("set wake_owner: %d %s", resp.StatusCode, data)
		}
		resp, data = c.do(http.MethodPost, "/tasks", map[string]any{
			"title":     "Merge-first wake_owner task",
			"projectId": f.projectID,
			"status":    "backlog",
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create task2: %d %s", resp.StatusCode, data)
		}
		var t2 models.Task
		c.mustJSON(data, &t2)

		ev2 := prEvent("closed", "closed", true, "sha-merged-2")
		ev2["pull_request"].(map[string]any)["number"] = 102
		ev2["pull_request"].(map[string]any)["html_url"] = "https://github.com/acme/app/pull/102"
		ev2["pull_request"].(map[string]any)["head"] = map[string]any{"ref": "cotask/" + strings.ToLower(t2.Identifier), "sha": "sha-merged-2"}
		if code := hook(t, c.base, "pull_request", hookSecret, ev2); code != http.StatusOK {
			t.Fatalf("merge-first wake_owner webhook = %d", code)
		}
		_, data = c.do(http.MethodGet, "/tasks/"+t2.ID, nil)
		c.mustJSON(data, &t2)
		if t2.Status == models.StatusDone {
			t.Fatalf("merge-first wake_owner task closed unexpectedly: %q", t2.Status)
		}
		// Verify merged room event recorded and Owner turn queued.
		_, data = c.do(http.MethodGet, "/tasks/"+t2.ID+"/room/events", nil)
		if !strings.Contains(string(data), `"action":"merged"`) {
			t.Fatalf("expected merged pull_request room event, got %s", data)
		}
		ownerJob := f.mustClaim("turn")
		if ownerJob.Role != "owner" {
			t.Fatalf("expected owner wake turn, got role=%q", ownerJob.Role)
		}
	})
}

func TestReviewR2_IndirectActivationProjectMoveAndDeleteCleanup(t *testing.T) {
	t.Run("R2_1_indirect_activation_blocked_and_workflow_removal_stays_dormant", func(t *testing.T) {
		srv, st := newTestServerAndStore(t, githubConfig(t))
		f := newTableFixtureOn(t, srv)
		owner := f.c
		member := addTeamMember(t, st, owner.base, owner.team, "r2member@example.com", "R2 Member", models.RoleMember)
		ownerAgentID := f.agentID

		// f.projectID already has state-table handlers from newTableFixtureOn;
		// create a backlog task assigned to owner's private agent -> direct_agent_armed MUST be 0!
		resp, data := owner.do(http.MethodPost, "/tasks", map[string]any{
			"title":           "Dormant workflow task",
			"projectId":       f.projectID,
			"status":          "backlog",
			"assigneeAgentId": ownerAgentID,
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("owner create task in workflow project: %d %s", resp.StatusCode, data)
		}
		var wfTask models.Task
		owner.mustJSON(data, &wfTask)

		// Member tries to move wfTask out of f.projectID to projectId:null, status:"todo" WITHOUT sending assigneeAgentId -> 403!
		if resp, data := member.do(http.MethodPatch, "/tasks/"+wfTask.ID, map[string]any{
			"projectId": nil,
			"status":    "todo",
		}); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("member indirect activation via projectId:null+todo = %d %s, want 403", resp.StatusCode, data)
		}

		// Member can still make unrelated edits (title, closeOnMerge) without canBindAgent.
		if resp, data := member.do(http.MethodPatch, "/tasks/"+wfTask.ID, map[string]any{
			"title":        "Renamed safely by member",
			"closeOnMerge": false,
		}); resp.StatusCode != http.StatusOK {
			t.Fatalf("member unrelated edit = %d %s, want 200", resp.StatusCode, data)
		}

		// Admin removes all state-table handlers from f.projectID -> dormant assignment stays unarmed and does NOT auto-launch!
		if _, err := st.DB().Exec(`UPDATE project_states SET handler = '', agent_id = NULL, skill_id = NULL WHERE project_id = ?`, f.projectID); err != nil {
			t.Fatal(err)
		}
		// Member trying to move dormant task into todo -> 403!
		if resp, data := member.do(http.MethodPatch, "/tasks/"+wfTask.ID, map[string]any{
			"status": "todo",
		}); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("member activating dormant task into todo = %d %s, want 403", resp.StatusCode, data)
		}
		// Verify zero workspace/turn jobs were queued.
		var jobCount int
		if err := st.DB().QueryRow(`SELECT COUNT(*) FROM agent_tasks WHERE room_task_id = ?`, wfTask.ID).Scan(&jobCount); err != nil {
			t.Fatal(err)
		}
		if jobCount != 0 {
			t.Fatalf("dormant task queued %d jobs without re-arming", jobCount)
		}

		// Owner explicitly re-arms by moving to todo (passes canBindAgent) -> launches!
		if resp, data := owner.do(http.MethodPatch, "/tasks/"+wfTask.ID, map[string]any{
			"status": "todo",
		}); resp.StatusCode != http.StatusOK {
			t.Fatalf("owner re-arming into todo = %d %s, want 200", resp.StatusCode, data)
		}
		if err := st.DB().QueryRow(`SELECT COUNT(*) FROM agent_tasks WHERE room_task_id = ? AND kind = 'workspace'`, wfTask.ID).Scan(&jobCount); err != nil {
			t.Fatal(err)
		}
		if jobCount != 1 {
			t.Fatalf("expected 1 workspace job after owner re-arm, got %d", jobCount)
		}

		// Member can clear assigneeAgentId without canBindAgent.
		if resp, data := member.do(http.MethodPatch, "/tasks/"+wfTask.ID, map[string]any{
			"assigneeAgentId": nil,
		}); resp.StatusCode != http.StatusOK {
			t.Fatalf("member clearing assigneeAgentId = %d %s, want 200", resp.StatusCode, data)
		}
	})

	t.Run("R2_6_R2_7_project_move_detaches_and_delete_enqueues_detached_cleanup", func(t *testing.T) {
		srv, st := newTestServerAndStore(t, githubConfig(t))
		f := newTableFixtureOn(t, srv)
		owner := f.c

		// Create two lightweight projects (0 workflows, 0 state-table handlers).
		var p1, p2 models.Project
		_, data := owner.do(http.MethodPost, "/projects", map[string]any{"name": "LiteOne", "key": "LO"})
		owner.mustJSON(data, &p1)
		_, data = owner.do(http.MethodPost, "/projects", map[string]any{"name": "LiteTwo", "key": "LT"})
		owner.mustJSON(data, &p2)

		resp, data := owner.do(http.MethodPost, "/tasks", map[string]any{
			"title":           "Move between projects",
			"projectId":       p1.ID,
			"status":          "todo",
			"assigneeAgentId": f.agentID,
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create task in p1: %d %s", resp.StatusCode, data)
		}
		var tk models.Task
		owner.mustJSON(data, &tk)

		// Claim & complete workspace provision in p1, then claim turn in p1.
		ws1 := f.mustClaim("workspace")
		if ws1.Workspace == nil || ws1.Workspace.Op != "provision" {
			t.Fatalf("expected p1 provision job, got %+v", ws1)
		}
		f.complete(ws1, `{"path":"/tmp/ws/p1","storageKey":"`+ws1.Workspace.StorageKey+`"}`, "")
		turn1 := f.mustClaim("turn")

		// Move task from p1 -> p2: cancels p1 run/turn, queues cleanup for p1 workspace, provisions fresh p2 workspace!
		if resp, data := owner.do(http.MethodPatch, "/tasks/"+tk.ID, map[string]any{
			"projectId": p2.ID,
		}); resp.StatusCode != http.StatusOK {
			t.Fatalf("move task p1 -> p2: %d %s", resp.StatusCode, data)
		}
		var turn1Status string
		if err := st.DB().QueryRow(`SELECT status FROM agent_tasks WHERE id = ?`, turn1.ID).Scan(&turn1Status); err != nil {
			t.Fatal(err)
		}
		if turn1Status != "cancelled" {
			t.Fatalf("p1 turn status after project move = %q, want cancelled", turn1Status)
		}
		// Claim queued workspace jobs: should get cleanup for p1 storageKey AND fresh provision for p2 with distinct storageKey.
		var sawCleanup1, sawProvision2 bool
		var ws2 *claimedJob
		for i := 0; i < 4; i++ {
			j := f.claim()
			if j == nil {
				break
			}
			if j.Kind == "workspace" && j.Workspace != nil {
				switch j.Workspace.Op {
				case "cleanup":
					if j.Workspace.StorageKey == ws1.Workspace.StorageKey {
						sawCleanup1 = true
					}
					f.complete(j, `{}`, "")
				case "provision":
					if j.Workspace.StorageKey != ws1.Workspace.StorageKey {
						sawProvision2 = true
						ws2 = j
					}
				}
			}
		}
		if !sawCleanup1 || !sawProvision2 || ws2 == nil {
			t.Fatalf("expected cleanup for p1 (%v) and fresh provision for p2 (%v)", sawCleanup1, sawProvision2)
		}
		f.complete(ws2, `{"path":"/tmp/ws/p2","storageKey":"`+ws2.Workspace.StorageKey+`"}`, "")

		// Hard DELETE /tasks/{id}: must enqueue a detached (room_task_id IS NULL) cleanup job that survives cascade delete!
		if resp, data := owner.do(http.MethodDelete, "/tasks/"+tk.ID, nil); resp.StatusCode != http.StatusNoContent {
			t.Fatalf("delete task: %d %s", resp.StatusCode, data)
		}
		var detachedCount int
		if err := st.DB().QueryRow(
			`SELECT COUNT(*) FROM agent_tasks WHERE room_task_id IS NULL AND kind = 'workspace' AND step_id = 'delete-cleanup' AND status = 'queued'`,
		).Scan(&detachedCount); err != nil {
			t.Fatal(err)
		}
		if detachedCount != 1 {
			t.Fatalf("expected 1 detached delete-cleanup job surviving cascade delete, got %d", detachedCount)
		}
	})
}

func TestR3SwitchAndDurableCleanups(t *testing.T) {
	t.Run("R3_1_handler_workflow_and_state_category_switches_never_auto_activate_private_agent", func(t *testing.T) {
		srv, st := newTestServerAndStore(t, githubConfig(t))
		f := newTableFixtureOn(t, srv)
		owner := f.c
		member := addTeamMember(t, st, owner.base, owner.team, "r3m@example.com", "R3 Member", models.RoleMember)
		admin := addTeamMember(t, st, owner.base, owner.team, "r3a@example.com", "R3 Admin", models.RoleAdmin)

		// Create a fresh lightweight project (0 workflows, 0 handlers).
		var lite models.Project
		_, data := owner.do(http.MethodPost, "/projects", map[string]any{"name": "SwitchLite", "key": "SWL"})
		owner.mustJSON(data, &lite)

		// Fetch states and builtin skill.
		_, stData := owner.do(http.MethodGet, "/projects/"+lite.ID+"/states", nil)
		var states []models.ProjectState
		owner.mustJSON(stData, &states)
		stateByCat := map[models.TaskStatus]models.ProjectState{}
		for _, s := range states {
			stateByCat[s.Category] = s
		}
		_, skData := owner.do(http.MethodGet, "/skills", nil)
		var skills []models.Skill
		owner.mustJSON(skData, &skills)
		if len(skills) == 0 {
			t.Fatal("expected builtin skills")
		}

		// Owner creates lightweight BACKLOG task with private agent -> armed MUST be 0!
		resp, data := owner.do(http.MethodPost, "/tasks", map[string]any{
			"title":           "Switch test",
			"projectId":       lite.ID,
			"status":          "backlog",
			"assigneeAgentId": f.agentID,
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create backlog task: %d %s", resp.StatusCode, data)
		}
		var tk models.Task
		owner.mustJSON(data, &tk)
		checkArmedAndJobs := func(label string, wantArmed, wantJobs int) {
			t.Helper()
			var armed, jobs int
			_ = st.DB().QueryRow(`SELECT direct_agent_armed FROM tasks WHERE id = ?`, tk.ID).Scan(&armed)
			_ = st.DB().QueryRow(`SELECT COUNT(*) FROM agent_tasks WHERE room_task_id = ?`, tk.ID).Scan(&jobs)
			if armed != wantArmed || jobs != wantJobs {
				t.Fatalf("%s: armed=%d jobs=%d, want armed=%d jobs=%d", label, armed, jobs, wantArmed, wantJobs)
			}
		}
		checkArmedAndJobs("after backlog create", 0, 0)

		// Owner adds an agent handler to In Progress only.
		if resp, data := owner.do(http.MethodPatch, "/states/"+stateByCat[models.StatusInProgress].ID, map[string]any{
			"handler": "agent", "agentId": f.agentID, "skillId": skills[0].ID,
		}); resp.StatusCode != http.StatusOK {
			t.Fatalf("add handler to In Progress: %d %s", resp.StatusCode, data)
		}

		// Member moves task to Todo while handler exists -> allowed (workflow project), armed=0, jobs=0!
		if resp, data := member.do(http.MethodPatch, "/tasks/"+tk.ID, map[string]any{"status": "todo"}); resp.StatusCode != http.StatusOK {
			t.Fatalf("member move to todo under handler: %d %s", resp.StatusCode, data)
		}
		checkArmedAndJobs("after member todo under handler", 0, 0)

		// Admin cannot bypass by moving task to projectId:null -> 403!
		if resp, data := admin.do(http.MethodPatch, "/tasks/"+tk.ID, map[string]any{"projectId": nil}); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("admin direct move = %d %s, want 403", resp.StatusCode, data)
		}

		// Admin removes the handler from In Progress -> task MUST stay armed=0 and queue 0 jobs!
		if resp, data := admin.do(http.MethodPatch, "/states/"+stateByCat[models.StatusInProgress].ID, map[string]any{
			"handler": "",
		}); resp.StatusCode != http.StatusOK {
			t.Fatalf("remove handler: %d %s", resp.StatusCode, data)
		}
		checkArmedAndJobs("after admin removes last handler", 0, 0)

		// Member or admin trying to activate dormant task in todo -> 403!
		if resp, data := admin.do(http.MethodPatch, "/tasks/"+tk.ID, map[string]any{"status": "in_progress"}); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("admin activating dormant task = %d %s, want 403", resp.StatusCode, data)
		}
		checkArmedAndJobs("after admin denied activation", 0, 0)

		// State category edit protection: create backlog task assigned to owner's agent,
		// change Backlog state's category to todo via PATCH /states/{id} -> task MUST stay armed=0, jobs=0!
		var catProj models.Project
		_, data = owner.do(http.MethodPost, "/projects", map[string]any{"name": "CatSwitch", "key": "CSW"})
		owner.mustJSON(data, &catProj)
		_, stData = owner.do(http.MethodGet, "/projects/"+catProj.ID+"/states", nil)
		var catStates []models.ProjectState
		owner.mustJSON(stData, &catStates)
		var backlogStateID string
		for _, s := range catStates {
			if s.Category == models.StatusBacklog {
				backlogStateID = s.ID
			}
		}
		resp, data = owner.do(http.MethodPost, "/tasks", map[string]any{
			"title":           "Category edit task",
			"projectId":       catProj.ID,
			"status":          "backlog",
			"assigneeAgentId": f.agentID,
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create cat task: %d %s", resp.StatusCode, data)
		}
		var catTask models.Task
		owner.mustJSON(data, &catTask)
		if resp, data := admin.do(http.MethodPatch, "/states/"+backlogStateID, map[string]any{
			"category": "todo",
		}); resp.StatusCode != http.StatusOK {
			t.Fatalf("admin edit state category: %d %s", resp.StatusCode, data)
		}
		var catArmed, catJobs int
		_ = st.DB().QueryRow(`SELECT direct_agent_armed FROM tasks WHERE id = ?`, catTask.ID).Scan(&catArmed)
		_ = st.DB().QueryRow(`SELECT COUNT(*) FROM agent_tasks WHERE room_task_id = ?`, catTask.ID).Scan(&catJobs)
		if catArmed != 0 || catJobs != 0 {
			t.Fatalf("state category edit activated private agent: armed=%d jobs=%d", catArmed, catJobs)
		}

		// Attaching a workflow to a lightweight project disarms already-armed tasks so removing it never revives them.
		var wfProj models.Project
		_, data = owner.do(http.MethodPost, "/projects", map[string]any{"name": "WfSwitch", "key": "WFS"})
		owner.mustJSON(data, &wfProj)
		resp, data = owner.do(http.MethodPost, "/tasks", map[string]any{
			"title":           "Armed then workflow",
			"projectId":       wfProj.ID,
			"status":          "todo",
			"assigneeAgentId": f.agentID,
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create armed task: %d %s", resp.StatusCode, data)
		}
		var wfTask models.Task
		owner.mustJSON(data, &wfTask)
		var wfArmed int
		_ = st.DB().QueryRow(`SELECT direct_agent_armed FROM tasks WHERE id = ?`, wfTask.ID).Scan(&wfArmed)
		if wfArmed != 1 {
			t.Fatalf("expected initial armed=1 for direct todo task, got %d", wfArmed)
		}
		wfYAML := "name: gate\non: {states: [\"In Progress\"]}\nsteps:\n  - {note: hi}\n"
		resp, data = owner.do(http.MethodPost, "/workflows", map[string]any{
			"slug": "gate", "yaml": wfYAML,
		})
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
			t.Fatalf("create workflow: %d %s", resp.StatusCode, data)
		}
		var wf struct{ ID string }
		owner.mustJSON(data, &wf)
		if resp, data := owner.do(http.MethodPost, "/projects/"+wfProj.ID+"/workflows/"+wf.ID, map[string]any{}); resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusNoContent {
			t.Fatalf("attach workflow: %d %s", resp.StatusCode, data)
		}
		_ = st.DB().QueryRow(`SELECT direct_agent_armed FROM tasks WHERE id = ?`, wfTask.ID).Scan(&wfArmed)
		if wfArmed != 0 {
			t.Fatalf("attaching workflow must disarm direct tasks, got armed=%d", wfArmed)
		}
		if resp, data := admin.do(http.MethodDelete, "/projects/"+wfProj.ID+"/workflows/"+wf.ID, nil); resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
			t.Fatalf("detach workflow: %d %s", resp.StatusCode, data)
		}
		_ = st.DB().QueryRow(`SELECT direct_agent_armed FROM tasks WHERE id = ?`, wfTask.ID).Scan(&wfArmed)
		if wfArmed != 0 {
			t.Fatalf("detaching workflow must keep task disarmed, got armed=%d", wfArmed)
		}
	})

	t.Run("R3_4_R3_6_room_hides_workspace_path_and_workspace_cleanups_survives_no_agent_and_delete", func(t *testing.T) {
		srv, st := newTestServerAndStore(t, githubConfig(t))
		f := newTableFixtureOn(t, srv)
		owner := f.c

		var lite models.Project
		_, data := owner.do(http.MethodPost, "/projects", map[string]any{"name": "CleanupLite", "key": "CLL"})
		owner.mustJSON(data, &lite)

		resp, data := owner.do(http.MethodPost, "/tasks", map[string]any{
			"title":           "Durable cleanup task",
			"projectId":       lite.ID,
			"status":          "todo",
			"assigneeAgentId": f.agentID,
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create task: %d %s", resp.StatusCode, data)
		}
		var tk models.Task
		owner.mustJSON(data, &tk)

		ws := f.mustClaim("workspace")
		storageKey := ws.Workspace.StorageKey
		f.complete(ws, `{"path":"/Users/alice/workspaces/worktree-secret","branch":"cotask/cll-1","base":"main","git":true,"executionMode":"worktree","storageKey":"`+storageKey+`"}`, "")

		// R3-4: GetRoom must hide workspace.path even in worktree mode!
		_, roomData := owner.do(http.MethodGet, "/tasks/"+tk.ID+"/room", nil)
		if strings.Contains(string(roomData), "/Users/alice/workspaces/worktree-secret") {
			t.Fatalf("GetRoom leaked worktree host path: %s", roomData)
		}

		// Remove all agents from the team so ErrNoAgent hits during hard DeleteTask!
		if _, err := st.DB().Exec(`DELETE FROM agents WHERE id = ?`, f.agentID); err != nil {
			t.Fatal(err)
		}
		if resp, data := owner.do(http.MethodDelete, "/tasks/"+tk.ID, nil); resp.StatusCode != http.StatusNoContent {
			t.Fatalf("delete task with no agents: %d %s", resp.StatusCode, data)
		}

		// R3-6: workspace_cleanups row MUST survive DeleteTask and remain status='pending' with cleanup_job_id IS NULL!
		var wcStatus string
		var wcJobID *string
		if err := st.DB().QueryRow(`SELECT status, cleanup_job_id FROM workspace_cleanups WHERE storage_key = ?`, storageKey).
			Scan(&wcStatus, &wcJobID); err != nil {
			t.Fatalf("workspace_cleanups row missing after DeleteTask+ErrNoAgent: %v", err)
		}
		if wcStatus != "pending" || wcJobID != nil {
			t.Fatalf("unexpected workspace_cleanups state: status=%q jobId=%v", wcStatus, wcJobID)
		}

		// Re-add an agent on the same runtime/daemon, run Engine.Sweep -> detached cleanup job enqueued!
		resp, data = owner.do(http.MethodPost, "/agents", map[string]any{
			"name": "ReturnedAgent", "runtimeId": f.runtimeID,
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("re-create agent: %d %s", resp.StatusCode, data)
		}
		if err := engine.New(st).Sweep(t.Context()); err != nil {
			t.Fatalf("Engine.Sweep: %v", err)
		}
		cleanupJob := f.mustClaim("workspace")
		if cleanupJob.Workspace == nil || cleanupJob.Workspace.Op != "cleanup" || cleanupJob.Workspace.StorageKey != storageKey {
			t.Fatalf("expected swept cleanup job for %s, got %+v", storageKey, cleanupJob.Workspace)
		}
		f.complete(cleanupJob, `{}`, "")

		// Completing the cleanup job marks workspace_cleanups status='completed'!
		if err := st.DB().QueryRow(`SELECT status FROM workspace_cleanups WHERE storage_key = ?`, storageKey).Scan(&wcStatus); err != nil {
			t.Fatal(err)
		}
		if wcStatus != "completed" {
			t.Fatalf("expected workspace_cleanups status='completed' after job completion, got %q", wcStatus)
		}
	})
}

func TestR4SweepDedupAndLightweightNoopStateEdit(t *testing.T) {
	t.Run("R4_6_single_active_cleanup_job_per_storage_key_across_sweeps", func(t *testing.T) {
		srv, st := newTestServerAndStore(t, githubConfig(t))
		f := newTableFixtureOn(t, srv)
		owner := f.c

		var lite models.Project
		_, data := owner.do(http.MethodPost, "/projects", map[string]any{"name": "DedupLite", "key": "DDL"})
		owner.mustJSON(data, &lite)

		resp, data := owner.do(http.MethodPost, "/tasks", map[string]any{
			"title":           "Cleanup dedup task",
			"projectId":       lite.ID,
			"status":          "todo",
			"assigneeAgentId": f.agentID,
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create task: %d %s", resp.StatusCode, data)
		}
		var tk models.Task
		owner.mustJSON(data, &tk)

		ws := f.mustClaim("workspace")
		storageKey := ws.Workspace.StorageKey
		f.complete(ws, `{"path":"/Users/alice/ws/ddl-1","branch":"cotask/ddl-1","base":"main","git":true,"executionMode":"worktree","storageKey":"`+storageKey+`"}`, "")

		// Close task to Done -> queues cleanup job.
		if resp, data := owner.do(http.MethodPatch, "/tasks/"+tk.ID, map[string]any{
			"status":      "done",
			"force":       true,
			"closeReason": "cleanup dedup test",
		}); resp.StatusCode != http.StatusOK {
			t.Fatalf("close task: %d %s", resp.StatusCode, data)
		}
		cl := f.mustClaim("workspace")
		if cl.Workspace == nil || cl.Workspace.Op != "cleanup" || cl.Workspace.StorageKey != storageKey {
			t.Fatalf("expected cleanup job for %s, got %+v", storageKey, cl.Workspace)
		}

		// Simulate terminal quarantine failure on the claimed job row before sweep.
		if _, err := st.DB().Exec(`UPDATE agent_tasks SET status = 'failed', error = 'quarantining replaced directory' WHERE id = ?`, cl.ID); err != nil {
			t.Fatal(err)
		}

		eng := engine.New(st)
		for pass := 1; pass <= 3; pass++ {
			if err := eng.Sweep(t.Context()); err != nil {
				t.Fatalf("sweep pass %d: %v", pass, err)
			}
			var activeCount int
			if err := st.DB().QueryRow(
				`SELECT COUNT(*) FROM agent_tasks
				  WHERE kind = 'workspace' AND status IN ('queued', 'dispatched', 'running')
				    AND payload LIKE ?`, "%"+storageKey+"%",
			).Scan(&activeCount); err != nil {
				t.Fatal(err)
			}
			if activeCount != 1 {
				t.Fatalf("pass %d: active cleanup jobs for %s = %d, want 1", pass, storageKey, activeCount)
			}
		}
	})

	t.Run("R4_7_noop_and_link_only_state_edits_preserve_arming_and_real_disarm_bumps_version", func(t *testing.T) {
		srv, st := newTestServerAndStore(t, githubConfig(t))
		f := newTableFixtureOn(t, srv)
		owner := f.c

		var lite models.Project
		_, data := owner.do(http.MethodPost, "/projects", map[string]any{"name": "NoopLite", "key": "NPL"})
		owner.mustJSON(data, &lite)

		_, stData := owner.do(http.MethodGet, "/projects/"+lite.ID+"/states", nil)
		var states []models.ProjectState
		owner.mustJSON(stData, &states)
		byCat := map[models.TaskStatus]models.ProjectState{}
		for _, s := range states {
			byCat[s.Category] = s
		}
		_, skData := owner.do(http.MethodGet, "/skills", nil)
		var skills []models.Skill
		owner.mustJSON(skData, &skills)

		resp, data := owner.do(http.MethodPost, "/tasks", map[string]any{
			"title":           "Armed lightweight task",
			"projectId":       lite.ID,
			"status":          "todo",
			"assigneeAgentId": f.agentID,
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create task: %d %s", resp.StatusCode, data)
		}
		var tk models.Task
		owner.mustJSON(data, &tk)
		_ = f.mustClaim("workspace")

		var armed, v0 int
		if err := st.DB().QueryRow(`SELECT direct_agent_armed, version FROM tasks WHERE id = ?`, tk.ID).Scan(&armed, &v0); err != nil {
			t.Fatal(err)
		}
		if armed != 1 {
			t.Fatalf("expected initial direct_agent_armed=1, got %d", armed)
		}

		// Saving unchanged empty handler "" -> "" MUST preserve direct_agent_armed=1.
		if resp, data := owner.do(http.MethodPatch, "/states/"+byCat[models.StatusTodo].ID, map[string]any{
			"handler": "",
		}); resp.StatusCode != http.StatusOK {
			t.Fatalf("noop empty handler PATCH: %d %s", resp.StatusCode, data)
		}
		var v1 int
		_ = st.DB().QueryRow(`SELECT direct_agent_armed, version FROM tasks WHERE id = ?`, tk.ID).Scan(&armed, &v1)
		if armed != 1 || v1 != v0 {
			t.Fatalf("noop handler PATCH unexpectedly disarmed or bumped version: armed=%d v=%d (was %d)", armed, v1, v0)
		}

		// Editing next/back links only (no handler added) MUST preserve direct_agent_armed=1.
		if resp, data := owner.do(http.MethodPatch, "/states/"+byCat[models.StatusTodo].ID, map[string]any{
			"nextStateId": byCat[models.StatusInProgress].ID,
		}); resp.StatusCode != http.StatusOK {
			t.Fatalf("nextStateId-only PATCH: %d %s", resp.StatusCode, data)
		}
		_ = st.DB().QueryRow(`SELECT direct_agent_armed, version FROM tasks WHERE id = ?`, tk.ID).Scan(&armed, &v1)
		if armed != 1 || v1 != v0 {
			t.Fatalf("link-only PATCH unexpectedly disarmed or bumped version: armed=%d v=%d (was %d)", armed, v1, v0)
		}

		// Attaching a real agent handler suspends direct mode -> disarms AND bumps version!
		if resp, data := owner.do(http.MethodPatch, "/states/"+byCat[models.StatusInProgress].ID, map[string]any{
			"handler": "agent", "agentId": f.agentID, "skillId": skills[0].ID,
		}); resp.StatusCode != http.StatusOK {
			t.Fatalf("add real handler PATCH: %d %s", resp.StatusCode, data)
		}
		var v2 int
		_ = st.DB().QueryRow(`SELECT direct_agent_armed, version FROM tasks WHERE id = ?`, tk.ID).Scan(&armed, &v2)
		if armed != 0 || v2 <= v0 {
			t.Fatalf("real handler suspend must disarm and bump version: armed=%d v=%d (was %d)", armed, v2, v0)
		}
	})
}
