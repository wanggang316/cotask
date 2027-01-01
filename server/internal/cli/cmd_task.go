package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/gump/cotask/server/internal/models"
	"github.com/spf13/cobra"
)

func newTaskCmd(st *appState) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "task",
		Aliases: []string{"tasks"},
		Short:   "Manage tasks",
	}
	cmd.AddCommand(
		newTaskListCmd(st),
		newTaskCreateCmd(st),
		newTaskRouteCmd(st),
		newTaskViewCmd(st),
		newTaskUpdateCmd(st),
		newTaskDoneCmd(st),
		newTaskStartCmd(st),
		newTaskMoveCmd(st),
		newTaskWakeupCmd(st),
		newTaskWatchPRCmd(st),
	)
	return cmd
}

// --- list ---

func newTaskListCmd(st *appState) *cobra.Command {
	var (
		statuses   []string
		priorities []string
		project    string
		noProject     bool
		assignee      string
		assigneeAgent string
		label         []string
		search     string
		sort       string
		limit      int
		asJSON     bool
	)
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List tasks with optional filters",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			ctx := cmd.Context()

			q := TaskQuery{
				Search:          search,
				AssigneeID:      assignee,
				AssigneeAgentID: assigneeAgent,
				Labels:          label,
				Limit:           limit,
				NoProject:       noProject,
			}
			if strings.TrimSpace(assigneeAgent) != "" {
				aid, err := resolveAgentRef(ctx, st.client, assigneeAgent)
				if err != nil {
					return err
				}
				q.AssigneeAgentID = aid
			}
			for _, s := range splitCSVValues(statuses) {
				if !models.TaskStatus(s).Valid() {
					return fmt.Errorf("invalid status %q", s)
				}
				q.Statuses = append(q.Statuses, s)
			}
			for _, p := range splitCSVValues(priorities) {
				pr, err := ParsePriority(p)
				if err != nil {
					return err
				}
				q.Priorities = append(q.Priorities, int(pr))
			}
			if sb, sd, ok := parseSort(sort); ok {
				q.SortBy, q.SortDir = sb, sd
			}

			// Resolve a project key/name to an id for filtering.
			if !noProject && project != "" {
				id, err := resolveProjectID(ctx, st.client, project)
				if err != nil {
					return err
				}
				q.ProjectID = id
			}

			tasks, err := st.client.ListTasks(ctx, q)
			if err != nil {
				return err
			}

			if asJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(tasks)
			}

			if len(tasks) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No tasks.")
				return nil
			}

			// Build a project-id -> key map for the PROJECT column.
			projects, _ := st.client.ListProjects(ctx, true)
			keyByID := projectKeyByID(projects)

			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, header("ID\tP\tSTATUS\tTITLE\tLABELS\tPROJECT"))
			for _, t := range tasks {
				proj := ""
				if t.ProjectID != nil {
					proj = keyByID[*t.ProjectID]
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
					colorize(ansiBold, t.Identifier),
					renderPriority(t.Priority),
					renderStatus(t.Status),
					truncate(t.Title, 50),
					colorize(ansiCyan, labelNames(t.Labels)),
					proj,
				)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().StringSliceVar(&statuses, "status", nil, "filter by status (repeatable/CSV): backlog,todo,in_progress,done,canceled")
	cmd.Flags().StringSliceVar(&priorities, "priority", nil, "filter by priority (repeatable/CSV): none|low|medium|high|urgent or 0-4")
	cmd.Flags().StringVar(&project, "project", "", "filter by project key, name or id")
	cmd.Flags().BoolVar(&noProject, "no-project", false, "only tasks with no project")
	cmd.Flags().StringVar(&assignee, "assignee", "", "filter by assignee id")
	cmd.Flags().StringVar(&assigneeAgent, "assignee-agent", "", "filter by assigned agent id or name")
	cmd.Flags().StringSliceVar(&label, "label", nil, "filter by label id (repeatable/CSV)")
	cmd.Flags().StringVar(&search, "search", "", "search title/identifier")
	cmd.Flags().StringVar(&sort, "sort", "", "sort key, optionally with :asc/:desc (e.g. priority:desc)")
	cmd.Flags().IntVar(&limit, "limit", 0, "max number of tasks")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return cmd
}

