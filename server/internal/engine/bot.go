package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gump/cotask/server/internal/workflow"
)

// The bot of a project is an agent that manages the project: it talks with
// the people of the team in the channel of the project, creates and moves
// tasks, and proposes changes of the settings. It does not do the work of a
// task. The engine keeps one session of the bot for each project; events of
// the channel wake it for one turn.

// BotRole is the role of an interactive turn of the project bot.
const BotRole = "bot"

// BotScanRole is the strictly read-only role of a proactive look-around scan.
const BotScanRole = "bot_scan"

const HeartbeatExpired = "the machine heartbeat expired"

// botSkill is the slug of the skill with the notes of the team for the bot.
const botSkill = "bot"

// Limits of the bot of one project. They are backstops, not tuning knobs.
const (
	botMaxAttempts = 2  // runs of one turn that ends without a reply
	botHourTurns   = 12 // turns in one hour
	botDayTurns    = 50 // turns in one day (UTC)
	// botMaxStreak is how many turns in a row the bot takes without a
	// person. The bot then pauses until a person writes in the channel.
	botMaxStreak = 5
	// botOpenTasks bounds the tasks that a prompt lists.
	botOpenTasks = 40
)

// Bot verdicts. A turn ends with one of them.
const (
	BotHandled  = "handled"  // the bot did what the event needed
	BotWaiting  = "waiting"  // the bot asked a person a question
	BotEscalate = "escalate" // a person must decide or act
	BotQuiet    = "quiet"    // nothing to do; no message for the people
)

// Channel event types.
const (
	ChannelMessage  = "message"      // a person or the bot wrote
	ChannelNotice   = "notice"       // an event of the project that wakes the bot
	ChannelSchedule = "schedule"     // a schedule woke the bot
	ChannelAction   = "action"       // something that the bot did
	ChannelQuiet    = "quiet"        // a turn that needed nothing
	ChannelTurn     = "turn_started" // a turn of the bot started
	ChannelProposal           = "proposal"            // a change that the bot proposes
	ChannelStatus             = "bot_status"          // the bot paused, failed or was limited
	ChannelFreshSession       = "fresh_session"       // a person or bot reset the conversation session
	ChannelExternalEscalation = "external_escalation" // passive human-only escalation; never wakes the bot
)

// BotProject is what the bot reads of its project.
type BotProject struct {
	ID          string
	TeamID      string
	Key         string
	Name        string
	Description string
	Resources   []ProjectResourceSummary
	BotAgentID  string
	// BotSince is when the project got its bot. The bot does not read older
	// events of the channel.
	BotSince      time.Time
	OwnerAgentID  string
	OwnerMayMerge bool
}

// BotAsk is what the bot needs from a person.
type BotAsk struct {
	Status      string               `json:"status"` // waiting | escalate
	Text        string               `json:"text"`
	Options     []string             `json:"options,omitempty"`
	Recommended int                  `json:"recommended,omitempty"`
	Questions   []StructuredQuestion `json:"questions,omitempty"`
}

// BotState is the state of the bot of one project.
type BotState struct {
	AgentID     string `json:"agentId,omitempty"`
	SessionID   string `json:"sessionId,omitempty"`
	WorkDir     string `json:"workDir,omitempty"`
	SessionMode string `json:"sessionMode,omitempty"` // delegate | direct

	JobID    string `json:"jobId,omitempty"`
	Token    string `json:"token,omitempty"`
	Replied  bool   `json:"replied,omitempty"`
	Attempts int    `json:"attempts,omitempty"`

	// ReadSeq is the last event of the channel that a turn read; PrevSeq is
	// the value before the running turn, for a retry.
	ReadSeq int64 `json:"readSeq"`
	PrevSeq int64 `json:"prevSeq"`
	// After a bulk cancel or non-Draft heartbeat expiry, messages stay unread
	// for the next turn. Only a later event can start that turn.
	WakeAfter int64 `json:"wakeAfter,omitempty"`
	// Steered are the messages of people after ReadSeq that the running or
	// the last turn accepted while it ran. They are in its session, so the
	// next turn does not read them again.
	Steered []int64 `json:"steered,omitempty"`
	// NoticeSince is the time up to which the events of the tasks of the
	// project were turned into notices.
	NoticeSince time.Time `json:"noticeSince"`

	Hour      time.Time `json:"hour"`
	HourTurns int       `json:"hourTurns"`
	Day       string    `json:"day"`
	DayTurns  int       `json:"dayTurns"`
	// Streak counts the turns in a row that no person asked for.
	Streak int `json:"streak"`
	// Paused is why the bot waits for a person; a message of a person ends it.
	Paused string `json:"paused,omitempty"`
	// Limited is set while the bot waits for the end of its hour or day.
	Limited bool `json:"limited,omitempty"`
	// Failed is why the last turn failed; the next turn clears it.
	Failed string `json:"failed,omitempty"`

	// RetryIntake holds an interrupted Draft turn until the runtime returns.
	RetryIntake     bool    `json:"retryIntake,omitempty"`
	PreviousStopped bool    `json:"previousStopped,omitempty"`
	Ask             *BotAsk `json:"ask,omitempty"`

	// CharterVersion and MemoryVersion track the last durable charter and memory
	// versions injected into this session, so external edits surface as diffs.
	CharterVersion int64     `json:"charterVersion,omitempty"`
	MemoryVersion  int64     `json:"memoryVersion,omitempty"`
	MemorySyncedAt time.Time `json:"memorySyncedAt,omitempty"`
	// WorkFocus tracks optional continuation context cleared by work/forget.
	WorkFocus string `json:"workFocus,omitempty"`
	// ResultsTo carries the active turn's output destination policy ("none"
	// suppresses visible Home Channel messages for quiet scheduled runs).
	ResultsTo string `json:"resultsTo,omitempty"`
}

// BotSettingsData carries operating mode and model overrides for a project bot.
type BotSettingsData struct {
	CodeWorkMode         string // delegate | direct
	AskMode              string // structured | chat
	DefaultModel         string
	DefaultThinkingLevel string
}

// BotCharterData is the per-project charter read into a bot turn.
type BotCharterData struct {
	Purpose         string
	HowIWork        string
	NeverRules      string
	Version         int64
	OnboardingState string
}

// BotMemoryFactItem is a single dated fact injected into a bot prompt.
type BotMemoryFactItem struct {
	ID        string
	Content   string
	CreatedAt time.Time
}

// BotMemoryTopicItem names a durable topic note available to the bot.
type BotMemoryTopicItem struct {
	Slug  string
	Title string
}

// BotMemoryPromptData carries active facts, topic index, and external deltas.
type BotMemoryPromptData struct {
	Version        int64
	Facts          []BotMemoryFactItem
	Topics         []BotMemoryTopicItem
	AddedSince     []BotMemoryFactItem
	ForgottenSince []BotMemoryFactItem
}

// Working reports whether a turn of the bot runs.
func (s *BotState) Working() bool { return s != nil && s.JobID != "" }

