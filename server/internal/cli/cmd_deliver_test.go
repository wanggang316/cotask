package cli

import (
	"reflect"
	"testing"
)

func TestAskBuilderMultiQuestionAndLegacyOptions(t *testing.T) {
	t.Run("structured multi-question with multi-select and recommended", func(t *testing.T) {
		var b askBuilder
		b.addQuestion("Which database?")
		b.addOption("SQLite")
		b.addOption("Postgres")
		b.setRecommended(1)
		b.addQuestion("Which targets?")
		b.setMulti(true)
		b.addOption("Web")
		b.addOption("iOS")
		b.addOption("CLI")

		if len(b.legacyOptions) != 0 {
			t.Fatalf("legacy options = %v, want empty", b.legacyOptions)
		}
		if len(b.questions) != 2 {
			t.Fatalf("len(questions) = %d, want 2", len(b.questions))
		}
		if b.questions[0].Question != "Which database?" || !reflect.DeepEqual(b.questions[0].Options, []string{"SQLite", "Postgres"}) || b.questions[0].Recommended != 1 || b.questions[0].Multi {
			t.Fatalf("q0 = %+v", b.questions[0])
		}
		if b.questions[1].Question != "Which targets?" || !reflect.DeepEqual(b.questions[1].Options, []string{"Web", "iOS", "CLI"}) || !b.questions[1].Multi || b.questions[1].Recommended != -1 {
			t.Fatalf("q1 = %+v", b.questions[1])
		}
	})

	t.Run("legacy options without --ask", func(t *testing.T) {
		var b askBuilder
		b.addOption("Proceed")
		b.addOption("Cancel")
		b.setRecommended(0)
		if len(b.questions) != 0 {
			t.Fatalf("questions = %+v, want empty", b.questions)
		}
		if !reflect.DeepEqual(b.legacyOptions, []string{"Proceed", "Cancel"}) || b.legacyRec != 0 {
			t.Fatalf("legacy = %v rec=%d", b.legacyOptions, b.legacyRec)
		}
	})
}
