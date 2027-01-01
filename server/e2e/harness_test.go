//go:build e2e

// Package e2e runs the real binaries end to end: the server, the daemon, and
// a scripted agent CLI that commits in git worktrees and calls
// `cotask deliver`. Run it with:
//
//	go test -tags e2e ./e2e/ -timeout 15m
package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// world is one running installation: a server, a daemon and a repository.
type world struct {
	t      *testing.T
	dir    string
	bin    string
	api    string
	token  string
	team   string   // the team of the requests of the person
	env    []string // environment of the daemon
	daemon *exec.Cmd

	projectID string
	agentID   string
	states    map[string]string // name -> id
	repo      string            // the project's repository on the daemon's machine
	origin    string            // its bare remote
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func mustRun(t *testing.T, dir string, env []string, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return strings.TrimSpace(string(out))
}

var gitIdentity = []string{
	"GIT_AUTHOR_NAME=e2e", "GIT_AUTHOR_EMAIL=e2e@example.com",
	"GIT_COMMITTER_NAME=e2e", "GIT_COMMITTER_EMAIL=e2e@example.com",
}

// newWorld builds the binaries, starts the server and the daemon, and sets up
// a project with the standard workflow, one agent for every role, and a git
// repository with a remote.
func newWorld(t *testing.T) *world { return newWorldWith(t, false, "opencode") }

// newTableWorld is newWorld with the standard state table in place of the
// workflows of the library: the agent is every handler and the owner.
func newTableWorld(t *testing.T) *world { return newWorldWith(t, true, "opencode") }

func newWorldWith(t *testing.T, table bool, cli string) *world {
	t.Helper()
	dir := t.TempDir()
	w := &world{t: t, dir: dir, bin: filepath.Join(dir, "bin"), states: map[string]string{}}

	mustRun(t, "..", nil, "go", "build", "-o", filepath.Join(w.bin, "cotask-server"), "./cmd/cotask-server")
	mustRun(t, "..", nil, "go", "build", "-o", filepath.Join(w.bin, "cotask"), "./cmd/cotask")
	fake := filepath.Join(dir, "fakebin")
	if err := os.MkdirAll(fake, 0o755); err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(filepath.Join("testdata", cli))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fake, cli), script, 0o755); err != nil {
		t.Fatal(err)
	}

	// The repository of the project, with a bare remote.
	w.origin = filepath.Join(dir, "origin.git")
	w.repo = filepath.Join(dir, "repo")
	mustRun(t, dir, nil, "git", "init", "-q", "--bare", "-b", "main", w.origin)
	mustRun(t, dir, nil, "git", "clone", "-q", w.origin, w.repo)
	mustRun(t, w.repo, gitIdentity, "git", "commit", "-q", "--allow-empty", "-m", "init")
	mustRun(t, w.repo, nil, "git", "push", "-q", "origin", "HEAD:main")

	// Server.
	addr := freeAddr(t)
	w.api = "http://" + addr + "/api"
	server := exec.Command(filepath.Join(w.bin, "cotask-server"))
	server.Env = append(os.Environ(), "COTASK_ADDR="+addr, "COTASK_DB="+filepath.Join(dir, "cotask.db"), "COTASK_JWT_SECRET=e2e")
	serverLog, _ := os.Create(filepath.Join(dir, "server.log"))
	server.Stdout, server.Stderr = serverLog, serverLog
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Process.Signal(syscall.SIGTERM); _, _ = server.Process.Wait() })
	w.eventually("the server answers", 15*time.Second, func() bool {
		resp, err := http.Get(w.api + "/health")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == 200
	})

	var auth struct{ Token string }
	w.call("POST", "/auth/register", map[string]string{"email": "e2e@example.com", "password": "secret123", "name": "E2E"}, &auth)
	w.token = auth.Token
	var teams []struct{ ID string }
	w.call("GET", "/teams", nil, &teams)
	if len(teams) != 1 {
		t.Fatalf("the person must have one team: %+v", teams)
	}
	w.team = teams[0].ID

	// Daemon: only the scripted agent is on its PATH, and it keeps its files
	// away from the home of the person who runs the tests.
	home := filepath.Join(dir, "home")
	_ = os.MkdirAll(home, 0o755)
	w.env = append([]string{
		"PATH=" + fake + ":" + w.bin + ":/usr/bin:/bin:/usr/local/bin:/opt/homebrew/bin",
		"HOME=" + home,
		"COTASK_HOME=" + filepath.Join(dir, "cotask-home"),
		"COTASK_WORKSPACES=" + filepath.Join(dir, "ws"),
		"COTASK_DAEMON_ADDR=" + freeAddr(t),
		"COTASK_DAEMON_POLL=150ms",
		"COTASK_NO_UPDATE_CHECK=1",
		"COTASK_API=" + w.api,
		"COTASK_TOKEN=" + w.token,
	}, gitIdentity...)
	w.startDaemon()
	t.Cleanup(w.stopDaemon)

	var agents []struct{ ID, DaemonID string }
	w.eventually("the daemon registers its agent", 15*time.Second, func() bool {
		w.call("GET", "/agents", nil, &agents)
		return len(agents) == 1
	})
	w.agentID = agents[0].ID

	var project struct{ ID string }
	w.call("POST", "/projects", map[string]string{"name": "Engineering", "key": "ENG"}, &project)
	w.projectID = project.ID
	w.call("POST", "/projects/"+w.projectID+"/repos", map[string]string{"daemonId": agents[0].DaemonID, "root": w.repo, "baseBranch": "main"}, nil)
	install := "/workflows/install-templates"
	if table {
		install = "/table/install"
	}
	if code := w.call("POST", "/projects/"+w.projectID+install, map[string]string{"agentId": w.agentID}, nil); code != 200 {
		t.Fatalf("install %s: %d", install, code)
	}
	var states []struct{ ID, Name string }
	w.call("GET", "/projects/"+w.projectID+"/states", nil, &states)
	for _, s := range states {
		w.states[s.Name] = s.ID
	}
	return w
}

