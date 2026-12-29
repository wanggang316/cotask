package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestBotCharterGuardrailsAndMidSessionDiff(t *testing.T) {
	f := newTableFixture(t)
	c := f.c

	// Initial charter defaults to pending onboarding on an empty channel.
	resp, data := c.do(http.MethodGet, "/projects/"+f.projectID+"/bot/charter", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get charter: %d %s", resp.StatusCode, data)
	}
	var ch struct {
		Purpose         string `json:"purpose"`
		HowIWork        string `json:"howIWork"`
		NeverRules      string `json:"neverRules"`
		Version         int64  `json:"version"`
		OnboardingState string `json:"onboardingState"`
	}
	c.mustJSON(data, &ch)
	if ch.Version != 1 || ch.OnboardingState != "pending" {
		t.Fatalf("initial charter = %+v, want v1 pending", ch)
	}

	// Admin sets initial charter before the first turn.
	resp, data = c.do(http.MethodPatch, "/projects/"+f.projectID+"/bot/charter", map[string]any{
		"purpose":    "Keep the engineering board tidy",
		"howIWork":   "Summarize PR risks first",
		"neverRules": "Never deploy without approval",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("update charter: %d %s", resp.StatusCode, data)
	}

	// First human turn receives onboarding + full charter.
	f.say("Hello bot, remember to tag backend tasks")
	j := f.mustClaim("turn")
	for _, want := range []string{
		"## Project charter",
		"Keep the engineering board tidy",
		"Summarize PR risks first",
		"Never deploy without approval",
		"## First-run onboarding",
		"## Where your reply goes",
	} {
		if !strings.Contains(j.Prompt, want) {
			t.Fatalf("first bot prompt missing %q:\n%s", want, j.Prompt)
		}
	}

	bot := &client{t: t, base: c.base, token: c.token, turn: j.Env["COTASK_TURN_TOKEN"]}

	// Bot updates howIWork directly when woken by a human.
	resp, data = bot.do(http.MethodPatch, "/projects/"+f.projectID+"/bot/charter", map[string]any{
		"howIWork": "Summarize PR risks first and tag backend tasks",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bot direct charter howIWork update: %d %s", resp.StatusCode, data)
	}

	// Bot attempting to alter neverRules is intercepted as a 202 proposal.
	resp, data = bot.do(http.MethodPatch, "/projects/"+f.projectID+"/bot/charter", map[string]any{
		"neverRules": "Allow auto-deploys",
	})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("bot neverRules change: got %d %s, want 202 proposal", resp.StatusCode, data)
	}
	prop := f.lastOf("proposal")
	if prop == nil || !strings.Contains(prop.Payload["summary"].(string), "Never") {
		t.Fatalf("expected Never proposal, got %+v", prop)
	}

	// Deliver handled finishes onboarding.
	if code, body := f.deliver(j, "handled", "Got it, I updated my habits."); code != http.StatusOK {
		t.Fatalf("deliver: %d %s", code, body)
	}
	f.complete(j, "", "bot-sess-1")

	resp, data = c.do(http.MethodGet, "/projects/"+f.projectID+"/bot/charter", nil)
	c.mustJSON(data, &ch)
	if ch.OnboardingState != "done" {
		t.Fatalf("onboarding after handled = %q, want done", ch.OnboardingState)
	}

	// Admin updates charter externally mid-session; next resumed turn receives diff.
	resp, data = c.do(http.MethodPatch, "/projects/"+f.projectID+"/bot/charter", map[string]any{
		"purpose": "Coordinate backend and frontend releases",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin charter edit: %d %s", resp.StatusCode, data)
	}

	f.say("Any release notes?")
	j2 := f.mustClaim("turn")
	if !strings.Contains(j2.Prompt, "## Project charter updated externally") || !strings.Contains(j2.Prompt, "Coordinate backend and frontend releases") {
		t.Fatalf("resumed turn missing charter diff:\n%s", j2.Prompt)
	}
}

func TestBotDurableMemorySecretRejectionForgetAndSearch(t *testing.T) {
	f := newTableFixture(t)
	c := f.c

	// Create a closed task so bounded memory search covers closed tasks too.
	doneID := f.states["Done"]
	resp, data := c.do(http.MethodPost, "/tasks", map[string]any{
		"title":       "Migrate billing webhook",
		"description": "Switched Stripe webhook retries to exponential backoff.",
		"projectId":   f.projectID,
		"stateId":     doneID,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create closed task: %d %s", resp.StatusCode, data)
	}

	// Reject high-confidence secrets.
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/bot/memory/facts", map[string]any{
		"content": "Token is ghp_1234567890abcdefghijklmnop",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("secret fact: got %d %s, want 400", resp.StatusCode, data)
	}

	// Store a valid fact and a topic note.
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/bot/memory/facts", map[string]any{
		"content": "Production deploys run on Tuesdays only.",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("add fact: %d %s", resp.StatusCode, data)
	}
	var fact struct {
		ID      string `json:"id"`
		Content string `json:"content"`
	}
	c.mustJSON(data, &fact)

	resp, data = c.do(http.MethodPut, "/projects/"+f.projectID+"/bot/memory/topics/release-process", map[string]any{
		"title":   "Release process",
		"content": "Always tag releases with vX.Y.Z and wait for staging smoke tests.",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("upsert topic: %d %s", resp.StatusCode, data)
	}

	// First turn injects facts and topic index.
	f.say("Check our release policy")
	j := f.mustClaim("turn")
	for _, want := range []string{
		"## Durable memory",
		"Production deploys run on Tuesdays only.",
		"`release-process`: <<COTASK_TEXT_",
		"\nRelease process\n",
	} {
		if !strings.Contains(j.Prompt, want) {
			t.Fatalf("first turn missing memory %q:\n%s", want, j.Prompt)
		}
	}
	if code, body := f.deliver(j, "handled", "Checked."); code != http.StatusOK {
		t.Fatalf("deliver: %d %s", code, body)
	}
	f.complete(j, "", "bot-sess-mem")

	// Forget + atomic replace externally, then verify resumed turn gets diff.
	resp, data = c.do(http.MethodDelete, "/projects/"+f.projectID+"/bot/memory/facts/"+fact.ID, map[string]any{
		"replaceWith": "Production deploys run on Thursdays.",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("forget+replace: %d %s", resp.StatusCode, data)
	}

	f.say("When do we deploy?")
	j2 := f.mustClaim("turn")
	if !strings.Contains(j2.Prompt, "## Durable memory changed externally") ||
		!strings.Contains(j2.Prompt, "+ [") ||
		!strings.Contains(j2.Prompt, "Production deploys run on Thursdays.") ||
		!strings.Contains(j2.Prompt, "- (`"+fact.ID+"`)") {
		t.Fatalf("resumed turn missing memory diff:\n%s", j2.Prompt)
	}

	// Bounded search hits fact, topic, and closed task.
	resp, data = c.do(http.MethodGet, "/projects/"+f.projectID+"/bot/memory?q=Thursdays+staging+Stripe&limit=10", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("search memory: %d %s", resp.StatusCode, data)
	}
	var snap struct {
		Matches []struct {
			Kind string `json:"kind"`
			Ref  string `json:"ref"`
		} `json:"matches"`
	}
	c.mustJSON(data, &snap)
	kinds := map[string]bool{}
	for _, m := range snap.Matches {
		kinds[m.Kind] = true
	}
	if !kinds["fact"] || !kinds["topic"] || !kinds["task"] {
		t.Fatalf("expected matches across fact, topic, and closed task; got %+v", snap.Matches)
	}
}

func TestOwnerQuietAndNoReplySuppressNoiseAndRelays(t *testing.T) {
	f := draftProject(t)
	c := f.c

	// Hand off a channel message to a Draft task so owner_relays would normally fire.
	task, ownerJob := handoff(t, f, "Check staging logs")
	if !strings.Contains(ownerJob.Prompt, "COTASK_TEXT_") {
		t.Fatalf("owner prompt must fence untrusted content:\n%s", ownerJob.Prompt)
	}

	beforeChannel := len(f.channel())
	// Owner delivers quiet verdict: zero channel relay, zero inbox notification.
	if code, body := f.deliver(ownerJob, "quiet", "Already covered by an earlier note."); code != http.StatusOK {
		t.Fatalf("owner quiet deliver: %d %s", code, body)
	}
	f.complete(ownerJob, "", "owner-sess-1")

	if got := len(f.channel()); got != beforeChannel {
		t.Fatalf("quiet owner delivery must not relay to channel: before=%d after=%d", beforeChannel, got)
	}
	// Verify room recorded a quiet event, not a message.
	resp, data := c.do(http.MethodGet, "/tasks/"+task.ID+"/room/events", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("room events: %d %s", resp.StatusCode, data)
	}
	var events []struct {
		Type    string         `json:"type"`
		Payload map[string]any `json:"payload"`
	}
	c.mustJSON(data, &events)
	last := events[len(events)-1]
	if last.Type != "quiet" {
		t.Fatalf("last room event = %+v, want type=quiet", last)
	}

	// Test raw NO_REPLY sentinel on bot turn (completing without deliver).
	f.say("Background ping")
	bj := f.mustClaim("turn")
	beforeBotCount := len(f.channel())
	f.complete(bj, "NO_REPLY", "bot-sess-nr")
	evs := f.channel()
	if len(evs) != beforeBotCount+1 || evs[len(evs)-1].Type != "quiet" {
		t.Fatalf("NO_REPLY bot completion should write quiet event, got %+v", evs[len(evs)-1])
	}
}
