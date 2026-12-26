package core

import (
	"strings"
	"sync"
	"testing"
)

const datesReason = "Tried: The calendar lists two openings.\nOnly you: Your availability is private.\nQuestion: "

func blockedDecisionFixture(t *testing.T) (*Service, *Record, GuildDecisionAnswer) {
	t.Helper()
	s, r := queueFixture(t, true)
	claim := claimQueueTask(t, s)
	err := s.Store.Write(admin, func(tx *Tx) error {
		if err := tx.put(guildDraft, &GuildDraft{Meta: Meta{ID: "first"}, Done: true}); err != nil {
			return err
		}
		j, e := get[GuildJob](tx, guildRun, claim["id"].(string))
		if e != nil {
			return e
		}
		return j.apply(tx, admin, "block", "", datesReason+"Which day?\nA) Monday\nB) Tuesday", false)
	})
	if err != nil {
		t.Fatal(err)
	}
	j := queueJob(t, s, "writer")
	return s, r, GuildDecisionAnswer{ID: j.ID, Version: j.Version, RecordVersion: r.Version, Answer: "Tuesday"}
}

func visibleDecisions(t *testing.T, s *Service, p Principal) ([]GuildDecision, []GuildDecision) {
	t.Helper()
	view, err := s.GuildView(p)
	if err != nil {
		t.Fatal(err)
	}
	return view["decisions"].([]GuildDecision), view["answeredDecisions"].([]GuildDecision)
}

func TestGuildDecisionConcurrencyAndRepeatedBlock(t *testing.T) {
	s, r, x := blockedDecisionFixture(t)
	var wg sync.WaitGroup
	ids := make(chan string, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			next, e := s.GuildAnswerDecision(admin, x)
			if e != nil {
				t.Errorf("duplicate submission: %v", e)
				return
			}
			ids <- next.ID
		}()
	}
	wg.Wait()
	close(ids)
	claim := claimQueueTask(t, s)
	for id := range ids {
		if claim["id"] != id {
			t.Fatal("created duplicate run")
		}
	}
	if e := s.Store.Write(admin, func(tx *Tx) error {
		j, e := get[GuildJob](tx, guildRun, claim["id"].(string))
		if e != nil {
			return e
		}
		if j.AgentID != "writer" || j.RecordID != r.ID || j.ThreadID != "" || j.Turns != 1 {
			t.Fatal("wrong follow-up assignment")
		}
		return j.apply(tx, admin, "block", "", datesReason+"What time?\nA) Noon\nB) Evening", false)
	}); e != nil {
		t.Fatal(e)
	}
	pending, answered := visibleDecisions(t, s, admin)
	view, err := s.GuildView(admin)
	if err != nil {
		t.Fatal(err)
	}
	followups := view["decisionFollowups"].([]GuildDecision)
	if len(pending) != 0 || len(followups) != 1 || !followups[0].Followup || len(answered) != 1 || followups[0].Question != "What time?" || answered[0].Answer != "Tuesday" {
		t.Fatal("lost prior reply or repeated stale question")
	}
	next := followups[0]
	if _, e := s.GuildAnswerDecision(admin, GuildDecisionAnswer{ID: next.ID, Version: next.Version, RecordVersion: next.RecordVersion, Answer: "Noon"}); e != nil {
		t.Fatal(e)
	}
	prompt := claimQueueTask(t, s)["prompt"].(string)
	if strings.Count(prompt, "Noon") != 1 || strings.Count(prompt, "Tuesday") != 1 {
		t.Fatal("lost or duplicated an earlier answer")
	}
	if now := detail(t, s, r.ID); now.Version != r.Version || now.Description != r.Description || len(now.Assignees) != 1 || now.Assignees[0] != "writer" {
		t.Fatal("changed the shared task")
	}
}

func TestGuildDecisionGuards(t *testing.T) {
	for _, test := range []string{"edited", "superseded", "read-only", "expired-proof", "newer-live"} {
		t.Run(test, func(t *testing.T) {
			s, r, x := blockedDecisionFixture(t)
			p := admin
			switch test {
			case "edited":
				r.Title = "Changed"
				call(t, s, "records.save", r)
			case "read-only":
				p.TokenScope = "read"
			default:
				if e := s.Store.Write(admin, func(tx *Tx) error {
					if test == "expired-proof" {
						j, e := get[GuildJob](tx, guildRun, x.ID)
						if e != nil {
							return e
						}
						j.TokenID = "expired"
						if e = tx.put(guildRun, j); e != nil {
							return e
						}
						x.Version = j.Version
						return nil
					}
					j := assignmentJob(admin.ID, r, "writer")
					if test == "superseded" {
						j.State = "done"
					}
					return tx.put(guildRun, j)
				}); e != nil {
					t.Fatal(e)
				}
			}
			if cards, _ := visibleDecisions(t, s, p); len(cards) != 0 {
				t.Fatal("stale or unauthorized card offered")
			}
			if _, err := s.GuildAnswerDecision(p, x); err == nil {
				t.Fatal("stale or unauthorized reply accepted")
			}
		})
	}
}

