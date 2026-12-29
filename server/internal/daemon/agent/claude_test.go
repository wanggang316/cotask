//go:build unix

package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// The test binary acts as the claude CLI when FAKE_CLAUDE names a scenario.
func TestMain(m *testing.M) {
	if scenario := os.Getenv("FAKE_CLAUDE"); scenario != "" {
		fakeClaude(scenario)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// fakeClaude reads stream-json frames on stdin and writes events on stdout.
func fakeClaude(scenario string) {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
	out := json.NewEncoder(os.Stdout)
	read := func() (map[string]any, bool) {
		if !in.Scan() {
			return nil, false
		}
		var f map[string]any
		_ = json.Unmarshal(in.Bytes(), &f)
		return f, true
	}
	text := func(s string) {
		_ = out.Encode(map[string]any{"type": "assistant", "session_id": "s1",
			"message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "text", "text": s}}}})
	}
	result := func(s string, tokens int) {
		_ = out.Encode(map[string]any{"type": "result", "session_id": "s1", "result": s,
			"usage": map[string]any{"input_tokens": tokens, "output_tokens": 1}})
	}
	replay := func(f map[string]any) {
		f["isReplay"] = true
		f["session_id"] = "s1"
		_ = out.Encode(f)
	}
	args := strings.Join(os.Args[1:], " ")
	if !strings.Contains(args, "--replay-user-messages") {
		result("no replay flag", 0)
		return
	}

	prompt, _ := read()
	_ = out.Encode(map[string]any{"type": "system", "subtype": "init", "session_id": "s1"})
	replay(prompt)
	switch scenario {
	case "plain":
		text("done")
		result("done", 10)
		// A real CLI waits for more input; the backend ends it.
		for {
			if _, ok := read(); !ok {
				return
			}
		}
	case "steer":
		text("working")
		input, _ := read()
		replay(input)
		text("got it")
		result("steered", 10)
		for {
			if _, ok := read(); !ok {
				return
			}
		}
	case "queued":
		// The input arrives while the first query runs; the CLI answers it
		// in a second query after the first result.
		text("working")
		input, _ := read()
		result("first", 10)
		replay(input)
		text("now the input")
		result("second", 5)
		read() // the end of the input
	case "successive":
		text("working")
		first, _ := read()
		result("first", 10)
		replay(first)
		text("working")
		second, ok := read()
		if !ok {
			return
		}
		replay(second)
		result("third", 5)
	case "dropped":
		// The input arrives too late: the CLI ends without it.
		text("working")
		read()
		result("first", 10)
		read()
	}
}

func fakeClaudeBackend(t *testing.T, scenario string) Backend {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_CLAUDE", scenario)
	return New("claude", exe)
}

// runWithInput starts a turn and sends one input after the first text of the
// agent.
func runWithInput(t *testing.T, scenario string, input *Input) ([]Msg, Result) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	inputs := make(chan Input, 1)
	msgs, done, err := fakeClaudeBackend(t, scenario).Execute(ctx, "Plan the week.", ExecOptions{Input: inputs})
	if err != nil {
		t.Fatal(err)
	}
	var all []Msg
	for m := range msgs {
		all = append(all, m)
		if m.Type == "text" && m.Content == "working" && input != nil {
			inputs <- *input
		}
	}
	return all, <-done
}

func accepted(msgs []Msg) []string {
	var ids []string
	for _, m := range msgs {
		if m.Type == "status" && m.Status == StatusInputAccepted {
			ids = append(ids, m.InputID)
		}
	}
	return ids
}

func TestClaudeTurnWithoutInputEndsAtTheResult(t *testing.T) {
	all, res := runWithInput(t, "plain", nil)
	if res.Status != "completed" || res.Output != "done" || res.SessionID != "s1" {
		t.Fatalf("result: %+v", res)
	}
	if ids := accepted(all); len(ids) != 0 {
		t.Fatalf("the prompt is not an input: %v", ids)
	}
}

func TestClaudeAcceptsAnInputDuringTheTurn(t *testing.T) {
	all, res := runWithInput(t, "steer", &Input{ID: "7", Text: "Gump wrote: plan the month"})
	if ids := accepted(all); len(ids) != 1 || ids[0] != "7" {
		t.Fatalf("accepted inputs: %v in %+v", ids, all)
	}
	if res.Status != "completed" || res.Output != "steered" {
		t.Fatalf("result: %+v", res)
	}
	var texts []string
	for _, m := range all {
		if m.Type == "text" {
			texts = append(texts, m.Content)
		}
	}
	if fmt.Sprint(texts) != "[working got it]" {
		t.Fatalf("the replay is not a message of the timeline: %v", texts)
	}
}

func TestClaudeAnswersAnInputThatArrivesAtTheEndOfTheQuery(t *testing.T) {
	all, res := runWithInput(t, "queued", &Input{ID: "8", Text: "Gump wrote: and the month?"})
	if ids := accepted(all); len(ids) != 1 || ids[0] != "8" {
		t.Fatalf("accepted inputs: %v", ids)
	}
	if res.Status != "completed" || res.Output != "second" {
		t.Fatalf("the turn ends with the last query: %+v", res)
	}
	if len(res.Usage) != 2 || res.Usage[0].InputTokens+res.Usage[1].InputTokens != 15 {
		t.Fatalf("the usage of both queries: %+v", res.Usage)
	}
}

func TestClaudeDoesNotAcknowledgeAnInputThatItDropped(t *testing.T) {
	all, res := runWithInput(t, "dropped", &Input{ID: "9", Text: "Gump wrote: too late"})
	if ids := accepted(all); len(ids) != 0 {
		t.Fatalf("a dropped input is not accepted: %v", ids)
	}
	if res.Status != "completed" || res.Output != "first" {
		t.Fatalf("result: %+v", res)
	}
}

func TestClaudeTakesMoreInputWhileItAnswersAFollowUp(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	inputs := make(chan Input, 2)
	msgs, done, err := fakeClaudeBackend(t, "successive").Execute(ctx, "Plan", ExecOptions{Input: inputs})
	if err != nil {
		t.Fatal(err)
	}
	followUps := []Input{{ID: "1", Text: "Add Friday"}, {ID: "2", Text: "Add Monday"}}
	var all []Msg
	for msg := range msgs {
		if msg.Type == "text" && msg.Content == "working" && len(followUps) > 0 {
			inputs <- followUps[0]
			followUps = followUps[1:]
		}
		all = append(all, msg)
	}
	if res := <-done; res.Output != "third" || fmt.Sprint(accepted(all)) != "[1 2]" {
		t.Fatalf("result %q, accepted %v", res.Output, accepted(all))
	}
}

func TestReadOnlyToolPolicyAndControlDenial(t *testing.T) {
	args := claudeArgs(ExecOptions{
		ReadOnly: true,
		CustomArgs: []string{
			"--cd", "/real/repo",
			"--output-last-message", "/tmp/leak.txt",
			"--dangerously-skip-permissions",
			"--permission-mode", "bypassPermissions",
			"--tools", "Bash,Edit,Write",
			"--allowedTools", "Bash",
			"--disallowedTools", "",
			"--add-dir", "/etc",
			"--max-turns", "4",
			"--",
			"--dangerously-skip-permissions",
		},
	})
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--permission-mode default",
		"--tools Read,Glob,Grep",
		"--allowedTools Read,Glob,Grep",
		"--disallowedTools Bash,Edit,Write,MultiEdit,NotebookEdit",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in args, got %s", want, joined)
		}
	}
	for _, forbidden := range []string{
		"--cd", "/real/repo", "--output-last-message", "/tmp/leak.txt",
		"bypassPermissions", "--dangerously-skip-permissions", "--add-dir", "--max-turns", " -- ",
	} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("read-only mode must omit %q, got %s", forbidden, joined)
		}
	}

	denyBash := buildControlResponse(streamEnvelope{
		RequestID: "r1",
		Request:   json.RawMessage(`{"tool_name":"Bash","input":{"command":"rm -rf /"}}`),
	}, true)
	if denyBash.Response.Response["behavior"] != "deny" {
		t.Fatalf("expected Bash control request to be denied in read-only mode, got %+v", denyBash.Response.Response)
	}
	allowRead := buildControlResponse(streamEnvelope{
		RequestID: "r2",
		Request:   json.RawMessage(`{"tool_name":"Read","input":{"file_path":"README.md"}}`),
	}, true)
	if allowRead.Response.Response["behavior"] != "allow" {
		t.Fatalf("expected Read control request to be allowed in read-only mode, got %+v", allowRead.Response.Response)
	}
}
