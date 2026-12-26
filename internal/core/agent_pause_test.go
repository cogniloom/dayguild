package core

import (
	"context"
	"strings"
	"testing"
	"time"
)

func setAutomationPause(t *testing.T, s *Service, b *Base, paused bool) {
	t.Helper()
	b.Paused = paused
	*b = *call(t, s, "bases.save", b).(*Base)
}

func TestPausedAgentDispatchAndFencing(t *testing.T) {
	s, b := configFixture(t)
	role := configSave(t, s, admin, "roles.save", SharedWriteInput{BaseID: b.ID, Payload: mustJSON(agentRoleConfig{Name: "Writer"})})
	conn := configSave(t, s, admin, "agentConnections.save", SharedWriteInput{BaseID: b.ID, Payload: connPayload(true)})
	a := AgentRunInput{BaseID: b.ID, RoleID: role.ID, ConnectionID: conn.ID, DeadlineSeconds: 300, Input: "Draft"}
	run := call(t, s, "agentRuns.start", a).(SharedView)
	setAutomationPause(t, s, b, true)
	fail(t, s, "agentRuns.start", a, 409)
	if d, err := s.ClaimAgentRun(); err != nil || d != nil {
		t.Fatal("paused work left the queue", err)
	}
	member := Principal{ID: "member", Role: "editor"}
	for _, op := range []string{"agentRuns.list", "agentConnections.list"} {
		result, err := s.AgentRunCommand(member, op, mustJSON(SharedListInput{BaseID: b.ID}))
		if err != nil || len(result.(map[string]any)["items"].([]SharedView)) != 0 {
			t.Fatal("paused project exposed", op, err)
		}
	}
	setAutomationPause(t, s, b, false)
	d, err := s.ClaimAgentRun()
	if err != nil || d == nil || d.RunID != run.ID {
		t.Fatal("queued work lost on resume", err)
	}
	setAutomationPause(t, s, b, true)
	setAutomationPause(t, s, b, false)
	if err := s.ReportAgentProgress(run.ID, d.AttemptID, d.Generation, "late"); err == nil {
		t.Fatal("stale worker retained access")
	}
	if err := s.CompleteAgentRun(run.ID, d.AttemptID, d.Generation, "late", 1, nil); err == nil {
		t.Fatal("late result accepted")
	}
	if next, err := s.ClaimAgentRun(); err != nil || next != nil {
		t.Fatal("unexpected automatic replay", err)
	}
	item := call(t, s, "agentRuns.get", SharedGetInput{ID: run.ID}).(SharedView)
	if !strings.Contains(string(item.Payload), "uncertain") || !strings.Contains(string(item.Payload), "paused") {
		t.Fatal("missing reason to verify provider outcome")
	}
}

