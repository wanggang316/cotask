package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/gump/cotask/server/internal/models"
)

func newScheduleCmd(st *appState) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "schedule",
		Aliases: []string{"schedules"},
		Short:   "Manage the schedules of the projects: work that starts at set times",
		Long: `A schedule of a project starts work at the times of its cron triggers.
Each run creates a task in the project; the state table of the project decides
who works on it. A run_only schedule creates no task: each run wakes the bot of
the project with the instructions.`,
	}
	cmd.AddCommand(
		newScheduleListCmd(st),
		newScheduleShowCmd(st),
		newScheduleCreateCmd(st),
		newScheduleUpdateCmd(st),
		newScheduleStatusCmd(st, "pause", models.SchedulePaused, "Pause a schedule"),
		newScheduleStatusCmd(st, "resume", models.ScheduleActive, "Resume a paused schedule"),
		newScheduleArchiveCmd(st),
		newScheduleRunCmd(st),
		newScheduleRunsCmd(st),
		newSchedulePreviewCmd(st),
	)
	return cmd
}

// localZone is the IANA name of the time zone of this computer, or UTC.
func localZone() string {
	if tz := os.Getenv("TZ"); tz != "" {
		return tz
	}
	if name := time.Local.String(); name != "" && name != "Local" {
		return name
	}
	return "UTC"
}

func (c *Client) listSchedules(ctx context.Context, projectID string, all bool) ([]models.Schedule, error) {
	q := url.Values{}
	if projectID != "" {
		q.Set("projectId", projectID)
	}
	if all {
		q.Set("archived", "true")
	}
	var out []models.Schedule
	path := "/schedules"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	return out, c.do(ctx, http.MethodGet, path, nil, &out)
}

// resolveScheduleID finds a schedule by its id or its name.
func resolveScheduleID(ctx context.Context, c *Client, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	list, err := c.listSchedules(ctx, "", true)
	if err != nil {
		return "", err
	}
	for _, s := range list {
		if s.ID == ref {
			return s.ID, nil
		}
	}
	var found []models.Schedule
	for _, s := range list {
		if strings.EqualFold(s.Name, ref) && s.Status != models.ScheduleArchived {
			found = append(found, s)
		}
	}
	switch len(found) {
	case 1:
		return found[0].ID, nil
	case 0:
		return "", fmt.Errorf("no schedule matching %q (by id or name)", ref)
	}
	return "", fmt.Errorf("%d schedules are named %q; use the id", len(found), ref)
}

// readInstructions returns the text of --instructions, or the content of
// --instructions-file ("-" is the standard input).
func readInstructions(cmd *cobra.Command, text, file string) (string, bool, error) {
	if file != "" {
		var b []byte
		var err error
		if file == "-" {
			b, err = io.ReadAll(cmd.InOrStdin())
		} else {
			b, err = os.ReadFile(file)
		}
		if err != nil {
			return "", false, err
		}
		return string(b), true, nil
	}
	return text, cmd.Flags().Changed("instructions"), nil
}

// resolveStateID finds a state of the project by its name.
func resolveStateID(ctx context.Context, c *Client, projectID, name string) (string, error) {
	var states []models.ProjectState
	if err := c.do(ctx, http.MethodGet, "/projects/"+projectID+"/states", nil, &states); err != nil {
		return "", err
	}
	names := make([]string, 0, len(states))
	for _, s := range states {
		if strings.EqualFold(s.Name, name) || s.ID == name {
			return s.ID, nil
		}
		names = append(names, s.Name)
	}
	return "", fmt.Errorf("the project has no state %q; its states are: %s", name, strings.Join(names, ", "))
}

// resolveAgentID finds an agent of the team by id or name.
func resolveAgentID(ctx context.Context, c *Client, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", nil
	}
	var agents []models.Agent
	if err := c.do(ctx, http.MethodGet, "/agents", nil, &agents); err != nil {
		return "", err
	}
	for _, ag := range agents {
		if ag.ID == ref {
			return ag.ID, nil
		}
	}
	var matched []models.Agent
	for _, ag := range agents {
		if strings.EqualFold(ag.Name, ref) && ag.ArchivedAt == nil {
			matched = append(matched, ag)
		}
	}
	switch len(matched) {
	case 1:
		return matched[0].ID, nil
	case 0:
		return "", fmt.Errorf("no agent matching %q (by id or name)", ref)
	default:
		return "", fmt.Errorf("%d agents are named %q; use the id", len(matched), ref)
	}
}

