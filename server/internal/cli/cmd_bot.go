package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/gump/cotask/server/internal/models"
)

func newBotCmd(st *appState) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "bot",
		Short: "Manage a project bot's charter, settings, memory, chats, work, and waits",
	}
	cmd.AddCommand(
		newBotListCmd(st),
		newBotCharterCmd(st),
		newBotSetCmd(st),
		newBotMemoryCmd(st),
		newBotWaitCmd(st),
		newBotWorkCmd(st),
		newBotChatsCmd(st),
		newBotNewChatCmd(st),
		newBotLeaveThreadCmd(st),
		newBotLookAroundCmd(st),
		newBotSuggestionsCmd(st),
	)
	return cmd
}

func resolveBotProject(ctx context.Context, c *Client, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		ref = strings.TrimSpace(os.Getenv("COTASK_PROJECT"))
	}
	if ref == "" {
		return "", fmt.Errorf("--project is required outside a bot turn")
	}
	return resolveProjectID(ctx, c, ref)
}

func newBotCharterCmd(st *appState) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "charter",
		Short: "Show or update a project bot's charter",
	}
	cmd.AddCommand(newBotCharterShowCmd(st), newBotCharterSetCmd(st))
	return cmd
}

func newBotCharterShowCmd(st *appState) *cobra.Command {
	var project string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "show",
		Short: "Show the charter of a project's bot",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			var ch models.BotCharter
			if err := st.client.do(cmd.Context(), http.MethodGet, "/projects/"+pid+"/bot/charter", nil, &ch); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(ch)
			}
			fmt.Fprintf(out, "Version:    %d\n", ch.Version)
			fmt.Fprintf(out, "Onboarding: %s\n", ch.OnboardingState)
			fmt.Fprintf(out, "Purpose:    %s\n", dashIfEmpty(ch.Purpose))
			if ch.HowIWork != "" {
				fmt.Fprintf(out, "\n## How I work\n%s\n", ch.HowIWork)
			}
			if ch.NeverRules != "" {
				fmt.Fprintf(out, "\n## Never\n%s\n", ch.NeverRules)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return cmd
}

func newBotCharterSetCmd(st *appState) *cobra.Command {
	var project, purpose, howIWork, howFile, neverRules, neverFile string
	var trustedLogins []string
	cmd := &cobra.Command{
		Use:   "set",
		Short: "Update a project bot's charter (changes to --never or --trusted-github become a proposal for bots)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			body := map[string]any{}
			if cmd.Flags().Changed("purpose") {
				body["purpose"] = purpose
			}
			if howFile != "" {
				txt, err := readTextArg(cmd, howFile)
				if err != nil {
					return err
				}
				body["howIWork"] = txt
			} else if cmd.Flags().Changed("how-i-work") {
				body["howIWork"] = howIWork
			}
			if neverFile != "" {
				txt, err := readTextArg(cmd, neverFile)
				if err != nil {
					return err
				}
				body["neverRules"] = txt
			} else if cmd.Flags().Changed("never") {
				body["neverRules"] = neverRules
			}
			if cmd.Flags().Changed("trusted-github") {
				body["trustedGithubLogins"] = trustedLogins
			}
			if len(body) == 0 {
				return fmt.Errorf("nothing to change: pass --purpose, --how-i-work, --never, or --trusted-github")
			}
			return st.client.change(cmd.Context(), cmd.OutOrStdout(), http.MethodPatch, "/projects/"+pid+"/bot/charter", body,
				"Updated the bot charter.")
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	cmd.Flags().StringVar(&purpose, "purpose", "", "one-sentence purpose of the bot")
	cmd.Flags().StringVar(&howIWork, "how-i-work", "", "standing operating habits")
	cmd.Flags().StringVar(&howFile, "how-i-work-file", "", "read how-i-work text from a file or - for stdin")
	cmd.Flags().StringVar(&neverRules, "never", "", "hard safety guardrails")
	cmd.Flags().StringVar(&neverFile, "never-file", "", "read never guardrails from a file or - for stdin")
	cmd.Flags().StringSliceVar(&trustedLogins, "trusted-github", nil, "trusted GitHub usernames allowed to trigger watch-pr fixes")
	return cmd
}

func newBotMemoryCmd(st *appState) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "memory",
		Short: "Read, remember, forget, and search durable project bot memory",
	}
	cmd.AddCommand(
		newBotMemoryListCmd(st),
		newBotMemoryRememberCmd(st),
		newBotMemoryForgetCmd(st),
		newBotMemoryTopicCmd(st),
		newBotMemorySearchCmd(st),
	)
	return cmd
}

