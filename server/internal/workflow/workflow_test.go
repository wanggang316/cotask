package workflow

import (
	"reflect"
	"strings"
	"testing"
)

func mustYAML(t *testing.T, src string) *Definition {
	t.Helper()
	d, err := ParseYAML([]byte(src), func(ref string) (string, error) { return "prompt for " + ref, nil })
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return d
}

func TestTemplatesAreValid(t *testing.T) {
	tpls, err := Templates()
	if err != nil {
		t.Fatal(err)
	}
	var slugs []string
	for _, tp := range tpls {
		slugs = append(slugs, tp.Slug)
		if issues := Validate(tp.Definition); len(issues) > 0 {
			t.Errorf("template %s: %v", tp.Slug, issues.Err())
		}
		// Every trigger state must be a state that the templates create.
		for _, st := range tp.Definition.On.States {
			found := false
			for _, ts := range TemplateStates {
				if ts.Name == st {
					found = true
				}
			}
			if !found {
				t.Errorf("template %s triggers on %q, which is not a template state", tp.Slug, st)
			}
		}
	}
	want := []string{"draft", "implement", "merge", "review-loop", "teardown"}
	if !reflect.DeepEqual(slugs, want) {
		t.Fatalf("templates: got %v want %v", slugs, want)
	}
}

func TestTemplatesSurviveJSONRoundTrip(t *testing.T) {
	tpls, err := Templates()
	if err != nil {
		t.Fatal(err)
	}
	for _, tp := range tpls {
		data, err := tp.Definition.JSON()
		if err != nil {
			t.Fatal(err)
		}
		back, err := ParseJSON(data)
		if err != nil {
			t.Fatal(err)
		}
		if issues := Validate(back); len(issues) > 0 {
			t.Errorf("template %s after round trip: %v", tp.Slug, issues.Err())
		}
	}
}

func TestParseYAMLAssignsStableIDsAndRenamesHyphens(t *testing.T) {
	d := mustYAML(t, `
name: review
on: { states: [In Review] }
inputs:
  max-rounds: { type: number, default: 3 }
roles:
  reviewer: { agent: claude, max_attempts: 1 }
state:
  round: 0
steps:
  - launch: reviewer
    prompt: Review ${{ task.identifier }}.
  - while: state.round < inputs.max-rounds
    max-iterations: 5
    steps:
      - set: { round: "${{ state.round + 1 }}" }
      - id: again
        message: reviewer
        prompt: Round ${{ loop.iteration }}.
  - tracker:
      state: Merging
      comment: Done after ${{ state.round }} round(s).
`)
	if issues := Validate(d); len(issues) > 0 {
		t.Fatalf("valid workflow reported: %v", issues.Err())
	}
	var ids []string
	for _, s := range NewIndex(d).All() {
		ids = append(ids, s.ID)
	}
	want := []string{"launch-1", "while-1", "set-1", "again", "transition-1"}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("ids: got %v want %v", ids, want)
	}
	if _, ok := d.Inputs["max_rounds"]; !ok {
		t.Fatalf("input was not renamed: %v", d.Inputs)
	}
	if got := d.Steps[1].While; got != "state.round < inputs.max_rounds" {
		t.Fatalf("expression was not rewritten: %q", got)
	}
	if d.Steps[2].Kind != KindTransition || d.Steps[2].State != "Merging" {
		t.Fatalf("tracker was not imported as transition: %+v", d.Steps[2])
	}
}

