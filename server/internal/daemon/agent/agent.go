// Package agent provides the execution backends that drive a local agent CLI
// (claude, codex, cursor, opencode) for a single task turn. A Backend spawns
// the underlying process, streams its timeline as Msg values, and reports a
// final Result. Backends are stateless and created per task via New.
package agent

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/gump/cotask/server/internal/models"
)

// Msg is one streamed event from a running backend. Type is one of
// text|thinking|tool_use|tool_result|error|status. The "status" type carries
// out-of-band signals (e.g. a discovered SessionID) and is not persisted as a
// task message.
type Msg struct {
	Type      string
	Tool      string
	Content   string
	Input     json.RawMessage
	Output    string
	SessionID string
	Status    string
	// InputID names the Input that the agent accepted, with the status
	// StatusInputAccepted.
	InputID string
}

// StatusInputAccepted is the status of a Msg that tells that the agent took
// an Input into its conversation.
const StatusInputAccepted = "input_accepted"

// Input is a message for a turn that runs. The backend reports it with
// StatusInputAccepted only when the agent confirms that it took it. An input
// that the agent did not confirm is not delivered.
type Input struct {
	ID   string
	Text string
}

// AcceptsInput reports whether the backend of a provider can give an Input
// to a turn that runs. The turns of other providers read new messages in
// their next turn.
func AcceptsInput(provider string) bool {
	return provider == "claude"
}

// Result is the terminal outcome of a backend execution.
type Result struct {
	Status    string // completed | failed | cancelled
	Output    string
	Error     string
	SessionID string
	Usage     []models.TaskUsage
}

// ExecOptions configures a single Execute call.
type ExecOptions struct {
	Model          string
	ThinkingLevel  string
	CustomArgs     []string
	Instructions   string
	PriorSessionID string
	WorkDir        string
	// Env is the full environment of the agent process. Nil means the
	// environment of the daemon.
	Env []string
	// WritableDirs are directories outside WorkDir that the agent must be
	// able to write, for a backend that runs in a sandbox. For a git
	// worktree it is the repository that owns the worktree.
	WritableDirs []string
	// ReadOnly restricts the executor to read-only access where supported.
	ReadOnly bool
	// Input carries messages for the running turn. Only a backend for which
	// AcceptsInput is true reads it.
	Input <-chan Input
}

// Backend runs one agent turn. Execute returns a channel of streamed messages
// and a one-shot channel carrying the final Result. The msgs channel is closed
// when streaming ends; the Result is then delivered on done. Cancelling ctx
// SIGKILLs the underlying process.
type Backend interface {
	Execute(ctx context.Context, prompt string, opts ExecOptions) (msgs <-chan Msg, done <-chan Result, err error)
}

// New returns the backend for a provider. claude and codex have parsers for
// their event streams; everything else falls back to a one-shot generic
// backend.
func New(provider, execPath string) Backend {
	switch provider {
	case "claude":
		return &claudeBackend{execPath: execPath}
	case "codex":
		return &codexBackend{execPath: execPath}
	default:
		return &genericBackend{provider: provider, execPath: execPath}
	}
}

// firstNonEmpty returns the first non-empty string of its arguments.
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// errorLine finds the line of a process's error output that names the
// problem: "Error: ...", "fatal: ...", "panic: ...".
var errorLine = regexp.MustCompile(`(?i)^(error|fatal|panic)\b.*:`)

// FailureReason returns one line that tells why a process failed. A stack
// trace ends with lines that say nothing, so the line that names the error
// comes first; without one, it is the last line of the error output, and
// without output, the fallback.
func FailureReason(stderr, fallback string) string {
	last := ""
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if errorLine.MatchString(line) {
			return line
		}
		last = line
	}
	if last == "" {
		return fallback
	}
	return last
}
