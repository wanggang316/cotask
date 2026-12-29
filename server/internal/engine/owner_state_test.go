package engine

import (
	"encoding/json"
	"testing"
)

func decodeContextJSON(t *testing.T, raw string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("unmarshal context JSON: %v", err)
	}
	return m
}

func TestSweepPreservesUnknownOwnerFields(t *testing.T) {
	h := newTableHarness(t, "Backlog", "boss")
	projectID := h.s.tasks[taskID].ProjectID
	h.s.settings.OwnerGeneration = 2
	h.s.tasks[taskID].TransferGeneration = 3
	h.say("Need a clarification.")
	turn := h.ownerJob()
	h.s.jobs[turn.ID].Status = JobRunning

	// Stamp unknown fields written by newer releases (e.g. PR #129 fields)
	// directly into the persisted context JSON alongside native owner grant fields.
	doc := decodeContextJSON(t, h.s.contexts[taskID])
	doc["futureFlag"] = true
	owner := doc["owner"].(map[string]any)
	owner["transferPending"] = true
	owner["futureOwnerFlag"] = "v2"
	owner["ask"] = map[string]any{
		"status": OwnerWaiting,
		"text":   "Need input",
		"state":  "Backlog",
		"failed": true,
	}
	patched, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	h.s.contexts[taskID] = string(patched)

	// A periodic sweep while the owner turn is running must not strip unknown
	// fields from task_contexts.state.
	if err := h.e.Sweep(h.ctx); err != nil {
		t.Fatal(err)
	}
	afterSweep := decodeContextJSON(t, h.s.contexts[taskID])
	if afterSweep["futureFlag"] != true {
		t.Fatalf("sweep stripped top-level context field: %v", afterSweep)
	}
	afterOwner := afterSweep["owner"].(map[string]any)
	if afterOwner["projectId"] != projectID {
		t.Fatalf("sweep stripped owner.projectId: got %v, want %q", afterOwner["projectId"], projectID)
	}
	if afterOwner["generation"] != float64(2) || afterOwner["transferGeneration"] != float64(3) {
		t.Fatalf("sweep stripped owner grant generations: %v", afterOwner)
	}
	if afterOwner["transferPending"] != true || afterOwner["futureOwnerFlag"] != "v2" {
		t.Fatalf("sweep stripped unknown owner fields: %v", afterOwner)
	}
	if ask, ok := afterOwner["ask"].(map[string]any); !ok || ask["failed"] != true {
		t.Fatalf("sweep stripped owner.ask.failed: %v", afterOwner["ask"])
	}

	// Delivering the owner reply while the job stays running, followed by
	// another sweep (matching replay.py scan(True)), must keep both the owner
	// grant and unknown owner fields.
	if _, err := h.e.Deliver(h.ctx, turn.Spec.Token, OwnerEscalate, "Please confirm."); err != nil {
		t.Fatal(err)
	}
	if err := h.e.Sweep(h.ctx); err != nil {
		t.Fatal(err)
	}
	afterReply := decodeContextJSON(t, h.s.contexts[taskID])
	replyOwner := afterReply["owner"].(map[string]any)
	if replyOwner["projectId"] != projectID || replyOwner["generation"] != float64(2) || replyOwner["transferGeneration"] != float64(3) {
		t.Fatalf("deliver+sweep stripped owner grant fields: %v", replyOwner)
	}
	if replyOwner["transferPending"] != true || replyOwner["futureOwnerFlag"] != "v2" {
		t.Fatalf("deliver+sweep stripped unknown owner fields: %v", replyOwner)
	}
	if replyOwner["replied"] != true {
		t.Fatalf("expected owner.replied=true, got %v", replyOwner["replied"])
	}

	// Completing the job without starting a new turn must still keep the grant
	// and unknown fields so another binary can inspect the previous turn's origin.
	h.complete(turn, "")
	afterDone := decodeContextJSON(t, h.s.contexts[taskID])
	doneOwner := afterDone["owner"].(map[string]any)
	if doneOwner["projectId"] != projectID || doneOwner["generation"] != float64(2) || doneOwner["transferGeneration"] != float64(3) {
		t.Fatalf("job completion stripped owner grant fields: %v", doneOwner)
	}
	if doneOwner["transferPending"] != true || doneOwner["futureOwnerFlag"] != "v2" {
		t.Fatalf("job completion stripped unknown owner fields: %v", doneOwner)
	}
	if _, stillActive := doneOwner["jobId"]; stillActive {
		t.Fatalf("expected completed jobId to be cleared, got %v", doneOwner["jobId"])
	}

	// Starting a brand-new turn must stamp the current grant metadata and must
	// NOT inherit the previous turn's unknown owner fields, while keeping
	// top-level context unknown fields intact.
	h.s.settings.OwnerGeneration = 4
	h.s.tasks[taskID].TransferGeneration = 5
	h.say("Another follow-up.")
	nextTurn := h.ownerJob()
	if nextTurn.ID == turn.ID {
		t.Fatalf("expected a new owner job, got same id %s", nextTurn.ID)
	}
	afterNext := decodeContextJSON(t, h.s.contexts[taskID])
	if afterNext["futureFlag"] != true {
		t.Fatalf("new turn stripped top-level context field: %v", afterNext)
	}
	nextOwner := afterNext["owner"].(map[string]any)
	if nextOwner["projectId"] != projectID || nextOwner["generation"] != float64(4) || nextOwner["transferGeneration"] != float64(5) {
		t.Fatalf("new turn did not stamp current owner grant: %v", nextOwner)
	}
	for _, key := range []string{"transferPending", "futureOwnerFlag"} {
		if _, leaked := nextOwner[key]; leaked {
			t.Fatalf("new owner turn inherited stale unknown %q=%v", key, nextOwner[key])
		}
	}
}
