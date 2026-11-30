package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/gump/cotask/server/internal/models"
)

func newTaskWakeupCmd(st *appState) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "wakeup",
		Aliases: []string{"wakeups"},
		Short:   "Bring the owner of a task back to it at a time",
		Long: `A wakeup brings the owner of a task back to the task at a time, once or on a
cron until an end date, with an instruction. The task is the one of the turn
($COTASK_TASK_ID) when --task is not given. A wakeup ends with its task.`,
	}
	cmd.AddCommand(newWakeupCreateCmd(st), newWakeupListCmd(st), newWakeupCancelCmd(st))
	return cmd
}

// wakeupTask resolves --task, or the task of the turn.
func wakeupTask(ctx context.Context, c *Client, ref string) (*models.Task, error) {
	if ref == "" {
		ref = os.Getenv("COTASK_TASK_ID")
	}
	if ref == "" {
		return nil, fmt.Errorf("--task is required outside a turn of a task")
	}
	return resolveTask(ctx, c, ref)
}

// parseWakeupAt reads --at: a time as RFC 3339, "2006-01-02 15:04" or
// "15:04" (the next such time) in the zone.
func parseWakeupAt(s string, loc *time.Location, now time.Time) (time.Time, error) {
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if t, err := time.ParseInLocation("2006-01-02 15:04", s, loc); err == nil {
		return t, nil
	}
	if t, err := time.ParseInLocation("2006-01-02", s, loc); err == nil {
		return t, nil
	}
	if t, err := time.ParseInLocation("15:04", s, loc); err == nil {
		n := now.In(loc)
		at := time.Date(n.Year(), n.Month(), n.Day(), t.Hour(), t.Minute(), 0, 0, loc)
		if !at.After(now) {
			at = at.AddDate(0, 0, 1)
		}
		return at, nil
	}
	return time.Time{}, fmt.Errorf("cannot read the time %q; use 15:04, 2006-01-02 15:04 or RFC 3339", s)
}

func newWakeupCreateCmd(st *appState) *cobra.Command {
	var task, after, at, cron, until, zone, instruction, file string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Set a wakeup of a task",
		Example: `  cotask task wakeup create --after 2h --instruction "Check whether CI is green."
  cotask task wakeup create --task ENG-12 --at "2026-12-01 09:00" --tz Asia/Shanghai
  cotask task wakeup create --task ENG-12 --cron "0 9 * * 1-5" --until 2026-12-31 --instruction "Report the progress."`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			ctx := cmd.Context()
			loc, err := time.LoadLocation(zone)
			if err != nil {
				return fmt.Errorf("--tz: %w", err)
			}
			text, _, err := readInstructions(cmd, instruction, file)
			if err != nil {
				return err
			}
			body := map[string]any{"instruction": strings.TrimSpace(text), "timezone": zone}
			now := time.Now()
			set := 0
			if after != "" {
				d, err := time.ParseDuration(after)
				if err != nil || d <= 0 {
					return fmt.Errorf("--after takes a duration such as 30m or 2h")
				}
				body["at"] = now.Add(d)
				set++
			}
			if at != "" {
				t, err := parseWakeupAt(at, loc, now)
				if err != nil {
					return err
				}
				body["at"] = t
				set++
			}
			if cron != "" {
				if until == "" {
					return fmt.Errorf("--cron needs --until")
				}
				end, err := parseWakeupAt(until, loc, now)
				if err != nil {
					return err
				}
				if !strings.Contains(until, ":") {
					end = end.Add(24*time.Hour - time.Second) // the whole last day
				}
				body["cron"], body["until"] = cron, end
				set++
			}
			if set != 1 {
				return fmt.Errorf("give one of --after, --at or --cron")
			}
			t, err := wakeupTask(ctx, st.client, task)
			if err != nil {
				return err
			}
			var w models.Wakeup
			if err := st.client.do(ctx, http.MethodPost, "/tasks/"+t.ID+"/wakeups", body, &w); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Set wakeup %s of %s; next %s\n", w.ID, t.Identifier, formatTime(w.NextRunAt))
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&task, "task", "", "task (identifier or id; default: the task of the turn)")
	f.StringVar(&after, "after", "", "fire once after a duration, e.g. 30m, 2h")
	f.StringVar(&at, "at", "", `fire once at a time: "15:04", "2006-01-02 15:04" or RFC 3339`)
	f.StringVar(&cron, "cron", "", `fire on a cron expression, e.g. "0 9 * * 1-5" (needs --until)`)
	f.StringVar(&until, "until", "", `the end date of a cron wakeup: "2006-01-02" or "2006-01-02 15:04"`)
	f.StringVar(&zone, "tz", localZone(), "IANA time zone of --at, --cron and --until")
	f.StringVar(&instruction, "instruction", "", "what the owner does when it wakes up")
	f.StringVar(&file, "instruction-file", "", `read the instruction from a file ("-" for the standard input)`)
	return cmd
}

func newWakeupListCmd(st *appState) *cobra.Command {
	var task string
	var all, asJSON bool
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List the wakeups of a task",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			ctx := cmd.Context()
			t, err := wakeupTask(ctx, st.client, task)
			if err != nil {
				return err
			}
			path := "/tasks/" + t.ID + "/wakeups"
			if all {
				path += "?all=true"
			}
			var list []models.Wakeup
			if err := st.client.do(ctx, http.MethodGet, path, nil, &list); err != nil {
				return err
			}
			if asJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(list)
			}
			if len(list) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No wakeups.")
				return nil
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tSTATUS\tNEXT\tWHEN\tBY\tINSTRUCTION")
			for _, w := range list {
				when := "once"
				if w.Cron != "" {
					when = fmt.Sprintf("%s (%s) until %s", w.Cron, w.Timezone, formatTime(w.Until))
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", w.ID, w.Status, formatTime(w.NextRunAt), when, w.CreatedRole, firstLineOf(w.Instruction, 60))
			}
			return tw.Flush()
		},
	}
	cmd.Flags().StringVar(&task, "task", "", "task (identifier or id; default: the task of the turn)")
	cmd.Flags().BoolVar(&all, "all", false, "also list the wakeups that fired or were canceled")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return cmd
}

func newWakeupCancelCmd(st *appState) *cobra.Command {
	var task string
	cmd := &cobra.Command{
		Use:     "cancel <wakeup-id>",
		Aliases: []string{"delete", "rm"},
		Short:   "Cancel a wakeup of a task",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			ctx := cmd.Context()
			t, err := wakeupTask(ctx, st.client, task)
			if err != nil {
				return err
			}
			var w models.Wakeup
			if err := st.client.do(ctx, http.MethodDelete, "/tasks/"+t.ID+"/wakeups/"+args[0], nil, &w); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Wakeup %s is %s\n", w.ID, w.Status)
			return nil
		},
	}
	cmd.Flags().StringVar(&task, "task", "", "task (identifier or id; default: the task of the turn)")
	return cmd
}

func firstLineOf(s string, max int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if r := []rune(s); len(r) > max {
		s = string(r[:max]) + "…"
	}
	return s
}