func (w *world) startDaemon() {
	w.t.Helper()
	w.daemon = exec.Command(filepath.Join(w.bin, "cotask"), "daemon", "start", "--foreground")
	w.daemon.Env = w.env
	log, _ := os.OpenFile(filepath.Join(w.dir, "daemon.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	w.daemon.Stdout, w.daemon.Stderr = log, log
	if err := w.daemon.Start(); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) stopDaemon() {
	if w.daemon == nil || w.daemon.Process == nil {
		return
	}
	_ = w.daemon.Process.Signal(syscall.SIGTERM)
	done := make(chan struct{})
	go func() { _, _ = w.daemon.Process.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		_ = w.daemon.Process.Kill()
	}
	w.daemon = nil
}

// call does one API request as the person. out can be nil.
func (w *world) call(method, path string, body, out any) int {
	w.t.Helper()
	return w.callAs(w.token, method, path, body, out)
}

func (w *world) callAs(token, method, path string, body, out any) int {
	w.t.Helper()
	var reader io.Reader
	if body != nil {
		buf, _ := json.Marshal(body)
		reader = bytes.NewReader(buf)
	}
	req, _ := http.NewRequest(method, w.api+path, reader)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if w.team != "" {
		req.Header.Set("X-Cotask-Team", w.team)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		w.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			w.t.Fatalf("%s %s: decode %s: %v", method, path, data, err)
		}
	}
	return resp.StatusCode
}

func (w *world) eventually(what string, limit time.Duration, ok func() bool) {
	w.t.Helper()
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(120 * time.Millisecond)
	}
	w.t.Fatalf("timed out after %s: %s", limit, what)
}

type task struct {
	ID, Identifier, Title, Description, State, Status, RoomStatus, RoomDetail string
}

type room struct {
	Status, Detail, Parked string
	Run                    *struct {
		ID, Workflow, Status, StepID, WaitKind, Role, JobID, Waiting string
		Attention                                                    *struct {
			Kind, Reason string
			Actions      []string
		}
	}
	Workspace *struct{ Path, Branch, Base string }
}

