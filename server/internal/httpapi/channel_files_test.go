package httpapi_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestAPersonSendsFilesToTheBot(t *testing.T) {
	f := newTableFixture(t)
	c := f.c

	// The file goes up first; the message names it.
	resp, data := uploadTo(t, c, "/projects/"+f.projectID+"/channel/files", "spec.pdf", "", []byte("%PDF-1.4 spec"))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload: %d %s", resp.StatusCode, data)
	}
	var att struct{ ID, Name, ContentType, ProjectID, TaskID string }
	c.mustJSON(data, &att)
	if att.Name != "spec.pdf" || att.ContentType != "application/pdf" || att.ProjectID != f.projectID || att.TaskID != "" {
		t.Fatalf("channel file: %+v", att)
	}

	// A message that names a file of no channel is refused.
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/channel/messages", map[string]any{"fileIds": []string{"nope"}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown file: %d %s", resp.StatusCode, data)
	}
	// A message can be files only.
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/channel/messages", map[string]any{"text": "Read the spec.", "fileIds": []string{att.ID}})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("say with a file: %d %s", resp.StatusCode, data)
	}
	ev := f.lastOf("message")
	files, _ := ev.Payload["files"].([]any)
	if len(files) != 1 || files[0].(map[string]any)["id"] != att.ID || files[0].(map[string]any)["name"] != "spec.pdf" {
		t.Fatalf("the message keeps its files: %+v", ev.Payload)
	}

	// The bot reads the name and the id, and the command to download it.
	j := f.mustClaim("turn")
	for _, want := range []string{"Read the spec.", "\nspec.pdf\n", "(`" + att.ID + "`", "cotask files get <id>"} {
		if !strings.Contains(j.Prompt, want) {
			t.Fatalf("the prompt misses %q:\n%s", want, j.Prompt)
		}
	}

	// During its turn the bot downloads the file; it cannot add one.
	bot := &client{t: t, base: c.base, token: c.token, team: c.team, turn: j.Env["COTASK_TURN_TOKEN"]}
	req, _ := http.NewRequest(http.MethodGet, c.base+"/attachments/"+att.ID+"/content", nil)
	req.Header.Set("Authorization", "Bearer "+bot.token)
	req.Header.Set("X-Cotask-Team", c.team)
	req.Header.Set("X-Cotask-Turn-Token", bot.turn)
	got, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(got.Body)
	got.Body.Close()
	if got.StatusCode != http.StatusOK || string(body) != "%PDF-1.4 spec" {
		t.Fatalf("the bot downloads the file: %d %s", got.StatusCode, body)
	}
	resp, data = uploadTo(t, bot, "/projects/"+f.projectID+"/channel/files", "x.txt", "", []byte("x"))
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("the bot adds a file to the channel: %d %s", resp.StatusCode, data)
	}
}
