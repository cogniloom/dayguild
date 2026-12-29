package core

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
)

func TestDelegationRequiresConsentAndIndependentQA(t *testing.T) {
	s, r := hiringFixture(t, false)
	on := true
	config := GuildAction{Delegated: &on, Background: true}
	p := admin
	p.TokenScope = "admin"
	if _, err := s.GuildAction(p, "config", config); StatusOf(err) != 403 {
		t.Fatal("token changed consent", err)
	}
	if _, err := s.GuildAction(admin, "config", GuildAction{Delegated: &on}); err == nil {
		t.Fatal("consent without background")
	}
	if _, err := s.GuildAction(admin, "config", config); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GuildAction(admin, "config", config); StatusOf(err) != 409 {
		t.Fatal("stale config", err)
	}
	author, _, _ := agentClaim(t, s, "byos")
	completeAutonomous(t, s, author, "complete", "Implemented inline attachments")
	readAttention(t, s, admin, 0)
	qa, _, _ := agentClaim(t, s, "byos")
	if qa["reviewOnly"] != true || detail(t, s, r.ID).Status == "done" {
		t.Fatal("self-approved")
	}
	completeAutonomous(t, s, qa, "block", "Images vanish after a reload")
	readAttention(t, s, admin, 0)
	dawn, _, _ := agentClaim(t, s, "byos")
	if !strings.Contains(dawn["prompt"].(string), "Images vanish") {
		t.Fatal("QA lost remediation")
	}
	completeAutonomous(t, s, dawn, "complete", "Fixed image persistence")
	recheck, _, _ := agentClaim(t, s, "byos")
	completeAutonomous(t, s, recheck, "block", "Mobile upload still fails")
	again, _, _ := agentClaim(t, s, "byos")
	completeAutonomous(t, s, again, "complete", "Repaired phone uploads")
	final, _, _ := agentClaim(t, s, "byos")
	completeAutonomous(t, s, final, "complete", "Verified desktop and phone after reload")
	result := readAutonomous(t, s, final["id"].(string))
	if result.State != "done" || result.PriorTurns != 5 || !strings.Contains(result.Text, "delegated review") || claimAutonomous(t, s) != nil {
		t.Fatal("lost completion or history")
	}
	if n, err := s.NextNotice(); err != nil || n != nil {
		t.Fatal("prompted member for routine work", err)
	}
}

func TestDelegationBacklogAndRevocation(t *testing.T) {
	for _, kind := range []string{"old QA", "coordinated", "revoked", "legacy worker"} {
		t.Run(kind, func(t *testing.T) {
			s, r := hiringFixture(t, false)
			switch kind {
			case "old QA":
				submitQueueResult(t, s, "complete", "")
				completeAutonomous(t, s, claimAutonomous(t, s), "complete", "Reviewed existing work")
			case "coordinated":
				blockForEvidence(t, s)
				completeAutonomous(t, s, claimAutonomous(t, s), "block", "Review the integrated checkout or CI receipt.")
			}
			setHiringDelegation(t, s, true, 0)
			if kind == "legacy worker" {
				j := claimQueueTask(t, s)
				completeAutonomous(t, s, j, "complete", "Done")
				if readAutonomous(t, s, j["id"].(string)).State != "review" {
					t.Fatal("legacy self approval")
				}
			}
			if kind == "coordinated" || kind == "revoked" {
				j := claimAutonomous(t, s)
				if kind == "coordinated" && !strings.Contains(j["prompt"].(string), "CI receipt") {
					t.Fatal("missed existing blocker")
				}
				completeAutonomous(t, s, j, "complete", "Located build and verified CI")
			}
			qa := claimAutonomous(t, s)
			if qa["reviewOnly"] != true {
				t.Fatal("no independent review")
			}
			if kind == "revoked" {
				setHiringDelegation(t, s, false, 1)
				setHiringDelegation(t, s, true, 2)
			}
			completeAutonomous(t, s, qa, "complete", "Checked image digest")
			if (detail(t, s, r.ID).Status == "done") == (kind == "revoked") || claimAutonomous(t, s) != nil {
				t.Fatal("wrong consent generation or replay")
			}
		})
	}
}

