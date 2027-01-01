package httpapi_test

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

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
