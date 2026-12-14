package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/secrets"
)

const testSecretsKey = "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="

// machineFixture: two users who send the same daemon id, both members of
// one team, and a third user who sends it too but is in another team only.
type machineFixture struct {
	s               *Store
	team, otherTeam string
	u1, u2, u3      string
	rt1, rt2, rt3   string
	task            string
	agent1InTeam    string
	agent3OtherTeam string
}

func newMachineFixture(t *testing.T) *machineFixture {
	t.Helper()
	s := openStore(t)
	ctx := context.Background()
	f := &machineFixture{s: s}
	u1, team, err := s.RegisterUser(ctx, "u1@example.com", "U1", "h", "One")
	if err != nil {
		t.Fatal(err)
	}
	f.u1, f.team = u1.ID, team.ID
	u2, err := s.CreateUser(ctx, "u2@example.com", "U2", "h")
	if err != nil {
		t.Fatal(err)
	}
	f.u2 = u2.ID
	if err := s.AddMember(ctx, f.team, f.u2, models.RoleMember); err != nil {
		t.Fatal(err)
	}
	u3, other, err := s.RegisterUser(ctx, "u3@example.com", "U3", "h", "Other")
	if err != nil {
		t.Fatal(err)
	}
	f.u3, f.otherTeam = u3.ID, other.ID

	register := func(user string) string {
		t.Helper()
		rts, err := s.RegisterRuntimes(ctx, user, "dmn-shared", "Mac", []models.RuntimeRegister{{Provider: "claude", Version: "1"}})
		if err != nil || len(rts) != 1 {
			t.Fatalf("register %s: %v %v", user, rts, err)
		}
		return rts[0].ID
	}
	f.rt1, f.rt2, f.rt3 = register(f.u1), register(f.u2), register(f.u3)

	agents, err := s.ListAgents(ctx, f.team, f.u1, false, false)
	if err != nil || len(agents) != 1 {
		t.Fatalf("agents of u1 in the team: %+v %v", agents, err)
	}
	f.agent1InTeam = agents[0].ID
	agents, err = s.ListAgents(ctx, f.otherTeam, f.u3, false, false)
	if err != nil || len(agents) != 1 {
		t.Fatalf("agents of u3 in the other team: %+v %v", agents, err)
	}
	f.agent3OtherTeam = agents[0].ID

	p, err := s.CreateProject(ctx, f.team, ProjectInput{Key: "ENG", Name: "Eng", CreatedBy: f.u1})
	if err != nil {
		t.Fatal(err)
	}
	task, _, err := s.CreateTask(ctx, f.team, TaskInput{Title: "t", ProjectID: &p.ID})
	if err != nil {
		t.Fatal(err)
	}
	f.task = task.ID
	return f
}

func (f *machineFixture) enqueue(t *testing.T, spec engine.JobSpec) (agentID, runtimeID string, err error) {
	t.Helper()
	ctx := context.Background()
	var id string
	err = f.s.EngineTx(ctx, func(tx engine.Tx) error {
		var e error
		id, e = tx.Enqueue(ctx, spec)
		return e
	})
	if err != nil {
		return "", "", err
	}
	if err := f.s.db.QueryRow(`SELECT agent_id, runtime_id FROM agent_tasks WHERE id = ?`, id).Scan(&agentID, &runtimeID); err != nil {
		t.Fatal(err)
	}
	return agentID, runtimeID, nil
}

func TestRuntimesOfOneDaemonIDAreTheirUsers(t *testing.T) {
	f := newMachineFixture(t)
	ctx := context.Background()
	if f.rt1 == f.rt2 || f.rt1 == f.rt3 {
		t.Fatalf("a second user took over a runtime: %s %s %s", f.rt1, f.rt2, f.rt3)
	}
	// The registration of another user leaves the runtime with its user.
	rts, err := f.s.ListRuntimes(ctx, f.u1)
	if err != nil || len(rts) != 1 || rts[0].ID != f.rt1 {
		t.Fatalf("runtimes of u1: %+v %v", rts, err)
	}
	// A heartbeat or a claim of another user does not touch it.
	gone, err := f.s.HeartbeatRuntimes(ctx, f.u2, []string{f.rt1})
	if err != nil || len(gone) != 1 {
		t.Fatalf("heartbeat of u2 on the runtime of u1: gone %v, %v", gone, err)
	}
	if _, _, err := f.enqueue(t, engine.JobSpec{Kind: engine.JobExec, TaskID: f.task, DaemonID: "dmn-shared", UserID: f.u1}); err != nil {
		t.Fatal(err)
	}
	if job, err := f.s.ClaimTask(ctx, f.u2, f.rt1); err != nil || job != nil {
		t.Fatalf("u2 claims a job of the runtime of u1: %+v %v", job, err)
	}
	if job, err := f.s.ClaimTask(ctx, f.u1, f.rt1); err != nil || job == nil {
		t.Fatalf("u1 claims its job: %+v %v", job, err)
	}
}

