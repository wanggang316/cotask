package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

// appState carries the resolved config and client built once in
// PersistentPreRunE and shared by all subcommands.
type appState struct {
	apiFlag  string
	teamFlag string
	cfg      *Config
	client   *Client
}

// NewRootCmd builds the full cobra command tree. version is injected from main
// so the binary can stamp its build version.
func NewRootCmd(version string) *cobra.Command {
	st := &appState{}

	root := &cobra.Command{
		Use:           "cotask",
		Short:         "cotask is a Linear-style task manager CLI",
		Long:          "cotask is a command-line client for the cotask task manager.",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
		// Resolve config + client before every command except those that don't
		// need them (handled per-command by simply not using st.client).
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := LoadConfig()
			if err != nil {
				return err
			}
			st.cfg = cfg
			apiURL := resolveAPIURL(st.apiFlag, cfg)
			token := resolveToken(cfg)
			st.client = NewClient(apiURL, token)
			st.client.Team = resolveTeam(st.teamFlag, cfg)
			return nil
		},
		PersistentPostRun: func(cmd *cobra.Command, _ []string) {
			printUpdateNotice(cmd)
		},
	}

	root.PersistentFlags().StringVar(&st.apiFlag, "api", "", "API base URL (overrides COTASK_API and config)")
	root.PersistentFlags().StringVar(&st.teamFlag, "team", "", "team slug or id (overrides COTASK_TEAM and config)")
	root.SetVersionTemplate("cotask {{.Version}}\n")

	root.AddCommand(
		newLoginCmd(st),
		newRegisterCmd(st),
		newLogoutCmd(st),
		newConnectCmd(st),
		newWhoamiCmd(st),
		newTeamCmd(st),
		newProjectCmd(st),
		newBotCmd(st),
		newMailCmd(st),
		newTaskCmd(st),
		newLabelCmd(st),
		newDaemonCmd(st),
		newMachineCmd(st),
		newDeliverCmd(st),
		newAttachCmd(st),
		newFilesCmd(st),
		newRoomCmd(st),
		newScheduleCmd(st),
		newUpgradeCmd(st),
	)
	return root
}

// requireToken returns an error if no auth token is available, guiding the user
// to log in first.
func (s *appState) requireToken() error {
	if s.client == nil || s.client.Token == "" {
		return fmt.Errorf("not authenticated: copy the connect command from the Agents page of the web app, or run `cotask login` (or set COTASK_TOKEN)")
	}
	return nil
}
