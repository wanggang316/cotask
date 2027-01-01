package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
	"github.com/gump/cotask/server/internal/workflow"
)

// The bot of a project talks with the people of the team in the channel of
// the project. During a turn it acts with the cotask CLI, like the owner of a
// task, but botGuard keeps it to its own project and to a short list of
// actions. A change of the settings of the project becomes a proposal, which
// a person applies with the role of that person.

func channelTopic(projectID string) string { return "channel:" + projectID }

// reconcileBot runs the bot of a project after a fact about it changed. A
// failure is logged; the next sweep tries again.
func (a *API) reconcileBot(r *http.Request, projectID string) {
	if projectID == "" {
		return
	}
	if err := a.engine.ReconcileBot(r.Context(), projectID); err != nil && !errors.Is(err, engine.ErrNotFound) {
		slog.Warn("reconcile bot", "project", projectID, "err", err)
	}
}

// handleGetChannel lists the events of the channel of a project: the newest
// ones, or the ones after ?after=.
func (a *API) handleGetChannel(w http.ResponseWriter, r *http.Request) {
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	chatID := strings.TrimSpace(r.URL.Query().Get("chatId"))
	events, err := a.store.ListChannelEventsForChat(r.Context(), chi.URLParam(r, "id"), chatID, after, limit)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, events)
}