func TestAJobWithoutAnAgentGoesToTheUserOfTheMachineInTheTeamOfTheTask(t *testing.T) {
	f := newMachineFixture(t)

	agent, runtime, err := f.enqueue(t, engine.JobSpec{Kind: engine.JobWorkspace, TaskID: f.task, DaemonID: "dmn-shared", UserID: f.u1})
	if err != nil {
		t.Fatal(err)
	}
	if agent != f.agent1InTeam || runtime != f.rt1 {
		t.Fatalf("job of u1: agent %s runtime %s; want %s %s", agent, runtime, f.agent1InTeam, f.rt1)
	}
	_, runtime, err = f.enqueue(t, engine.JobSpec{Kind: engine.JobExec, TaskID: f.task, DaemonID: "dmn-shared", UserID: f.u2})
	if err != nil || runtime != f.rt2 {
		t.Fatalf("job of u2: runtime %s, %v; want %s", runtime, err, f.rt2)
	}

	// u3 has an agent on the machine, but in another team: no fallback.
	_, _, err = f.enqueue(t, engine.JobSpec{Kind: engine.JobExec, TaskID: f.task, DaemonID: "dmn-shared", UserID: f.u3})
	if !errors.Is(err, engine.ErrNoAgent) || !strings.Contains(err.Error(), "dmn-shared") {
		t.Fatalf("job of u3: %v; want ErrNoAgent", err)
	}
	// Nobody has an agent on an unknown machine.
	if _, _, err := f.enqueue(t, engine.JobSpec{Kind: engine.JobExec, TaskID: f.task, DaemonID: "dmn-none", UserID: f.u1}); !errors.Is(err, engine.ErrNoAgent) {
		t.Fatalf("job on an unknown machine: %v", err)
	}
}

func TestAJobWithoutAUserTakesTheUserOfTheLastJobOfTheTask(t *testing.T) {
	f := newMachineFixture(t)
	// A context from before the user was kept: no job yet, so no user.
	if _, _, err := f.enqueue(t, engine.JobSpec{Kind: engine.JobExec, TaskID: f.task, DaemonID: "dmn-shared"}); !errors.Is(err, engine.ErrNoAgent) {
		t.Fatalf("no user and no job: %v", err)
	}
	if _, _, err := f.enqueue(t, engine.JobSpec{Kind: engine.JobTurn, TaskID: f.task, DaemonID: "dmn-shared", AgentID: f.agent1InTeam}); err != nil {
		t.Fatal(err)
	}
	_, runtime, err := f.enqueue(t, engine.JobSpec{Kind: engine.JobExec, TaskID: f.task, DaemonID: "dmn-shared"})
	if err != nil || runtime != f.rt1 {
		t.Fatalf("job after a turn of u1: runtime %s, %v", runtime, err)
	}
}

func TestANewTeamAndANewMemberGetDefaultAgents(t *testing.T) {
	f := newMachineFixture(t)
	ctx := context.Background()
	// u2 joined the team before it had a machine; the register added one.
	agents, err := f.s.ListAgents(ctx, f.team, f.u2, false, false)
	if err != nil || len(agents) != 1 || agents[0].RuntimeID != f.rt2 || agents[0].Visibility != models.AgentPrivate {
		t.Fatalf("agents of u2: %+v %v", agents, err)
	}
	// u3 joins the team after it has a machine.
	if err := f.s.AddMember(ctx, f.team, f.u3, models.RoleMember); err != nil {
		t.Fatal(err)
	}
	agents, err = f.s.ListAgents(ctx, f.team, f.u3, false, false)
	if err != nil || len(agents) != 1 || agents[0].RuntimeID != f.rt3 {
		t.Fatalf("agents of u3 after it joined: %+v %v", agents, err)
	}
	// A second register adds no agent.
	if _, err := f.s.RegisterRuntimes(ctx, f.u3, "dmn-shared", "Mac", []models.RuntimeRegister{{Provider: "claude"}}); err != nil {
		t.Fatal(err)
	}
	all, _ := f.s.ListAgents(ctx, f.team, f.u3, true, true)
	if len(all) != 3 {
		t.Fatalf("agents of the team: %d, want 3", len(all))
	}
}

