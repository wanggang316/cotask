// Package daemon implements the cotask local agent daemon. It dials out to the
// server over HTTP using the user's saved JWT, registers the agent CLIs found
// on PATH, then loops claiming and executing queued tasks. The only inbound
// surface is a loopback health/control server.
package daemon

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gump/cotask/server/internal/daemon/agent"
	"github.com/gump/cotask/server/internal/models"
)

const (
	heartbeatInterval = 15 * time.Second
	claimInterval     = 3 * time.Second
	// statusInterval is how often a running job asks if it was cancelled. It
	// is short: a person who stops a turn and starts the next one expects
	// the first process to be gone.
	statusInterval = time.Second
	// maxParallelJobs bounds the jobs of one daemon. The server decides how
	// many turns each agent runs; this protects the machine.
	maxParallelJobs = 8
	flushInterval   = 500 * time.Millisecond
	finalizeTimeout = 30 * time.Second
)

// Options configures a daemon run.
type Options struct {
	APIURL     string
	Token      string
	DaemonID   string
	DeviceName string
	// DeviceKind and DeviceOS say what the machine is, for its icon.
	DeviceKind string
	DeviceOS   string
	CLIVersion string
	Log        *log.Logger
}

// Run starts the daemon and blocks until ctx is cancelled or a shutdown is
// requested via the loopback control server.
func Run(ctx context.Context, opts Options) error {
	logger := opts.Log
	if logger == nil {
		logger = log.New(os.Stderr, "", log.LstdFlags)
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	h, err := startHealth(cancel)
	if err != nil {
		return fmt.Errorf("cannot bind health endpoint %s (is a daemon already running?): %w", HealthAddr, err)
	}
	defer func() {
		sctx, c := context.WithTimeout(context.Background(), 2*time.Second)
		defer c()
		_ = h.shutdown(sctx)
	}()

	found, broken := discoverAgents()
	for _, f := range broken {
		logger.Printf("skipped %s at %s: it does not run: %s", f.Provider, f.ExecPath, f.Problem)
	}
	if len(found) == 0 {
		logger.Printf("no local agents found on PATH (looked for: claude, codex, cursor-agent, opencode); daemon will idle")
	} else {
		for _, f := range found {
			logger.Printf("found %s %s at %s", f.Provider, f.Version, f.ExecPath)
		}
	}

	regs := make([]models.RuntimeRegister, 0, len(found))
	for _, f := range found {
		regs = append(regs, f.register())
	}

	client := newAPIClient(opts.APIURL, opts.Token)
	resp, err := client.Register(runCtx, models.RegisterRequest{
		DaemonID:   opts.DaemonID,
		DeviceName: opts.DeviceName,
		DeviceKind: opts.DeviceKind,
		DeviceOS:   opts.DeviceOS,
		CLIVersion: opts.CLIVersion,
		Runtimes:   regs,
	})
	if err != nil {
		return fmt.Errorf("register with server: %w", err)
	}

	execByProvider := make(map[string]string, len(found))
	for _, f := range found {
		execByProvider[f.Provider] = f.ExecPath
	}

	d := &daemonRun{client: client, logger: logger, apiURL: opts.APIURL}

	var runtimeIDs []string
	var managed []managedRuntime
	var agentLabels []string
	for _, r := range resp.Runtimes {
		runtimeIDs = append(runtimeIDs, r.ID)
		if ep, ok := execByProvider[r.Provider]; ok {
			managed = append(managed, managedRuntime{id: r.ID, provider: r.Provider, execPath: ep})
			agentLabels = append(agentLabels, r.Provider)
		}
	}
	h.setInfo(opts.DaemonID, agentLabels)
	logger.Printf("registered %d runtime(s); managing %d locally", len(resp.Runtimes), len(managed))

	var loops sync.WaitGroup
	loops.Add(2)
	go func() { defer loops.Done(); d.heartbeatLoop(runCtx, runtimeIDs) }()
	go func() { defer loops.Done(); d.claimLoop(runCtx, managed) }()

	<-runCtx.Done()
	logger.Printf("shutting down")
	loops.Wait()
	d.tasks.Wait()
	return nil
}

// managedRuntime is a server-registered runtime the daemon can execute locally.
type managedRuntime struct {
	id       string
	provider string
	execPath string
}

// daemonRun holds the live state shared across the daemon's loops.
type daemonRun struct {
	client *apiClient
	logger *log.Logger
	apiURL string

	mu      sync.Mutex
	running int
	tasks   sync.WaitGroup
	dirs    map[string]*sync.Mutex
}

// lockDir makes the jobs of one working directory run one after the other.
// The server already orders the turns of a task, but a cancelled job is over
// for the server before its process is gone; the next job must not start in
// the same directory until then.
func (d *daemonRun) lockDir(dir string) (unlock func()) {
	if dir == "" {
		return func() {}
	}
	d.mu.Lock()
	if d.dirs == nil {
		d.dirs = map[string]*sync.Mutex{}
	}
	m := d.dirs[dir]
	if m == nil {
		m = &sync.Mutex{}
		d.dirs[dir] = m
	}
	d.mu.Unlock()
	m.Lock()
	return m.Unlock
}

// acquire reserves a slot for one more job, if the daemon has one.
func (d *daemonRun) acquire() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.running >= maxParallelJobs {
		return false
	}
	d.running++
	return true
}

