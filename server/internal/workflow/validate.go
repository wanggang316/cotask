package workflow

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Issue is one problem that Validate found in a definition.
type Issue struct {
	Code    string `json:"code"`
	StepID  string `json:"stepId,omitempty"`
	Message string `json:"message"`
}

func (i Issue) String() string {
	if i.StepID != "" {
		return fmt.Sprintf("%s (step %s): %s", i.Code, i.StepID, i.Message)
	}
	return fmt.Sprintf("%s: %s", i.Code, i.Message)
}

// Issues is the result of Validate. An empty list means the definition is
// valid.
type Issues []Issue

// Err returns nil for an empty list, else one error that lists every issue.
func (is Issues) Err() error {
	if len(is) == 0 {
		return nil
	}
	lines := make([]string, len(is))
	for i, issue := range is {
		lines[i] = issue.String()
	}
	return fmt.Errorf("invalid workflow: %s", strings.Join(lines, "; "))
}

// Has reports whether the list contains an issue with the code.
func (is Issues) Has(code string) bool {
	for _, i := range is {
		if i.Code == code {
			return true
		}
	}
	return false
}

var (
	idPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	namePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
)

// Fields of the fixed objects that an expression can read.
var (
	taskFields      = set("id", "identifier", "title", "description", "state", "labels", "priority")
	projectFields   = set("id", "key", "name")
	workspaceFields = set("path", "branch", "base")
	roleFields      = set("agent", "session")
	deliveryFields  = set("verdict", "body")
	stepFields      = set("outcome", "outputs")

	// taskUnsafe are the task fields that a person writes freely. A shell
	// command must not interpolate them.
	taskUnsafe = set("title", "description", "labels")
)

func set(keys ...string) map[string]bool {
	m := make(map[string]bool, len(keys))
	for _, k := range keys {
		m[k] = true
	}
	return m
}

// Validate checks a definition against every rule that does not depend on a
// project. The store checks the rules of a project: its states, its role
// bindings, and one workflow for each state.
func Validate(d *Definition) Issues {
	v := &validator{
		def:        d,
		ids:        map[string]bool{},
		launched:   map[string]bool{},
		deliveries: map[string]bool{},
		tainted:    map[string]bool{},
	}
	v.run()
	return v.issues
}

type validator struct {
	def        *Definition
	issues     Issues
	ids        map[string]bool
	launched   map[string]bool // roles launched so far, in document order
	deliveries map[string]bool
	tainted    map[string]bool // state keys that carry unsafe text
}

func (v *validator) add(code, stepID, format string, args ...any) {
	v.issues = append(v.issues, Issue{Code: code, StepID: stepID, Message: fmt.Sprintf(format, args...)})
}

func (v *validator) run() {
	d := v.def
	if strings.TrimSpace(d.Name) == "" {
		v.add("NAME_REQUIRED", "", "the workflow needs a name")
	}
	if len(d.On.States) == 0 {
		v.add("TRIGGER_REQUIRED", "", "on.states needs at least one state")
	}
	switch d.OnInterrupt {
	case "", InterruptCancel, InterruptFinishStep:
	default:
		v.add("INTERRUPT_INVALID", "", "onInterrupt must be cancel or finish-step, not %q", d.OnInterrupt)
	}
	if len(d.Steps) == 0 {
		v.add("STEPS_REQUIRED", "", "the workflow needs at least one step")
	}

	for name, in := range d.Inputs {
		v.input(name, in)
	}
	for name := range d.Roles {
		if !namePattern.MatchString(name) {
			v.add("NAME_INVALID", "", "role %q: use lower case letters, digits and _", name)
		}
	}
	for name, val := range d.State {
		if !namePattern.MatchString(name) {
			v.add("NAME_INVALID", "", "state key %q: use lower case letters, digits and _", name)
		}
		switch val.(type) {
		case nil, string, bool, int, int64, float64:
		default:
			v.add("STATE_INVALID", "", "state key %q: the initial value must be a scalar", name)
		}
	}

	// Collect ids and deliveries first: an expression can read a later step.
	ix := NewIndex(d)
	for _, s := range ix.All() {
		switch {
		case s.ID == "":
			v.add("ID_REQUIRED", "", "a %s step has no id", s.Kind)
		case !idPattern.MatchString(s.ID):
			v.add("ID_INVALID", s.ID, "use lower case letters, digits, - and _")
		case v.ids[s.ID]:
			v.add("ID_DUPLICATE", s.ID, "two steps have this id")
		}
		v.ids[s.ID] = true
		if s.Expect != nil && s.Expect.Delivery != "" {
			v.deliveries[s.Expect.Delivery] = true
		}
	}
	v.findTaint(ix)
	v.steps(d.Steps, false)
}

