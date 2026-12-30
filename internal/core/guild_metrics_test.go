package core

import (
	"github.com/cogniloom/dayguild/internal/codex"
	"strings"
	"testing"
	"time"
)

func checkTaskMetrics(t *testing.T, s *Service, p Principal, minutes, created, worked, completed int) {
	t.Helper()
	got, err := s.GuildTaskMetrics(p, minutes)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := time.Parse(time.RFC3339Nano, got.AsOf); err != nil || got.Created != created || got.Worked != worked || got.Completed != completed {
		t.Fatalf("got %+v, want created=%d worked=%d completed=%d", got, created, worked, completed)
	}
}

func TestGuildTaskMetricsWorkerLifecycle(t *testing.T) {
	s, _ := queueFixture(t, true)
	checkTaskMetrics(t, s, admin, 1, 1, 0, 0)
	recoveryEvent(t, s, claimQueueTask(t, s), codex.Event{Type: "result", Outcome: "handoff", Handoff: "reviewer", Text: queueResult})
	checkTaskMetrics(t, s, admin, 1, 1, 1, 0)
	completeAutonomous(t, s, claimQueueTask(t, s), "complete", queueResult)
	job := queueJob(t, s, "reviewer")
	if job.LastWorkedAt == "" {
		t.Fatal("worker result did not record work")
	}
	checkTaskMetrics(t, s, admin, 1, 1, 1, 0)
	if _, err := s.GuildAction(admin, "job", GuildAction{ID: job.ID, Action: "approve"}); err != nil {
		t.Fatal(err)
	}
	checkTaskMetrics(t, s, admin, 1, 1, 1, 1)
}

func TestGuildTaskMetricsWaitingAndRetry(t *testing.T) {
	s, _ := queueFixture(t, true)
	claim := claimQueueTask(t, s)
	j := queueJob(t, s, "writer")
	j.LastWorkedAt = time.Now().Add(-4 * time.Minute).UTC().Format(time.RFC3339Nano)
	j.Question = &codex.Question{RequestID: "pending"}
	if err := s.Store.Write(admin, func(tx *Tx) error { return tx.put(guildRun, j) }); err != nil {
		t.Fatal(err)
	}
	if err := s.GuildEvent(admin.ID, "worker", codex.Event{Type: "heartbeat", ID: j.ID, Lease: claim["lease"].(string)}); err != nil {
		t.Fatal(err)
	}
	checkTaskMetrics(t, s, admin, 1, 1, 0, 0)
	checkTaskMetrics(t, s, admin, 5, 1, 1, 0)
	for _, action := range []string{"cancel", "retry"} {
		if _, err := s.GuildAction(admin, "job", GuildAction{ID: j.ID, Action: action}); err != nil {
			t.Fatal(err)
		}
		checkTaskMetrics(t, s, admin, 1, 1, 0, 0)
		checkTaskMetrics(t, s, admin, 5, 1, 1, 0)
	}
	retry := claimQueueTask(t, s)
	checkTaskMetrics(t, s, admin, 1, 1, 0, 0)
	recoveryEvent(t, s, retry, codex.Event{Type: "progress", ThreadID: "fresh", TurnID: "new-turn"})
	checkTaskMetrics(t, s, admin, 1, 1, 1, 0)
}

func TestGuildTaskMetricsLegacyEvidence(t *testing.T) {
	end := time.Now().UTC()
	start := end.Add(-time.Minute)
	j := &GuildJob{Kind: "task", State: "cancelled", Meta: Meta{UpdatedAt: Now()}}
	if j.workedDuring(start, end) {
		t.Fatal("cancellation of an unclaimed task counted as work")
	}
	j.Deadline = end.Unix() - 10 + 920
	if !j.workedDuring(start, end) {
		t.Fatal("a prior claim was lost after cancellation")
	}
	j.Deadline = start.Unix() - 30 + 920
	j.Turns = 1
	j.UpdatedAt = end.Add(-10 * time.Second).Format(time.RFC3339Nano)
	j.State = "done"
	if j.workedDuring(start, end) {
		t.Fatal("approval of a prior result counted as recent work")
	}
	j.State = "review"
	if !j.workedDuring(start, end) {
		t.Fatal("a recent result was lost for a turn started before the window")
	}
	j.State = "answered"
	j.Decision = &guildDecisionReply{AskedAt: start.Add(-time.Nanosecond).Format(time.RFC3339Nano)}
	if j.workedDuring(start, end) {
		t.Fatal("a member's reply counted as Codex work")
	}
}