func TestGuildDecisionOutsideRecentWindow(t *testing.T) {
	s, r, x := blockedDecisionFixture(t)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		for range 110 {
			j := assignmentJob(admin.ID, r, "reviewer")
			j.State = "done"
			if e := tx.put(guildRun, j); e != nil {
				return e
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	cards, _ := visibleDecisions(t, s, admin)
	if len(cards) != 1 || cards[0].ID != x.ID {
		t.Fatal("busy queue hid an unanswered question")
	}
	if _, err := s.GuildAnswerDecision(admin, x); err != nil {
		t.Fatal(err)
	}
	r.Title = "Different scope"
	call(t, s, "records.save", r)
	if claim, err := s.GuildClaim(admin.ID, "worker", "byos"); err != nil || claim != nil {
		t.Fatal("used a stale decision after an edit")
	}
}

func TestGuildChatDecisionContext(t *testing.T) {
	s, _ := queueFixture(t, true)
	if err := s.Store.Read(func(tx *Tx) error {
		j := newGuildJob(admin.ID, "chat")
		j.Input = "Please plan my event"
		j.Text = "An outdoor concert"
		prompt, instructions, _ := tx.guildPrompt(admin, tx.personal(admin.ID), j, nil)
		if !strings.Contains(prompt, j.Input) || strings.Count(prompt, j.Text) != 1 || strings.Contains(instructions, j.Text) {
			t.Fatal("lost or misplaced custom reply")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestGuildDecisionNoRepeatOrPhantomAlert(t *testing.T) {
	for _, q := range []string{"WHICH  day?\nA) Monday\nB) Tuesday", "Still waiting on the dependency.", "No access to the shared folder."} {
		s, _, x := blockedDecisionFixture(t)
		if _, err := s.GuildAnswerDecision(admin, x); err != nil {
			t.Fatal(err)
		}
		job := claimQueueTask(t, s)
		var stale GuildDecisionAnswer
		if err := s.Store.Write(admin, func(tx *Tx) error {
			j, e := get[GuildJob](tx, guildRun, job["id"].(string))
			if e != nil {
				return e
			}
			if e = j.apply(tx, admin, "block", "", q, false); e != nil {
				return e
			}
			stale = GuildDecisionAnswer{ID: j.ID, Version: j.Version, RecordVersion: j.SourceVersion, Answer: "Monday"}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		view, err := s.GuildView(admin)
		if err != nil {
			t.Fatal(err)
		}
		if len(view["decisions"].([]GuildDecision)) != 0 || len(view["decisionFollowups"].([]GuildDecision)) != 0 || len(view["answeredDecisions"].([]GuildDecision)) != 1 {
			t.Fatal("unnecessary repeat", q)
		}
		for _, n := range view["notifications"].([]GuildNotice) {
			if n.Title == "Decision needed" {
				t.Fatal("old notice still active")
			}
		}
		if _, err := s.GuildAnswerDecision(admin, stale); err == nil {
			t.Fatal("old client launched a repeat")
		}
		if next, err := s.GuildClaim(admin.ID, "worker", "byos"); err != nil || next != nil {
			t.Fatal("automatic retry after decision", err)
		}
	}
}

func TestGuildDecisionFollowupAcrossHandoff(t *testing.T) {
	s, _, x := blockedDecisionFixture(t)
	if _, err := s.GuildAnswerDecision(admin, x); err != nil {
		t.Fatal(err)
	}
	submitQueueResult(t, s, "handoff", "@1")
	job := claimQueueTask(t, s)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		j, e := get[GuildJob](tx, guildRun, job["id"].(string))
		if e != nil {
			return e
		}
		return j.apply(tx, admin, "block", "", datesReason+"Which time?\nA. Morning\nB. Afternoon", false)
	}); err != nil {
		t.Fatal(err)
	}
	view, err := s.GuildView(admin)
	if err != nil {
		t.Fatal(err)
	}
	if len(view["decisions"].([]GuildDecision)) != 0 || len(view["decisionFollowups"].([]GuildDecision)) != 1 {
		t.Fatal("handoff restarted the decision chain")
	}
}
