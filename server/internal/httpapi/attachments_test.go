package httpapi_test

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
)

// upload posts one file to a task as multipart/form-data.
func upload(t *testing.T, c *client, taskID, name, contentType string, content []byte) (*http.Response, []byte) {
	t.Helper()
	return uploadTo(t, c, "/tasks/"+taskID+"/attachments", name, contentType, content)
}

// uploadTo posts one file as multipart/form-data to a path of the API.
func uploadTo(t *testing.T, c *client, path, name, contentType string, content []byte) (*http.Response, []byte) {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	hdr := make(map[string][]string)
	hdr["Content-Disposition"] = []string{`form-data; name="file"; filename="` + name + `"`}
	if contentType != "" {
		hdr["Content-Type"] = []string{contentType}
	}
	part, err := form.CreatePart(hdr)
	if err != nil {
		t.Fatal(err)
	}
	part.Write(content)
	form.Close()
	req, _ := http.NewRequest(http.MethodPost, c.base+path, &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+c.token)
	if c.turn != "" {
		req.Header.Set("X-Cotask-Turn-Token", c.turn)
	}
	if c.team != "" {
		req.Header.Set("X-Cotask-Team", c.team)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp, data
}

func TestAttachmentIsStoredServedAndShownInTheRoom(t *testing.T) {
	f := newTableFixture(t)
	c := f.c
	_, data := c.do(http.MethodPost, "/tasks", map[string]any{"title": "Export", "projectId": f.projectID})
	var task taskView
	c.mustJSON(data, &task)

	png := []byte("\x89PNG\r\n\x1a\nfake image")
	resp, data := upload(t, c, task.ID, "../shots/board one.png", "", png)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload: %d %s", resp.StatusCode, data)
	}
	var att struct {
		ID, Name, ContentType, CreatedBy string
		Size                             int64
	}
	c.mustJSON(data, &att)
	if att.Name != "board one.png" || att.ContentType != "image/png" || att.Size != int64(len(png)) || att.CreatedBy != "user" {
		t.Fatalf("attachment: %+v", att)
	}
	if strings.Contains(string(data), "storageKey") || strings.Contains(string(data), "tasks/") {
		t.Fatalf("the storage key must not leave the server: %s", data)
	}

	// A browser reads the content with the token and the team in the query.
	get := func(url string, auth bool) (*http.Response, []byte) {
		req, _ := http.NewRequest(http.MethodGet, c.base+url, nil)
		if auth {
			req.Header.Set("Authorization", "Bearer "+c.token)
			req.Header.Set("X-Cotask-Team", c.team)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp, body
	}
	if resp, _ := get("/attachments/"+att.ID+"/content?token="+c.token, false); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("content without a team, one team: %d", resp.StatusCode)
	}
	resp, body := get("/attachments/"+att.ID+"/content?token="+c.token+"&team="+c.team, false)
	if resp.StatusCode != 200 || !bytes.Equal(body, png) || resp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("content: %d %q %s", resp.StatusCode, body, resp.Header.Get("Content-Type"))
	}
	if disp := resp.Header.Get("Content-Disposition"); !strings.Contains(disp, "board one.png") {
		t.Fatalf("disposition: %s", disp)
	}
	if resp, _ := get("/attachments/"+att.ID+"/content", false); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("content without a login: %d", resp.StatusCode)
	}
	if resp, _ := get("/attachments/"+att.ID+"/content", true); resp.StatusCode != 200 {
		t.Fatalf("content with the header: %d", resp.StatusCode)
	}

	// The file is in the list of the task and in the timeline of the room.
	_, data = c.do(http.MethodGet, "/tasks/"+task.ID+"/attachments", nil)
	if !strings.Contains(string(data), att.ID) {
		t.Fatalf("list: %s", data)
	}
	_, data = c.do(http.MethodGet, "/tasks/"+task.ID+"/room/events", nil)
	if !strings.Contains(string(data), `"type":"attachment"`) || !strings.Contains(string(data), "board one.png") {
		t.Fatalf("timeline: %s", data)
	}

	// The owner sees the files of the task, and a file of an agent names it.
	c.do(http.MethodPost, "/tasks/"+task.ID+"/room/messages", map[string]string{"text": "See the screenshot."})
	owner := f.mustClaim("turn")
	if !strings.Contains(owner.Prompt, "## Files of the task") || !strings.Contains(owner.Prompt, att.ID) || !strings.Contains(owner.Prompt, "cotask files get") {
		t.Fatalf("the owner must see the file:\n%s", owner.Prompt)
	}
	resp, data = upload(t, f.asAgent(owner), task.Identifier, "notes.txt", "text/plain", []byte("notes"))
	if resp.StatusCode != http.StatusCreated || !strings.Contains(string(data), `"createdBy":"owner"`) {
		t.Fatalf("upload by the owner, with the identifier of the task: %d %s", resp.StatusCode, data)
	}

	if resp, _ := c.do(http.MethodDelete, "/attachments/"+att.ID, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: %d", resp.StatusCode)
	}
	if resp, _ := get("/attachments/"+att.ID+"/content", true); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("content of a deleted file: %d", resp.StatusCode)
	}
}

func TestAttachmentRules(t *testing.T) {
	f := newTableFixture(t)
	c := f.c
	if resp, _ := upload(t, c, "no-such-task", "a.txt", "text/plain", []byte("x")); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("upload to an unknown task: %d", resp.StatusCode)
	}
	_, data := c.do(http.MethodPost, "/tasks", map[string]any{"title": "Export", "projectId": f.projectID})
	var task taskView
	c.mustJSON(data, &task)
	if resp, _ := c.do(http.MethodPost, "/tasks/"+task.ID+"/attachments", map[string]string{"file": "x"}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("an upload that is not a form: %d", resp.StatusCode)
	}
	anon := &client{t: t, base: c.base}
	if resp, _ := upload(t, anon, task.ID, "a.txt", "text/plain", []byte("x")); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("upload without a login: %d", resp.StatusCode)
	}
}
