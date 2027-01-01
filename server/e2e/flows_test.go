//go:build e2e

package e2e

import (
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// TestFlows walks the flows of a task room with the real server, the real
// daemon, git worktrees and `cotask deliver`. The subtests share one
// installation and run in order; each one uses its own task.
func TestFlows(t *testing.T) {
	w := newWorld(t)

	t.Run("a task goes from Todo to Done with two decisions of the person", func(t *testing.T) {
		w.t = t
		tk := w.newTask("Add CSV export", "Todo")
		w.waitState(tk.ID, "Reviewed", "needs_input")

		// The work is a commit on the task's branch, in its own worktree.
		// Public room responses hide the raw host path.
		r := w.room(tk.ID)
		if r.Run != nil || r.Workspace == nil || r.Workspace.Branch != "cotask/eng-1" || r.Workspace.Base != "main" || r.Workspace.Path != "" {
			t.Fatalf("room at the gate: %+v", r)
		}
		wtPath := w.worktreePath(r.Workspace.Branch)
		if wtPath == "" {
			t.Fatalf("worktree for branch %q not found", r.Workspace.Branch)
		}
		if _, err := os.Stat(wtPath + "/export.csv"); err != nil {
			t.Fatalf("the worktree has no export.csv: %v", err)
		}
		if log := w.git("log", "--oneline", "cotask/eng-1"); !strings.Contains(log, "feat: work on ENG-1") {
			t.Fatalf("branch log: %s", log)
		}
		if strings.Contains(w.git("log", "--oneline", "origin/main"), "ENG-1") {
			t.Fatal("nothing may reach the base branch before the person approves")
		}

		w.move(tk.ID, "Merging")
		done := w.waitState(tk.ID, "Done", "done")
		if done.Status != "done" {
			t.Fatalf("status of a done task: %+v", done)
		}
		w.git("fetch", "-q", "origin")
		if !strings.Contains(w.git("log", "--oneline", "origin/main"), "feat: work on ENG-1") {
			t.Fatal("the merge must reach the remote base branch")
		}
		// teardown removes the worktree and keeps the branch.
		w.eventually("the worktree is removed", 20*time.Second, func() bool {
			_, err := os.Stat(wtPath)
			return os.IsNotExist(err)
		})
		w.git("rev-parse", "--verify", "cotask/eng-1")

		types := w.eventTypes(tk.ID)
		for _, want := range []string{"run_started", "workspace", "turn_started", "delivery", "state_changed", "run_finished"} {
			if !strings.Contains(types, want) {
				t.Errorf("timeline misses %s: %s", want, types)
			}
		}
	})

	t.Run("a new task branch starts from what the last merge put on the remote", func(t *testing.T) {
		w.t = t
		tk := w.newTask("Second task", "Todo")
		w.waitState(tk.ID, "Reviewed", "needs_input")
		// The local main of the repository never moved; the branch still has
		// the commit of the first task, because it starts from origin/main.
		if !strings.Contains(w.git("log", "--oneline", "cotask/eng-2"), "feat: work on ENG-1") {
			t.Fatal("the branch of the second task must contain the merge of the first")
		}
		w.move(tk.ID, "Merging")
		w.waitState(tk.ID, "Done", "done")
	})

	t.Run("review findings go back to the implementer and the review runs again", func(t *testing.T) {
		w.t = t
		tk := w.newTask("Fix after review [review-once]", "Todo")
		w.waitState(tk.ID, "Reviewed", "needs_input")
		var verdicts []string
		var comment string
		for _, ev := range w.events(tk.ID) {
			if ev.Type == "delivery" {
				verdicts = append(verdicts, ev.Payload["role"].(string)+":"+ev.Payload["verdict"].(string))
			}
			if ev.Type == "state_changed" && ev.Payload["to"] == "Reviewed" {
				comment, _ = ev.Payload["comment"].(string)
			}
		}
		want := "implementer:done reviewer:issues implementer:done reviewer:clean"
		if got := strings.Join(verdicts, " "); got != want {
			t.Fatalf("deliveries:\n got %s\nwant %s", got, want)
		}
		if !strings.Contains(comment, "after 1 fix round(s)") {
			t.Fatalf("comment: %q", comment)
		}
	})

	t.Run("a backlog task is discussed with the dispatcher before it is built", func(t *testing.T) {
		w.t = t
		tk := w.newTask("Bulk edit priority", "Backlog")
		// Nobody wrote yet: no agent runs.
		time.Sleep(1500 * time.Millisecond)
		if got := w.task(tk.ID); got.RoomStatus != "idle" || strings.Contains(w.eventTypes(tk.ID), "turn_started") {
			t.Fatalf("a backlog task must wait for the person: %+v", got)
		}

		w.say(tk.ID, "Select several issues and set the priority.")
		w.waitState(tk.ID, "Backlog", "needs_input")
		w.say(tk.ID, "All matching issues.")
		// The dispatcher saves the spec into the task with the CLI.
		spec := w.waitTask(tk.ID, "the spec is in the description", func(t task) bool {
			return strings.Contains(t.Description, "## Acceptance criteria") && t.RoomStatus == "needs_input"
		})
		if !strings.Contains(spec.Description, "AC1") {
			t.Fatalf("description: %q", spec.Description)
		}

		// Moving the task out of Backlog ends the discussion and starts the build.
		w.move(tk.ID, "Todo")
		w.waitState(tk.ID, "Reviewed", "needs_input")
		if types := w.eventTypes(tk.ID); !strings.Contains(types, "message") {
			t.Fatalf("the messages are part of the timeline: %s", types)
		}
	})

	t.Run("a blocked agent gets the answer of the person and continues", func(t *testing.T) {
		w.t = t
		tk := w.newTask("Export format [blocked]", "Todo")
		w.waitState(tk.ID, "In Progress", "needs_input")
		r := w.room(tk.ID)
		if r.Run == nil || r.Run.Attention == nil || r.Run.Attention.Kind != "step" ||
			strings.Join(r.Run.Attention.Actions, ",") != "restart,cancel" {
			t.Fatalf("attention of a blocked run: %+v", r.Run)
		}
		w.say(tk.ID, "Use CSV.")
		w.resolve(tk.ID, "restart")
		w.waitState(tk.ID, "Reviewed", "needs_input")
	})

	t.Run("an agent that never delivers is tried three times, then the person cancels the run", func(t *testing.T) {
		w.t = t
		tk := w.newTask("Never delivers [silent]", "Todo")
		w.waitState(tk.ID, "In Progress", "needs_input")
		turns := strings.Count(w.eventTypes(tk.ID), "turn_started")
		if turns != 3 {
			t.Fatalf("turns before attention: %d", turns)
		}
		r := w.room(tk.ID)
		if r.Run.Attention.Kind != "turns" || !strings.Contains(r.Run.Attention.Reason, "without the delivery") {
			t.Fatalf("attention: %+v", r.Run.Attention)
		}
		w.resolve(tk.ID, "cancel")
		w.waitTask(tk.ID, "the cancelled run leaves the room idle", func(t task) bool { return t.RoomStatus == "idle" })
		if w.room(tk.ID).Run != nil {
			t.Fatal("no run may stay active after a cancel")
		}
	})

	t.Run("an incomplete delivery waits for the person to accept it", func(t *testing.T) {
		w.t = t
		tk := w.newTask("Short handoff [incomplete]", "Todo")
		w.waitState(tk.ID, "In Progress", "needs_input")
		r := w.room(tk.ID)
		if r.Run.Attention.Kind != "incomplete_delivery" || !strings.Contains(r.Run.Attention.Reason, "## Verification") {
			t.Fatalf("attention: %+v", r.Run.Attention)
		}
		w.resolve(tk.ID, "accept")
		w.waitState(tk.ID, "Reviewed", "needs_input")
	})

	t.Run("the person stops a running turn and tries it again", func(t *testing.T) {
		w.t = t
		tk := w.newTask("Takes long [slow]", "Todo")
		w.waitDetail(tk.ID, "implementer is working")
		job := w.room(tk.ID).Run.JobID
		time.Sleep(time.Second) // let the agent process start
		if code := w.call("POST", "/tasks/"+job+"/cancel", nil, nil); code != http.StatusNoContent {
			t.Fatalf("stop the turn: %d", code)
		}
		stopped := w.waitState(tk.ID, "In Progress", "needs_input")
		if !strings.Contains(stopped.RoomDetail, "was stopped") {
			t.Fatalf("detail: %q", stopped.RoomDetail)
		}
		w.resolve(tk.ID, "retry")
		w.waitState(tk.ID, "Reviewed", "needs_input")
	})

	t.Run("a turn that the daemon lost in a restart runs again", func(t *testing.T) {
		w.t = t
		tk := w.newTask("Survives a restart [slow]", "Todo")
		w.waitDetail(tk.ID, "implementer is working")
		time.Sleep(time.Second)
		w.stopDaemon()
		w.startDaemon()
		w.waitState(tk.ID, "Reviewed", "needs_input")
		if types := w.eventTypes(tk.ID); strings.Count(types, "turn_started") < 3 {
			t.Fatalf("the implementer turn must have run twice, then the review: %s", types)
		}
	})

	t.Run("an agent runs as many turns at a time as its limit allows", func(t *testing.T) {
		w.t = t
		first := w.newTask("First of two [slow]", "Todo")
		w.waitDetail(first.ID, "implementer is working")
		second := w.newTask("Second of two [slow]", "Todo")
		w.waitTask(second.ID, "the second turn waits for the agent", func(task) bool {
			r := w.room(second.ID)
			return r.Run != nil && strings.Contains(r.Run.Waiting, "its limit")
		})

		w.call("PATCH", "/agents/"+w.agentID, map[string]any{"maxConcurrentTasks": 2}, nil)
		w.waitTask(second.ID, "both turns run", func(task) bool {
			var a struct{ RunningTasks int }
			w.call("GET", "/agents/"+w.agentID, nil, &a)
			return a.RunningTasks == 2
		})

		// Stop all: both rooms ask for a person, and the agent is free.
		w.call("POST", "/agents/"+w.agentID+"/cancel-jobs", nil, nil)
		w.waitState(first.ID, "In Progress", "needs_input")
		w.waitState(second.ID, "In Progress", "needs_input")
		w.call("PATCH", "/agents/"+w.agentID, map[string]any{"maxConcurrentTasks": 1}, nil)
		w.resolve(first.ID, "cancel")
		w.resolve(second.ID, "cancel")
	})

	t.Run("an archived agent takes no work until it is restored", func(t *testing.T) {
		w.t = t
		w.call("POST", "/agents/"+w.agentID+"/archive", nil, nil)
		tk := w.newTask("Needs an archived agent", "Todo")
		blocked := w.waitState(tk.ID, "In Progress", "needs_input")
		if !strings.Contains(blocked.RoomDetail, "is archived") {
			t.Fatalf("detail: %q", blocked.RoomDetail)
		}
		w.call("POST", "/agents/"+w.agentID+"/restore", nil, nil)
		w.resolve(tk.ID, "retry")
		w.waitState(tk.ID, "Reviewed", "needs_input")
	})

	t.Run("a task that is canceled during a turn stops the agent and keeps a worktree that has changes", func(t *testing.T) {
		w.t = t
		tk := w.newTask("Canceled midway [slow]", "Todo")
		w.waitDetail(tk.ID, "implementer is working")
		r := w.room(tk.ID)
		if r.Workspace == nil || r.Workspace.Path != "" {
			t.Fatalf("expected hidden workspace path in room, got %+v", r.Workspace)
		}
		path := w.worktreePath(r.Workspace.Branch)
		if path == "" {
			t.Fatalf("worktree for branch %q not found", r.Workspace.Branch)
		}
		// The scripted agent leaves a marker file; a real agent leaves edits.
		// Git keeps a worktree with changes, so remove the marker as a person
		// would discard the edits.
		w.eventually("the agent started", 10*time.Second, func() bool {
			_, err := os.Stat(path + "/.slow-started")
			return err == nil
		})
		w.call("PATCH", "/tasks/"+tk.ID, map[string]any{
			"stateId":     w.states["Canceled"],
			"force":       true,
			"closeReason": "cancel midway e2e test",
		}, nil)
		canceled := w.waitTask(tk.ID, "the room of a canceled task is idle", func(t task) bool {
			return t.State == "Canceled" && t.RoomStatus == "idle"
		})
		if canceled.Status != "canceled" {
			t.Fatalf("status: %+v", canceled)
		}
		types := w.eventTypes(tk.ID)
		if !strings.Contains(types, "run_finished") || w.room(tk.ID).Run != nil {
			t.Fatalf("the run must end: %s", types)
		}
		// The worktree has an untracked file, so git refuses to remove it and
		// the work stays for the person.
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("a worktree with changes must stay: %v", err)
		}
	})

	t.Run("a turn token delivers once and opens nothing else", func(t *testing.T) {
		w.t = t
		if code := w.callAs(w.token, "POST", "/deliver", map[string]string{"verdict": "done", "body": "x"}, nil); code != http.StatusUnauthorized {
			t.Fatalf("a user token must not deliver: %d", code)
		}
		if code := w.callAs("not-a-token", "GET", "/tasks", nil, nil); code != http.StatusUnauthorized {
			t.Fatalf("an unknown token must not read: %d", code)
		}
	})
}
