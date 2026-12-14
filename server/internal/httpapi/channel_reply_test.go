package httpapi_test

import (
	"strings"
	"testing"
)

func (f *roomFixture) reply(id, project string, seq int64, text string, want int) {
	f.t.Helper()
	resp, data := f.c.do("POST", "/projects/"+f.projectID+"/channel/messages/"+id, map[string]any{"text": text, "replyTo": map[string]any{"projectId": project, "seq": seq}})
	if resp.StatusCode != want {
		f.t.Fatalf("reply: %d %s", resp.StatusCode, data)
	}
}

func TestPendingChannelReply(t *testing.T) {
	f := draftProject(t)
	f.say("Export")
	source := f.lastOf("message").Seq
	bot := f.mustClaim("turn")
	f.reply("foreign", "other", source, "wrong project", 400)
	f.reply("unknown", f.projectID, source+100, "missing", 400)
	for range 2 {
		f.reply("answer", f.projectID, source, "CSV only", 200)
	}
	answer := f.lastOf("message").Seq
	agent := f.asAgent(bot)
	create := func(seq int64) int {
		resp, _ := agent.do("POST", "/tasks", map[string]any{"projectId": f.projectID, "title": "Export", "sourceSeq": seq})
		return resp.StatusCode
	}
	if create(answer) != 400 || create(source) != 201 {
		t.Fatal("wrong handoff")
	}
	if code, body := f.deliver(bot, "handled", "Created"); code != 200 {
		t.Fatal(body)
	}
	f.complete(bot, "", "bot")
	owner := f.mustClaim("turn")
	if owner.Env["COTASK_ROLE"] != "owner" || strings.Count(owner.Prompt, "CSV only") != 1 || f.claim() != nil {
		t.Fatal(owner.Prompt)
	}
}
