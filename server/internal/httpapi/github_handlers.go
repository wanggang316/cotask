package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

// pullRequestURL finds links to pull requests of GitHub in a text.
var pullRequestURL = regexp.MustCompile(`https://github\.com/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/pull/([0-9]+)`)

// linkPullRequests links the pull requests that a text names to a task. A
// handler reports the URL of its pull request in its result; this gives the
// task the link also on a server that no webhook reaches.
func (a *API) linkPullRequests(r *http.Request, taskID, text string) {
	for _, m := range pullRequestURL.FindAllStringSubmatch(text, 5) {
		number, _ := strconv.Atoi(m[2])
		pr, _, created, err := a.store.UpsertPullRequest(r.Context(), taskID, store.PullRequestInput{
			Repo: m[1], Number: number, URL: m[0],
		})
		if err != nil {
			slog.Warn("link a pull request", "url", m[0], "err", err)
			continue
		}
		if created {
			a.emitPR(r, pr, "linked")
		}
	}
}

// emitPR adds a pull request event to the room of its task and reconciles.
func (a *API) emitPR(r *http.Request, pr *models.PullRequest, action string) {
	ev := engine.Event{Type: engine.EventPullRequest, Payload: map[string]any{
		"action": action, "number": pr.Number, "url": pr.URL, "title": pr.Title, "repo": pr.Repo,
		"failedChecks": pr.FailedChecks,
	}}
	if err := a.engine.Emit(r.Context(), pr.TaskID, ev); err != nil {
		slog.Warn("reconcile", "task", pr.TaskID, "err", err)
	}
}

