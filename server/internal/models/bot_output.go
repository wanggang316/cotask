package models

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"
)

// maxStepRunes bounds a step line: the bubble shows what the agent does,
// not the full command.
const maxStepRunes = 80

// stepFields are the fields of the input of a tool that say best what a step
// does, best first.
var stepFields = []string{"description", "command", "file_path", "path", "pattern", "query", "url", "prompt"}

// shellWrapper matches the shell that some agents put around a command, as
// in `/bin/zsh -lc 'cotask task list'`.
var shellWrapper = regexp.MustCompile(`^\S*sh -l?c\s+(.+)$`)

// BotOutputLines turns the timeline entries of a turn into the lines of the
// loading bubble: the text of the agent, and a short line for each tool that
// it uses. Thinking, tool results and errors stay out.
func BotOutputLines(msgs []TaskMessage) []BotOutputLine {
	out := []BotOutputLine{}
	for _, m := range msgs {
		switch m.Type {
		case "text":
			if strings.TrimSpace(m.Content) != "" {
				out = append(out, BotOutputLine{Seq: m.Seq, Kind: "text", Text: m.Content})
			}
		case "tool_use":
			out = append(out, BotOutputLine{Seq: m.Seq, Kind: "step", Text: stepLine(m.Tool, m.Input)})
		}
	}
	return out
}

// stepLine is one short line for the use of a tool: the tool and what it
// works on, as in "Bash: List the tasks of the project".
func stepLine(tool string, input json.RawMessage) string {
	tool = strings.TrimSpace(tool)
	if tool == "" {
		tool = "Tool"
	}
	var fields map[string]any
	if json.Unmarshal(input, &fields) != nil {
		return tool
	}
	for _, k := range stepFields {
		v, _ := fields[k].(string)
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		if k == "command" {
			if m := shellWrapper.FindStringSubmatch(v); m != nil {
				v = strings.Trim(m[1], `'"`)
			}
		}
		if i := strings.IndexByte(v, '\n'); i >= 0 {
			v = strings.TrimSpace(v[:i]) + " …"
		}
		return tool + ": " + truncateRunes(v, maxStepRunes)
	}
	return tool
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n-1])) + "…"
}
