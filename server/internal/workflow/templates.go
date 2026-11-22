package workflow

import (
	"embed"
	"fmt"
	"path"
	"sort"
	"strings"
)

//go:embed templates/*.yaml templates/prompts/*.md
var templateFS embed.FS

// Template is one workflow that ships with cotask. A workspace copies it;
// after the copy the engine reads only the stored workflow.
type Template struct {
	Slug       string
	Definition *Definition
}

// TemplateState is one state that the templates need in a project.
type TemplateState struct {
	Name     string
	Category string
}

// TemplateStates lists, in board order, the states that the templates use.
var TemplateStates = []TemplateState{
	{"Backlog", "backlog"},
	{"Todo", "todo"},
	{"In Progress", "in_progress"},
	{"In Review", "in_progress"},
	{"Reviewed", "in_progress"},
	{"Merging", "in_progress"},
	{"Done", "done"},
	{"Canceled", "canceled"},
}

// Templates parses the embedded workflows. The order is stable.
func Templates() ([]Template, error) {
	entries, err := templateFS.ReadDir("templates")
	if err != nil {
		return nil, err
	}
	load := func(ref string) (string, error) {
		b, err := templateFS.ReadFile(path.Join("templates", ref))
		return string(b), err
	}
	var out []Template
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		src, err := templateFS.ReadFile(path.Join("templates", e.Name()))
		if err != nil {
			return nil, err
		}
		def, err := ParseYAML(src, load)
		if err != nil {
			return nil, fmt.Errorf("template %s: %w", e.Name(), err)
		}
		out = append(out, Template{Slug: strings.TrimSuffix(e.Name(), ".yaml"), Definition: def})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out, nil
}