func triggerBodies(crons []string, zone string) []map[string]any {
	out := make([]map[string]any, 0, len(crons))
	for _, c := range crons {
		out = append(out, map[string]any{"cron": c, "timezone": zone})
	}
	return out
}

func formatTime(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04")
}

func describeTriggers(s models.Schedule) string {
	parts := make([]string, 0, len(s.Triggers))
	for _, t := range s.Triggers {
		p := fmt.Sprintf("%s (%s)", t.Cron, t.Timezone)
		if !t.Enabled {
			p += " off"
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, ", ")
}

func lastRunText(r *models.ScheduleRun) string {
	if r == nil {
		return "-"
	}
	s := r.Status
	if r.TaskIdentifier != "" {
		s += " " + r.TaskIdentifier
	}
	return s
}

func newScheduleListCmd(st *appState) *cobra.Command {
	var project string
	var all bool
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List the schedules of the team",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			ctx := cmd.Context()
			projectID, err := resolveProjectID(ctx, st.client, project)
			if err != nil {
				return err
			}
			list, err := st.client.listSchedules(ctx, projectID, all)
			if err != nil {
				return err
			}
			if len(list) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No schedules.")
				return nil
			}
			projects, err := st.client.ListProjects(ctx, true)
			if err != nil {
				return err
			}
			keys := projectKeyByID(projects)
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, header("ID\tPROJECT\tNAME\tSTATUS\tTRIGGERS\tNEXT RUN\tLAST RUN"))
			for _, s := range list {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", s.ID, keys[s.ProjectID], truncate(s.Name, 40), s.Status,
					describeTriggers(s), formatTime(s.NextRunAt), lastRunText(s.LastRun))
			}
			return tw.Flush()
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "only the schedules of this project (key, name or id)")
	cmd.Flags().BoolVar(&all, "all", false, "include archived schedules")
	return cmd
}

func newScheduleShowCmd(st *appState) *cobra.Command {
	return &cobra.Command{
		Use:   "show <schedule>",
		Short: "Show a schedule and its last runs",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			ctx := cmd.Context()
			id, err := resolveScheduleID(ctx, st.client, args[0])
			if err != nil {
				return err
			}
			var s models.Schedule
			if err := st.client.do(ctx, http.MethodGet, "/schedules/"+id, nil, &s); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "%s  %s\n", s.Name, header(s.ID))
			fmt.Fprintf(out, "Status:   %s", s.Status)
			if s.PausedReason != "" {
				fmt.Fprintf(out, " (%s)", s.PausedReason)
			}
			fmt.Fprintln(out)
			fmt.Fprintf(out, "Next run: %s\n", formatTime(s.NextRunAt))
			for _, t := range s.Triggers {
				state := "on"
				if !t.Enabled {
					state = "off"
				}
				fmt.Fprintf(out, "Trigger:  %s  %s  %s\n", t.Cron, t.Timezone, state)
			}
			if s.TitleTemplate != "" {
				fmt.Fprintf(out, "Title:    %s\n", s.TitleTemplate)
			}
			if strings.TrimSpace(s.Instructions) != "" {
				fmt.Fprintf(out, "\n%s\n", strings.TrimSpace(s.Instructions))
			}
			return printRuns(cmd, st, id, 5)
		},
	}
}

func printRuns(cmd *cobra.Command, st *appState, id string, limit int) error {
	var runs []models.ScheduleRun
	if err := st.client.do(cmd.Context(), http.MethodGet, fmt.Sprintf("/schedules/%s/runs?limit=%d", id, limit), nil, &runs); err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if len(runs) == 0 {
		fmt.Fprintln(out, "\nNo runs yet.")
		return nil
	}
	fmt.Fprintln(out)
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, header("WHEN\tSOURCE\tSTATUS\tTASK\tREASON"))
	for _, r := range runs {
		when := r.CreatedAt
		if r.PlannedAt != nil {
			when = *r.PlannedAt
		}
		task := r.TaskIdentifier
		if task == "" {
			task = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", formatTime(&when), r.Source, r.Status, task, r.Reason)
	}
	return tw.Flush()
}

