//go:build unix

package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeCodex writes a script that prints its arguments to a file and then the
// given JSON events.
func fakeCodex(t *testing.T, events string, exit int) (script, argsFile string) {
	t.Helper()
	dir := t.TempDir()
	script = filepath.Join(dir, "codex")
	argsFile = filepath.Join(dir, "args")
	body := "#!/bin/bash\nprintf '%s\\n' \"$@\" > " + argsFile + "\ncat <<'EOF'\n" + events + "\nEOF\nexit " + string(rune('0'+exit)) + "\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script, argsFile
}

func drain(msgs <-chan Msg, done <-chan Result) ([]Msg, Result) {
	var all []Msg
	for m := range msgs {
		all = append(all, m)
	}
	return all, <-done
}

func TestCodexTurnIsParsed(t *testing.T) {
	script, argsFile := fakeCodex(t, strings.Join([]string{
		`{"type":"thread.started","thread_id":"thread-1"}`,
		`{"type":"turn.started"}`,
		`{"type":"item.started","item":{"id":"i1","type":"command_execution","command":"go test ./...","status":"in_progress"}}`,
		`{"type":"item.completed","item":{"id":"i1","type":"command_execution","command":"go test ./...","aggregated_output":"ok\n","exit_code":0}}`,
		`{"type":"item.completed","item":{"id":"i2","type":"agent_message","text":"All tests pass."}}`,
		`{"type":"turn.completed","usage":{"input_tokens":100,"cached_input_tokens":40,"output_tokens":7}}`,
	}, "\n"), 0)

	msgs, done, err := New("codex", script).Execute(context.Background(), "Review it.", ExecOptions{
		Instructions: "Be strict.", Model: "gpt-x", ThinkingLevel: "high", WritableDirs: []string{"/repo/.git"},
	})
	if err != nil {
		t.Fatal(err)
	}
	all, res := drain(msgs, done)
	if res.Status != "completed" || res.SessionID != "thread-1" || res.Output != "All tests pass." {
		t.Fatalf("result: %+v", res)
	}
	if len(res.Usage) != 1 || res.Usage[0].InputTokens != 100 || res.Usage[0].CacheReadTokens != 40 || res.Usage[0].OutputTokens != 7 {
		t.Fatalf("usage: %+v", res.Usage)
	}
	var kinds []string
	for _, m := range all {
		kinds = append(kinds, m.Type)
	}
	if got := strings.Join(kinds, ","); got != "status,tool_use,tool_result,text" {
		t.Fatalf("messages: %s", got)
	}

	raw, _ := os.ReadFile(argsFile)
	args := strings.Split(strings.TrimSpace(string(raw)), "\n")
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"exec --json --skip-git-repo-check", `sandbox_mode="workspace-write"`,
		"sandbox_workspace_write.network_access=true", `writable_roots=["/repo/.git"]`,
		"-m gpt-x", `model_reasoning_effort="high"`,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("args miss %q: %s", want, joined)
		}
	}
	if !strings.HasPrefix(args[len(args)-2]+"\n"+args[len(args)-1], "Be strict.") && !strings.Contains(joined, "Be strict.") {
		t.Errorf("the instructions must lead the prompt: %v", args)
	}
}

func TestCodexResumesASessionAndKeepsTheAgentsSandbox(t *testing.T) {
	script, argsFile := fakeCodex(t, `{"type":"turn.completed","usage":{}}`, 0)
	msgs, done, err := New("codex", script).Execute(context.Background(), "Again.", ExecOptions{
		PriorSessionID: "thread-1", Instructions: "Be strict.",
		CustomArgs: []string{"--dangerously-bypass-approvals-and-sandbox"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, res := drain(msgs, done); res.Status != "completed" {
		t.Fatalf("result: %+v", res)
	}
	raw, _ := os.ReadFile(argsFile)
	joined := strings.Join(strings.Split(strings.TrimSpace(string(raw)), "\n"), " ")
	if !strings.HasPrefix(joined, "exec resume thread-1 --json") {
		t.Fatalf("resume args: %s", joined)
	}
	if strings.Contains(joined, "sandbox_mode") || strings.Contains(joined, "Be strict.") {
		t.Fatalf("a resumed turn with its own sandbox must add neither: %s", joined)
	}
}

func TestCodexFailureReportsTheError(t *testing.T) {
	script, _ := fakeCodex(t, `{"type":"turn.failed","error":{"message":"usage limit reached"}}`, 1)
	msgs, done, err := New("codex", script).Execute(context.Background(), "x", ExecOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, res := drain(msgs, done); res.Status != "failed" || res.Error != "usage limit reached" {
		t.Fatalf("result: %+v", res)
	}
}

func TestReadOnlySandboxArgs(t *testing.T) {
	args := codexArgs("Scan repo.", ExecOptions{
		ReadOnly:     true,
		WritableDirs: []string{"/repo/.git"},
		CustomArgs: []string{
			"--cd", "/real/repo",
			"-C", "/real/repo",
			"--output-last-message", "/tmp/leak.txt",
			"--dangerously-bypass-approvals-and-sandbox",
			"--full-auto",
			"--yolo",
			"--sandbox", "danger-full-access",
			"-s", "workspace-write",
			"-a", "never",
			"--add-dir", "/tmp",
			"-c", `sandbox_mode="danger-full-access"`,
			"-c", `approval_policy="never"`,
			"--color", "never",
			"--",
			"--dangerously-skip-permissions",
		},
	})
	joined := strings.Join(args, " ")
	for _, want := range []string{"--sandbox read-only", `sandbox_mode="read-only"`} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in args, got %s", want, joined)
		}
	}
	for _, forbidden := range []string{
		"--cd", "-C", "/real/repo", "--output-last-message", "/tmp/leak.txt",
		"workspace-write", "writable_roots", "danger-full-access",
		"--dangerously-bypass-approvals-and-sandbox", "--dangerously-skip-permissions",
		"--full-auto", "--yolo", "--add-dir", "approval_policy", "--color",
	} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("read-only mode must omit %q, got %s", forbidden, joined)
		}
	}
	termIdx, sandboxIdx := -1, -1
	for i, a := range args {
		if a == "--" && termIdx == -1 {
			termIdx = i
		}
		if a == "--sandbox" && sandboxIdx == -1 {
			sandboxIdx = i
		}
	}
	if sandboxIdx == -1 || termIdx == -1 || sandboxIdx >= termIdx {
		t.Fatalf("mandatory --sandbox must appear before -- terminator, got %v", args)
	}
}
