package core

import (
	"strings"
	"sync"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

const hireExample = `{"proposeSpecialist":{"name":"Nia","role":"Accessibility auditor","reason":"No existing specialist can audit keyboard accessibility."}}`

func TestGuildHiringDedicatedQuestion(t *testing.T) {
	for _, question := range []string{"Do you approve the proposed virtual hire?", "May I create a new agent?", "Should we hire a virtual specialist?"} {
		raw := datesReason + question
		if taskDecision(raw, "") != nil || memberQuestions(&codex.Question{Questions: []codex.PromptQuestion{{Question: raw}}}) != nil {
			t.Fatalf("ordinary reply offered for %q", question)
		}
	}
	if taskDecision(datesReason+"Do you approve the budget for an external recruiting agent?", "") == nil {
		t.Fatal("hid a separate spending decision")
	}
}

func hiringFixture(t *testing.T, enabled bool) (*Service, *Record) {
	t.Helper()
	s, r := queueFixture(t, true)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		if e := tx.put(guildDraft, &GuildDraft{Meta: Meta{ID: "first"}, Done: true}); e != nil {
			return e
		}
		a := tx.personal(admin.ID)
		a.Config.AutoClose = true
		a.EmailEnabled = true
		if e := tx.put(guildPrivate, a); e != nil {
			return e
		}
		return newTeammate(tx, "dawn", "Dawn", "Guild Steward")
	}); err != nil {
		t.Fatal(err)
	}
	if enabled {
		if err := s.GuildHiring(admin, true, 0); err != nil {
			t.Fatal(err)
		}
	}
	return s, r
}

func submitHire(t *testing.T, s *Service, claim map[string]any, msg string) {
	t.Helper()
	if e := s.GuildEvent(admin.ID, "worker", codex.Event{Type: "result", ID: claim["id"].(string), Lease: claim["lease"].(string), Outcome: "block", Text: msg}); e != nil {
		t.Fatal(e)
	}
}

func pendingHire(t *testing.T, s *Service) GuildHireAction {
	t.Helper()
	submitQueueResult(t, s, "handoff", "dawn")
	claim := claimQueueTask(t, s)
	if !strings.Contains(claim["instructions"].(string), "proposeSpecialist") {
		t.Fatal("missing instructions")
	}
	submitHire(t, s, claim, hireExample)
	cards, history := visibleDecisions(t, s, admin)
	if len(cards) != 1 || cards[0].Hire == nil || len(history) != 0 {
		t.Fatal("expected one explicit hire, even with auto-close")
	}
	d := cards[0]
	return GuildHireAction{ID: d.ID, Version: d.Version, RecordVersion: d.RecordVersion, Action: "approve"}
}

func TestGuildHiringScope(t *testing.T) {
	for _, name := range []string{"off", "wrong agent", "disabled in flight", "enabled in flight", "extra fields", "empty role", "invalid name", "ambiguous name", "trail limit"} {
		t.Run(name, func(t *testing.T) {
			enabled := name != "off" && name != "enabled in flight"
			s, r := hiringFixture(t, enabled)
			if name != "wrong agent" {
				submitQueueResult(t, s, "handoff", "dawn")
			}
			if name == "trail limit" {
				j := queueJob(t, s, "dawn")
				j.Trail = []string{"writer", "1", "2", "3", "4", "dawn"}
				if err := s.Store.Write(admin, func(tx *Tx) error { return tx.put(guildRun, j) }); err != nil {
					t.Fatal(err)
				}
			}
			claim := claimQueueTask(t, s)
			if (!enabled || name == "wrong agent" || name == "trail limit") && strings.Contains(claim["instructions"].(string), "proposeSpecialist") {
				t.Fatal("hiring offered outside scope")
			}
			msg := hireExample
			switch name {
			case "disabled in flight":
				if err := s.GuildHiring(admin, false, 1); err != nil {
					t.Fatal(err)
				}
				if err := s.GuildHiring(admin, true, 2); err != nil {
					t.Fatal(err)
				}
			case "enabled in flight":
				if err := s.GuildHiring(admin, true, 0); err != nil {
					t.Fatal(err)
				}
			case "extra fields":
				msg = strings.Replace(msg, `"role"`, `"kind":"person","role"`, 1)
			case "empty role":
				msg = strings.Replace(msg, "Accessibility auditor", " ", 1)
			case "invalid name":
				msg = strings.Replace(msg, "Nia", `Nia\nDawn`, 1)
			case "ambiguous name":
				msg = strings.Replace(msg, "Nia", "REVIEWER", 1)
			}
			before := detail(t, s, r.ID)
			submitHire(t, s, claim, msg)
			if pending, history := visibleDecisions(t, s, admin); len(pending)+len(history) != 0 || detail(t, s, r.ID).Version != before.Version {
				t.Fatal("invalid proposal caused a decision or assignment")
			}
			if n, e := s.NextNotice(); e != nil || n != nil {
				t.Fatalf("unexpected notice %v %v", n, e)
			}
		})
	}
}