func newBotMemoryListCmd(st *appState) *cobra.Command {
	var project string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List durable facts and topic notes for a project bot",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			var snap models.BotMemorySnapshot
			if err := st.client.do(cmd.Context(), http.MethodGet, "/projects/"+pid+"/bot/memory", nil, &snap); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(snap)
			}
			fmt.Fprintf(out, "Memory v%d (%d facts, %d topics)\n", snap.Version, len(snap.Facts), len(snap.Topics))
			if len(snap.Facts) > 0 {
				fmt.Fprintln(out, "\nFacts:")
				tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
				for _, f := range snap.Facts {
					fmt.Fprintf(tw, "%s\t%s\t%s\n", f.CreatedAt.UTC().Format("2006-01-02"), f.ID, f.Content)
				}
				_ = tw.Flush()
			}
			if len(snap.Topics) > 0 {
				fmt.Fprintln(out, "\nTopics:")
				tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
				for _, t := range snap.Topics {
					fmt.Fprintf(tw, "%s\t%s\n", t.Slug, t.Title)
				}
				_ = tw.Flush()
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return cmd
}

func newBotMemoryRememberCmd(st *appState) *cobra.Command {
	var project, source string
	cmd := &cobra.Command{
		Use:   "remember <fact>",
		Short: "Store one dated durable fact in project bot memory",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			var fact models.BotMemoryFact
			body := map[string]any{"content": args[0], "sourceRef": source}
			if err := st.client.do(cmd.Context(), http.MethodPost, "/projects/"+pid+"/bot/memory/facts", body, &fact); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Remembered %s: %s\n", fact.ID, fact.Content)
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	cmd.Flags().StringVar(&source, "source", "", "optional source reference")
	return cmd
}

func newBotMemoryForgetCmd(st *appState) *cobra.Command {
	var project, replace string
	cmd := &cobra.Command{
		Use:   "forget <fact-id>",
		Short: "Forget a stale fact (optionally replacing it atomically)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			var resp map[string]any
			body := map[string]any{}
			if strings.TrimSpace(replace) != "" {
				body["replaceWith"] = replace
			}
			if err := st.client.do(cmd.Context(), http.MethodDelete, "/projects/"+pid+"/bot/memory/facts/"+url.PathEscape(args[0]), body, &resp); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Forgot %s.\n", args[0])
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	cmd.Flags().StringVar(&replace, "replace", "", "optional replacement fact")
	return cmd
}

func newBotMemoryTopicCmd(st *appState) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "topic",
		Short: "Read, write, or delete a durable topic note",
	}
	var project, title, content, file string
	getCmd := &cobra.Command{
		Use:   "get <slug>",
		Short: "Read one topic note",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			var topic models.BotMemoryTopic
			if err := st.client.do(cmd.Context(), http.MethodGet, "/projects/"+pid+"/bot/memory/topics/"+url.PathEscape(args[0]), nil, &topic); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "# %s (%s)\n\n%s\n", topic.Title, topic.Slug, topic.Content)
			return nil
		},
	}
	getCmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")

	var setProject string
	setCmd := &cobra.Command{
		Use:   "set <slug>",
		Short: "Create or update a topic note",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, setProject)
			if err != nil {
				return err
			}
			bodyText := content
			if file != "" {
				bodyText, err = readTextArg(cmd, file)
				if err != nil {
					return err
				}
			}
			var topic models.BotMemoryTopic
			if err := st.client.do(cmd.Context(), http.MethodPut, "/projects/"+pid+"/bot/memory/topics/"+url.PathEscape(args[0]),
				map[string]any{"title": title, "content": bodyText}, &topic); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Saved topic %s (%s).\n", topic.Slug, topic.Title)
			return nil
		},
	}
	setCmd.Flags().StringVar(&setProject, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	setCmd.Flags().StringVar(&title, "title", "", "topic title")
	setCmd.Flags().StringVar(&content, "content", "", "topic Markdown content")
	setCmd.Flags().StringVar(&file, "file", "", "read content from a file or - for stdin")

	var rmProject string
	rmCmd := &cobra.Command{
		Use:   "rm <slug>",
		Short: "Delete a topic note",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, rmProject)
			if err != nil {
				return err
			}
			if err := st.client.do(cmd.Context(), http.MethodDelete, "/projects/"+pid+"/bot/memory/topics/"+url.PathEscape(args[0]), nil, nil); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Removed topic %s.\n", args[0])
			return nil
		},
	}
	rmCmd.Flags().StringVar(&rmProject, "project", "", "project key or id (defaults to $COTASK_PROJECT)")

	cmd.AddCommand(getCmd, setCmd, rmCmd)
	return cmd
}