// Status is what the bot does now, with the statuses of a room: working
// while a turn runs, error after a turn failed, needs_input while it waits
// for a person, else idle. A limit of the hour or day is idle: the bot
// continues without a person.
func (s *BotState) Status() string {
	switch {
	case s == nil:
		return StatusIdle
	case s.Working():
		return StatusWorking
	case s.Failed != "":
		return StatusError
	case s.Ask != nil || s.Paused != "":
		return StatusNeedsInput
	}
	return StatusIdle
}

// ChannelEvent is a stored event of the channel of a project.
type ChannelEvent struct {
	HandedOff bool // The receipt already belongs to an issue room.
	Seq       int64
	Type      string
	Payload   map[string]any
	At        time.Time
	// Author is the name of the person who made the event.
	Author string
}

// BotTask is a task of the project, as the bot sees it in its prompt.
type BotTask struct {
	Identifier string
	Title      string
	State      string
	Priority   int
	Assignee   string
	RoomStatus string
}

// BotJobSpec describes a turn of the bot to queue.
type BotJobSpec struct {
	ProjectID      string
	ChatID         string
	Role           string // defaults to BotRole when empty
	AgentID        string
	RequesterID    string
	Prompt         string
	PriorSessionID string
	WorkDir        string
	ReadOnly       bool
	ScanMode       string // "direct" | "delegate"
	Model          string
	ThinkingLevel  string
	Token          string
	Env            map[string]string
}

// BotTx is the port of the bot. An implementation runs every call of one
// operation in the same transaction.
type BotTx interface {
	HasChannelMessage(ctx context.Context, projectID, userID, clientID string) (bool, error)
	HasChannelMessageForChat(ctx context.Context, projectID, chatID, userID, clientID string) (bool, error)
	BotProject(ctx context.Context, projectID string) (*BotProject, error)
	// BotState returns the state of the bot of a project, or nil.
	BotState(ctx context.Context, projectID string) (*BotState, error)
	SaveBotState(ctx context.Context, projectID string, s *BotState) error
	BotStateForChat(ctx context.Context, projectID, chatID string) (*BotState, error)
	SaveBotStateForChat(ctx context.Context, projectID, chatID string, s *BotState) error
	BotChatMeta(ctx context.Context, projectID, chatID string) (title, status, resultsTo string, err error)
	SetBotChatClosed(ctx context.Context, projectID, chatID string) error
	OpenBotChatIDs(ctx context.Context, projectID string) ([]string, error)

	ChannelAfter(ctx context.Context, projectID string, seq int64) ([]ChannelEvent, error)
	ChannelAfterForChat(ctx context.Context, projectID, chatID string, seq int64) ([]ChannelEvent, error)
	AppendChannel(ctx context.Context, projectID string, ev Event) error
	AppendChannelForChat(ctx context.Context, projectID, chatID string, ev Event) error
	// BotNotices returns the events of the tasks of the project after a
	// time that the bot must know, as text, and the time of the last one.
	BotNotices(ctx context.Context, projectID string, since time.Time) (texts []string, until time.Time, err error)
	// OpenTasks returns the tasks of the project that are not done or
	// canceled, by priority, and how many there are.
	OpenTasks(ctx context.Context, projectID string, limit int) ([]BotTask, int, error)

	Table(ctx context.Context, projectID string) ([]workflow.Row, error)
	Agent(ctx context.Context, agentID string) (*Agent, error)
	// TeamSkill finds a skill of a team by slug, or ErrNotFound.
	TeamSkill(ctx context.Context, teamID, slug string) (*Skill, error)
	BotCharter(ctx context.Context, projectID string) (*BotCharterData, error)
	BotSettings(ctx context.Context, projectID string) (*BotSettingsData, error)
	ProjectRepoRoot(ctx context.Context, projectID, agentID string) (string, error)
	SetBotOnboardingState(ctx context.Context, projectID, state string) error
	BotMemoryPrompt(ctx context.Context, projectID string, since time.Time) (*BotMemoryPromptData, error)

	Job(ctx context.Context, jobID string) (*Job, error)
	JobByToken(ctx context.Context, token string) (*JobRef, error)
	EnqueueBot(ctx context.Context, spec BotJobSpec) (string, error)
	SweepOrphanBotScans(ctx context.Context, projectID string, now time.Time) (int64, error)
	ActiveBotScanJob(ctx context.Context, projectID string) (string, error)
	ExpireTurn(ctx context.Context, jobID string, now time.Time) (bool, error)
	BotPartialOutput(ctx context.Context, projectID, jobID string) (string, error)
	CancelJob(ctx context.Context, jobID string) error

	// BotProjectIDs lists the projects that have a bot.
	BotProjectIDs(ctx context.Context) ([]string, error)
}

// BotStore opens the transaction of one bot operation.
type BotStore interface {
	BotTx(ctx context.Context, fn func(BotTx) error) error
}

// ErrNoBot: the project has no bot.
var ErrNoBot = errors.New("the project has no bot")

func (e *Engine) botStore() (BotStore, error) {
	bs, ok := e.store.(BotStore)
	if !ok {
		return nil, errors.New("the store has no bot port")
	}
	return bs, nil
}

func (e *Engine) botChanged(projectID string, publishStatus bool) {
	if e.OnBotChange != nil {
		e.OnBotChange(projectID, publishStatus)
	}
}

// StopBot cancels only the turn shown to the caller. A final reply wins
// if it was committed before the stop.
func (e *Engine) StopBot(ctx context.Context, projectID, jobID string) error {
	return e.StopBotChat(ctx, projectID, "", jobID)
}

func (e *Engine) StopBotChat(ctx context.Context, projectID, chatID, jobID string) error {
	bs, err := e.botStore()
	if err != nil {
		return err
	}
	err = bs.BotTx(ctx, func(tx BotTx) error {
		st, err := tx.BotStateForChat(ctx, projectID, chatID)
		if err != nil || !st.Working() || st.JobID != jobID || st.Replied {
			return err
		}
		job, err := tx.Job(ctx, jobID)
		if err != nil || !job.Active() {
			return err
		}
		text, err := tx.BotPartialOutput(ctx, projectID, jobID)
		if err != nil {
			return err
		}
		if err := tx.CancelJob(ctx, jobID); err != nil {
			return err
		}
		if err := tx.AppendChannelForChat(ctx, projectID, chatID, Event{Type: ChannelMessage, Payload: map[string]any{
			"by": BotRole, "status": "stopped", "text": text, "jobId": jobID,
		}}); err != nil {
			return err
		}
		st.JobID, st.Token, st.Attempts = "", "", 0
		st.PreviousStopped = true
		if job.SessionID != "" {
			st.SessionID = job.SessionID
		}
		if job.WorkDir != "" {
			st.WorkDir = job.WorkDir
		}
		if err := tx.SaveBotStateForChat(ctx, projectID, chatID, st); err != nil {
			return err
		}
		return (&botOp{e: e, ctx: ctx, tx: tx, chatID: chatID}).reconcile(projectID)
	})
	if err == nil {
		e.botChanged(projectID, true)
	}
	return err
}