// handleGetProjectBot tells who the bot of the project is and what it does.
func (a *API) handleGetProjectBot(w http.ResponseWriter, r *http.Request) {
	p, err := a.store.GetProject(r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	out := models.ProjectBot{AgentID: p.BotAgentID, Status: engine.StatusIdle}
	if p.BotAgentID != nil {
		if ag, err := a.store.GetAgent(r.Context(), teamIDFrom(r.Context()), *p.BotAgentID); err == nil {
			out.AgentName, out.AgentProvider = ag.Name, ag.Provider
		}
	}
	out.OwnerWork, err = a.store.OwnerWork(r.Context(), p.ID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	chatID := strings.TrimSpace(r.URL.Query().Get("chatId"))
	st, err := a.store.GetBotStateForChat(r.Context(), p.ID, chatID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if st != nil {
		out.Working, out.JobID, out.Paused, out.Limited = st.Working(), st.JobID, st.Paused, st.Limited
		out.Status = st.Status()
		if st.Ask != nil {
			out.Ask = &models.ProjectBotAsk{
				Status:      st.Ask.Status,
				Text:        st.Ask.Text,
				Options:     append([]string{}, st.Ask.Options...),
				Recommended: st.Ask.Recommended,
				Questions:   modelQuestionsFromEngine(st.Ask.Questions),
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func modelQuestionsFromEngine(qs []engine.StructuredQuestion) []models.StructuredQuestion {
	if len(qs) == 0 {
		return nil
	}
	out := make([]models.StructuredQuestion, len(qs))
	for i, q := range qs {
		out[i] = models.StructuredQuestion{
			ID:          q.ID,
			Question:    q.Question,
			Options:     append([]string{}, q.Options...),
			Recommended: q.Recommended,
			Multi:       q.Multi,
			Answer:      append([]string{}, q.Answer...),
			AnsweredBy:  q.AnsweredBy,
			AnsweredAt:  q.AnsweredAt,
		}
	}
	return out
}

func engineQuestionsFromModel(qs []models.StructuredQuestion) []engine.StructuredQuestion {
	if len(qs) == 0 {
		return nil
	}
	out := make([]engine.StructuredQuestion, len(qs))
	for i, q := range qs {
		out[i] = engine.StructuredQuestion{
			ID:          q.ID,
			Question:    q.Question,
			Options:     append([]string{}, q.Options...),
			Recommended: q.Recommended,
			Multi:       q.Multi,
		}
	}
	return out
}

type answerAskRequest struct {
	ChatID  string                  `json:"chatId"`
	Answers []models.QuestionAnswer `json:"answers"`
}

func toEngineAnswers(in []models.QuestionAnswer) []engine.QuestionAnswer {
	out := make([]engine.QuestionAnswer, len(in))
	for i, a := range in {
		out[i] = engine.QuestionAnswer{
			QuestionID: a.QuestionID,
			Values:     a.Values,
			FreeText:   a.FreeText,
		}
	}
	return out
}

func (a *API) handleAnswerBotAsk(w http.ResponseWriter, r *http.Request) {
	var req answerAskRequest
	if err := decode(r, &req); err != nil || len(req.Answers) == 0 {
		writeErr(w, http.StatusBadRequest, "answers are required")
		return
	}
	projectID := chi.URLParam(r, "id")
	chatID := strings.TrimSpace(req.ChatID)
	if chatID == "" {
		chatID = strings.TrimSpace(r.URL.Query().Get("chatId"))
	}
	allAnswered, err := a.engine.AnswerBotAskChat(r.Context(), projectID, chatID, engine.Person(userIDFrom(r.Context())), toEngineAnswers(req.Answers))
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"allAnswered": allAnswered})
}

type channelMessageRequest struct {
	ChatID  string `json:"chatId"`
	ReplyTo *struct {
		ProjectID string `json:"projectId"`
		Seq       int64  `json:"seq"`
		Part      int    `json:"part,omitempty"`
	} `json:"replyTo"`
	Text string `json:"text"`
	// FileIDs are files of the channel that the person uploaded for this
	// message (POST /projects/{id}/channel/files).
	FileIDs []string `json:"fileIds"`
}

func (a *API) handleStopBot(w http.ResponseWriter, r *http.Request) {
	var req struct {
		JobID  string `json:"jobId"`
		ChatID string `json:"chatId"`
	}
	if err := decode(r, &req); err != nil || req.JobID == "" {
		writeErr(w, http.StatusBadRequest, "jobId is required")
		return
	}
	chatID := strings.TrimSpace(req.ChatID)
	if chatID == "" {
		chatID = strings.TrimSpace(r.URL.Query().Get("chatId"))
	}
	if err := a.engine.StopBotChat(r.Context(), chi.URLParam(r, "id"), chatID, req.JobID); err != nil {
		writeEngineErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handlePostChannelMessage writes a message of a person in the channel and
// routes it to the quoted issue or the project bot.
func (a *API) handlePostChannelMessage(w http.ResponseWriter, r *http.Request) {
	var req channelMessageRequest
	if err := decode(r, &req); err != nil || (strings.TrimSpace(req.Text) == "" && len(req.FileIDs) == 0) {
		writeErr(w, http.StatusBadRequest, "text or a file is required")
		return
	}
	if len(req.FileIDs) > 20 {
		writeErr(w, http.StatusBadRequest, "a message can have 20 files at most")
		return
	}
	projectID := chi.URLParam(r, "id")
	var files []engine.File
	for _, id := range req.FileIDs {
		att, err := a.store.GetAttachment(r.Context(), id)
		if err != nil || att.ProjectID != projectID || att.TaskID != "" {
			writeErr(w, http.StatusBadRequest, "the file "+id+" is not a file of the channel of this project")
			return
		}
		files = append(files, engine.File{ID: att.ID, Name: att.Name, ContentType: att.ContentType, Size: att.Size})
	}
	clientID := chi.URLParam(r, "clientId")
	if !validClientID(clientID) {
		writeErr(w, http.StatusBadRequest, "invalid client id")
		return
	}
	chatID := strings.TrimSpace(req.ChatID)
	if chatID == "" {
		chatID = strings.TrimSpace(r.URL.Query().Get("chatId"))
	}
	if ref := req.ReplyTo; ref != nil && chatID == "" {
		if ref.ProjectID != projectID || ref.Seq <= 0 {
			writeErr(w, http.StatusBadRequest, "invalid channel reference")
			return
		}
		user := userIDFrom(r.Context())
		task, err := a.store.ReplyChannel(r.Context(), projectID, user, ref.Seq, ref.Part, engine.ChannelPost(engine.Person(user), strings.TrimSpace(req.Text), files, clientID))
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		a.engine.OnBotChange(projectID, false)
		a.reconcile(r, task)
	} else if err := a.engine.PostChannelChat(r.Context(), projectID, chatID, engine.Person(userIDFrom(r.Context())), strings.TrimSpace(req.Text), files, clientID); err != nil {
		writeEngineErr(w, err)
		return
	}
	if clientID != "" {
		event, err := a.store.ChannelReceiptForChat(r.Context(), projectID, chatID, userIDFrom(r.Context()), clientID)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]any{"accepted": event != nil, "event": event})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleChannelReceipt(w http.ResponseWriter, r *http.Request) {
	chatID := strings.TrimSpace(r.URL.Query().Get("chatId"))
	event, err := a.store.ChannelReceiptForChat(r.Context(), chi.URLParam(r, "id"), chatID, userIDFrom(r.Context()), chi.URLParam(r, "clientId"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"accepted": event != nil, "event": event})
}

// handleApplyProposal applies a proposal of the bot as the person who asks:
// the request of the bot runs again with the login and the role of that
// person, and the outcome goes to the channel.
func (a *API) handleApplyProposal(w http.ResponseWriter, r *http.Request) {
	projectID := chi.URLParam(r, "id")
	seq, _ := strconv.ParseInt(chi.URLParam(r, "seq"), 10, 64)
	p, err := a.store.GetChannelProposal(r.Context(), projectID, seq)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if p.Status != "pending" {
		writeErr(w, http.StatusConflict, "the proposal is decided already")
		return
	}
	// A fresh routing context: the router routes the replayed request from
	// its own path.
	ctx := context.WithValue(r.Context(), chi.RouteCtxKey, nil)
	req, err := http.NewRequestWithContext(ctx, p.Method, "/api"+p.Path, bytes.NewReader(p.Body))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", r.Header.Get("Authorization"))
	req.Header.Set(teamHeader, teamIDFrom(r.Context()))
	rec := &captureWriter{header: http.Header{}}
	a.router().ServeHTTP(rec, req)
	if rec.status >= 300 {
		writeErr(w, rec.status, "the change was not applied: "+errorText(rec.body.Bytes()))
		return
	}
	if err := a.store.DecideChannelProposal(r.Context(), projectID, seq, "applied", userIDFrom(r.Context()), ""); err != nil {
		writeStoreErr(w, err)
		return
	}
	a.reconcileBot(r, projectID)
	w.WriteHeader(http.StatusNoContent)
}

// handleDismissProposal closes a proposal of the bot without the change.
func (a *API) handleDismissProposal(w http.ResponseWriter, r *http.Request) {
	projectID := chi.URLParam(r, "id")
	seq, _ := strconv.ParseInt(chi.URLParam(r, "seq"), 10, 64)
	if _, err := a.store.GetChannelProposal(r.Context(), projectID, seq); err != nil {
		writeStoreErr(w, err)
		return
	}
	if err := a.store.DecideChannelProposal(r.Context(), projectID, seq, "dismissed", userIDFrom(r.Context()), ""); err != nil {
		writeStoreErr(w, err)
		return
	}
	a.reconcileBot(r, projectID)
	w.WriteHeader(http.StatusNoContent)
}

// handleChannelStream tells a client when the channel or the bot of a
// project changes. Like the room stream, it authenticates from the header or
// from ?token=.
func (a *API) handleChannelStream(w http.ResponseWriter, r *http.Request) {
	team, ok := a.streamTeam(w, r)
	if !ok {
		return
	}
	projectID := chi.URLParam(r, "id")
	if err := a.store.InTeam(r.Context(), store.KindProject, team.ID, projectID); err != nil {
		writeStoreErr(w, err)
		return
	}
	a.serveTopic(w, r, channelTopic(projectID))
}

// projectsTopic carries the changes of the projects of a team that a list of
// the projects shows: today the status of their bots.
func projectsTopic(teamID string) string { return "projects:" + teamID }

// botStatusEvent is the SSE event of a change of the status of a bot.
const botStatusEvent = "bot_status"

// publishBotStatus tells the clients of the team of a project the status of
// its bot. Every change of the bot sends it; the clients keep the last one.
func (a *API) publishBotStatus(projectID string) {
	teamID, status, err := a.store.BotStatusOf(context.Background(), projectID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			slog.Warn("bot status", "project", projectID, "err", err)
		}
		return
	}
	a.hub.Publish(projectsTopic(teamID), botStatusEvent, map[string]string{"projectId": projectID, "botStatus": status})
}

// handleProjectsStream tells a client the changes of the projects of its
// team, for the list of the projects. It authenticates like the channel
// stream; ?team= names the team.
func (a *API) handleProjectsStream(w http.ResponseWriter, r *http.Request) {
	team, ok := a.streamTeam(w, r)
	if !ok {
		return
	}
	a.serveTopic(w, r, projectsTopic(team.ID))
}

// streamTeam authenticates a stream from the header or from ?token=, and
// returns the team of the request. It writes the error when it fails.
func (a *API) streamTeam(w http.ResponseWriter, r *http.Request) (*models.Team, bool) {
	token := bearerToken(r)
	if token == "" {
		token = r.URL.Query().Get("token")
	}
	userID, err := a.authenticate(r.Context(), token)
	if err != nil {
		writeAuthErr(w, err)
		return nil, false
	}
	team, err := a.requestTeam(r, userID)
	if err != nil {
		writeTeamErr(w, err)
		return nil, false
	}
	return team, true
}

// serveTopic streams the events of a topic of the hub until the client
// goes away.
func (a *API) serveTopic(w http.ResponseWriter, r *http.Request, topic string) {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	_ = rc.Flush()

	sub, unsub := a.hub.Subscribe(topic)
	defer unsub()
	ka := time.NewTicker(15 * time.Second)
	defer ka.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-sub:
			if !ok {
				return
			}
			writeSSE(w, rc, "", ev.Event, ev.Data)
		case <-ka.C:
			if _, err := io.WriteString(w, ":keepalive\n\n"); err != nil {
				return
			}
			_ = rc.Flush()
		}
	}
}

// ── The guard of the bot ────────────────────────────────────────────────────

var (
	reProject         = regexp.MustCompile(`^/projects/([^/]+)(/.*)?$`)
	reProjectResource = regexp.MustCompile(`^/resources(?:/([^/]+))?$`)
	reBotMemFact      = regexp.MustCompile(`^/bot/memory/facts/[^/]+$`)
	reBotMemTopic = regexp.MustCompile(`^/bot/memory/topics/[^/]+$`)
	reBotWait     = regexp.MustCompile(`^/bot/waits/[^/]+$`)
	reBotChatOp   = regexp.MustCompile(`^/bot/chats/[^/]+/(open|close)$`)
	reMailReply   = regexp.MustCompile(`^/mail/[^/]+/reply$`)
	reTask        = regexp.MustCompile(`^/tasks/([^/]+)(/.*)?$`)
	reSchedule    = regexp.MustCompile(`^/schedules/([^/]+)(/.*)?$`)
	reWakeup      = regexp.MustCompile(`^/wakeups/[^/]+$`)
	reTaskWait    = regexp.MustCompile(`^/waits/[^/]+$`)
	reState       = regexp.MustCompile(`^/states/([^/]+)$`)
	reFileContent = regexp.MustCompile(`^/attachments/([^/]+)/content$`)
	errBotRefused = "the project bot cannot do this; ask a person in the channel"
)

// The CLI searches by identifier before it edits a task. The list query
// and teamTask restrict the results to the room of this turn.
func ownerRequestAllowed(r *http.Request, scope store.OwnerScope) bool {
	path := strings.TrimPrefix(r.URL.Path, "/api")
	if path == "/tasks" {
		return r.Method == http.MethodPost || r.Method == http.MethodGet && r.URL.Query().Get("search") != ""
	}
	if match := reTask.FindStringSubmatch(path); match != nil {
		// Only task routes that pass through teamTask can check the room.
		switch match[2] {
		case "", "/attachments", "/room", "/room/events", "/room/messages", "/room/resolve", "/room/steer", "/room/reply-worker", "/pull-requests", "/wakeups", "/waits", "/watch-pr":
			return true
		}
		return reWakeup.MatchString(match[2]) || reTaskWait.MatchString(match[2])
	}
	if path == "/mail" && (r.Method == http.MethodGet || r.Method == http.MethodPost) {
		return true
	}
	if r.Method == http.MethodPost && reMailReply.MatchString(path) {
		return true
	}
	if r.Method != http.MethodGet {
		return false
	}
	switch path {
	case "/auth/me", "/teams", "/users", "/labels", "/projects", "/bots", "/projects/" + scope.ProjectID + "/states":
		return true
	}
	return reFileContent.MatchString(path)
}

// botGuard keeps a turn of a bot to its project. It runs after the
// authentication, for every request that carries a turn token of a bot:
//
//   - reads of the team pass, and the tasks that it lists are the tasks of
//     its project;
//   - it creates and changes tasks of its project, writes in their rooms and
//     creates labels;
//   - a change of the settings of its project becomes a proposal (202);
//   - everything else is 403, and a resource of another project is 404.
// decodeStrictJSON decodes a JSON object into a pointer to struct dst while
// enforcing exact (case-sensitive) field names, rejecting unknown fields, and
// rejecting duplicate or case-colliding keys.
func decodeStrictJSON(body []byte, dst any) error {
	rt := reflect.TypeOf(dst)
	if rt == nil || rt.Kind() != reflect.Ptr || rt.Elem().Kind() != reflect.Struct {
		return errors.New("destination must be a struct pointer")
	}
	allowed := map[string]struct{}{}
	st := rt.Elem()
	for i := 0; i < st.NumField(); i++ {
		tag := st.Field(i).Tag.Get("json")
		if tag == "" || tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if name != "" {
			allowed[name] = struct{}{}
		}
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return errors.New("expected JSON object")
	}
	seenLower := map[string]struct{}{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := kt.(string)
		if !ok {
			return errors.New("expected object key")
		}
		if _, ok := allowed[key]; !ok {
			return fmt.Errorf("unknown or invalid field %q", key)
		}
		low := strings.ToLower(key)
		if _, dup := seenLower[low]; dup {
			return fmt.Errorf("duplicate or ambiguous field %q", key)
		}
		seenLower[low] = struct{}{}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return err
		}
	}
	if _, err := dec.Token(); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return errors.New("unexpected trailing JSON data")
	}
	strict := json.NewDecoder(bytes.NewReader(body))
	strict.DisallowUnknownFields()
	return strict.Decode(dst)
}

func decodeStrictRequest(r *http.Request, dst any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return err
	}
	return decodeStrictJSON(body, dst)
}

func (a *API) botGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bt, err := a.store.BotTurnOf(r.Context(), r.Header.Get("X-Cotask-Turn-Token"))
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if bt == nil {
			scope, err := a.store.OwnerTurn(r.Context(), r.Header.Get("X-Cotask-Turn-Token"))
			if errors.Is(err, store.ErrForbidden) {
				writeErr(w, http.StatusUnauthorized, "the owner turn has ended")
				return
			}
			if err != nil {
				writeStoreErr(w, err)
				return
			}
			if scope != nil {
				if project := reProject.FindStringSubmatch(strings.TrimPrefix(r.URL.Path, "/api")); project != nil && project[1] != scope.ProjectID {
					writeErr(w, http.StatusNotFound, "not found")
					return
				}
				if !ownerRequestAllowed(r, *scope) {
					writeErr(w, http.StatusForbidden, "the owner can only act on its task")
					return
				}
				r = r.WithContext(context.WithValue(r.Context(), ownerTaskKey, *scope))
			}
			next.ServeHTTP(w, r)
			return
		}
		if !bt.Active {
			writeErr(w, http.StatusUnauthorized, "the turn of the bot has ended")
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), isBotTurnKey, true))
		path := strings.TrimPrefix(r.URL.Path, "/api")
		ctx := r.Context()

		if r.Method == http.MethodGet {
			switch {
			case path == "/auth/me", path == "/teams", path == "/users", path == "/projects",
				path == "/states", path == "/labels", path == "/skills", path == "/agents",
				path == "/bots", path == "/mail",
				strings.HasPrefix(path, "/skills/"), strings.HasPrefix(path, "/workflows"):
			case path == "/tasks":
				// The tasks of the project only.
				q := r.URL.Query()
				q.Del("noProject")
				q.Set("projectId", bt.ProjectID)
				r.URL.RawQuery = q.Encode()
			case reProject.MatchString(path):
				if !a.botOwnsProject(r, bt, reProject.FindStringSubmatch(path)[1]) {
					writeErr(w, http.StatusNotFound, "not found")
					return
				}
			case reTask.MatchString(path):
				if !a.botOwnsTask(r, bt, reTask.FindStringSubmatch(path)[1]) {
					writeErr(w, http.StatusNotFound, "not found")
					return
				}
			case path == "/schedules":
				// The schedules of the project only.
				q := r.URL.Query()
				q.Set("projectId", bt.ProjectID)
				r.URL.RawQuery = q.Encode()
			case reFileContent.MatchString(path):
				// A file of the channel, or of a task, of its project.
				pid, err := a.store.AttachmentProject(ctx, reFileContent.FindStringSubmatch(path)[1])
				if err != nil || pid != bt.ProjectID {
					writeErr(w, http.StatusNotFound, "not found")
					return
				}
			case path == "/schedules/preview":
			case reSchedule.MatchString(path):
				if !a.botOwnsSchedule(r, bt, reSchedule.FindStringSubmatch(path)[1]) {
					writeErr(w, http.StatusNotFound, "not found")
					return
				}
			default:
				writeErr(w, http.StatusForbidden, errBotRefused)
				return
			}
			next.ServeHTTP(w, r)
			return
		}

		// Proactive look-around scans (role == "bot_scan") are strictly read-only
		// and may only record suggestions on their own project (GETs were handled above).
		if bt.Role == engine.BotScanRole {
			if r.Method == http.MethodPost && path == "/projects/"+bt.ProjectID+"/bot/suggestions" {
				next.ServeHTTP(w, r)
				return
			}
			writeErr(w, http.StatusForbidden, "look-around scan is read-only and cannot mutate project state")
			return
		}

		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid request body")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(body, &fields)

		action := ""
		switch {
		case r.Method == http.MethodPost && path == "/projects/"+bt.ProjectID+"/channel/routes":
			next.ServeHTTP(w, r)
			return
		case r.Method == http.MethodPost && (path == "/mail" || reMailReply.MatchString(path)):
			next.ServeHTTP(w, r)
			return
		case r.Method == http.MethodPost && path == "/projects/"+bt.ProjectID+"/bot/suggestions":
			next.ServeHTTP(w, r)
			return
		case r.Method == http.MethodPatch && path == "/projects/"+bt.ProjectID+"/bot/look-around":
			requesterIsAdmin, _ := a.store.CanUserManageTeam(ctx, bt.TeamID, bt.RequesterID)
			if !requesterIsAdmin {
				seq, err := a.store.AppendChannelEvent(ctx, bt.ProjectID, engine.Event{Type: engine.ChannelProposal, Payload: map[string]any{
					"method": r.Method, "path": path, "body": json.RawMessage(nonEmptyJSON(body)),
					"summary": "update project look-around scan settings", "status": "pending", "requesterId": bt.RequesterID,
				}})
				if err != nil {
					writeErr(w, http.StatusInternalServerError, err.Error())
					return
				}
				a.hub.Publish(channelTopic(bt.ProjectID), "changed", map[string]string{"projectId": bt.ProjectID})
				writeJSON(w, http.StatusAccepted, map[string]any{
					"status": "proposed", "proposal": seq,
					"message": "The change is a proposal in the channel of the project. A person applies it.",
				})
				return
			}
			next.ServeHTTP(w, r)
			return
		case r.Method == http.MethodPatch && reProject.MatchString(path) && reProject.FindStringSubmatch(path)[2] == "/bot/charter":
			if !a.botOwnsProject(r, bt, reProject.FindStringSubmatch(path)[1]) {
				writeErr(w, http.StatusNotFound, "not found")
				return
			}
			// Decode once into the exact typed patch struct used by the handler.
			var charterReq updateBotCharterRequest
			if err := decodeStrictJSON(body, &charterReq); err != nil {
				writeErr(w, http.StatusBadRequest, "invalid request body: "+err.Error())
				return
			}
			// Guardrail/trust edits (neverRules, trustedGithubLogins) ALWAYS require
			// explicit admin proposal approval when submitted by a bot; non-protected
			// charter fields require an authorized team manager requester.
			touchesNever := charterReq.NeverRules != nil
			touchesTrusted := charterReq.TrustedGitHubLogins != nil
			requesterIsAdmin, _ := a.store.CanUserManageTeam(ctx, bt.TeamID, bt.RequesterID)
			if touchesNever || touchesTrusted || !requesterIsAdmin {
				summary := "update the project bot charter"
				if touchesNever {
					summary = "update the project bot charter (including Never guardrails)"
				} else if touchesTrusted {
					summary = "update the project bot charter (trusted GitHub logins)"
				}
				seq, err := a.store.AppendChannelEvent(ctx, bt.ProjectID, engine.Event{Type: engine.ChannelProposal, Payload: map[string]any{
					"method": r.Method, "path": path, "body": json.RawMessage(nonEmptyJSON(body)),
					"summary": summary, "status": "pending", "requesterId": bt.RequesterID,
				}})
				if err != nil {
					writeErr(w, http.StatusInternalServerError, err.Error())
					return
				}
				a.hub.Publish(channelTopic(bt.ProjectID), "changed", map[string]string{"projectId": bt.ProjectID})
				writeJSON(w, http.StatusAccepted, map[string]any{
					"status": "proposed", "proposal": seq,
					"message": "The change is a proposal in the channel of the project. A person applies it.",
				})
				return
			}
			action = "charter"
		case r.Method == http.MethodPost && reProject.MatchString(path) && reProject.FindStringSubmatch(path)[2] == "/bot/memory/facts":
			if !a.botOwnsProject(r, bt, reProject.FindStringSubmatch(path)[1]) {
				writeErr(w, http.StatusNotFound, "not found")
				return
			}
			action = "memory_add"
		case r.Method == http.MethodDelete && reProject.MatchString(path) && reBotMemFact.MatchString(reProject.FindStringSubmatch(path)[2]):
			if !a.botOwnsProject(r, bt, reProject.FindStringSubmatch(path)[1]) {
				writeErr(w, http.StatusNotFound, "not found")
				return
			}
			action = "memory_forget"
		case (r.Method == http.MethodPut || r.Method == http.MethodDelete) && reProject.MatchString(path) && reBotMemTopic.MatchString(reProject.FindStringSubmatch(path)[2]):
			if !a.botOwnsProject(r, bt, reProject.FindStringSubmatch(path)[1]) {
				writeErr(w, http.StatusNotFound, "not found")
				return
			}
			action = "memory_topic"
		case r.Method == http.MethodPatch && reProject.MatchString(path) && reProject.FindStringSubmatch(path)[2] == "/bot/settings":
			if !a.botOwnsProject(r, bt, reProject.FindStringSubmatch(path)[1]) {
				writeErr(w, http.StatusNotFound, "not found")
				return
			}
			// Decode once into the exact typed patch struct used by the handler.
			var settingsReq updateBotSettingsRequest
			if err := decodeStrictJSON(body, &settingsReq); err != nil {
				writeErr(w, http.StatusBadRequest, "invalid request body: "+err.Error())
				return
			}
			// Repository access mode (codeWorkMode) ALWAYS requires explicit admin
			// proposal approval when requested by a bot; other operating settings
			// require an authorized team manager requester.
			touchesCodeMode := settingsReq.CodeWorkMode != nil
			requesterIsAdmin, _ := a.store.CanUserManageTeam(ctx, bt.TeamID, bt.RequesterID)
			if touchesCodeMode || !requesterIsAdmin {
				summary := "update project bot operating mode settings"
				if touchesCodeMode {
					summary = "update project bot code work mode (repository access)"
				}
				seq, err := a.store.AppendChannelEvent(ctx, bt.ProjectID, engine.Event{Type: engine.ChannelProposal, Payload: map[string]any{
					"method": r.Method, "path": path, "body": json.RawMessage(nonEmptyJSON(body)),
					"summary": summary, "status": "pending", "requesterId": bt.RequesterID,
				}})
				if err != nil {
					writeErr(w, http.StatusInternalServerError, err.Error())
					return
				}
				a.hub.Publish(channelTopic(bt.ProjectID), "changed", map[string]string{"projectId": bt.ProjectID})
				writeJSON(w, http.StatusAccepted, map[string]any{
					"status": "proposed", "proposal": seq,
					"message": "The change is a proposal in the channel of the project. A person applies it.",
				})
				return
			}
			action = "settings"
		case r.Method == http.MethodPost && reProject.MatchString(path) &&
			(reProject.FindStringSubmatch(path)[2] == "/bot/chats" ||
				reProject.FindStringSubmatch(path)[2] == "/bot/new-chat" ||
				reProject.FindStringSubmatch(path)[2] == "/bot/work/forget" ||
				reProject.FindStringSubmatch(path)[2] == "/bot/muted-threads" ||
				reBotChatOp.MatchString(reProject.FindStringSubmatch(path)[2])):
			if !a.botOwnsProject(r, bt, reProject.FindStringSubmatch(path)[1]) {
				writeErr(w, http.StatusNotFound, "not found")
				return
			}
			action = "bot_chat"
		case r.Method == http.MethodPost && reTask.MatchString(path) &&
			(reTask.FindStringSubmatch(path)[2] == "/room/steer" || reTask.FindStringSubmatch(path)[2] == "/room/reply-worker"):
			if !a.botOwnsTask(r, bt, reTask.FindStringSubmatch(path)[1]) {
				writeErr(w, http.StatusNotFound, "not found")
				return
			}
			action = "steer"
		case r.Method == http.MethodPost && reProject.MatchString(path) && reProject.FindStringSubmatch(path)[2] == "/bot/waits",
			r.Method == http.MethodDelete && reProject.MatchString(path) && reBotWait.MatchString(reProject.FindStringSubmatch(path)[2]):
			if !a.botOwnsProject(r, bt, reProject.FindStringSubmatch(path)[1]) {
				writeErr(w, http.StatusNotFound, "not found")
				return
			}
			action = "wait"
			if r.Method == http.MethodDelete {
				action = "cancel_wait"
			}
		case r.Method == http.MethodPost && path == "/tasks":
			var pid string
			_ = json.Unmarshal(fields["projectId"], &pid)
			if pid != bt.ProjectID {
				var parent string
				_ = json.Unmarshal(fields["parentId"], &parent)
				if parent == "" || !a.botOwnsTask(r, bt, parent) {
					writeErr(w, http.StatusForbidden, "the project bot creates tasks only in its project")
					return
				}
			}
			action = "create"
		case r.Method == http.MethodPatch && reTask.MatchString(path) && reTask.FindStringSubmatch(path)[2] == "":
			if !a.botOwnsTask(r, bt, reTask.FindStringSubmatch(path)[1]) {
				writeErr(w, http.StatusNotFound, "not found")
				return
			}
			if _, ok := fields["projectId"]; ok {
				writeErr(w, http.StatusForbidden, "the project bot does not move a task to another project")
				return
			}
			action = "update"
		case r.Method == http.MethodPost && reTask.MatchString(path) && reTask.FindStringSubmatch(path)[2] == "/room/messages":
			if !a.botOwnsTask(r, bt, reTask.FindStringSubmatch(path)[1]) {
				writeErr(w, http.StatusNotFound, "not found")
				return
			}
			action = "say"
		case r.Method == http.MethodPost && path == "/labels":
			action = "label"
		case r.Method == http.MethodPost && reTask.MatchString(path) && reTask.FindStringSubmatch(path)[2] == "/wakeups",
			r.Method == http.MethodDelete && reTask.MatchString(path) && reWakeup.MatchString(reTask.FindStringSubmatch(path)[2]):
			// A wakeup brings the owner of a task back to it at a time.
			if !a.botOwnsTask(r, bt, reTask.FindStringSubmatch(path)[1]) {
				writeErr(w, http.StatusNotFound, "not found")
				return
			}
			action = "wakeup"
			if r.Method == http.MethodDelete {
				action = "cancel_wakeup"
			}
		case r.Method == http.MethodPost && reTask.MatchString(path) && reTask.FindStringSubmatch(path)[2] == "/watch-pr",
			r.Method == http.MethodDelete && reTask.MatchString(path) && reTaskWait.MatchString(reTask.FindStringSubmatch(path)[2]):
			if !a.botOwnsTask(r, bt, reTask.FindStringSubmatch(path)[1]) {
				writeErr(w, http.StatusNotFound, "not found")
				return
			}
			action = "watch_pr"
			if r.Method == http.MethodDelete {
				action = "cancel_wait"
			}
		case r.Method == http.MethodPost && reSchedule.MatchString(path) && reSchedule.FindStringSubmatch(path)[2] == "/run":
			// A run now, of a schedule of the project. The server checks
			// that the person of the machine may run it.
			if !a.botOwnsSchedule(r, bt, reSchedule.FindStringSubmatch(path)[1]) {
				writeErr(w, http.StatusNotFound, "not found")
				return
			}
			action = "run_schedule"
		default:
			if summary, ok := a.botProposal(r, bt, path, fields); ok {
				if summary == "" {
					writeErr(w, http.StatusNotFound, "not found")
					return
				}
				seq, err := a.store.AppendChannelEvent(ctx, bt.ProjectID, engine.Event{Type: engine.ChannelProposal, Payload: map[string]any{
					"method": r.Method, "path": path, "body": json.RawMessage(nonEmptyJSON(body)),
					"summary": summary, "status": "pending", "requesterId": bt.RequesterID,
				}})
				if err != nil {
					writeErr(w, http.StatusInternalServerError, err.Error())
					return
				}
				a.hub.Publish(channelTopic(bt.ProjectID), "changed", map[string]string{"projectId": bt.ProjectID})
				writeJSON(w, http.StatusAccepted, map[string]any{
					"status": "proposed", "proposal": seq,
					"message": "The change is a proposal in the channel of the project. A person applies it.",
				})
				return
			}
			writeErr(w, http.StatusForbidden, errBotRefused)
			return
		}

		rec := &captureWriter{header: w.Header()}
		next.ServeHTTP(rec, r)
		w.WriteHeader(rec.statusOr200())
		_, _ = w.Write(rec.body.Bytes())
		if rec.statusOr200() < 300 {
			a.recordBotAction(r, bt, action, path, fields, rec.body.Bytes())
		}
	})
}

