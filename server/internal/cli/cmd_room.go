package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/gump/cotask/server/internal/models"
)

// roomStatusColor colors a room status as the web app does.
func roomStatusColor(status string) string {
	switch status {
	case "working":
		return ansiBlue
	case "needs_input":
		return ansiYellow
	case "error":
		return ansiRed
	case "done":
		return ansiGreen
	}
	return ansiGray
}

func renderRoomStatus(status string) string {
	return colorize(roomStatusColor(status), strings.ReplaceAll(status, "_", " "))
}

// newRoomCmd groups the commands for the room of a task: read it, write in
// it, and decide for a run that needs a person.
func newRoomCmd(st *appState) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "room <identifier|id>",
		Short: "Show the room of a task: its status, what it waits for and its timeline",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			ctx := cmd.Context()
			t, err := resolveTask(ctx, st.client, args[0])
			if err != nil {
				return err
			}
			var room models.Room
			if err := st.client.do(ctx, http.MethodGet, "/tasks/"+t.ID+"/room", nil, &room); err != nil {
				return err
			}
			var events []models.RoomEvent
			if err := st.client.do(ctx, http.MethodGet, "/tasks/"+t.ID+"/room/events", nil, &events); err != nil {
				return err
			}
			printRoom(cmd.OutOrStdout(), t, &room, events)
			return nil
		},
	}
	cmd.AddCommand(newRoomSayCmd(st), newRoomResolveCmd(st), newRoomSteerCmd(st), newRoomReplyWorkerCmd(st))
	return cmd
}

func printRoom(out io.Writer, t *models.Task, room *models.Room, events []models.RoomEvent) {
	state := t.State
	if state == "" {
		state = string(t.Status)
	}
	fmt.Fprintf(out, "%s  %s\n", colorize(ansiBold, t.Identifier), t.Title)
	fmt.Fprintf(out, "%s  %s", state, renderRoomStatus(room.Status))
	if room.Detail != "" {
		fmt.Fprintf(out, "  %s", colorize(ansiDim, room.Detail))
	}
	fmt.Fprintln(out)
	if run := room.Run; run != nil {
		if run.Waiting != "" {
			fmt.Fprintln(out, colorize(ansiYellow, run.Waiting))
		}
		if a := run.Attention; a != nil {
			fmt.Fprintf(out, "%s %s\n", colorize(ansiYellow, "needs a decision:"), a.Reason)
			fmt.Fprintf(out, "  cotask room resolve %s <%s>\n", t.Identifier, strings.Join(a.Actions, "|"))
		}
	} else if room.Parked == "failed" || room.Parked == "finished" {
		fmt.Fprintf(out, "  cotask room resolve %s retry\n", t.Identifier)
	}
	if len(events) == 0 {
		return
	}
	fmt.Fprintln(out)
	for _, ev := range events {
		if line := eventLine(ev); line != "" {
			fmt.Fprintf(out, "%s  %s\n", colorize(ansiGray, ev.CreatedAt.Local().Format("15:04")), line)
		}
	}
}

// eventLine renders one event of the timeline, or "" for an event that the
// timeline of a terminal leaves out.
func eventLine(ev models.RoomEvent) string {
	var p map[string]any
	_ = json.Unmarshal(ev.Payload, &p)
	str := func(key string) string {
		s, _ := p[key].(string)
		return s
	}
	// who names the person of an event, or its role.
	who := str("by")
	if ev.Author != nil {
		who = ev.Author.Name
	}
	switch ev.Type {
	case "message":
		return colorize(ansiBold, who+": ") + str("text")
	case "run_started":
		return colorize(ansiDim, "-- "+str("workflow")+" started")
	case "run_finished":
		if str("status") == "completed" {
			return ""
		}
		return colorize(ansiDim, "-- "+str("workflow")+" "+str("status")+" "+str("detail"))
	case "state_changed":
		line := ""
		if str("to") != "" {
			line = fmt.Sprintf("moved %s -> %s (%s)", str("from"), str("to"), who)
		}
		if c := str("comment"); c != "" {
			line = strings.TrimSpace(line + "  " + c)
		}
		return line
	case "turn_started":
		return colorize(ansiDim, fmt.Sprintf("%s starts a turn", str("role")))
	case "turn_finished":
		if str("status") == "completed" {
			return ""
		}
		return colorize(ansiRed, fmt.Sprintf("the turn of %s ended: %s", str("role"), str("status")))
	case "delivery":
		head := fmt.Sprintf("%s delivers %s", str("role"), str("name"))
		if v := str("verdict"); v != "" {
			head += ": " + colorize(ansiBold, v)
		}
		return head + "\n" + indent(str("body"), "        ")
	case "attention":
		return colorize(ansiYellow, "attention: ") + str("reason")
	case "resolved":
		return "you chose: " + str("action")
	case "input_requested":
		return str("text")
	}
	return ""
}

func indent(s, prefix string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i, line := range lines {
		lines[i] = prefix + line
	}
	return strings.Join(lines, "\n")
}

func newRoomSayCmd(st *appState) *cobra.Command {
	return &cobra.Command{
		Use:   "say <identifier|id> <text>",
		Short: "Write a message in the room; the next agent turn receives it",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			ctx := cmd.Context()
			t, err := resolveTask(ctx, st.client, args[0])
			if err != nil {
				return err
			}
			body := map[string]string{"text": strings.Join(args[1:], " ")}
			if err := st.client.do(ctx, http.MethodPost, "/tasks/"+t.ID+"/room/messages", body, nil); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Sent to the room of %s\n", colorize(ansiBold, t.Identifier))
			return nil
		},
	}
}