func (d *daemonRun) release() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.running--
}

func (d *daemonRun) heartbeatLoop(ctx context.Context, runtimeIDs []string) {
	t := time.NewTicker(heartbeatInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			resp, err := d.client.Heartbeat(ctx, runtimeIDs)
			if err != nil {
				if ctx.Err() == nil {
					d.logger.Printf("heartbeat: %v", err)
				}
				continue
			}
			if len(resp.GoneRuntimes) > 0 {
				d.logger.Printf("server reports %d gone runtime(s)", len(resp.GoneRuntimes))
			}
		}
	}
}

// pollInterval is how often the daemon asks for jobs. COTASK_DAEMON_POLL
// (a Go duration such as 200ms) shortens it for tests.
func pollInterval() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("COTASK_DAEMON_POLL")); err == nil && d >= 50*time.Millisecond {
		return d
	}
	return claimInterval
}

func (d *daemonRun) claimLoop(ctx context.Context, runtimes []managedRuntime) {
	t := time.NewTicker(pollInterval())
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			for _, rt := range runtimes {
				d.claimAll(ctx, rt)
			}
		}
	}
}

// claimAll takes every job that the server gives to a runtime now. The
// server holds a turn back while its agent is at its limit, so the daemon
// only needs to ask until nothing comes.
func (d *daemonRun) claimAll(ctx context.Context, rt managedRuntime) {
	for ctx.Err() == nil {
		if !d.acquire() {
			return
		}
		task, err := d.client.Claim(ctx, rt.id)
		if err != nil || task == nil {
			d.release()
			if err != nil && ctx.Err() == nil {
				d.logger.Printf("claim %s: %v", rt.provider, err)
			}
			return
		}
		d.tasks.Add(1)
		go func(task *models.ClaimedTask) {
			defer d.tasks.Done()
			defer d.release()
			d.runTask(ctx, rt, task)
		}(task)
	}
}

// runTask executes a single claimed task end to end: start, stream timeline,
// poll for cancellation, then complete or fail.
func (d *daemonRun) runTask(ctx context.Context, rt managedRuntime, t *models.ClaimedTask) {
	d.logger.Printf("task %s (%s) claimed for %s", t.ID, firstNonEmptyStr(t.Kind, "turn"), rt.provider)

	// A run step and a workspace operation need the machine, not the agent.
	switch t.Kind {
	case "exec":
		d.runExec(ctx, t)
		return
	case "workspace":
		d.runWorkspace(ctx, t)
		return
	}

	workDir := strings.TrimSpace(t.WorkDir)
	if workDir == "" {
		if wd, err := makeWorkDir(t.ID); err != nil {
			d.logger.Printf("task %s: workdir: %v", t.ID, err)
		} else {
			workDir = wd
		}
	}

	defer d.lockDir(workDir)()

	if err := d.client.Start(ctx, t.ID); err != nil {
		d.logger.Printf("task %s: start: %v", t.ID, err)
	}

	execCtx, cancelExec := context.WithCancel(ctx)
	defer cancelExec()

	b := agent.New(rt.provider, rt.execPath)
	msgs, doneCh, err := b.Execute(execCtx, t.Prompt, agent.ExecOptions{
		Model:          t.Model,
		ThinkingLevel:  t.ThinkingLevel,
		CustomArgs:     t.CustomArgs,
		Instructions:   t.Instructions,
		PriorSessionID: t.PriorSessionID,
		WorkDir:        workDir,
		Env:            d.jobEnv(t.Env),
		WritableDirs:   gitCommonDirs(ctx, workDir),
	})
	if err != nil {
		d.failTask(t.ID, workDir, "", fmt.Sprintf("start agent: %v", err))
		return
	}

	flush := time.NewTicker(flushInterval)
	defer flush.Stop()
	poll := time.NewTicker(statusInterval)
	defer poll.Stop()

	var pending []models.TaskMessageInput
	// seq starts at 1: the server lists the entries after a given seq, and 0
	// means "from the start".
	seq := 1
	sessionID := ""
	cancelledByServer := false
	var result agent.Result

	doFlush := func() {
		if len(pending) == 0 {
			return
		}
		for i := range pending {
			pending[i].Seq = seq
			seq++
		}
		batch := models.TaskMessageBatch{Messages: append([]models.TaskMessageInput(nil), pending...)}
		if err := d.client.PostMessages(ctx, t.ID, batch); err != nil {
			if ctx.Err() == nil {
				d.logger.Printf("task %s: post messages: %v", t.ID, err)
			}
		}
		pending = pending[:0]
	}

	ctxC := ctx.Done()
loop:
	for {
		select {
		case m, ok := <-msgs:
			if !ok {
				msgs = nil
				continue
			}
			if m.SessionID != "" && sessionID == "" {
				sessionID = m.SessionID
				if err := d.client.Session(ctx, t.ID, sessionID, workDir); err != nil {
					if ctx.Err() == nil {
						d.logger.Printf("task %s: session: %v", t.ID, err)
					}
				}
			}
			if m.Type == "status" {
				continue
			}
			pending = appendMsg(pending, m)
		case r := <-doneCh:
			result = r
			break loop
		case <-flush.C:
			doFlush()
		case <-poll.C:
			if st, err := d.client.Status(ctx, t.ID); err == nil && isTerminalStatus(st) {
				cancelledByServer = true
				cancelExec()
			}
		case <-ctxC:
			// Daemon is shutting down: kill the agent and drain to the result.
			ctxC = nil
			cancelExec()
		}
	}

	// The result can arrive before the last messages are read. The backend
	// closes msgs when it is done, so read what is left.
	if msgs != nil {
		for m := range msgs {
			if m.SessionID != "" && sessionID == "" {
				sessionID = m.SessionID
			}
			if m.Type != "status" {
				pending = appendMsg(pending, m)
			}
		}
	}
	doFlush()

	if cancelledByServer {
		d.logger.Printf("task %s cancelled by server", t.ID)
		return
	}
	if result.SessionID != "" {
		sessionID = result.SessionID
	}
	switch {
	case result.Status == "cancelled":
		d.logger.Printf("task %s execution cancelled", t.ID)
	case result.Status == "failed" || result.Error != "":
		d.failTask(t.ID, workDir, sessionID, result.Error)
	default:
		d.completeTask(t.ID, workDir, sessionID, result)
	}
}