func (v *validator) input(name string, in Input) {
	if !namePattern.MatchString(name) {
		v.add("NAME_INVALID", "", "input %q: use lower case letters, digits and _", name)
	}
	switch in.Type {
	case "string", "boolean":
	case "number":
		if def, ok := toFloat(in.Default); ok {
			if in.Min != nil && def < *in.Min || in.Max != nil && def > *in.Max {
				v.add("INPUT_INVALID", "", "input %q: the default is outside min and max", name)
			}
		}
	case "choice":
		if len(in.Options) == 0 {
			v.add("INPUT_INVALID", "", "input %q: a choice needs options", name)
		}
	default:
		v.add("INPUT_INVALID", "", "input %q: type must be string, number, boolean or choice", name)
	}
}

func (v *validator) steps(list []Step, inLoop bool) {
	for i := range list {
		v.step(&list[i], inLoop)
	}
}

func (v *validator) step(s *Step, inLoop bool) {
	if s.If != "" {
		v.expr(s, s.If, inLoop, false)
	}
	if s.TimeoutMinutes < 0 {
		v.add("TIMEOUT_INVALID", s.ID, "timeoutMinutes must not be negative")
	}

	switch s.Kind {
	case KindLaunch, KindMessage:
		v.agentStep(s, inLoop)
	case KindRun:
		if strings.TrimSpace(s.Run) == "" {
			v.add("RUN_REQUIRED", s.ID, "run needs a command")
		}
		v.template(s, s.Run, inLoop, true)
		v.template(s, s.WorkingDirectory, inLoop, true)
		for _, val := range s.Env {
			v.template(s, val, inLoop, false)
		}
	case KindWait:
		if s.Until == "" {
			v.add("UNTIL_REQUIRED", s.ID, "wait needs until")
		} else {
			v.expr(s, s.Until, inLoop, false)
		}
	case KindInput:
		v.template(s, s.Text, inLoop, false)
	case KindSet:
		if len(s.Set) == 0 {
			v.add("SET_REQUIRED", s.ID, "set needs at least one key")
		}
		for key, val := range s.Set {
			if _, ok := v.def.State[key]; !ok {
				v.add("SET_UNKNOWN", s.ID, "state key %q is not declared in state", key)
			}
			if str, ok := val.(string); ok {
				v.template(s, str, inLoop, false)
			}
		}
	case KindWhile:
		if s.While == "" {
			v.add("WHILE_REQUIRED", s.ID, "while needs a condition")
		} else {
			v.expr(s, s.While, true, false)
		}
		if len(s.Steps) == 0 {
			v.add("STEPS_REQUIRED", s.ID, "while needs at least one step")
		}
		v.steps(s.Steps, true)
	case KindTransition:
		if s.State == "" && s.Comment == "" {
			v.add("TRANSITION_REQUIRED", s.ID, "transition needs a state or a comment")
		}
		v.template(s, s.State, inLoop, false)
		v.template(s, s.Comment, inLoop, false)
	case KindAttention, KindNote:
		if strings.TrimSpace(s.Text) == "" {
			v.add("TEXT_REQUIRED", s.ID, "%s needs text", s.Kind)
		}
		v.template(s, s.Text, inLoop, false)
	case KindClose:
		if s.Close != CloseCleanup && s.Close != CloseKeep {
			v.add("CLOSE_INVALID", s.ID, "close must be cleanup or keep")
		}
	default:
		v.add("KIND_UNKNOWN", s.ID, "unknown step kind %q", s.Kind)
	}

	if s.Kind != KindWhile && len(s.Steps) > 0 {
		v.add("STEPS_INVALID", s.ID, "only a while step has child steps")
	}
}