func newBotMemorySearchCmd(st *appState) *cobra.Command {
	var project string
	var limit int
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Search durable memory and closed project tasks",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			q := url.Values{}
			q.Set("q", args[0])
			if limit > 0 {
				q.Set("limit", strconv.Itoa(limit))
			}
			var snap models.BotMemorySnapshot
			if err := st.client.do(cmd.Context(), http.MethodGet, "/projects/"+pid+"/bot/memory?"+q.Encode(), nil, &snap); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(snap.Matches)
			}
			if len(snap.Matches) == 0 {
				fmt.Fprintln(out, "No matches found.")
				return nil
			}
			tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			for _, m := range snap.Matches {
				fmt.Fprintf(tw, "%s\t%s\t%s\n", m.Kind, m.Ref, m.Snippet)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	cmd.Flags().IntVar(&limit, "limit", 20, "maximum results (up to 20)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return cmd
}

func newBotWaitCmd(st *appState) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "wait",
		Aliases: []string{"waits"},
		Short:   "Manage one-shot event-driven waits for a project bot",
	}
	cmd.AddCommand(newBotWaitCreateCmd(st), newBotWaitListCmd(st), newBotWaitCancelCmd(st))
	return cmd
}

func newBotWaitCreateCmd(st *appState) *cobra.Command {
	var project, eventPattern, instruction, by, taskRef string
	var filters []string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a one-shot wait for a project or task event",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			if strings.TrimSpace(eventPattern) == "" {
				return fmt.Errorf("--on <event-pattern> is required")
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			fmap := map[string]string{}
			for _, kv := range filters {
				if k, v, ok := strings.Cut(kv, "="); ok {
					fmap[strings.TrimSpace(k)] = strings.TrimSpace(v)
				}
			}
			body := map[string]any{
				"eventPattern": eventPattern,
				"instruction":  instruction,
			}
			if len(fmap) > 0 {
				body["filter"] = fmap
			}
			if strings.TrimSpace(by) != "" {
				body["deadlineAt"] = strings.TrimSpace(by)
			}
			if strings.TrimSpace(taskRef) != "" {
				body["taskId"] = strings.TrimSpace(taskRef)
			}
			var w models.EventWait
			if err := st.client.do(cmd.Context(), http.MethodPost, "/projects/"+pid+"/bot/waits", body, &w); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Created wait %s on %s\n", w.ID, w.EventPattern)
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	cmd.Flags().StringVar(&eventPattern, "on", "", "event pattern, e.g. pr.ci_finished or workflow.finished[conclusion=failure]")
	cmd.Flags().StringSliceVar(&filters, "filter", nil, "attribute filter key=value (repeatable)")
	cmd.Flags().StringVar(&instruction, "instruction", "", "what to do when the event arrives or expires")
	cmd.Flags().StringVar(&by, "by", "", "optional deadline (RFC3339 or duration like 2h)")
	cmd.Flags().StringVar(&taskRef, "task", "", "optional task identifier or id to scope the wait")
	return cmd
}