// --- create ---

func newTaskCreateCmd(st *appState) *cobra.Command {
	var (
		project    string
		status     string
		priority   string
		desc          string
		descFile      string
		doneMeans     string
		waitingNote   string
		assigneeAgent string
		closeOnMerge  string
		parent        string
		state      string
		due        string
		labels     []string
		sourceSeq  int64
		part       int
		sourceText string
		estimate   int
	)
	cmd := &cobra.Command{
		Use:   "create <title>",
		Short: "Create a task",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			ctx := cmd.Context()
			title := strings.TrimSpace(strings.Join(args, " "))
			if title == "" {
				return fmt.Errorf("title is required")
			}

			in := TaskInput{Part: part, SourceText: sourceText, SourceSeq: sourceSeq, Title: title, Description: desc, DoneMeans: doneMeans, WaitingNote: waitingNote, LabelIDs: labels}

			if status != "" {
				if !models.TaskStatus(status).Valid() {
					return fmt.Errorf("invalid status %q", status)
				}
				in.Status = status
			}
			if priority != "" {
				pr, err := ParsePriority(priority)
				if err != nil {
					return err
				}
				in.Priority = int(pr)
			}
			if project != "" {
				id, err := resolveProjectID(ctx, st.client, project)
				if err != nil {
					return err
				}
				in.ProjectID = &id
			}
			if due != "" {
				in.DueDate = &due
			}
			if estimate > 0 {
				in.Estimate = &estimate
			}
			if cmd.Flags().Changed("assignee-agent") {
				trimmed := strings.TrimSpace(assigneeAgent)
				if trimmed != "" && !strings.EqualFold(trimmed, "none") {
					aid, err := resolveAgentRef(ctx, st.client, trimmed)
					if err != nil {
						return err
					}
					in.AssigneeAgentID = &aid
				}
			}
			if cmd.Flags().Changed("close-on-merge") {
				v, err := parseCloseOnMergeFlag(closeOnMerge)
				if err != nil {
					return err
				}
				in.CloseOnMerge = v
			}
			if descFile != "" {
				text, err := readTextArg(cmd, descFile)
				if err != nil {
					return err
				}
				in.Description = text
			}
			if parent != "" {
				p, err := resolveTask(ctx, st.client, parent)
				if err != nil {
					return fmt.Errorf("parent: %w", err)
				}
				in.ParentID = &p.ID
				if in.ProjectID == nil {
					in.ProjectID = p.ProjectID
				}
			}
			if state != "" {
				if in.ProjectID == nil {
					return fmt.Errorf("--state needs a project: pass --project or --parent")
				}
				var states []models.ProjectState
				if err := st.client.do(ctx, http.MethodGet, "/projects/"+*in.ProjectID+"/states", nil, &states); err != nil {
					return err
				}
				var names []string
				for _, s := range states {
					names = append(names, s.Name)
					if strings.EqualFold(s.Name, state) {
						id := s.ID
						in.StateID = &id
					}
				}
				if in.StateID == nil {
					return fmt.Errorf("the project has no state %q; its states are: %s", state, strings.Join(names, ", "))
				}
			}

			t, err := st.client.CreateTask(ctx, in)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Created %s  %s\n", colorize(ansiBold, t.Identifier), t.Title)
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project key, name or id")
	cmd.Flags().StringVar(&status, "status", "", "initial status (default backlog)")
	cmd.Flags().StringVar(&priority, "priority", "", "priority: none|low|medium|high|urgent or 0-4")
	cmd.Flags().StringVar(&desc, "desc", "", "description")
	cmd.Flags().StringVar(&doneMeans, "done-means", "", "observable definition of done")
	cmd.Flags().StringVar(&waitingNote, "waiting-note", "", "what external condition this task waits on")
	cmd.Flags().StringVar(&assigneeAgent, "assignee-agent", "", "assign task directly to an agent (id or name)")
	cmd.Flags().StringVar(&closeOnMerge, "close-on-merge", "", "PR merge override: true, false, or inherit")
	cmd.Flags().IntVar(&part, "part", 0, "request number in the source message, starting at 1")
	cmd.Flags().StringVar(&sourceText, "source-text", "", "exact excerpt for this request")
	cmd.Flags().Int64Var(&sourceSeq, "source-seq", 0, "hand a channel message to the owner as a Draft (project bot only)")
	cmd.Flags().StringVar(&descFile, "description-file", "", "read the description from a file, or from stdin with -")
	cmd.Flags().StringVar(&parent, "parent", "", "the task that this task is a sub-task of (identifier or id)")
	cmd.Flags().StringVar(&state, "state", "", "initial state of the project, by name (a state with a handler starts work)")
	cmd.Flags().StringVar(&due, "due", "", "due date (e.g. 2026-07-01)")
	cmd.Flags().StringSliceVar(&labels, "label", nil, "label id (repeatable)")
	cmd.Flags().IntVar(&estimate, "estimate", 0, "estimate points")
	return cmd
}

// --- view ---

func newTaskViewCmd(st *appState) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:     "view <identifier|id>",
		Aliases: []string{"show", "get"},
		Short:   "Show a task's full detail",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			ctx := cmd.Context()
			t, err := resolveTask(ctx, st.client, args[0])
			if err != nil {
				return err
			}
			if asJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(t)
			}
			return printTaskDetail(cmd, ctx, st.client, t)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return cmd
}

