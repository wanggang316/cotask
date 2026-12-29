package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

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
	list, err := a.store.ListPullRequests(r.Context(), taskIDFrom(r))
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
	task, err := a.store.GetTask(r.Context(), taskIDFrom(r))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	number, _ := strconv.Atoi(m[2])
	pr, _, created, err := a.store.UpsertPullRequest(ownerWriteContext(r), task.ID, store.PullRequestInput{Repo: m[1], Number: number, URL: m[0]})
	if errors.Is(err, store.ErrConflict) || (err == nil && !created && pr.TaskID != task.ID) {
		writeErr(w, http.StatusConflict, "the pull request belongs to another task")
		return
	}
	if err != nil {
		writeStoreErr(w, err)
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
		FullName string        `json:"full_name"`
		Owner    githubAccount `json:"owner"`
	} `json:"repository"`
	// Each event of a GitHub App names its installation. The events
	// installation and installation_repositories give all its fields.
	Installation *struct {
		ID                  int64         `json:"id"`
		Account             githubAccount `json:"account"`
		RepositorySelection string        `json:"repository_selection"`
	} `json:"installation"`
	Repositories        []githubRepo `json:"repositories"`
	RepositoriesAdded   []githubRepo `json:"repositories_added"`
	RepositoriesRemoved []githubRepo `json:"repositories_removed"`
	PullRequest *struct {
		Number         int           `json:"number"`
		HTMLURL        string        `json:"html_url"`
		Title          string        `json:"title"`
		Body           string        `json:"body"`
		State          string        `json:"state"`
		Draft          bool          `json:"draft"`
		Merged         bool          `json:"merged"`
		MergeableState string        `json:"mergeable_state"`
		Additions      int           `json:"additions"`
		Deletions      int           `json:"deletions"`
		User           githubAccount `json:"user"`
		Head           struct {
			Ref string `json:"ref"`
			SHA string `json:"sha"`
		} `json:"head"`
		Base struct {
			Ref string `json:"ref"`
		} `json:"base"`
	} `json:"pull_request"`
	Sender   githubAccount `json:"sender"`
	CheckRun *struct {
		Name       string `json:"name"`
		HeadSHA    string `json:"head_sha"`
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
	} `json:"check_run"`
	Review *struct {
		State   string        `json:"state"`
		Body    string        `json:"body"`
		HTMLURL string        `json:"html_url"`
		User    githubAccount `json:"user"`
	} `json:"review"`
	Comment *struct {
		Body    string        `json:"body"`
		HTMLURL string        `json:"html_url"`
		Path    string        `json:"path"`
		User    githubAccount `json:"user"`
	} `json:"comment"`
	Issue *struct {
		Number      int       `json:"number"`
		Title       string    `json:"title"`
		PullRequest *struct{} `json:"pull_request"`
	} `json:"issue"`
	WorkflowRun *struct {
		ID         int64  `json:"id"`
		Name       string `json:"name"`
		HeadBranch string `json:"head_branch"`
		HeadSHA    string `json:"head_sha"`
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
		HTMLURL    string `json:"html_url"`
	} `json:"workflow_run"`
	// status event
	SHA     string `json:"sha"`
	Context string `json:"context"`
	State   string `json:"state"`
}

type githubAccount struct {
	Login     string `json:"login"`
	Type      string `json:"type"`
	AvatarURL string `json:"avatar_url"`
}

type githubRepo struct {
	FullName string `json:"full_name"`
}