func (a *API) handleListPullRequests(w http.ResponseWriter, r *http.Request) {
	list, err := a.store.ListPullRequests(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// handleLinkPullRequest links a pull request to a task by its URL.
func (a *API) handleLinkPullRequest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	m := pullRequestURL.FindStringSubmatch(req.URL)
	if m == nil {
		writeErr(w, http.StatusBadRequest, "give the URL of a pull request: https://github.com/<owner>/<repo>/pull/<number>")
		return
	}
	task, err := a.store.GetTask(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	number, _ := strconv.Atoi(m[2])
	pr, _, created, err := a.store.UpsertPullRequest(r.Context(), task.ID, store.PullRequestInput{Repo: m[1], Number: number, URL: m[0]})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !created && pr.TaskID != task.ID {
		writeErr(w, http.StatusConflict, "the pull request belongs to another task")
		return
	}
	if created {
		a.emitPR(r, pr, "linked")
	}
	writeJSON(w, http.StatusCreated, pr)
}

func (a *API) handleDeletePullRequest(w http.ResponseWriter, r *http.Request) {
	if err := a.store.DeletePullRequest(r.Context(), chi.URLParam(r, "id")); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// githubEvent is the part of a webhook payload of GitHub that cotask reads.
type githubEvent struct {
	Action     string `json:"action"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
	PullRequest *struct {
		Number    int    `json:"number"`
		HTMLURL   string `json:"html_url"`
		Title     string `json:"title"`
		Body      string `json:"body"`
		State     string `json:"state"`
		Draft     bool   `json:"draft"`
		Merged    bool   `json:"merged"`
		Additions int    `json:"additions"`
		Deletions int    `json:"deletions"`
		Head      struct {
			Ref string `json:"ref"`
			SHA string `json:"sha"`
		} `json:"head"`
		Base struct {
			Ref string `json:"ref"`
		} `json:"base"`
	} `json:"pull_request"`
	CheckRun *struct {
		Name       string `json:"name"`
		HeadSHA    string `json:"head_sha"`
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
	} `json:"check_run"`
	// status event
	SHA     string `json:"sha"`
	Context string `json:"context"`
	State   string `json:"state"`
}

// handleGitHubWebhook receives the events of GitHub about pull requests and
// their checks. The signature of the shared secret authorizes the request.
func (a *API) handleGitHubWebhook(w http.ResponseWriter, r *http.Request) {
	if a.cfg.GitHubSecret == "" {
		writeErr(w, http.StatusServiceUnavailable, "the server has no webhook secret (COTASK_GITHUB_WEBHOOK_SECRET)")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 5<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "the body is not readable")
		return
	}
	mac := hmac.New(sha256.New, []byte(a.cfg.GitHubSecret))
	mac.Write(body)
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(r.Header.Get("X-Hub-Signature-256"))) {
		writeErr(w, http.StatusUnauthorized, "the signature is not valid")
		return
	}
	var ev githubEvent
	if err := json.Unmarshal(body, &ev); err != nil {
		writeErr(w, http.StatusBadRequest, "the body is not JSON")
		return
	}
	switch r.Header.Get("X-GitHub-Event") {
	case "pull_request":
		a.onPullRequest(r, &ev)
	case "check_run":
		if c := ev.CheckRun; c != nil {
			a.onCheck(r, ev.Repository.FullName, c.HeadSHA, c.Name, checkStatus(c.Status, c.Conclusion))
		}
	case "status":
		a.onCheck(r, ev.Repository.FullName, ev.SHA, ev.Context, statusState(ev.State))
	}
	// GitHub needs a 2xx also for an event that cotask does not use.
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// checkStatus maps a check run of GitHub to pending, success or failure.
func checkStatus(status, conclusion string) string {
	if status != "completed" {
		return "pending"
	}
	switch conclusion {
	case "success", "neutral", "skipped":
		return "success"
	default:
		return "failure"
	}
}

// statusState maps a commit status of GitHub to pending, success or failure.
func statusState(state string) string {
	switch state {
	case "success":
		return "success"
	case "pending":
		return "pending"
	default:
		return "failure"
	}
}

func (a *API) onPullRequest(r *http.Request, ev *githubEvent) {
	p := ev.PullRequest
	if p == nil || ev.Repository.FullName == "" {
		return
	}
	ctx := r.Context()
	state := p.State
	if p.Merged {
		state = "merged"
	}
	in := store.PullRequestInput{
		Repo: ev.Repository.FullName, Number: p.Number, URL: p.HTMLURL, Title: p.Title, State: state,
		Draft: &p.Draft, HeadRef: p.Head.Ref, BaseRef: p.Base.Ref, HeadSHA: p.Head.SHA,
		Additions: &p.Additions, Deletions: &p.Deletions, Live: true,
	}
	// A pull request that is already linked keeps its task. A new one
	// belongs to the task of its branch, or to a task that it names.
	taskID := ""
	if task, err := a.store.TaskForPullRequest(ctx, p.Head.Ref, p.Title, p.Body); err == nil {
		taskID = task.ID
	}
	pr, before, created, err := a.store.UpsertPullRequest(ctx, taskID, in)
	if errors.Is(err, store.ErrNotFound) {
		return // the pull request belongs to no task
	}
	if err != nil {
		slog.Error("store a pull request", "repo", in.Repo, "number", in.Number, "err", err)
		return
	}
	switch {
	case created:
		a.emitPR(r, pr, "opened")
	case before != pr.State && pr.State == "merged":
		a.emitPR(r, pr, "merged")
		a.finishMergedTask(r, pr)
	case before != pr.State && pr.State == "closed":
		a.emitPR(r, pr, "closed")
	case before != pr.State && pr.State == "open":
		a.emitPR(r, pr, "reopened")
	default:
		a.reconcile(r, pr.TaskID)
	}
}

// finishMergedTask moves the task of a merged pull request to the first done
// state. It leaves the task alone while an agent works on it: the handler
// that merged the pull request delivers its result, and that moves the task.
func (a *API) finishMergedTask(r *http.Request, pr *models.PullRequest) {
	ctx := r.Context()
	task, err := a.store.GetTask(ctx, pr.TaskID)
	if err != nil || task.ProjectID == nil || task.Status.Terminal() {
		return
	}
	if busy, err := a.store.HasActiveTurn(ctx, task.ID); err != nil || busy {
		return
	}
	// Another open pull request of the task still needs work.
	for _, other := range task.PullRequests {
		if other.ID != pr.ID && other.State == "open" {
			return
		}
	}
	stateID, err := a.store.FirstStateOf(ctx, *task.ProjectID, models.StatusDone)
	if err != nil {
		return
	}
	updated, err := a.store.UpdateTask(ctx, task.ID, map[string]any{"state_id": stateID}, nil)
	if err != nil {
		slog.Warn("finish the task of a merged pull request", "task", task.ID, "err", err)
		return
	}
	ev := engine.Event{Type: engine.EventStateChanged, Payload: map[string]any{
		"from": task.State, "to": updated.State, "by": "github", "comment": "The pull request #" + strconv.Itoa(pr.Number) + " is merged.",
	}}
	if err := a.engine.Emit(ctx, task.ID, ev); err != nil {
		slog.Warn("reconcile", "task", task.ID, "err", err)
	}
	if parent, err := a.store.NoteParent(ctx, task.ID); err == nil && parent != "" {
		a.reconcile(r, parent)
	}
}

func (a *API) onCheck(r *http.Request, repo, sha, name, status string) {
	if repo == "" || sha == "" || name == "" {
		return
	}
	changes, err := a.store.SetCheck(r.Context(), repo, sha, name, status)
	if err != nil {
		slog.Error("store a check", "repo", repo, "sha", sha, "err", err)
		return
	}
	for _, c := range changes {
		switch {
		case c.PR.State != "open" || c.Before == c.PR.Checks:
			a.reconcile(r, c.PR.TaskID)
		case c.PR.Checks == "failure":
			a.emitPR(r, c.PR, "checks_failed")
		case c.PR.Checks == "success":
			a.emitPR(r, c.PR, "checks_passed")
		default:
			a.reconcile(r, c.PR.TaskID)
		}
	}
}