func (v *validator) agentStep(s *Step, inLoop bool) {
	role, ok := v.def.Roles[s.Role]
	if !ok {
		v.add("ROLE_UNKNOWN", s.ID, "role %q is not declared in roles", s.Role)
	}

	if s.Kind == KindLaunch {
		if inLoop {
			v.add("LAUNCH_IN_LOOP", s.ID, "launch cannot be inside while; use message")
		}
		if v.launched[s.Role] {
			v.add("LAUNCH_TWICE", s.ID, "role %q is launched more than once; use message", s.Role)
		}
		v.launched[s.Role] = true
		if ok && role.Attempts() > 1 && s.ResumePrompt == "" && s.ResumePromptRef == "" {
			v.add("RESUME_REQUIRED", s.ID, "role %q can take more than one turn, so launch needs resumePrompt", s.Role)
		}
	} else {
		if !v.launched[s.Role] {
			v.add("MESSAGE_BEFORE_LAUNCH", s.ID, "role %q has no launch step before this message", s.Role)
		}
		if s.ResumePrompt != "" || s.ResumePromptRef != "" {
			v.add("RESUME_INVALID", s.ID, "resumePrompt belongs to launch only")
		}
	}

	v.prompt(s, "prompt", s.Prompt, s.PromptRef, true, inLoop)
	v.prompt(s, "resumePrompt", s.ResumePrompt, s.ResumePromptRef, false, inLoop)

	if e := s.Expect; e != nil {
		if !idPattern.MatchString(e.Delivery) {
			v.add("EXPECT_INVALID", s.ID, "expect.delivery needs a name of lower case letters, digits, - and _")
		}
		switch e.Format {
		case "", "markdown", "text", "json":
		default:
			v.add("EXPECT_INVALID", s.ID, "expect.format must be markdown, text or json")
		}
		if n := len(e.Verdicts); n == 1 || n > 4 {
			v.add("EXPECT_INVALID", s.ID, "expect.verdicts needs 2 to 4 values")
		}
		switch e.OnTimeout {
		case "", "attention", "skip", "cancel":
		default:
			v.add("EXPECT_INVALID", s.ID, "expect.onTimeout must be attention, skip or cancel")
		}
	}
}

func (v *validator) prompt(s *Step, field, inline, ref string, required, inLoop bool) {
	switch {
	case inline != "" && ref != "":
		v.add("PROMPT_INVALID", s.ID, "%s: write the text or name a prompt, not both", field)
	case inline == "" && ref == "":
		if required {
			v.add("PROMPT_REQUIRED", s.ID, "%s is required", field)
		}
	case ref != "":
		text, ok := v.def.Prompts[ref]
		if !ok {
			v.add("PROMPT_NOT_FOUND", s.ID, "%s: prompt %q is not in prompts", field, ref)
			return
		}
		v.template(s, text, inLoop, false)
	default:
		v.template(s, inline, inLoop, false)
	}
}

// template checks every ${{ }} expression of a string.
func (v *validator) template(s *Step, text string, inLoop, shell bool) {
	if text == "" {
		return
	}
	exprs, err := TemplateExprs(text)
	if err != nil {
		v.add("EXPR_INVALID", s.ID, "%v", err)
		return
	}
	for _, e := range exprs {
		v.expr(s, e, inLoop, shell)
	}
}