func newRoomResolveCmd(st *appState) *cobra.Command {
	var verdict string
	cmd := &cobra.Command{
		Use:   "resolve <identifier|id> <retry|accept|skip|restart|cancel>",
		Short: "Decide for a run that needs a person",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			ctx := cmd.Context()
			t, err := resolveTask(ctx, st.client, args[0])
			if err != nil {
				return err
			}
			body := map[string]string{"action": args[1], "verdict": verdict}
			if err := st.client.do(ctx, http.MethodPost, "/tasks/"+t.ID+"/room/resolve", body, nil); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", colorize(ansiBold, t.Identifier), args[1])
			return nil
		},
	}
	cmd.Flags().StringVar(&verdict, "verdict", "", "with accept: the verdict of an incomplete delivery")
	return cmd
}

func newRoomSteerCmd(st *appState) *cobra.Command {
	var role string
	var interrupt, reopen bool
	cmd := &cobra.Command{
		Use:   "steer <identifier|id> <message>",
		Short: "Send a live steering message to a running worker (or interrupt/reopen its session)",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			ctx := cmd.Context()
			t, err := resolveTask(ctx, st.client, args[0])
			if err != nil {
				return err
			}
			var res struct {
				Status string `json:"status"`
			}
			body := map[string]any{
				"text":      strings.Join(args[1:], " "),
				"role":      role,
				"interrupt": interrupt,
				"reopen":    reopen,
			}
			if err := st.client.do(ctx, http.MethodPost, "/tasks/"+t.ID+"/room/steer", body, &res); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", colorize(ansiBold, t.Identifier), res.Status)
			return nil
		},
	}
	cmd.Flags().StringVar(&role, "role", "", "target handler role (defaults to active handler)")
	cmd.Flags().BoolVar(&interrupt, "interrupt", false, "cancel active turn and immediately restart in saved session")
	cmd.Flags().BoolVar(&reopen, "reopen", false, "reopen a parked/idle role session")
	return cmd
}

func newRoomReplyWorkerCmd(st *appState) *cobra.Command {
	var questionID, role string
	cmd := &cobra.Command{
		Use:   "reply-worker <identifier|id> <answer>",
		Short: "Answer a worker question and resume the waiting workflow step",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			ctx := cmd.Context()
			t, err := resolveTask(ctx, st.client, args[0])
			if err != nil {
				return err
			}
			body := map[string]string{"answer": strings.Join(args[1:], " ")}
			if questionID != "" {
				body["questionId"] = questionID
			}
			if role != "" {
				body["role"] = role
			}
			if err := st.client.do(ctx, http.MethodPost, "/tasks/"+t.ID+"/room/reply-worker", body, nil); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Replied to worker on %s\n", colorize(ansiBold, t.Identifier))
			return nil
		},
	}
	cmd.Flags().StringVar(&questionID, "question-id", "", "worker question id (required when multiple workers are waiting)")
	cmd.Flags().StringVar(&role, "role", "", "target worker role when disambiguating pending questions")
	return cmd
}

// newTaskMoveCmd moves a task to a state of its project, by the name of the
// state. A move can start or interrupt a workflow.
func newTaskMoveCmd(st *appState) *cobra.Command {
	var expectedVersion int64
	var force bool
	var reason string
	cmd := &cobra.Command{
		Use:   "move <identifier|id> <state>",
		Short: "Move a task to a state of its project (e.g. Todo, \"In Review\", Merging)",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			ctx := cmd.Context()
			t, err := resolveTask(ctx, st.client, args[0])
			if err != nil {
				return err
			}
			if t.ProjectID == nil {
				return fmt.Errorf("%s has no project, so it has no states: use `cotask task update --status`", t.Identifier)
			}
			want := strings.Join(args[1:], " ")
			var states []models.ProjectState
			if err := st.client.do(ctx, http.MethodGet, "/projects/"+*t.ProjectID+"/states", nil, &states); err != nil {
				return err
			}
			var names []string
			for _, s := range states {
				names = append(names, s.Name)
				if strings.EqualFold(s.Name, want) {
					body := map[string]any{"stateId": s.ID}
					if cmd.Flags().Changed("expected-version") {
						body["expectedVersion"] = expectedVersion
					}
					if force {
						body["force"] = true
					}
					if reason != "" {
						body["closeReason"] = reason
					}
					updated, err := st.client.UpdateTask(ctx, t.ID, body)
					if err != nil {
						return err
					}
					fmt.Fprintf(cmd.OutOrStdout(), "%s -> %s  %s\n", colorize(ansiBold, updated.Identifier), updated.State, renderRoomStatus(updated.RoomStatus))
					return nil
				}
			}
			return fmt.Errorf("the project has no state %q; its states are: %s", want, strings.Join(names, ", "))
		},
	}
	cmd.Flags().Int64Var(&expectedVersion, "expected-version", 0, "require current task version to match")
	cmd.Flags().BoolVar(&force, "force", false, "force close even with open blockers")
	cmd.Flags().StringVar(&reason, "reason", "", "reason when forcing close with open blockers")
	return cmd
}
