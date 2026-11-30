package cli

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

// turnTokenEnv names the variable that the engine sets for an agent turn.
const turnTokenEnv = "COTASK_TURN_TOKEN"

// newDeliverCmd submits the result of an agent turn. The turn token in the
// environment authorizes it, so it works without a login and only inside a
// turn that a workflow step waits for.
func newDeliverCmd(st *appState) *cobra.Command {
	var verdict, file string
	var options []string
	var recommended int
	cmd := &cobra.Command{
		Use:   "deliver [-]",
		Short: "Deliver the result of an agent turn (for agents)",
		Long: "Deliver the result of the current agent turn to the workflow step that waits for it.\n" +
			"The body comes from stdin, or from --file. It works only inside a turn that cotask started.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			token := os.Getenv(turnTokenEnv)
			if token == "" {
				return fmt.Errorf("deliver works only inside an agent turn: %s is not set", turnTokenEnv)
			}
			source := "-"
			if file != "" {
				source = file
			}
			body, err := readTextArg(cmd, source)
			if err != nil {
				return err
			}
			if strings.TrimSpace(body) == "" {
				return errors.New("the delivery body is empty")
			}
			c := NewClient(st.client.BaseURL, token)
			req := map[string]any{"verdict": verdict, "body": body}
			if len(options) > 0 {
				req["options"], req["recommended"] = options, recommended
			}
			if err := c.do(cmd.Context(), http.MethodPost, "/deliver", req, nil); err != nil {
				return fmt.Errorf("the delivery was not accepted: %w", err)
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Delivered. The workflow continues; end your turn now.")
			return nil
		},
	}
	cmd.Flags().StringVar(&verdict, "verdict", "", "the verdict of the delivery, when the step asks for one")
	cmd.Flags().StringVar(&file, "file", "", "read the body from a file")
	cmd.Flags().StringArrayVar(&options, "option", nil, "for the bot of a project: an answer that the person can pick (repeat 2 to 4 times)")
	cmd.Flags().IntVar(&recommended, "recommended", 0, "for the bot of a project: the option that you recommend, from 0")
	return cmd
}

// readTextArg reads a file, or stdin when the path is "-".
func readTextArg(cmd *cobra.Command, path string) (string, error) {
	if path == "-" {
		data, err := io.ReadAll(cmd.InOrStdin())
		return string(data), err
	}
	data, err := os.ReadFile(path)
	return string(data), err
}
