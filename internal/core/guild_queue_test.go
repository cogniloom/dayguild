package core

import (
	"strings"
	"testing"
)

const queueResult = "Draft ready. Verify the event dates."

// Use the normal record save and claim paths. Only the worker result is
// simulated, so these checks never call a model or require a running worker.
func queueFixture(t *testing.T, background bool) (*Service, *Record) {
	t.Helper()
	s, b := setup(t)
	err := s.Store.Write(admin, func(tx *Tx) error {
		for _, name := range []string{"writer", "reviewer"} {
			if err := newTeammate(tx, name, name, name); err != nil {
				return err
			}
		}
		return tx.put(guildPrivate, &GuildPrivate{
			Meta: Meta{ID: admin.ID}, WorkerHash: HashToken("worker"),
			Config: GuildConfig{Paired: true, Connected: true, Background: background, Mode: "byos"},
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	s.Store.guild = &GuildLimits{Projects: 5, Portfolios: 1, Guests: 3}
	r := call(t, s, "records.save", Record{
		BaseID: b.ID, Title: "Write schedule", Kind: "task", Status: "backlog",
		Priority: "normal", Assignees: []string{"writer"},
	}).(*Record)
	return s, r
}

func queueJob(t *testing.T, s *Service, agent string) *GuildJob {
	t.Helper()
	var found *GuildJob
	err := s.Store.Read(func(tx *Tx) error {
		for _, j := range all[GuildJob](tx, guildRun) {
			if j.Kind == "task" && j.AgentID == agent {
				if found != nil {
					t.Fatalf("duplicate task for %s", agent)
				}
				found = j
			}
		}
		return nil
	})
	if err != nil || found == nil {
		t.Fatalf("missing task for %s: %v", agent, err)
	}
	return found
}

func claimQueueTask(t *testing.T, s *Service) map[string]any {
	t.Helper()
	job, err := s.GuildClaim(admin.ID, "worker", "byos")
	if err != nil || job["kind"] != "task" {
		t.Fatalf("expected task claim: %v", err)
	}
	return job
}

func submitQueueResult(t *testing.T, s *Service, outcome, handoff string) {
	t.Helper()
	claim := claimQueueTask(t, s)
	err := s.Store.Write(admin, func(tx *Tx) error {
		j, err := get[GuildJob](tx, guildRun, claim["id"].(string))
		if err != nil {
			return err
		}
		return j.apply(tx, admin, outcome, handoff, queueResult, false)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestGuildQueueEditBeforeClaim(t *testing.T) {
	s, r := queueFixture(t, true)
	first := queueJob(t, s, "writer")
	r.Title = "Write festival schedule"
	r = call(t, s, "records.save", r).(*Record)
	job := claimQueueTask(t, s)
	current := queueJob(t, s, "writer")
	if job["id"] != first.ID || current.SourceVersion != r.Version || current.Turns != 1 ||
		!strings.Contains(current.Input, r.Title) || !strings.Contains(job["prompt"].(string), r.Title) {
		t.Fatal("expected one run of the updated assignment")
	}
	// Once computation begins the same edit must not authorize stale output.
	r.Description = "The event dates changed."
	call(t, s, "records.save", r)
	err := s.Store.Write(admin, func(tx *Tx) error {
		j, err := get[GuildJob](tx, guildRun, first.ID)
		if err != nil {
			return err
		}
		return j.apply(tx, admin, "complete", "", queueResult, true)
	})
	if StatusOf(err) != 409 {
		t.Fatalf("stale worker result should conflict: %v", err)
	}
}

func TestGuildQueuePreserveReview(t *testing.T) {
	for _, action := range []string{"unpair", "disconnect", "pair"} {
		t.Run(action, func(t *testing.T) {
			s, _ := queueFixture(t, true)
			submitQueueResult(t, s, "complete", "")
			op := "control"
			if action == "pair" {
				op = "pair"
			}
			if _, err := s.GuildAction(admin, op, GuildAction{Action: action, Mode: "byos"}); err != nil {
				t.Fatal(err)
			}
			j := queueJob(t, s, "writer")
			if j.State != "review" || j.Text != queueResult {
				t.Fatal("changing the worker connection discarded completed work")
			}
			if _, err := s.GuildAction(admin, "job", GuildAction{ID: j.ID, Action: "approve"}); err != nil {
				t.Fatalf("review should remain approvable: %v", err)
			}
		})
	}
}

func TestGuildQueueEditedReview(t *testing.T) {
	s, r := queueFixture(t, true)
	submitQueueResult(t, s, "complete", "")
	r.Description = "Include the evening performances."
	call(t, s, "records.save", r)
	j := queueJob(t, s, "writer")
	if j.State != "blocked" || !strings.Contains(j.Text, queueResult) {
		t.Fatal("stale review should keep its output and allow an explicit retry")
	}
	if _, err := s.GuildAction(admin, "job", GuildAction{ID: j.ID, Action: "approve"}); StatusOf(err) != 409 {
		t.Fatalf("stale approval must conflict: %v", err)
	}
	if work, err := s.GuildClaim(admin.ID, "worker", "byos"); err != nil || work != nil {
		t.Fatalf("edited review must not auto-replay: %v", err)
	}
}

func TestGuildQueueHandoffContext(t *testing.T) {
	s, _ := queueFixture(t, true)
	submitQueueResult(t, s, "handoff", "reviewer")
	next := claimQueueTask(t, s)
	if next["id"] != queueJob(t, s, "reviewer").ID || strings.Count(next["prompt"].(string), queueResult) != 1 {
		t.Fatal("the receiving agent needs one copy of the handoff note")
	}
}

func TestGuildQueueRetryLabel(t *testing.T) {
	s, r := queueFixture(t, true)
	submitQueueResult(t, s, "block", "")
	r.Title = "Write updated schedule"
	r = call(t, s, "records.save", r).(*Record)
	j := queueJob(t, s, "writer")
	if _, err := s.GuildAction(admin, "job", GuildAction{ID: j.ID, Action: "retry"}); err != nil {
		t.Fatal(err)
	}
	retry := queueJob(t, s, "writer")
	if retry.ID != j.ID || retry.State != "queued" || retry.SourceVersion != r.Version || !strings.Contains(retry.Input, r.Title) {
		t.Fatal("the retry label and version should match the latest issue")
	}
}

func TestGuildQueueCancelWaiting(t *testing.T) {
	for _, change := range []string{"close", "unassign"} {
		t.Run(change, func(t *testing.T) {
			s, r := queueFixture(t, false)
			if !queueJob(t, s, "writer").WaitingForBackground {
				t.Fatal("expected an assignment waiting for a worker")
			}
			if change == "close" {
				r.Status = "done"
			} else {
				r.Assignees = nil
			}
			call(t, s, "records.save", r)
			j := queueJob(t, s, "writer")
			if j.WaitingForBackground || j.State != "cancelled" || j.Turns != 0 {
				t.Fatal("ended assignment still promises to start automatically")
			}
		})
	}
}