type event struct {
	Seq     int64
	Type    string
	Payload map[string]any
}

func (w *world) newTask(title, state string) task {
	w.t.Helper()
	var t task
	code := w.call("POST", "/tasks", map[string]any{
		"title": title, "description": "AC1: export.csv exists.", "projectId": w.projectID, "stateId": w.states[state],
	}, &t)
	if code != http.StatusCreated {
		w.t.Fatalf("create task %q: %d", title, code)
	}
	return t
}

func (w *world) task(id string) task {
	w.t.Helper()
	var t task
	w.call("GET", "/tasks/"+id, nil, &t)
	return t
}

func (w *world) room(id string) room {
	w.t.Helper()
	var r room
	w.call("GET", "/tasks/"+id+"/room", nil, &r)
	return r
}

func (w *world) events(id string) []event {
	w.t.Helper()
	var evs []event
	w.call("GET", "/tasks/"+id+"/room/events", nil, &evs)
	return evs
}

func (w *world) move(id, state string) {
	w.t.Helper()
	if code := w.call("PATCH", "/tasks/"+id, map[string]any{"stateId": w.states[state]}, nil); code != 200 {
		w.t.Fatalf("move to %s: %d", state, code)
	}
}

func (w *world) say(id, text string) {
	w.t.Helper()
	if code := w.call("POST", "/tasks/"+id+"/room/messages", map[string]string{"text": text}, nil); code != http.StatusNoContent {
		w.t.Fatalf("message: %d", code)
	}
}

func (w *world) resolve(id, action string) {
	w.t.Helper()
	if code := w.call("POST", "/tasks/"+id+"/room/resolve", map[string]string{"action": action}, nil); code != http.StatusNoContent {
		w.t.Fatalf("resolve %s: %d", action, code)
	}
}

// waitTask waits until the task satisfies ok. On a timeout it prints the
// timeline of the room, which says where the flow stopped.
func (w *world) waitTask(id, what string, ok func(task) bool) task {
	w.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	var t task
	for time.Now().Before(deadline) {
		t = w.task(id)
		if ok(t) {
			return t
		}
		time.Sleep(120 * time.Millisecond)
	}
	var lines []string
	for _, ev := range w.events(id) {
		lines = append(lines, fmt.Sprintf("  %d %s %v", ev.Seq, ev.Type, ev.Payload))
	}
	daemonLog, _ := os.ReadFile(filepath.Join(w.dir, "daemon.log"))
	w.t.Fatalf("timed out: %s\n task: %+v\n events:\n%s\n daemon log:\n%s", what, t, strings.Join(lines, "\n"), tail(string(daemonLog), 15))
	return t
}

func (w *world) waitState(id, state, status string) task {
	w.t.Helper()
	return w.waitTask(id, state+" / "+status, func(t task) bool { return t.State == state && t.RoomStatus == status })
}

func (w *world) waitDetail(id, detail string) task {
	w.t.Helper()
	return w.waitTask(id, "detail "+detail, func(t task) bool { return strings.Contains(t.RoomDetail, detail) })
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// eventTypes returns the types of the room's events, in order.
func (w *world) eventTypes(id string) string {
	var types []string
	for _, ev := range w.events(id) {
		types = append(types, ev.Type)
	}
	return strings.Join(types, " ")
}

func (w *world) git(args ...string) string {
	w.t.Helper()
	return mustRun(w.t, w.repo, gitIdentity, "git", args...)
}

// worktreePath returns the on-disk worktree directory checked out to branch,
// because public room APIs intentionally hide host filesystem paths.
func (w *world) worktreePath(branch string) string {
	w.t.Helper()
	out := w.git("worktree", "list", "--porcelain")
	wantRef := "refs/heads/" + branch
	var curPath string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "worktree "):
			curPath = strings.TrimPrefix(line, "worktree ")
		case line == "branch "+wantRef:
			return curPath
		case line == "":
			curPath = ""
		}
	}
	return ""
}