func TestAgentEnvIsEncryptedAtRestAndReadsBackPlain(t *testing.T) {
	f := newMachineFixture(t)
	ctx := context.Background()
	box, err := secrets.New(testSecretsKey)
	if err != nil {
		t.Fatal(err)
	}
	f.s.UseSecrets(box)

	if err := f.s.SetAgentEnv(ctx, f.team, f.agent1InTeam, map[string]string{"API_TOKEN": "tok-123"}); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := f.s.db.QueryRow(`SELECT custom_env FROM agents WHERE id = ?`, f.agent1InTeam).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, "tok-123") || !strings.Contains(stored, "API_TOKEN") || !strings.Contains(stored, "enc:v1:") {
		t.Fatalf("stored env: %s", stored)
	}
	env, err := f.s.GetAgentEnv(ctx, f.team, f.agent1InTeam)
	if err != nil || env["API_TOKEN"] != "tok-123" {
		t.Fatalf("env: %v %v", env, err)
	}
	ag, err := f.s.GetAgent(ctx, f.team, f.agent1InTeam)
	if err != nil || len(ag.EnvKeys) != 1 || ag.EnvKeys[0] != "API_TOKEN" {
		t.Fatalf("env keys: %+v %v", ag, err)
	}

	// The daemon gets the plain value with the turn.
	if _, _, err := f.enqueue(t, engine.JobSpec{Kind: engine.JobTurn, TaskID: f.task, DaemonID: "dmn-shared", AgentID: f.agent1InTeam}); err != nil {
		t.Fatal(err)
	}
	job, err := f.s.ClaimTask(ctx, f.u1, f.rt1)
	if err != nil || job == nil || job.Env["API_TOKEN"] != "tok-123" {
		t.Fatalf("claimed job: %+v %v", job, err)
	}

	// A value copied to another agent does not open there.
	if _, err := f.s.db.Exec(`UPDATE agents SET custom_env = ? WHERE id = ?`, stored, f.agent3OtherTeam); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.GetAgentEnv(ctx, f.otherTeam, f.agent3OtherTeam); err == nil {
		t.Fatal("a sealed value opens for another agent")
	}
}

func TestSealAgentEnvsEncryptsPlainValuesOnce(t *testing.T) {
	f := newMachineFixture(t)
	ctx := context.Background()
	// Values from before the key, as the database has them.
	if _, err := f.s.db.Exec(`UPDATE agents SET custom_env = '{"A":"1","B":"2"}' WHERE id = ?`, f.agent1InTeam); err != nil {
		t.Fatal(err)
	}
	// Without a key nothing changes, and the values read as they are.
	if n, err := f.s.SealAgentEnvs(ctx); err != nil || n != 0 {
		t.Fatalf("without a key: %d %v", n, err)
	}
	if env, err := f.s.GetAgentEnv(ctx, f.team, f.agent1InTeam); err != nil || env["A"] != "1" {
		t.Fatalf("plain env without a key: %v %v", env, err)
	}

	box, _ := secrets.New(testSecretsKey)
	f.s.UseSecrets(box)
	if n, err := f.s.SealAgentEnvs(ctx); err != nil || n != 1 {
		t.Fatalf("with a key: %d %v", n, err)
	}
	var stored string
	_ = f.s.db.QueryRow(`SELECT custom_env FROM agents WHERE id = ?`, f.agent1InTeam).Scan(&stored)
	if strings.Contains(stored, `"1"`) || strings.Contains(stored, `"2"`) {
		t.Fatalf("stored after the migration: %s", stored)
	}
	if env, err := f.s.GetAgentEnv(ctx, f.team, f.agent1InTeam); err != nil || env["A"] != "1" || env["B"] != "2" {
		t.Fatalf("env after the migration: %v %v", env, err)
	}
	if n, err := f.s.SealAgentEnvs(ctx); err != nil || n != 0 {
		t.Fatalf("second run: %d %v", n, err)
	}

	// A server without the key refuses the encrypted database.
	f.s.UseSecrets(nil)
	if _, err := f.s.SealAgentEnvs(ctx); err == nil || !strings.Contains(err.Error(), "COTASK_SECRETS_KEY") {
		t.Fatalf("without the key on an encrypted database: %v", err)
	}
	if _, err := f.s.GetAgentEnv(ctx, f.team, f.agent1InTeam); err == nil {
		t.Fatal("an encrypted env reads without the key")
	}
}