func TestParseYAMLRejectsBadSteps(t *testing.T) {
	cases := map[string]string{
		"two verbs":   "name: x\non: {states: [A]}\nsteps:\n  - run: ls\n    note: hi\n",
		"no verb":     "name: x\non: {states: [A]}\nsteps:\n  - id: a\n",
		"unknown key": "name: x\non: {states: [A]}\nsteps:\n  - run: ls\n    retries: 3\n",
	}
	for name, src := range cases {
		if _, err := ParseYAML([]byte(src), nil); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestValidateReportsEachRule(t *testing.T) {
	cases := []struct {
		name string
		src  string
		code string
	}{
		{"no trigger", "name: x\nsteps:\n  - note: hi\n", "TRIGGER_REQUIRED"},
		{"duplicate id", "name: x\non: {states: [A]}\nsteps:\n  - {id: a, note: hi}\n  - {id: a, note: hi}\n", "ID_DUPLICATE"},
		{"unknown role", "name: x\non: {states: [A]}\nsteps:\n  - {launch: ghost, prompt: hi}\n", "ROLE_UNKNOWN"},
		{"launch twice", "name: x\non: {states: [A]}\nroles: {a: {max_attempts: 1}}\nsteps:\n  - {launch: a, prompt: hi}\n  - {launch: a, prompt: hi}\n", "LAUNCH_TWICE"},
		{"launch in loop", "name: x\non: {states: [A]}\nroles: {a: {max_attempts: 1}}\nsteps:\n  - while: 'true'\n    steps:\n      - {launch: a, prompt: hi}\n", "LAUNCH_IN_LOOP"},
		{"message first", "name: x\non: {states: [A]}\nroles: {a: {max_attempts: 1}}\nsteps:\n  - {message: a, prompt: hi}\n", "MESSAGE_BEFORE_LAUNCH"},
		{"resume missing", "name: x\non: {states: [A]}\nroles: {a: {}}\nsteps:\n  - {launch: a, prompt: hi}\n", "RESUME_REQUIRED"},
		{"no prompt", "name: x\non: {states: [A]}\nroles: {a: {max_attempts: 1}}\nsteps:\n  - {launch: a}\n", "PROMPT_REQUIRED"},
		{"one verdict", "name: x\non: {states: [A]}\nroles: {a: {max_attempts: 1}}\nsteps:\n  - launch: a\n    prompt: hi\n    expect: {delivery: h, verdicts: [done]}\n", "EXPECT_INVALID"},
		{"set undeclared", "name: x\non: {states: [A]}\nsteps:\n  - set: {n: 1}\n", "SET_UNKNOWN"},
		{"bad expression", "name: x\non: {states: [A]}\nsteps:\n  - {if: 'a ==', note: hi}\n", "EXPR_INVALID"},
		{"unknown name", "name: x\non: {states: [A]}\nsteps:\n  - {if: ticket.state == 'A', note: hi}\n", "NAME_UNKNOWN"},
		{"unknown step", "name: x\non: {states: [A]}\nsteps:\n  - {if: steps.nope.outcome == 'x', note: hi}\n", "NAME_UNKNOWN"},
		{"unknown delivery", "name: x\non: {states: [A]}\nsteps:\n  - note: ${{ deliveries.nope.body }}\n", "NAME_UNKNOWN"},
		{"loop outside while", "name: x\non: {states: [A]}\nsteps:\n  - note: ${{ loop.iteration }}\n", "NAME_UNKNOWN"},
		{"unsafe title", "name: x\non: {states: [A]}\nsteps:\n  - run: echo ${{ task.title }}\n", "UNSAFE_INTERPOLATION"},
		{"bad close", "name: x\non: {states: [A]}\nsteps:\n  - close: now\n", "CLOSE_INVALID"},
	}
	for _, c := range cases {
		issues := Validate(mustYAML(t, c.src))
		if !issues.Has(c.code) {
			t.Errorf("%s: want %s, got %v", c.name, c.code, issues)
		}
	}
}

func TestValidateTracksUnsafeTextThroughState(t *testing.T) {
	d := mustYAML(t, `
name: x
on: { states: [A] }
state: { a: "", b: "" }
steps:
  - set: { b: "${{ state.a }}" }
  - set: { a: "${{ task.description }}" }
  - run: echo ${{ state.b }}
  - run: echo "$SAFE"
    env: { SAFE: "${{ task.description }}" }
  - run: echo ${{ task.identifier }}
`)
	issues := Validate(d)
	var unsafe []string
	for _, i := range issues {
		if i.Code == "UNSAFE_INTERPOLATION" {
			unsafe = append(unsafe, i.StepID)
		} else {
			t.Errorf("unexpected issue: %v", i)
		}
	}
	if !reflect.DeepEqual(unsafe, []string{"run-1"}) {
		t.Fatalf("unsafe steps: got %v want [run-1]", unsafe)
	}
}

func TestRenderKeepsTheTypeOfASingleExpression(t *testing.T) {
	env := map[string]any{
		"state":  map[string]any{"round": float64(2), "review": "issues"},
		"inputs": map[string]any{"max_rounds": 3},
		"task":   map[string]any{"identifier": "ENG-1", "labels": []any{"web", "hold"}},
	}
	v, err := Render("${{ state.round + 1 }}", env)
	if err != nil {
		t.Fatal(err)
	}
	if f, ok := toFloat(v); !ok || f != 3 {
		t.Fatalf("single expression: got %#v", v)
	}
	s, err := RenderString("Round ${{ state.round }} of ${{ inputs.max_rounds }} for ${{ task.identifier }}", env)
	if err != nil {
		t.Fatal(err)
	}
	if s != "Round 2 of 3 for ENG-1" {
		t.Fatalf("interpolation: got %q", s)
	}
}

func TestExpressions(t *testing.T) {
	env := map[string]any{
		"state":      map[string]any{"round": float64(3), "review": "issues"},
		"inputs":     map[string]any{"max_rounds": float64(3)},
		"task":       map[string]any{"labels": []any{"web", "hold"}},
		"deliveries": map[string]any{"handoff": map[string]any{"verdict": nil, "body": nil}},
	}
	cases := map[string]bool{
		"state.review == 'issues' && state.round >= inputs.max_rounds": true,
		"(deliveries.handoff.verdict ?? '') == 'done'":                 false,
		"exists(deliveries.handoff)":                                   false,
		"'hold' in task.labels":                                        true,
		"!('urgent' in task.labels)":                                   true,
		"len(task.labels) == 2":                                        true,
		"state.review startsWith 'iss'":                                true,
	}
	for src, want := range cases {
		got, err := EvalBool(src, env)
		if err != nil {
			t.Errorf("%s: %v", src, err)
			continue
		}
		if got != want {
			t.Errorf("%s: got %v want %v", src, got, want)
		}
	}
}

func TestRefs(t *testing.T) {
	refs, err := Refs("state.review == 'issues' && (deliveries.handoff.verdict ?? '') == 'done' && exists(steps.work)")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range refs {
		got = append(got, r.String())
	}
	joined := strings.Join(got, " ")
	for _, want := range []string{"state.review", "deliveries.handoff.verdict", "steps.work"} {
		if !strings.Contains(joined, want) {
			t.Errorf("refs %v: missing %s", got, want)
		}
	}
	if strings.Contains(joined, "state ") || strings.HasSuffix(joined, " state") {
		t.Errorf("refs %v: an inner name was reported on its own", got)
	}
}