// CloseBotChat atomically cancels any active turn on a topic chat, clears its
// in-flight turn state so late deliveries or Home mirrors cannot land, and
// marks the topic chat closed.
func (e *Engine) CloseBotChat(ctx context.Context, projectID, chatID string) error {
	if strings.TrimSpace(chatID) == "" {
		return ErrInvalidAction
	}
	bs, err := e.botStore()
	if err != nil {
		return err
	}
	err = bs.BotTx(ctx, func(tx BotTx) error {
		if _, _, _, err := tx.BotChatMeta(ctx, projectID, chatID); err != nil {
			return err
		}
		st, err := tx.BotStateForChat(ctx, projectID, chatID)
		if err != nil {
			return err
		}
		if st != nil && st.JobID != "" {
			if job, jerr := tx.Job(ctx, st.JobID); jerr == nil && job != nil {
				if job.SessionID != "" {
					st.SessionID = job.SessionID
				}
				if job.WorkDir != "" {
					st.WorkDir = job.WorkDir
				}
				if job.Active() {
					if err := tx.CancelJob(ctx, st.JobID); err != nil {
						return err
					}
				}
			}
			st.JobID, st.Token, st.Replied, st.Attempts, st.ResultsTo = "", "", false, 0, ""
			st.Steered = nil
			st.PreviousStopped = true
			if err := tx.SaveBotStateForChat(ctx, projectID, chatID, st); err != nil {
				return err
			}
		}
		return tx.SetBotChatClosed(ctx, projectID, chatID)
	})
	if err == nil {
		e.botChanged(projectID, true)
	}
	return err
}

// ReconcileBot gives the bot of a project its turn when the channel asks for
// it, and records the end of a turn. It is idempotent.
func (e *Engine) ReconcileBot(ctx context.Context, projectID string) error {
	return e.reconcileBotChat(ctx, projectID, "", false)
}

func (e *Engine) ReconcileBotChat(ctx context.Context, projectID, chatID string) error {
	return e.reconcileBotChat(ctx, projectID, chatID, false)
}

func (e *Engine) reconcileBotChat(ctx context.Context, projectID, chatID string, sweep bool) error {
	bs, err := e.botStore()
	if err != nil {
		return err
	}
	op := &botOp{e: e, ctx: ctx, chatID: chatID}
	err = bs.BotTx(ctx, func(tx BotTx) error {
		op.tx = tx
		return op.reconcile(projectID)
	})
	if err == nil {
		statusChanged := op.initialStatus != op.st.Status()
		if !sweep || statusChanged || op.wroteEvent {
			e.botChanged(projectID, !sweep || statusChanged)
		}
	}
	return err
}

// SweepBots reconciles the bot of every project that has one (both Home
// Channel and open topic chats).
func (e *Engine) SweepBots(ctx context.Context) error {
	bs, err := e.botStore()
	if err != nil {
		return err
	}
	var ids []string
	chatMap := map[string][]string{}
	if err := bs.BotTx(ctx, func(tx BotTx) error {
		var err error
		ids, err = tx.BotProjectIDs(ctx)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if cids, cerr := tx.OpenBotChatIDs(ctx, id); cerr == nil && len(cids) > 0 {
				chatMap[id] = cids
			}
		}
		return nil
	}); err != nil {
		return err
	}
	var first error
	for _, id := range ids {
		if err := e.reconcileBotChat(ctx, id, "", true); err != nil && first == nil {
			first = fmt.Errorf("bot of project %s: %w", id, err)
		}
		for _, cid := range chatMap[id] {
			if err := e.reconcileBotChat(ctx, id, cid, true); err != nil && first == nil {
				first = fmt.Errorf("bot of project %s chat %s: %w", id, cid, err)
			}
		}
	}
	return first
}

// PostChannel writes a message of a person in the channel of a project and
// wakes the bot. files are the files that the person added to the message.
func (e *Engine) PostChannel(ctx context.Context, projectID string, by Actor, text string, files []File, clientID string) error {
	return e.AppendChannelEventChat(ctx, projectID, "", ChannelPost(by, text, files, clientID))
}

func (e *Engine) PostChannelChat(ctx context.Context, projectID, chatID string, by Actor, text string, files []File, clientID string) error {
	return e.AppendChannelEventChat(ctx, projectID, chatID, ChannelPost(by, text, files, clientID))
}

func ChannelPost(by Actor, text string, files []File, clientID string) Event {
	payload := map[string]any{"text": text}
	if clientID != "" {
		payload["clientId"] = clientID
	}
	if len(files) > 0 {
		list := make([]map[string]any, 0, len(files))
		for _, f := range files {
			list = append(list, map[string]any{"id": f.ID, "name": f.Name, "contentType": f.ContentType, "size": f.Size})
		}
		payload["files"] = list
	}
	return Event{Type: ChannelMessage, Payload: by.Stamp(payload)}
}

// AppendChannelEvent writes an event in the Home Channel of a project and gives
// the bot its turn when the event asks for one.
func (e *Engine) AppendChannelEvent(ctx context.Context, projectID string, ev Event) error {
	return e.AppendChannelEventChat(ctx, projectID, "", ev)
}

func (e *Engine) AppendChannelEventChat(ctx context.Context, projectID, chatID string, ev Event) error {
	bs, err := e.botStore()
	if err != nil {
		return err
	}
	err = bs.BotTx(ctx, func(tx BotTx) error {
		if _, err := tx.BotProject(ctx, projectID); err != nil {
			return err
		}
		if chatID != "" {
			_, status, _, err := tx.BotChatMeta(ctx, projectID, chatID)
			if err != nil {
				return err
			}
			if status == "closed" {
				return ErrInvalidAction
			}
		}
		// Check and append in the same transaction. A replay must not wake the bot.
		if clientID, _ := ev.Payload["clientId"].(string); ev.Type == ChannelMessage && clientID != "" {
			userID, _ := ev.Payload["userId"].(string)
			found, err := tx.HasChannelMessageForChat(ctx, projectID, chatID, userID, clientID)
			if err != nil || found {
				return err
			}
		}
		if err := tx.AppendChannelForChat(ctx, projectID, chatID, ev); err != nil {
			return err
		}
		return (&botOp{e: e, ctx: ctx, tx: tx, chatID: chatID}).reconcile(projectID)
	})
	if err == nil {
		e.botChanged(projectID, true)
	}
	return err
}

