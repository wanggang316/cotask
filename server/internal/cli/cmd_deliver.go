package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/gump/cotask/server/internal/models"
)

// turnTokenEnv names the variable that the engine sets for an agent turn.
const turnTokenEnv = "COTASK_TURN_TOKEN"

// askBuilder accumulates ordered --ask / --option / --recommended / --multi
// flags into structured questions while preserving legacy --option usage.
type askBuilder struct {
	questions     []models.StructuredQuestion
	legacyOptions []string
	legacyRec     int
}

func (a *askBuilder) addQuestion(text string) {
	a.questions = append(a.questions, models.StructuredQuestion{
		ID:          fmt.Sprintf("q%d", len(a.questions)+1),
		Question:    strings.TrimSpace(text),
		Recommended: -1,
	})
}

func (a *askBuilder) addOption(opt string) {
	if len(a.questions) == 0 {
		a.legacyOptions = append(a.legacyOptions, opt)
		return
	}
	cur := &a.questions[len(a.questions)-1]
	cur.Options = append(cur.Options, opt)
}

func (a *askBuilder) setRecommended(idx int) {
	if len(a.questions) == 0 {
		a.legacyRec = idx
		return
	}
	a.questions[len(a.questions)-1].Recommended = idx
}

func (a *askBuilder) setMulti(multi bool) {
	if len(a.questions) == 0 {
		a.addQuestion("")
	}
	a.questions[len(a.questions)-1].Multi = multi
}

type flagFunc struct {
	typ string
	set func(string) error
}

func (f *flagFunc) String() string   { return "" }
func (f *flagFunc) Type() string     { return f.typ }
func (f *flagFunc) Set(v string) error { return f.set(v) }

// newDeliverCmd submits the result of an agent turn. The turn token in the
// environment authorizes it, so it works without a login and only inside a
// turn that a workflow step waits for.
func newDeliverCmd(st *appState) *cobra.Command {
	var verdict, file, bodyFlag, questionsJSON string
	ab := &askBuilder{}
	cmd := &cobra.Command{
		Use:   "deliver [-]",
		Short: "Deliver the result of an agent turn (for agents)",
		Long: "Deliver the result of the current agent turn to the workflow step that waits for it.\n" +
			"The body comes from stdin, --body, or --file. With --verdict quiet, the body may be omitted.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			token := os.Getenv(turnTokenEnv)
			if token == "" {
				return fmt.Errorf("deliver works only inside an agent turn: %s is not set", turnTokenEnv)
			}
			isQuiet := strings.EqualFold(strings.TrimSpace(verdict), "quiet")
			var body string
			var err error
			switch {
			case file != "":
				body, err = readTextArg(cmd, file)
			case bodyFlag != "":
				body = bodyFlag
			case len(args) == 1:
				body, err = readTextArg(cmd, args[0])
			case isQuiet:
				// Do not block on stdin when quiet verdict is invoked bodylessly.
				body = ""
			default:
				body, err = readTextArg(cmd, "-")
			}
			if err != nil {
				return err
			}
			if strings.TrimSpace(body) == "" && !isQuiet {
				return errors.New("the delivery body is empty")
			}
			c := NewClient(st.client.BaseURL, token)
			req := map[string]any{"verdict": verdict, "body": body}
			if questionsJSON != "" {
				var qs []models.StructuredQuestion
				if err := json.Unmarshal([]byte(questionsJSON), &qs); err != nil {
					return fmt.Errorf("invalid --questions-json: %w", err)
				}
				req["questions"] = qs
			} else if len(ab.questions) > 0 {
				req["questions"] = ab.questions
			} else if len(ab.legacyOptions) > 0 {
				req["options"], req["recommended"] = ab.legacyOptions, ab.legacyRec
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
	cmd.Flags().StringVar(&bodyFlag, "body", "", "delivery body text (optional for --verdict quiet)")
	cmd.Flags().StringVar(&questionsJSON, "questions-json", "", "JSON array of structured questions")
	cmd.Flags().Var(&flagFunc{typ: "string", set: func(v string) error { ab.addQuestion(v); return nil }}, "ask", "structured decision question (repeatable; followed by --option/--recommended/--multi)")
	cmd.Flags().Var(&flagFunc{typ: "string", set: func(v string) error { ab.addOption(v); return nil }}, "option", "quick-reply choice for the current --ask (or legacy single question; 2 to 6 choices)")
	cmd.Flags().Var(&flagFunc{typ: "int", set: func(v string) error {
		n, err := strconv.Atoi(v)
		if err != nil {
			return err
		}
		ab.setRecommended(n)
		return nil
	}}, "recommended", "0-based index of the recommended choice for the current --ask")
	multiFlag := cmd.Flags().VarPF(&flagFunc{typ: "bool", set: func(v string) error {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return err
		}
		ab.setMulti(b)
		return nil
	}}, "multi", "", "allow selecting multiple options for the current --ask")
	multiFlag.NoOptDefVal = "true"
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