func TestDelegationRecommendationsAndCIWait(t *testing.T) {
	s, r := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	author := claimAutonomous(t, s)
	completeAutonomous(t, s, author, "block", `{"pendingCheck":"CI run 4711, tests still queued"}`)
	if claimAutonomous(t, s) != nil {
		t.Fatal("hot polling CI")
	}
	readAttention(t, s, admin, 0)
	j := queueJob(t, s, "writer")
	if j.CheckAfter <= time.Now().Unix() || j.CheckCount != 1 {
		t.Fatal("no timed check")
	}
	j.CheckAfter = time.Now().Unix() - 1
	if err := s.Store.Write(admin, func(tx *Tx) error { return tx.put(guildRun, j) }); err != nil {
		t.Fatal(err)
	}
	again := claimAutonomous(t, s)
	if !strings.Contains(again["prompt"].(string), "4711") {
		t.Fatal("lost check id")
	}
	completeAutonomous(t, s, again, "block", datesReason+"Which day?")
	if cards, _ := visibleDecisions(t, s, admin); len(cards) != 0 {
		t.Fatal("skipped internal investigation")
	}
	dawn := claimAutonomous(t, s)
	completeAutonomous(t, s, dawn, "block", "Please review the CI receipt.")
	retry := claimAutonomous(t, s)
	if retry["id"] != dawn["id"] {
		t.Fatal("missing private reconsideration")
	}
	const rec = "Use Tuesday to leave time for testing."
	completeAutonomous(t, s, retry, "block", datesReason+"Which day?\nRecommendation: "+rec+"\nSuggested reply: Tuesday\nA) Monday\nB) Tuesday")
	cards, history := visibleDecisions(t, s, admin)
	if len(cards) != 1 || len(history) > 0 || cards[0].Recommendation != rec || cards[0].SuggestedReply != "Tuesday" || strings.Contains(cards[0].Context, rec) || len(cards[0].Choices) != 2 {
		t.Fatalf("bad proposal: %+v", cards)
	}
	if claimAutonomous(t, s) != nil || detail(t, s, r.ID).Version != r.Version {
		t.Fatal("recommendation accepted itself")
	}
	c := cards[0]
	if _, err := s.GuildAnswerDecision(admin, GuildDecisionAnswer{ID: c.ID, Version: c.Version, RecordVersion: c.RecordVersion, Answer: "Monday morning"}); err != nil {
		t.Fatal(err)
	}
	next := claimAutonomous(t, s)
	if !strings.Contains(next["prompt"].(string), "Monday morning") {
		t.Fatal("editor lost reply")
	}
	completeAutonomous(t, s, next, "block", "Next step: Connect a phone.\nRecommendation: Use the spare device.\nSuggested reply: Use the backup lab instead.\nTried: No phone attached.\nOnly you: Local pairing requires physical access.")
	row := readAttention(t, s, admin, 1)[0]
	if row.SuggestedReply != "Use the backup lab instead." || row.Recommendation == "" || !row.AwaitEvidence || claimAutonomous(t, s) != nil {
		t.Fatal("missing actionable blocker", row)
	}
	for _, line := range []string{"[digest]", "<access token>", strings.Repeat("X", 481), "a\nSuggested reply: b"} {
		if advice, _ := recommendation("Recommendation: One idea\nSuggested reply: " + line); advice.SuggestedReply != "" {
			t.Fatal("unsafe or ambiguous draft")
		}
	}
}