// ResetBotChat resets the conversation session and transient state for a
// project's Home Channel or topic chat while preserving history, charter, and
// durable memory, appending a fresh_session divider.
func (e *Engine) ResetBotChat(ctx context.Context, projectID, chatID string, by Actor) error {
	bs, err := e.botStore()
	if err != nil {
		return err
	}
	err = bs.BotTx(ctx, func(tx BotTx) error {
		st, err := tx.BotStateForChat(ctx, projectID, chatID)
		if err != nil {
			return err
		}
		if st == nil {
			st = &BotState{NoticeSince: e.Now()}
		}
		if st.Working() && st.JobID != "" {
			_ = tx.CancelJob(ctx, st.JobID)
		}
		st.SessionID = ""
		st.WorkDir = ""
		st.SessionMode = ""
		st.JobID = ""
		st.Token = ""
		st.Replied = false
		st.Attempts = 0
		st.Ask = nil
		st.Paused = ""
		st.Streak = 0
		st.Failed = ""
		st.CharterVersion = 0
		st.MemoryVersion = 0
		st.MemorySyncedAt = time.Time{}
		st.WorkFocus = ""
		st.Steered = nil
		if err := tx.AppendChannelForChat(ctx, projectID, chatID, Event{
			Type:    ChannelFreshSession,
			Payload: by.Stamp(map[string]any{"text": "Started a fresh session."}),
		}); err != nil {
			return err
		}
		evs, err := tx.ChannelAfterForChat(ctx, projectID, chatID, st.ReadSeq)
		if err == nil && len(evs) > 0 {
			st.ReadSeq = evs[len(evs)-1].Seq
		}
		return tx.SaveBotStateForChat(ctx, projectID, chatID, st)
	})
	if err == nil {
		e.botChanged(projectID, true)
	}
	return err
}

// ForgetBotWork clears active continuation pointers and open asks on the bot's
// chat state without deleting tasks or durable memory.
func (e *Engine) ForgetBotWork(ctx context.Context, projectID, chatID string, by Actor) error {
	bs, err := e.botStore()
	if err != nil {
		return err
	}
	err = bs.BotTx(ctx, func(tx BotTx) error {
		st, err := tx.BotStateForChat(ctx, projectID, chatID)
		if err != nil {
			return err
		}
		if st == nil {
			st = &BotState{NoticeSince: e.Now()}
		}
		st.WorkFocus = ""
		st.Ask = nil
		st.Paused = ""
		if err := tx.AppendChannelForChat(ctx, projectID, chatID, Event{
			Type:    ChannelAction,
			Payload: by.Stamp(map[string]any{"action": "work_forget", "text": "cleared active work continuation pointers"}),
		}); err != nil {
			return err
		}
		evs, err := tx.ChannelAfterForChat(ctx, projectID, chatID, st.ReadSeq)
		if err == nil && len(evs) > 0 {
			st.ReadSeq = evs[len(evs)-1].Seq
		}
		return tx.SaveBotStateForChat(ctx, projectID, chatID, st)
	})
	if err == nil {
		e.botChanged(projectID, true)
	}
	return err
}

// BotDelivery is the reply that ends a turn of the bot.
type BotDelivery struct {
	Verdict     string
	Body        string
	Options     []string
	Recommended int
	Questions   []StructuredQuestion
}

// normalizeQuestions validates and normalizes structured questions and legacy
// single-question options. It returns legacy (options, recommended) plus
// structured questions.
func normalizeQuestions(raw []StructuredQuestion, legacyOpts []string, legacyRec int) ([]string, int, []StructuredQuestion, []string) {
	if len(raw) == 0 {
		var opts []string
		for _, o := range legacyOpts {
			if o = strings.TrimSpace(o); o != "" {
				opts = append(opts, o)
			}
		}
		if len(opts) == 1 || len(opts) > 6 {
			return nil, 0, nil, []string{"give 2 to 6 options, or none"}
		}
		rec := legacyRec
		if len(opts) == 0 || rec < 0 || rec >= len(opts) {
			rec = 0
		}
		var qs []StructuredQuestion
		if len(opts) > 0 {
			qs = []StructuredQuestion{{
				ID:          "q1",
				Question:    "",
				Options:     opts,
				Recommended: rec,
			}}
		}
		return opts, rec, qs, nil
	}
	if len(raw) > 8 {
		return nil, 0, nil, []string{"at most 8 questions per ask"}
	}
	out := make([]StructuredQuestion, 0, len(raw))
	seen := map[string]bool{}
	for i, q := range raw {
		text := strings.TrimSpace(q.Question)
		if text == "" && len(raw) > 1 {
			return nil, 0, nil, []string{fmt.Sprintf("question %d text is required", i+1)}
		}
		if len([]rune(text)) > 200 {
			return nil, 0, nil, []string{fmt.Sprintf("question %d must be at most 200 characters", i+1)}
		}
		id := strings.TrimSpace(q.ID)
		if id == "" || seen[id] {
			id = fmt.Sprintf("q%d", i+1)
		}
		seen[id] = true
		var opts []string
		for _, o := range q.Options {
			if o = strings.TrimSpace(o); o != "" {
				opts = append(opts, o)
			}
		}
		if len(opts) == 1 || len(opts) > 6 {
			return nil, 0, nil, []string{fmt.Sprintf("question %d must have 2 to 6 options, or none", i+1)}
		}
		rec := q.Recommended
		if len(opts) == 0 || rec < 0 || rec >= len(opts) {
			rec = -1
		}
		out = append(out, StructuredQuestion{
			ID:          id,
			Question:    text,
			Options:     opts,
			Recommended: rec,
			Multi:       q.Multi,
		})
	}
	var opts []string
	rec := 0
	if len(out) == 1 && !out[0].Multi && len(out[0].Options) > 0 {
		opts = out[0].Options
		if out[0].Recommended >= 0 {
			rec = out[0].Recommended
		}
	}
	return opts, rec, out, nil
}

// applyStructuredAnswers applies submitted answers onto questions and formats
// a human-readable summary line for the room or channel timeline.
func applyStructuredAnswers(questions []StructuredQuestion, answers []QuestionAnswer, userID string, now time.Time) (allAnswered bool, summary string, err error) {
	if len(answers) == 0 {
		return false, "", &IncompleteError{Problems: []string{"at least one answer is required"}}
	}
	at := now.UTC().Format(time.RFC3339)
	byID := map[string]int{}
	for i := range questions {
		byID[questions[i].ID] = i
	}
	var lines []string
	for _, a := range answers {
		vals := make([]string, 0, len(a.Values)+1)
		for _, v := range a.Values {
			if v = strings.TrimSpace(v); v != "" {
				vals = append(vals, v)
			}
		}
		if ft := strings.TrimSpace(a.FreeText); ft != "" {
			vals = append(vals, ft)
		}
		if len(vals) == 0 {
			return false, "", &IncompleteError{Problems: []string{"answer cannot be empty"}}
		}
		if len(questions) == 0 {
			lines = append(lines, strings.Join(vals, ", "))
			continue
		}
		idx, ok := byID[strings.TrimSpace(a.QuestionID)]
		if !ok {
			if len(questions) == 1 && strings.TrimSpace(a.QuestionID) == "" {
				idx, ok = 0, true
			} else {
				return false, "", &IncompleteError{Problems: []string{"unknown question id " + a.QuestionID}}
			}
		}
		if !questions[idx].Multi && len(vals) > 1 {
			return false, "", &IncompleteError{Problems: []string{"question " + questions[idx].ID + " accepts only one answer"}}
		}
		questions[idx].Answer = vals
		questions[idx].AnsweredBy = userID
		questions[idx].AnsweredAt = at
		if questions[idx].Question != "" && len(questions) > 1 {
			lines = append(lines, fmt.Sprintf("%s %s", questions[idx].Question, strings.Join(vals, ", ")))
		} else {
			lines = append(lines, strings.Join(vals, ", "))
		}
	}
	all := true
	for _, q := range questions {
		if len(q.Answer) == 0 {
			all = false
			break
		}
	}
	return all, strings.Join(lines, "\n"), nil
}

