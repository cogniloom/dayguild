package core

import (
	"github.com/cogniloom/dayguild/internal/codex"
	"strings"
	"testing"
)

func blockForEvidence(t *testing.T, s *Service) string {
	t.Helper()
	c := claimQueueTask(t, s)
	id := c["id"].(string)
	if err := s.GuildEvent(admin.ID, "worker", codex.Event{ID: id, Lease: c["lease"].(string), Type: "result", Outcome: "block", Text: "The schedule is missing."}); err != nil {
		t.Fatal(err)
	}
	return id
}

func idleEvidenceWorker(t *testing.T, s *Service) {
	t.Helper()
	for range 2 {
		if j, e := s.GuildClaim(admin.ID, "worker", "byos"); j != nil || e != nil {
			t.Fatalf("unexpected work %v (%v)", j, e)
		}
	}
}

func TestGuildEvidenceCommentWake(t *testing.T) {
	s, r := queueFixture(t, true)
	orig := blockForEvidence(t, s)
	idleEvidenceWorker(t, s)
	woke := 0
	s.Store.OnGuildWork(func(owner string) {
		if owner == admin.ID {
			woke++
		}
	})
	for _, text := range []string{"Tuesday at noon", "Bring tickets."} {
		call(t, s, "comments.create", evidenceCommentInput(r, text))
	}
	if woke != 1 {
		t.Fatalf("got %d wakes", woke)
	}
	c := claimQueueTask(t, s)
	prompt := c["prompt"].(string)
	if c["id"] == orig || c["threadId"] != "" || !strings.Contains(prompt, "Tuesday at noon") || !strings.Contains(prompt, "Bring tickets.") || !strings.Contains(prompt, "The schedule is missing.") || !strings.Contains(c["instructions"].(string), "never grant consent") {
		t.Fatal("missing or stale evidence", prompt)
	}
	if err := s.Store.Read(func(tx *Tx) error {
		old, _ := get[GuildJob](tx, guildRun, orig)
		next, _ := get[GuildJob](tx, guildRun, c["id"].(string))
		if old.State != "blocked" || old.Text != "The schedule is missing." || old.Decision != nil || next.PriorTurns != 1 || next.EvidenceFrom != orig || next.AgentID != old.AgentID || next.Owner != old.Owner || next.SourceVersion != r.Version || next.TokenID != "" {
			t.Fatal("lost original or scope")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.GuildEvent(admin.ID, "worker", codex.Event{ID: c["id"].(string), Lease: c["lease"].(string), Type: "result", Outcome: "block", Text: "Venue unavailable."}); err != nil {
		t.Fatal(err)
	}
	idleEvidenceWorker(t, s)
	other := rec(t, s, &Base{Meta: Meta{ID: r.BaseID}}, "Unrelated", 1)
	call(t, s, "comments.create", evidenceCommentInput(other, "No further evidence."))
	idleEvidenceWorker(t, s)
}

func evidenceCommentInput(r *Record, body string) map[string]string {
	return map[string]string{"recordId": r.ID, "body": body}
}

func TestGuildEvidenceResolution(t *testing.T) {
	for _, tc := range []struct{ name, br string }{
		{"decision", "\n"}, {"decision-crlf", "\r\n"}, {"decision-cr", "\r"}, {"prerequisite", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, r := queueFixture(t, true)
			other := rec(t, s, &Base{Meta: Meta{ID: r.BaseID}}, "Venue", 1)
			if tc.br != "" {
				other.Kind = "decision"
				other = call(t, s, "records.save", other).(*Record)
				r.Description = "See " + other.Key
				r = call(t, s, "records.save", r).(*Record)
			} else {
				call(t, s, "dependencies.save", Dependency{From: other.ID, To: r.ID})
			}
			blockForEvidence(t, s)
			other.Title = "Venue check"
			other = call(t, s, "records.save", other).(*Record)
			idleEvidenceWorker(t, s)
			if tc.br != "" {
				other.Description = "Decision recorded" + tc.br + "Indoor only" + tc.br + "No booking."
			} else {
				other.Status = "done"
			}
			call(t, s, "records.save", other)
			if tc.br != "" {
				if err := s.Store.Read(func(tx *Tx) error {
					if !tx.isDecisionFollowup(&GuildJob{Kind: "task", RecordID: other.ID}) {
						t.Fatal("recorded answer lost its follow-up")
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			c := claimQueueTask(t, s)
			if !strings.Contains(c["prompt"].(string), "Venue check") {
				t.Fatal("missing prerequisite", c["prompt"])
			}
		})
	}
}

func TestGuildEvidenceBoundaries(t *testing.T) {
	for _, mode := range []string{"decision", "review", "uncertain", "cancelled", "failed", "liveAnswer", "oldVersion", "staleQueued", "off", "limit", "anotherOwner", "token", "memory", "newer", "pause", "internal", "noChange", "hire"} {
		t.Run(mode, func(t *testing.T) {
			s, r := queueFixture(t, true)
			id := blockForEvidence(t, s)
			if mode == "staleQueued" {
				call(t, s, "comments.create", evidenceCommentInput(r, "Tuesday."))
			}
			if mode == "oldVersion" || mode == "staleQueued" {
				r.Title = "Revised"
				r = call(t, s, "records.save", r).(*Record)
			}
			if mode == "pause" {
				setGuildPause(t, s, r.BaseID, true)
			}
			if err := s.Store.Write(admin, func(tx *Tx) error {
				j, e := get[GuildJob](tx, guildRun, id)
				if e != nil {
					return e
				}
				switch mode {
				case "decision":
					j.Text = datesReason + "Which day?"
				case "review", "uncertain", "cancelled", "failed":
					j.State = mode
				case "liveAnswer":
					j.LiveReplies = []guildDecisionReply{{Answer: "Yes"}}
				case "off", "memory":
					a := tx.personal(admin.ID)
					if mode == "off" {
						a.Config.Background = false
					} else {
						a.MemoryGeneration = "new"
					}
					return tx.put(guildPrivate, a)
				case "limit":
					j.PriorTurns = 7
				case "anotherOwner":
					j.Owner = "other"
				case "token":
					j.TokenID = "expired"
				case "newer":
					v := assignmentJob(admin.ID, r, j.AgentID)
					v.State = "cancelled"
					return tx.put(guildRun, v)
				case "internal":
					j.InternalRequest = "An earlier request"
				case "hire":
					j.Hire = &GuildHireProposal{Role: "Writer"}
				}
				return tx.put(guildRun, j)
			}); err != nil {
				t.Fatal(err)
			}
			if mode == "pause" {
				idleEvidenceWorker(t, s)
				return
			}
			note := "Tuesday."
			if mode == "noChange" {
				note = "Dayguild · done\nOld result"
			}
			call(t, s, "comments.create", evidenceCommentInput(r, note))
			idleEvidenceWorker(t, s)
		})
	}
}

func TestGuildEvidenceAfterHandoff(t *testing.T) {
	s, r, x := blockedDecisionFixture(t)
	if _, err := s.GuildAnswerDecision(admin, x); err != nil {
		t.Fatal(err)
	}
	c := claimQueueTask(t, s)
	err := s.GuildEvent(admin.ID, "worker", codex.Event{ID: c["id"].(string), Lease: c["lease"].(string), Type: "result", Outcome: "handoff", Handoff: "@1", Text: "Verify the booking schedule."})
	if err != nil {
		t.Fatal(err)
	}
	blockForEvidence(t, s)
	call(t, s, "comments.create", evidenceCommentInput(r, "Evidence from new venue"))
	next := claimQueueTask(t, s)
	prompt := next["prompt"].(string)
	if !strings.Contains(prompt, "Verify the booking schedule.") || !strings.Contains(prompt, "Evidence from new venue") || strings.Contains(prompt, "Tuesday") {
		t.Fatal("handoff context or decision privacy lost", prompt)
	}
	err = s.GuildEvent(admin.ID, "worker", codex.Event{ID: next["id"].(string), Lease: next["lease"].(string), Type: "result", Outcome: "block", Text: datesReason + "Which time?"})
	if err != nil {
		t.Fatal(err)
	}
	pending, answered := visibleDecisions(t, s, admin)
	if len(pending) > 0 || len(answered) != 1 || answered[0].Answer != "Tuesday" {
		t.Fatal("replayed or lost answer")
	}
}

func TestGuildEvidenceKeepsAnswerAndCounts(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		s, r, x := blockedDecisionFixture(t)
		if _, err := s.GuildAnswerDecision(admin, x); err != nil {
			t.Fatal(err)
		}
		id := blockForEvidence(t, s)
		if legacy {
			if err := s.Store.Write(admin, func(tx *Tx) error {
				j, e := get[GuildJob](tx, guildRun, id)
				if e != nil {
					return e
				}
				j.AwaitEvidence = false
				j.EvidenceDigest = ""
				return tx.put(guildRun, j)
			}); err != nil {
				t.Fatal(err)
			}
		}
		idleEvidenceWorker(t, s)
		call(t, s, "comments.create", evidenceCommentInput(r, "Venue confirmed."))
		next := claimQueueTask(t, s)
		if strings.Count(next["prompt"].(string), "Tuesday") != 1 {
			t.Fatal("missing or repeated prior answer", next["prompt"])
		}
		if err := s.GuildEvent(admin.ID, "worker", codex.Event{ID: next["id"].(string), Lease: next["lease"].(string), Type: "result", Outcome: "block", Text: "Catering pending."}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.GuildAction(admin, "job", GuildAction{Action: "retry", ID: id}); StatusOf(err) != 409 {
			t.Fatal("obsolete retry accepted", err)
		}
		view, err := s.GuildView(admin)
		if err != nil {
			t.Fatal(err)
		}
		counts := view["assignmentCounts"].(map[string]int)
		if len(counts) != 1 || counts["blocked"] != 1 || view["jobCounts"].(map[string]map[string]int)["task"]["blocked"] != 2 {
			t.Fatal("mixed history and live assignments", counts)
		}
		if strings.Count(string(mustJSON(view["jobs"])), `"superseded":true`) != 2 {
			t.Fatal("old jobs not flagged")
		}
		_, answers := visibleDecisions(t, s, admin)
		if len(answers) != 1 || answers[0].FollowupID != id || answers[0].Answer != "Tuesday" {
			t.Fatal("receipt changed")
		}
		setGuildPause(t, s, r.BaseID, true)
		view, err = s.GuildView(admin)
		if err != nil || len(view["assignmentCounts"].(map[string]int)) != 0 {
			t.Fatal("paused work counted")
		}
	}
}
