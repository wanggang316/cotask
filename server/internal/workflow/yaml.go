package workflow

import (
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// PromptLoader returns the text of a prompt file named in a YAML workflow.
type PromptLoader func(path string) (string, error)

// ParseYAML imports a workflow from the YAML format. It gives each step
// without an id a generated one, copies the prompt files it names into the
// definition, and accepts the agent-workflow spellings (tracker:, prompt_file,
// hyphens in input and state names).
func ParseYAML(src []byte, load PromptLoader) (*Definition, error) {
	var raw map[string]any
	if err := yaml.Unmarshal(src, &raw); err != nil {
		return nil, fmt.Errorf("parse workflow yaml: %w", err)
	}
	p := &yamlParser{load: load, def: &Definition{}, used: map[string]bool{}, renames: map[string]string{}}
	if err := p.parse(raw); err != nil {
		return nil, err
	}
	return p.def, nil
}

type yamlParser struct {
	load    PromptLoader
	def     *Definition
	used    map[string]bool   // step ids taken
	counter map[Kind]int      // for generated ids
	renames map[string]string // "inputs.max-rounds" -> "inputs.max_rounds"
}

func (p *yamlParser) parse(raw map[string]any) error {
	d := p.def
	m := newObj("workflow", raw)
	d.Name = m.str("name")
	d.Description = m.str("description")
	d.OnInterrupt = m.str("on_interrupt", "on-interrupt")

	if on := m.obj("on"); on != nil {
		d.On.States = on.strs("states")
		d.On.Tracked = on.boolean("tracked")
		on.ignore("any_assignee")
		if err := on.done(); err != nil {
			return err
		}
	}

	if in := m.obj("inputs"); in != nil {
		d.Inputs = map[string]Input{}
		for _, key := range in.keys() {
			io := in.obj(key)
			if io == nil {
				return fmt.Errorf("inputs.%s: must be a mapping", key)
			}
			input := Input{
				Type:        io.str("type"),
				Default:     io.any("default"),
				Options:     io.strs("options"),
				Description: io.str("description"),
				Min:         io.number("min"),
				Max:         io.number("max"),
			}
			if v, ok := io.raw["required"].(bool); ok {
				input.Required = &v
			}
			io.take("required")
			if err := io.done(); err != nil {
				return err
			}
			d.Inputs[p.rename("inputs", key)] = input
		}
	}

	if roles := m.obj("roles"); roles != nil {
		d.Roles = map[string]Role{}
		for _, key := range roles.keys() {
			role := Role{}
			if ro := roles.obj(key); ro != nil {
				if n := ro.number("max_attempts", "max-attempts"); n != nil {
					role.MaxAttempts = int(*n)
				}
				// The agent of a role is bound for each project, not here.
				ro.ignore("agent")
				if err := ro.done(); err != nil {
					return err
				}
			}
			d.Roles[key] = role
		}
	}

	if st := m.obj("state"); st != nil {
		d.State = map[string]any{}
		for _, key := range st.keys() {
			d.State[p.rename("state", key)] = st.any(key)
		}
	}

	rawSteps, _ := m.raw["steps"].([]any)
	m.take("steps")
	if err := m.done(); err != nil {
		return err
	}

	// Declared ids first, so that generated ids never collide with them.
	collectIDs(rawSteps, p.used)
	p.counter = map[Kind]int{}
	steps, err := p.steps(rawSteps, "steps")
	if err != nil {
		return err
	}
	d.Steps = steps
	return nil
}

func collectIDs(list []any, used map[string]bool) {
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if id, ok := m["id"].(string); ok && id != "" {
			used[id] = true
		}
		if sub, ok := m["steps"].([]any); ok {
			collectIDs(sub, used)
		}
	}
}

// rename maps a declared name with hyphens to snake_case and remembers the
// change so that expressions are rewritten the same way.
func (p *yamlParser) rename(scope, key string) string {
	if !strings.Contains(key, "-") {
		return key
	}
	fixed := strings.ReplaceAll(key, "-", "_")
	p.renames[scope+"."+key] = scope + "." + fixed
	return fixed
}