func TestDelegationLastTurnQuestion(t *testing.T) {
	for _, live := range []bool{false, true} {
		s, _ := hiringFixture(t, false)
		setHiringDelegation(t, s, true, 0)
		completeAutonomous(t, s, claimAutonomous(t, s), "block", "Need help with the release calendar.")
		for i := 2; i < 8; i++ {
			completeAutonomous(t, s, claimAutonomous(t, s), "continue", fmt.Sprintf("Checked day %d", i))
		}
		last := claimAutonomous(t, s)
		id := last["id"].(string)
		if live {
			q := &codex.Question{RequestID: "day", Questions: []codex.PromptQuestion{{ID: "slot", Question: datesReason + "Which day?", Options: []codex.Choice{{Label: "Monday"}, {Label: "Tuesday"}}}}}
			ev := codex.Event{Type: "progress", ID: id, Lease: last["lease"].(string), ThreadID: "th", TurnID: "turn", Interactive: true, Question: q}
			if err := s.GuildEvent(admin.ID, "worker", ev); err != nil {
				t.Fatal(err)
			}
			j := readAutonomous(t, s, id)
			control := codex.Control{ID: id, TurnRef: j.TurnRef, RequestID: "day", Kind: "decision", Answers: map[string][]string{"slot": {"Wednesday"}}}
			if err := s.GuildLive(admin, control); StatusOf(err) != 400 {
				t.Fatal("accepted undeliverable answer", err)
			}
			control.Answers["slot"][0] = "Tuesday"
			if err := s.GuildLive(admin, control); err != nil {
				t.Fatal(err)
			}
			if pending := readAutonomous(t, s, id).Pending; pending == nil || pending.Kind != "answer" {
				t.Fatal("native option must continue the existing turn")
			}
			continue
		}
		completeAutonomous(t, s, last, "block", datesReason+"Which day?\nRecommendation: Pick Tuesday.\nSuggested reply: Tuesday")
		if cards, _ := visibleDecisions(t, s, admin); len(cards) != 0 || claimAutonomous(t, s) != nil {
			t.Fatal("offered an answer after the turn limit")
		}
		row := readAttention(t, s, admin, 1)[0]
		if row.AwaitEvidence || row.SuggestedReply != "" || !strings.Contains(row.Text, "eight turns") || !strings.Contains(row.Text, "Pick Tuesday") {
			t.Fatal("missing last-turn report", row)
		}
		if _, err := s.GuildAction(admin, "job", GuildAction{Action: "retry", ID: id, Version: row.Version, RecordVersion: row.RecordVersion}); err != nil || claimAutonomous(t, s) == nil {
			t.Fatal("missing retry", err)
		}
	}
}

func TestDelegationLiveQuestionsAndNativeApproval(t *testing.T) {
	for _, command := range []bool{false, true} {
		s, _ := hiringFixture(t, false)
		setHiringDelegation(t, s, true, 0)
		job := claimAutonomous(t, s)
		q := &codex.Question{RequestID: "first", Questions: []codex.PromptQuestion{{ID: "first", Question: datesReason + "Which day?"}}}
		if command {
			q.Approval = &codex.HumanCommand{Command: "echo allowed", Cwd: "/project"}
		}
		ev := codex.Event{Type: "progress", ID: job["id"].(string), Lease: job["lease"].(string), ThreadID: "th", TurnID: "turn", Interactive: true, Question: q}
		if err := s.GuildEvent(admin.ID, "worker", ev); err != nil {
			t.Fatal(err)
		}
		saved := readAutonomous(t, s, ev.ID)
		if command {
			if saved.Question == nil || saved.Question.Approval == nil || saved.Pending != nil {
				t.Fatal("native checkpoint bypassed")
			}
			continue
		}
		if saved.Question != nil || !saved.reconsidering() || claimAutonomous(t, s) != nil {
			t.Fatal("unconfirmed interrupt")
		}
		ev.Question = nil
		ev.Ack = saved.Pending.ID
		if err := s.GuildEvent(admin.ID, "worker", ev); err != nil {
			t.Fatal(err)
		}
		ev.Type = "error"
		ev.Error = "Codex turn interrupted or failed. Check usage and retry explicitly"
		ev.Activity = &codex.Activity{Status: "interrupted"}
		if err := s.GuildEvent(admin.ID, "worker", ev); err != nil {
			t.Fatal(err)
		}
		dawn := claimAutonomous(t, s)
		if dawn == nil || !strings.Contains(dawn["prompt"].(string), "Which day?") {
			t.Fatal("missing review")
		}
	}
}

const releaseRequest = `{"proposeDeployment":{"request":"Deploy the tested revision to staging","target":"Staging","revision":"1234567890123456789012345678901234567890","evidence":"CI run 4711 passed","rollback":"Restore previous healthy image"}}`

