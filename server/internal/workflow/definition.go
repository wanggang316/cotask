// Package workflow defines the content of a workflow version: a typed tree of
// steps with stable ids. It parses the YAML import format, validates a
// definition and evaluates its expressions. It does no I/O and knows nothing
// about runs; package engine executes definitions.
package workflow

import (
	"encoding/json"
	"fmt"
)

// Kind is the verb of a step. Each step has exactly one kind.
type Kind string

const (
	KindLaunch     Kind = "launch"     // first turn of a role
	KindMessage    Kind = "message"    // next turn of a launched role
	KindRun        Kind = "run"        // shell command on the daemon
	KindWait       Kind = "wait"       // block until an expression is true
	KindInput      Kind = "input"      // block until a person writes in the room
	KindSet        Kind = "set"        // update run state
	KindWhile      Kind = "while"      // loop over child steps
	KindTransition Kind = "transition" // move the task to a state, comment
	KindAttention  Kind = "attention"  // stop and ask for a person
	KindNote       Kind = "note"       // text for the next turn's prompt
	KindClose      Kind = "close"      // end the task context
)

// Interrupt policies for a run whose task left the workflow's trigger states.
const (
	InterruptCancel     = "cancel"
	InterruptFinishStep = "finish-step"
)

// Close modes.
const (
	CloseCleanup = "cleanup"
	CloseKeep    = "keep"
)

// Definition is the canonical, immutable content of one workflow version.
type Definition struct {
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	On          Trigger           `json:"on"`
	OnInterrupt string            `json:"onInterrupt,omitempty"`
	Inputs      map[string]Input  `json:"inputs,omitempty"`
	Roles       map[string]Role   `json:"roles,omitempty"`
	State       map[string]any    `json:"state,omitempty"`
	Prompts     map[string]string `json:"prompts,omitempty"`
	Steps       []Step            `json:"steps"`
}

// Trigger binds a workflow to task states.
type Trigger struct {
	States []string `json:"states"`
	// Tracked limits the workflow to tasks that already have a task context.
	Tracked bool `json:"tracked,omitempty"`
}

// Input declares one parameter that a project can set when it enables the
// workflow.
type Input struct {
	Type        string   `json:"type"` // string | number | boolean | choice
	Default     any      `json:"default,omitempty"`
	Required    *bool    `json:"required,omitempty"`
	Min         *float64 `json:"min,omitempty"`
	Max         *float64 `json:"max,omitempty"`
	Options     []string `json:"options,omitempty"`
	Description string   `json:"description,omitempty"`
}

// Role declares one agent participant. The project binds it to an agent.
type Role struct {
	// MaxAttempts is the maximum number of turns for one launch or message
	// step, the first turn included. Zero means DefaultMaxAttempts.
	MaxAttempts int `json:"maxAttempts,omitempty"`
}

// DefaultMaxAttempts applies to a role that does not set maxAttempts.
const DefaultMaxAttempts = 3

// Attempts returns the effective turn limit of the role.
func (r Role) Attempts() int {
	if r.MaxAttempts <= 0 {
		return DefaultMaxAttempts
	}
	return r.MaxAttempts
}

// Expect is the delivery contract of a launch or message step.
type Expect struct {
	Delivery       string   `json:"delivery"`
	Format         string   `json:"format,omitempty"` // markdown | text | json
	Sections       []string `json:"sections,omitempty"`
	Verdicts       []string `json:"verdicts,omitempty"`
	TimeoutMinutes int      `json:"timeoutMinutes,omitempty"`
	OnTimeout      string   `json:"onTimeout,omitempty"` // attention | skip | cancel
	Strict         bool     `json:"strict,omitempty"`
	// Help tells the agent what each verdict means, by verdict.
	Help map[string]string `json:"help,omitempty"`
}

