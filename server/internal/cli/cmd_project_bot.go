package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/gump/cotask/server/internal/models"
)

// The commands of this file show the settings of a project and change them.
// The bot of a project uses them too: for the bot, a change is a proposal
// that a person applies.

// projectView is what `cotask project view` reads.
type projectView struct {
	Project *models.Project       `json:"project"`
	States  []models.ProjectState `json:"states"`
	Agents  []models.Agent        `json:"agents"`
	Users   []models.User         `json:"members"`
	Skills  []models.Skill        `json:"skills"`
}

func loadProjectView(ctx context.Context, c *Client, ref string) (*projectView, error) {
	id, err := resolveProjectID(ctx, c, ref)
	if err != nil {
		return nil, err
	}
	v := &projectView{}
	if v.Project, err = c.GetProject(ctx, id); err != nil {
		return nil, err
	}
	if err := c.do(ctx, http.MethodGet, "/projects/"+id+"/states", nil, &v.States); err != nil {
		return nil, err
	}
	if err := c.do(ctx, http.MethodGet, "/agents", nil, &v.Agents); err != nil {
		return nil, err
	}
	if err := c.do(ctx, http.MethodGet, "/users", nil, &v.Users); err != nil {
		return nil, err
	}
	if err := c.do(ctx, http.MethodGet, "/skills", nil, &v.Skills); err != nil {
		return nil, err
	}
	return v, nil
}

func (v *projectView) agentName(id *string) string {
	if id == nil || *id == "" {
		return ""
	}
	for _, a := range v.Agents {
		if a.ID == *id {
			return a.Name
		}
	}
	return *id
}

func (v *projectView) stateName(id *string) string {
	if id == nil || *id == "" {
		return ""
	}
	for _, s := range v.States {
		if s.ID == *id {
			return s.Name
		}
	}
	return *id
}

func (v *projectView) skillName(id *string) string {
	if id == nil || *id == "" {
		return ""
	}
	for _, s := range v.Skills {
		if s.ID == *id {
			return s.Slug
		}
	}
	return *id
}

func newProjectViewCmd(st *appState) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "view <key|id>",
		Short: "Show a project: its settings, its state table, its agents and its members",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			v, err := loadProjectView(cmd.Context(), st.client, args[0])
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(v)
			}
			p := v.Project
			fmt.Fprintf(out, "%s  %s  (%s)\n", colorize(ansiBold, p.Key), p.Name, p.Status)
			if d := strings.TrimSpace(p.Description); d != "" {
				fmt.Fprintln(out, d)
			}
			fmt.Fprintln(out)
			fmt.Fprintf(out, "Owner of the tasks:  %s\n", dashIfEmpty(v.agentName(p.OwnerAgentID)))
			fmt.Fprintf(out, "Owner may approve:   %t\n", p.OwnerMayMerge)
			fmt.Fprintf(out, "Bot of the project:  %s\n", dashIfEmpty(v.agentName(p.BotAgentID)))
			repo := dashIfEmpty(p.RepoURL)
			if p.RepoURL != "" && p.RepoBranch != "" {
				repo += " (" + p.RepoBranch + ")"
			}
			fmt.Fprintf(out, "Repository:          %s\n", repo)
			fmt.Fprintf(out, "PR merge policy:     %s\n\n", dashIfEmpty(p.PRMergePolicy))

			tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, header("STATE\tCATEGORY\tHANDLER\tAGENT\tSKILL\tNEXT\tBACK"))
			for _, s := range v.States {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", s.Name, s.Category, dashIfEmpty(s.Handler),
					dashIfEmpty(v.agentName(s.AgentID)), dashIfEmpty(v.skillName(s.SkillID)),
					dashIfEmpty(v.stateName(s.NextStateID)), dashIfEmpty(v.stateName(s.BackStateID)))
			}
			if err := tw.Flush(); err != nil {
				return err
			}

			fmt.Fprintln(out)
			tw = tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, header("AGENT\tID"))
			for _, a := range v.Agents {
				if a.ArchivedAt != nil {
					continue
				}
				fmt.Fprintf(tw, "%s\t%s\n", a.Name, a.ID)
			}
			if err := tw.Flush(); err != nil {
				return err
			}

			fmt.Fprintln(out)
			tw = tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, header("MEMBER\tEMAIL\tID"))
			for _, u := range v.Users {
				fmt.Fprintf(tw, "%s\t%s\t%s\n", dashIfEmpty(u.Name), u.Email, u.ID)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return cmd
}