// fix rewrites the renamed names inside an expression or a template.
func (p *yamlParser) fix(s string) string {
	if len(p.renames) == 0 || s == "" {
		return s
	}
	// Longest name first, so that a name is not cut by a prefix of it.
	keys := make([]string, 0, len(p.renames))
	for k := range p.renames {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	for _, k := range keys {
		s = strings.ReplaceAll(s, k, p.renames[k])
	}
	return s
}

var verbKinds = []struct {
	key  string
	kind Kind
}{
	{"launch", KindLaunch},
	{"message", KindMessage},
	{"run", KindRun},
	{"wait", KindWait},
	{"input", KindInput},
	{"set", KindSet},
	{"while", KindWhile},
	{"transition", KindTransition},
	{"tracker", KindTransition},
	{"attention", KindAttention},
	{"note", KindNote},
	{"close", KindClose},
}

func (p *yamlParser) steps(list []any, path string) ([]Step, error) {
	out := make([]Step, 0, len(list))
	for i, item := range list {
		raw, ok := item.(map[string]any)
		where := fmt.Sprintf("%s[%d]", path, i)
		if !ok {
			return nil, fmt.Errorf("%s: a step must be a mapping", where)
		}
		s, err := p.step(newObj(where, raw))
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, nil
}

func (p *yamlParser) step(m *obj) (*Step, error) {
	s := &Step{
		ID:              m.str("id"),
		Name:            m.str("name"),
		If:              p.fix(m.str("if")),
		ContinueOnError: m.boolean("continue-on-error", "continue_on_error"),
	}
	if n := m.number("timeout-minutes", "timeout_minutes"); n != nil {
		s.TimeoutMinutes = int(*n)
	}

	var verbs []string
	for _, v := range verbKinds {
		if _, ok := m.raw[v.key]; ok {
			verbs = append(verbs, v.key)
			s.Kind = v.kind
		}
	}
	if len(verbs) != 1 {
		return nil, fmt.Errorf("%s: a step needs exactly one verb, found %d %v", m.path, len(verbs), verbs)
	}
	verb := verbs[0]

	switch s.Kind {
	case KindLaunch, KindMessage:
		s.Role = m.str(verb)
		s.Prompt = p.fix(m.str("prompt"))
		s.PromptRef = m.str("prompt_file", "prompt-file")
		s.ResumePrompt = p.fix(m.str("resume_prompt", "resume-prompt"))
		s.ResumePromptRef = m.str("resume_prompt_file", "resume-prompt-file")
		for _, ref := range []string{s.PromptRef, s.ResumePromptRef} {
			if err := p.loadPrompt(ref); err != nil {
				return nil, fmt.Errorf("%s: %w", m.path, err)
			}
		}
		if e := m.obj("expect"); e != nil {
			exp := &Expect{
				Delivery:  e.str("delivery"),
				Format:    e.str("format"),
				Sections:  e.strs("sections"),
				Verdicts:  e.strs("verdicts"),
				OnTimeout: e.str("on-timeout", "on_timeout"),
				Strict:    e.boolean("strict"),
			}
			if n := e.number("timeout-minutes", "timeout_minutes"); n != nil {
				exp.TimeoutMinutes = int(*n)
			}
			if err := e.done(); err != nil {
				return nil, err
			}
			s.Expect = exp
		}
	case KindRun:
		s.Run = p.fix(m.str(verb))
		s.WorkingDirectory = p.fix(m.str("working-directory", "working_directory"))
		if env := m.obj("env"); env != nil {
			s.Env = map[string]string{}
			for _, k := range env.keys() {
				s.Env[k] = p.fix(Stringify(env.any(k)))
			}
		}
	case KindWait:
		w := m.obj(verb)
		if w == nil {
			return nil, fmt.Errorf("%s: wait must be a mapping with until", m.path)
		}
		s.Until = p.fix(w.str("until"))
		if err := w.done(); err != nil {
			return nil, err
		}
	case KindInput:
		// input: "question text", or input: {} for no question.
		if text, ok := m.raw[verb].(string); ok {
			s.Text = p.fix(text)
		}
		m.take(verb)
	case KindSet:
		set := m.obj(verb)
		if set == nil {
			return nil, fmt.Errorf("%s: set must be a mapping", m.path)
		}
		s.Set = map[string]any{}
		for _, k := range set.keys() {
			v := set.any(k)
			if str, ok := v.(string); ok {
				v = p.fix(str)
			}
			name := k
			if fixed, ok := p.renames["state."+k]; ok {
				name = strings.TrimPrefix(fixed, "state.")
			}
			s.Set[name] = v
		}
	case KindWhile:
		s.While = p.fix(m.str(verb))
		if n := m.number("max-iterations", "max_iterations"); n != nil {
			s.MaxIterations = int(*n)
		}
		sub, _ := m.raw["steps"].([]any)
		m.take("steps")
		children, err := p.steps(sub, m.path+".steps")
		if err != nil {
			return nil, err
		}
		s.Steps = children
	case KindTransition:
		t := m.obj(verb)
		if t == nil {
			return nil, fmt.Errorf("%s: %s must be a mapping", m.path, verb)
		}
		s.State = p.fix(t.str("state"))
		s.Comment = p.fix(t.str("comment"))
		t.ignore("reason")
		if err := t.done(); err != nil {
			return nil, err
		}
	case KindAttention, KindNote:
		s.Text = p.fix(m.str(verb))
	case KindClose:
		s.Close = m.str(verb)
	}
	m.take(verb)
	if err := m.done(); err != nil {
		return nil, err
	}

	if s.ID == "" {
		s.ID = p.nextID(s.Kind)
	}
	return s, nil
}

func (p *yamlParser) nextID(kind Kind) string {
	for {
		p.counter[kind]++
		id := fmt.Sprintf("%s-%d", kind, p.counter[kind])
		if !p.used[id] {
			p.used[id] = true
			return id
		}
	}
}

func (p *yamlParser) loadPrompt(ref string) error {
	if ref == "" {
		return nil
	}
	if _, ok := p.def.Prompts[ref]; ok {
		return nil
	}
	if p.load == nil {
		return fmt.Errorf("prompt file %q: no prompt files are available", ref)
	}
	text, err := p.load(ref)
	if err != nil {
		return fmt.Errorf("prompt file %q: %w", ref, err)
	}
	if p.def.Prompts == nil {
		p.def.Prompts = map[string]string{}
	}
	p.def.Prompts[ref] = text
	return nil
}

// obj reads a YAML mapping and reports the keys that nothing consumed.
type obj struct {
	path string
	raw  map[string]any
	seen map[string]bool
}

func newObj(path string, raw map[string]any) *obj {
	return &obj{path: path, raw: raw, seen: map[string]bool{}}
}

func (o *obj) take(key string) { o.seen[key] = true }

func (o *obj) ignore(keys ...string) {
	for _, k := range keys {
		o.seen[k] = true
	}
}

// first returns the value of the first key that is present.
func (o *obj) first(keys []string) (any, bool) {
	var found any
	ok := false
	for _, k := range keys {
		o.seen[k] = true
		if v, has := o.raw[k]; has && !ok {
			found, ok = v, true
		}
	}
	return found, ok
}

func (o *obj) any(key string) any {
	o.seen[key] = true
	return o.raw[key]
}

func (o *obj) str(keys ...string) string {
	v, ok := o.first(keys)
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return Stringify(v)
}

func (o *obj) boolean(keys ...string) bool {
	v, _ := o.first(keys)
	b, _ := v.(bool)
	return b
}

func (o *obj) number(keys ...string) *float64 {
	v, ok := o.first(keys)
	if !ok {
		return nil
	}
	var f float64
	switch x := v.(type) {
	case int:
		f = float64(x)
	case int64:
		f = float64(x)
	case float64:
		f = x
	default:
		return nil
	}
	return &f
}

func (o *obj) strs(key string) []string {
	o.seen[key] = true
	list, _ := o.raw[key].([]any)
	if len(list) == 0 {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, v := range list {
		out = append(out, Stringify(v))
	}
	return out
}

func (o *obj) obj(key string) *obj {
	o.seen[key] = true
	m, ok := o.raw[key].(map[string]any)
	if !ok {
		return nil
	}
	return newObj(o.path+"."+key, m)
}

func (o *obj) keys() []string {
	keys := make([]string, 0, len(o.raw))
	for k := range o.raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (o *obj) done() error {
	var unknown []string
	for k := range o.raw {
		if !o.seen[k] {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sort.Strings(unknown)
	return fmt.Errorf("%s: unknown key(s) %s", o.path, strings.Join(unknown, ", "))
}