func newBotWaitListCmd(st *appState) *cobra.Command {
	var project, taskRef string
	var all, asJSON bool
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List event waits for a project",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			q := url.Values{}
			if all {
				q.Set("all", "true")
			}
			if taskRef != "" {
				q.Set("taskId", taskRef)
			}
			path := "/projects/" + pid + "/bot/waits"
			if len(q) > 0 {
				path += "?" + q.Encode()
			}
			var waits []models.EventWait
			if err := st.client.do(cmd.Context(), http.MethodGet, path, nil, &waits); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(waits)
			}
			if len(waits) == 0 {
				fmt.Fprintln(out, "No event waits.")
				return nil
			}
			tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tKIND\tSTATUS\tATTEMPTS\tPATTERN\tDEADLINE")
			for _, w := range waits {
				dl := "-"
				if w.DeadlineAt != nil {
					dl = w.DeadlineAt.UTC().Format("2006-01-02 15:04Z")
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%d/%d\t%s\t%s\n", w.ID, w.Kind, w.Status, w.AttemptCount, w.MaxAttempts, w.EventPattern, dl)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	cmd.Flags().StringVar(&taskRef, "task", "", "optional task id filter")
	cmd.Flags().BoolVar(&all, "all", false, "include fired, expired, and canceled waits")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return cmd
}

func newBotWaitCancelCmd(st *appState) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:     "cancel <wait-id>",
		Aliases: []string{"rm"},
		Short:   "Cancel an active event wait",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			if err := st.client.do(cmd.Context(), http.MethodDelete, "/projects/"+pid+"/bot/waits/"+args[0], nil, nil); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Canceled wait %s\n", args[0])
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	return cmd
}

func newBotSetCmd(st *appState) *cobra.Command {
	var project, codeWork, askMode, model, thinking string
	cmd := &cobra.Command{
		Use:   "set",
		Short: "Configure a project bot's operating modes and model defaults",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			body := map[string]any{}
			if cmd.Flags().Changed("code-work") {
				body["codeWorkMode"] = codeWork
			}
			if cmd.Flags().Changed("ask-mode") {
				body["askMode"] = askMode
			}
			if cmd.Flags().Changed("model") {
				body["defaultModel"] = model
			}
			if cmd.Flags().Changed("thinking") {
				body["defaultThinkingLevel"] = thinking
			}
			if len(body) == 0 {
				var s models.BotSettings
				if err := st.client.do(cmd.Context(), http.MethodGet, "/projects/"+pid+"/bot/settings", nil, &s); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Code work: %s\nAsk mode:  %s\nModel:     %s\nThinking:  %s\n",
					s.CodeWorkMode, s.AskMode, dashIfEmpty(s.DefaultModel), dashIfEmpty(s.DefaultThinkingLevel))
				return nil
			}
			return st.client.change(cmd.Context(), cmd.OutOrStdout(), http.MethodPatch, "/projects/"+pid+"/bot/settings", body,
				"Updated bot settings.")
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	cmd.Flags().StringVar(&codeWork, "code-work", "", "delegate or direct")
	cmd.Flags().StringVar(&askMode, "ask-mode", "", "structured or chat")
	cmd.Flags().StringVar(&model, "model", "", "default model override")
	cmd.Flags().StringVar(&thinking, "thinking", "", "default thinking level override")
	return cmd
}

func newBotWorkCmd(st *appState) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "work",
		Short: "Inspect active and recent work dispatches or clear continuation pointers",
	}
	cmd.AddCommand(newBotWorkListCmd(st), newBotWorkForgetCmd(st))
	return cmd
}

func newBotWorkListCmd(st *appState) *cobra.Command {
	var project string
	var all, asJSON bool
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List active and recent task dispatches under a project",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			path := "/projects/" + pid + "/bot/work"
			if all {
				path += "?all=true"
			}
			var items []models.BotWorkItem
			if err := st.client.do(cmd.Context(), http.MethodGet, path, nil, &items); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(items)
			}
			if len(items) == 0 {
				fmt.Fprintln(out, "No active or recent work.")
				return nil
			}
			tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "TASK\tSTATE\tROOM\tROLE/JOB\tBRANCH\tPR\tTITLE")
			for _, it := range items {
				rj := "-"
				if it.Role != "" || it.JobStatus != "" {
					rj = strings.Trim(it.Role+"/"+it.JobStatus, "/")
				}
				pr := "-"
				if it.PRNumber > 0 {
					pr = fmt.Sprintf("#%d(%s)", it.PRNumber, it.PRState)
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
					it.Identifier, it.State, it.RoomStatus, rj, dashIfEmpty(it.Branch), pr, it.Title)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	cmd.Flags().BoolVar(&all, "all", false, "include older closed tasks")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return cmd
}