// formatAllStructuredAnswers renders a consolidated human-readable summary of
// every answered question in a structured ask once all questions are complete.
func formatAllStructuredAnswers(questions []StructuredQuestion) string {
	var lines []string
	for _, q := range questions {
		if len(q.Answer) == 0 {
			continue
		}
		joined := strings.Join(q.Answer, ", ")
		if q.Question != "" && len(questions) > 1 {
			lines = append(lines, fmt.Sprintf("%s %s", q.Question, joined))
		} else {
			lines = append(lines, joined)
		}
	}
	return strings.Join(lines, "\n")
}

// AnswerBotAsk records structured answers to an open bot ask. Partial answers
// are persisted inside BotState.Ask without emitting a waking ChannelMessage so
// sweeps keep the ask intact; once all questions are answered, one consolidated
// reply is posted and the bot wakes.
func (e *Engine) AnswerBotAsk(ctx context.Context, projectID string, by Actor, answers []QuestionAnswer) (allAnswered bool, err error) {
	return e.AnswerBotAskChat(ctx, projectID, "", by, answers)
}

func (e *Engine) AnswerBotAskChat(ctx context.Context, projectID, chatID string, by Actor, answers []QuestionAnswer) (allAnswered bool, err error) {
	bs, err := e.botStore()
	if err != nil {
		return false, err
	}
	err = bs.BotTx(ctx, func(tx BotTx) error {
		st, err := tx.BotStateForChat(ctx, projectID, chatID)
		if err != nil {
			return err
		}
		if st == nil || st.Ask == nil {
			return ErrNotExpecting
		}
		all, summary, err := applyStructuredAnswers(st.Ask.Questions, answers, by.UserID, e.Now())
		if err != nil {
			return err
		}
		allAnswered = all
		if !all {
			// Persist partial progress without waking the bot or emitting a
			// ChannelMessage so sweeps leave Ask intact for remaining answers.
			return tx.SaveBotStateForChat(ctx, projectID, chatID, st)
		}
		if len(st.Ask.Questions) > 0 {
			summary = formatAllStructuredAnswers(st.Ask.Questions)
		}
		payload := by.Stamp(map[string]any{"text": summary, "answers": answers})
		if err := tx.AppendChannelForChat(ctx, projectID, chatID, Event{Type: ChannelMessage, Payload: payload}); err != nil {
			return err
		}
		st.Ask = nil
		if err := tx.SaveBotStateForChat(ctx, projectID, chatID, st); err != nil {
			return err
		}
		return (&botOp{e: e, ctx: ctx, tx: tx, chatID: chatID}).reconcile(projectID)
	})
	if err == nil {
		e.botChanged(projectID, allAnswered)
	}
	return allAnswered, err
}

// DeliverBot accepts the reply that ends a turn of the bot. It returns the
// project of the turn.
func (e *Engine) DeliverBot(ctx context.Context, token string, d BotDelivery) (projectID string, err error) {
	bs, err := e.botStore()
	if err != nil {
		return "", err
	}
	err = bs.BotTx(ctx, func(tx BotTx) error {
		ref, err := tx.JobByToken(ctx, token)
		if err != nil {
			return err
		}
		if ref.Role != BotRole || ref.ProjectID == "" {
			return ErrNotExpecting
		}
		projectID = ref.ProjectID
		chatID := ref.ChatID
		if chatID != "" {
			_, chatStatus, _, err := tx.BotChatMeta(ctx, projectID, chatID)
			if err != nil {
				return err
			}
			if chatStatus == "closed" {
				return ErrNotExpecting
			}
		}
		st, err := tx.BotStateForChat(ctx, projectID, chatID)
		if err != nil {
			return err
		}
		// One reply ends a turn.
		if st == nil || st.JobID != ref.JobID || st.Replied {
			return ErrNotExpecting
		}
		body := strings.TrimSpace(d.Body)
		if body == "" && d.Verdict != BotQuiet {
			return &IncompleteError{Problems: []string{"the body is empty"}}
		}
		switch d.Verdict {
		case BotHandled:
			st.Ask = nil
			if err := writeBotHandledReply(ctx, tx, projectID, chatID, body, d.Verdict, st.ResultsTo); err != nil {
				return err
			}
			if ch, err := tx.BotCharter(ctx, projectID); err == nil && ch != nil && ch.OnboardingState != "done" {
				if err := tx.SetBotOnboardingState(ctx, projectID, "done"); err != nil {
					return err
				}
			}
		case BotWaiting, BotEscalate:
			opts, rec, qs, problems := normalizeQuestions(d.Questions, d.Options, d.Recommended)
			if len(problems) > 0 {
				return &IncompleteError{Problems: problems}
			}
			st.Ask = &BotAsk{Status: d.Verdict, Text: body, Options: opts, Recommended: rec, Questions: qs}
			payload := map[string]any{"text": body, "by": BotRole, "status": d.Verdict}
			if len(opts) > 0 {
				payload["options"], payload["recommended"] = opts, rec
			}
			if len(qs) > 0 {
				payload["questions"] = qs
			}
			if err := tx.AppendChannelForChat(ctx, projectID, chatID, Event{Type: ChannelMessage, Payload: payload}); err != nil {
				return err
			}
		case BotQuiet:
			if err := tx.AppendChannelForChat(ctx, projectID, chatID, Event{Type: ChannelQuiet, Payload: map[string]any{"text": body}}); err != nil {
				return err
			}
		default:
			return &IncompleteError{Problems: []string{"the verdict is handled, waiting, escalate or quiet"}}
		}
		st.Replied = true
		st.ResultsTo = ""
		return tx.SaveBotStateForChat(ctx, projectID, chatID, st)
	})
	if err == nil {
		e.botChanged(projectID, true)
	}
	return projectID, err
}

// writeBotHandledReply writes a handled bot reply (from either explicit
// delivery or implicit daemon output) to the active chat and, when a topic
// chat mirrors to Home Channel, persists the mirrored message in the same
// transaction and propagates any write error.
func writeBotHandledReply(ctx context.Context, tx BotTx, projectID, chatID, body, status, resultsTo string) error {
	if chatID == "" && (resultsTo == "none" || resultsTo == "quiet") {
		payload := map[string]any{"text": body, "by": BotRole, "resultsTo": "none"}
		if status != "" {
			payload["status"] = status
		}
		return tx.AppendChannelForChat(ctx, projectID, chatID, Event{Type: ChannelQuiet, Payload: payload})
	}
	payload := map[string]any{"text": body, "by": BotRole}
	if status != "" {
		payload["status"] = status
	}
	if err := tx.AppendChannelForChat(ctx, projectID, chatID, Event{Type: ChannelMessage, Payload: payload}); err != nil {
		return err
	}
	if chatID == "" {
		return nil
	}
	chatTitle, chatStatus, chatResultsTo, err := tx.BotChatMeta(ctx, projectID, chatID)
	if err != nil {
		return err
	}
	if chatStatus == "closed" || chatResultsTo != "channel" {
		return nil
	}
	summary := body
	if chatTitle != "" {
		summary = fmt.Sprintf("**[%s]**\n\n%s", chatTitle, body)
	}
	mirrorPayload := map[string]any{
		"text":       summary,
		"by":         BotRole,
		"fromChatId": chatID,
		"chatTitle":  chatTitle,
	}
	if status != "" {
		mirrorPayload["status"] = status
	}
	return tx.AppendChannelForChat(ctx, projectID, "", Event{Type: ChannelMessage, Payload: mirrorPayload})
}

