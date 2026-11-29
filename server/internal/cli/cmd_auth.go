package cli

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// readPassword reads a password from --password, then a piped stdin, then an
// interactive no-echo prompt. The order lets scripts pipe a password while
// interactive users get a hidden prompt.
func readPassword(flagVal string) (string, error) {
	if flagVal != "" {
		return flagVal, nil
	}
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		// stdin is piped/redirected: read a single line.
		sc := bufio.NewScanner(os.Stdin)
		if sc.Scan() {
			return strings.TrimRight(sc.Text(), "\r\n"), nil
		}
		if err := sc.Err(); err != nil {
			return "", err
		}
		return "", fmt.Errorf("no password provided on stdin")
	}
	fmt.Fprint(os.Stderr, "Password: ")
	b, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// promptLine prints a prompt to stderr and reads a trimmed line from stdin.
func promptLine(label string) (string, error) {
	fmt.Fprint(os.Stderr, label)
	sc := bufio.NewScanner(os.Stdin)
	if sc.Scan() {
		return strings.TrimSpace(sc.Text()), nil
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("no input provided")
}

func newLoginCmd(st *appState) *cobra.Command {
	var email, password string
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Authenticate and save a token",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if email == "" {
				v, err := promptLine("Email: ")
				if err != nil {
					return err
				}
				email = v
			}
			pw, err := readPassword(password)
			if err != nil {
				return err
			}
			res, err := st.client.Login(cmd.Context(), email, pw)
			if err != nil {
				return err
			}
			st.cfg.Token = res.Token
			st.cfg.APIURL = st.client.BaseURL
			st.client.Token = res.Token
			team := loginTeam(cmd, st)
			if err := st.cfg.Save(); err != nil {
				return fmt.Errorf("save config: %w", err)
			}
			name := email
			if res.User != nil && res.User.Name != "" {
				name = res.User.Name
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Logged in as %s\n", name)
			if team != "" {
				fmt.Fprintf(cmd.OutOrStdout(), "Using team %s\n", team)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&email, "email", "", "account email")
	cmd.Flags().StringVar(&password, "password", "", "account password (insecure; prefer the prompt)")
	return cmd
}

func newRegisterCmd(st *appState) *cobra.Command {
	var email, name, password string
	cmd := &cobra.Command{
		Use:   "register",
		Short: "Register a user (the first user, or as the sign-up policy of the server allows)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if email == "" {
				v, err := promptLine("Email: ")
				if err != nil {
					return err
				}
				email = v
			}
			if name == "" {
				v, err := promptLine("Name: ")
				if err != nil {
					return err
				}
				name = v
			}
			pw, err := readPassword(password)
			if err != nil {
				return err
			}
			res, err := st.client.Register(cmd.Context(), email, pw, name)
			if err != nil {
				return err
			}
			st.cfg.Token = res.Token
			st.cfg.APIURL = st.client.BaseURL
			if err := st.cfg.Save(); err != nil {
				return fmt.Errorf("save config: %w", err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Registered and logged in as %s\n", name)
			return nil
		},
	}
	cmd.Flags().StringVar(&email, "email", "", "account email")
	cmd.Flags().StringVar(&name, "name", "", "display name")
	cmd.Flags().StringVar(&password, "password", "", "account password (insecure; prefer the prompt)")
	return cmd
}

func newLogoutCmd(st *appState) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Clear the saved token",
		RunE: func(cmd *cobra.Command, _ []string) error {
			st.cfg.Token = ""
			if err := st.cfg.Save(); err != nil {
				return fmt.Errorf("save config: %w", err)
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Logged out")
			return nil
		},
	}
}

func newWhoamiCmd(st *appState) *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Show the current user",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			u, err := st.client.Me(cmd.Context())
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s <%s>\n", u.Name, u.Email)
			return nil
		},
	}
}

// loginTeam keeps the saved team when the user is still a member of it, and
// else selects the only team of the user. It returns the slug of the team,
// or "" when the user must run `cotask team use`.
func loginTeam(cmd *cobra.Command, st *appState) string {
	teams, err := st.client.ListTeams(cmd.Context())
	if err != nil {
		return ""
	}
	for _, t := range teams {
		if st.cfg.Team == t.Slug || st.cfg.Team == t.ID {
			st.cfg.Team = t.Slug
			return t.Slug
		}
	}
	st.cfg.Team = ""
	if len(teams) == 1 {
		st.cfg.Team = teams[0].Slug
	}
	return st.cfg.Team
}