// botOwnsProject tells if a project id or key names the project of the bot.
func (a *API) botOwnsProject(r *http.Request, bt *store.BotTurn, ref string) bool {
	if ref == bt.ProjectID {
		return true
	}
	p, err := a.store.GetProjectByKey(r.Context(), bt.TeamID, ref)
	return err == nil && p.ID == bt.ProjectID
}

// botOwnsSchedule tells if a schedule id names a schedule of the project of
// the bot.
func (a *API) botOwnsSchedule(r *http.Request, bt *store.BotTurn, id string) bool {
	sc, err := a.store.GetSchedule(r.Context(), bt.TeamID, id)
	return err == nil && sc.ProjectID == bt.ProjectID
}

// botOwnsTask tells if a task id or identifier names a task of the project
// of the bot.
func (a *API) botOwnsTask(r *http.Request, bt *store.BotTurn, ref string) bool {
	t, err := a.store.TeamTask(r.Context(), bt.TeamID, ref)
	return err == nil && t.ProjectID != nil && *t.ProjectID == bt.ProjectID
}

// botProposal tells if a request of the bot is a change of the settings of
// its project, and gives a summary of it. ok is false for a request that is
// no such change; an empty summary means another project.
func (a *API) botProposal(r *http.Request, bt *store.BotTurn, path string, fields map[string]json.RawMessage) (summary string, ok bool) {
	ctx := r.Context()
	str := func(key string) string {
		var s string
		_ = json.Unmarshal(fields[key], &s)
		return s
	}
	if r.Method == http.MethodPatch && reState.MatchString(path) {
		id := reState.FindStringSubmatch(path)[1]
		pid, err := a.store.StateProject(ctx, id)
		if err != nil || pid != bt.ProjectID {
			return "", true
		}
		st, err := a.store.GetState(ctx, id)
		if err != nil {
			return "", true
		}
		var parts []string
		for _, k := range []string{"name", "handler", "agentId", "skillId", "nextStateId", "backStateId", "category"} {
			if _, has := fields[k]; has {
				v := str(k)
				switch k {
				case "agentId":
					if ag, err := a.store.GetAgent(ctx, bt.TeamID, v); err == nil {
						v = ag.Name
					}
				case "nextStateId", "backStateId":
					if s, err := a.store.GetState(ctx, v); err == nil {
						v = s.Name
					}
				case "skillId":
					if sk, err := a.store.GetSkill(ctx, bt.TeamID, v); err == nil {
						v = sk.Name
					}
				}
				if v == "" {
					v = "(none)"
				}
				parts = append(parts, strings.TrimSuffix(k, "Id")+" "+v)
			}
		}
		return fmt.Sprintf("change the state %s: %s", st.Name, strings.Join(parts, ", ")), true
	}
	// A new schedule, or a change of one: recurring work is a setting of
	// the project, which a person approves.
	if r.Method == http.MethodPost && path == "/schedules" {
		if str("projectId") != bt.ProjectID {
			return "", true
		}
		return "create the schedule " + scheduleSummary(str("name"), fields), true
	}
	if r.Method == http.MethodPatch && reSchedule.MatchString(path) && reSchedule.FindStringSubmatch(path)[2] == "" {
		sc, err := a.store.GetSchedule(ctx, bt.TeamID, reSchedule.FindStringSubmatch(path)[1])
		if err != nil || sc.ProjectID != bt.ProjectID {
			return "", true
		}
		if st := str("status"); len(fields) == 1 && st != "" {
			verb := map[string]string{"paused": "pause", "active": "resume"}[st]
			if verb == "" {
				verb = "set to " + st
			}
			return verb + " the schedule " + sc.Name, true
		}
		var keys []string
		for k := range fields {
			keys = append(keys, k)
		}
		return fmt.Sprintf("change the schedule %s: %s", sc.Name, scheduleSummary("", fields)+strings.Join(sortedStrings(keys), ", ")), true
	}
	m := reProject.FindStringSubmatch(path)
	if m == nil || r.Method == http.MethodGet {
		return "", false
	}
	sub := m[2]
	if rm := reProjectResource.FindStringSubmatch(sub); rm != nil {
		if !a.botOwnsProject(r, bt, m[1]) {
			return "", true
		}
		resID := rm[1]
		switch {
		case r.Method == http.MethodPost && resID == "":
			if str("kind") != models.ResourceKindGitRepo {
				return "", false
			}
			return fmt.Sprintf("add git repository resource %q (%s)", str("name"), str("repoUrl")), true
		case (r.Method == http.MethodPatch || r.Method == http.MethodDelete) && resID != "":
			res, err := a.store.GetProjectResource(ctx, bt.ProjectID, resID)
			if err != nil {
				return "", true
			}
			if res.Kind != models.ResourceKindGitRepo {
				return "", false
			}
			if r.Method == http.MethodPatch {
				if k := str("kind"); k != "" && k != models.ResourceKindGitRepo {
					return "", false
				}
				return fmt.Sprintf("update git repository resource %q", res.Name), true
			}
			return fmt.Sprintf("remove git repository resource %q", res.Name), true
		default:
			return "", false
		}
	}
	if r.Method == http.MethodDelete {
		return "", false
	}
	switch {
	case r.Method == http.MethodPatch && sub == "":
		// Only the owner, PR merge policy, and shared Git repo settings: the name,
		// status and bot of the project stay with the people.
		for k := range fields {
			if k != "ownerAgentId" && k != "ownerMayMerge" && k != "prMergePolicy" && k != "repoUrl" && k != "repoBranch" {
				return "", false
			}
		}
	case r.Method == http.MethodPost && (sub == "/states" || sub == "/table/install"):
	default:
		return "", false
	}
	if !a.botOwnsProject(r, bt, m[1]) {
		return "", true
	}
	switch sub {
	case "":
		var parts []string
		if _, has := fields["ownerAgentId"]; has {
			v := str("ownerAgentId")
			if ag, err := a.store.GetAgent(ctx, bt.TeamID, v); err == nil {
				v = ag.Name
			}
			if v == "" {
				v = "(none)"
			}
			parts = append(parts, "owner "+v)
		}
		if raw, has := fields["ownerMayMerge"]; has {
			parts = append(parts, "the owner may approve a merge: "+string(raw))
		}
		if _, has := fields["prMergePolicy"]; has {
			parts = append(parts, "PR merge policy "+str("prMergePolicy"))
		}
		if _, has := fields["repoUrl"]; has {
			v := str("repoUrl")
			if v == "" {
				v = "(none)"
			}
			parts = append(parts, "repository "+v)
		}
		if _, has := fields["repoBranch"]; has {
			parts = append(parts, "base branch "+str("repoBranch"))
		}
		return "change the project settings: " + strings.Join(parts, ", "), true
	case "/states":
		return "add the state " + str("name"), true
	default:
		return "install the standard state table", true
	}
}

