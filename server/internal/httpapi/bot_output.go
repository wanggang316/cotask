package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/gump/cotask/server/internal/models"
)

// botOutputEvent is the SSE event of the channel stream that carries new
// output of the running turn of the bot.
const botOutputEvent = "bot_output"

// maxStepRunes bounds a step line: the bubble shows what the agent does,
// not the full command.
const maxStepRunes = 80

// stepFields are the fields of the input of a tool that say best what a step
// does, best first.
var stepFields = []string{"description", "command", "file_path", "path", "pattern", "query", "url", "prompt"}

// shellWrapper matches the shell that some agents put around a command, as
// in `/bin/zsh -lc 'cotask task list'`.
var shellWrapper = regexp.MustCompile(`^\S*sh -l?c\s+(.+)$`)

// botOutputLines turns the timeline entries of a turn into the lines of the
// loading bubble: the text of the agent, and a short line for each tool that
// it uses. Thinking, tool results and errors stay out.
func botOutputLines(msgs []models.TaskMessage) []models.BotOutputLine {
	out := []models.BotOutputLine{}
	for _, m := range msgs {
		switch m.Type {
		case "text":
			if strings.TrimSpace(m.Content) != "" {
				out = append(out, models.BotOutputLine{Seq: m.Seq, Kind: "text", Text: m.Content})
			}
		case "tool_use":
			out = append(out, models.BotOutputLine{Seq: m.Seq, Kind: "step", Text: stepLine(m.Tool, m.Input)})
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

// publishBotOutput sends the new output of a turn of a bot to the clients of
// the channel of its project. The output of other jobs goes nowhere.
func (a *API) publishBotOutput(r *http.Request, jobID string, msgs []models.TaskMessage) {
	projectID, err := a.store.JobBotProject(r.Context(), userIDFrom(r.Context()), jobID)
	if err != nil {
		slog.Warn("bot output", "job", jobID, "err", err)
		return
	}
	if projectID == "" {
		return
	}
	lines := botOutputLines(msgs)
	if len(lines) == 0 {
		return
	}
	a.hub.Publish(channelTopic(projectID), botOutputEvent, models.BotOutput{JobID: jobID, Lines: lines})
}

// handleGetBotOutput returns the output of the running turn of the bot of a
// project so far, so that a client that opens the channel during a turn, or
// that reconnects to its stream, shows the whole bubble. It is empty when no
// turn runs: the history keeps only the final reply.
func (a *API) handleGetBotOutput(w http.ResponseWriter, r *http.Request) {
	projectID := chi.URLParam(r, "id")
	out := models.BotOutput{Lines: []models.BotOutputLine{}}
	st, err := a.store.GetBotState(r.Context(), projectID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if st.Working() {
		msgs, err := a.store.BotTurnMessages(r.Context(), projectID, st.JobID)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		out.JobID, out.Lines = st.JobID, botOutputLines(msgs)
	}
	writeJSON(w, http.StatusOK, out)
}