func TestPausedAgentPrerequisiteAndScheduledSource(t *testing.T) {
	s, b := configFixture(t)
	source, err := s.CreateBase(admin, "project", "Confidential source", "SRC", "")
	if err != nil {
		t.Fatal(err)
	}
	src := rec(t, s, source, "Source", 1)
	work := rec(t, s, b, "Active work", 1)
	call(t, s, "dependencies.save", Dependency{From: src.ID, To: work.ID})
	conn := configSave(t, s, admin, "agentConnections.save", SharedWriteInput{BaseID: b.ID, Payload: connPayload(true)})
	snapshot := []SharedSource{{Kind: "record", ID: src.ID, BaseID: source.ID, Version: src.Version}}
	newRole := func(sources []SharedSource) string {
		return configSave(t, s, admin, "roles.save", SharedWriteInput{BaseID: b.ID, Payload: mustJSON(agentRoleConfig{Name: "Writer", Sources: sources})}).ID
	}
	role := newRole(nil)
	now := time.Now().UTC()
	schedule := func(roleID string) string {
		payload := mustJSON(map[string]any{"name": "Daily", "enabled": true,
			"schedule":  map[string]any{"frequency": "daily", "timezone": "UTC", "nextAt": now.Add(-time.Minute).Format(time.RFC3339)},
			"execution": map[string]any{"enabled": true, "roleId": roleID, "connectionId": conn.ID, "recordId": work.ID}})
		return call(t, s, "skills.save", SharedWriteInput{BaseID: b.ID, Payload: payload, Content: "Pinned"}).(SharedView).ID
	}
	deferred := schedule(newRole(snapshot))
	active := schedule(role)
	setAutomationPause(t, s, source, true)
	fail(t, s, "agentRuns.start", AgentRunInput{BaseID: b.ID, RoleID: role, ConnectionID: conn.ID, Sources: snapshot, DeadlineSeconds: 300}, 409)
	if err = s.ScheduleSkills(now); err != nil {
		t.Fatal(err)
	}
	if err = s.Store.Read(func(tx *Tx) error {
		if len(sharedList(tx, b.ID, "occurrence", deferred)) != 0 || len(sharedList(tx, b.ID, "occurrence", active)) != 1 {
			t.Fatal("only the skill requiring the paused source should wait")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	d, err := s.ClaimAgentRun()
	if err != nil || d == nil || !strings.Contains(d.Instructions, "paused project") || strings.Contains(d.Instructions, source.Name) || d.Input != "Pinned" {
		t.Fatal("provider needs a pause warning without unrelated project names or input edits", err)
	}
	setAutomationPause(t, s, source, false)
	if err = s.ScheduleSkills(now); err != nil {
		t.Fatal(err)
	}
	if next, err := s.ClaimAgentRun(); err != nil || next == nil || next.RunID == d.RunID {
		t.Fatal("deferred skill failed to resume", err)
	}
}

func TestPausedAgentRoleRespectsSourceVisibility(t *testing.T) {
	s, b, other, member, _ := accessFixture(t)
	s.SecurityKey = make([]byte, 32)
	src := rec(t, s, other, "Restricted", 1)
	cfg := agentRoleConfig{Name: "Writer", Sources: []SharedSource{{Kind: "record", ID: src.ID, BaseID: other.ID, Version: src.Version}}}
	role := configSave(t, s, admin, "roles.save", SharedWriteInput{BaseID: b.ID, Payload: mustJSON(cfg)})
	conn := configSave(t, s, admin, "agentConnections.save", SharedWriteInput{BaseID: b.ID, Payload: connPayload(true)})
	a := AgentRunInput{BaseID: b.ID, RoleID: role.ID, ConnectionID: conn.ID, DeadlineSeconds: 300, Input: "Draft"}
	setAutomationPause(t, s, other, true)
	reject(t, s, member, "agentRuns.start", a, 403)
	fail(t, s, "agentRuns.start", a, 409)
}

func TestPausedPipelineQueueAndLease(t *testing.T) {
	s, b := setup(t)
	r := rec(t, s, b, "Linked work", 1)
	save := func(baseID string) *Pipeline {
		return call(t, s, "pipelines.save", Pipeline{Name: "Tests", BaseID: baseID, Ref: "main", Enabled: true,
			Steps: []Step{{ID: "ci", Name: "Tests", Stage: "ci", Command: "true", Timeout: 5}}}).(*Pipeline)
	}
	global, scoped := save(""), save(b.ID)
	call(t, s, "pipelines.run", map[string]string{"id": global.ID, "recordId": r.ID})
	claim, err := s.Claim("worker")
	if err != nil || claim == nil {
		t.Fatal("initial pipeline claim", err)
	}
	queued := call(t, s, "pipelines.run", map[string]string{"id": scoped.ID}).(*Run)
	setAutomationPause(t, s, b, true)
	if next, err := s.Claim("worker"); err != nil || next != nil || len(call(t, s, "runs.list", nil).([]*Run)) != 0 {
		t.Fatal("paused pipeline visible or claimed", err)
	}
	setAutomationPause(t, s, b, false)
	update, err := s.UpdateRun(RunUpdate{ID: claim.Run.ID, Lease: claim.Lease, Status: "running"})
	if err != nil || update["cancelRequested"] != true {
		t.Fatal("runner did not receive cancellation", err)
	}
	if next, err := s.Claim("worker"); err != nil || next == nil || next.Run.ID != queued.ID {
		t.Fatal("queued pipeline failed to resume", err)
	}
}

func TestPausedLocalJobsYieldWithoutConsumingAttempts(t *testing.T) {
	s, b, p := jobsFixture(t)
	r := rec(t, s, b, "Task", 1)
	ctx := context.Background()
	inFlight := queue(t, s, p, "comments.create", mustJSON(map[string]string{"recordId": r.ID, "body": "Notes"}))
	claim, err := s.claimJob(ctx)
	if err != nil || claim == nil {
		t.Fatal("claim", err)
	}
	pending := queue(t, s, p, "records.save", jobArgs(b, "Queued work"))
	unrelated := queue(t, s, p, "documents.save", mustJSON(Document{Title: "Workspace document"}))
	setAutomationPause(t, s, b, true)
	if err = s.executeClaim(ctx, claim); err == nil {
		t.Fatal("paused job committed")
	}
	setAutomationPause(t, s, b, false) // race between execution and failure bookkeeping
	if err = s.failJob(claim, err); err != nil {
		t.Fatal(err)
	}
	setAutomationPause(t, s, b, true)
	page := as(t, s, p, "jobs.list", JobQuery{Limit: 1}).(JobPage)
	if len(page.Jobs) != 1 || page.Jobs[0].ID != unrelated.ID || page.Counts["queued"] != 1 || page.NextCursor != "" {
		t.Fatal("paused jobs affected pagination or counts")
	}
	reject(t, s, p, "jobs.get", map[string]string{"id": pending.ID}, 404)
	process(t, s)
	if jobGet(t, s, p, unrelated.ID).State != "succeeded" || stored(t, s, inFlight.ID).Attempts != 0 || stored(t, s, pending.ID).Attempts != 0 {
		t.Fatal("paused jobs took precedence over available work")
	}
	setAutomationPause(t, s, b, false)
	process(t, s)
	process(t, s)
	for _, id := range []string{inFlight.ID, pending.ID} {
		if j := jobGet(t, s, p, id); j.State != "succeeded" || j.Attempts != 1 {
			t.Fatal("resume did not commit exactly once", j)
		}
	}
}

func TestPausedLegacyJobsBeforeFirstAccess(t *testing.T) {
	for _, first := range []string{"list", "get", "claim"} {
		t.Run(first, func(t *testing.T) {
			s, b, p := jobsFixture(t)
			r := rec(t, s, b, "Already scheduled", 1)
			// More than one backfill batch, including a retained retry payload.
			var pending Job
			for i := 0; i < 34; i++ {
				pending = queue(t, s, p, "comments.create", mustJSON(map[string]string{"recordId": r.ID, "body": "Queued"}))
				editJob(t, s, pending.ID, func(j *storedJob) {
					j.BaseID = ""
					if i == 0 {
						j.transition("dead_letter", "temporarily_unavailable")
					}
				})
			}
			other := queue(t, s, p, "documents.save", mustJSON(Document{Title: "Unrelated"}))
			before := stored(t, s, pending.ID)
			setAutomationPause(t, s, b, true)
			get := func() { reject(t, s, p, "jobs.get", map[string]string{"id": pending.ID}, 404) }
			list := func() {
				page := as(t, s, p, "jobs.list", JobQuery{Limit: 1}).(JobPage)
				if len(page.Jobs) != 1 || page.Jobs[0].ID != other.ID || page.Counts["queued"] != 1 || page.Counts["dead_letter"] != 0 || page.NextCursor != "" {
					t.Fatal("legacy work visible in queue or counts", page)
				}
			}
			switch first {
			case "get":
				get()
				list()
			case "list":
				list()
				get()
			}
			process(t, s)
			if jobGet(t, s, p, other.ID).State != "succeeded" {
				t.Fatal("legacy backlog blocked available work")
			}
			after := stored(t, s, pending.ID)
			if after.BaseID != b.ID || after.Version != before.Version || after.Attempts != 0 || after.Payload != before.Payload {
				t.Fatal("backfill must only recover the private scope")
			}
			setAutomationPause(t, s, b, false)
			page := as(t, s, p, "jobs.list", JobQuery{}).(JobPage)
			if page.Counts["queued"] != 33 || page.Counts["dead_letter"] != 1 {
				t.Fatal("legacy jobs did not return intact")
			}
		})
	}
}