func triggerPresetToCron(trigger, hhmm, day string) (string, error) {
	t := strings.ToLower(strings.TrimSpace(trigger))
	hour, minute := 9, 0
	if strings.TrimSpace(hhmm) != "" {
		parts := strings.Split(strings.TrimSpace(hhmm), ":")
		if len(parts) != 2 {
			return "", fmt.Errorf("--time must be HH:MM (e.g. 09:00)")
		}
		var h, m int
		if _, err := fmt.Sscanf(parts[0], "%d", &h); err != nil || h < 0 || h > 23 {
			return "", fmt.Errorf("invalid hour in --time %q", hhmm)
		}
		if _, err := fmt.Sscanf(parts[1], "%d", &m); err != nil || m < 0 || m > 59 {
			return "", fmt.Errorf("invalid minute in --time %q", hhmm)
		}
		hour, minute = h, m
	}
	switch t {
	case "hourly":
		return fmt.Sprintf("%d * * * *", minute), nil
	case "daily":
		return fmt.Sprintf("%d %d * * *", minute, hour), nil
	case "weekdays":
		return fmt.Sprintf("%d %d * * 1-5", minute, hour), nil
	case "weekly":
		dow := "1"
		switch strings.ToLower(strings.TrimSpace(day)) {
		case "", "mon", "monday", "1":
			dow = "1"
		case "tue", "tuesday", "2":
			dow = "2"
		case "wed", "wednesday", "3":
			dow = "3"
		case "thu", "thursday", "4":
			dow = "4"
		case "fri", "friday", "5":
			dow = "5"
		case "sat", "saturday", "6":
			dow = "6"
		case "sun", "sunday", "0", "7":
			dow = "0"
		default:
			return "", fmt.Errorf("invalid --day %q (use mon..sun)", day)
		}
		return fmt.Sprintf("%d %d * * %s", minute, hour, dow), nil
	default:
		return "", fmt.Errorf("invalid --trigger %q (use hourly, daily, weekdays, or weekly)", trigger)
	}
}

func newScheduleCreateCmd(st *appState) *cobra.Command {
	var project, name, instructions, file, zone, state, title, mode, agent string
	var trigger, atTime, day, precheck, runsIn, resultsTo string
	var precheckTimeout int
	var crons []string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a schedule",
		Example: `  cotask schedule create --project ENG --name "Weekly report" \
    --trigger weekly --day mon --time 09:00 --tz Asia/Shanghai --instructions-file weekly.md`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			if trigger != "" {
				c, err := triggerPresetToCron(trigger, atTime, day)
				if err != nil {
					return err
				}
				crons = append(crons, c)
			}
			if project == "" || strings.TrimSpace(name) == "" || len(crons) == 0 {
				return fmt.Errorf("--project, --name and --cron (or --trigger) are required")
			}
			ctx := cmd.Context()
			projectID, err := resolveProjectID(ctx, st.client, project)
			if err != nil {
				return err
			}
			text, _, err := readInstructions(cmd, instructions, file)
			if err != nil {
				return err
			}
			body := map[string]any{
				"projectId": projectID, "name": name, "instructions": text, "titleTemplate": title,
				"mode": mode, "triggers": triggerBodies(crons, zone),
			}
			if strings.TrimSpace(agent) != "" {
				aid, err := resolveAgentID(ctx, st.client, agent)
				if err != nil {
					return err
				}
				body["agentId"] = aid
			}
			if precheck != "" {
				body["precheckCmd"] = precheck
			}
			if cmd.Flags().Changed("precheck-timeout") {
				body["precheckTimeoutSec"] = precheckTimeout
			}
			if runsIn != "" {
				body["runsIn"] = runsIn
			}
			if resultsTo != "" {
				body["resultsTo"] = resultsTo
			}
			if state != "" {
				sid, err := resolveStateID(ctx, st.client, projectID, state)
				if err != nil {
					return err
				}
				body["initialStateId"] = sid
			}
			s, err := st.client.writeSchedule(ctx, cmd.OutOrStdout(), http.MethodPost, "/schedules", body)
			if err != nil || s == nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Created schedule %s (%s); next run %s\n", s.Name, s.ID, formatTime(s.NextRunAt))
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&project, "project", "", "project (key, name or id; required)")
	f.StringVar(&name, "name", "", "name of the schedule (required)")
	f.StringArrayVar(&crons, "cron", nil, `cron expression, e.g. "0 9 * * 1-5" (repeat for more triggers)`)
	f.StringVar(&trigger, "trigger", "", "preset trigger: hourly, daily, weekdays, or weekly")
	f.StringVar(&atTime, "time", "09:00", "HH:MM time for --trigger preset")
	f.StringVar(&day, "day", "mon", "weekday (mon..sun) for --trigger weekly")
	f.StringVar(&zone, "tz", localZone(), "IANA time zone of the triggers")
	f.StringVar(&instructions, "instructions", "", "what to do, in Markdown; the description of each task")
	f.StringVar(&file, "instructions-file", "", `read the instructions from a file ("-" for the standard input)`)
	f.StringVar(&state, "state", "", "state of the created tasks, by name (default: the first todo state)")
	f.StringVar(&title, "title", "", "title of the created tasks; can use {{name}}, {{date}}, {{time}} (default: {{name}} · {{date}})")
	f.StringVar(&mode, "mode", models.ScheduleCreateTask, "create_task: each run creates a task; run_only: each run wakes the bot of the project with the instructions, without a task")
	f.StringVar(&agent, "agent", "", "owned runtime agent (id or name; required for shell --precheck)")
	f.StringVar(&precheck, "precheck", "", "optional precheck gate (builtin:has_open_tasks, builtin:has_open_prs, builtin:has_stale_tasks, or shell command)")
	f.IntVar(&precheckTimeout, "precheck-timeout", 30, "precheck timeout in seconds (1-300)")
	f.StringVar(&runsIn, "runs-in", "channel", "where a run_only turn runs: channel or new")
	f.StringVar(&resultsTo, "results-to", "channel", "where a run_only turn reports: channel or quiet")
	return cmd
}