// --- update ---

func newTaskUpdateCmd(st *appState) *cobra.Command {
	var (
		status, priority, title, project, assignee, due          string
		assigneeAgent, closeOnMerge                              string
		desc, descFile, doneMeans, waitingNote, reason           string
		labels                                          []string
		expectedVersion                                 int64
		clearProject, clearDue, force                   bool
	)
	cmd := &cobra.Command{
		Use:   "update <identifier|id>",
		Short: "Update fields on a task",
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

			fields := map[string]any{}
			flags := cmd.Flags()
			if flags.Changed("title") {
				fields["title"] = title
			}
			if flags.Changed("status") {
				if !models.TaskStatus(status).Valid() {
					return fmt.Errorf("invalid status %q", status)
				}
				fields["status"] = status
			}
			if flags.Changed("priority") {
				pr, err := ParsePriority(priority)
				if err != nil {
					return err
				}
				fields["priority"] = int(pr)
			}
			if flags.Changed("assignee") {
				fields["assigneeId"] = assignee
			}
			if flags.Changed("assignee-agent") {
				trimmed := strings.TrimSpace(assigneeAgent)
				if trimmed == "" || strings.EqualFold(trimmed, "none") {
					fields["assigneeAgentId"] = nil
				} else {
					aid, err := resolveAgentRef(ctx, st.client, trimmed)
					if err != nil {
						return err
					}
					fields["assigneeAgentId"] = aid
				}
			}
			if flags.Changed("close-on-merge") {
				v, err := parseCloseOnMergeFlag(closeOnMerge)
				if err != nil {
					return err
				}
				if v == nil {
					fields["closeOnMerge"] = nil
				} else {
					fields["closeOnMerge"] = *v
				}
			}
			switch {
			case flags.Changed("description-file"):
				text, err := readTextArg(cmd, descFile)
				if err != nil {
					return err
				}
				fields["description"] = text
			case flags.Changed("desc"):
				fields["description"] = desc
			}
			if clearProject {
				fields["projectId"] = nil
			} else if flags.Changed("project") {
				id, err := resolveProjectID(ctx, st.client, project)
				if err != nil {
					return err
				}
				fields["projectId"] = id
			}
			if clearDue {
				fields["dueDate"] = nil
			} else if flags.Changed("due") {
				fields["dueDate"] = due
			}
			if flags.Changed("label") {
				fields["labelIds"] = labels
			}
			if flags.Changed("done-means") {
				fields["doneMeans"] = doneMeans
			}
			if flags.Changed("waiting-note") {
				fields["waitingNote"] = waitingNote
			}
			if flags.Changed("expected-version") {
				fields["expectedVersion"] = expectedVersion
			}
			if force {
				fields["force"] = true
			}
			if flags.Changed("reason") {
				fields["closeReason"] = reason
			}

			if len(fields) == 0 {
				return fmt.Errorf("nothing to update: pass at least one flag")
			}

			updated, err := st.client.UpdateTask(ctx, t.ID, fields)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Updated %s\n", colorize(ansiBold, updated.Identifier))
			return nil
		},
	}
	cmd.Flags().StringVar(&title, "title", "", "new title")
	cmd.Flags().StringVar(&desc, "desc", "", "new description")
	cmd.Flags().StringVar(&descFile, "description-file", "", "read the new description from a file, or from stdin with -")
	cmd.Flags().StringVar(&status, "status", "", "new status")
	cmd.Flags().StringVar(&priority, "priority", "", "new priority")
	cmd.Flags().StringVar(&project, "project", "", "new project key, name or id")
	cmd.Flags().BoolVar(&clearProject, "no-project", false, "remove the project")
	cmd.Flags().StringVar(&assignee, "assignee", "", "new assignee id")
	cmd.Flags().StringVar(&assigneeAgent, "assignee-agent", "", "new assigned agent (id, name, or none/\"\" to clear)")
	cmd.Flags().StringVar(&closeOnMerge, "close-on-merge", "", "PR merge override: true, false, or inherit")
	cmd.Flags().StringVar(&due, "due", "", "new due date")
	cmd.Flags().BoolVar(&clearDue, "no-due", false, "remove the due date")
	cmd.Flags().StringSliceVar(&labels, "label", nil, "replace labels with these label ids")
	cmd.Flags().StringVar(&doneMeans, "done-means", "", "observable definition of done")
	cmd.Flags().StringVar(&waitingNote, "waiting-note", "", "external wait note (empty clears waiting)")
	cmd.Flags().Int64Var(&expectedVersion, "expected-version", 0, "require current task version to match")
	cmd.Flags().BoolVar(&force, "force", false, "force close even with open blockers")
	cmd.Flags().StringVar(&reason, "reason", "", "reason for forcing close or dropping a task")
	return cmd
}