// A job whose agent environment does not open fails with the reason; it
// does not stay dispatched and hold the agent.
func TestAClaimWhoseEnvDoesNotOpenFailsTheJob(t *testing.T) {
	f := newMachineFixture(t)
	ctx := context.Background()
	box, _ := secrets.New(testSecretsKey)
	f.s.UseSecrets(box)
	if err := f.s.SetAgentEnv(ctx, f.team, f.agent1InTeam, map[string]string{"API_TOKEN": "tok"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.enqueue(t, engine.JobSpec{Kind: engine.JobTurn, TaskID: f.task, DaemonID: "dmn-shared", AgentID: f.agent1InTeam}); err != nil {
		t.Fatal(err)
	}
	other, _ := secrets.New("ZmVkY2JhOTg3NjU0MzIxMGZlZGNiYTk4NzY1NDMyMTA=")
	f.s.UseSecrets(other)

	job, err := f.s.ClaimTask(ctx, f.u1, f.rt1)
	var failed *JobFailedError
	if job != nil || !errors.As(err, &failed) || failed.RoomTaskID != f.task {
		t.Fatalf("claim: %+v %v; want a failed job of the task", job, err)
	}
	var status, reason string
	if err := f.s.db.QueryRow(`SELECT status, failure_reason FROM agent_tasks WHERE room_task_id = ?`, f.task).Scan(&status, &reason); err != nil {
		t.Fatal(err)
	}
	if status != "failed" || !strings.Contains(reason, "environment") {
		t.Fatalf("job: %s %q", status, reason)
	}
	if job, err := f.s.ClaimTask(ctx, f.u1, f.rt1); job != nil || err != nil {
		t.Fatalf("second claim: %+v %v", job, err)
	}
}

func TestTwoUsersOfOneDaemonIDKeepTheirOwnRepoPath(t *testing.T) {
	f := newMachineFixture(t)
	ctx := context.Background()
	var project string
	if err := f.s.db.QueryRow(`SELECT project_id FROM tasks WHERE id = ?`, f.task).Scan(&project); err != nil {
		t.Fatal(err)
	}
	set := func(user, root string) {
		t.Helper()
		if err := f.s.SetProjectRepo(ctx, models.ProjectRepo{ProjectID: project, UserID: user, DaemonID: "dmn-shared", Root: root, BaseBranch: "main"}); err != nil {
			t.Fatal(err)
		}
	}
	repo := func(user string) string {
		t.Helper()
		var root string
		err := f.s.EngineTx(ctx, func(tx engine.Tx) error {
			r, err := tx.Repo(ctx, project, user, "dmn-shared")
			if r != nil {
				root = r.Root
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return root
	}
	set(f.u1, "/u1/src")
	set(f.u2, "/u2/src")
	if got := repo(f.u1); got != "/u1/src" {
		t.Fatalf("repo of u1 = %q", got)
	}
	if got := repo(f.u2); got != "/u2/src" {
		t.Fatalf("repo of u2 = %q", got)
	}
	if got := repo(f.u3); got != "" {
		t.Fatalf("repo of u3 = %q, want none", got)
	}
	list, err := f.s.ListProjectRepos(ctx, project)
	if err != nil || len(list) != 2 {
		t.Fatalf("repos: %+v %v", list, err)
	}
	// The removal of the path of u2 keeps the path of u1.
	set(f.u2, "")
	if got := repo(f.u1); got != "/u1/src" {
		t.Fatalf("repo of u1 after the removal of u2 = %q", got)
	}
	if got := repo(f.u2); got != "" {
		t.Fatalf("repo of u2 after its removal = %q", got)
	}
}