// newProjectStateCmd changes one line of the state table.
func newProjectStateCmd(st *appState) *cobra.Command {
	var handler, agent, skill, next, back string
	cmd := &cobra.Command{
		Use:   "state <key|id> <state>",
		Short: "Change a line of the state table: handler, agent, skill, next and back state",
		Long: "Change a line of the state table of a project. --handler is agent, owner or none.\n" +
			"An empty value (\"\") clears --agent, --skill, --next or --back.",
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			v, err := loadProjectView(cmd.Context(), st.client, args[0])
			if err != nil {
				return err
			}
			want := strings.Join(args[1:], " ")
			state := findState(v.States, want)
			if state == nil {
				return fmt.Errorf("the project has no state %q", want)
			}
			fl := cmd.Flags()
			body := map[string]any{}
			if fl.Changed("handler") {
				h := strings.ToLower(strings.TrimSpace(handler))
				if h == "none" || h == "person" {
					h = ""
				}
				if h != "" && h != "agent" && h != "owner" {
					return fmt.Errorf("--handler is agent, owner or none")
				}
				body["handler"] = h
			}
			if fl.Changed("agent") {
				id, err := findAgent(v.Agents, agent)
				if err != nil {
					return err
				}
				body["agentId"] = id
			}
			if fl.Changed("skill") {
				id := ""
				if strings.TrimSpace(skill) != "" {
					for _, s := range v.Skills {
						if strings.EqualFold(s.Slug, skill) || strings.EqualFold(s.Name, skill) || s.ID == skill {
							id = s.ID
						}
					}
					if id == "" {
						return fmt.Errorf("the team has no skill %q", skill)
					}
				}
				body["skillId"] = id
			}
			for flag, key := range map[string]string{"next": "nextStateId", "back": "backStateId"} {
				if !fl.Changed(flag) {
					continue
				}
				val, _ := fl.GetString(flag)
				id := ""
				if strings.TrimSpace(val) != "" {
					s := findState(v.States, val)
					if s == nil {
						return fmt.Errorf("the project has no state %q", val)
					}
					id = s.ID
				}
				body[key] = id
			}
			if len(body) == 0 {
				return fmt.Errorf("nothing to change: pass --handler, --agent, --skill, --next or --back")
			}
			return st.client.change(cmd.Context(), cmd.OutOrStdout(), http.MethodPatch, "/states/"+state.ID, body,
				"Changed the state "+state.Name+".")
		},
	}
	cmd.Flags().StringVar(&handler, "handler", "", "agent, owner or none")
	cmd.Flags().StringVar(&agent, "agent", "", "the agent of the state, by name or id")
	cmd.Flags().StringVar(&skill, "skill", "", "the skill of the state, by slug")
	cmd.Flags().StringVar(&next, "next", "", "the next state")
	cmd.Flags().StringVar(&back, "back", "", "the back state")
	return cmd
}

// newProjectSetCmd changes the owner settings and the bot of a project.
func newProjectSetCmd(st *appState) *cobra.Command {
	var owner, bot, mayMerge, repo, branch, prMergePolicy string
	cmd := &cobra.Command{
		Use:   "set <key|id>",
		Short: "Change the owner, the approval rule of the owner, the bot, the repository, or PR merge policy of a project",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			v, err := loadProjectView(cmd.Context(), st.client, args[0])
			if err != nil {
				return err
			}
			fl := cmd.Flags()
			body := map[string]any{}
			if fl.Changed("owner") {
				id, err := findAgent(v.Agents, owner)
				if err != nil {
					return err
				}
				body["ownerAgentId"] = id
			}
			if fl.Changed("owner-may-merge") {
				b, err := strconv.ParseBool(mayMerge)
				if err != nil {
					return fmt.Errorf("--owner-may-merge is true or false")
				}
				body["ownerMayMerge"] = b
			}
			if fl.Changed("bot") {
				id, err := findAgent(v.Agents, bot)
				if err != nil {
					return err
				}
				body["botAgentId"] = id
			}
			if fl.Changed("repo") {
				body["repoUrl"] = repo
			}
			if fl.Changed("branch") {
				body["repoBranch"] = branch
			}
			if fl.Changed("pr-merge-policy") {
				pol := strings.TrimSpace(prMergePolicy)
				if !models.ValidPRMergePolicy(pol) {
					return fmt.Errorf("--pr-merge-policy must be done, wake_owner, or none")
				}
				body["prMergePolicy"] = pol
			}
			if len(body) == 0 {
				return fmt.Errorf("nothing to change: pass --owner, --owner-may-merge, --bot, --repo, --branch or --pr-merge-policy")
			}
			return st.client.change(cmd.Context(), cmd.OutOrStdout(), http.MethodPatch, "/projects/"+v.Project.ID, body,
				"Changed the settings of "+v.Project.Key+".")
		},
	}
	cmd.Flags().StringVar(&owner, "owner", "", "the owner agent, by name or id (\"\" removes it)")
	cmd.Flags().StringVar(&mayMerge, "owner-may-merge", "", "true: the owner approves a merge by itself")
	cmd.Flags().StringVar(&bot, "bot", "", "the bot agent, by name or id (\"\" removes it)")
	cmd.Flags().StringVar(&repo, "repo", "", repoFlagHelp+" (\"\" removes it)")
	cmd.Flags().StringVar(&branch, "branch", "", "base branch of the repository (\"\" is the default branch)")
	cmd.Flags().StringVar(&prMergePolicy, "pr-merge-policy", "", "PR merge policy: done, wake_owner, or none")
	return cmd
}

// change sends a change of the settings and tells what happened: the change,
// or, for the bot of a project, the proposal.
func (c *Client) change(ctx context.Context, out io.Writer, method, path string, body any, done string) error {
	var resp struct {
		Status   string `json:"status"`
		Proposal int64  `json:"proposal"`
		Message  string `json:"message"`
	}
	if err := c.do(ctx, method, path, body, &resp); err != nil {
		return err
	}
	if resp.Status == "proposed" {
		fmt.Fprintf(out, "Proposed (proposal %d). %s\n", resp.Proposal, resp.Message)
		return nil
	}
	fmt.Fprintln(out, done)
	return nil
}

func findState(states []models.ProjectState, name string) *models.ProjectState {
	for i := range states {
		if strings.EqualFold(states[i].Name, strings.TrimSpace(name)) || states[i].ID == name {
			return &states[i]
		}
	}
	return nil
}

func findAgent(agents []models.Agent, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", nil
	}
	for _, a := range agents {
		if a.ID == ref {
			return a.ID, nil
		}
	}
	var found []string
	for _, a := range agents {
		if strings.EqualFold(a.Name, ref) && a.ArchivedAt == nil {
			found = append(found, a.ID)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return "", fmt.Errorf("no agent %q: see `cotask project view`", ref)
	default:
		return "", fmt.Errorf("more than one agent is named %q: use its id", ref)
	}
}

func dashIfEmpty(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}
