package httpapi_test

import (
	"testing"
)

func TestChannelRepeatedExcerpt(t *testing.T) {
	for _, order := range [][]int{{1, 2}, {2, 1}} {
		f := draftProject(t)
		excerpts := []string{"Remove the sample ‘Fix search.’ from Help.", "Fix search."}
		f.say(excerpts[0] + " " + excerpts[1])
		seq := f.lastOf("message").Seq
		bot := f.asAgent(f.mustClaim("turn"))
		ids := map[int]string{}
		for range 2 {
			for _, part := range order {
				text := excerpts[part-1]
				id := bot.mustCreate("/tasks", map[string]any{"title": text, "projectId": f.projectID, "sourceSeq": seq, "part": part, "sourceText": text})
				if earlier := ids[part]; earlier != "" && earlier != id {
					t.Fatalf("part %d changed its destination", part)
				}
				ids[part] = id
			}
		}
		parts := channelPartsFor(t, f, seq)
		if ids[1] == ids[2] || len(parts) != 2 || parts[0].SourceText != excerpts[0] || parts[1].SourceText != excerpts[1] {
			t.Fatalf("order %v: %+v", order, parts)
		}
	}
}
