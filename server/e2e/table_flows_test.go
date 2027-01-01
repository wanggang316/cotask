//go:build e2e

package e2e

import (
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// deliveries returns "verdict" of every delivery in the room, in order.
func (w *world) verdicts(id string) string {
	var out []string
	for _, ev := range w.events(id) {
		if ev.Type == "delivery" {
			out = append(out, ev.Payload["verdict"].(string))
		}
	}
	return strings.Join(out, " ")
}

// ownerSaid reports whether the owner wrote a message with the text.
func (w *world) ownerSaid(id, text string) bool {
	for _, ev := range w.events(id) {
		if ev.Type == "message" && ev.Payload["by"] == "owner" && strings.Contains(ev.Payload["text"].(string), text) {
			return true
		}
	}
	return false
}

// movedBy returns who moved the task to the state.
func (w *world) movedBy(id, state string) string {
	by := ""
	for _, ev := range w.events(id) {
		if ev.Type == "state_changed" && ev.Payload["to"] == state {
			by, _ = ev.Payload["by"].(string)
		}
	}
	return by
}

// TestTableFlows walks the flows of the state table and the owner with the
// real server, the real daemon, git worktrees and the CLI that the scripted
// agent calls. The subtests share one installation and run in order.
func TestTableFlows(t *testing.T) {
	w := newTableWorld(t)

	t.Run("a task goes from Todo to Done and the owner approves the merge", func(t *testing.T) {
		w.t = t
		tk := w.newTask("Add CSV export", "Todo")
		done := w.waitState(tk.ID, "Done", "done")
		if done.Status != "done" {
			t.Fatalf("status of a done task: %+v", done)
		}
		w.git("fetch", "-q", "origin")
		if !strings.Contains(w.git("log", "--oneline", "origin/main"), "feat: work on ENG-1") {
			t.Fatal("the merge must reach the remote base branch")
		}
		if got := w.verdicts(tk.ID); got != "done done done" {
			t.Fatalf("verdicts of build, review and merge: %s", got)
		}
		if by := w.movedBy(tk.ID, "Merging"); by != "owner" {
			t.Fatalf("the owner approves the merge, got %q", by)
		}
		if by := w.movedBy(tk.ID, "In Review"); by != "workflow" {
			t.Fatalf("the verdict of the builder moves the task, got %q", by)
		}
		if !w.ownerSaid(tk.ID, "Approved") {
			t.Fatal("the owner tells the person what it did")
		}
		// The owner works in its own directory, not in the worktree.
		for _, ev := range w.events(tk.ID) {
			if ev.Type == "turn_started" && ev.Payload["role"] == "owner" {
				return
			}
		}
		t.Fatal("the timeline has no owner turn")
	})

	t.Run("a review with findings sends the task back, then the second review passes", func(t *testing.T) {
		w.t = t
		tk := w.newTask("Fix after review [review-once]", "Todo")
		w.waitState(tk.ID, "Done", "done")
		if got := w.verdicts(tk.ID); got != "done changes done done done" {
			t.Fatalf("verdicts: %s", got)
		}
		if by := w.movedBy(tk.ID, "In Progress"); by != "workflow" {
			t.Fatalf("the review sends the task back, got %q", by)
		}
	})

	t.Run("the owner makes a backlog request clear, writes the spec and starts the work", func(t *testing.T) {
		w.t = t
		tk := w.newTask("Bulk edit priority", "Backlog")
		// Nobody wrote yet: no agent runs.
		time.Sleep(1500 * time.Millisecond)
		if got := w.task(tk.ID); got.RoomStatus != "idle" || strings.Contains(w.eventTypes(tk.ID), "turn_started") {
			t.Fatalf("a backlog task must wait for the person: %+v", got)
		}

		w.say(tk.ID, "Select several issues and set the priority.")
		asked := w.waitState(tk.ID, "Backlog", "needs_input")
		if !strings.Contains(asked.RoomDetail, "All matching issues") {
			t.Fatalf("the person must see the question of the owner: %q", asked.RoomDetail)
		}
		w.say(tk.ID, "All matching issues. Start the work.")
		done := w.waitState(tk.ID, "Done", "done")
		if !strings.Contains(done.Description, "## Acceptance criteria") {
			t.Fatalf("the owner writes the spec into the task: %q", done.Description)
		}
		if by := w.movedBy(tk.ID, "Todo"); by != "owner" {
			t.Fatalf("the owner starts the work, got %q", by)
		}
	})

	t.Run("the owner answers a blocked implementer and the work continues", func(t *testing.T) {
		w.t = t
		tk := w.newTask("Export format [blocked] [owner-answers]", "Todo")
		w.waitState(tk.ID, "Done", "done")
		if !w.ownerSaid(tk.ID, "Use CSV.") {
			t.Fatal("the answer of the owner must be in the room")
		}
		if got := w.verdicts(tk.ID); !strings.HasPrefix(got, "blocked done") {
			t.Fatalf("verdicts: %s", got)
		}
	})

	t.Run("the owner hands a problem it cannot solve to the person", func(t *testing.T) {
		w.t = t
		tk := w.newTask("Export format [blocked]", "Todo")
		stuck := w.waitState(tk.ID, "In Progress", "needs_input")
		if !strings.Contains(stuck.RoomDetail, "I cannot decide this") {
			t.Fatalf("the person must see what the owner needs: %q", stuck.RoomDetail)
		}
		r := w.room(tk.ID)
		if r.Run == nil || r.Run.Attention == nil || strings.Join(r.Run.Attention.Actions, ",") != "restart,cancel" {
			t.Fatalf("the run still waits with its actions: %+v", r.Run)
		}
		// The person answers. The owner wakes for the message, but the
		// problem is the same, so the decision stays with the person.
		w.say(tk.ID, "Use CSV.")
		w.resolve(tk.ID, "restart")
		w.waitState(tk.ID, "Done", "done")
	})

	t.Run("an implementer that never delivers goes to the owner after three turns, then to the person", func(t *testing.T) {
		w.t = t
		tk := w.newTask("Never delivers [silent]", "Todo")
		w.waitState(tk.ID, "In Progress", "needs_input")
		handler, owner := 0, 0
		for _, ev := range w.events(tk.ID) {
			if ev.Type == "turn_started" {
				if ev.Payload["role"] == "owner" {
					owner++
				} else {
					handler++
				}
			}
		}
		if handler != 3 || owner != 1 {
			t.Fatalf("turns: %d of the handler, %d of the owner", handler, owner)
		}
		w.resolve(tk.ID, "cancel")
		w.waitTask(tk.ID, "the cancelled run leaves the room idle", func(t task) bool { return t.RoomStatus == "idle" })
	})

	t.Run("a project can keep the approval of a merge for the person", func(t *testing.T) {
		w.t = t
		if code := w.call("PATCH", "/projects/"+w.projectID, map[string]any{"ownerMayMerge": false}, nil); code != 200 {
			t.Fatalf("update the project: %d", code)
		}
		defer w.call("PATCH", "/projects/"+w.projectID, map[string]any{"ownerMayMerge": true}, nil)

		tk := w.newTask("Needs a person to approve", "Todo")
		gate := w.waitState(tk.ID, "Reviewed", "needs_input")
		if !strings.Contains(gate.RoomDetail, "Please approve the merge") {
			t.Fatalf("the owner asks the person: %q", gate.RoomDetail)
		}
		w.git("fetch", "-q", "origin")
		if strings.Contains(w.git("log", "--oneline", "origin/main"), tk.Identifier) {
			t.Fatal("nothing may reach the base branch before the person approves")
		}
		w.move(tk.ID, "Merging")
		w.waitState(tk.ID, "Done", "done")
		if by := w.movedBy(tk.ID, "Merging"); by != "user" {
			t.Fatalf("the person approves the merge, got %q", by)
		}
	})

	t.Run("the owner splits a task, and the end of the sub-task ends the parent", func(t *testing.T) {
		w.t = t
		parent := w.newTask("Large export [split]", "Backlog")
		w.say(parent.ID, "This is too large for one change.")
		var children []task
		w.eventually("the owner creates a sub-task", 30*time.Second, func() bool {
			w.call("GET", "/tasks?parentId="+parent.ID, nil, &children)
			return len(children) == 1
		})
		child := w.waitState(children[0].ID, "Done", "done")
		if !strings.HasPrefix(child.Title, "Part of "+parent.Identifier) {
			t.Fatalf("the sub-task: %+v", child)
		}
		w.waitState(parent.ID, "Done", "done")
		if by := w.movedBy(parent.ID, "Done"); by != "owner" {
			t.Fatalf("the owner closes the parent, got %q", by)
		}
	})

	t.Run("the person stops a running turn and tries it again", func(t *testing.T) {
		w.t = t
		tk := w.newTask("Takes long [slow]", "Todo")
		w.waitTask(tk.ID, "the handler works", func(task) bool {
			r := w.room(tk.ID)
			return r.Run != nil && r.Run.WaitKind == "turn" && r.Workspace != nil
		})
		r := w.room(tk.ID)
		if r.Workspace.Path != "" {
			t.Fatalf("expected hidden workspace path in room, got %q", r.Workspace.Path)
		}
		wtPath := w.worktreePath(r.Workspace.Branch)
		if wtPath == "" {
			t.Fatalf("worktree for branch %q not found", r.Workspace.Branch)
		}
		w.eventually("the agent started", 15*time.Second, func() bool {
			_, err := os.Stat(wtPath + "/.slow-started")
			return err == nil
		})
		if code := w.call("POST", "/tasks/"+r.Run.JobID+"/cancel", nil, nil); code != http.StatusNoContent {
			t.Fatalf("stop the turn: %d", code)
		}
		// A stopped turn is a decision of the person: the owner escalates it.
		w.waitState(tk.ID, "In Progress", "needs_input")
		w.resolve(tk.ID, "retry")
		w.waitState(tk.ID, "Done", "done")
	})
}
