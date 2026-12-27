package core

import (
	"fmt"
	"github.com/cogniloom/dayguild/internal/codex"
	"testing"
)

func parallelTask(t *testing.T, s *Service, base string) *Record {
	t.Helper()
	return call(t, s, "records.save", Record{
		BaseID: base, Kind: "task", Title: "Independent assignment", Status: "backlog", Priority: "normal", Assignees: []string{"writer"},
	}).(*Record)
}

func parallelProject(t *testing.T, s *Service, prefix string) *Record {
	t.Helper()
	b, err := s.CreateBase(admin, "project", "Project "+prefix, prefix, "")
	if err != nil {
		t.Fatal(err)
	}
	return parallelTask(t, s, b.ID)
}

func parallelClaim(t *testing.T, s *Service, limit int) map[string]any {
	t.Helper()
	job, err := s.GuildClaimWithOptions(admin.ID, "worker", "byos", GuildClaimOptions{Parallelism: limit})
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func TestGuildParallelProjectsAndRelease(t *testing.T) {
	s, a := queueFixture(t, true)
	for range claimBatchLimit + 1 {
		parallelTask(t, s, a.BaseID)
	}
	b := parallelProject(t, s, "BBB")
	c := parallelProject(t, s, "CCC")
	first := parallelClaim(t, s, 2)
	if first["projectId"] != a.BaseID {
		t.Fatal("wrong first project")
	}
	expectEmptyClaim(t, s) // Legacy requests never add a second slot.
	if job := parallelClaim(t, s, 5); job != nil {
		t.Fatal("invalid limit accepted")
	}
	second := parallelClaim(t, s, 2)
	if second["projectId"] != b.BaseID || first["lease"] == second["lease"] {
		t.Fatal("same project blocked a later eligible project")
	}
	if job := parallelClaim(t, s, 2); job != nil {
		t.Fatal("exceeded pairing limit")
	}
	// Cancelling one job leaves the other lease and its workspace intact.
	if _, err := s.GuildAction(admin, "job", GuildAction{Action: "cancel", ID: second["id"].(string)}); err != nil {
		t.Fatal(err)
	}
	if err := s.GuildEvent(admin.ID, "worker", codex.Event{Type: "heartbeat", ID: second["id"].(string), Lease: second["lease"].(string)}); StatusOf(err) != 409 {
		t.Fatalf("expected stale lease, got %v", err)
	}
	if err := s.GuildEvent(admin.ID, "worker", codex.Event{Type: "heartbeat", ID: first["id"].(string), Lease: first["lease"].(string)}); err != nil {
		t.Fatal(err)
	}
	if job := parallelClaim(t, s, 2); job["projectId"] != c.BaseID {
		t.Fatal("failed to fill freed slot")
	}
	if job := parallelClaim(t, s, 4); job != nil {
		t.Fatal("leased a second run for a busy project")
	}
	if err := s.GuildEvent(admin.ID, "worker", codex.Event{Type: "result", Outcome: "block", Text: "Waiting for a package", ID: first["id"].(string), Lease: first["lease"].(string)}); err != nil {
		t.Fatal(err)
	}
	if job := parallelClaim(t, s, 2); job["projectId"] != a.BaseID || job["id"] == first["id"] {
		t.Fatal("project did not unlock after completion")
	}
}

func TestGuildParallelChatAndManagement(t *testing.T) {
	s, _ := queueFixture(t, true)
	first := parallelClaim(t, s, 4)
	for range 2 {
		if _, err := s.GuildAction(admin, "chat", GuildAction{Text: "Hello"}); err != nil {
			t.Fatal(err)
		}
	}
	chat := parallelClaim(t, s, 4)
	if chat["kind"] != "chat" {
		t.Fatal("chat could not run alongside a task")
	}
	if job := parallelClaim(t, s, 4); job != nil {
		t.Fatal("two simultaneous chat turns")
	}
	parallelProject(t, s, "BBB")
	if _, err := s.GuildAction(admin, "control", GuildAction{Action: "status"}); err != nil {
		t.Fatal(err)
	}
	if job := parallelClaim(t, s, 4); job != nil {
		t.Fatal("management request must drain active work first")
	}
	for _, job := range []map[string]any{chat, first} {
		if _, err := s.GuildAction(admin, "job", GuildAction{Action: "cancel", ID: job["id"].(string)}); err != nil {
			t.Fatal(err)
		}
	}
	next := parallelClaim(t, s, 4)
	if next["kind"] != "chat" {
		t.Fatal("lost waiting chat")
	}
	if _, err := s.GuildAction(admin, "job", GuildAction{Action: "cancel", ID: next["id"].(string)}); err != nil {
		t.Fatal(err)
	}
	if job := parallelClaim(t, s, 4); job["kind"] != "status" {
		t.Fatal("missing exclusive operation")
	}
	if job := parallelClaim(t, s, 4); job != nil {
		t.Fatal("task ran during account operation")
	}
}

func TestGuildParallelConcurrentClaims(t *testing.T) {
	s, _ := queueFixture(t, true)
	for _, prefix := range []string{"BBB", "CCC", "DDD", "EEE"} {
		r := parallelProject(t, s, prefix)
		parallelTask(t, s, r.BaseID)
	}
	type result struct {
		job map[string]any
		err error
	}
	ch := make(chan result, 12)
	for range cap(ch) {
		go func() {
			j, err := s.GuildClaimWithOptions(admin.ID, "worker", "byos", GuildClaimOptions{Parallelism: 4})
			ch <- result{j, err}
		}()
	}
	projects := map[string]bool{}
	for range cap(ch) {
		r := <-ch
		if r.err != nil {
			t.Fatal(r.err)
		}
		if r.job == nil {
			continue
		}
		project := fmt.Sprint(r.job["projectId"])
		if projects[project] {
			t.Fatal("simultaneous jobs in same project")
		}
		projects[project] = true
	}
	if len(projects) != 4 {
		t.Fatalf("leased %d projects", len(projects))
	}
}

func TestGuildParallelBYOKStaysSerial(t *testing.T) {
	s, _ := queueFixture(t, true)
	parallelProject(t, s, "BBB")
	err := s.Store.Write(admin, func(tx *Tx) error {
		a := tx.personal(admin.ID)
		a.Config.Mode = "byok"
		return tx.put(guildPrivate, a)
	})
	if err != nil {
		t.Fatal(err)
	}
	for attempt := range 2 {
		j, err := s.GuildClaimWithOptions(admin.ID, "worker", "byok", GuildClaimOptions{Parallelism: 4, Autonomy: true})
		if err != nil || (j != nil) != (attempt == 0) {
			t.Fatalf("BYOK claim %d: %v", attempt, err)
		}
	}
	if err := s.Store.Read(func(tx *Tx) error {
		a := tx.personal(admin.ID)
		if a.Config.Parallelism != 0 || a.Config.Autonomy {
			t.Fatal("hosted mode accepted local controls")
		}
		for _, j := range all[GuildJob](tx, guildRun) {
			if j.AutonomyEnabled {
				t.Fatal("hosted task opted in")
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestGuildParallelExecutionGrant(t *testing.T) {
	for _, name := range []string{"upgraded", "legacy", "token", "chat"} {
		t.Run(name, func(t *testing.T) {
			s, _ := queueFixture(t, true)
			if name == "token" {
				result, err := s.AuthCommand(admin, "tokens.create", mustJSON(map[string]any{"name": "Task token", "scope": "write", "days": 1}))
				if err != nil {
					t.Fatal(err)
				}
				p, err := s.Bearer(result.(map[string]any)["secret"].(string))
				if err != nil {
					t.Fatal(err)
				}
				j := queueJob(t, s, "writer")
				j.TokenID, j.TokenScope = p.TokenID, p.TokenScope
				if err := s.Store.Write(admin, func(tx *Tx) error { return tx.put(guildRun, j) }); err != nil {
					t.Fatal(err)
				}
			}
			if name == "chat" {
				if _, err := s.GuildAction(admin, "chat", GuildAction{Text: "Hello"}); err != nil {
					t.Fatal(err)
				}
			}
			limit := 1
			if name == "legacy" {
				limit = 0
			}
			j := parallelClaim(t, s, limit)
			if j == nil || (name == "chat") != (j["kind"] == "chat") || (j["executionAllowed"] == true) != (name == "upgraded") {
				t.Fatalf("unexpected %v execution marker on %v", j["executionAllowed"], j["kind"])
			}
		})
	}
}

func TestGuildParallelTokenEditCannotGainExecution(t *testing.T) {
	for _, background := range []bool{false, true} {
		s, r := queueFixture(t, background)
		result, err := s.AuthCommand(admin, "tokens.create", mustJSON(map[string]any{"name": "Task token", "scope": "write", "days": 1}))
		if err != nil {
			t.Fatal(err)
		}
		p, err := s.Bearer(result.(map[string]any)["secret"].(string))
		if err != nil {
			t.Fatal(err)
		}
		r.Title = "Edited via API"
		saved, err := s.Execute(p, "records.save", mustJSON(r))
		if err != nil {
			t.Fatal(err)
		}
		r = saved.(*Record)
		r.Description = "Ordinary edit."
		call(t, s, "records.save", r)
		if !background {
			if _, err := s.GuildAction(admin, "config", GuildAction{Background: true}); err != nil {
				t.Fatal(err)
			}
		}
		job := claimAutonomous(t, s)
		if job == nil || job["executionAllowed"] != nil {
			t.Fatal("API edit was granted local execution")
		}
		stored := queueJob(t, s, "writer")
		if stored.TokenID != p.TokenID || stored.TokenScope != p.TokenScope || stored.AutonomyEnabled {
			t.Fatal("lost original API scope")
		}
	}
}

func TestGuildParallelAutonomyOptOut(t *testing.T) {
	for _, name := range []string{"before submission", "before QA", "during QA", "zero limit"} {
		t.Run(name, func(t *testing.T) {
			s, _ := queueFixture(t, true)
			author := claimAutonomous(t, s)
			if name == "before submission" {
				expectEmptyClaim(t, s)
			}
			completeAutonomous(t, s, author, "complete", "Prepared the draft.")
			switch name {
			case "before submission":
				if got := queueJob(t, s, "writer").State; got != "review" {
					t.Fatal("scheduled QA after opt-out", got)
				}
			case "during QA":
				qa := claimAutonomous(t, s)
				if qa["reviewOnly"] != true {
					t.Fatal("expected QA")
				}
				expectEmptyClaim(t, s)
				completeAutonomous(t, s, qa, "continue", "Checked the first part.")
				if got := readAutonomous(t, s, qa["id"].(string)).State; got != "blocked" {
					t.Fatal("continued QA after opt-out", got)
				}
			case "zero limit":
				c, err := s.GuildClaimWithOptions(admin.ID, "worker", "byos", GuildClaimOptions{Autonomy: true})
				if err != nil || c != nil {
					t.Fatal("invalid capacity enabled a pass", err)
				}
			}
			if j := parallelClaim(t, s, 2); j != nil {
				t.Fatal("autonomy disabled but queued a pass")
			}
			expectEmptyClaim(t, s)
		})
	}
}
