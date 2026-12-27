package core

import (
	"encoding/json"
	"github.com/cogniloom/dayguild/internal/codex"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func recoveryOptions() GuildClaimOptions {
	return GuildClaimOptions{Parallelism: 4, Autonomy: true, Recovery: "ready"}
}
func recoveryClaim(t *testing.T, s *Service) map[string]any {
	t.Helper()
	v, e := s.GuildClaimWithOptions(admin.ID, "worker", "byos", recoveryOptions())
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func recoveryEvent(t *testing.T, s *Service, c map[string]any, v codex.Event) {
	t.Helper()
	v.ID = c["id"].(string)
	v.Lease = c["lease"].(string)
	if e := s.GuildEvent(admin.ID, "worker", v); e != nil {
		t.Fatal(e)
	}
}
func receipt(t *testing.T, s *Service, verdict string) codex.ReceiptResult {
	t.Helper()
	q := recoveryClaim(t, s)
	checks, ok := q["receiptChecks"].([]codex.ReceiptCheck)
	if !ok || len(checks) != 1 || len(q) != 1 {
		t.Fatalf("expected a single non-executing check: %v", q)
	}
	return codex.ReceiptResult{ReceiptCheck: checks[0], Verdict: verdict}
}
func applyReceipt(t *testing.T, s *Service, r codex.ReceiptResult) {
	t.Helper()
	if e := s.GuildRecovery(admin.ID, "worker", []codex.ReceiptResult{r}); e != nil {
		t.Fatal(e)
	}
}
func changeRecovery(t *testing.T, s *Service, id string, fn func(*GuildJob)) {
	t.Helper()
	if e := s.Store.Write(admin, func(tx *Tx) error {
		j, e := get[GuildJob](tx, guildRun, id)
		if e != nil {
			return e
		}
		fn(j)
		return tx.put(guildRun, j)
	}); e != nil {
		t.Fatal(e)
	}
}
func due(t *testing.T, s *Service, id string) {
	changeRecovery(t, s, id, func(j *GuildJob) { j.RecoverAt = time.Now().Unix() - 1 })
}
func legacyTimeout(t *testing.T, s *Service) string {
	c := claimQueueTask(t, s)
	recoveryEvent(t, s, c, codex.Event{Type: "error", Uncertain: true, ThreadID: "old", TurnID: "oldturn", Error: "Codex did not respond in time"})
	return c["id"].(string)
}

func TestRecoveryLegacyTimeoutSingleLease(t *testing.T) {
	s, _ := queueFixture(t, true)
	id := legacyTimeout(t, s)
	idleEvidenceWorker(t, s)
	r := receipt(t, s, codex.ReceiptAborted)
	if e := s.GuildRecovery(admin.ID, "wrong", []codex.ReceiptResult{r}); StatusOf(e) != 403 {
		t.Fatal("unpaired worker classified a run", e)
	}
	for _, field := range []string{"turn", "thread", "version"} {
		wrong := r
		switch field {
		case "turn":
			wrong.TurnID = "changed"
		case "thread":
			wrong.ThreadID = "changed"
		case "version":
			wrong.Version++
		}
		applyReceipt(t, s, wrong)
		if readAutonomous(t, s, id).Recovery != "" {
			t.Fatal("stale receipt", field)
		}
	}
	applyReceipt(t, s, r)
	applyReceipt(t, s, r)
	original := readAutonomous(t, s, id)
	if original.RecoveryChecks != 1 || !original.safeFailure() || original.State != "uncertain" || original.Text != "Codex did not respond in time" {
		t.Fatal("source lost or repeated")
	}
	if recoveryClaim(t, s) != nil {
		t.Fatal("ignored backoff")
	}
	due(t, s, id)
	if claimAutonomous(t, s) != nil {
		t.Fatal("old client accepted a retry")
	}
	var wg sync.WaitGroup
	got := make(chan map[string]any, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, e := s.GuildClaimWithOptions(admin.ID, "worker", "byos", recoveryOptions())
			if e != nil {
				t.Error(e)
			} else if v != nil {
				got <- v
			}
		}()
	}
	wg.Wait()
	close(got)
	if len(got) != 1 {
		t.Fatalf("issued %d leases", len(got))
	}
	v := <-got
	if v["id"] == "" || v["id"] == id || v["threadId"] != "" || v["executionAllowed"] != true || !strings.Contains(v["instructions"].(string), "fresh recovery") {
		t.Fatal("invalid replacement", v)
	}
	j := readAutonomous(t, s, v["id"].(string))
	if j.RecoveryFrom != id || j.RecoveryCount != 1 || j.PriorTurns != 1 || j.AgentID != original.AgentID || j.Turns != 1 {
		t.Fatal("lost original scope")
	}
	applyReceipt(t, s, r)
	completeAutonomous(t, s, v, "block", "Waiting for the store receipt.")
	if recoveryClaim(t, s) != nil {
		t.Fatal("replayed superseded attempt")
	}
	if _, err := s.GuildAction(admin, "job", GuildAction{Action: "retry", ID: id}); StatusOf(err) != 409 {
		t.Fatal("stale retry")
	}
}

func TestRecoveryPreservesCoordinatorAndReviewer(t *testing.T) {
	for _, role := range []string{"dawn", "qa", "handoff"} {
		t.Run(role, func(t *testing.T) {
			s, _ := hiringFixture(t, false)
			first := claimAutonomous(t, s)
			switch role {
			case "dawn":
				completeAutonomous(t, s, first, "block", "The source file is missing.")
			case "qa":
				completeAutonomous(t, s, first, "complete", "Draft ready for verification.")
			case "handoff":
				completeAutonomous(t, s, first, "block", "The source file is missing.")
				dawn := recoveryClaim(t, s)
				if dawn == nil {
					t.Fatal("no coordinator")
				}
				j := readAutonomous(t, s, dawn["id"].(string))
				if len(j.HandoffTargets) == 0 {
					t.Fatal("no reviewer")
				}
				recoveryEvent(t, s, dawn, codex.Event{Type: "result", Outcome: "handoff", Handoff: j.HandoffTargets[0], Text: "Review the schedule"})
			}
			c := recoveryClaim(t, s)
			if c == nil {
				t.Fatal("missing initial role")
			}
			recoveryEvent(t, s, c, codex.Event{Type: "result", Outcome: "block", Text: "No usable tools.", ThreadID: "thread", TurnID: "turn"})
			old := readAutonomous(t, s, c["id"].(string))
			if role == "handoff" && (old.HandoffFrom == "" || !old.Coordinated) {
				t.Fatal("expected prior Dawn handoff")
			}
			applyReceipt(t, s, receipt(t, s, codex.ReceiptMissingHost))
			if recoveryClaim(t, s) != nil {
				t.Fatal("coordinator bypassed cooldown")
			}
			due(t, s, old.ID)
			next := recoveryClaim(t, s)
			if next == nil || next["id"] == old.ID || next["threadId"] != "" {
				t.Fatal("no fresh attempt", next)
			}
			job := readAutonomous(t, s, next["id"].(string))
			if job.AutonomyRole != old.AutonomyRole || job.AutonomyFrom != old.AutonomyFrom || job.HandoffFrom != old.HandoffFrom || job.Coordinated != old.Coordinated || job.PriorTurns != old.PriorTurns+old.Turns || job.AgentID != old.AgentID || job.RequireReview != old.RequireReview {
				t.Fatal("changed roles or budget")
			}
			if role == "qa" && (next["reviewOnly"] != true || next["humanApproval"] != nil || !strings.Contains(next["prompt"].(string), "Draft ready")) {
				t.Fatal("QA authority changed")
			}
			if role == "dawn" && !strings.Contains(next["instructions"].(string), "You are Dawn coordinating") {
				t.Fatal("lost Dawn context")
			}
			if role == "handoff" && !strings.Contains(next["prompt"].(string), "Review the schedule") {
				t.Fatal("handoff lost")
			}
		})
	}
}

func TestRecoveryLimitsAndPreflight(t *testing.T) {
	s, _ := queueFixture(t, true)
	broken := recoveryOptions()
	broken.Recovery = "unavailable"
	if v, e := s.GuildClaimWithOptions(admin.ID, "worker", "byos", broken); v != nil || e != nil {
		t.Fatal("invalid runtime claimed work")
	}
	if j := queueJob(t, s, "writer"); j.Turns != 0 || j.State != "queued" {
		t.Fatal("consumed a turn")
	}
	for i := 0; i <= len(recoveryDelay); i++ {
		v := recoveryClaim(t, s)
		if v == nil || v["recoveryEnabled"] != true {
			t.Fatal("no claim", i)
		}
		recoveryEvent(t, s, v, codex.Event{Type: "error", Error: "server unavailable", RuntimeFailure: true})
		j := readAutonomous(t, s, v["id"].(string))
		if j.RecoveryCount != i || j.PriorTurns != i {
			t.Fatal("reset budget")
		}
		if i == len(recoveryDelay) {
			if j.Recovery != recoveryLimit || j.RecoverAt != 0 {
				t.Fatal("limit not visible")
			}
			break
		}
		if !j.safeFailure() || j.RecoverAt < time.Now().Unix()+recoveryDelay[i]-2 || recoveryClaim(t, s) != nil {
			t.Fatal("missing delay")
		}
		due(t, s, j.ID)
	}
	if recoveryClaim(t, s) != nil {
		t.Fatal("retry storm")
	}
}

func TestRecoveryLeaseFencing(t *testing.T) {
	for _, boundary := range []string{"before", "acknowledged", "tool", "question", "cancel", "pause"} {
		t.Run(boundary, func(t *testing.T) {
			s, r := queueFixture(t, true)
			v := recoveryClaim(t, s)
			id := v["id"].(string)
			switch boundary {
			case "acknowledged":
				recoveryEvent(t, s, v, codex.Event{Type: "progress", ThreadID: "thread"})
			case "tool":
				recoveryEvent(t, s, v, codex.Event{Type: "progress", ThreadID: "thread", TurnID: "turn", Activity: &codex.Activity{Items: []codex.ActivityItem{{Type: "commandExecution"}}}})
			case "question":
				recoveryEvent(t, s, v, codex.Event{Type: "progress", Interactive: true, ThreadID: "thread", TurnID: "turn", Question: &codex.Question{RequestID: "q", Questions: []codex.PromptQuestion{{ID: "q", Question: datesReason + "Which day?"}}}})
			case "cancel":
				if _, e := s.GuildAction(admin, "job", GuildAction{ID: id, Action: "cancel"}); e != nil {
					t.Fatal(e)
				}
			case "pause":
				setGuildPause(t, s, r.BaseID, true)
				setGuildPause(t, s, r.BaseID, false)
			}
			changeRecovery(t, s, id, func(j *GuildJob) { j.Until = 1 })
			if err := s.ExpireGuildLeases(); err != nil {
				t.Fatal(err)
			}
			if e := s.GuildEvent(admin.ID, "worker", codex.Event{ID: id, Lease: v["lease"].(string), Type: "progress", ThreadID: "late"}); StatusOf(e) != 409 {
				t.Fatal("accepted obsolete lease")
			}
			j := readAutonomous(t, s, id)
			if j.safeFailure() != (boundary == "before") {
				t.Fatal("incorrect boundary", j.State, j.Recovery)
			}
			due(t, s, id)
			if (recoveryClaim(t, s) != nil) != (boundary == "before") {
				t.Fatal("unsafe or missing retry")
			}
		})
	}
}

func TestRecoveryRefusesChangedAndAmbiguousWork(t *testing.T) {
	for _, reason := range []string{"access", "budget", "paused", "version", "token", "memory", "owner", "question", "decision", "reply", "hire", "actions", "quota", "cancel", "unpair", "missing", "other", "autonomy"} {
		t.Run(reason, func(t *testing.T) {
			s, r := queueFixture(t, true)
			id := legacyTimeout(t, s)
			result := receipt(t, s, codex.ReceiptAborted)
			if reason == "missing" {
				result.Verdict = codex.ReceiptUnknown
			}
			if reason == "other" {
				result.Verdict = codex.ReceiptOther
			}
			applyReceipt(t, s, result)
			due(t, s, id)
			switch reason {
			case "autonomy":
				if parallelClaim(t, s, 4) != nil {
					t.Fatal("opt out ignored")
				}
				return
			case "paused":
				setGuildPause(t, s, r.BaseID, true)
			case "version":
				r.Title = "Revised"
				call(t, s, "records.save", r)
			case "cancel":
				if _, err := s.GuildAction(admin, "job", GuildAction{ID: id, Action: "cancel"}); err != nil {
					t.Fatal(err)
				}
			case "missing":
				for i := 1; i < 3; i++ {
					applyReceipt(t, s, receipt(t, s, codex.ReceiptUnknown))
					due(t, s, id)
				}
			case "quota", "memory", "access", "unpair":
				if err := s.Store.Write(admin, func(tx *Tx) error {
					a := tx.personal(admin.ID)
					switch reason {
					case "quota":
						a.Config.RateLimits = json.RawMessage(`{"primary":{"usedPercent":100}}`)
					case "memory":
						a.MemoryGeneration = "new"
					case "access":
						a.Config.Background = false
					case "unpair":
						a.WorkerHash = HashToken("another")
					}
					return tx.put(guildPrivate, a)
				}); err != nil {
					t.Fatal(err)
				}
				if reason == "unpair" {
					if v, e := s.GuildClaimWithOptions(admin.ID, "another", "byos", recoveryOptions()); e != nil || v != nil {
						t.Fatal("transferred permission", v, e)
					}
					return
				}
			default:
				changeRecovery(t, s, id, func(j *GuildJob) {
					switch reason {
					case "owner":
						j.Owner = "other"
					case "token":
						j.TokenScope = "scope"
					case "budget":
						j.PriorTurns = 7
					case "reply":
						j.LiveReplies = []guildDecisionReply{{Unconfirmed: true}}
					case "question":
						j.Question = &codex.Question{}
					case "decision":
						j.Decision = &guildDecisionReply{}
					case "hire":
						j.Hire = &GuildHireProposal{}
					case "actions":
						j.Activity = &codex.Activity{Items: []codex.ActivityItem{{Type: "commandExecution"}}}
					}
				})
			}
			if got := recoveryClaim(t, s); got != nil {
				t.Fatalf("unsafe replay %v", got)
			}
		})
	}
}

// Simulate process loss with separate SQLite instances at each boundary.
func TestRecoveryReopen(t *testing.T) {
	reopen := func(s *Service) *Service {
		path := filepath.Join(t.TempDir(), "recovered.db")
		if err := s.Store.Backup(path); err != nil {
			t.Fatal(err)
		}
		st, err := NewStore(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		st.guild = s.Store.guild
		return &Service{Store: st}
	}
	s, r := queueFixture(t, true)
	c := recoveryClaim(t, s)
	recoveryEvent(t, s, c, codex.Event{Type: "progress", ThreadID: "thread", TurnID: "turn"})
	changeRecovery(t, s, c["id"].(string), func(j *GuildJob) { j.Until = 1 })
	s = reopen(s)
	result := receipt(t, s, codex.ReceiptAborted)
	s = reopen(s)
	applyReceipt(t, s, result)
	due(t, s, result.ID)
	call(t, s, "records.save", Record{BaseID: r.BaseID, Title: "Later assignment", Kind: "task", Status: "backlog", Priority: "normal", Assignees: []string{"reviewer"}})
	s = reopen(s)
	got := recoveryClaim(t, s)
	j := readAutonomous(t, s, got["id"].(string))
	if j.RecoveryFrom != result.ID || j.RecoveryCount != 1 {
		t.Fatal("recovery disappeared or lost its order")
	}
	s = reopen(s)
	applyReceipt(t, s, result)
	if recoveryClaim(t, s) != nil {
		t.Fatal("reopened lease duplicated or same project overlapped")
	}
	recoveryEvent(t, s, got, codex.Event{Type: "result", Outcome: "block", Text: "Need receipt"})
	if recoveryClaim(t, s) == nil {
		t.Fatal("ordinary queued task was lost")
	}
}

func TestRecoveryUnknownBlocksCoordination(t *testing.T) {
	s, _ := hiringFixture(t, false)
	v := recoveryClaim(t, s)
	recoveryEvent(t, s, v, codex.Event{Type: "result", Outcome: "block", Text: "The helper did not start.", ThreadID: "thread", TurnID: "turn"})
	for range 3 {
		result := receipt(t, s, codex.ReceiptUnknown)
		applyReceipt(t, s, result)
		due(t, s, result.ID)
	}
	if recoveryClaim(t, s) != nil || claimAutonomous(t, s) != nil {
		t.Fatal("missing proof bypassed via another role")
	}
}