func repoNames(list []githubRepo) []string {
	out := make([]string, 0, len(list))
	for _, r := range list {
		if r.FullName != "" {
			out = append(out, r.FullName)
		}
	}
	return out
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
	event := r.Header.Get("X-GitHub-Event")
	deliveryID := strings.TrimSpace(r.Header.Get("X-GitHub-Delivery"))
	var claimToken string
	if deliveryID != "" {
		claim, token, derr := a.store.BeginGitHubDelivery(r.Context(), deliveryID, event)
		if derr != nil {
			slog.Error("begin github delivery", "delivery", deliveryID, "err", derr)
			writeErr(w, http.StatusInternalServerError, "cannot record webhook delivery")
			return
		}
		if claim == "duplicate" {
			writeJSON(w, http.StatusOK, map[string]string{"status": "duplicate"})
			return
		}
		if claim == "in_progress" {
			writeErr(w, http.StatusServiceUnavailable, "webhook delivery is already in progress")
			return
		}
		claimToken = token
	}
	abortDelivery := func() {
		if deliveryID == "" {
			return
		}
		abortCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
		defer cancel()
		if aerr := a.store.AbortGitHubDelivery(abortCtx, deliveryID, claimToken); aerr != nil {
			slog.Error("abort github delivery", "delivery", deliveryID, "err", aerr)
		}
	}
	var finalized bool
	var handlerErr error
	switch event {
	case "installation", "installation_repositories":
		handlerErr = a.onInstallation(r, &ev)
	case "pull_request", "check_run", "status", "pull_request_review", "pull_request_review_comment", "issue_comment", "workflow_run":
		if event == "pull_request" {
			a.learnInstallation(r, &ev)
		}
		// The installation of the event finds the team. The event of an
		// installation that no team has claimed changes nothing.
		team, terr := a.installationTeam(r, &ev)
		if terr != nil {
			handlerErr = terr
			break
		}
		if team == "" {
			break
		}
		switch {
		case event == "pull_request":
			finalized, handlerErr = a.onPullRequest(r, team, deliveryID, claimToken, &ev)
		case event == "check_run" && ev.CheckRun != nil:
			c := ev.CheckRun
			finalized, handlerErr = a.onCheck(r, team, deliveryID, claimToken, ev.Repository.FullName, c.HeadSHA, c.Name, checkStatus(c.Status, c.Conclusion))
		case event == "status":
			finalized, handlerErr = a.onCheck(r, team, deliveryID, claimToken, ev.Repository.FullName, ev.SHA, ev.Context, statusState(ev.State))
		case event == "pull_request_review" && ev.Action == "submitted" && ev.PullRequest != nil && ev.Review != nil:
			finalized, handlerErr = a.onPullRequestReview(r, team, deliveryID, claimToken, &ev)
		case event == "pull_request_review_comment" && ev.Action == "created" && ev.PullRequest != nil && ev.Comment != nil:
			finalized, handlerErr = a.onPullRequestComment(r, team, deliveryID, claimToken, ev.Repository.FullName, ev.PullRequest.Number, ev.Comment.User.Login, ev.Comment.Body, ev.Comment.Path, ev.Comment.HTMLURL)
		case event == "issue_comment" && ev.Action == "created" && ev.Issue != nil && ev.Issue.PullRequest != nil && ev.Comment != nil:
			finalized, handlerErr = a.onPullRequestComment(r, team, deliveryID, claimToken, ev.Repository.FullName, ev.Issue.Number, ev.Comment.User.Login, ev.Comment.Body, "", ev.Comment.HTMLURL)
		case event == "workflow_run" && ev.Action == "completed" && ev.WorkflowRun != nil:
			finalized, handlerErr = a.onWorkflowRun(r, team, deliveryID, claimToken, &ev)
		}
	}
	if handlerErr != nil {
		abortDelivery()
		slog.Error("process github webhook", "event", event, "delivery", deliveryID, "err", handlerErr)
		writeErr(w, http.StatusInternalServerError, "failed to process webhook event")
		return
	}
	if deliveryID != "" && !finalized {
		if ferr := a.store.FinishGitHubDelivery(r.Context(), deliveryID, claimToken); ferr != nil {
			abortDelivery()
			slog.Error("finish github delivery", "delivery", deliveryID, "err", ferr)
			writeErr(w, http.StatusInternalServerError, "failed to finalize webhook delivery")
			return
		}
	}
	// GitHub needs a 2xx also for an event that cotask does not use.
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// installationTeam returns the team of the installation of an event, or ""
// when the event names no installation that a team has.
func (a *API) installationTeam(r *http.Request, ev *githubEvent) (string, error) {
	if ev.Installation == nil || ev.Installation.ID == 0 {
		return "", nil
	}
	team, err := a.store.InstallationTeam(r.Context(), ev.Installation.ID)
	if err != nil {
		slog.Warn("find the team of an installation", "id", ev.Installation.ID, "err", err)
		return "", err
	}
	return team, nil
}

// onInstallation keeps an installation of the App and its repositories.
func (a *API) onInstallation(r *http.Request, ev *githubEvent) error {
	in := ev.Installation
	if in == nil || in.ID == 0 {
		return nil
	}
	ctx := r.Context()
	if r.Header.Get("X-GitHub-Event") == "installation" && ev.Action == "deleted" {
		if err := a.store.DeleteInstallation(ctx, in.ID); err != nil {
			slog.Error("remove an installation", "id", in.ID, "err", err)
			return err
		}
		return nil
	}
	input := store.InstallationInput{
		ID: in.ID, Account: in.Account.Login, AccountType: in.Account.Type, AvatarURL: in.Account.AvatarURL,
	}
	if in.RepositorySelection != "" {
		all := in.RepositorySelection == "all"
		input.AllRepos = &all
	}
	switch ev.Action {
	case "suspend", "unsuspend":
		suspended := ev.Action == "suspend"
		input.Suspended = &suspended
	}
	err := a.store.UpsertInstallation(ctx, input)
	if err == nil && ev.Repositories != nil {
		err = a.store.SetInstallationRepos(ctx, in.ID, repoNames(ev.Repositories))
	}
	if err == nil {
		err = a.store.ChangeInstallationRepos(ctx, in.ID, repoNames(ev.RepositoriesAdded), repoNames(ev.RepositoriesRemoved))
	}
	if err != nil {
		slog.Error("store an installation", "id", in.ID, "err", err)
		return err
	}
	return nil
}

// learnInstallation records the installation that an event of a repository
// names. The list stays correct when the server did not get the event of the
// installation itself.
func (a *API) learnInstallation(r *http.Request, ev *githubEvent) {
	in := ev.Installation
	if in == nil || in.ID == 0 || ev.Repository.FullName == "" {
		return
	}
	ctx := r.Context()
	err := a.store.UpsertInstallation(ctx, store.InstallationInput{
		ID: in.ID, Account: ev.Repository.Owner.Login, AccountType: ev.Repository.Owner.Type, AvatarURL: ev.Repository.Owner.AvatarURL,
	})
	if err == nil {
		err = a.store.ChangeInstallationRepos(ctx, in.ID, []string{ev.Repository.FullName}, nil)
	}
	if err != nil {
		slog.Warn("learn an installation", "id", in.ID, "err", err)
	}
}

// handleGitHub tells a client how the team is connected to GitHub. The
// install URL carries the team in its state: GitHub gives the state back to
// the setup URL, which gives the new installation to the team. Without the
// OAuth client of the App the server cannot verify an installation, so it
// gives no install URL.
func (a *API) handleGitHub(w http.ResponseWriter, r *http.Request) {
	team := teamIDFrom(r.Context())
	list, err := a.store.ListInstallations(r.Context(), team)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	verify := a.cfg.GitHubApp != "" && a.github.Configured()
	// Only an owner or an admin can install the App for the team.
	installURL := ""
	if verify && canManageTeam(r.Context()) {
		installURL = "https://github.com/apps/" + a.cfg.GitHubApp + "/installations/new?state=" + url.QueryEscape(a.installState(team))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"appSlug": a.cfg.GitHubApp, "installUrl": installURL,
		"webhook": a.cfg.GitHubSecret != "", "verify": verify, "installations": list,
	})
}

