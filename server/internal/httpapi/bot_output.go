package httpapi

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/gump/cotask/server/internal/models"
)

// botOutputEvent is the SSE event of the channel stream that carries new
// output of the running turn of the bot.
const botOutputEvent = "bot_output"

// publishBotOutput sends the new output of a turn of a bot to the clients of
// the channel of its project. The output of other jobs goes nowhere.
func (a *API) publishBotOutput(r *http.Request, jobID string, msgs []models.TaskMessage) {
	projectID, chatID, err := a.store.JobBotProject(r.Context(), userIDFrom(r.Context()), jobID)
	if err != nil {
		slog.Warn("bot output", "job", jobID, "err", err)
		return
	}
	if projectID == "" {
		return
	}
	lines := models.BotOutputLines(msgs)
	if len(lines) == 0 {
		return
	}
	a.hub.Publish(channelTopic(projectID), botOutputEvent, models.BotOutput{
		JobID:  jobID,
		ChatID: chatID,
		Lines:  lines,
	})
}

// handleGetBotOutput returns the output of the running turn of the bot of a
// project so far, so that a client that opens the channel during a turn, or
// that reconnects to its stream, shows the whole bubble. It is empty when no
// turn runs: the history keeps only the final reply.
func (a *API) handleGetBotOutput(w http.ResponseWriter, r *http.Request) {
	projectID := chi.URLParam(r, "id")
	chatID := strings.TrimSpace(r.URL.Query().Get("chatId"))
	if chatID != "" {
		if _, err := a.store.GetBotChat(r.Context(), projectID, chatID); err != nil {
			writeStoreErr(w, err)
			return
		}
	}
	out := models.BotOutput{ChatID: chatID, Lines: []models.BotOutputLine{}}
	st, err := a.store.GetBotStateForChat(r.Context(), projectID, chatID)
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
		out.JobID, out.Lines = st.JobID, models.BotOutputLines(msgs)
	}
	writeJSON(w, http.StatusOK, out)
}