func TestGuildHiringPrefersAvailableSkills(t *testing.T) {
	s, r := hiringFixture(t, true)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		a, e := get[Resource](tx, "resource", "reviewer")
		if e != nil {
			return e
		}
		a.Skills = []string{"Accessibility   AUDITOR"}
		return tx.put("resource", a)
	}); err != nil {
		t.Fatal(err)
	}
	submitQueueResult(t, s, "handoff", "dawn")
	claim := claimQueueTask(t, s)
	if !strings.Contains(claim["prompt"].(string), "Accessibility   AUDITOR") {
		t.Fatal("Dawn could not see available skills")
	}
	submitHire(t, s, claim, hireExample)
	if cards, history := visibleDecisions(t, s, admin); len(cards)+len(history) != 0 || detail(t, s, r.ID).Assignees[0] != "reviewer" {
		t.Fatal("did not hand off to the existing specialist")
	}
	if got := claimQueueTask(t, s); got["id"] != queueJob(t, s, "reviewer").ID {
		t.Fatal("handoff did not start")
	}
}

func TestGuildHiringInvalidated(t *testing.T) {
	for _, change := range []string{"disabled", "task edit", "new specialist"} {
		t.Run(change, func(t *testing.T) {
			s, r := hiringFixture(t, true)
			x := pendingHire(t, s)
			switch change {
			case "disabled":
				if err := s.GuildHiring(admin, false, 1); err != nil {
					t.Fatal(err)
				}
				if err := s.GuildHiring(admin, true, 2); err != nil {
					t.Fatal(err)
				}
			case "task edit":
				edited := detail(t, s, r.ID).Record
				edited.Title = "Changed"
				call(t, s, "records.save", edited)
			case "new specialist":
				if err := s.Store.Write(admin, func(tx *Tx) error { return newTeammate(tx, "other", "Ada", "Accessibility auditor") }); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.GuildHire(admin, x); StatusOf(err) != 409 {
				t.Fatalf("accepted stale request: %v", err)
			}
			if cards, history := visibleDecisions(t, s, admin); len(cards)+len(history) != 0 || detail(t, s, r.ID).Assignees[0] != "dawn" {
				t.Fatal("expected an invalidated card and unchanged assignment")
			}
			if n, e := s.NextNotice(); e != nil || n != nil {
				t.Fatalf("stale notice %v %v", n, e)
			}
		})
	}
}

func TestGuildHiringUniqueApproval(t *testing.T) {
	s, r := hiringFixture(t, true)
	x := pendingHire(t, s)
	if _, e := s.GuildAction(admin, "job", GuildAction{ID: x.ID, Action: "retry"}); StatusOf(e) != 409 {
		t.Fatal("retried a pending decision")
	}
	token := admin
	token.TokenID = "token"
	if _, e := s.GuildHire(token, x); StatusOf(e) != 403 {
		t.Fatal("token accepted")
	}
	for _, bad := range []GuildHireAction{{ID: x.ID, Action: "approve", RecordVersion: x.RecordVersion, Version: x.Version + 1}, {ID: x.ID, Action: "approve", RecordVersion: x.RecordVersion + 1, Version: x.Version}} {
		if _, e := s.GuildHire(admin, bad); StatusOf(e) != 409 {
			t.Fatal("accepted mismatched version")
		}
	}
	var wg sync.WaitGroup
	ids := make(chan string, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			j, err := s.GuildHire(admin, x)
			if err != nil {
				t.Error(err)
				return
			}
			ids <- j.HandoffID
		}()
	}
	wg.Wait()
	close(ids)
	assigned := detail(t, s, r.ID).Assignees[0]
	for id := range ids {
		if id != assigned || id == "" {
			t.Fatal("multiple specialists hired")
		}
	}
	if assigned == "dawn" || detail(t, s, r.ID).Version != x.RecordVersion+1 {
		t.Fatal("expected one task edit")
	}
	x.Action = "decline"
	if _, e := s.GuildHire(admin, x); StatusOf(e) != 409 {
		t.Fatal("changed a saved answer")
	}
	claim := claimQueueTask(t, s)
	if claim["id"] != queueJob(t, s, assigned).ID || !strings.Contains(claim["prompt"].(string), "audit keyboard accessibility") {
		t.Fatal("missing specialist brief")
	}
	if e := s.Store.Read(func(tx *Tx) error {
		for _, c := range all[Comment](tx, "comment") {
			if strings.Contains(c.Body, "audit keyboard accessibility") {
				t.Fatal("shared the private proposal")
			}
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}

func TestGuildHiringWaitsForBackground(t *testing.T) {
	s, _ := hiringFixture(t, true)
	x := pendingHire(t, s)
	if e := s.Store.Write(admin, func(tx *Tx) error {
		a := tx.personal(admin.ID)
		a.Config.Background = false
		return tx.put(guildPrivate, a)
	}); e != nil {
		t.Fatal(e)
	}
	j, e := s.GuildHire(admin, x)
	if e != nil {
		t.Fatal(e)
	}
	if !queueJob(t, s, j.HandoffID).waitingForConnection() {
		t.Fatal("hire granted background execution")
	}
	if next, e := s.GuildClaim(admin.ID, "worker", "byos"); next != nil || e != nil {
		t.Fatalf("unexpected claim %v", e)
	}
	if _, err := s.GuildAction(admin, "config", GuildAction{Background: true}); err != nil {
		t.Fatal(err)
	}
	if got := claimQueueTask(t, s); got["id"] != queueJob(t, s, j.HandoffID).ID {
		t.Fatal("expected the approved specialist after enabling background work")
	}
}

func TestGuildHiringOnePendingRequestPerRole(t *testing.T) {
	s, r := hiringFixture(t, true)
	x := pendingHire(t, s)
	call(t, s, "records.save", Record{BaseID: r.BaseID, Title: "Check another document", Kind: "task", Status: "backlog", Priority: "normal", Assignees: []string{"dawn"}})
	submitHire(t, s, claimQueueTask(t, s), strings.Replace(hireExample, "Nia", "Pia", 1))
	cards, _ := visibleDecisions(t, s, admin)
	if len(cards) != 1 || cards[0].ID != x.ID {
		t.Fatal("duplicate hiring requests")
	}
	x.Action = "decline"
	if _, err := s.GuildHire(admin, x); err != nil {
		t.Fatal(err)
	}
	x.Action = "approve"
	if _, err := s.GuildHire(admin, x); StatusOf(err) != 409 {
		t.Fatal("overrode a decline")
	}
	if n, e := s.NextNotice(); e != nil || n != nil {
		t.Fatalf("notice after decline %v %v", n, e)
	}
}

func TestGuildHiringPausedProject(t *testing.T) {
	s, r := hiringFixture(t, true)
	x := pendingHire(t, s)
	setGuildPause(t, s, r.BaseID, true)
	if _, err := s.GuildHire(admin, x); err == nil {
		t.Fatal("accepted a hire on a paused project")
	}
	if cards, _ := visibleDecisions(t, s, admin); len(cards) != 0 {
		t.Fatal("showed a proposal for a paused project")
	}
	setGuildPause(t, s, r.BaseID, false)
	if _, err := s.GuildHire(admin, x); err != nil {
		t.Fatal(err)
	}
}
