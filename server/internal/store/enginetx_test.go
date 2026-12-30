package store

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
)

func TestSweepPreservesTaskContextUnknownFieldsInSQLite(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	user, team, err := s.RegisterUser(ctx, "g@example.com", "Gump", "hash", "Default")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegisterRuntimes(ctx, user.ID, "dmn-1", "Mac", []models.RuntimeRegister{{Provider: "claude", Version: "1"}}); err != nil {
		t.Fatal(err)
	}
	agents, err := s.ListAgents(ctx, team.ID, user.ID, false, false)
	if err != nil || len(agents) != 1 {
		t.Fatalf("list agents: %+v %v", agents, err)
	}
	ownerAgentID := agents[0].ID

	proj, err := s.CreateProject(ctx, team.ID, ProjectInput{Key: "ENG", Name: "Engineering", CreatedBy: user.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateProject(ctx, team.ID, proj.ID, map[string]any{"owner_agent_id": ownerAgentID}); err != nil {
		t.Fatal(err)
	}
	task, _, err := s.CreateTask(ctx, team.ID, TaskInput{
		ProjectID: &proj.ID,
		Title:     "Keep owner grant",
		Status:    models.StatusBacklog,
		CreatedBy: user.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	var jobID string
	if err := s.EngineTx(ctx, func(tx engine.Tx) error {
		var e error
		jobID, e = tx.Enqueue(ctx, engine.JobSpec{
			Kind:     engine.JobTurn,
			TaskID:   task.ID,
			StepID:   engine.OwnerRole,
			Role:     engine.OwnerRole,
			DaemonID: "dmn-1",
			AgentID:  ownerAgentID,
			Prompt:   "clarify",
			Token:    "tok-1",
		})
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE agent_tasks SET status = 'running' WHERE id = ?`, jobID); err != nil {
		t.Fatal(err)
	}

	now := nowStr()
	initialState, err := json.Marshal(map[string]any{
		"roles":      map[string]any{},
		"deliveries": map[string]any{},
		"futureFlag": true,
		"owner": map[string]any{
			"agentId":            ownerAgentID,
			"jobId":              jobID,
			"token":              "tok-1",
			"replied":            true,
			"readSeq":            1,
			"attempts":           1,
			"turns":              1,
			"projectId":          proj.ID,
			"generation":         2,
			"transferGeneration": 3,
			"futureOwnerFlag":    "v2",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO task_contexts (task_id, state, status, status_detail, created_at, updated_at)
		 VALUES (?, ?, 'working', 'the owner is working', ?, ?)`,
		task.ID, string(initialState), now, now); err != nil {
		t.Fatal(err)
	}

	// Verify Context() preserves json:"-" metadata fields set before unmarshal.
	if err := s.EngineTx(ctx, func(tx engine.Tx) error {
		tc, err := tx.Context(ctx, task.ID)
		if err != nil {
			return err
		}
		if tc.TaskID != task.ID || tc.Status != "working" || tc.StatusDetail != "the owner is working" {
			t.Fatalf("Context() lost metadata: %+v", tc)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if err := engine.New(s).Sweep(ctx); err != nil {
		t.Fatal(err)
	}

	var gotProject, gotFutureOwner string
	var gotGen, gotTransfer int64
	var gotFuture int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(json_extract(state, '$.owner.projectId'), ''),
		        COALESCE(json_extract(state, '$.owner.generation'), -1),
		        COALESCE(json_extract(state, '$.owner.transferGeneration'), -1),
		        COALESCE(json_extract(state, '$.futureFlag'), 0),
		        COALESCE(json_extract(state, '$.owner.futureOwnerFlag'), '')
		   FROM task_contexts WHERE task_id = ?`, task.ID,
	).Scan(&gotProject, &gotGen, &gotTransfer, &gotFuture, &gotFutureOwner); err != nil {
		t.Fatal(err)
	}
	if gotProject != proj.ID || gotGen != 2 || gotTransfer != 3 || gotFuture != 1 || gotFutureOwner != "v2" {
		t.Fatalf("sweep stripped SQLite task_contexts.state fields: projectId=%q generation=%d transferGeneration=%d futureFlag=%d futureOwnerFlag=%q",
			gotProject, gotGen, gotTransfer, gotFuture, gotFutureOwner)
	}
}

func TestWorkerQuestionNeedsInputQueuesPushAndRoomExposesQuestions(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	user, team, err := s.RegisterUser(ctx, "g@example.com", "Gump", "hash", "Default")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RegisterPushDevice(ctx, user.ID, "a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90", PushDevelopment, "com.gumpw.cotask"); err != nil {
		t.Fatal(err)
	}
	proj, err := s.CreateProject(ctx, team.ID, ProjectInput{Key: "ENG", Name: "Engineering", CreatedBy: user.ID})
	if err != nil {
		t.Fatal(err)
	}
	task, _, err := s.CreateTask(ctx, team.ID, TaskInput{
		ProjectID: &proj.ID,
		Title:     "Queue worker question push",
		Status:    models.StatusInProgress,
		CreatedBy: user.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Drain any earlier push kick.
	select {
	case <-s.PushQueued():
	default:
	}

	if err := s.EngineTx(ctx, func(tx engine.Tx) error {
		return tx.AppendEvent(ctx, task.ID, engine.Event{
			Type: engine.EventWorkerQuestionNeedsInput,
			Payload: map[string]any{
				"by":         "implementer",
				"role":       "implementer",
				"stepId":     "work",
				"questionId": "wq-work-1234",
				"text":       "Should empty cells be quoted?",
			},
		})
	}); err != nil {
		t.Fatal(err)
	}

	// EngineTx must kick push delivery and enqueue a needs_input push job.
	select {
	case <-s.PushQueued():
	default:
		t.Fatal("expected PushQueued signal after worker question needs-input event")
	}

	jobs, err := s.DuePushes(ctx, 10)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("DuePushes = %+v, err=%v", jobs, err)
	}
	if jobs[0].TaskID != task.ID || jobs[0].UserID != user.ID {
		t.Fatalf("unexpected push job: %+v", jobs[0])
	}
	notifs, err := s.ListNotifications(ctx, team.ID, user.ID, false)
	if err != nil || len(notifs) != 1 || notifs[0].Type != NotifyNeedsInput {
		t.Fatalf("notifications = %+v, err=%v", notifs, err)
	}
}
