package cli

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gump/cotask/server/internal/daemon"
	"github.com/spf13/cobra"
)

// Connect exchanges the code of a connect command for the token of this
// machine.
func (c *Client) Connect(ctx context.Context, code, daemonID, deviceName string) (*AuthResult, error) {
	var res AuthResult
	err := c.do(ctx, http.MethodPost, "/daemon/connect", map[string]string{
		"code": code, "daemonId": daemonID, "deviceName": deviceName,
	}, &res)
	return &res, err
}

// apiURLOf makes the API base URL from the address in a connect command. The
// address can be the address of the web app or of its API.
func apiURLOf(server string) (string, error) {
	server = strings.TrimRight(strings.TrimSpace(server), "/")
	u, err := url.Parse(server)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("%q is not the address of a server (for example https://cotask.example.com)", server)
	}
	if !strings.HasSuffix(u.Path, "/api") {
		server += "/api"
	}
	return server, nil
}

func newConnectCmd(st *appState) *cobra.Command {
	var code string
	var noStart bool
	cmd := &cobra.Command{
		Use:   "connect <server> --token <code>",
		Short: "Connect this machine to a server and start the agent daemon",
		Long: "Connect this machine to a cotask server. Copy the full command from the " +
			"Agents page of the web app: its token works one time, for a short time. " +
			"The server gives this machine a credential of its own, which the CLI and " +
			"the agent daemon then use. No password is necessary.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if code == "" {
				return fmt.Errorf("--token is required: copy the connect command from the Agents page of the web app")
			}
			api, err := apiURLOf(args[0])
			if err != nil {
				return err
			}
			id, err := daemonInstanceID()
			if err != nil {
				return err
			}
			res, err := NewClient(api, "").Connect(cmd.Context(), code, id, deviceName())
			if err != nil {
				return err
			}
			st.cfg.Token = res.Token
			st.cfg.APIURL = api
			if err := st.cfg.Save(); err != nil {
				return fmt.Errorf("save config: %w", err)
			}
			out := cmd.OutOrStdout()
			name := ""
			if res.User != nil {
				name = res.User.Name
			}
			fmt.Fprintf(out, "Connected to %s as %s\n", api, name)
			if noStart {
				return nil
			}
			// A daemon that runs has the old server and the old credential.
			if stopDaemon(cmd.Context()) {
				fmt.Fprintln(out, "daemon stopped")
			}
			st.apiFlag = api
			return startDaemonDetached(cmd, st)
		},
	}
	cmd.Flags().StringVar(&code, "token", "", "the token of the connect command")
	cmd.Flags().BoolVar(&noStart, "no-start", false, "save the credential, but do not start the agent daemon")
	return cmd
}

// stopDaemon stops the agent daemon of this machine. It reports if a daemon
// was stopped.
func stopDaemon(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := daemon.RequestShutdown(ctx); err == nil && waitDaemonGone(5*time.Second) {
		cleanupPidFile()
		return true
	}
	if _, err := daemon.QueryHealth(ctx); err != nil {
		return false
	}
	if killByPidFile() {
		cleanupPidFile()
		return waitDaemonGone(5 * time.Second)
	}
	return false
}
