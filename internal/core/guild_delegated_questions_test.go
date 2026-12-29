package core

import (
	"strings"
	"testing"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
)

const verificationReason = "Tried: I checked the project report but found no matching run.\nOnly you: I expected the owner to check the build.\nQuestion: "

func TestDelegationInvestigatesEarlierRoutineQuestion(t *testing.T) {
	for _, style := range []string{"structured", "legacy", "coordinated", "finished work"} {
		t.Run(style, func(t *testing.T) {
			s, r := hiringFixture(t, false)
			if style == "coordinated" {
				blockForEvidence(t, s)
			}
			turn := claimAutonomous(t, s)
			id := turn["id"].(string)
			question := "Could you review the integrated APP-008/APP-009 checkout or matching CI receipt?"
			msg := verificationReason + question
			switch style {
			case "legacy":
				question, msg = "Can you check CI?", "Can you check CI?"
				if err := s.Store.Write(admin, func(tx *Tx) error {
					j, e := get[GuildJob](tx, guildRun, id)
					if e != nil {
						return e
					}
					j.RequireReason = false
					return tx.put(guildRun, j)
				}); err != nil {
					t.Fatal(err)
				}
			case "finished work":
				question = "Do you approve the prior work?"
				msg = verificationReason + question
			}
			completeAutonomous(t, s, turn, "block", msg)
			cards, history := visibleDecisions(t, s, admin)
			if len(cards) != 1 || len(history) != 0 || claimAutonomous(t, s) != nil {
				t.Fatal("manual mode lost a decision")
			}
			old := cards[0]
			setHiringDelegation(t, s, true, 0)
			if cards, history := visibleDecisions(t, s, admin); len(cards)+len(history) != 0 {
				t.Fatal("delegation asked the member for routine work or fabricated an answer")
			}
			if n, err := s.NextNotice(); err != nil || n != nil {
				t.Fatal("routine question sent to the member", err)
			}
			if _, err := s.GuildAnswerDecision(admin, GuildDecisionAnswer{ID: id, Version: old.Version, RecordVersion: old.RecordVersion, Answer: "Approved"}); StatusOf(err) != 409 {
				t.Fatal("stale tab submitted a member answer")
			}
			dawn := claimAutonomous(t, s)
			if dawn == nil || dawn["id"] == id || dawn["threadId"] != "" || !strings.Contains(dawn["prompt"].(string), question) || !strings.Contains(dawn["prompt"].(string), "No member answered") {
				t.Fatal("missing fresh investigation or source context")
			}
			baseline := readAutonomous(t, s, id)
			pass := readAutonomous(t, s, dawn["id"].(string))
			if baseline.State != "blocked" || baseline.Decision != nil || baseline.Text != msg || pass.AutonomyRole != "dawn" || pass.AutonomyFrom != id || pass.PriorTurns != baseline.PriorTurns+baseline.Turns || !pass.RequireReview || detail(t, s, r.ID).Version != r.Version {
				t.Fatal("old result, assignment, or remaining budget changed")
			}
			completeAutonomous(t, s, dawn, "complete", "Found and checked the CI run for the submitted build.")
			qa := claimAutonomous(t, s)
			if qa["reviewOnly"] != true || detail(t, s, r.ID).Status == "done" {
				t.Fatal("old approval question was treated as approval")
			}
			completeAutonomous(t, s, qa, "complete", "Independently confirmed the checkout and receipt.")
			if detail(t, s, r.ID).Status != "done" || claimAutonomous(t, s) != nil {
				t.Fatal("no verified completion or duplicate investigation")
			}
		})
	}
}

func TestDelegationRecommendationCannotBypassInvestigation(t *testing.T) {
	s, _ := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	completeAutonomous(t, s, claimAutonomous(t, s), "block", "Need the CI results.")
	dawn := claimAutonomous(t, s)
	msg := verificationReason + "Can you check CI?\nRecommendation: Check the CI receipt."
	completeAutonomous(t, s, dawn, "block", msg)
	if cards, _ := visibleDecisions(t, s, admin); len(cards) != 0 {
		t.Fatal("Dawn immediately escalated routine verification")
	}
	next := claimAutonomous(t, s)
	if next == nil || next["id"] != dawn["id"] || !strings.Contains(next["prompt"].(string), "Can you check CI?") {
		t.Fatal("Dawn did not privately reconsider the routine request")
	}
	completeAutonomous(t, s, next, "block", "Tried: Login is required.\nOnly you: Your workspace account must be connected.\nQuestion: Can you connect the account?\nRecommendation: Reconnect the workspace.")
	if cards, _ := visibleDecisions(t, s, admin); len(cards) != 1 || claimAutonomous(t, s) != nil {
		t.Fatal("Dawn repeated an attempt or lost a genuine blocker")
	}
}

func TestDelegationKeepsMemberQuestions(t *testing.T) {
	for _, msg := range []string{
		datesReason + "Which day?",
		verificationReason + "Can you approve this deployment?",
		verificationReason + "Can you check CI and authorize a purchase?",
		verificationReason + "Can you check CI? Should I publish?",
		verificationReason + "Can you check CI?\nA. Wait\nB. Check now",
		"Tried: The build server refused my login.\nOnly you: You hold the credentials.\nQuestion: Can you check CI?",
	} {
		t.Run(msg, func(t *testing.T) {
			s, _ := hiringFixture(t, false)
			completeAutonomous(t, s, claimAutonomous(t, s), "block", msg)
			setHiringDelegation(t, s, true, 0)
			cards, _ := visibleDecisions(t, s, admin)
			if len(cards) != 1 || claimAutonomous(t, s) != nil {
				t.Fatal("real or ambiguous member decision was displaced")
			}
			if n, err := s.NextNotice(); err != nil || n == nil {
				t.Fatal("member decision lost its notification", err)
			}
		})
	}
}

