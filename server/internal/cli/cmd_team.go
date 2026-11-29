package cli

import (
	"fmt"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

func newTeamCmd(st *appState) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "team",
		Aliases: []string{"teams"},
		Short:   "List the teams of the user and select the team of the commands",
	}
	cmd.AddCommand(newTeamListCmd(st), newTeamUseCmd(st))
	return cmd
}

func newTeamListCmd(st *appState) *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List the teams of the user; * marks the selected team",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			teams, err := st.client.ListTeams(cmd.Context())
			if err != nil {
				return err
			}
			if len(teams) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No teams. Create a team in the web app.")
				return nil
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, header("  SLUG\tNAME\tROLE"))
			for _, t := range teams {
				mark := " "
				if st.client.Team != "" && (st.client.Team == t.Slug || st.client.Team == t.ID) {
					mark = "*"
				}
				fmt.Fprintf(tw, "%s %s\t%s\t%s\n", mark, t.Slug, t.Name, t.Role)
			}
			return tw.Flush()
		},
	}
}

func newTeamUseCmd(st *appState) *cobra.Command {
	return &cobra.Command{
		Use:   "use <slug>",
		Short: "Save the team of the commands in the config",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			t, err := st.client.GetTeam(cmd.Context(), args[0])
			if err != nil {
				return fmt.Errorf("team %s: %w", args[0], err)
			}
			st.cfg.Team = t.Slug
			if err := st.cfg.Save(); err != nil {
				return fmt.Errorf("save config: %w", err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Using team %s (%s)\n", t.Name, t.Slug)
			return nil
		},
	}
}
