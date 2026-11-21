package workflow

import "fmt"

// Handler kinds of a line of the state table.
const (
	HandlerNone  = ""
	HandlerAgent = "agent"
	HandlerOwner = "owner"
)

// The verdicts of a handler. The verdict decides where the task goes.
const (
	VerdictDone    = "done"    // the task moves to the next state
	VerdictChanges = "changes" // the task moves to the back state
	VerdictBlocked = "blocked" // the run asks for attention
)

// ResultDelivery is the name under which every handler delivers. The task
// context keeps the last one: it is the handoff to the handler that follows.
const ResultDelivery = "result"

// MaxBackMoves is how many times a task can go back from one state before
// the run asks for attention.
const MaxBackMoves = 3

// GeneratedPrefix starts the workflow id and the version id of a binding
// that comes from the state table and not from the workflow library.
const GeneratedPrefix = "state:"

// CleanupID is the generated binding that ends the task context of a task
// in a terminal state.
const CleanupID = GeneratedPrefix + "cleanup"

// Row is one line of the state table of a project, in board order.
type Row struct {
	StateID  string
	State    string
	Category string // backlog | todo | in_progress | done | canceled
	Handler  string // HandlerNone | HandlerAgent | HandlerOwner
	AgentID  string
	SkillID  string
	Next     string // state name, empty for none
	Back     string // state name, empty for none
}

// Unit is one generated workflow: the line of one state, or of a todo state
// and the working state that follows it.
type Unit struct {
	ID         string // GeneratedPrefix + state id
	Def        *Definition
	RoleAgents map[string]string
}

// RoleOf returns the role name of an agent in generated workflows. The task
// context keeps one session for each role, so that an agent continues its
// session when a task comes back to it.
func RoleOf(agentID string) string { return RolePrefix + agentID }

// RolePrefix starts the role name of an agent in generated workflows.
const RolePrefix = "agent_"

// HasHandlers reports whether the table gives work to an agent or the owner.
func HasHandlers(rows []Row) bool {
	for _, r := range rows {
		if r.Handler != HandlerNone {
			return true
		}
	}
	return false
}

// Compile turns the state table into workflows. A line whose handler is the
// owner gives no workflow: the owner is woken by the engine.
func Compile(rows []Row) []Unit {
	var units []Unit
	var terminal []string
	skip := map[string]bool{}
	for i, r := range rows {
		if r.Category == "done" || r.Category == "canceled" {
			terminal = append(terminal, r.State)
			continue
		}
		if r.Handler != HandlerAgent || r.AgentID == "" || skip[r.StateID] {
			continue
		}
		states := []string{r.State}
		work := r
		// A todo state and the working state after it are one unit.
		if r.Category == "todo" && i+1 < len(rows) {
			n := rows[i+1]
			if n.Category == "in_progress" && n.Handler == HandlerAgent && n.AgentID == r.AgentID && n.SkillID == r.SkillID {
				states = append(states, n.State)
				work = n
				skip[n.StateID] = true
			}
		}
		units = append(units, compileUnit(r.StateID, states, work))
	}
	if len(terminal) > 0 {
		units = append(units, Unit{
			ID: CleanupID,
			Def: &Definition{
				Name:        "cleanup",
				Description: "Remove the workspace of a task that is done or canceled",
				On:          Trigger{States: terminal, Tracked: true},
				Steps:       []Step{{ID: "close", Kind: KindClose, Close: CloseCleanup}},
			},
			RoleAgents: map[string]string{},
		})
	}
	return units
}

func compileUnit(stateID string, states []string, work Row) Unit {
	role := RoleOf(work.AgentID)
	exp := &Expect{
		Delivery: ResultDelivery,
		Verdicts: []string{VerdictDone},
		Help:     map[string]string{},
	}
	if work.Next != "" {
		exp.Help[VerdictDone] = fmt.Sprintf("your work in this state is complete; the task moves to %q", work.Next)
	} else {
		exp.Help[VerdictDone] = "your work in this state is complete"
	}
	if work.Back != "" {
		exp.Verdicts = append(exp.Verdicts, VerdictChanges)
		exp.Help[VerdictChanges] = fmt.Sprintf("the work you received is not acceptable; the task goes back to %q with your result as the feedback", work.Back)
	}
	exp.Verdicts = append(exp.Verdicts, VerdictBlocked)
	exp.Help[VerdictBlocked] = "you cannot complete the work; say what is missing, and the owner of the task takes over"

	var steps []Step
	if len(states) > 1 {
		steps = append(steps, Step{ID: "start", Kind: KindTransition, State: work.State})
	}
	steps = append(steps, Step{ID: "work", Kind: KindLaunch, Role: role, Skill: work.SkillID, Expect: exp})
	if work.Next != "" {
		steps = append(steps, Step{ID: "next", Kind: KindTransition, If: "steps.work.outcome == 'done'", State: work.Next})
	}
	if work.Back != "" {
		steps = append(steps, Step{ID: "back", Kind: KindTransition, If: "steps.work.outcome == 'changes'", State: work.Back, Back: true})
	}
	steps = append(steps, Step{
		ID: "blocked", Kind: KindAttention, If: "steps.work.outcome == 'blocked'",
		Text: "The handler is blocked. Read its result in the room.",
	})
	return Unit{
		ID: GeneratedPrefix + stateID,
		Def: &Definition{
			Name:  states[0],
			On:    Trigger{States: states},
			Roles: map[string]Role{role: {}},
			Steps: steps,
		},
		RoleAgents: map[string]string{role: work.AgentID},
	}
}
