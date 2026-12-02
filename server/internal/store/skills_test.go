package store

import (
	"context"
	"testing"

	"github.com/gump/cotask/server/internal/skills"
)

// A built-in skill that no person changed follows the text of the release; a
// built-in skill that a person changed keeps the text of the team.
func TestEnsureBuiltinSkillsRefreshesOnlyUnchangedSkills(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	user, team, err := s.RegisterUser(ctx, "g@example.com", "Gump", "hash", "Default")
	if err != nil {
		t.Fatal(err)
	}
	shipped := map[string]string{}
	list, err := skills.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	for _, sk := range list {
		shipped[sk.Slug] = sk.Content
	}

	// An earlier release shipped other texts.
	if _, err := s.db.ExecContext(ctx, `UPDATE skills SET content = 'old text' WHERE team_id = ? AND builtin = 1`, team.ID); err != nil {
		t.Fatal(err)
	}
	review, err := s.GetSkill(ctx, team.ID, skills.Review)
	if err != nil {
		t.Fatal(err)
	}
	edited := "Our own review rules."
	if _, err := s.UpdateSkill(ctx, team.ID, review.ID, nil, nil, &edited); err != nil {
		t.Fatal(err)
	}
	// Saving a skill without a change does not make it customized.
	implement, err := s.GetSkill(ctx, team.ID, skills.Implement)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateSkill(ctx, team.ID, implement.ID, nil, nil, &implement.Content); err != nil {
		t.Fatal(err)
	}

	if err := s.EnsureBuiltinSkills(ctx); err != nil {
		t.Fatal(err)
	}

	for _, slug := range []string{skills.Implement, skills.Land, skills.Owner} {
		sk, err := s.GetSkill(ctx, team.ID, slug)
		if err != nil {
			t.Fatal(err)
		}
		if sk.Content != shipped[slug] {
			t.Errorf("%s was not refreshed: %q", slug, sk.Content)
		}
	}
	if sk, err := s.GetSkill(ctx, team.ID, skills.Review); err != nil || sk.Content != edited {
		t.Errorf("the edited review skill changed: %+v %v", sk, err)
	}

	// A custom skill of the team is never touched.
	custom, err := s.CreateSkill(ctx, team.ID, user.ID, "Hotfix", "", "Fix it fast.")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureBuiltinSkills(ctx); err != nil {
		t.Fatal(err)
	}
	if sk, err := s.GetSkill(ctx, team.ID, custom.ID); err != nil || sk.Content != "Fix it fast." {
		t.Errorf("the custom skill changed: %+v %v", sk, err)
	}
}