// --- done / start shortcuts ---

func newTaskDoneCmd(st *appState) *cobra.Command {
	return statusShortcut(st, "done", "Mark a task as done", models.StatusDone)
}

func newTaskStartCmd(st *appState) *cobra.Command {
	return statusShortcut(st, "start", "Mark a task as in progress", models.StatusInProgress)
}

func statusShortcut(st *appState, use, short string, status models.TaskStatus) *cobra.Command {
	return &cobra.Command{
		Use:   use + " <identifier|id>",
		Short: short,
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
			updated, err := st.client.UpdateTask(ctx, t.ID, map[string]any{"status": string(status)})
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s -> %s\n", colorize(ansiBold, updated.Identifier), renderStatus(updated.Status))
			return nil
		},
	}
}

// --- helpers ---

// resolveTask resolves a user-supplied reference (a ULID id or a human
// identifier like ENG-12) to a full task. ULID-shaped input is fetched directly;
// otherwise the list endpoint is searched and matched on identifier exactly.
func resolveTask(ctx context.Context, c *Client, ref string) (*models.Task, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, fmt.Errorf("task reference is required")
	}
	if looksLikeULID(ref) {
		t, err := c.GetTask(ctx, ref)
		if err == nil {
			return t, nil
		}
		// Fall through to identifier search if the id wasn't found.
		var apiErr *APIError
		if !(asAPIError(err, &apiErr) && apiErr.StatusCode == 404) {
			return nil, err
		}
	}

	tasks, err := c.ListTasks(ctx, TaskQuery{Search: ref, Limit: 50})
	if err != nil {
		return nil, err
	}
	for i := range tasks {
		if strings.EqualFold(tasks[i].Identifier, ref) {
			return &tasks[i], nil
		}
	}
	// Last resort: if the search returned exactly one task, use it.
	if len(tasks) == 1 {
		return &tasks[0], nil
	}
	return nil, fmt.Errorf("no task matching %q", ref)
}