func TestDelegationInvestigationAvailability(t *testing.T) {
	for _, reason := range []string{"no runner", "disabled", "missing Dawn", "budget", "uncertain", "prior reply", "changed", "superseded", "paused", "revoked"} {
		t.Run(reason, func(t *testing.T) {
			var s *Service
			var r *Record
			if reason == "missing Dawn" {
				s, r = queueFixture(t, true)
				if err := s.Store.Write(admin, func(tx *Tx) error { return tx.put(guildDraft, &GuildDraft{Meta: Meta{ID: "first"}, Done: true}) }); err != nil {
					t.Fatal(err)
				}
			} else {
				s, r = hiringFixture(t, false)
			}
			turn := claimAutonomous(t, s)
			completeAutonomous(t, s, turn, "block", verificationReason+"Can you check CI?")
			j := readAutonomous(t, s, turn["id"].(string))
			if err := s.Store.Write(admin, func(tx *Tx) error {
				switch reason {
				case "no runner", "disabled":
					a := tx.personal(admin.ID)
					if reason == "disabled" {
						a.Config.Autonomy = false
					} else {
						a.Seen = 0
					}
					return tx.put(guildPrivate, a)
				case "budget":
					j.PriorTurns = 6
				case "uncertain":
					j.Recovery = codex.ReceiptUnknown
				case "prior reply":
					j.LiveReplies = []guildDecisionReply{{ID: "earlier", GuildDecisionPrompt: GuildDecisionPrompt{Question: "Which day?"}, Answer: "Tuesday"}}
				case "superseded":
					newer := assignmentJob(admin.ID, r, j.AgentID)
					newer.State = "cancelled"
					return tx.put(guildRun, newer)
				}
				return tx.put(guildRun, j)
			}); err != nil {
				t.Fatal(err)
			}
			if reason == "changed" {
				r.Title = "Revised"
				call(t, s, "records.save", r)
			}
			if reason == "paused" {
				setGuildPause(t, s, r.BaseID, true)
			}
			setHiringDelegation(t, s, true, 0)
			if reason == "revoked" {
				setHiringDelegation(t, s, false, 1)
			}
			cards, _ := visibleDecisions(t, s, admin)
			switch reason {
			case "no runner", "disabled":
				if len(cards) != 1 {
					t.Fatal("question hidden without an autonomous worker")
				}
				if next := claimAutonomous(t, s); next == nil || readAutonomous(t, s, next["id"].(string)).AutonomyRole != "dawn" {
					t.Fatal("no recovery when runner returned")
				}
				return
			case "budget", "uncertain", "revoked", "missing Dawn":
				if len(cards) != 1 {
					t.Fatal("unowned question was hidden")
				}
			}
			if claimAutonomous(t, s) != nil {
				t.Fatal("ineligible investigation started")
			}
		})
	}
}

func TestHomeUsesEveryConnectedRunner(t *testing.T) {
	s, _ := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	for _, available := range []bool{true, false} {
		if err := s.Store.Write(admin, func(tx *Tx) error {
			a := tx.personal(admin.ID)
			a.Config.Autonomy = false
			a.Seen = time.Now().Unix()
			a.Runners = []personalRunner{
				{Seen: a.Seen, Connected: available, Autonomy: true},
				{Seen: a.Seen, Connected: true},
			}
			return tx.put(guildPrivate, a)
		}); err != nil {
			t.Fatal(err)
		}
		view, err := s.GuildView(admin)
		if err != nil || view["autonomousRunner"] != available {
			t.Fatal("home must reflect the same runner availability as delegated review", err)
		}
	}
}

func TestDawnExplainsEvidenceBeforeEscalating(t *testing.T) {
	s, _ := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	completeAutonomous(t, s, claimAutonomous(t, s), "block", "Need delivery history.")
	dawn := claimAutonomous(t, s)
	completeAutonomous(t, s, dawn, "block", "Next step: Enable read-only access to event metadata.\nRecommendation: Check `file.received`.")
	next := claimAutonomous(t, s)
	if next == nil || next["id"] != dawn["id"] || !strings.Contains(next["instructions"].(string), "plain English") {
		t.Fatal("sent unexplained diagnostics to the member")
	}
	msg := "Next step: Tell us who can confirm delivery.\nContext: We cannot tell if the file arrived.\nTried: I found the request but could not see its delivery history.\nOnly you: The history is private to your team.\nRecommendation: Ask the recipient first to avoid sending it twice.\nSuggested reply: Please wait for confirmation."
	completeAutonomous(t, s, next, "block", msg)
	row := readAttention(t, s, admin, 1)[0]
	if needsExplanation(msg) || row.SuggestedReply != "Please wait for confirmation." || row.Recommendation == "" || claimAutonomous(t, s) != nil {
		t.Fatal("lost context or started an extra attempt", row)
	}
}