// scheduleSummary describes a schedule of a request: its name, its mode and
// its triggers.
func scheduleSummary(name string, fields map[string]json.RawMessage) string {
	var b strings.Builder
	if name != "" {
		fmt.Fprintf(&b, "%q", name)
	}
	var mode string
	_ = json.Unmarshal(fields["mode"], &mode)
	if mode == models.ScheduleRunOnly {
		b.WriteString(" that wakes the bot")
	} else if name != "" {
		b.WriteString(" that creates a task")
	}
	var triggers []triggerRequest
	if json.Unmarshal(fields["triggers"], &triggers) == nil && len(triggers) > 0 {
		var when []string
		for _, t := range triggers {
			z := t.Timezone
			if z == "" {
				z = "UTC"
			}
			when = append(when, fmt.Sprintf("%s (%s)", t.Cron, z))
		}
		fmt.Fprintf(&b, ", at %s", strings.Join(when, "; "))
	}
	if name == "" && b.Len() > 0 {
		b.WriteString("; ")
	}
	return strings.TrimPrefix(b.String(), ", ")
}

// recordBotAction writes what the bot did in the channel, and marks a task
// that it created.
func (a *API) recordBotAction(r *http.Request, bt *store.BotTurn, action, path string, fields map[string]json.RawMessage, resp []byte) {
	ctx := r.Context()
	var t struct{ ID, Identifier, Title, State string }
	_ = json.Unmarshal(resp, &t)
	text, quote, identifier := "", "", t.Identifier
	switch action {
	case "create":
		var seq int64
		if json.Unmarshal(fields["sourceSeq"], &seq) == nil && seq != 0 {
			a.hub.Publish(channelTopic(bt.ProjectID), "changed", map[string]string{"projectId": bt.ProjectID})
			return
		}
		if t.ID != "" {
			if err := a.store.MarkTaskViaBot(ctx, t.ID); err != nil {
				slog.Warn("bot task", "task", t.ID, "err", err)
			}
		}
		text = fmt.Sprintf("created %s: %s (%s)", t.Identifier, t.Title, t.State)
	case "update":
		var keys []string
		for k := range fields {
			keys = append(keys, strings.TrimSuffix(k, "Id"))
		}
		text = fmt.Sprintf("changed %s: %s", t.Identifier, strings.Join(sortedStrings(keys), ", "))
		if _, moved := fields["stateId"]; moved {
			text = fmt.Sprintf("moved %s to %s", t.Identifier, t.State)
		}
	case "say":
		ref := reTask.FindStringSubmatch(path)[1]
		if task, err := a.store.TeamTask(ctx, bt.TeamID, ref); err == nil {
			ref = task.Identifier
		}
		var msg string
		_ = json.Unmarshal(fields["text"], &msg)
		// The words go apart from the sentence, so that the channel shows
		// them under it, as the comment of a move on the issue page.
		text = "commented on " + ref
		quote = strings.TrimSpace(msg)
		identifier = ref
	case "label":
		var name string
		_ = json.Unmarshal(fields["name"], &name)
		text = "created the label " + name
	case "wakeup", "cancel_wakeup":
		ref := reTask.FindStringSubmatch(path)[1]
		if task, err := a.store.TeamTask(ctx, bt.TeamID, ref); err == nil {
			ref = task.Identifier
		}
		var wk models.Wakeup
		_ = json.Unmarshal(resp, &wk)
		if action == "cancel_wakeup" {
			text = "canceled a wakeup of " + ref
			break
		}
		when := wk.Cron + " (" + wk.Timezone + ")"
		if wk.Cron == "" && wk.NextRunAt != nil {
			when = wk.NextRunAt.UTC().Format("2006-01-02 15:04") + " UTC"
		}
		text = fmt.Sprintf("set a wakeup of %s at %s: %s", ref, when, firstLine(wk.Instruction))
	case "run_schedule":
		name := reSchedule.FindStringSubmatch(path)[1]
		if sc, err := a.store.GetSchedule(ctx, bt.TeamID, name); err == nil {
			name = sc.Name
		}
		var run models.ScheduleRun
		_ = json.Unmarshal(resp, &run)
		text = fmt.Sprintf("ran the schedule %s now (%s)", name, run.Status)
		if run.TaskIdentifier != "" {
			text = fmt.Sprintf("ran the schedule %s now: %s", name, run.TaskIdentifier)
		}
	case "charter":
		text = "updated the project bot charter"
	case "memory_add":
		var f models.BotMemoryFact
		_ = json.Unmarshal(resp, &f)
		text = "remembered a project fact"
		quote = f.Content
	case "memory_forget":
		text = "forgot a project fact"
	case "memory_topic":
		slug := strings.TrimPrefix(reProject.FindStringSubmatch(path)[2], "/bot/memory/topics/")
		if r.Method == http.MethodDelete {
			text = "removed memory topic " + slug
		} else {
			text = "updated memory topic " + slug
		}
	}
	payload := map[string]any{"text": text, "action": action}
	if identifier != "" {
		payload["identifier"] = identifier
	}
	if quote != "" {
		payload["quote"] = quote
	}
	// The person who asked for the turn: the action is done for that person.
	if bt.RequesterID != "" {
		payload["userId"] = bt.RequesterID
	}
	if _, err := a.store.AppendChannelEvent(ctx, bt.ProjectID, engine.Event{Type: engine.ChannelAction, Payload: payload}); err != nil {
		slog.Warn("bot action", "project", bt.ProjectID, "err", err)
		return
	}
	a.hub.Publish(channelTopic(bt.ProjectID), "changed", map[string]string{"projectId": bt.ProjectID})
}

