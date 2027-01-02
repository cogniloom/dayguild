package core

import (
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

func projectStatusSample(t *testing.T, s *Service, r *Record, token string) dawnIssue {
	t.Helper()
	var result any
	var err error
	if token != "" {
		result, err = s.GuildChatMCP(token, true, "TST", r.Key)
	} else {
		err = s.Store.Read(func(tx *Tx) error {
			j := newGuildJob(admin.ID, "chat")
			j.AgentMCP = true
			j.MemoryGeneration = tx.personal(admin.ID).MemoryGeneration
			result, err = tx.dawnLookup(admin, j, "TST", r.Key)
			return err
		})
	}
	if err != nil {
		t.Fatal(err)
	}
	snapshot := result.(dawnLookupResult)
	if token != "" && (s.TenantID == "" || snapshot.TenantID != s.TenantID || snapshot.Revision != s.Store.Revision()) {
		t.Fatalf("wrong workspace identity %s, revision %d", snapshot.TenantID, snapshot.Revision)
	}
	if len(snapshot.Projects) != 1 || snapshot.Projects[0].BaseID != r.BaseID || len(snapshot.Projects[0].Sample) == 0 {
		t.Fatal("wrong project scope")
	}
	row := snapshot.Projects[0].Sample[0]
	if row.Key != r.Key || row.ID != r.ID || row.Version != r.Version {
		t.Fatalf("wrong record identity or version %s v%d", row.Key, row.Version)
	}
	body := string(mustJSON(row))
	for _, marker := range []string{"private-", "Only you:", "Restore the test log", "Acme Analytics", "matching export", "worker@example.org"} {
		if strings.Contains(body, marker) {
			t.Fatalf("private content in project status (%s)", marker)
		}
	}
	return row
}

func TestProjectStatusDiagnosticsDeliveryAndFailure(t *testing.T) {
	s, r := hiringFixture(t, false)
	s.TenantID = "alpha"
	c := runnerClaim(t, s, "worker", idleOptions(), "task")
	token := c["chatMcpToken"].(string)
	want := func(phase, need string) {
		t.Helper()
		row := projectStatusSample(t, s, r, token)
		if row.MemberRunPhase != phase || row.MemberRunNeeds != need || row.MemberRunReason != "" {
			t.Fatalf("expected %q / %q, got %+v", phase, need, row)
		}
		if strings.Contains(string(mustJSON(row)), c["lease"].(string)) || strings.Contains(string(mustJSON(row)), c["id"].(string)) {
			t.Fatal("private assignment identifier or lease leaked")
		}
	}
	want("reserved", "worker confirmation")
	recoveryEvent(t, s, c, codex.Event{Type: "heartbeat"})
	want("reserved", "worker confirmation")
	recoveryEvent(t, s, c, codex.Event{Type: "received"})
	want("received", "Codex readiness")
	recoveryEvent(t, s, c, codex.Event{Type: "progress", ThreadID: "private-thread"})
	want("ready", "turn start")
	recoveryEvent(t, s, c, codex.Event{Type: "progress", ThreadID: "private-thread", TurnID: "private-turn"})
	want("started", "")
	recoveryEvent(t, s, c, codex.Event{Type: "progress", Activity: &codex.Activity{Items: []codex.ActivityItem{
		{ID: "private-tool", Label: "private-tool-label", Type: "commandExecution", Status: "completed"},
	}}})
	want("tools completed", "")
	recoveryEvent(t, s, c, codex.Event{Type: "error", Error: "private-error worker@example.org"})
	if _, err := s.GuildChatMCP(token, true, "TST", r.Key); err == nil {
		t.Fatal("expired lease could still read member diagnostics")
	}
	row := projectStatusSample(t, s, r, "")
	if row.MemberRun != "failed" || row.MemberRunReason != "Tools ran without a confirmed task outcome" || row.MemberQAReceipt || row.Blocker != "" {
		t.Fatalf("wrong failure diagnosis %+v", row)
	}
}

func TestProjectStatusDiagnosticsScanAndIndependentQA(t *testing.T) {
	s, r, _ := blockerWorkflowFixture(t, false)
	s.TenantID = "alpha"
	scan := scanClaim(t, s)
	if row := projectStatusSample(t, s, r, scan["chatMcpToken"].(string)); row.MemberScanState != "running" || row.MemberQAState != "waiting" || row.MemberQAReceipt {
		t.Fatalf("lost distinction between earlier QA and the current lookup %+v", row)
	}
	sendVerification(t, s, scan, verifiedFixture(r))
	if row := projectStatusSample(t, s, r, ""); row.MemberScanState != "needs QA" || row.MemberQAReceipt {
		t.Fatalf("specialist verification cannot close a task %+v", row)
	}
	qa := runnerClaim(t, s, "worker", idleOptions(), "chat")
	if row := projectStatusSample(t, s, r, qa["chatMcpToken"].(string)); row.MemberQAState != "running" || row.MemberScanState != "" {
		t.Fatalf("latest QA hidden by specialist check %+v", row)
	}
	sendVerification(t, s, qa, verifiedFixture(r))
	finished := *r
	finished.Version++
	if row := projectStatusSample(t, s, &finished, ""); row.MemberQAState != "verified" || !row.MemberQAReceipt || row.MemberRun != "done" {
		t.Fatalf("missing current closure receipt %+v", row)
	}
}

func TestProjectStatusDiagnosticsReviewBindings(t *testing.T) {
	s, r := hiringFixture(t, false)
	setRoutingFixture(t, s, true)
	setHiringDelegation(t, s, true, 0)
	stopped := idleBlock(t, s)
	qa := verificationClaim(t, s)
	v := waitingAccess(r)
	v.Text = "private-verdict"
	sendVerification(t, s, qa, v)
	if row := projectStatusSample(t, s, r, ""); row.MemberQAState != "waiting" || row.Blocker == "" {
		t.Fatalf("missing safe task-bound observation %+v", row)
	}
	if err := s.Store.Write(admin, func(tx *Tx) error {
		// Invalidate the check's evidence without requesting a new run.
		return tx.put("comment", &Comment{RecordID: r.ID, AuthorID: admin.ID, Body: "Changed review input."})
	}); err != nil {
		t.Fatal(err)
	}
	if got := projectStatusSample(t, s, r, "").MemberQAState; got != "stale" {
		t.Fatalf("review remained current after evidence changed: %q", got)
	}
	setHiringDelegation(t, s, false, 1)
	if got := projectStatusSample(t, s, r, "").MemberQAState; got != "" {
		t.Fatalf("revoked delegation still exposed %q", got)
	}
	changeRecovery(t, s, stopped.ID, func(j *GuildJob) { j.Owner = "other" })
	if row := projectStatusSample(t, s, r, ""); row.MemberRun != "" || row.MemberRunReason != "" || row.MemberQAState != "" {
		t.Fatal("another member's prior work was visible")
	}
}

func TestProjectStatusDiagnosticsPrivateReasons(t *testing.T) {
	for _, tt := range []struct{ state, msg, reason string }{
		{"failed", "Codex did not respond in time", "Codex response timed out"},
		{"failed", "Codex did not respond in time private-secret", "The worker failed without a confirmed result"},
		{"blocked", "Next step: private-secret", "The worker reported a blocker"},
		{"uncertain", "Connection lost. Verify the last result before retrying.", "The worker connection ended before confirmation"},
		{"uncertain", "private-secret", "The interrupted run has no confirmed outcome"},
	} {
		var row dawnIssue
		row.memberProgress(&GuildJob{State: tt.state, Text: tt.msg, InternalRequest: "private-control", ThreadID: "private-thread"})
		if row.MemberRunReason != tt.reason || strings.Contains(string(mustJSON(row)), "private-") {
			t.Fatalf("unexpected %s diagnosis %q", tt.state, row.MemberRunReason)
		}
	}
}
