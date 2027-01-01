package httpapi_test

import (
	"net/http"
	"strconv"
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