// installState signs a team for the state of an install URL, so that a
// setup request cannot name a team that did not ask for the installation.
func (a *API) installState(teamID string) string {
	mac := hmac.New(sha256.New, []byte(a.cfg.JWTSecret))
	mac.Write([]byte("github-install:" + teamID))
	return teamID + "." + hex.EncodeToString(mac.Sum(nil))
}

// installStateTeam returns the team of a state that installState made, or "".
func (a *API) installStateTeam(state string) string {
	team, _, ok := strings.Cut(state, ".")
	if !ok || team == "" || !hmac.Equal([]byte(a.installState(team)), []byte(state)) {
		return ""
	}
	return team
}

// handleGitHubSetup is the setup URL of the App: GitHub sends the browser
// here after an installation, with the state of the install URL and the
// OAuth code of the person. The server gives the installation to the team
// of the state only when GitHub says that the person can access it, so a
// member cannot take an installation of another account, such as the next
// id. Then the person returns to the page that shows the installations,
// with github_error when the server did not claim the installation.
func (a *API) handleGitHubSetup(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page := "/settings?tab=integrations"
	team := a.installStateTeam(q.Get("state"))
	if team == "" {
		page += "&github_error=state"
	} else {
		if reason := a.claimInstallation(r, team, q.Get("installation_id"), q.Get("code")); reason != "" {
			page += "&github_error=" + reason
		}
		// The page of the team that asked for the installation. Without a
		// team, the web app opens the page in the last team of the person.
		if t, err := a.store.Team(r.Context(), team); err == nil {
			page = "/t/" + t.Slug + page
		}
	}
	base := a.cfg.AppURL
	if base == "" {
		if origins := a.cfg.CORSOrigins(); origins[0] != "*" {
			base = strings.TrimRight(origins[0], "/")
		}
	}
	http.Redirect(w, r, base+page, http.StatusFound)
}

