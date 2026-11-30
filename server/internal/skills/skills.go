// Package skills holds the skills that ship with cotask. A skill is a text
// of instructions that a handler or the owner of a task follows.
package skills

import (
	"embed"
	"fmt"
	"sort"
	"strings"
)

//go:embed builtin/*.md
var files embed.FS

// Skill is one built-in skill.
type Skill struct {
	Slug        string
	Name        string
	Description string
	Content     string
}

// Slugs of the built-in skills that the standard state table uses.
const (
	Implement = "implement"
	Review    = "review"
	Land      = "land"
	Clarify   = "clarify"
	Accept    = "accept"
	Owner     = "owner"
	// Bot holds the notes of the team for the bot of each project.
	Bot = "bot"
)

// Builtin returns the skills that ship with cotask, by slug.
func Builtin() ([]Skill, error) {
	entries, err := files.ReadDir("builtin")
	if err != nil {
		return nil, err
	}
	var out []Skill
	for _, e := range entries {
		data, err := files.ReadFile("builtin/" + e.Name())
		if err != nil {
			return nil, err
		}
		sk, err := parse(strings.TrimSuffix(e.Name(), ".md"), string(data))
		if err != nil {
			return nil, err
		}
		out = append(out, sk)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out, nil
}

// parse splits the front matter (name, description) from the content.
func parse(slug, text string) (Skill, error) {
	sk := Skill{Slug: slug, Name: slug}
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return sk, fmt.Errorf("skill %s: no front matter", slug)
	}
	head, body, ok := strings.Cut(rest, "\n---\n")
	if !ok {
		return sk, fmt.Errorf("skill %s: the front matter does not end", slug)
	}
	for _, line := range strings.Split(head, "\n") {
		key, val, _ := strings.Cut(line, ":")
		switch strings.TrimSpace(key) {
		case "name":
			sk.Name = strings.TrimSpace(val)
		case "description":
			sk.Description = strings.TrimSpace(val)
		}
	}
	sk.Content = strings.TrimSpace(body)
	return sk, nil
}
