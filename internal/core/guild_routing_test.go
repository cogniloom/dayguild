package core

import (
	"encoding/json"
	"github.com/cogniloom/dayguild/internal/codex"
	"slices"
	"strings"
	"testing"
)

func setRoutingFixture(t *testing.T, s *Service, enabled bool) {
	t.Helper()
	if err := s.Store.Write(admin, func(tx *Tx) error {
		a := tx.personal(admin.ID)
		a.DawnCoordinates = enabled
		return tx.put(guildPrivate, a)
	}); err != nil {
		t.Fatal(err)
	}
}

func TestGuildRoutingAllAssignedKinds(t *testing.T) {
	s, existing := hiringFixture(t, false)
	setRoutingFixture(t, s, true)
	for _, kind := range DefaultBase("project", "", "").Types {
		r := Record{BaseID: existing.BaseID, Kind: kind, Title: kind, Priority: "normal", Status: "backlog", Assignees: []string{"dawn"}}
		if kind == "decision" {
			call(t, s, "records.save", r)
			continue
		}
		fail(t, s, "records.save", r, 400)
		r.Assignees = []string{"writer", "dawn"}
		fail(t, s, "records.save", r, 400)
	}
	if err := s.Store.Read(func(tx *Tx) error {
		if len(all[Record](tx, "record")) != 2 || len(all[GuildJob](tx, guildRun)) != 2 {
			t.Fatal("rejected save left a record or assignment")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	decision := queueJob(t, s, "dawn")
	for _, expected := range []string{"writer", "dawn"} {
		c := claimQueueTask(t, s)
		if j := readAutonomous(t, s, c["id"].(string)); j.AgentID != expected || expected == "dawn" && j.ID != decision.ID {
			t.Fatal("decision or specialist dispatch changed")
		}
		completeAutonomous(t, s, c, "complete", "Finished.")
	}
}

func TestGuildRoutingChecksFinalAssignment(t *testing.T) {
	s, r := hiringFixture(t, false)
	setRoutingFixture(t, s, true)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		return tx.put("rule", &Rule{BaseID: r.BaseID, Name: "Assign", Trigger: "record.created", Enabled: true, ActionField: "assignees", ActionValue: []string{"dawn"}})
	}); err != nil {
		t.Fatal(err)
	}
	v := Record{BaseID: r.BaseID, Title: "Import", Kind: "bug", Status: "active", Priority: "normal"}
	if _, err := s.Execute(admin, "records.save", mustJSON(v)); err == nil || !strings.Contains(err.Error(), dawnAssignmentMessage) {
		t.Fatalf("rule bypassed coordinator-only setting: %v", err)
	}
	v.Assignees = []string{"dawn"}
	if err := s.Store.Write(admin, func(tx *Tx) error {
		return tx.put("record", &v)
	}); err == nil || !strings.Contains(err.Error(), dawnAssignmentMessage) {
		t.Fatalf("direct insert bypassed coordinator-only setting: %v", err)
	}
}

func TestGuildRoutingPreservesLegacyWork(t *testing.T) {
	s, r := hiringFixture(t, false)
	// With the preference off, the existing explicit workflow still works.
	r.Assignees = []string{"dawn"}
	r = call(t, s, "records.save", r).(*Record)
	before := queueJob(t, s, "dawn")
	setRoutingFixture(t, s, true)
	if claimAutonomous(t, s) != nil {
		t.Fatal("legacy Dawn assignment was dispatched")
	}
	if j := queueJob(t, s, "dawn"); j.Version != before.Version || j.Turns != 0 || j.State != "queued" {
		t.Fatal("mode switch rewrote a queued turn")
	}
	checkRoutingView(t, s, before.ID, true)
	r.Title = "Existing work"
	r = call(t, s, "records.save", r).(*Record)
	r.Assignees = []string{"reviewer"}
	r = call(t, s, "records.save", r).(*Record)
	if j := queueJob(t, s, "dawn"); j.State != "cancelled" || j.Turns != 0 {
		t.Fatal("explicit reassignment lost old history")
	}
	checkRoutingView(t, s, before.ID, false)
	c := claimQueueTask(t, s)
	if j := readAutonomous(t, s, c["id"].(string)); j.AgentID != "reviewer" || j.SourceVersion != r.Version {
		t.Fatal("reassignment did not reach the specialist")
	}
	done := call(t, s, "records.save", Record{BaseID: r.BaseID, Title: "History", Priority: "normal", Kind: "task", Status: "done", Assignees: []string{"dawn"}}).(*Record)
	done.Status = "active"
	fail(t, s, "records.save", done, 400)
	d := call(t, s, "records.save", Record{BaseID: r.BaseID, Title: "Question", Priority: "normal", Kind: "decision", Status: "active", Assignees: []string{"dawn"}}).(*Record)
	d.Kind = "bug"
	fail(t, s, "records.save", d, 400)
	unassigned := call(t, s, "records.save", Record{BaseID: r.BaseID, Title: "Triage", Kind: "task", Priority: "normal", Status: "backlog"}).(*Record)
	if len(unassigned.Assignees) != 0 {
		t.Fatal("manual backlog was assigned automatically")
	}
}

func checkRoutingView(t *testing.T, s *Service, id string, held bool) {
	t.Helper()
	view, err := s.GuildView(admin)
	if err != nil {
		t.Fatal(err)
	}
	for _, list := range []string{"jobs", "attention"} {
		var rows []struct {
			ID                              string
			CoordinationHeld, AwaitEvidence bool
			QueuePosition                   int
		}
		if err := json.Unmarshal(mustJSON(view[list]), &rows); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, row := range rows {
			if row.ID == id {
				found = true
				if row.CoordinationHeld != held || held && (row.AwaitEvidence || row.QueuePosition != 0) {
					t.Fatalf("incorrect routing state in %s", list)
				}
			}
		}
		if !found && (held || list == "jobs") {
			t.Fatalf("missing routing state in %s", list)
		}
	}
}

func TestGuildRoutingRespectsInFlightWork(t *testing.T) {
	s, r := hiringFixture(t, false)
	r.Assignees = []string{"dawn"}
	r = call(t, s, "records.save", r).(*Record)
	c := claimQueueTask(t, s)
	id := c["id"].(string)
	setRoutingFixture(t, s, true)
	checkRoutingView(t, s, id, false)
	completeAutonomous(t, s, c, "block", "The schedule is missing.")
	checkRoutingView(t, s, id, true)
	blocked := queueJob(t, s, "dawn")
	if !blocked.AwaitEvidence || blocked.State != "blocked" || blocked.Turns != 1 {
		t.Fatal("lost the original in-flight result")
	}
	call(t, s, "comments.create", evidenceCommentInput(r, "Monday morning."))
	if _, err := s.GuildAction(admin, "job", GuildAction{Action: "retry", ID: id}); StatusOf(err) != 400 {
		t.Fatal("manual retry was not rejected", err)
	}
	idleEvidenceWorker(t, s)
	if claimAutonomous(t, s) != nil {
		t.Fatal("Dawn was asked to coordinate its own legacy assignment")
	}
	checkRoutingView(t, s, id, true)
	if j := queueJob(t, s, "dawn"); j.ID != id || j.Version != blocked.Version {
		t.Fatal("new evidence silently restarted held work")
	}
}

func TestGuildRoutingNoRuntimeRetry(t *testing.T) {
	s, r := hiringFixture(t, false)
	r.Assignees = []string{"dawn"}
	call(t, s, "records.save", r)
	c := recoveryClaim(t, s)
	recoveryEvent(t, s, c, codex.Event{Type: "error", Error: "startup unavailable", RuntimeFailure: true})
	id := c["id"].(string)
	due(t, s, id)
	if !readAutonomous(t, s, id).safeFailure() {
		t.Fatal("expected a startup failure that would otherwise retry")
	}
	setRoutingFixture(t, s, true)
	if recoveryClaim(t, s) != nil || queueJob(t, s, "dawn").ID != id {
		t.Fatal("coordinator mode replayed an old startup failure")
	}
}

func TestGuildRoutingNoIdleAdoption(t *testing.T) {
	s, b := setup(t)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		if err := newTeammate(tx, "dawn", "Dawn", "Steward"); err != nil {
			return err
		}
		for _, kind := range b.Types {
			r := &Record{BaseID: b.ID, Title: kind, Kind: kind, Status: "backlog", Assignees: []string{"dawn"}}
			if err := tx.put("record", r); err != nil {
				return err
			}
			if kind == "bug" {
				j := assignmentJob(admin.ID, r, "dawn")
				j.State, j.WaitingForBackground = "blocked", true
				if err := tx.put(guildRun, j); err != nil {
					return err
				}
			}
		}
		return tx.put(guildPrivate, &GuildPrivate{Meta: Meta{ID: admin.ID}, DawnCoordinates: true, WorkerHash: HashToken("worker"),
			Config: GuildConfig{Paired: true, Connected: true, Background: true, Mode: "byos"}})
	}); err != nil {
		t.Fatal(err)
	}
	s.Store.guild = &GuildLimits{Unlimited: true}
	c := claimQueueTask(t, s)
	if !strings.Contains(c["prompt"].(string), "decision") {
		t.Fatal("idle adoption dispatched ordinary work")
	}
	completeAutonomous(t, s, c, "complete", "Reviewed.")
	if claimAutonomous(t, s) != nil {
		t.Fatal("idle adoption started another assignment")
	}
	if err := s.Store.Read(func(tx *Tx) error {
		if len(all[GuildJob](tx, guildRun)) != 2 {
			t.Fatal("idle adoption wrote extra jobs")
		}
		for _, j := range all[GuildJob](tx, guildRun) {
			r, _ := get[Record](tx, "record", j.RecordID)
			if r.Kind != "decision" && (!j.waitingForConnection() || j.Turns != 0) {
				t.Fatal("legacy blocked assignment changed")
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestGuildRoutingConsultation(t *testing.T) {
	for _, kind := range []string{"task", "bug"} {
		t.Run(kind, func(t *testing.T) {
			s, r := hiringFixture(t, false)
			setRoutingFixture(t, s, true)
			r.Kind = kind
			r = call(t, s, "records.save", r).(*Record)
			author := claimAutonomous(t, s)
			initial := readAutonomous(t, s, author["id"].(string))
			if !hasString(initial.HandoffTargets, "dawn") {
				t.Fatal("missing authorized consultation")
			}
			recoveryEvent(t, s, author, codex.Event{Type: "result", Outcome: "handoff", Handoff: "dawn", Text: "Compare the available schedules."})
			dawn := claimAutonomous(t, s)
			coordinator := readAutonomous(t, s, dawn["id"].(string))
			if coordinator.AutonomyRole != "dawn" || coordinator.AgentID != "writer" || coordinator.SourceVersion != r.Version ||
				coordinator.AutonomyFrom != initial.ID || !coordinator.RequireReview || coordinator.PriorTurns != 1 {
				t.Fatal("consultation changed ownership, approval or budget")
			}
			if err := s.Store.Read(func(tx *Tx) error {
				row, _ := get[Record](tx, "record", r.ID)
				if row.Version != r.Version || !slices.Equal(row.Assignees, []string{"writer"}) || len(all[Comment](tx, "comment")) != 0 {
					t.Fatal("private consultation changed the shared task")
				}
				if task, _ := tx.autonomyEligible(coordinator, tx.personal(admin.ID)); kind == "bug" && task != nil {
					t.Fatal("consultation widened automatic review eligibility")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			recoveryEvent(t, s, dawn, codex.Event{Type: "result", Outcome: "handoff", Handoff: "reviewer", Text: "Verify the holiday schedule."})
			reviewer := claimAutonomous(t, s)
			j := readAutonomous(t, s, reviewer["id"].(string))
			if j.AgentID != "reviewer" || j.HandoffFrom != coordinator.ID || !j.RequireReview || j.PriorTurns != 2 ||
				!slices.Equal(j.Trail, []string{"writer", "reviewer"}) || !strings.Contains(reviewer["prompt"].(string), "Verify the holiday schedule.") {
				t.Fatal("lost coordinator handoff, history or limits")
			}
		})
	}
}

func TestGuildRoutingNoUnauthorizedConsultation(t *testing.T) {
	s, _ := hiringFixture(t, false)
	setRoutingFixture(t, s, true)
	c := claimQueueTask(t, s)
	if hasString(queueJob(t, s, "writer").HandoffTargets, "dawn") {
		t.Fatal("non-autonomous claim offered a coordinator handoff")
	}
	recoveryEvent(t, s, c, codex.Event{Type: "result", Outcome: "handoff", Handoff: "dawn", Text: "Ask Dawn."})
	if j := queueJob(t, s, "writer"); j.State != "blocked" || j.HandoffID != "" {
		t.Fatal("unauthorized consultation transferred ownership")
	}
}

func TestGuildRoutingFirstGoal(t *testing.T) {
	s, p, req := firstGoalFixture(t)
	setRoutingFixture(t, s, true)
	if err := s.GuildQuickSetup(p, req); StatusOf(err) != 400 || !strings.Contains(err.Error(), "Scout") {
		t.Fatalf("assigned to Dawn without a specialist: %v", err)
	}
	req.Team = true
	if err := s.GuildQuickSetup(p, req); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Read(func(tx *Tx) error {
		jobs := all[GuildJob](tx, guildRun)
		if len(jobs) != 1 || jobs[0].AgentID == "dawn" || !jobs[0].waitingForConnection() {
			t.Fatal("first goal changed the grant or assigned to Dawn")
		}
		agent, err := get[Resource](tx, "resource", jobs[0].AgentID)
		if err != nil || agent.Name != "Scout" || agent.Kind != "agent" {
			t.Fatal("missing explicit Scout")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
