// Package daemon implements the cotask local agent daemon. It dials out to the
// server over HTTP using the user's saved JWT, registers the agent CLIs found
// on PATH, then loops claiming and executing queued tasks. The only inbound
// surface is a loopback health/control server.
package daemon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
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
	// inputBuffer bounds the inputs that wait for the agent; more wait on
	// the server for the next poll.
	inputBuffer = 16
	// reprobeInterval is how often the daemon looks for the agent CLIs that
	// it does not manage. A probe of a CLI that does not run can take up to
	// versionTimeout.
	reprobeInterval = time.Minute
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
	// TurnWarning checks the CLI on the turn's PATH before the agent starts.
	TurnWarning func(ctx context.Context, path, daemonVersion string) string
	Log         *log.Logger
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

	found, broken := discoverAgents(nil)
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

	client := newAPIClient(opts.APIURL, opts.Token)
	d := &daemonRun{
		client:      client,
		turnWarning: opts.TurnWarning,
		logger:      logger,
		apiURL:      opts.APIURL,
		health:      h,
		register: models.RegisterRequest{
			DaemonID:   opts.DaemonID,
			DeviceName: opts.DeviceName,
			DeviceKind: opts.DeviceKind,
			DeviceOS:   opts.DeviceOS,
			CLIVersion: opts.CLIVersion,
		},
	}

	req := d.register
	req.Runtimes = registers(found)
	resp, err := client.Register(runCtx, req)
	if err != nil {
		return fmt.Errorf("register with server: %w", err)
	}
	d.runtimes.add(resp.Runtimes, execPaths(found))
	d.showAgents()
	ids, managed := d.runtimes.snapshot()
	logger.Printf("registered %d runtime(s); managing %d locally", len(ids), len(managed))

	var loops sync.WaitGroup
	loops.Add(3)
	go func() { defer loops.Done(); d.heartbeatLoop(runCtx) }()
	go func() { defer loops.Done(); d.claimLoop(runCtx) }()
	go func() { defer loops.Done(); d.reprobeLoop(runCtx) }()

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

// runtimeSet holds the registered runtimes of the daemon. A later probe adds
// to it while the heartbeat and claim loops read it.
type runtimeSet struct {
	mu      sync.Mutex
	ids     []string
	managed []managedRuntime
}

// add records the runtimes that the server registered. A runtime with an
// executable in execByProvider is managed: the daemon claims its jobs.
func (s *runtimeSet) add(registered []models.Runtime, execByProvider map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range registered {
		s.ids = append(s.ids, r.ID)
		if ep, ok := execByProvider[r.Provider]; ok {
			s.managed = append(s.managed, managedRuntime{id: r.ID, provider: r.Provider, execPath: ep})
		}
	}
}

// snapshot returns copies that the caller can use without the lock.
func (s *runtimeSet) snapshot() (ids []string, managed []managedRuntime) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.ids...), append([]managedRuntime(nil), s.managed...)
}

// providers returns the providers that the daemon manages.
func (s *runtimeSet) providers() map[string]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]bool, len(s.managed))
	for _, m := range s.managed {
		out[m.provider] = true
	}
	return out
}

func registers(found []discovered) []models.RuntimeRegister {
	regs := make([]models.RuntimeRegister, 0, len(found))
	for _, f := range found {
		regs = append(regs, f.register())
	}
	return regs
}

func execPaths(found []discovered) map[string]string {
	out := make(map[string]string, len(found))
	for _, f := range found {
		out[f.Provider] = f.ExecPath
	}
	return out
}

// daemonRun holds the live state shared across the daemon's loops.
type daemonRun struct {
	client      *apiClient
	turnWarning func(context.Context, string, string) string
	logger      *log.Logger
	apiURL      string
	// register is the identity of the daemon that it sends with its runtimes.
	register models.RegisterRequest
	runtimes runtimeSet
	health   *health // nil in tests

	mu      sync.Mutex
	running int
	tasks   sync.WaitGroup
	dirs    map[string]chan struct{}
}

// lockDir makes the jobs of one working directory run one after the other.
// The server already orders the turns of a task, but a cancelled job is over
// for the server before its process is gone; the next job must not start in
// the same directory until then.
func (d *daemonRun) lockDir(dir string) (unlock func()) {
	u, _ := d.lockDirCtx(context.Background(), dir)
	return u
}