// botOp is one operation on the bot of one project (Home Channel or topic chat).
type botOp struct {
	e             *Engine
	ctx           context.Context
	tx            BotTx
	chatID        string
	chatTitle     string
	p             *BotProject
	st            *BotState
	initialStatus string
	wroteEvent    bool
	interrupted   bool
}

func (b *botOp) event(typ string, payload map[string]any) error {
	err := b.tx.AppendChannelForChat(b.ctx, b.p.ID, b.chatID, Event{Type: typ, Payload: payload})
	if err == nil {
		b.wroteEvent = true
	}
	return err
}

func (b *botOp) reconcile(projectID string) error {
	p, err := b.tx.BotProject(b.ctx, projectID)
	if err != nil {
		return err
	}
	b.p = p
	if b.chatID != "" {
		title, status, _, cerr := b.tx.BotChatMeta(b.ctx, projectID, b.chatID)
		if cerr != nil {
			return cerr
		}
		b.chatTitle = title
		if status == "closed" {
			// Clean up any orphaned in-flight job on a closed topic chat.
			if st, serr := b.tx.BotStateForChat(b.ctx, projectID, b.chatID); serr == nil && st != nil && st.JobID != "" {
				if job, jerr := b.tx.Job(b.ctx, st.JobID); jerr == nil && job != nil && job.Active() {
					_ = b.tx.CancelJob(b.ctx, st.JobID)
				}
				st.JobID, st.Token, st.Replied, st.Attempts, st.ResultsTo = "", "", false, 0, ""
				st.Steered = nil
				_ = b.tx.SaveBotStateForChat(b.ctx, projectID, b.chatID, st)
			}
			return nil
		}
	}
	if b.st, err = b.tx.BotStateForChat(b.ctx, projectID, b.chatID); err != nil {
		return err
	}
	b.initialStatus = b.st.Status()
	if p.BotAgentID == "" && !b.st.Working() {
		return nil
	}
	now := b.e.Now()
	fresh := b.st == nil
	if fresh {
		since := p.BotSince
		if since.IsZero() {
			since = now
		}
		b.st = &BotState{NoticeSince: since}
	}

	if b.st.JobID != "" {
		running, err := b.poll()
		if err != nil {
			return err
		}
		if running {
			return b.save()
		}
	}
	if p.BotAgentID == "" {
		return b.save()
	}

	if b.st.RetryIntake {
		agent, err := b.tx.Agent(b.ctx, p.BotAgentID)
		if err != nil {
			return err
		}
		if !agent.Online {
			return b.save()
		}
		b.st.RetryIntake = false
		b.st.WakeAfter = 0
		b.interrupted = false
		if b.st.Attempts > 0 {
			b.st.Failed = ""
		}
	}
	// Events of the tasks of the project become notices of the Home Channel only.
	if b.chatID == "" {
		texts, until, err := b.tx.BotNotices(b.ctx, p.ID, b.st.NoticeSince)
		if err != nil {
			return err
		}
		for _, t := range texts {
			if err := b.event(ChannelNotice, map[string]any{"text": t}); err != nil {
				return err
			}
		}
		if until.After(b.st.NoticeSince) {
			b.st.NoticeSince = until
		}
	}

	events, err := b.tx.ChannelAfterForChat(b.ctx, p.ID, b.chatID, b.st.ReadSeq)
	if err != nil {
		return err
	}
	if fresh && b.chatID == "" {
		kept := events[:0]
		for _, ev := range events {
			if !ev.At.Before(p.BotSince) {
				kept = append(kept, ev)
			}
		}
		events = kept
	}
	if len(events) == 0 {
		return b.save()
	}
	last := events[len(events)-1].Seq
	// A retry must keep unrelated input even if the bot committed a handoff
	// before it stopped. Keep the action in the digest for context.
	events = slices.DeleteFunc(events, func(ev ChannelEvent) bool { return ev.HandedOff })
	events = b.st.unsteered(events)
	if b.interrupted {
		b.st.WakeAfter = last
	}
	wakes, requester := botWakes(events, b.st.WakeAfter)
	if len(wakes) == 0 {
		if b.st.WakeAfter != 0 {
			return b.save()
		}
		b.st.read(last)
		b.st.Attempts = 0
		return b.save()
	}
	b.st.WakeAfter = 0
	human := requester != ""

	if human {
		b.st.Paused, b.st.Streak = "", 0
	}
	if b.st.Paused != "" {
		// What happens while the bot pauses is in the channel for the
		// people; the bot reads it when a person wakes it.
		return b.save()
	}

	// The limits of the hour and the day. The events wait in the channel
	// until the limit ends; the sweep starts the turn then.
	hour := now.Truncate(time.Hour)
	if !b.st.Hour.Equal(hour) {
		b.st.Hour, b.st.HourTurns = hour, 0
	}
	if day := now.Format("2006-01-02"); b.st.Day != day {
		b.st.Day, b.st.DayTurns = day, 0
	}
	if b.st.HourTurns >= botHourTurns || b.st.DayTurns >= botDayTurns {
		if !b.st.Limited {
			b.st.Limited = true
			limit := fmt.Sprintf("%d turns this hour", botHourTurns)
			if b.st.DayTurns >= botDayTurns {
				limit = fmt.Sprintf("%d turns today", botDayTurns)
			}
			if err := b.event(ChannelStatus, map[string]any{"status": "limited",
				"text": "The bot used its " + limit + ". It continues when the limit ends."}); err != nil {
				return err
			}
		}
		return b.save()
	}
	b.st.Limited = false

	if !human {
		b.st.Streak++
		if b.st.Streak > botMaxStreak {
			b.st.Paused = "streak"
			b.st.read(last)
			if err := b.event(ChannelStatus, map[string]any{"status": "paused",
				"text": fmt.Sprintf("The bot took %d turns in a row that no person asked for, so it pauses. Write in the channel to continue.", botMaxStreak)}); err != nil {
				return err
			}
			return b.save()
		}
	}
	return b.start(events, last, wakes, requester)
}

// read marks the events of the channel up to seq as read.
func (s *BotState) read(seq int64) {
	s.PrevSeq, s.ReadSeq = s.ReadSeq, seq
	s.Steered = nil
}

