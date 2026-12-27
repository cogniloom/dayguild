package core

import (
	"github.com/cogniloom/dayguild/internal/codex"
	"strings"
	"testing"
)

func claimAutonomous(t *testing.T, s *Service) map[string]any {
	t.Helper()
	v, err := s.GuildClaimWithOptions(admin.ID, "worker", "byos", GuildClaimOptions{Parallelism: 2, Autonomy: true})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func completeAutonomous(t *testing.T, s *Service, job map[string]any, outcome, message string) {
	t.Helper()
	if job == nil {
		t.Fatal("missing claim")
	}
	if err := s.GuildEvent(admin.ID, "worker", codex.Event{Type: "result", ID: job["id"].(string), Lease: job["lease"].(string), Outcome: outcome, Text: message}); err != nil {
		t.Fatal(err)
	}
}

func readAutonomous(t *testing.T, s *Service, id string) *GuildJob {
	t.Helper()
	var job *GuildJob
	err := s.Store.Read(func(tx *Tx) error {
		var err error
		job, err = get[GuildJob](tx, guildRun, id)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func TestGuildAutonomyRemediationAndQA(t *testing.T) {
	s, _ := hiringFixture(t, false)
	if _, err := s.GuildAction(admin, "profile", GuildAction{ResourceID: "writer", Instructions: "Only the original author."}); err != nil {
		t.Fatal(err)
	}
	author := claimAutonomous(t, s)
	completeAutonomous(t, s, author, "complete", "Draft submitted")
	source := readAutonomous(t, s, author["id"].(string))
	if source.State != "submitted" || source.Text != "Draft submitted" {
		t.Fatal("author closed before QA")
	}
	idleEvidenceWorker(t, s) // Legacy claims cannot pull locally enabled QA.
	review := claimAutonomous(t, s)
	if review["reviewOnly"] != true || review["threadId"] != "" || !strings.Contains(review["prompt"].(string), "Draft submitted") ||
		strings.Contains(review["instructions"].(string), "Only the original author.") || !strings.Contains(review["instructions"].(string), "Independently verify") {
		t.Fatal("review lacked independent context", review)
	}
	completeAutonomous(t, s, review, "block", "Missing Thursday")
	dawn := claimAutonomous(t, s)
	if dawn["reviewOnly"] != nil || !strings.Contains(dawn["prompt"].(string), "Draft submitted") || !strings.Contains(dawn["prompt"].(string), "Missing Thursday") ||
		!strings.Contains(dawn["instructions"].(string), "You are Dawn coordinating") {
		t.Fatal("Dawn missing submission or evidence", dawn)
	}
	completeAutonomous(t, s, dawn, "complete", "Added Thursday")
	recheck := claimAutonomous(t, s)
	if recheck["reviewOnly"] != true || !strings.Contains(recheck["prompt"].(string), "Added Thursday") {
		t.Fatal("fix bypassed QA")
	}
	completeAutonomous(t, s, recheck, "complete", "Verified the full week")
	checked := readAutonomous(t, s, recheck["id"].(string))
	if checked.State != "done" || checked.PriorTurns != 3 || !strings.Contains(checked.Text, "Added Thursday") || !strings.Contains(checked.Text, "Verified the full week") {
		t.Fatal("missing independent receipt", checked)
	}
	if claimAutonomous(t, s) != nil {
		t.Fatal("replayed completed task")
	}
}

func TestGuildAutonomyExistingReviewKeepsApproval(t *testing.T) {
	s, _ := hiringFixture(t, false) // Automatic closure is on now, but this submission already required a review.
	submitQueueResult(t, s, "complete", "")
	previous := queueJob(t, s, "writer")
	review := claimAutonomous(t, s)
	if review["reviewOnly"] != true {
		t.Fatal("missed backlog review")
	}
	if _, err := s.GuildAction(admin, "job", GuildAction{ID: previous.ID, Action: "approve"}); StatusOf(err) != 409 {
		t.Fatal("stale approval allowed", err)
	}
	completeAutonomous(t, s, review, "complete", "Checked all dates")
	j := readAutonomous(t, s, review["id"].(string))
	if j.State != "review" || !strings.Contains(j.Text, queueResult) {
		t.Fatal("lost approval", j)
	}
	if claimAutonomous(t, s) != nil {
		t.Fatal("reviewed twice")
	}
	if _, err := s.GuildAction(admin, "job", GuildAction{ID: j.ID, Action: "approve"}); err != nil {
		t.Fatal(err)
	}
	if readAutonomous(t, s, j.ID).State != "done" {
		t.Fatal("member approval failed")
	}
}

func TestGuildAutonomyNoRepeat(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		s, _ := hiringFixture(t, false)
		id := blockForEvidence(t, s)
		if legacy {
			if err := s.Store.Write(admin, func(tx *Tx) error {
				j, _ := get[GuildJob](tx, guildRun, id)
				j.AwaitEvidence, j.RequireReason = false, false
				return tx.put(guildRun, j)
			}); err != nil {
				t.Fatal(err)
			}
		}
		idleEvidenceWorker(t, s)
		dawn := claimAutonomous(t, s)
		if dawn == nil || !strings.Contains(dawn["prompt"].(string), "schedule is missing") {
			t.Fatal("missed eligible work")
		}
		if claimAutonomous(t, s) != nil {
			t.Fatal("duplicate lease")
		}
		completeAutonomous(t, s, dawn, "block", "No usable device")
		for range 3 {
			if claimAutonomous(t, s) != nil {
				t.Fatal("retried identical blocker")
			}
		}
		if readAutonomous(t, s, id).State != "blocked" {
			t.Fatal("lost prior result")
		}
	}
}

func TestGuildAutonomyBoundaries(t *testing.T) {
	for _, reason := range []string{"paused", "decision", "hire", "uncertain", "cancelled", "failed", "changed", "question", "memory", "token", "limit", "anotherOwner", "unconfirmed", "off", "oldScope", "decisionRecord", "multiple"} {
		t.Run(reason, func(t *testing.T) {
			s, r := hiringFixture(t, false)
			if reason == "decisionRecord" {
				r.Kind = "decision"
				r = call(t, s, "records.save", r).(*Record)
			}
			id := blockForEvidence(t, s)
			switch reason {
			case "paused":
				setGuildPause(t, s, r.BaseID, true)
			case "changed":
				r.Title = "Revised"
				call(t, s, "records.save", r)
			}
			if err := s.Store.Write(admin, func(tx *Tx) error {
				j, _ := get[GuildJob](tx, guildRun, id)
				switch reason {
				case "decision":
					j.Text = datesReason + "Which day?"
				case "uncertain", "cancelled", "failed":
					j.State = reason
				case "hire":
					j.Hire = &GuildHireProposal{Role: "Writer"}
				case "question":
					j.Question = &codex.Question{}
				case "token":
					j.TokenID = "different"
				case "limit":
					j.PriorTurns = 7
				case "anotherOwner":
					j.Owner = "someone"
				case "unconfirmed":
					j.LiveReplies = []guildDecisionReply{{Unconfirmed: true}}
				case "oldScope":
					j.TokenScope = "scope"
				case "multiple":
					row, _ := get[Record](tx, "record", r.ID)
					row.Assignees = append(row.Assignees, "reviewer")
					if err := tx.put("record", row); err != nil {
						return err
					}
					j.SourceVersion = row.Version
				case "memory", "off":
					a := tx.personal(admin.ID)
					if reason == "memory" {
						a.MemoryGeneration = "new"
					} else {
						a.Config.Background = false
					}
					return tx.put(guildPrivate, a)
				}
				return tx.put(guildRun, j)
			}); err != nil {
				t.Fatal(err)
			}
			if job := claimAutonomous(t, s); job != nil {
				if reason == "multiple" && !strings.Contains(job["instructions"].(string), "You are Dawn coordinating") {
					return
				}
				t.Fatal("unauthorized follow-up", job)
			}
		})
	}
}

func TestGuildAutonomyDawnRequiresHiringConsent(t *testing.T) {
	s, _ := hiringFixture(t, true)
	blockForEvidence(t, s)
	dawn := claimAutonomous(t, s)
	if !strings.Contains(dawn["instructions"].(string), "proposeSpecialist") {
		t.Fatal("Dawn missing proposal setting")
	}
	completeAutonomous(t, s, dawn, "block", hireExample)
	cards, _ := visibleDecisions(t, s, admin)
	if len(cards) != 1 || cards[0].AgentName != "Dawn" || cards[0].Hire == nil || claimAutonomous(t, s) != nil {
		t.Fatal("hire did not wait for explicit approval")
	}
	card := cards[0]
	if _, err := s.GuildHire(admin, GuildHireAction{ID: card.ID, Version: card.Version, RecordVersion: card.RecordVersion, Action: "approve"}); err != nil {
		t.Fatal(err)
	}
	next := claimAutonomous(t, s)
	if next == nil || !strings.Contains(next["prompt"].(string), "Nia") {
		t.Fatal("missing approved hire")
	}
}

func TestGuildAutonomyPrivateReplyStaysWithReviewer(t *testing.T) {
	s, r := hiringFixture(t, false)
	author := claimAutonomous(t, s)
	completeAutonomous(t, s, author, "complete", "Draft ready")
	review := claimAutonomous(t, s)
	completeAutonomous(t, s, review, "block", datesReason+"Which day?")
	cards, _ := visibleDecisions(t, s, admin)
	if len(cards) != 1 || cards[0].AgentName != "Independent QA" || claimAutonomous(t, s) != nil {
		t.Fatal("pending question should stop work")
	}
	card := cards[0]
	_, err := s.GuildAnswerDecision(admin, GuildDecisionAnswer{ID: card.ID, Version: card.Version, RecordVersion: card.RecordVersion, Answer: "Tuesday"})
	if err != nil {
		t.Fatal(err)
	}
	next := claimAutonomous(t, s)
	if next["reviewOnly"] != true || !strings.Contains(next["prompt"].(string), "Tuesday") {
		t.Fatal("reviewer answer lost or sent to the author")
	}
	// A changed blocker can still be resolved within the original role.
	completeAutonomous(t, s, next, "block", "Missing invitation")
	call(t, s, "comments.create", evidenceCommentInput(r, "Invitation attached for verification."))
	next = claimAutonomous(t, s)
	if next["reviewOnly"] != true || !strings.Contains(next["prompt"].(string), "Tuesday") ||
		!strings.Contains(next["prompt"].(string), "Invitation attached") {
		t.Fatal("evidence lost role, evidence or prior response")
	}
}