func newBotWorkForgetCmd(st *appState) *cobra.Command {
	var project, chatID string
	cmd := &cobra.Command{
		Use:   "forget",
		Short: "Clear active work continuation pointers for a project bot chat",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			if chatID == "" {
				chatID = strings.TrimSpace(os.Getenv("COTASK_CHAT_ID"))
			}
			if err := st.client.do(cmd.Context(), http.MethodPost, "/projects/"+pid+"/bot/work/forget", map[string]any{"chatId": chatID}, nil); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Cleared active work pointers.")
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	cmd.Flags().StringVar(&chatID, "chat", "", "topic chat id (empty for Home Channel)")
	return cmd
}

func newBotChatsCmd(st *appState) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "chats",
		Aliases: []string{"chat"},
		Short:   "Manage project bot topic chats",
	}
	cmd.AddCommand(newBotChatsListCmd(st), newBotChatsCreateCmd(st), newBotChatsStatusCmd(st, "close"), newBotChatsStatusCmd(st, "open"))
	return cmd
}

func newBotChatsListCmd(st *appState) *cobra.Command {
	var project, status string
	var asJSON bool
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List topic chats for a project",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			q := url.Values{}
			if status != "" {
				q.Set("status", status)
			}
			path := "/projects/" + pid + "/bot/chats"
			if len(q) > 0 {
				path += "?" + q.Encode()
			}
			var chats []models.BotChat
			if err := st.client.do(cmd.Context(), http.MethodGet, path, nil, &chats); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(chats)
			}
			if len(chats) == 0 {
				fmt.Fprintln(out, "No topic chats.")
				return nil
			}
			tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tSTATUS\tTITLE\tLAST SAID")
			for _, ch := range chats {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", ch.ID, ch.Status, ch.Title, dashIfEmpty(ch.LastSaid))
			}
			return tw.Flush()
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	cmd.Flags().StringVar(&status, "status", "open", "open, closed, or all")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return cmd
}

func newBotChatsCreateCmd(st *appState) *cobra.Command {
	var project, title, resultsTo string
	cmd := &cobra.Command{
		Use:   "create [title]",
		Short: "Create a new topic chat for a project bot",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			if len(args) == 1 && title == "" {
				title = args[0]
			}
			var ch models.BotChat
			if err := st.client.do(cmd.Context(), http.MethodPost, "/projects/"+pid+"/bot/chats",
				map[string]any{"title": title, "resultsTo": resultsTo}, &ch); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Created chat %s (%s)\n", ch.ID, ch.Title)
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	cmd.Flags().StringVar(&title, "title", "", "topic chat title")
	cmd.Flags().StringVar(&resultsTo, "results-to", "none", "none or channel")
	return cmd
}

func newBotChatsStatusCmd(st *appState, op string) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   op + " <chat-id>",
		Short: fmt.Sprintf("%s a project bot topic chat", strings.ToUpper(op[:1])+op[1:]),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			var ch models.BotChat
			if err := st.client.do(cmd.Context(), http.MethodPost, "/projects/"+pid+"/bot/chats/"+args[0]+"/"+op, nil, &ch); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Chat %s is now %s.\n", ch.ID, ch.Status)
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	return cmd
}