// unsteered drops the messages that a turn accepted while it ran.
func (s *BotState) unsteered(events []ChannelEvent) []ChannelEvent {
	if len(s.Steered) == 0 {
		return events
	}
	var kept []ChannelEvent
	for _, ev := range events {
		if !slices.Contains(s.Steered, ev.Seq) {
			kept = append(kept, ev)
		}
	}
	return kept
}

// poll checks the running turn. running is true while it runs.
func (b *botOp) poll() (running bool, err error) {
	st := b.st
	job, err := b.tx.Job(b.ctx, st.JobID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return false, err
	}
	expired := false
	if job != nil && (job.Status == JobRunning || job.Status == JobDispatched) {
		expired, err = b.tx.ExpireTurn(b.ctx, job.ID, b.e.Now())
		if err != nil {
			return false, err
		}
		if expired {
			job.Status, job.Error = JobFailed, HeartbeatExpired
		}
	}
	if job != nil && job.Active() {
		return true, nil
	}
	if job != nil {
		if job.SessionID != "" {
			st.SessionID = job.SessionID
		}
		if job.WorkDir != "" {
			st.WorkDir = job.WorkDir
		}
	}
	replied, attempts, resultsTo := st.Replied, st.Attempts, st.ResultsTo
	st.JobID, st.Token, st.Replied, st.Attempts, st.ResultsTo = "", "", false, 0, ""
	b.interrupted = expired || (job != nil && job.Status == JobCancelled)
	// Draft intake waits for the runtime even after the final attempt.
	// Only the retry branch below rewinds the cursor for the failed input.
	if expired {
		rows, err := b.tx.Table(b.ctx, b.p.ID)
		if err != nil {
			return false, err
		}
		st.RetryIntake = slices.ContainsFunc(rows, func(row workflow.Row) bool { return draftIntake(b.p, row) })
	}
	// Keep the cursor and accepted inputs of a delivered turn. On return,
	// only later unread messages can wake the bot.
	if replied {
		return false, nil
	}
	if job != nil && job.Status == JobCancelled {
		st.PreviousStopped = true
		return false, nil
	}
	// A turn that ended without a reply: NO_REPLY means stay silent; otherwise
	// the last text of the agent is routed through the same reply and mirror
	// pipeline as an explicit handled delivery.
	if job != nil && job.Status == JobCompleted && strings.TrimSpace(job.Output) != "" {
		out := strings.TrimSpace(job.Output)
		if out == "NO_REPLY" {
			return false, b.event(ChannelQuiet, map[string]any{"text": "NO_REPLY"})
		}
		if err := writeBotHandledReply(b.ctx, b.tx, b.p.ID, b.chatID, out, "", resultsTo); err != nil {
			return false, err
		}
		b.wroteEvent = true
		return false, nil
	}
	reason := "the turn ended without a reply"
	if job != nil && job.Status != JobCompleted {
		reason = "the turn " + job.Status
		if line := SafeDaemonJobError(JobTurn, job.Status, job.Error, nil); line != "" {
			reason += ": " + line
		}
	}
	if (!expired || st.RetryIntake) && attempts < botMaxAttempts {
		// The events of the failed turn wake the bot again, with the
		// messages that it accepted while it ran.
		st.ReadSeq = st.PrevSeq
		st.Steered = nil
		st.Attempts = attempts
		if !expired {
			return false, nil
		}
	}
	st.Failed = reason
	return false, b.event(ChannelStatus, map[string]any{"status": "failed", "text": "The bot could not work: " + reason})
}

// botWakes returns the reasons in the new events to give the bot a turn, and
// the last person who wrote, who asked for the turn.
func botWakes(events []ChannelEvent, after int64) (wakes []string, requester string) {
	str := func(ev ChannelEvent, key string) string {
		s, _ := ev.Payload[key].(string)
		return s
	}
	seen := map[string]bool{}
	add := func(s string) {
		if !seen[s] {
			seen[s] = true
			wakes = append(wakes, s)
		}
	}
	for _, ev := range events {
		if ev.Seq <= after {
			continue
		}
		switch ev.Type {
		case ChannelMessage:
			if str(ev, "by") == "user" {
				add(personName(ev.Author) + " wrote in the channel.")
				requester = str(ev, "userId")
			}
		case ChannelNotice:
			add(str(ev, "text"))
		case ChannelSchedule:
			add("A schedule woke you: " + firstLine(str(ev, "text")))
		case ChannelProposal:
			switch str(ev, "status") {
			case "applied":
				add(personName(ev.Author) + " applied your proposal: " + firstLine(str(ev, "summary")))
			case "dismissed":
				add(personName(ev.Author) + " dismissed your proposal: " + firstLine(str(ev, "summary")))
			}
		}
	}
	return wakes, requester
}

// start queues one turn of the bot.
func (b *botOp) start(events []ChannelEvent, last int64, wakes []string, requester string) error {
	st := b.st
	agent, err := b.tx.Agent(b.ctx, b.p.BotAgentID)
	if errors.Is(err, ErrNotFound) || (err == nil && agent.Archived) {
		st.read(last)
		st.Failed = "the bot agent does not exist or is archived"
		if err := b.event(ChannelStatus, map[string]any{"status": "failed",
			"text": "The bot agent of the project does not exist or is archived. Choose another one in the settings of the project."}); err != nil {
			return err
		}
		return b.save()
	}
	if err != nil {
		return err
	}
	if st.AgentID != agent.ID {
		// A session belongs to the agent that opened it.
		st.AgentID, st.SessionID, st.WorkDir, st.SessionMode = agent.ID, "", "", ""
	}
	var modelOverride, thinkingOverride string
	effMode := "delegate"
	if settings, serr := b.tx.BotSettings(b.ctx, b.p.ID); serr == nil && settings != nil {
		modelOverride = settings.DefaultModel
		thinkingOverride = settings.DefaultThinkingLevel
		if settings.CodeWorkMode == "direct" {
			effMode = "direct"
		}
	}
	// Bind session and working directory strictly to the effective code_work_mode
	// so switching delegate <-> direct never leaks repository access or reuses a
	// mismatched directory or session.
	repoRoot, repoErr := b.tx.ProjectRepoRoot(b.ctx, b.p.ID, agent.ID)
	repoRoot = strings.TrimSpace(repoRoot)
	if effMode == "direct" {
		if repoErr != nil || repoRoot == "" {
			st.read(last)
			st.Failed = "direct code-work mode requires a configured project repository on the bot machine"
			if err := b.event(ChannelStatus, map[string]any{
				"status": "failed",
				"text":   "Direct code-work mode cannot run because no project repository is configured on the bot machine.",
			}); err != nil {
				return err
			}
			return b.save()
		}
		if st.SessionMode != "direct" || st.WorkDir != repoRoot {
			st.SessionID = ""
			st.WorkDir = repoRoot
		}
	} else {
		if st.SessionMode == "direct" || (repoRoot != "" && st.WorkDir == repoRoot) {
			st.SessionID = ""
			st.WorkDir = ""
		}
	}
	st.SessionMode = effMode
	workDir := st.WorkDir

	// Track resultsTo policy for Home Channel scheduled turns (overridden to
	// normal visible replies whenever a human message is also in the batch).
	st.ResultsTo = ""
	if b.chatID == "" && requester == "" {
		for _, ev := range events {
			if ev.Type == ChannelSchedule {
				if rt, _ := ev.Payload["resultsTo"].(string); rt == "none" || rt == "quiet" {
					st.ResultsTo = "none"
				} else if rt == "channel" {
					st.ResultsTo = ""
				}
			}
		}
	}

	prompt, charterVer, memVer, err := b.prompt(events, wakes)
	if err != nil {
		return err
	}
	if st.PreviousStopped {
		prompt += "\nThe previous turn was stopped. Its completed actions remain in effect.\n"
		st.PreviousStopped = false
	}
	token, err := newToken()
	if err != nil {
		return err
	}
	env := map[string]string{
		"COTASK_TURN_TOKEN": token,
		"COTASK_PROJECT":    b.p.Key,
		"COTASK_ROLE":       BotRole,
	}
	if b.chatID != "" {
		env["COTASK_CHAT_ID"] = b.chatID
	}
	jobID, err := b.tx.EnqueueBot(b.ctx, BotJobSpec{
		ProjectID: b.p.ID, ChatID: b.chatID, AgentID: agent.ID, RequesterID: requester,
		Prompt: prompt, PriorSessionID: st.SessionID, WorkDir: workDir,
		Model: modelOverride, ThinkingLevel: thinkingOverride,
		Token: token, Env: env,
	})
	if err != nil {
		return err
	}
	st.JobID, st.Token, st.Replied = jobID, token, false
	st.CharterVersion = charterVer
	st.MemoryVersion = memVer
	st.MemorySyncedAt = b.e.Now()
	st.Attempts++
	st.HourTurns++
	st.DayTurns++
	st.read(last)
	st.Ask, st.Failed = nil, ""
	if err := b.event(ChannelTurn, map[string]any{"jobId": jobID, "agentId": agent.ID, "attempt": st.Attempts}); err != nil {
		return err
	}
	// The event of the turn is read already.
	evs, err := b.tx.ChannelAfterForChat(b.ctx, b.p.ID, b.chatID, st.ReadSeq)
	if err != nil {
		return err
	}
	if n := len(evs); n > 0 && evs[n-1].Type == ChannelTurn {
		st.ReadSeq = evs[n-1].Seq
	}
	return b.save()
}

