package cli

import (
	"context"
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/gump/cotask/server/internal/models"
	"github.com/spf13/cobra"
)

func newProjectCmd(st *appState) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "project",
		Aliases: []string{"projects"},
		Short:   "Manage projects",
	}
	cmd.AddCommand(newProjectListCmd(st), newProjectCreateCmd(st), newProjectViewCmd(st),
		newProjectStateCmd(st), newProjectSetCmd(st), newProjectResourcesCmd(st))
	return cmd
}

func newProjectListCmd(st *appState) *cobra.Command {
	var includeArchived bool
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List projects",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			projects, err := st.client.ListProjects(cmd.Context(), includeArchived)
			if err != nil {
				return err
			}
			if len(projects) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No projects.")
				return nil
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, header("KEY\tNAME\tSTATUS\tTASKS"))
			for _, p := range projects {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%d\n",
					colorize(ansiBold, p.Key),
					truncate(p.Name, 40),
					string(p.Status),
					p.TaskCounter,
				)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().BoolVar(&includeArchived, "all", false, "include archived projects")
	return cmd
}

func newProjectCreateCmd(st *appState) *cobra.Command {
	var name, key, color, icon, desc, repo, branch string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a project",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			if strings.TrimSpace(name) == "" {
				return fmt.Errorf("--name is required")
			}
			p, err := st.client.CreateProject(cmd.Context(), ProjectInput{
				Key:         key,
				Name:        name,
				Description: desc,
				Color:       color,
				Icon:        icon,
				RepoURL:     repo,
				RepoBranch:  branch,
			})
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Created project %s (%s)\n", colorize(ansiBold, p.Key), p.Name)
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "project name (required)")
	cmd.Flags().StringVar(&key, "key", "", "project key, e.g. ENG (derived from name if omitted)")
	cmd.Flags().StringVar(&color, "color", "", "hex color, e.g. #5e6ad2")
	cmd.Flags().StringVar(&icon, "icon", "", "built-in icon: "+strings.Join(models.ProjectIcons, ", "))
	cmd.Flags().StringVar(&desc, "desc", "", "project description")
	cmd.Flags().StringVar(&repo, "repo", "", repoFlagHelp)
	cmd.Flags().StringVar(&branch, "branch", "", "base branch of --repo (default: the default branch of the remote)")
	return cmd
}

const repoFlagHelp = "git repository of the project: owner/name on GitHub, an https or an ssh URL. " +
	"A machine without a path of its own for it clones it"

func header(s string) string { return colorize(ansiGray, s) }

// resolveProjectID resolves a user-supplied --project value to a project id.
// The value may be a project key (case-insensitive), a project name, or already
// a project id. An empty input yields "" with no error.
func resolveProjectID(ctx context.Context, c *Client, keyOrID string) (string, error) {
	keyOrID = strings.TrimSpace(keyOrID)
	if keyOrID == "" {
		return "", nil
	}
	projects, err := c.ListProjects(ctx, true)
	if err != nil {
		return "", err
	}
	upper := strings.ToUpper(keyOrID)
	for _, p := range projects {
		if strings.ToUpper(p.Key) == upper {
			return p.ID, nil
		}
	}
	for _, p := range projects {
		if p.ID == keyOrID {
			return p.ID, nil
		}
	}
	for _, p := range projects {
		if strings.EqualFold(p.Name, keyOrID) {
			return p.ID, nil
		}
	}
	return "", fmt.Errorf("no project matching %q (by key, name or id)", keyOrID)
}

// projectKeyByID builds a lookup from project id to key for table rendering.
func projectKeyByID(projects []models.Project) map[string]string {
	m := make(map[string]string, len(projects))
	for _, p := range projects {
		m[p.ID] = p.Key
	}
	return m
}