// claimInstallation verifies an installation with GitHub and gives it to the
// team. It returns "" on success, else the reason: "not_verified" when GitHub
// did not confirm that the person can access it, "taken" when another team
// has it, "failed" for an error of the server.
func (a *API) claimInstallation(r *http.Request, team, rawID, code string) string {
	ctx := r.Context()
	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || id <= 0 {
		return "not_verified"
	}
	in, err := a.github.Verify(ctx, code, id)
	if err != nil {
		slog.Warn("verify an installation", "id", id, "team", team, "err", err)
		return "not_verified"
	}
	if err := a.store.ClaimInstallation(ctx, id, team); errors.Is(err, store.ErrConflict) {
		slog.Warn("an installation of another team", "id", id, "team", team)
		return "taken"
	} else if err != nil {
		slog.Error("give an installation to a team", "id", id, "err", err)
		return "failed"
	}
	// The events of the App can come later: keep what GitHub said.
	input := store.InstallationInput{
		ID: id, Account: in.Account.Login, AccountType: in.Account.Type, AvatarURL: in.Account.AvatarURL,
	}
	if in.RepositorySelection != "" {
		all := in.RepositorySelection == "all"
		input.AllRepos = &all
	}
	suspended := in.SuspendedAt != nil
	input.Suspended = &suspended
	if err := a.store.UpsertInstallation(ctx, input); err != nil {
		slog.Warn("store an installation", "id", id, "err", err)
	}
	return ""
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

func (a *API) onPullRequest(r *http.Request, team, deliveryID, claimToken string, ev *githubEvent) (bool, error) {
	p := ev.PullRequest
	if p == nil || ev.Repository.FullName == "" {
		return false, nil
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
	// belongs to the task of its branch, or to a task that it names, in the
	// team of the installation.
	prTeam, err := a.store.PullRequestTeam(ctx, in.Repo, in.Number)
	if err != nil {
		return false, err
	}
	if prTeam != "" && prTeam != team {
		return false, nil // the pull request is of a task of another team
	}
	taskID := ""
	if task, err := a.store.TaskForPullRequest(ctx, team, p.Head.Ref, p.Title, p.Body); err == nil {
		taskID = task.ID
	}
	pr, before, created, err := a.store.UpsertPullRequest(ctx, taskID, in)
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrConflict) {
		return false, nil // the pull request belongs to no task of the team
	}
	if err != nil {
		slog.Error("store a pull request", "repo", in.Repo, "number", in.Number, "err", err)
		return false, err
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

	task, terr := a.store.GetTask(ctx, pr.TaskID)
	if errors.Is(terr, store.ErrNotFound) {
		return false, nil
	}
	if terr != nil {
		return false, terr
	}
	if task.ProjectID == nil || *task.ProjectID == "" {
		return false, nil
	}
	attrs := map[string]string{
		"repo":     pr.Repo,
		"prNumber": strconv.Itoa(pr.Number),
		"state":    pr.State,
		"action":   ev.Action,
	}
	var waitEvent, waitSummary string
	if pr.State == "merged" {
		waitEvent, waitSummary = "pr.merged", "PR "+pr.Repo+"#"+strconv.Itoa(pr.Number)+" merged: "+pr.Title
	} else if pr.State == "closed" && before != "closed" {
		waitEvent, waitSummary = "pr.closed", "PR "+pr.Repo+"#"+strconv.Itoa(pr.Number)+" closed: "+pr.Title
	} else if strings.EqualFold(p.MergeableState, "dirty") {
		waitEvent, waitSummary = "pr.conflicted", "PR "+pr.Repo+"#"+strconv.Itoa(pr.Number)+" has merge conflicts (mergeable_state=dirty): "+pr.Title
	} else if ev.Action == "synchronize" {
		waitEvent, waitSummary = "pr.synchronized", "PR "+pr.Repo+"#"+strconv.Itoa(pr.Number)+" updated with new commits ("+p.Head.SHA+")"
	}
	if waitEvent == "" {
		return false, nil
	}
	pc := &waitPostCommit{}
	if err := a.store.ProcessGitHubDeliveryAtomic(ctx, deliveryID, claimToken, func(tx *sql.Tx) error {
		return a.dispatchEventWaitsTx(ctx, tx, pc, *task.ProjectID, pr.TaskID, waitEvent, attrs, waitSummary, "", true)
	}); err != nil {
		return false, err
	}
	pc.apply(ctx, a)
	return deliveryID != "", nil
}

func (a *API) onPullRequestReview(r *http.Request, team, deliveryID, claimToken string, ev *githubEvent) (bool, error) {
	ctx := r.Context()
	pr, projectID, err := a.store.FindPullRequestByRepoNumber(ctx, team, ev.Repository.FullName, ev.PullRequest.Number)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if projectID == "" {
		return false, nil
	}
	author := ev.Review.User.Login
	trusted, err := a.resolveTrustedRequester(ctx, team, projectID, "pr.review", author)
	if err != nil {
		return false, err
	}
	state := strings.ToLower(strings.TrimSpace(ev.Review.State))
	summary := "Review (" + state + ") by @" + author + " on " + pr.Repo + "#" + strconv.Itoa(pr.Number)
	if body := strings.TrimSpace(ev.Review.Body); body != "" {
		summary += ":\n" + body
	}
	attrs := map[string]string{
		"repo":         pr.Repo,
		"prNumber":     strconv.Itoa(pr.Number),
		"review_state": state,
		"author":       author,
		"body":         ev.Review.Body,
	}
	pc := &waitPostCommit{publishRooms: []string{pr.TaskID}}
	if err := a.store.ProcessGitHubDeliveryAtomic(ctx, deliveryID, claimToken, func(tx *sql.Tx) error {
		if err := store.AppendRoomEventTx(ctx, tx, pr.TaskID, engine.Event{
			Type: engine.EventPullRequest,
			Payload: map[string]any{
				"action": "review_" + state, "number": pr.Number, "url": ev.Review.HTMLURL,
				"repo": pr.Repo, "author": author, "body": engine.Fence(ev.Review.Body),
			},
		}); err != nil {
			return err
		}
		return a.dispatchEventWaitsTx(ctx, tx, pc, projectID, pr.TaskID, "pr.review", attrs, summary, author, trusted)
	}); err != nil {
		return false, err
	}
	pc.apply(ctx, a)
	return deliveryID != "", nil
}

func (a *API) onPullRequestComment(r *http.Request, team, deliveryID, claimToken, repo string, number int, author, body, path, htmlURL string) (bool, error) {
	ctx := r.Context()
	pr, projectID, err := a.store.FindPullRequestByRepoNumber(ctx, team, repo, number)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if projectID == "" {
		return false, nil
	}
	trusted, err := a.resolveTrustedRequester(ctx, team, projectID, "pr.comment", author)
	if err != nil {
		return false, err
	}
	summary := "Comment by @" + author + " on " + pr.Repo + "#" + strconv.Itoa(pr.Number)
	if path != "" {
		summary += " (" + path + ")"
	}
	if b := strings.TrimSpace(body); b != "" {
		summary += ":\n" + b
	}
	attrs := map[string]string{
		"repo":     pr.Repo,
		"prNumber": strconv.Itoa(pr.Number),
		"author":   author,
	}
	pc := &waitPostCommit{publishRooms: []string{pr.TaskID}}
	if err := a.store.ProcessGitHubDeliveryAtomic(ctx, deliveryID, claimToken, func(tx *sql.Tx) error {
		if err := store.AppendRoomEventTx(ctx, tx, pr.TaskID, engine.Event{
			Type: engine.EventPullRequest,
			Payload: map[string]any{
				"action": "comment", "number": pr.Number, "url": htmlURL,
				"repo": pr.Repo, "author": author, "path": path, "body": engine.Fence(body),
			},
		}); err != nil {
			return err
		}
		return a.dispatchEventWaitsTx(ctx, tx, pc, projectID, pr.TaskID, "pr.comment", attrs, summary, author, trusted)
	}); err != nil {
		return false, err
	}
	pc.apply(ctx, a)
	return deliveryID != "", nil
}

func (a *API) onWorkflowRun(r *http.Request, team, deliveryID, claimToken string, ev *githubEvent) (bool, error) {
	ctx := r.Context()
	wr := ev.WorkflowRun
	repo := ev.Repository.FullName
	if repo == "" || wr == nil {
		return false, nil
	}
	projects, err := a.store.ProjectsForRepo(ctx, team, repo)
	if err != nil {
		return false, err
	}
	summary := "Workflow " + wr.Name + " finished (" + wr.Conclusion + ") on " + repo + "@" + wr.HeadBranch
	if wr.HTMLURL != "" {
		summary += " " + wr.HTMLURL
	}
	attrs := map[string]string{
		"repo":       repo,
		"workflow":   wr.Name,
		"branch":     wr.HeadBranch,
		"conclusion": wr.Conclusion,
		"sha":        wr.HeadSHA,
	}
	pc := &waitPostCommit{}
	if err := a.store.ProcessGitHubDeliveryAtomic(ctx, deliveryID, claimToken, func(tx *sql.Tx) error {
		for _, projectID := range projects {
			if err := a.dispatchEventWaitsTx(ctx, tx, pc, projectID, "", "workflow.finished", attrs, summary, "", true); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return false, err
	}
	pc.apply(ctx, a)
	return deliveryID != "", nil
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
	updated, _, err := a.store.UpdateTask(ctx, task.ID, "github", map[string]any{"state_id": stateID}, nil)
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

func (a *API) onCheck(r *http.Request, team, deliveryID, claimToken, repo, sha, name, status string) (bool, error) {
	if repo == "" || sha == "" || name == "" {
		return false, nil
	}
	ctx := r.Context()
	changes, err := a.store.SetCheck(ctx, team, repo, sha, name, status)
	if err != nil {
		slog.Error("store a check", "repo", repo, "sha", sha, "err", err)
		return false, err
	}
	type ciDispatch struct {
		projectID string
		taskID    string
		summary   string
		attrs     map[string]string
	}
	var dispatches []ciDispatch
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
		if c.PR.State == "open" && (c.PR.Checks == "success" || c.PR.Checks == "failure") && c.Before != c.PR.Checks {
			task, terr := a.store.GetTask(ctx, c.PR.TaskID)
			if errors.Is(terr, store.ErrNotFound) {
				continue
			}
			if terr != nil {
				return false, terr
			}
			if task.ProjectID != nil && *task.ProjectID != "" {
				summary := "CI finished (" + c.PR.Checks + ") on " + c.PR.Repo + "#" + strconv.Itoa(c.PR.Number)
				if len(c.PR.FailedChecks) > 0 {
					summary += " failed: " + strings.Join(c.PR.FailedChecks, ", ")
				}
				dispatches = append(dispatches, ciDispatch{
					projectID: *task.ProjectID,
					taskID:    c.PR.TaskID,
					summary:   summary,
					attrs: map[string]string{
						"repo":       c.PR.Repo,
						"prNumber":   strconv.Itoa(c.PR.Number),
						"checks":     c.PR.Checks,
						"conclusion": c.PR.Checks,
					},
				})
			}
		}
	}
	if len(dispatches) == 0 {
		return false, nil
	}
	pc := &waitPostCommit{}
	if err := a.store.ProcessGitHubDeliveryAtomic(ctx, deliveryID, claimToken, func(tx *sql.Tx) error {
		for _, d := range dispatches {
			if err := a.dispatchEventWaitsTx(ctx, tx, pc, d.projectID, d.taskID, "pr.ci_finished", d.attrs, d.summary, "", true); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return false, err
	}
	pc.apply(ctx, a)
	return deliveryID != "", nil
}