func (d *daemonRun) failTask(taskID, workDir, sessionID, errMsg string) {
	ctx, cancel := context.WithTimeout(context.Background(), finalizeTimeout)
	defer cancel()
	reason := firstLine(errMsg)
	if reason == "" {
		reason = "agent execution failed"
	}
	if err := d.client.Fail(ctx, taskID, models.FailRequest{
		Error:         errMsg,
		FailureReason: reason,
		SessionID:     sessionID,
		WorkDir:       workDir,
	}); err != nil {
		d.logger.Printf("task %s: fail: %v", taskID, err)
		return
	}
	d.logger.Printf("task %s failed: %s", taskID, reason)
}

func (d *daemonRun) completeTask(taskID, workDir, sessionID string, result agent.Result) {
	ctx, cancel := context.WithTimeout(context.Background(), finalizeTimeout)
	defer cancel()
	if len(result.Usage) > 0 {
		if err := d.client.Usage(ctx, taskID, result.Usage); err != nil {
			d.logger.Printf("task %s: usage: %v", taskID, err)
		}
	}
	if err := d.client.Complete(ctx, taskID, models.CompleteRequest{
		Output:    result.Output,
		SessionID: sessionID,
		WorkDir:   workDir,
		Usage:     result.Usage,
	}); err != nil {
		d.logger.Printf("task %s: complete: %v", taskID, err)
		return
	}
	d.logger.Printf("task %s completed", taskID)
}

// appendMsg coalesces consecutive text/thinking messages into the last pending
// entry; everything else becomes a new entry.
func appendMsg(pending []models.TaskMessageInput, m agent.Msg) []models.TaskMessageInput {
	if m.Type == "text" || m.Type == "thinking" {
		if n := len(pending); n > 0 && pending[n-1].Type == m.Type && pending[n-1].Tool == "" && len(pending[n-1].Input) == 0 {
			pending[n-1].Content += m.Content
			return pending
		}
	}
	return append(pending, models.TaskMessageInput{
		Type:    m.Type,
		Tool:    m.Tool,
		Content: m.Content,
		Input:   m.Input,
		Output:  m.Output,
	})
}

func isTerminalStatus(s string) bool {
	switch s {
	case "completed", "failed", "cancelled":
		return true
	}
	return false
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return strings.TrimSpace(s)
}

// makeWorkDir creates a per-task scratch directory under ~/cotask_workspaces.
func makeWorkDir(taskID string) (string, error) {
	base, err := workspaceBase()
	if err != nil {
		return "", err
	}
	short := taskID
	if len(short) > 8 {
		short = short[len(short)-8:]
	}
	dir := filepath.Join(base, short)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