// expr checks one bare expression: it compiles, every name exists, and a
// shell command does not interpolate unsafe text.
func (v *validator) expr(s *Step, src string, inLoop, shell bool) {
	if _, err := CompileExpr(src); err != nil {
		v.add("EXPR_INVALID", s.ID, "%v", err)
		return
	}
	refs, err := Refs(src)
	if err != nil {
		v.add("EXPR_INVALID", s.ID, "%v", err)
		return
	}
	for _, ref := range refs {
		if msg := v.checkRef(ref, inLoop); msg != "" {
			v.add("NAME_UNKNOWN", s.ID, "%s in %q", msg, src)
		}
		if shell && v.unsafe(ref) {
			v.add("UNSAFE_INTERPOLATION", s.ID, "%s holds text that a person or an agent wrote; pass it through env", ref)
		}
	}
}

// checkRef returns a message when the name does not exist.
func (v *validator) checkRef(ref Ref, inLoop bool) string {
	root := ref[0]
	arg := func(i int) string {
		if len(ref) > i {
			return ref[i]
		}
		return ""
	}
	field := func(i int, allowed map[string]bool, what string) string {
		if f := arg(i); f != "" && !allowed[f] {
			return fmt.Sprintf("%s has no field %q", what, f)
		}
		return ""
	}
	switch root {
	case "exists":
		return ""
	case "inputs":
		if name := arg(1); name != "" {
			if _, ok := v.def.Inputs[name]; !ok {
				return fmt.Sprintf("input %q is not declared", name)
			}
		}
	case "state":
		if name := arg(1); name != "" {
			if _, ok := v.def.State[name]; !ok {
				return fmt.Sprintf("state key %q is not declared", name)
			}
		}
	case "task":
		return field(1, taskFields, "task")
	case "project":
		return field(1, projectFields, "project")
	case "workspace":
		return field(1, workspaceFields, "workspace")
	case "roles":
		if name := arg(1); name != "" {
			if _, ok := v.def.Roles[name]; !ok {
				return fmt.Sprintf("role %q is not declared", name)
			}
		}
		return field(2, roleFields, "a role")
	case "deliveries":
		if name := arg(1); name != "" && !v.deliveries[name] {
			return fmt.Sprintf("no step expects a delivery named %q", name)
		}
		return field(2, deliveryFields, "a delivery")
	case "steps":
		if id := arg(1); id != "" && !v.ids[id] {
			return fmt.Sprintf("no step has the id %q", id)
		}
		return field(2, stepFields, "a step")
	case "loop":
		if !inLoop {
			return "loop is available only inside while"
		}
		if f := arg(1); f != "" && f != "iteration" {
			return fmt.Sprintf("loop has no field %q", f)
		}
	default:
		return fmt.Sprintf("unknown name %q", root)
	}
	return ""
}

// unsafe reports whether the name can hold text that a person or an agent
// wrote.
func (v *validator) unsafe(ref Ref) bool {
	if len(ref) < 2 {
		// A whole object, such as task or deliveries, includes unsafe fields.
		return ref[0] == "task" || ref[0] == "deliveries" || ref[0] == "steps"
	}
	switch ref[0] {
	case "task":
		return taskUnsafe[ref[1]]
	case "deliveries":
		return true
	case "steps":
		return len(ref) < 3 || ref[2] == "outputs"
	case "state":
		return v.tainted[ref[1]]
	}
	return false
}

// findTaint marks the state keys that a set step fills from unsafe names. It
// repeats until no new key is found, because one key can feed another.
func (v *validator) findTaint(ix *Index) {
	for changed := true; changed; {
		changed = false
		for _, s := range ix.All() {
			if s.Kind != KindSet {
				continue
			}
			keys := make([]string, 0, len(s.Set))
			for k := range s.Set {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, key := range keys {
				str, ok := s.Set[key].(string)
				if !ok || v.tainted[key] {
					continue
				}
				exprs, err := TemplateExprs(str)
				if err != nil {
					continue
				}
				for _, e := range exprs {
					refs, err := Refs(e)
					if err != nil {
						continue
					}
					for _, ref := range refs {
						if v.unsafe(ref) {
							v.tainted[key] = true
							changed = true
						}
					}
				}
			}
		}
	}
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case float64:
		return x, true
	}
	return 0, false
}