// botMoveRefused refuses a move of the bot out of a state that the owner
// handles. The owner accepts the work there, or a person does; Backlog is the
// exception, where the bot starts the work.
func (a *API) botMoveRefused(r *http.Request, before *models.Task, fields map[string]any) string {
	_, moves := fields["state_id"]
	_, status := fields["status"]
	if (!moves && !status) || before.ProjectID == nil || before.StateID == nil {
		return ""
	}
	st, err := a.store.GetState(r.Context(), *before.StateID)
	if err != nil || st.Handler != workflow.HandlerOwner || st.Category == models.StatusBacklog {
		return ""
	}
	return "the owner of the task or a person moves a task out of " + st.Name + "; tell the owner in the room"
}

// captureWriter keeps a response so that a handler can look at it.
type captureWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (c *captureWriter) Header() http.Header         { return c.header }
func (c *captureWriter) WriteHeader(status int)      { c.status = status }
func (c *captureWriter) Write(b []byte) (int, error) { return c.body.Write(b) }
func (c *captureWriter) statusOr200() int {
	if c.status == 0 {
		return http.StatusOK
	}
	return c.status
}

func errorText(body []byte) string {
	var e struct{ Error string }
	if json.Unmarshal(body, &e) == nil && e.Error != "" {
		return e.Error
	}
	return strings.TrimSpace(string(body))
}