func TestDelegationDeployment(t *testing.T) {
	for _, scenario := range []string{"success", "revoked while deploying", "interrupted", "wrong plan", "revoked", "uncertain", "paused", "changed", "legacy", "expired before execution"} {
		t.Run(scenario, func(t *testing.T) {
			s, r := hiringFixture(t, false)
			r.Title = "Deploy the tested revision to staging"
			r = call(t, s, "records.save", r).(*Record)
			if scenario != "legacy" {
				setHiringDelegation(t, s, true, 0)
			}
			author, _, _ := agentClaim(t, s, "byos")
			completeAutonomous(t, s, author, "block", releaseRequest)
			if scenario == "legacy" {
				if j := claimAutonomous(t, s); j != nil && j["reviewOnly"] == true {
					t.Fatal("unauthorized deployment review")
				}
				return
			}
			qa, _, reviewer := agentClaim(t, s, "byos")
			if qa["reviewOnly"] != true || reviewer.GuildMCPWritable() || qa["humanApproval"] != nil || !strings.Contains(qa["prompt"].(string), author["id"].(string)) {
				t.Fatal("release reviewer permissions")
			}
			id := author["id"].(string)
			switch scenario {
			case "wrong plan":
				id = "other"
			case "revoked":
				setHiringDelegation(t, s, false, 1)
				if _, err := s.GuildPoll(admin.ID, "worker", qa["id"].(string), qa["lease"].(string)); err == nil {
					t.Fatal("revoked reviewer retained lease")
				}
				return
			case "changed":
				r.Title = "Hold"
				call(t, s, "records.save", r)
			case "paused":
				setGuildPause(t, s, r.BaseID, true)
				if claimAutonomous(t, s) != nil {
					t.Fatal("paused release")
				}
				return
			}
			completeAutonomous(t, s, qa, "complete", fmt.Sprintf(`{"approveDeployment":{"planId":"%s","evidence":"Verified staging target, revision, rollback and CI 4711"}}`, id))
			if scenario == "expired before execution" {
				setHiringDelegation(t, s, false, 1)
				setHiringDelegation(t, s, true, 2)
			}
			if scenario != "success" && scenario != "uncertain" && scenario != "revoked while deploying" && scenario != "interrupted" {
				next := claimAutonomous(t, s)
				if next != nil && readAutonomous(t, s, next["id"].(string)).AutonomyRole == "release" {
					t.Fatal("invalid sign-off")
				}
				return
			}
			exec, _, _ := agentClaim(t, s, "byos")
			if exec["reviewOnly"] == true || !strings.Contains(exec["prompt"].(string), "Verified staging target") || exec["id"] == qa["id"] {
				t.Fatal("no approved release")
			}
			if scenario == "revoked while deploying" || scenario == "interrupted" {
				execID := exec["id"].(string)
				if scenario == "revoked while deploying" {
					setHiringDelegation(t, s, false, 1)
				} else if err := s.Store.Write(admin, func(tx *Tx) error {
					j, err := get[GuildJob](tx, guildRun, execID)
					if err != nil {
						return err
					}
					return j.reconsider(tx, "Should I deploy again?")
				}); err != nil {
					t.Fatal(err)
				}
				if _, err := s.GuildPoll(admin.ID, "worker", execID, exec["lease"].(string)); err == nil {
					t.Fatal("retained execution lease")
				}
				if claimAutonomous(t, s) != nil || readAttention(t, s, admin, 1)[0].State != "uncertain" {
					t.Fatal("revoked release could replay")
				}
				return
			}
			if scenario == "uncertain" {
				completeAutonomous(t, s, exec, "block", "Connection lost after deployment")
				if claimAutonomous(t, s) != nil || readAttention(t, s, admin, 1)[0].State != "uncertain" {
					t.Fatal("deployment replay")
				}
				return
			}
			completeAutonomous(t, s, exec, "complete", "Staging deployment receipt, health OK")
			verify, _, _ := agentClaim(t, s, "byos")
			if verify["reviewOnly"] != true || detail(t, s, r.ID).Status == "done" {
				t.Fatal("deployment closed without QA")
			}
			completeAutonomous(t, s, verify, "complete", "Healthy. Revision matches.")
			if detail(t, s, r.ID).Status != "done" || claimAutonomous(t, s) != nil {
				t.Fatal("deployment did not complete")
			}
		})
	}
}

func TestDelegationRejectsDeploymentFromComment(t *testing.T) {
	s, r := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	call(t, s, "comments.create", evidenceCommentInput(r, "Deploy the tested revision to staging"))
	j := claimAutonomous(t, s)
	completeAutonomous(t, s, j, "block", releaseRequest)
	if next := claimAutonomous(t, s); next != nil && readAutonomous(t, s, next["id"].(string)).releaseStage() {
		t.Fatal("comment supplied deployment scope")
	}
}