// lockDirCtx acquires the per-directory lock while respecting ctx cancellation
// or deadline expiry so waiting jobs abort promptly when their budget elapses.
func (d *daemonRun) lockDirCtx(ctx context.Context, dir string) (func(), error) {
	if dir == "" {
		return func() {}, nil
	}
	d.mu.Lock()
	if d.dirs == nil {
		d.dirs = map[string]chan struct{}{}
	}
	sem := d.dirs[dir]
	if sem == nil {
		sem = make(chan struct{}, 1)
		d.dirs[dir] = sem
	}
	d.mu.Unlock()
	select {
	case sem <- struct{}{}:
		return func() { <-sem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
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

// showAgents reports the managed agents on the health endpoint.
func (d *daemonRun) showAgents() {
	if d.health == nil {
		return
	}
	_, managed := d.runtimes.snapshot()
	labels := make([]string, 0, len(managed))
	for _, m := range managed {
		labels = append(labels, m.provider)
	}
	d.health.setInfo(d.register.DaemonID, labels)
}

func (d *daemonRun) heartbeatLoop(ctx context.Context) {
	t := time.NewTicker(heartbeatInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			runtimeIDs, _ := d.runtimes.snapshot()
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

func (d *daemonRun) claimLoop(ctx context.Context) {
	t := time.NewTicker(pollInterval())
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_, runtimes := d.runtimes.snapshot()
			for _, rt := range runtimes {
				d.claimAll(ctx, rt)
			}
		}
	}
}

// reprobeLoop looks again for the agent CLIs that the daemon does not
// manage, so that a CLI that is installed or repaired after the start, or
// that did not answer in time at the start, becomes available without a
// restart.
func (d *daemonRun) reprobeLoop(ctx context.Context) {
	t := time.NewTicker(reprobeInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			d.reprobe(ctx)
		}
	}
}

// reprobe adds the CLIs that run now and that the daemon does not manage. It
// uses the add endpoint, not a new registration: a registration fails the
// jobs of the daemon, and these jobs still run. When the server does not
// accept the runtimes, the next probe tries again.
func (d *daemonRun) reprobe(ctx context.Context) {
	found, _ := discoverAgents(d.runtimes.providers())
	if len(found) == 0 || ctx.Err() != nil {
		return
	}
	req := d.register
	req.Runtimes = registers(found)
	resp, err := d.client.AddRuntimes(ctx, req)
	if err != nil {
		if ctx.Err() == nil {
			d.logger.Printf("add runtimes: %v", err)
		}
		return
	}
	d.runtimes.add(resp.Runtimes, execPaths(found))
	d.showAgents()
	for _, f := range found {
		d.logger.Printf("found %s %s at %s after the start", f.Provider, f.Version, f.ExecPath)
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

	// Enforce read-only scan invariants before routing by kind so a damaged
	// bot_scan task or contradictory scan/precheck combination can never enter
	// exec or workspace handlers, prepare directories, or call /start.
	if t.Role == "bot_scan" {
		wd := strings.TrimSpace(t.WorkDir)
		validDir := (t.ScanMode == "direct" && wd != "") || (t.ScanMode == "delegate" && wd == "")
		if t.Kind != "turn" || t.IsPrecheck || !t.ReadOnly || !validDir {
			d.failTask(t.ID, "", "", fmt.Sprintf("prepare read-only scan workspace: invalid bot_scan task (kind=%q, isPrecheck=%t, readOnly=%t, scanMode=%q)", t.Kind, t.IsPrecheck, t.ReadOnly, t.ScanMode))
			return
		}
	}
	if (t.ReadOnly || strings.TrimSpace(t.ScanMode) != "") && t.IsPrecheck {
		d.failTask(t.ID, "", "", "prepare read-only scan workspace: scan flags conflict with precheck marker")
		return
	}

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
	writableDirs := []string(nil)
	var scanCleanup func() error
	runScanCleanup := func() error {
		if scanCleanup == nil {
			return nil
		}
		fn := scanCleanup
		scanCleanup = nil
		return fn()
	}
	defer func() {
		if cerr := runScanCleanup(); cerr != nil {
			d.logger.Printf("task %s: cleanup scan workspace: %v", t.ID, cerr)
		}
	}()
	if t.ReadOnly {
		scanMode := strings.TrimSpace(t.ScanMode)
		switch scanMode {
		case "delegate":
			if workDir != "" {
				d.failTask(t.ID, "", "", "prepare delegate scan workspace: delegate scan must not specify a repository workDir")
				return
			}
			scratchDir, cleanup, err := prepareDelegateScanDir(t.ID)
			if err != nil {
				d.failTask(t.ID, "", "", fmt.Sprintf("prepare delegate scan workspace: %v", err))
				return
			}
			scanCleanup = cleanup
			workDir = scratchDir
		case "direct":
			if workDir == "" {
				d.failTask(t.ID, "", "", "prepare read-only scan workspace: direct scan requires a repository root")
				return
			}
			roDir, cleanup, err := prepareReadOnlyScanDir(ctx, t.ID, workDir)
			if err != nil {
				d.failTask(t.ID, "", "", fmt.Sprintf("prepare read-only scan workspace: %v", err))
				return
			}
			scanCleanup = cleanup
			workDir = roDir
		default:
			d.failTask(t.ID, "", "", fmt.Sprintf("prepare read-only scan workspace: unsupported scanMode %q", scanMode))
			return
		}
	} else {
		if workDir == "" {
			wd, err := makeWorkDir(t.ID)
			if err != nil {
				d.failTask(t.ID, "", "", fmt.Sprintf("prepare task workspace: %v", err))
				return
			}
			workDir = wd
		}
		writableDirs = gitCommonDirs(ctx, workDir)
	}

	unlockDir := d.lockDir(workDir)
	releaseDir := func() {
		if unlockDir != nil {
			unlockDir()
			unlockDir = nil
		}
	}
	defer releaseDir()

	if err := d.confirmStart(ctx, t); err != nil {
		d.logger.Printf("task %s: start rejected: %v", t.ID, err)
		return
	}

	execCtx, cancelExec := context.WithCancel(ctx)
	defer cancelExec()

	// A turn that takes input gets the new messages of people while it runs.
	// For another provider they wait on the server for the next turn.
	var inputs *turnInputs
	var inputCh <-chan agent.Input
	if t.AcceptsInput && agent.AcceptsInput(rt.provider) {
		inputs = newTurnInputs(d.client, t.ID, inputBuffer)
		inputCh = inputs.ch
	}

	var extraEnv []string
	var metaRoot *os.Root
	var metaDirID *dirIdentity
	var metaFileID *dirIdentity
	defer func() {
		if metaRoot != nil {
			defer metaRoot.Close()
			if err := cleanupVerifiedManifest(metaRoot, metaDirID, metaFileID); err != nil {
				d.logger.Printf("task %s: quarantine fallback manifest: %v", t.ID, err)
			}
		}
	}()
	// Fallback manifest applies only to writable handler turns (never bot,
	// bot_scan, or owner turns) and never exposes raw local_directory paths for
	// worktree-mode resources.
	isHandlerRole := t.Role != "bot" && t.Role != "bot_scan" && t.Role != "owner"
	if !t.ReadOnly && isHandlerRole && len(t.ProjectResources) > 0 && strings.TrimSpace(t.Env["COTASK_PROJECT_RESOURCES"]) == "" {
		if canonBase, berr := canonicalWorkspaceBase(); berr == nil {
			canonWorkDir := filepath.Clean(workDir)
			if resolved, rerr := filepath.EvalSymlinks(workDir); rerr == nil {
				canonWorkDir = filepath.Clean(resolved)
			}
			items := make([]provisionedResource, 0, len(t.ProjectResources))
			for _, r := range t.ProjectResources {
				var resolvedPath string
				switch r.Kind {
				case models.ResourceKindGitRepo:
					if r.IsPrimary {
						resolvedPath = canonWorkDir
					}
				case models.ResourceKindLocalDirectory:
					if r.ExecutionMode == models.ExecutionModeInPlace {
						if lp, lerr := validateInPlaceDir(r.LocalPath, canonBase, true); lerr == nil && lp == canonWorkDir {
							resolvedPath = lp
						}
					} else if r.IsPrimary {
						resolvedPath = canonWorkDir
					}
				}
				items = append(items, provisionedResource{
					ID:            r.ID,
					Kind:          r.Kind,
					Name:          r.Name,
					Path:          resolvedPath,
					RepoURL:       r.RepoURL,
					BaseBranch:    r.BaseBranch,
					SparsePaths:   r.SparsePaths,
					ExecutionMode: r.ExecutionMode,
					IsPrimary:     r.IsPrimary,
				})
			}
			if root, rerr := os.OpenRoot(canonBase); rerr == nil {
				if mpath, dirID, fileID, merr := writeWorkspaceManifest(root, canonBase, t.ID, workspaceManifest{
					TaskName:      safeName(t.ID),
					WorkspacePath: canonWorkDir,
					ExecutionMode: models.ExecutionModeWorktree,
					Resources:     items,
				}); merr == nil {
					metaRoot = root
					metaDirID = dirID
					metaFileID = fileID
					extraEnv = append(extraEnv, "COTASK_PROJECT_RESOURCES="+mpath)
				} else {
					if dirID != nil {
						_ = cleanupVerifiedManifest(root, dirID, fileID)
					}
					_ = root.Close()
				}
			}
		}
	}

	env := d.jobEnv(t.Env, extraEnv...)
	prompt := t.Prompt
	if d.turnWarning != nil {
		if warning := d.turnWarning(execCtx, jobPath(env), d.register.CLIVersion); warning != "" {
			d.logger.Printf("task %s: %s", t.ID, warning)
			prompt = warning + "\n\n" + prompt
		}
	}

	customArgs := t.CustomArgs
	if t.ReadOnly || t.Role == "bot_scan" {
		// Omit user custom arguments on read-only scans as defense in depth.
		customArgs = nil
	}
	b := agent.New(rt.provider, rt.execPath)
	msgs, doneCh, err := b.Execute(execCtx, prompt, agent.ExecOptions{
		Input:          inputCh,
		Model:          t.Model,
		ThinkingLevel:  t.ThinkingLevel,
		CustomArgs:     customArgs,
		Instructions:   t.Instructions,
		PriorSessionID: t.PriorSessionID,
		WorkDir:        workDir,
		Env:            env,
		WritableDirs:   writableDirs,
		ReadOnly:       t.ReadOnly,
	})
	if err != nil {
		releaseDir()
		if cerr := runScanCleanup(); cerr != nil {
			d.failTask(t.ID, workDir, "", fmt.Sprintf("start agent: %v; cleanup scan workspace: %v", err, cerr))
			return
		}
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

	// accepted acks the input of a signal that the agent took it.
	accepted := func(m agent.Msg) bool {
		if inputs == nil || m.Type != "status" || m.Status != agent.StatusInputAccepted {
			return false
		}
		inputs.accepted(ctx, m.InputID)
		return true
	}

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
			if accepted(m) || m.Type == "status" {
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
			} else if inputs != nil && !cancelledByServer {
				inputs.poll(ctx)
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
			if !accepted(m) && m.Type != "status" {
				pending = appendMsg(pending, m)
			}
		}
	}
	if inputs != nil {
		// The acks go before the end of the job: after it the server gives
		// the messages to the next turn.
		inputs.flushAcks(ctx)
	}
	doFlush()

	if cancelledByServer {
		d.logger.Printf("task %s cancelled by server", t.ID)
		return
	}
	if result.SessionID != "" {
		sessionID = result.SessionID
	}
	releaseDir()
	cleanupErr := runScanCleanup()
	switch {
	case result.Status == "cancelled":
		if cleanupErr != nil {
			d.logger.Printf("task %s: cleanup scan workspace: %v", t.ID, cleanupErr)
		}
		d.logger.Printf("task %s execution cancelled", t.ID)
	case result.Status == "failed" || result.Error != "":
		errMsg := result.Error
		if cleanupErr != nil {
			if errMsg != "" {
				errMsg = fmt.Sprintf("%s; cleanup scan workspace: %v", errMsg, cleanupErr)
			} else {
				errMsg = fmt.Sprintf("cleanup scan workspace: %v", cleanupErr)
			}
		}
		d.failTask(t.ID, workDir, sessionID, errMsg)
	case cleanupErr != nil:
		d.failTask(t.ID, workDir, sessionID, fmt.Sprintf("cleanup scan workspace: %v", cleanupErr))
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

// confirmStart confirms a claimed job has transitioned to running before the
// daemon executes it. Any 4xx response aborts immediately without retry. For
// writable non-scan turns, transient 5xx or transport errors are retried
// idempotently up to two additional times before aborting.
func (d *daemonRun) confirmStart(ctx context.Context, t *models.ClaimedTask) error {
	allowRetry := !t.ReadOnly && t.Role != "bot_scan"
	maxAttempts := 1
	if allowRetry {
		maxAttempts = 3
	}
	delays := []time.Duration{50 * time.Millisecond, 150 * time.Millisecond}
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			delay := delays[attempt-1]
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
		}
		err := d.client.Start(ctx, t.ID)
		if err == nil {
			return nil
		}
		lastErr = err
		var apiErr *apiError
		if errors.As(err, &apiErr) && apiErr.StatusCode >= http.StatusBadRequest && apiErr.StatusCode < http.StatusInternalServerError {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return lastErr
}
