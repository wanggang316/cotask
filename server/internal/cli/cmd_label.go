package cli

import (
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

func newLabelCmd(st *appState) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "label",
		Aliases: []string{"labels"},
		Short:   "Manage labels",
	}
	cmd.AddCommand(newLabelListCmd(st), newLabelCreateCmd(st))
	return cmd
}

func newLabelListCmd(st *appState) *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List labels",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			labels, err := st.client.ListLabels(cmd.Context())
			if err != nil {
				return err
			}
			if len(labels) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No labels.")
				return nil
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, header("NAME\tCOLOR"))
			for _, l := range labels {
				fmt.Fprintf(tw, "%s\t%s\n", l.Name, l.Color)
			}
			return tw.Flush()
		},
	}
}

func newLabelCreateCmd(st *appState) *cobra.Command {
	var name, color string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a label",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			if strings.TrimSpace(name) == "" {
				return fmt.Errorf("--name is required")
			}
			l, err := st.client.CreateLabel(cmd.Context(), name, color)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Created label %s\n", l.Name)
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "label name (required)")
	cmd.Flags().StringVar(&color, "color", "", "hex color, e.g. #ef4444")
	return cmd
}