// looksLikeULID reports whether s has the shape of a Crockford-base32 ULID
// (26 chars, no hyphen). Human identifiers always contain a hyphen, so this is
// a reliable discriminator.
func looksLikeULID(s string) bool {
	if len(s) != 26 || strings.Contains(s, "-") {
		return false
	}
	for _, r := range strings.ToUpper(s) {
		if !strings.ContainsRune("0123456789ABCDEFGHJKMNPQRSTVWXYZ", r) {
			return false
		}
	}
	return true
}

func asAPIError(err error, target **APIError) bool {
	if e, ok := err.(*APIError); ok {
		*target = e
		return true
	}
	return false
}

// parseSort splits a "key" or "key:dir" sort spec. ok is false for empty input.
func parseSort(s string) (by, dir string, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", "", false
	}
	if i := strings.IndexByte(s, ':'); i >= 0 {
		return s[:i], s[i+1:], true
	}
	return s, "", true
}

// splitCSVValues flattens repeated flag values that may themselves be CSV.
func splitCSVValues(in []string) []string {
	var out []string
	for _, v := range in {
		for _, part := range strings.Split(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

// printTaskDetail renders a full, human-readable task view.
func printTaskDetail(cmd *cobra.Command, ctx context.Context, c *Client, t *models.Task) error {
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "%s  %s\n", colorize(ansiBold, t.Identifier), t.Title)
	fmt.Fprintf(out, "  %-9s %s (v%d)\n", "Status:", renderStatus(t.Status), max(t.Version, 1))
	if t.DoneMeans != "" {
		fmt.Fprintf(out, "  %-9s %s\n", "Done:", t.DoneMeans)
	}
	if t.WaitingNote != "" {
		fmt.Fprintf(out, "  %-9s %s\n", "Waiting:", t.WaitingNote)
	}
	fmt.Fprintf(out, "  %-9s %s\n", "Priority:", renderPriority(t.Priority))

	if t.ProjectID != nil {
		projKey := *t.ProjectID
		if p, err := c.GetProject(ctx, *t.ProjectID); err == nil {
			projKey = fmt.Sprintf("%s (%s)", p.Key, p.Name)
		}
		fmt.Fprintf(out, "  %-9s %s\n", "Project:", projKey)
	}
	if t.AssigneeID != nil {
		fmt.Fprintf(out, "  %-9s %s\n", "Assignee:", *t.AssigneeID)
	}
	if t.Estimate != nil {
		fmt.Fprintf(out, "  %-9s %s\n", "Estimate:", strconv.Itoa(*t.Estimate))
	}
	if t.DueDate != nil && *t.DueDate != "" {
		fmt.Fprintf(out, "  %-9s %s\n", "Due:", *t.DueDate)
	}
	if names := labelNames(t.Labels); names != "" {
		fmt.Fprintf(out, "  %-9s %s\n", "Labels:", colorize(ansiCyan, names))
	}
	fmt.Fprintf(out, "  %-9s %s\n", "Created:", t.CreatedAt.Format("2006-01-02 15:04"))
	if t.CompletedAt != nil {
		fmt.Fprintf(out, "  %-9s %s\n", "Done:", t.CompletedAt.Format("2006-01-02 15:04"))
	}
	if strings.TrimSpace(t.Description) != "" {
		fmt.Fprintf(out, "\n%s\n", t.Description)
	}
	return nil
}

// A route uses the original channel input. The bot never supplies a replacement message.
func newTaskRouteCmd(st *appState) *cobra.Command {
	var project, excerpt string
	var seq int64
	var part int
	var candidates []string
	var ask bool
	cmd := &cobra.Command{Use: "route", Short: "Route a channel follow-up (project bot only)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			if project == "" || seq <= 0 || part <= 0 || len(candidates) == 0 {
				return fmt.Errorf("specify --project, --source-seq and at least one --candidate")
			}
			id, err := resolveProjectID(cmd.Context(), st.client, project)
			if err != nil {
				return err
			}
			body := map[string]any{"sourceSeq": seq, "part": part, "sourceText": excerpt, "candidates": candidates, "ask": ask}
			var result struct{ Handling, Identifier string }
			if err := st.client.do(cmd.Context(), http.MethodPost, "/projects/"+id+"/channel/routes", body, &result); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), strings.TrimSpace(result.Handling+" "+result.Identifier))
			return nil
		}}
	cmd.Flags().StringVar(&project, "project", "", "project key, name or id")
	cmd.Flags().Int64Var(&seq, "source-seq", 0, "original channel message number")
	cmd.Flags().IntVar(&part, "part", 1, "request number in source order")
	cmd.Flags().StringVar(&excerpt, "source-text", "", "exact excerpt for this request")
	cmd.Flags().StringSliceVar(&candidates, "candidate", nil, "possible issue key (repeatable)")
	cmd.Flags().BoolVar(&ask, "ask", false, "ask the author even for one candidate")
	return cmd
}

