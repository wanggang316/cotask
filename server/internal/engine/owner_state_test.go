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
	h.say("Need a clarification.")
	turn := h.ownerJob()
	h.s.jobs[turn.ID].Status = JobRunning

	// Stamp fields written by newer/bridge binaries (e.g. PR #130 owner grant
	// metadata and PR #129 fields) directly into the persisted context JSON.
	doc := decodeContextJSON(t, h.s.contexts[taskID])
	doc["futureFlag"] = true
	owner := doc["owner"].(map[string]any)
	owner["projectId"] = projectID
	owner["generation"] = float64(2)
	owner["transferGeneration"] = float64(3)
	owner["transferPending"] = true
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
	if afterOwner["transferPending"] != true {
		t.Fatalf("sweep stripped owner.transferPending: %v", afterOwner)
	}
	if ask, ok := afterOwner["ask"].(map[string]any); !ok || ask["failed"] != true {
		t.Fatalf("sweep stripped owner.ask.failed: %v", afterOwner["ask"])
	}

	// Delivering the owner reply while the job stays running, followed by
	// another sweep (matching replay.py scan(True)), must keep the owner grant.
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
	if replyOwner["replied"] != true {
		t.Fatalf("expected owner.replied=true, got %v", replyOwner["replied"])
	}

	// Completing the job without starting a new turn must still keep the grant
	// fields so an upgraded server can inspect the previous turn's origin.
	h.complete(turn, "")
	afterDone := decodeContextJSON(t, h.s.contexts[taskID])
	doneOwner := afterDone["owner"].(map[string]any)
	if doneOwner["projectId"] != projectID || doneOwner["generation"] != float64(2) || doneOwner["transferGeneration"] != float64(3) {
		t.Fatalf("job completion stripped owner grant fields: %v", doneOwner)
	}
	if _, stillActive := doneOwner["jobId"]; stillActive {
		t.Fatalf("expected completed jobId to be cleared, got %v", doneOwner["jobId"])
	}

	// Starting a brand-new turn on this older binary must NOT falsely stamp
	// the previous turn's unknown owner fields onto the new job, while keeping
	// top-level context unknown fields intact.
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
	for _, key := range []string{"projectId", "generation", "transferGeneration", "transferPending"} {
		if _, leaked := nextOwner[key]; leaked {
			t.Fatalf("new legacy owner turn inherited stale %q=%v", key, nextOwner[key])
		}
	}
}