// Step is one node of the step tree. Only the fields of its kind are set.
type Step struct {
	ID              string `json:"id"`
	Kind            Kind   `json:"kind"`
	Name            string `json:"name,omitempty"`
	If              string `json:"if,omitempty"`
	TimeoutMinutes  int    `json:"timeoutMinutes,omitempty"`
	ContinueOnError bool   `json:"continueOnError,omitempty"`

	// launch, message
	Role            string  `json:"role,omitempty"`
	Prompt          string  `json:"prompt,omitempty"`
	PromptRef       string  `json:"promptRef,omitempty"`
	ResumePrompt    string  `json:"resumePrompt,omitempty"`
	ResumePromptRef string  `json:"resumePromptRef,omitempty"`
	Expect          *Expect `json:"expect,omitempty"`
	// FreshSession forces a clean agent session without reusing prior session
	// context (useful for blind or cross-agent review steps).
	FreshSession bool `json:"freshSession,omitempty" yaml:"freshSession,omitempty"`
	// Skill is the id of the skill that the role follows. The engine then
	// builds the prompt; the step has no prompt of its own.
	Skill string `json:"skill,omitempty"`

	// run
	Run              string            `json:"run,omitempty"`
	WorkingDirectory string            `json:"workingDirectory,omitempty"`
	Env              map[string]string `json:"env,omitempty"`

	// wait
	Until string `json:"until,omitempty"`

	// set
	Set map[string]any `json:"set,omitempty"`

	// while
	While         string `json:"while,omitempty"`
	MaxIterations int    `json:"maxIterations,omitempty"`
	Steps         []Step `json:"steps,omitempty"`

	// transition
	State   string `json:"state,omitempty"`
	Comment string `json:"comment,omitempty"`
	// Back marks a transition that sends the task back. The engine limits
	// how many times a task goes back from one state.
	Back bool `json:"back,omitempty"`

	// attention, note, input (the question shown to the person)
	Text string `json:"text,omitempty"`

	// close
	Close string `json:"close,omitempty"`
}

// DefaultMaxIterations bounds a while step that does not set maxIterations.
const DefaultMaxIterations = 10

// Iterations returns the effective iteration limit of a while step.
func (s *Step) Iterations() int {
	if s.MaxIterations <= 0 {
		return DefaultMaxIterations
	}
	return s.MaxIterations
}

// ParseJSON decodes the canonical form of a definition.
func ParseJSON(data []byte) (*Definition, error) {
	var d Definition
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, fmt.Errorf("parse workflow definition: %w", err)
	}
	return &d, nil
}

// JSON encodes the canonical form of a definition.
func (d *Definition) JSON() ([]byte, error) { return json.Marshal(d) }

// Index gives constant-time navigation in the step tree of one definition.
type Index struct {
	steps   map[string]*Step
	parent  map[string]*Step // nil for a root step
	sibling map[string]*Step // next sibling, nil for the last
	order   []*Step          // depth-first
}

// NewIndex builds the navigation index. Step ids must be unique; Validate
// reports duplicates.
func NewIndex(d *Definition) *Index {
	ix := &Index{
		steps:   map[string]*Step{},
		parent:  map[string]*Step{},
		sibling: map[string]*Step{},
	}
	var walk func(list []Step, parent *Step)
	walk = func(list []Step, parent *Step) {
		for i := range list {
			s := &list[i]
			ix.steps[s.ID] = s
			ix.parent[s.ID] = parent
			if i+1 < len(list) {
				ix.sibling[s.ID] = &list[i+1]
			}
			ix.order = append(ix.order, s)
			walk(s.Steps, s)
		}
	}
	walk(d.Steps, nil)
	return ix
}

// Step returns the step with the given id, or nil.
func (ix *Index) Step(id string) *Step { return ix.steps[id] }

// Parent returns the while step that contains the step, or nil at the root.
func (ix *Index) Parent(id string) *Step { return ix.parent[id] }

// NextSibling returns the step that follows in the same list, or nil.
func (ix *Index) NextSibling(id string) *Step { return ix.sibling[id] }

// All returns every step in depth-first order.
func (ix *Index) All() []*Step { return ix.order }

// EnclosingLoop returns the nearest while step that contains the step, or nil.
func (ix *Index) EnclosingLoop(id string) *Step { return ix.parent[id] }

// PromptText resolves the prompt of a step: inline text, or the named prompt.
func (d *Definition) PromptText(inline, ref string) string {
	if inline != "" {
		return inline
	}
	return d.Prompts[ref]
}