func nonEmptyJSON(b []byte) []byte {
	if len(bytes.TrimSpace(b)) == 0 {
		return []byte("{}")
	}
	return b
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if r := []rune(s); len(r) > 160 {
		s = string(r[:160]) + "…"
	}
	return s
}

func sortedStrings(s []string) []string {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
	return s
}

func (a *API) handleChannelRoute(w http.ResponseWriter, r *http.Request) {
	var req store.ChannelRoute
	if err := decode(r, &req); err != nil || req.SourceSeq <= 0 {
		writeErr(w, 400, "invalid route")
		return
	}
	author := ""
	switch a.actor(r).By {
	case engine.BotRole:
		if req.Target != "" {
			writeStoreErr(w, store.ErrForbidden)
			return
		}
	case "user":
		author = userIDFrom(r.Context())
		if author == "" || req.Target == "" || len(req.Candidates) > 0 {
			writeStoreErr(w, store.ErrForbidden)
			return
		}
	default:
		writeStoreErr(w, store.ErrForbidden)
		return
	}
	project := chi.URLParam(r, "id")
	result, err := a.store.RouteChannel(r.Context(), teamIDFrom(r.Context()), project, author, req)
	if err != nil {
		writeTaskErr(w, err)
		return
	}
	a.reconcile(r, result.TaskID)
	a.hub.Publish(channelTopic(project), "changed", map[string]string{"projectId": project})
	writeJSON(w, 200, result)
}

// validClientID accepts the id that a client gives a message to send it once
// (ADR 0017): empty, or up to 64 letters, digits, dashes and underscores.
func validClientID(id string) bool {
	if len(id) > 64 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
