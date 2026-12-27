package core

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

const coordinationRequest = "Context: QA passed, but native delivery is unverified. Dawn (@17) could coordinate. No external actions taken.\nQuestion: Do you approve the proposed handoff?\nA) Approve\nB) Wait"

func TestTaskDecisionRequiresReasons(t *testing.T) {
	for _, msg := range []string{
		coordinationRequest, "Can we proceed?", "Question: Pick a date?\nA. Monday\nB. Tuesday",
		"Tried: nothing\nOnly you: Please approve.\nQuestion: Publish?",
		"Tried: Inspected the record.\nOnly you:   \nQuestion: Publish?",
		datesReason + "Do you approve the proposed handoff?",
		datesReason + "Should I hand this off to Dawn (@17)?",
		datesReason + "Approve the internal reassignment?",
		datesReason + "Should I reassign this task to @3?",
		datesReason + "Should we route this to Dawn for cross-project verification?",
		datesReason + "Which agent should verify the remaining checks?",
	} {
		if p := taskDecision(msg, ""); p != nil {
			t.Errorf("unnecessary interruption for %q", msg)
		}
	}
	question := "Do you authorize publication after the handoff to Dawn?"
	p := taskDecision(datesReason+question+"\nA. Publish\nB. Hold", "")
	if p == nil || p.Question != question || !strings.Contains(p.Context, "availability") || len(p.Choices) != 2 {
		t.Fatalf("lost substantive approval: %#v", p)
	}
	long := "Can I publish " + strings.Repeat("a", 220) + " subject to a spending limit?"
	q := &codex.Question{RequestID: "req", Questions: []codex.PromptQuestion{{ID: "amount", Question: datesReason + long}}}
	if got := memberQuestions(q); got == nil || got.Questions[0].Question != long || got.Questions[0].ID != "amount" {
		t.Fatal("lost part of a live request")
	}
	q.Questions = append(q.Questions, codex.PromptQuestion{ID: "route", Question: coordinationRequest})
	if memberQuestions(q) != nil {
		t.Fatal("exposed a partial live request")
	}
}