func newBotNewChatCmd(st *appState) *cobra.Command {
	var project, chatID string
	cmd := &cobra.Command{
		Use:   "new-chat",
		Short: "Start a fresh session in the current channel or topic chat while preserving history and memory",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			if chatID == "" {
				chatID = strings.TrimSpace(os.Getenv("COTASK_CHAT_ID"))
			}
			if err := st.client.do(cmd.Context(), http.MethodPost, "/projects/"+pid+"/bot/new-chat", map[string]any{"chatId": chatID}, nil); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Started a fresh session.")
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	cmd.Flags().StringVar(&chatID, "chat", "", "topic chat id (empty for Home Channel)")
	return cmd
}

func newBotLeaveThreadCmd(st *appState) *cobra.Command {
	var project, source, externalChatID, threadID, reason string
	cmd := &cobra.Command{
		Use:   "leave-thread",
		Short: "Mute an external chat or thread until explicitly re-mentioned",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			var mt models.MutedThread
			if err := st.client.do(cmd.Context(), http.MethodPost, "/projects/"+pid+"/bot/muted-threads", map[string]any{
				"source":         source,
				"externalChatId": externalChatID,
				"threadId":       threadID,
				"reason":         reason,
			}, &mt); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Muted %s thread %s (%s)\n", mt.Source, mt.ExternalChatID, mt.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	cmd.Flags().StringVar(&source, "source", "lark", "external source (default: lark)")
	cmd.Flags().StringVar(&externalChatID, "chat", "", "external chat id (required)")
	cmd.Flags().StringVar(&threadID, "thread", "", "optional external thread id")
	cmd.Flags().StringVar(&reason, "reason", "", "reason for leaving the thread")
	return cmd
}

func newBotListCmd(st *appState) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List active project bots in the team",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			var bots []models.TeamBot
			if err := st.client.do(cmd.Context(), http.MethodGet, "/bots", nil, &bots); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(bots)
			}
			if len(bots) == 0 {
				fmt.Fprintln(out, "No active project bots.")
				return nil
			}
			tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "KEY\tPROJECT\tAGENT\tSTATUS\tPURPOSE")
			for _, b := range bots {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", b.ProjectKey, b.ProjectName, b.AgentName, b.Status, b.Purpose)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return cmd
}

func newBotLookAroundCmd(st *appState) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "look-around",
		Short: "Configure or run proactive read-only look-around scans",
	}
	cmd.AddCommand(newBotLookAroundShowCmd(st), newBotLookAroundSetCmd(st), newBotLookAroundRunCmd(st))
	return cmd
}

func newBotLookAroundShowCmd(st *appState) *cobra.Command {
	var project string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "show",
		Short: "Show look-around configuration",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			var cfg models.LookAroundSettings
			if err := st.client.do(cmd.Context(), http.MethodGet, "/projects/"+pid+"/bot/look-around", nil, &cfg); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(cfg)
			}
			fmt.Fprintf(out, "Enabled:  %v\nInterval: %dm\nFocus:    %s\n", cfg.Enabled, cfg.IntervalMin, dashIfEmpty(cfg.Focus))
			if cfg.NextAt != nil {
				fmt.Fprintf(out, "Next run: %s\n", *cfg.NextAt)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return cmd
}

func newBotLookAroundSetCmd(st *appState) *cobra.Command {
	var project, focus string
	var enabled bool
	var intervalMin int
	cmd := &cobra.Command{
		Use:   "set",
		Short: "Update look-around configuration",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			body := map[string]any{}
			if cmd.Flags().Changed("enabled") {
				body["enabled"] = enabled
			}
			if cmd.Flags().Changed("interval") {
				body["intervalMin"] = intervalMin
			}
			if cmd.Flags().Changed("focus") {
				body["focus"] = focus
			}
			return st.client.change(cmd.Context(), cmd.OutOrStdout(), http.MethodPatch, "/projects/"+pid+"/bot/look-around", body, "Updated look-around settings.")
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	cmd.Flags().BoolVar(&enabled, "enabled", false, "enable or disable periodic scans")
	cmd.Flags().IntVar(&intervalMin, "interval", 1440, "scan interval in minutes (minimum 30)")
	cmd.Flags().StringVar(&focus, "focus", "", "optional focus areas for scans")
	return cmd
}

func newBotLookAroundRunCmd(st *appState) *cobra.Command {
	var project, focus string
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Trigger an immediate read-only look-around scan",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			var res map[string]string
			if err := st.client.do(cmd.Context(), http.MethodPost, "/projects/"+pid+"/bot/look-around/run", map[string]any{"focus": focus}, &res); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Queued look-around scan %s\n", res["jobId"])
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	cmd.Flags().StringVar(&focus, "focus", "", "optional one-off focus override")
	return cmd
}

func newBotSuggestionsCmd(st *appState) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "suggestions",
		Short: "List, record, or decide proactive bot suggestions",
	}
	cmd.AddCommand(
		newBotSuggestionsListCmd(st),
		newBotSuggestionsAddCmd(st),
		newBotSuggestionsAcceptCmd(st),
		newBotSuggestionsDismissCmd(st),
		newBotSuggestionsSnoozeCmd(st),
	)
	return cmd
}