func newScheduleUpdateCmd(st *appState) *cobra.Command {
	var name, instructions, file, zone, state, title, agent string
	var trigger, atTime, day, precheck, runsIn, resultsTo string
	var precheckTimeout int
	var crons []string
	cmd := &cobra.Command{
		Use:   "update <schedule>",
		Short: "Change a schedule; --cron or --trigger replaces all its triggers",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			ctx := cmd.Context()
			id, err := resolveScheduleID(ctx, st.client, args[0])
			if err != nil {
				return err
			}
			if trigger != "" {
				c, err := triggerPresetToCron(trigger, atTime, day)
				if err != nil {
					return err
				}
				crons = append(crons, c)
			}
			body := map[string]any{}
			if cmd.Flags().Changed("name") {
				body["name"] = name
			}
			if text, changed, err := readInstructions(cmd, instructions, file); err != nil {
				return err
			} else if changed {
				body["instructions"] = text
			}
			if cmd.Flags().Changed("title") {
				body["titleTemplate"] = title
			}
			if cmd.Flags().Changed("agent") {
				if strings.TrimSpace(agent) == "" {
					body["agentId"] = nil
				} else {
					aid, err := resolveAgentID(ctx, st.client, agent)
					if err != nil {
						return err
					}
					body["agentId"] = aid
				}
			}
			if cmd.Flags().Changed("precheck") {
				body["precheckCmd"] = precheck
			}
			if cmd.Flags().Changed("precheck-timeout") {
				body["precheckTimeoutSec"] = precheckTimeout
			}
			if cmd.Flags().Changed("runs-in") {
				body["runsIn"] = runsIn
			}
			if cmd.Flags().Changed("results-to") {
				body["resultsTo"] = resultsTo
			}
			if len(crons) > 0 {
				body["triggers"] = triggerBodies(crons, zone)
			}
			if cmd.Flags().Changed("state") {
				if state == "" {
					body["initialStateId"] = nil
				} else {
					var s models.Schedule
					if err := st.client.do(ctx, http.MethodGet, "/schedules/"+id, nil, &s); err != nil {
						return err
					}
					sid, err := resolveStateID(ctx, st.client, s.ProjectID, state)
					if err != nil {
						return err
					}
					body["initialStateId"] = sid
				}
			}
			if len(body) == 0 {
				return fmt.Errorf("nothing to change; see --help")
			}
			s, err := st.client.writeSchedule(ctx, cmd.OutOrStdout(), http.MethodPatch, "/schedules/"+id, body)
			if err != nil || s == nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Updated schedule %s; next run %s\n", s.Name, formatTime(s.NextRunAt))
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&name, "name", "", "new name")
	f.StringArrayVar(&crons, "cron", nil, "new cron expressions; they replace all the triggers")
	f.StringVar(&trigger, "trigger", "", "preset trigger: hourly, daily, weekdays, or weekly")
	f.StringVar(&atTime, "time", "09:00", "HH:MM time for --trigger preset")
	f.StringVar(&day, "day", "mon", "weekday (mon..sun) for --trigger weekly")
	f.StringVar(&zone, "tz", localZone(), "IANA time zone of the new triggers")
	f.StringVar(&instructions, "instructions", "", "new instructions")
	f.StringVar(&file, "instructions-file", "", `read the new instructions from a file ("-" for the standard input)`)
	f.StringVar(&state, "state", "", `state of the created tasks, by name ("" for the first todo state)`)
	f.StringVar(&title, "title", "", "new title template")
	f.StringVar(&agent, "agent", "", `owned runtime agent (id or name; "" clears)`)
	f.StringVar(&precheck, "precheck", "", "precheck gate (empty string clears)")
	f.IntVar(&precheckTimeout, "precheck-timeout", 30, "precheck timeout in seconds (1-300)")
	f.StringVar(&runsIn, "runs-in", "", "where a run_only turn runs: channel or new")
	f.StringVar(&resultsTo, "results-to", "", "where a run_only turn reports: channel or quiet")
	return cmd
}

