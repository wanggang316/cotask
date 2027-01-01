package workflow

import "strings"

const (
	// DirectPrefix marks bindings synthesized for direct agent assignment on
	// project-less tasks and lightweight projects with no workflows or handlers.
	DirectPrefix = "direct:"
	// DirectWorkPrefix encodes the assigned agent ID in the workflow/version ID
	// so reassigning to another agent cancels the old run and starts the new one.
	DirectWorkPrefix = DirectPrefix + "work:"
	// DirectCleanupID cleans up a direct task's workspace when it reaches a
	// terminal state.
	DirectCleanupID = DirectPrefix + "cleanup"
)

const directWorkPrompt = `You are assigned to work directly on task **${{ task.identifier }}**: ${{ task.title }}.

## Task

${{ task.description }}

Work in the prepared workspace and deliver your result when complete or if you are blocked.`

const directWorkResumePrompt = `Task **${{ task.identifier }}** (${{ task.title }}) needs your next turn. Review any new messages in the room and continue working on the task.`

// CompileDirectWork synthesizes a direct-execution workflow for agentID across
// the given todo and in_progress state names.
func CompileDirectWork(agentID string, todoStates, inProgressStates []string) Unit {
	role := RoleOf(agentID)
	states := make([]string, 0, len(todoStates)+len(inProgressStates))
	seen := map[string]bool{}
	for _, s := range append(append([]string(nil), todoStates...), inProgressStates...) {
		k := strings.ToLower(strings.TrimSpace(s))
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		states = append(states, s)
	}
	if len(states) == 0 {
		states = []string{"todo", "in_progress"}
	}

	var steps []Step
	if len(todoStates) > 0 && len(inProgressStates) > 0 {
		steps = append(steps, Step{
			ID:    "start",
			Kind:  KindTransition,
			If:    "task.category == 'todo'",
			State: inProgressStates[0],
		})
	}
	steps = append(steps, Step{
		ID:           "work",
		Kind:         KindLaunch,
		Role:         role,
		Prompt:       directWorkPrompt,
		ResumePrompt: directWorkResumePrompt,
		Expect: &Expect{
			Delivery: ResultDelivery,
			Verdicts: []string{VerdictDone, VerdictBlocked},
			Help: map[string]string{
				VerdictDone:    "your work on this task is complete",
				VerdictBlocked: "you are blocked and need help from a person",
			},
		},
	})
	steps = append(steps, Step{
		ID:   "blocked",
		Kind: KindAttention,
		If:   "steps.work.outcome == 'blocked'",
		Text: "The assigned agent is blocked. Read its result in the room.",
	})

	return Unit{
		ID: DirectWorkPrefix + agentID,
		Def: &Definition{
			Name:        "direct",
			Description: "Direct execution by the assigned agent",
			On:          Trigger{States: states},
			Roles:       map[string]Role{role: {}},
			Steps:       steps,
		},
		RoleAgents: map[string]string{role: agentID},
	}
}

// CompileDirectCleanup synthesizes the terminal cleanup binding for direct tasks.
func CompileDirectCleanup(terminalStates []string) Unit {
	states := make([]string, 0, len(terminalStates))
	seen := map[string]bool{}
	for _, s := range terminalStates {
		k := strings.ToLower(strings.TrimSpace(s))
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		states = append(states, s)
	}
	if len(states) == 0 {
		states = []string{"done", "canceled"}
	}
	return Unit{
		ID: DirectCleanupID,
		Def: &Definition{
			Name:        "cleanup",
			Description: "Remove the workspace of a direct task that is done or canceled",
			On:          Trigger{States: states, Tracked: true},
			Steps:       []Step{{ID: "close", Kind: KindClose, Close: CloseCleanup}},
		},
		RoleAgents: map[string]string{},
	}
}