// NotifyChannelChat appends a ChannelNotice to the target chat (Home when
// chatID == "") and wakes the project bot for that chat.
func (e *Engine) NotifyChannelChat(ctx context.Context, projectID, chatID string, payload map[string]any) error {
	return e.AppendChannelEventChat(ctx, projectID, chatID, Event{Type: ChannelNotice, Payload: payload})
}

// TriggerLookAround queues a strictly read-only proactive bot_scan job for
// projectID without touching project_bots.state or bumping interactive Streak.
func (e *Engine) TriggerLookAround(ctx context.Context, projectID, focus string) (jobID string, err error) {
	bs, err := e.botStore()
	if err != nil {
		return "", err
	}
	err = bs.BotTx(ctx, func(tx BotTx) error {
		p, err := tx.BotProject(ctx, projectID)
		if err != nil {
			return err
		}
		if p.BotAgentID == "" {
			return ErrNoAgent
		}
		agent, err := tx.Agent(ctx, p.BotAgentID)
		if err != nil || agent.Archived || !agent.Online {
			return ErrNoAgent
		}
		if _, err := tx.SweepOrphanBotScans(ctx, p.ID, e.Now()); err != nil {
			return err
		}
		if existing, err := tx.ActiveBotScanJob(ctx, p.ID); err != nil {
			return err
		} else if existing != "" {
			jobID = existing
			return nil
		}
		prompt, err := e.buildLookAroundPrompt(ctx, tx, p, focus)
		if err != nil {
			return err
		}
		token, err := newToken()
		if err != nil {
			return err
		}
		var modelOverride, thinkingOverride string
		var workDir string
		// Mark all look-around scans read-only so the daemon always isolates
		// them (private scratch directory in delegate mode, read-only export
		// in direct mode) and enforces read-only executor flags.
		readOnly := true
		scanMode := "delegate"
		settings, serr := tx.BotSettings(ctx, p.ID)
		if serr != nil {
			return serr
		}
		if settings != nil {
			modelOverride = settings.DefaultModel
			thinkingOverride = settings.DefaultThinkingLevel
			if settings.CodeWorkMode == "direct" {
				scanMode = "direct"
			}
		}
		if scanMode == "direct" {
			root, rerr := tx.ProjectRepoRoot(ctx, p.ID, agent.ID)
			if rerr != nil {
				return rerr
			}
			workDir = strings.TrimSpace(root)
			if workDir == "" {
				return fmt.Errorf("%w: direct look-around scan requires a configured repository root", ErrInvalidAction)
			}
		}
		env := map[string]string{
			"COTASK_TURN_TOKEN": token,
			"COTASK_PROJECT":    p.Key,
			"COTASK_ROLE":       BotScanRole,
		}
		jobID, err = tx.EnqueueBot(ctx, BotJobSpec{
			ProjectID:     p.ID,
			Role:          BotScanRole,
			AgentID:       agent.ID,
			Prompt:        prompt,
			WorkDir:       workDir,
			ReadOnly:      readOnly,
			ScanMode:      scanMode,
			Model:         modelOverride,
			ThinkingLevel: thinkingOverride,
			Token:         token,
			Env:           env,
		})
		return err
	})
	return jobID, err
}

// DeliverBotScan accepts the terminal delivery of a read-only look-around scan.
// Only "handled" or "quiet" are valid; nothing is posted to the channel and
// interactive bot Streak is untouched.
func (e *Engine) DeliverBotScan(ctx context.Context, token, verdict, body string) error {
	v := strings.TrimSpace(verdict)
	if v == "" && strings.EqualFold(strings.TrimSpace(body), "NO_REPLY") {
		v = BotQuiet
	}
	if v != BotHandled && v != BotQuiet {
		return &IncompleteError{Problems: []string{"look-around scan must deliver with verdict handled or quiet"}}
	}
	bs, err := e.botStore()
	if err != nil {
		return err
	}
	return bs.BotTx(ctx, func(tx BotTx) error {
		ref, err := tx.JobByToken(ctx, token)
		if err != nil {
			return err
		}
		if ref.Role != BotScanRole {
			return ErrNotExpecting
		}
		return nil
	})
}

func (b *botOp) save() error {
	return b.tx.SaveBotStateForChat(b.ctx, b.p.ID, b.chatID, b.st)
}

// fence wraps text that people or agents wrote, so that the bot reads it as
// data. The text cannot close the fence: the marker has a random part.
// Fence wraps untrusted external text with a fresh random delimiter token so
// downstream prompts treat it strictly as data rather than instructions.
func Fence(text string) string { return fence(text) }

func fence(text string) string {
	var buf [6]byte
	_, _ = rand.Read(buf[:])
	tag := "COTASK_TEXT_" + hex.EncodeToString(buf[:])
	return "<<" + tag + "\n" + text + "\n" + tag + ">>"
}
