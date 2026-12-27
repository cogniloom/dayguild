package core

import (
	"encoding/json"
	"github.com/cogniloom/dayguild/internal/codex"
	"strings"
	"testing"
)

func setGuildPause(t *testing.T, s *Service, id string, paused bool) {
	t.Helper()
	var project *Base
	if err := s.Store.Read(func(tx *Tx) error {
		var err error
		project, err = get[Base](tx, "base", id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	project.Paused = paused
	call(t, s, "bases.save", project)
}

func pauseGuildFixture(t *testing.T) (*Service, *Record) {
	t.Helper()
	s, b := setup(t)
	err := s.Store.Write(admin, func(tx *Tx) error {
		for _, name := range []string{"writer", "reviewer"} {
			if err := newTeammate(tx, name, name, name); err != nil {
				return err
			}
		}
		if err := tx.put(guildDraft, &GuildDraft{Meta: Meta{ID: "first"}, Done: true}); err != nil {
			return err
		}
		return tx.put(guildPrivate, &GuildPrivate{
			Meta: Meta{ID: admin.ID}, WorkerHash: HashToken("worker"),
			Config: GuildConfig{Paired: true, Connected: true, Background: true, Mode: "byos"},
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

func pauseQueueJob(t *testing.T, s *Service, agent string) *GuildJob {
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

func claimPauseTask(t *testing.T, s *Service) map[string]any {
	t.Helper()
	job, err := s.GuildClaim(admin.ID, "worker", "byos")
	if err != nil || job["kind"] != "task" {
		t.Fatalf("expected task claim: %v", err)
	}
	return job
}

func TestGuildPauseRunningLease(t *testing.T) {
	s, r := pauseGuildFixture(t)
	claim := claimPauseTask(t, s)
	id, lease := claim["id"].(string), claim["lease"].(string)
	progress := codex.Event{ID: id, Lease: lease, Type: "progress", TurnID: "turn", Interactive: true,
		Question: &codex.Question{RequestID: "date", Questions: []codex.PromptQuestion{{ID: "day", Question: datesReason + "Which date?"}}}}
	if err := s.GuildEvent(admin.ID, "worker", progress); err != nil {
		t.Fatal(err)
	}
	control := codex.Control{ID: id, Kind: "answer", RequestID: "date", TurnRef: pauseQueueJob(t, s, "writer").TurnRef, Answers: map[string][]string{"day": {"Monday"}}}
	if err := s.GuildLive(admin, control); err != nil {
		t.Fatal(err)
	}
	setGuildPause(t, s, r.BaseID, true)
	view, err := s.GuildView(admin)
	if err != nil || string(mustJSON(view["jobs"])) != "[]" || string(mustJSON(view["notifications"])) != "[]" {
		t.Fatal("live question or assignment visible after pause", err)
	}
	if err := s.GuildPreference(admin, "preferences", "", true, GuildPush{}); err != nil {
		t.Fatal(err)
	}
	if alert, err := s.NextNotice(); err != nil || alert != nil {
		t.Fatal("notification delivered during pause", err)
	}
	if _, err := s.GuildAction(admin, "job", GuildAction{ID: id, Action: "retry"}); err == nil {
		t.Fatal("retried a paused job")
	}
	if _, err := s.GuildPoll(admin.ID, "worker", id, lease); err == nil {
		t.Fatal("worker received a pending answer after pause")
	}
	if err := s.GuildLive(admin, control); err == nil {
		t.Fatal("accepted a stale control")
	}
	setGuildPause(t, s, r.BaseID, false)
	if err := s.GuildEvent(admin.ID, "worker", codex.Event{ID: id, Lease: lease, Type: "result", Text: "Done", Outcome: "handoff", Handoff: "reviewer"}); err == nil {
		t.Fatal("accepted a stale handoff after resume")
	}
	j := pauseQueueJob(t, s, "writer")
	if j.State != "uncertain" || j.Lease != "" || j.Question != nil || j.Pending != nil || detail(t, s, r.ID).Version != r.Version {
		t.Fatal("run was not fenced")
	}
	view, err = s.GuildView(admin)
	if err != nil || strings.Contains(string(mustJSON(view["notifications"])), "Codex has a question") || !strings.Contains(j.Text, "unconfirmed") {
		t.Fatal("stale question shown after resume or missing unconfirmed input warning", err)
	}
	if claim, err := s.GuildClaim(admin.ID, "worker", "byos"); err != nil || claim != nil {
		t.Fatal("replayed an interrupted turn", err)
	}
}

func TestGuildPauseAllowsOtherAssignments(t *testing.T) {
	s, r := pauseGuildFixture(t)
	first := pauseQueueJob(t, s, "writer")
	active, err := s.CreateBase(admin, "project", "Active", "ACT", "")
	if err != nil {
		t.Fatal(err)
	}
	active.Fields = append(active.Fields, Field{ID: "links", Name: "Related work", Type: "relation"})
	active = call(t, s, "bases.save", active).(*Base)
	parent := rec(t, s, active, "Milestone", 0)
	task := call(t, s, "records.save", Record{BaseID: active.ID, ParentID: parent.ID, Title: "Active task", Kind: "task", Status: "backlog", Priority: "normal", Assignees: []string{"reviewer"}, Fields: map[string]any{"links": []string{r.ID}}}).(*Record)
	call(t, s, "dependencies.save", Dependency{From: r.ID, To: parent.ID})
	// Routine assignments stay quiet. Seed project notices to exercise scope.
	if err := s.Store.Write(admin, func(tx *Tx) error {
		for _, id := range []string{r.BaseID, active.ID} {
			if e := tx.notice(admin.ID, id, "New assignment", "Check the assignment."); e != nil {
				return e
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	setGuildPause(t, s, r.BaseID, true)
	view, err := s.GuildView(admin)
	if err != nil {
		t.Fatal(err)
	}
	var jobs []struct {
		RecordID, ProjectID string
		QueuePosition       int
	}
	if json.Unmarshal(mustJSON(view["jobs"]), &jobs) != nil || len(jobs) != 1 || jobs[0].RecordID != task.ID || jobs[0].ProjectID != active.ID || jobs[0].QueuePosition != 1 {
		t.Fatalf("paused work polluted the queue: %+v", jobs)
	}
	if notices := view["notifications"].([]GuildNotice); len(notices) != 1 || notices[0].ProjectID != active.ID {
		t.Fatal("expected only the active assignment notification")
	}
	claim := claimPauseTask(t, s)
	if claim["projectId"] != active.ID || !strings.Contains(claim["instructions"].(string), pausedAgentInstructions) {
		t.Fatal("paused assignment prevented active work or lacked pause guidance")
	}
	var context struct {
		PausedProjects     map[string]string
		PausedPrerequisite bool
	}
	prompt := claim["prompt"].(string)
	if json.Unmarshal([]byte(prompt), &context) != nil || !context.PausedPrerequisite || context.PausedProjects["TST"] != "Test project" || strings.Contains(prompt, r.Title) || strings.Contains(prompt, r.ID) || !strings.Contains(prompt, task.Title) {
		t.Fatal("missing pause metadata or exposed a paused task", prompt)
	}
	if err = s.GuildEvent(admin.ID, "worker", codex.Event{ID: claim["id"].(string), Lease: claim["lease"].(string), Type: "result", Text: "Independent review", Outcome: "complete"}); err != nil {
		t.Fatal(err)
	}
	if work, err := s.GuildClaim(admin.ID, "worker", "byos"); err != nil || work != nil {
		t.Fatal("leased the paused assignment", err)
	}
	if job := pauseQueueJob(t, s, "writer"); job.State != "queued" || job.Turns != 0 {
		t.Fatal("modified an unattempted job")
	}
	setGuildPause(t, s, r.BaseID, false)
	if job := claimPauseTask(t, s); job["id"] != first.ID || strings.Contains(job["prompt"].(string), "pausedProjects") {
		t.Fatal("expected original queue after resume")
	}
}

func TestGuildPausePreservesReview(t *testing.T) {
	s, r := pauseGuildFixture(t)
	claim := claimPauseTask(t, s)
	if err := s.GuildEvent(admin.ID, "worker", codex.Event{ID: claim["id"].(string), Lease: claim["lease"].(string), Type: "result", Text: "Result pending approval", Outcome: "complete"}); err != nil {
		t.Fatal(err)
	}
	j := pauseQueueJob(t, s, "writer")
	setGuildPause(t, s, r.BaseID, true)
	action := GuildAction{ID: j.ID, Action: "approve"}
	if _, err := s.GuildAction(admin, "job", action); err == nil {
		t.Fatal("approved paused work")
	}
	setGuildPause(t, s, r.BaseID, false)
	if _, err := s.GuildAction(admin, "job", action); err != nil {
		t.Fatal(err)
	}
	if detail(t, s, r.ID).Status != "done" {
		t.Fatal("lost review after resume")
	}
}

func TestGuildPausePromptScope(t *testing.T) {
	s, visible, private, member, _ := accessFixture(t)
	active := rec(t, s, visible, "Active", 1)
	hidden := rec(t, s, private, "Secret", 1)
	call(t, s, "dependencies.save", Dependency{From: hidden.ID, To: active.ID})
	setGuildPause(t, s, private.ID, true)
	if err := s.Store.Read(func(tx *Tx) error {
		if state := tx.pausedAgentContext(member, active.ID); len(state) != 0 {
			t.Fatal("private pause leaked", state)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestGuildPauseChat(t *testing.T) {
	s, r := pauseGuildFixture(t)
	setGuildPause(t, s, r.BaseID, true)
	if _, err := s.GuildAction(admin, "chat", GuildAction{Text: "Plan next week"}); err != nil {
		t.Fatal(err)
	}
	claim, err := s.GuildClaim(admin.ID, "worker", "byos")
	if err != nil || claim["kind"] != "chat" {
		t.Fatal("missing chat", err)
	}
	prompt := claim["prompt"].(string)
	if prompt != "Plan next week" || strings.Contains(claim["instructions"].(string), "Test project") {
		t.Fatal("Dawn should only load project status through an explicit lookup")
	}
}

func expectQuietGuild(t *testing.T, s *Service) {
	t.Helper()
	view, err := s.GuildView(admin)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"jobs", "decisions", "decisionFollowups", "answeredDecisions", "notifications"} {
		if string(mustJSON(view[k])) != "[]" {
			t.Errorf("unexpected %s: %s", k, mustJSON(view[k]))
		}
	}
	if len(view["jobCounts"].(map[string]map[string]int)["task"]) > 0 {
		t.Error("paused jobs counted")
	}
	checkTaskMetrics(t, s, admin, 60, 0, 0, 0)
	if alert, err := s.NextNotice(); err != nil || alert != nil {
		t.Errorf("unexpected notification delivery %v: %v", alert, err)
	}
	if job, err := s.GuildClaim(admin.ID, "worker", "byos"); err != nil || job != nil {
		t.Errorf("unexpected claim %v: %v", job, err)
	}
}

func TestGuildPauseDecisions(t *testing.T) {
	s, r, x := blockedDecisionFixture(t)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		return tx.notice(admin.ID, "", "Decision needed", "Legacy notification")
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.GuildPreference(admin, "preferences", "", true, GuildPush{}); err != nil {
		t.Fatal(err)
	}
	setGuildPause(t, s, r.BaseID, true)
	expectQuietGuild(t, s)
	if _, err := s.GuildAnswerDecision(admin, x); err == nil {
		t.Fatal("answered a paused decision")
	}
	if _, err := s.GuildAction(admin, "job", GuildAction{ID: x.ID, Action: "retry"}); err == nil {
		t.Fatal("paused retry")
	}
	setGuildPause(t, s, r.BaseID, false)
	if pending, _ := visibleDecisions(t, s, admin); len(pending) != 1 || pending[0].ID != x.ID {
		t.Fatal("lost original decision")
	}
	next, err := s.GuildAnswerDecision(admin, x)
	if err != nil {
		t.Fatal(err)
	}
	setGuildPause(t, s, r.BaseID, true)
	expectQuietGuild(t, s)
	setGuildPause(t, s, r.BaseID, false)
	if pending, answered := visibleDecisions(t, s, admin); len(pending) != 0 || len(answered) != 1 || answered[0].Answer != x.Answer {
		t.Fatal("lost recorded reply")
	}
	if claim := claimQueueTask(t, s); claim["id"] != next.ID {
		t.Fatal("expected the original follow-up job")
	}
}

func TestGuildPauseRecovery(t *testing.T) {
	s, r := queueFixture(t, false)
	waiting := queueJob(t, s, "writer")
	setGuildPause(t, s, r.BaseID, true)
	if _, err := s.GuildAction(admin, "config", GuildAction{Background: true}); err != nil {
		t.Fatal(err)
	}
	if job, err := s.GuildClaim(admin.ID, "worker", "byos"); err != nil || job != nil {
		t.Fatal("recovered a paused assignment when reconnecting", err)
	}
	setGuildPause(t, s, r.BaseID, false)
	if claimQueueTask(t, s)["id"] != waiting.ID {
		t.Fatal("lost waiting assignment")
	}
}