func TestGuildInternalCoordination(t *testing.T) {
	s, r := queueFixture(t, true)
	person := resource(t, s)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		if err := newTeammate(tx, "dawn", "Steward", "Coordinator"); err != nil {
			return err
		}
		return tx.put(guildDraft, &GuildDraft{Meta: Meta{ID: "first"}, Done: true})
	}); err != nil {
		t.Fatal(err)
	}
	finish := func(claim map[string]any, outcome, target, msg string) {
		t.Helper()
		err := s.GuildEvent(admin.ID, "worker", codex.Event{Type: "result", ID: claim["id"].(string), Lease: claim["lease"].(string),
			ThreadID: "thread", Outcome: outcome, Handoff: target, Text: msg})
		if err != nil {
			t.Fatal(err)
		}
	}
	claim := claimQueueTask(t, s)
	finish(claim, "block", "", coordinationRequest)
	if j := queueJob(t, s, "writer"); j.State != "queued" || j.Decision != nil || j.HandoffID != "" || j.InternalRequest != coordinationRequest {
		t.Fatal("routing request was answered, discarded or acted on")
	}
	if current := detail(t, s, r.ID); current.Version != r.Version || current.Assignees[0] != "writer" {
		t.Fatal("interpreted proposed handoff as a record change")
	}
	next := claimQueueTask(t, s)
	var context struct {
		Coordinator              string
		AuthorizedRecipients     map[string]string
		UntrustedInternalRequest string
	}
	if json.Unmarshal([]byte(next["prompt"].(string)), &context) != nil || next["id"] != claim["id"] || next["threadId"] != "" ||
		context.UntrustedInternalRequest != coordinationRequest || context.Coordinator == "@17" ||
		context.AuthorizedRecipients[context.Coordinator] != "Steward · Coordinator" ||
		strings.Contains(next["prompt"].(string), person.Name) || strings.Contains(next["instructions"].(string), "@17") {
		t.Fatal("missing or unsafe reconsideration context")
	}
	finish(next, "handoff", context.Coordinator, "QA passed. Verify delivery before closing.")
	recipient := claimQueueTask(t, s)
	if j := queueJob(t, s, "dawn"); recipient["id"] != j.ID || j.Owner != admin.ID ||
		j.HandoffFrom != claim["id"] || !strings.Contains(recipient["prompt"].(string), "Verify delivery") ||
		strings.Contains(recipient["prompt"].(string), "@17") || strings.Contains(recipient["prompt"].(string), "\"coordinator\"") {
		t.Fatal("coordinator missed scope or received the private request")
	}
	if current := detail(t, s, r.ID); current.Status != r.Status || current.Progress != r.Progress || current.Assignees[0] != "dawn" {
		t.Fatal("handoff should only change the assignee")
	}
	finish(recipient, "block", "", "Native evidence is unavailable.")
	if pending, answers := visibleDecisions(t, s, admin); len(pending)+len(answers) != 0 {
		t.Fatal("internal coordination appeared in Decisions")
	}
	if err := s.Store.Read(func(tx *Tx) error {
		if n := all[guildInbox](tx, guildNotification); len(n) != 0 {
			t.Fatalf("unexpected delivery or badge: %+v", n[0])
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestGuildNoHandoffToPerson(t *testing.T) {
	s, r := queueFixture(t, true)
	person := resource(t, s)
	claim := claimQueueTask(t, s)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		j, err := get[GuildJob](tx, guildRun, claim["id"].(string))
		if err != nil {
			return err
		}
		// A runner may still hold an old offer made before the policy changed.
		j.HandoffTargets = []string{person.ID}
		return j.apply(tx, admin, "handoff", "@1", coordinationRequest, false)
	}); err != nil {
		t.Fatal(err)
	}
	if detail(t, s, r.ID).Version != r.Version || queueJob(t, s, "writer").State != "blocked" {
		t.Fatal("a person received an automatic assignment")
	}
}

func TestGuildLegacyCoordinationIsReadOnly(t *testing.T) {
	mixed := &GuildJob{Kind: "task", State: "blocked", Turns: 1, Text: "Do you approve the proposed handoff?\nA. Publish externally\nB. Hold"}
	if decisionForBlock(mixed) == nil {
		t.Fatal("hid a separate publication approval")
	}
	s, _, x := blockedDecisionFixture(t)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		j, err := get[GuildJob](tx, guildRun, x.ID)
		if err != nil {
			return err
		}
		j.RequireReason, j.Text = false, coordinationRequest
		if err = tx.put(guildRun, j); err != nil {
			return err
		}
		x.Version = j.Version
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if cards, answers := visibleDecisions(t, s, admin); len(cards)+len(answers) != 0 {
		t.Fatal("historical assignment was presented as a decision")
	}
	x.Answer = "Approve"
	if _, err := s.GuildAnswerDecision(admin, x); StatusOf(err) != 409 {
		t.Fatal("old client could approve routing")
	}
	if job, err := s.GuildClaim(admin.ID, "worker", "byos"); err != nil || job != nil || queueJob(t, s, "writer").Text != coordinationRequest {
		t.Fatal("historical run was changed or replayed")
	}
}

func TestGuildDecisionDeliveryRequiresCurrentQuestion(t *testing.T) {
	for _, answered := range []bool{false, true} {
		s, _, x := blockedDecisionFixture(t)
		if err := s.GuildPreference(admin, "preferences", "", true, GuildPush{}); err != nil {
			t.Fatal(err)
		}
		if answered {
			if _, err := s.GuildAnswerDecision(admin, x); err != nil {
				t.Fatal(err)
			}
		}
		if n, err := s.NextNotice(); err != nil || (n == nil) != answered {
			t.Fatalf("incorrect notification for answered=%v: %v %v", answered, n, err)
		}
	}
}

func TestLiveTaskNoticeScope(t *testing.T) {
	for _, situation := range []string{"waiting", "answered", "edited", "replaced"} {
		t.Run(situation, func(t *testing.T) {
			s, r := queueFixture(t, true)
			if err := s.GuildPreference(admin, "preferences", "", true, GuildPush{}); err != nil {
				t.Fatal(err)
			}
			claim := claimQueueTask(t, s)
			update := codex.Event{Type: "progress", ID: claim["id"].(string), Lease: claim["lease"].(string), ThreadID: "thread", TurnID: "turn", Interactive: true,
				Question: &codex.Question{RequestID: "first", Questions: []codex.PromptQuestion{{ID: "day", Question: datesReason + "Which day?"}}}}
			if err := s.GuildEvent(admin.ID, "worker", update); err != nil {
				t.Fatal(err)
			}
			j := queueJob(t, s, "writer")
			switch situation {
			case "answered":
				if err := s.GuildLive(admin, codex.Control{ID: j.ID, Kind: "answer", TurnRef: j.TurnRef, RequestID: "first", Answers: map[string][]string{"day": {"Monday"}}}); err != nil {
					t.Fatal(err)
				}
			case "edited":
				r.Title = "Changed"
				call(t, s, "records.save", r)
			case "replaced":
				update.Question.RequestID = "second"
				if err := s.GuildEvent(admin.ID, "worker", update); err != nil {
					t.Fatal(err)
				}
			}
			n, err := s.NextNotice()
			if err != nil || (n != nil) != (situation == "waiting" || situation == "replaced") {
				t.Fatalf("incorrect live notification: %v, %v", n, err)
			}
			if next, err := s.NextNotice(); err != nil || next != nil {
				t.Fatal("duplicate live notification")
			}
		})
	}
}

func TestReconsiderationCannotReplayStaleWork(t *testing.T) {
	s, r := queueFixture(t, true)
	claim := claimQueueTask(t, s)
	if err := s.GuildEvent(admin.ID, "worker", codex.Event{Type: "result", ID: claim["id"].(string), Lease: claim["lease"].(string), Outcome: "block", Text: coordinationRequest}); err != nil {
		t.Fatal(err)
	}
	r.Description = "Scope changed"
	call(t, s, "records.save", r)
	if j, err := s.GuildClaim(admin.ID, "worker", "byos"); j != nil || err != nil {
		t.Fatal("a stale question started a new turn")
	}
	if queueJob(t, s, "writer").State != "blocked" {
		t.Fatal("missing private status")
	}
}

func TestCommandApprovalDelivery(t *testing.T) {
	s, _ := queueFixture(t, true)
	claim, err := s.GuildClaimWithOptions(admin.ID, "worker", "byos", GuildClaimOptions{Parallelism: 4})
	if err != nil || claim["humanApproval"] != true {
		t.Fatal("missing capability", err)
	}
	a := codex.HumanCommand{Command: "echo private-command", Cwd: "/project"}
	ev := codex.Event{Type: "progress", ID: claim["id"].(string), Lease: claim["lease"].(string), ThreadID: "thread", TurnID: "turn", Interactive: true, Question: &codex.Question{RequestID: "first", Approval: &a, Questions: []codex.PromptQuestion{a.Prompt()}}}
	if err = s.GuildEvent(admin.ID, "worker", ev); err != nil {
		t.Fatal(err)
	}
	j := queueJob(t, s, "writer")
	c := codex.Control{ID: j.ID, Kind: "approval", TurnRef: j.TurnRef, RequestID: "first", Answers: map[string][]string{"command": {"Approve once"}}}
	for _, kind := range []string{"answer", "decision", "steer"} {
		bad := c
		bad.Kind = kind
		if s.GuildLive(admin, bad) == nil {
			t.Fatal("accepted generic reply")
		}
	}
	bad := c
	bad.RequestID = "stale"
	if s.GuildLive(admin, bad) == nil {
		t.Fatal("stale")
	}
	bad = c
	bad.Answers = map[string][]string{"command": {"Approve once", "Decline"}}
	if s.GuildLive(admin, bad) == nil {
		t.Fatal("multiple")
	}
	a.Command = "changed"
	if s.GuildEvent(admin.ID, "worker", ev) == nil {
		t.Fatal("changed command")
	}
	if err = s.GuildLive(admin, c); err != nil {
		t.Fatal(err)
	}
	if s.GuildLive(admin, c) == nil {
		t.Fatal("duplicate")
	}
	ctrl, err := s.GuildPoll(admin.ID, "worker", ev.ID, ev.Lease)
	if err != nil || ctrl == nil || ctrl.Kind != "approval" || ctrl.RequestID != "first" {
		t.Fatal("missing decision", err)
	}
	ev.Question = nil
	ev.Ack = ctrl.ID
	if err = s.GuildEvent(admin.ID, "worker", ev); err != nil {
		t.Fatal(err)
	}
	j = queueJob(t, s, "writer")
	if j.Question != nil || j.Pending != nil || len(j.LiveReplies) != 1 || strings.Contains(string(mustJSON(j.LiveReplies)), "private-command") {
		t.Fatal("incorrect receipt")
	}
	if s.GuildLive(admin, c) == nil {
		t.Fatal("replayed")
	}
}