func newBotSuggestionsListCmd(st *appState) *cobra.Command {
	var project, status string
	var asJSON bool
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List suggestions for a project",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			var list []models.BotSuggestion
			if err := st.client.do(cmd.Context(), http.MethodGet, "/projects/"+pid+"/bot/suggestions?status="+url.QueryEscape(status), nil, &list); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(list)
			}
			if len(list) == 0 {
				fmt.Fprintln(out, "No suggestions.")
				return nil
			}
			tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tSTATUS\tKEY\tTITLE")
			for _, s := range list {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", s.ID, s.Status, s.DedupeKey, s.Title)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	cmd.Flags().StringVar(&status, "status", "open", "filter by status: open, accepted, dismissed, snoozed, all")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return cmd
}

func newBotSuggestionsAddCmd(st *appState) *cobra.Command {
	var project, key, title, rationale, doneMeans string
	var priority int
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Record a deduplicated proactive suggestion",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			var res struct {
				Suggestion *models.BotSuggestion `json:"suggestion"`
				Created    bool                  `json:"created"`
				Deduped    bool                  `json:"deduped"`
				Suppressed bool                  `json:"suppressed"`
			}
			if err := st.client.do(cmd.Context(), http.MethodPost, "/projects/"+pid+"/bot/suggestions", map[string]any{
				"dedupeKey": key,
				"title":     title,
				"rationale": rationale,
				"proposedTask": map[string]any{
					"title":       title,
					"description": rationale,
					"priority":    priority,
					"doneMeans":   doneMeans,
				},
			}, &res); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			switch {
			case res.Suppressed:
				fmt.Fprintln(out, "Suppressed (recently dismissed or snoozed).")
			case res.Deduped && res.Suggestion != nil:
				fmt.Fprintf(out, "Already open: %s (%s)\n", res.Suggestion.Title, res.Suggestion.ID)
			case res.Suggestion != nil:
				fmt.Fprintf(out, "Added suggestion %s: %s\n", res.Suggestion.ID, res.Suggestion.Title)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	cmd.Flags().StringVar(&key, "key", "", "stable deduplication key")
	cmd.Flags().StringVar(&title, "title", "", "suggestion title (required)")
	cmd.Flags().StringVar(&rationale, "rationale", "", "why this improvement matters")
	cmd.Flags().StringVar(&doneMeans, "done-means", "", "optional acceptance criterion for the proposed task")
	cmd.Flags().IntVar(&priority, "priority", 0, "optional priority (0-4)")
	_ = cmd.MarkFlagRequired("title")
	return cmd
}

func newBotSuggestionsAcceptCmd(st *appState) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "accept <suggestion-id>",
		Short: "Accept a suggestion and create a tracked issue",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			var res struct {
				Task models.Task `json:"task"`
			}
			if err := st.client.do(cmd.Context(), http.MethodPost, "/projects/"+pid+"/bot/suggestions/"+args[0]+"/accept", nil, &res); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Created %s: %s\n", res.Task.Identifier, res.Task.Title)
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	return cmd
}

func newBotSuggestionsDismissCmd(st *appState) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "dismiss <suggestion-id>",
		Short: "Dismiss a suggestion (suppresses same key for 14 days)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			if err := st.client.do(cmd.Context(), http.MethodPost, "/projects/"+pid+"/bot/suggestions/"+args[0]+"/dismiss", nil, nil); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Dismissed suggestion %s\n", args[0])
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	return cmd
}

func newBotSuggestionsSnoozeCmd(st *appState) *cobra.Command {
	var project string
	var days int
	cmd := &cobra.Command{
		Use:   "snooze <suggestion-id>",
		Short: "Snooze a suggestion for N days",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveBotProject(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			if err := st.client.do(cmd.Context(), http.MethodPost, "/projects/"+pid+"/bot/suggestions/"+args[0]+"/snooze", map[string]any{"days": days}, nil); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Snoozed suggestion %s for %d days\n", args[0], days)
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key or id (defaults to $COTASK_PROJECT)")
	cmd.Flags().IntVar(&days, "days", 7, "number of days to snooze")
	return cmd
}
