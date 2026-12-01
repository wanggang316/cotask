package cli

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/gump/cotask/server/internal/models"
	"github.com/spf13/cobra"
)

// ListRuntimes returns the runtimes of the user: one for each agent CLI of
// each machine.
func (c *Client) ListRuntimes(ctx context.Context) ([]models.Runtime, error) {
	var out []models.Runtime
	err := c.do(ctx, http.MethodGet, "/runtimes", nil, &out)
	return out, err
}

// RenameMachine gives a machine a name. An empty name goes back to the device
// name that its daemon reports.
func (c *Client) RenameMachine(ctx context.Context, daemonID, name string) error {
	return c.do(ctx, http.MethodPatch, "/machines/"+url.PathEscape(daemonID), map[string]string{"name": name}, nil)
}

// machine is the runtimes of one daemon id.
type machine struct {
	DaemonID, Name, DeviceName string
	Online                     bool
	Providers                  []string
}

// groupMachines puts runtimes together by their machine, in the order in which
// the machines first appear.
func groupMachines(runtimes []models.Runtime) []machine {
	var out []machine
	index := map[string]int{}
	for _, rt := range runtimes {
		i, ok := index[rt.DaemonID]
		if !ok {
			i = len(out)
			index[rt.DaemonID] = i
			out = append(out, machine{DaemonID: rt.DaemonID, Name: rt.Name, DeviceName: rt.DeviceName})
		}
		m := &out[i]
		m.Online = m.Online || rt.Status == "online"
		m.Providers = append(m.Providers, rt.Provider)
	}
	for i := range out {
		sort.Strings(out[i].Providers)
	}
	return out
}

func newMachineCmd(st *appState) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "machine",
		Aliases: []string{"machines"},
		Short:   "List and rename your connected machines",
	}
	cmd.AddCommand(newMachineListCmd(st), newMachineRenameCmd(st))
	return cmd
}

func newMachineListCmd(st *appState) *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List your machines and the agent CLIs on each",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			runtimes, err := st.client.ListRuntimes(cmd.Context())
			if err != nil {
				return err
			}
			machines := groupMachines(runtimes)
			if len(machines) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No machines. Run the connect command from the Agents page of the web app.")
				return nil
			}
			this, _ := daemonInstanceID()
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, header("NAME\tSTATUS\tAGENTS\tID"))
			for _, m := range machines {
				name := m.Name
				if m.DaemonID == this {
					name += " (this machine)"
				}
				status := "offline"
				if m.Online {
					status = "online"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", name, status, strings.Join(m.Providers, ", "), m.DaemonID)
			}
			return tw.Flush()
		},
	}
}

func newMachineRenameCmd(st *appState) *cobra.Command {
	var id string
	cmd := &cobra.Command{
		Use:   "rename <name>",
		Short: "Rename a machine (this machine unless --id is given)",
		Long: "Rename a machine. The name shows in the web and iOS apps and stays when the daemon\n" +
			"registers again. An empty name (\"\") goes back to the device name of the machine.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			if id == "" {
				var err error
				if id, err = daemonInstanceID(); err != nil {
					return err
				}
			}
			name := strings.TrimSpace(args[0])
			if err := st.client.RenameMachine(cmd.Context(), id, name); err != nil {
				return err
			}
			if name == "" {
				fmt.Fprintln(cmd.OutOrStdout(), "The machine has its device name again.")
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "Renamed the machine to %s\n", name)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&id, "id", "", "the id of the machine, from `cotask machine list`")
	return cmd
}
