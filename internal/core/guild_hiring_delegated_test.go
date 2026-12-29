package core

import (
	"fmt"
	"strings"
	"testing"
)

func setHiringDelegation(t *testing.T, s *Service, enabled bool, version int64) {
	t.Helper()
	if _, err := s.GuildAction(admin, "config", GuildAction{Background: true, Delegated: &enabled, DelegationVersion: version}); err != nil {
		t.Fatal(err)
	}
}

func TestDelegatedHireAdoptsBeyondOneClaimBatch(t *testing.T) {
	s, first := hiringFixture(t, true)
	for i := 0; i <= claimBatchLimit; i++ {
		if i > 0 {
			call(t, s, "records.save", Record{BaseID: first.BaseID, Kind: "task", Title: fmt.Sprintf("Check draft %d", i), Status: "backlog", Priority: "normal", Assignees: []string{"writer"}})
		}
		blockForEvidence(t, s)
		proposal := strings.NewReplacer("Nia", fmt.Sprintf("Agent %d", i), "Accessibility auditor", fmt.Sprintf("Role %d", i)).Replace(hireExample)
		submitHire(t, s, claimAutonomous(t, s), proposal)
	}
	// Expiring an unrelated lease stages private changes. Those must not
	// interfere with authorizing the batch of shared agent creations.
	expired := newGuildJob(admin.ID, "chat")
	expired.State, expired.Lease = "running", "expired"
	if err := s.Store.Write(admin, func(tx *Tx) error { return tx.put(guildRun, expired) }); err != nil {
		t.Fatal(err)
	}
	setHiringDelegation(t, s, true, 0)
	if pending, history := visibleDecisions(t, s, admin); len(pending) > 0 || len(history) != claimBatchLimit+1 {
		t.Fatal("one-shot grant stranded proposals")
	}
}