func TestGuildTaskMetricsDistinctTransitions(t *testing.T) {
	s, b := setup(t)
	b.Statuses = append(b.Statuses, Status{ID: "shipped", Name: "Shipped", Category: "done", Color: "#168665"})
	b = call(t, s, "bases.save", b).(*Base)
	r := rec(t, s, b, "Launch", 2)
	for _, kind := range []string{"bug", "decision", "milestone", "objective"} {
		// Editing something already done should never count as a completion.
		x := call(t, s, "records.save", Record{BaseID: b.ID, Kind: kind, Title: kind, Status: "done", Priority: "normal"}).(*Record)
		x.Status = "shipped"
		call(t, s, "records.save", x)
	}
	checkTaskMetrics(t, s, admin, 1, 2, 0, 0)
	for _, status := range []string{"shipped", "active", "done", "backlog"} {
		r.Status = status
		r = call(t, s, "records.save", r).(*Record)
	}
	// Older than both the audit and run feed caps, still inside the window.
	if err := s.Store.Write(admin, func(tx *Tx) error {
		for range 510 {
			tx.event("unrelated", "workspace", "", nil)
		}
		for range 105 {
			j := assignmentJob(admin.ID, r, "writer")
			j.LastWorkedAt = Now()
			j.State = "done"
			if err := tx.put(guildRun, j); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	checkTaskMetrics(t, s, admin, 1440, 2, 1, 1)
}

func TestGuildTaskMetricsVisibility(t *testing.T) {
	s, b, other, member, iam := accessFixture(t)
	visible, hidden := rec(t, s, b, "Visible", 1), rec(t, s, other, "Hidden", 1)
	for _, r := range []*Record{visible, hidden} {
		r.Status = "done"
		call(t, s, "records.save", r)
	}
	if err := s.Store.Write(admin, func(tx *Tx) error {
		for _, j := range []*GuildJob{assignmentJob(admin.ID, visible, "writer"), assignmentJob(member.ID, hidden, "writer")} {
			j.LastWorkedAt = Now()
			if err := tx.put(guildRun, j); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	checkTaskMetrics(t, s, admin, 15, 2, 1, 2)
	checkTaskMetrics(t, s, member, 15, 1, 0, 1)
	iam.FieldRules = []FieldRule{{ID: "status", Name: "Status", Kind: "record", Field: "status", Effect: "deny", UserID: member.ID, BaseID: b.ID, Actions: []string{"read"}}}
	savePolicy(t, s, iam)
	checkTaskMetrics(t, s, member, 15, 1, 0, 0)
	member.UserVersion++
	if _, err := s.GuildTaskMetrics(member, 15); StatusOf(err) != 401 {
		t.Fatal("stale principal accepted")
	}
	for _, minutes := range []int{0, -1, 1441} {
		if _, err := s.GuildTaskMetrics(admin, minutes); StatusOf(err) != 400 {
			t.Fatal("invalid duration accepted")
		}
	}
}

func BenchmarkGuildTaskMetrics(b *testing.B) {
	s, project := setup(b)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		for i := range 2000 {
			r := &Record{BaseID: project.ID, Kind: "task", Status: "active", Title: "Work item"}
			if err := tx.put("record", r); err != nil {
				return err
			}
			job := assignmentJob(admin.ID, r, "writer")
			job.Text, job.LastWorkedAt, job.State = strings.Repeat("x", 2048), Now(), "review"
			if err := tx.put(guildRun, job); err != nil {
				return err
			}
			if i%2 == 0 {
				tx.event("record.updated", r.ID, r.Title, map[string]any{"before": r, "after": &Record{Status: "done"}})
			}
		}
		return nil
	}); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for range b.N {
		got, err := s.GuildTaskMetrics(admin, 60)
		if err != nil || got.Created != 2000 || got.Worked != 2000 || got.Completed != 1000 {
			b.Fatal(got, err)
		}
	}
}

func TestGuildActiveSessionLease(t *testing.T) {
	const now = int64(12345)
	j := GuildJob{State: "running", Kind: "task", Lease: "valid", Until: now + 30, Deadline: now + 90}
	if !j.activelyWorking(now) || j.activelyWorking(j.Until) {
		t.Fatal("only a current lease should count")
	}
	j.Kind = "chat"
	if !j.activelyWorking(now) {
		t.Fatal("chat counts as a session even without an interactive turn ID")
	}
	for _, edit := range []func(*GuildJob){
		func(job *GuildJob) { job.Deadline = now },
		func(job *GuildJob) { job.Lease = "" },
		func(job *GuildJob) { job.Kind = "login" },
		func(job *GuildJob) { job.State = "queued" },
		func(job *GuildJob) { job.State = "review" },
		func(job *GuildJob) { job.Question = &codex.Question{} },
		func(job *GuildJob) { job.Pending = &codex.Control{Kind: "answer"} },
	} {
		candidate := j
		edit(&candidate)
		if candidate.activelyWorking(now) {
			t.Fatal("counted an idle session")
		}
	}
}
