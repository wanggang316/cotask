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
		Short: "Manage a project bot's charter and durable memory",
	}
	cmd.AddCommand(newBotCharterCmd(st), newBotMemoryCmd(st))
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
	cmd := &cobra.Command{
		Use:   "set",
		Short: "Update a project bot's charter (changes to --never become a proposal for bots)",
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
			if len(body) == 0 {
				return fmt.Errorf("nothing to change: pass --purpose, --how-i-work, or --never")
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