func TestDelegatedHireFromCoordinationPass(t *testing.T) {
	s, r := hiringFixture(t, true)
	blockForEvidence(t, s)
	setHiringDelegation(t, s, true, 0)
	dawn := claimAutonomous(t, s)
	if dawn == nil || !strings.Contains(dawn["instructions"].(string), "proposeSpecialist") {
		t.Fatal("Dawn did not receive the hiring option")
	}
	submitHire(t, s, dawn, hireExample)
	j := readAutonomous(t, s, dawn["id"].(string))
	if j.AgentID != "writer" || j.AutonomyRole != "dawn" || j.State != "handed_off" || j.HandoffID == "" ||
		j.Decision == nil || j.Decision.Answer != delegatedHireAnswer || detail(t, s, r.ID).Assignees[0] != j.HandoffID {
		t.Fatal("missing delegated handoff or decision receipt")
	}
	if cards, history := visibleDecisions(t, s, admin); len(cards) != 0 || len(history) != 1 || history[0].Answer != delegatedHireAnswer {
		t.Fatal("delegated hire should be in history only")
	}
	if n, e := s.NextNotice(); e != nil || n != nil {
		t.Fatal("delegated hire sent an approval request")
	}
	next := claimAutonomous(t, s)
	if next == nil || !strings.Contains(next["prompt"].(string), "audit keyboard accessibility") || !strings.Contains(next["prompt"].(string), "Nia") {
		t.Fatal("missing authorized specialist assignment")
	}
	child := readAutonomous(t, s, next["id"].(string))
	if child.PriorTurns != j.PriorTurns+j.Turns || child.HandoffFrom != j.ID || child.AgentID != j.HandoffID {
		t.Fatal("specialist lost the assignment chain or turn budget")
	}
	if err := s.Store.Read(func(tx *Tx) error {
		for _, c := range all[Comment](tx, "comment") {
			if strings.Contains(c.Body, "audit keyboard accessibility") {
				t.Fatal("shared the private specialist brief")
			}
		}
		if tx.eligibleDelegatedHire(child, tx.personal(admin.ID), all[GuildJob](tx, guildRun)) {
			t.Fatal("repeat hiring allowed in one assignment chain")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDelegatedHireAdoptsCurrentProposals(t *testing.T) {
	s, first := hiringFixture(t, true)
	blockForEvidence(t, s)
	submitHire(t, s, claimAutonomous(t, s), hireExample)
	second := call(t, s, "records.save", Record{BaseID: first.BaseID, Kind: "task", Title: "Review another draft", Status: "backlog", Priority: "normal", Assignees: []string{"writer"}}).(*Record)
	blockForEvidence(t, s)
	other := strings.NewReplacer("Nia", "Lou", "Accessibility auditor", "Release manager").Replace(hireExample)
	submitHire(t, s, claimAutonomous(t, s), other)
	cards, _ := visibleDecisions(t, s, admin)
	if len(cards) != 2 {
		t.Fatal("expected two pending proposals")
	}
	setHiringDelegation(t, s, true, 0)
	if cards, history := visibleDecisions(t, s, admin); len(cards) != 0 || len(history) != 2 {
		t.Fatal("delegation did not process both proposals")
	}
	a, b := detail(t, s, first.ID).Assignees[0], detail(t, s, second.ID).Assignees[0]
	if a == b || a == "writer" || b == "writer" || queueJob(t, s, a).PriorTurns != 2 || queueJob(t, s, b).PriorTurns != 2 {
		t.Fatal("expected two separate authorized specialist handoffs")
	}
	for _, c := range cards {
		if _, e := s.GuildHire(admin, GuildHireAction{ID: c.ID, Version: c.Version, RecordVersion: c.RecordVersion, Action: "approve"}); StatusOf(e) != 409 {
			t.Fatal("stale manual approval changed an automated decision")
		}
	}
	if n, e := s.NextNotice(); e != nil || n != nil {
		t.Fatal("obsolete approval notice was deliverable")
	}
}

func TestDelegatedHireHonorsFences(t *testing.T) {
	for _, change := range []string{"hiring off", "hiring changed", "consent changed", "paused", "stale", "already hired", "limit", "runner off", "runner disconnected", "memory changed", "declined"} {
		t.Run(change, func(t *testing.T) {
			s, r := hiringFixture(t, change != "hiring off")
			blockForEvidence(t, s)
			if change == "consent changed" || change == "hiring off" {
				setHiringDelegation(t, s, true, 0)
			}
			dawn := claimAutonomous(t, s)
			if change == "consent changed" {
				setHiringDelegation(t, s, false, 1)
				setHiringDelegation(t, s, true, 2)
			}
			submitHire(t, s, dawn, hireExample)
			switch change {
			case "hiring changed":
				if e := s.GuildHiring(admin, false, 1); e != nil {
					t.Fatal(e)
				}
				if e := s.GuildHiring(admin, true, 2); e != nil {
					t.Fatal(e)
				}
			case "paused":
				setGuildPause(t, s, r.BaseID, true)
			case "stale":
				r.Title = "Changed task"
				call(t, s, "records.save", r)
			case "already hired":
				if e := s.Store.Write(admin, func(tx *Tx) error { return newTeammate(tx, "other", "Ada", "Accessibility auditor") }); e != nil {
					t.Fatal(e)
				}
			case "limit":
				j := readAutonomous(t, s, dawn["id"].(string))
				j.PriorTurns = 7
				if e := s.Store.Write(admin, func(tx *Tx) error { return tx.put(guildRun, j) }); e != nil {
					t.Fatal(e)
				}
			case "runner off":
				idleEvidenceWorker(t, s)
			case "runner disconnected":
				if e := s.Store.Write(admin, func(tx *Tx) error {
					a := tx.personal(admin.ID)
					a.Runners = []personalRunner{{Autonomy: true, Connected: false}, {Autonomy: true, Connected: true}}
					return tx.put(guildPrivate, a)
				}); e != nil {
					t.Fatal(e)
				}
			case "memory changed":
				if e := s.SetGuildMemory(admin, nil); e != nil {
					t.Fatal(e)
				}
			case "declined":
				cards, _ := visibleDecisions(t, s, admin)
				c := cards[0]
				if _, e := s.GuildHire(admin, GuildHireAction{ID: c.ID, Version: c.Version, RecordVersion: c.RecordVersion, Action: "decline"}); e != nil {
					t.Fatal(e)
				}
			}
			if change != "consent changed" && change != "hiring off" {
				setHiringDelegation(t, s, true, 0)
			}
			if change == "paused" {
				setGuildPause(t, s, r.BaseID, false)
			}
			if detail(t, s, r.ID).Assignees[0] != "writer" || readAutonomous(t, s, dawn["id"].(string)).HandoffID != "" {
				t.Fatal("ineligible proposal hired a specialist")
			}
		})
	}
}
