package core

import (
	"github.com/cogniloom/dayguild/internal/codex"
	"testing"
	"time"
)

func setGuildUsage(t *testing.T, s *Service, limits codex.Limits) {
	t.Helper()
	if err := s.Store.Write(admin, func(tx *Tx) error {
		a := tx.personal(admin.ID)
		a.Config.RateLimits = mustJSON(limits)
		return tx.put(guildPrivate, a)
	}); err != nil {
		t.Fatal(err)
	}
}

func expectEmptyClaim(t *testing.T, s *Service) {
	t.Helper()
	if job, err := s.GuildClaim(admin.ID, "worker", "byos"); job != nil || err != nil {
		t.Fatalf("unexpected claim %v: %v", job["kind"], err)
	}
}

func TestGuildClaimSkipsInvalidHeads(t *testing.T) {
	s, r := queueFixture(t, true)
	first := queueJob(t, s, "writer")
	first.SourceVersion--
	chat := newGuildJob(admin.ID, "chat")
	chat.Model = "removed"
	if err := s.Store.Write(admin, func(tx *Tx) error {
		if err := tx.put(guildRun, chat); err != nil {
			return err
		}
		return tx.put(guildRun, first)
	}); err != nil {
		t.Fatal(err)
	}
	call(t, s, "records.save", Record{
		BaseID: r.BaseID, Title: "Review schedule", Kind: "task", Status: "backlog",
		Priority: "normal", Assignees: []string{"reviewer"},
	})
	if claimQueueTask(t, s)["id"] != queueJob(t, s, "reviewer").ID {
		t.Fatal("expected the valid assignment on the first poll")
	}
	if err := s.Store.Read(func(tx *Tx) error {
		for _, id := range []string{first.ID, chat.ID} {
			j, err := get[GuildJob](tx, guildRun, id)
			if err != nil || j.State != "blocked" || j.Turns != 0 {
				t.Fatalf("invalid head was not safely blocked: %v", err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	expectEmptyClaim(t, s)
}

func TestGuildClaimBoundsInvalidHeads(t *testing.T) {
	s, _ := queueFixture(t, true)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		for i := 0; i < claimBatchLimit; i++ {
			if err := tx.put(guildRun, newGuildJob(admin.ID, "thread")); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	expectEmptyClaim(t, s)
	claimQueueTask(t, s)
}

func TestGuildClaimWaitsForCapacity(t *testing.T) {
	s, _ := queueFixture(t, true)
	j := queueJob(t, s, "writer")
	past, future := time.Now().Unix()-10, time.Now().Unix()+3600
	setGuildUsage(t, s, codex.Limits{
		Primary:   &codex.Window{UsedPercent: 100, ResetsAt: &past},
		Secondary: &codex.Window{UsedPercent: 100, ResetsAt: &future},
	})
	expectEmptyClaim(t, s)
	setGuildUsage(t, s, codex.Limits{Primary: &codex.Window{UsedPercent: 100}})
	expectEmptyClaim(t, s)
	if waiting := queueJob(t, s, "writer"); waiting.State != "queued" || waiting.Turns != 0 || waiting.Version != j.Version {
		t.Fatal("polls during an exhausted usage window changed the waiting task")
	}
	if _, err := s.GuildAction(admin, "control", GuildAction{Action: "status"}); err != nil {
		t.Fatal(err)
	}
	check, err := s.GuildClaim(admin.ID, "worker", "byos")
	if err != nil || check["kind"] != "status" {
		t.Fatalf("refresh must be able to run while exhausted: %v", err)
	}
	if err = s.GuildEvent(admin.ID, "worker", codex.Event{
		ID: check["id"].(string), Lease: check["lease"].(string), Type: "status", Connected: true,
		RateLimits: &codex.Limits{Primary: &codex.Window{UsedPercent: 100, ResetsAt: &past}},
	}); err != nil {
		t.Fatal(err)
	}
	if claimQueueTask(t, s)["id"] != j.ID || queueJob(t, s, "writer").Turns != 1 {
		t.Fatal("expected the original job after reset")
	}
	expectEmptyClaim(t, s)
}

func TestGuildClaimCapacityAfterCheckpoint(t *testing.T) {
	s, _ := queueFixture(t, true)
	submitQueueResult(t, s, "continue", "")
	setGuildUsage(t, s, codex.Limits{Primary: &codex.Window{UsedPercent: 100}})
	expectEmptyClaim(t, s)
	j := queueJob(t, s, "writer")
	if j.State != "blocked" || j.Text != usageWindowBlock || j.Turns != 1 {
		t.Fatal("an attempted job requires a deliberate retry")
	}
	setGuildUsage(t, s, codex.Limits{})
	expectEmptyClaim(t, s)
}

func TestGuildClaimLegacyCapacityBlock(t *testing.T) {
	for _, name := range []string{"ready", "revoked", "edited", "paused", "attempted", "prior lease", "previous work", "cancelled", "review", "uncertain", "other owner", "other reason"} {
		t.Run(name, func(t *testing.T) {
			s, r := queueFixture(t, true)
			j := queueJob(t, s, "writer")
			j.State, j.Text = "blocked", usageWindowBlock
			switch name {
			case "revoked":
				j.TokenID = "revoked"
			case "edited":
				j.SourceVersion--
			case "paused":
				setGuildPause(t, s, r.BaseID, true)
			case "attempted":
				j.Turns = 1
			case "prior lease":
				j.Deadline = time.Now().Unix() - 10
			case "previous work":
				j.LastWorkedAt = Now()
			case "cancelled", "review", "uncertain":
				j.State = name
			case "other owner":
				j.Owner = "member"
			case "other reason":
				j.Text = "Please retry later."
			}
			if err := s.Store.Write(admin, func(tx *Tx) error { return tx.put(guildRun, j) }); err != nil {
				t.Fatal(err)
			}
			if name == "ready" {
				setGuildUsage(t, s, codex.Limits{Primary: &codex.Window{UsedPercent: 100}})
				expectEmptyClaim(t, s)
				setGuildUsage(t, s, codex.Limits{Primary: &codex.Window{UsedPercent: 90}})
				if claimQueueTask(t, s)["id"] != j.ID {
					t.Fatal("lost the original assignment")
				}
				expectEmptyClaim(t, s)
				return
			}
			expectEmptyClaim(t, s)
			if current := queueJob(t, s, "writer"); current.Version != j.Version || current.SourceVersion != j.SourceVersion {
				t.Fatal("ineligible run changed")
			}
		})
	}
}

func TestGuildClaimRefreshWithFullQueue(t *testing.T) {
	s, r := queueFixture(t, true)
	setGuildUsage(t, s, codex.Limits{Primary: &codex.Window{UsedPercent: 100}})
	for range 31 {
		call(t, s, "records.save", Record{BaseID: r.BaseID, Title: "Await quota", Kind: "task", Status: "backlog", Priority: "normal", Assignees: []string{"writer"}})
	}
	expectEmptyClaim(t, s)
	if _, err := s.GuildAction(admin, "control", GuildAction{Action: "status"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GuildAction(admin, "control", GuildAction{Action: "status"}); StatusOf(err) != 429 {
		t.Fatal("unbounded status exception", err)
	}
	c, e := s.GuildClaim(admin.ID, "worker", "byos")
	if e != nil || c["kind"] != "status" {
		t.Fatal("refresh could not run", e)
	}
}