func newTaskWatchPRCmd(st *appState) *cobra.Command {
	var prNumber, maxAttempts int
	var repo, by, instruction string
	cmd := &cobra.Command{
		Use:   "watch-pr <task>",
		Short: "Watch a task's pull request with bounded auto-remediation",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			task, err := st.client.GetTask(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			taskID := task.ID
			body := map[string]any{}
			if prNumber > 0 {
				body["prNumber"] = prNumber
			}
			if strings.TrimSpace(repo) != "" {
				body["repo"] = strings.TrimSpace(repo)
			}
			if maxAttempts > 0 {
				body["maxAttempts"] = maxAttempts
			}
			if strings.TrimSpace(instruction) != "" {
				body["instruction"] = strings.TrimSpace(instruction)
			}
			if strings.TrimSpace(by) != "" {
				body["deadlineAt"] = strings.TrimSpace(by)
			}
			var w models.EventWait
			if err := st.client.do(cmd.Context(), http.MethodPost, "/tasks/"+taskID+"/watch-pr", body, &w); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Watching PR on %s (wait %s, max %d attempts)\n", args[0], w.ID, w.MaxAttempts)
			return nil
		},
	}
	cmd.Flags().IntVar(&prNumber, "pr", 0, "PR number (defaults to the task's open PR)")
	cmd.Flags().StringVar(&repo, "repo", "", "optional repository owner/name")
	cmd.Flags().IntVar(&maxAttempts, "max-attempts", 2, "bounded remediation attempts before escalating")
	cmd.Flags().StringVar(&by, "by", "", "optional deadline (RFC3339 or duration like 24h)")
	cmd.Flags().StringVar(&instruction, "instruction", "", "instruction for remediation turns")
	return cmd
}

func resolveAgentRef(ctx context.Context, c *Client, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", nil
	}
	var agents []models.Agent
	if err := c.do(ctx, http.MethodGet, "/agents", nil, &agents); err != nil {
		return "", err
	}
	return findAgent(agents, ref)
}

func parseCloseOnMergeFlag(raw string) (*bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "inherit", "default", "null":
		return nil, nil
	case "true", "1", "yes":
		v := true
		return &v, nil
	case "false", "0", "no":
		v := false
		return &v, nil
	default:
		return nil, fmt.Errorf("--close-on-merge must be true, false, or inherit")
	}
}