func newScheduleStatusCmd(st *appState, use, status, short string) *cobra.Command {
	return &cobra.Command{
		Use:   use + " <schedule>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			ctx := cmd.Context()
			id, err := resolveScheduleID(ctx, st.client, args[0])
			if err != nil {
				return err
			}
			s, err := st.client.writeSchedule(ctx, cmd.OutOrStdout(), http.MethodPatch, "/schedules/"+id, map[string]any{"status": status})
			if err != nil || s == nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Schedule %s is %s; next run %s\n", s.Name, s.Status, formatTime(s.NextRunAt))
			return nil
		},
	}
}

func newScheduleArchiveCmd(st *appState) *cobra.Command {
	return &cobra.Command{
		Use:     "archive <schedule>",
		Aliases: []string{"delete", "rm"},
		Short:   "Archive a schedule: it stops, and its runs stay",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			ctx := cmd.Context()
			id, err := resolveScheduleID(ctx, st.client, args[0])
			if err != nil {
				return err
			}
			if err := st.client.do(ctx, http.MethodDelete, "/schedules/"+id, nil, nil); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Archived the schedule.")
			return nil
		},
	}
}

func newScheduleRunCmd(st *appState) *cobra.Command {
	return &cobra.Command{
		Use:   "run <schedule>",
		Short: "Run a schedule now",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			ctx := cmd.Context()
			id, err := resolveScheduleID(ctx, st.client, args[0])
			if err != nil {
				return err
			}
			var r models.ScheduleRun
			if err := st.client.do(ctx, http.MethodPost, "/schedules/"+id+"/run", nil, &r); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			switch {
			case r.TaskIdentifier != "":
				fmt.Fprintf(out, "Started: created %s\n", r.TaskIdentifier)
			case r.Reason != "":
				fmt.Fprintf(out, "The run is %s: %s\n", r.Status, r.Reason)
			default:
				fmt.Fprintf(out, "The run is %s\n", r.Status)
			}
			return nil
		},
	}
}

func newScheduleRunsCmd(st *appState) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "runs <schedule>",
		Short: "List the last runs of a schedule",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			id, err := resolveScheduleID(cmd.Context(), st.client, args[0])
			if err != nil {
				return err
			}
			return printRuns(cmd, st, id, limit)
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 20, "how many runs")
	return cmd
}

func newSchedulePreviewCmd(st *appState) *cobra.Command {
	var expr, zone string
	var count int
	cmd := &cobra.Command{
		Use:   "preview",
		Short: "Show the next run times of a cron expression",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			q := url.Values{"cron": {expr}, "timezone": {zone}, "count": {fmt.Sprint(count)}}
			var out struct {
				Times []time.Time `json:"times"`
			}
			if err := st.client.do(cmd.Context(), http.MethodGet, "/schedules/preview?"+q.Encode(), nil, &out); err != nil {
				return err
			}
			loc, err := time.LoadLocation(zone)
			if err != nil {
				loc = time.UTC
			}
			for _, t := range out.Times {
				fmt.Fprintln(cmd.OutOrStdout(), t.In(loc).Format("Mon 2006-01-02 15:04 MST"))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&expr, "cron", "", "cron expression (required)")
	cmd.Flags().StringVar(&zone, "tz", localZone(), "IANA time zone")
	cmd.Flags().IntVar(&count, "count", 5, "how many times")
	return cmd
}

// writeSchedule creates or changes a schedule. For the bot of a project the
// server records the change as a proposal instead: writeSchedule then prints
// the proposal and returns no schedule.
func (c *Client) writeSchedule(ctx context.Context, out io.Writer, method, path string, body any) (*models.Schedule, error) {
	var raw json.RawMessage
	if err := c.do(ctx, method, path, body, &raw); err != nil {
		return nil, err
	}
	var proposed struct {
		Status   string `json:"status"`
		Proposal int64  `json:"proposal"`
		Message  string `json:"message"`
	}
	if json.Unmarshal(raw, &proposed) == nil && proposed.Status == "proposed" {
		fmt.Fprintf(out, "Proposed (proposal %d). %s\n", proposed.Proposal, proposed.Message)
		return nil, nil
	}
	var s models.Schedule
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("decode the schedule: %w", err)
	}
	return &s, nil
}
