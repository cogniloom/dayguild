package core

import (
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

func waitingAccess(r *Record) guildVerification {
	return guildVerification{Key: r.Key, Version: r.Version, State: "waiting", Text: "The matching export is unavailable.", Action: "Connect Acme Analytics access."}
}

func blockerWorkflowFixture(t *testing.T, shared bool) (*Service, *Record, *Record) {
	t.Helper()
	s, r := hiringFixture(t, false)
	setRoutingFixture(t, s, true)
	setHiringDelegation(t, s, true, 0)
	idleBlock(t, s)
	var other *Record
	if shared {
		other = parallelProject(t, s, "BBB")
		idleBlock(t, s)
	}
	for _, row := range []*Record{r, other} {
		if row == nil {
			continue
		}
		brief := runnerClaim(t, s, "worker", idleOptions(), "chat")
		if brief["projectId"] != row.BaseID {
			t.Fatal("wrong brief scope")
		}
		recoveryEvent(t, s, brief, codex.Event{Type: "result", Text: "Private research."})
	}
	for _, row := range []*Record{r, other} {
		if row == nil {
			continue
		}
		qa := runnerClaim(t, s, "worker", idleOptions(), "chat")
		if qa["projectId"] != row.BaseID {
			t.Fatal("wrong verification scope")
		}
		sendVerification(t, s, qa, waitingAccess(row))
	}
	return s, r, other
}

func scanClaim(t *testing.T, s *Service) map[string]any {
	t.Helper()
	c := runnerClaim(t, s, "worker", idleOptions(), "chat")
	j := readAutonomous(t, s, c["id"].(string))
	if len(j.BlockerInputs) == 0 || j.AgentID != "writer" || c["reviewOnly"] != true || c["executionAllowed"] != nil ||
		c["humanApproval"] != nil || c["threadId"] != "" || c["workspaceSourceId"] != nil || c["recordId"] != nil {
		t.Fatalf("bad scan lease %q %q", j.Kind, j.AgentID)
	}
	if actor, err := s.GuildMCPActor(c["chatMcpToken"].(string)); err != nil || actor.GuildMCPWritable() {
		t.Fatal("expected scoped read-only tools", err)
	}
	return c
}

func TestBlockerWorkflowSharedLookupIndependentAcceptance(t *testing.T) {
	s, r, other := blockerWorkflowFixture(t, true)
	rows := readAttention(t, s, admin, 2)
	for _, row := range rows {
		b := row.Blocker
		if b == nil || b.Human || b.Group == "" || b.Group != rows[0].Blocker.Group || len(b.Related) != 1 || b.Related[0] == row.Key {
			t.Fatalf("missing shared dependency %+v", b)
		}
	}
	before := s.Store.Revision()
	c := scanClaim(t, s)
	j := readAutonomous(t, s, c["id"].(string))
	if len(j.BlockerInputs) != 2 || len(j.BriefTargets) != 1 || strings.Contains(c["prompt"].(string), other.Key) || c["projectId"] != r.BaseID {
		t.Fatal("lookup leaked scope or duplicated work")
	}
	runnerClaim(t, s, "worker", idleOptions(), "")
	finding := verifiedFixture(r)
	finding.Text = "Private specialist observed the matching export."
	sendVerification(t, s, c, finding)
	if before != s.Store.Revision() {
		t.Fatal("specialist modified shared work")
	}
	readAttention(t, s, admin, 2)
	seen := map[string]bool{}
	for range 2 {
		qa := runnerClaim(t, s, "worker", idleOptions(), "chat")
		check := readAutonomous(t, s, qa["id"].(string))
		if !check.BlockerReview || check.VerificationOf != j.ID || seen[check.ProjectID] || qa["reviewOnly"] != true || qa["threadId"] != "" || strings.Contains(qa["prompt"].(string), "specialist observed") ||
			strings.Contains(qa["prompt"].(string), finding.Reference) {
			t.Fatal("not an independent check")
		}
		seen[check.ProjectID] = true
		if check.ProjectID == r.BaseID {
			if strings.Contains(qa["prompt"].(string), other.Key) {
				t.Fatal("leaked sibling issue")
			}
			sendVerification(t, s, qa, verifiedFixture(r))
		} else {
			if check.ProjectID != other.BaseID || strings.Contains(qa["prompt"].(string), r.Key) {
				t.Fatal("leaked lead issue")
			}
			gap := waitingAccess(other)
			gap.Text = "The second project still needs matching dates."
			sendVerification(t, s, qa, gap)
		}
	}
	runnerClaim(t, s, "worker", idleOptions(), "")
	row := readAttention(t, s, admin, 1)[0]
	if row.Key != other.Key || row.Blocker == nil || row.Blocker.Group != "" || !strings.Contains(row.Blocker.Finding, "second project") || row.AdditionalChecks != 1 {
		t.Fatalf("wrong remaining issue %+v %+v", row, row.Blocker)
	}
}

func TestBlockerWorkflowMaterialEvidenceOnly(t *testing.T) {
	s, r, _ := blockerWorkflowFixture(t, false)
	c := scanClaim(t, s)
	sendVerification(t, s, c, waitingAccess(r))
	runnerClaim(t, s, "worker", idleOptions(), "")
	call(t, s, "comments.create", evidenceCommentInput(r, "Any update?"))
	runnerClaim(t, s, "worker", idleOptions(), "")
	call(t, s, "comments.create", evidenceCommentInput(r, "Receipt https://example.com/exports/177"))
	next := scanClaim(t, s)
	if !strings.Contains(next["prompt"].(string), "exports/177") {
		t.Fatal("missing new evidence")
	}
	sendVerification(t, s, next, verifiedFixture(r))
	qa := runnerClaim(t, s, "worker", idleOptions(), "chat")
	sendVerification(t, s, qa, verifiedFixture(r))
	readAttention(t, s, admin, 0)
	runnerClaim(t, s, "worker", idleOptions(), "")
}

func TestBlockerWorkflowFailClosed(t *testing.T) {
	for _, mode := range []string{"hold", "stale", "unproven", "revoked", "invalid QA", "disabled", "last turn"} {
		t.Run(mode, func(t *testing.T) {
			s, r, _ := blockerWorkflowFixture(t, false)
			if mode == "disabled" {
				setRoutingFixture(t, s, false)
			} else if mode == "last turn" {
				row := readAttention(t, s, admin, 1)[0]
				changeRecovery(t, s, row.ID, func(j *GuildJob) { j.PriorTurns = 8 - j.Turns })
				// The new source version can still receive a private project
				// summary. No specialist scan or acceptance may follow.
				completeProjectBrief(t, s, "worker", idleOptions())
			} else {
				c := scanClaim(t, s)
				event := verificationEvent(verifiedFixture(r))
				switch mode {
				case "hold":
					call(t, s, "comments.create", evidenceCommentInput(r, "Do not review the export."))
				case "stale":
					call(t, s, "comments.create", evidenceCommentInput(r, "Correction to the dates."))
				case "unproven":
					event.Activity = nil
				case "revoked":
					setHiringDelegation(t, s, false, 1)
				case "invalid QA":
					recoveryEvent(t, s, c, event)
					c = runnerClaim(t, s, "worker", idleOptions(), "chat")
					event.Activity = nil
				}
				if mode != "revoked" {
					recoveryEvent(t, s, c, event)
				}
				if j := readAutonomous(t, s, c["id"].(string)); j.State == "done" {
					t.Fatal("accepted invalid finding")
				}
			}
			runnerClaim(t, s, "worker", idleOptions(), "")
			if err := s.Store.Read(func(tx *Tx) error {
				row, err := get[Record](tx, "record", r.ID)
				if err != nil || tx.closedTask(row) {
					t.Fatal("closed task")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestBlockerWorkflowGroupDoesNotStrandPeer(t *testing.T) {
	for _, mode := range []string{"waiting", "failed", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			s, r, other := blockerWorkflowFixture(t, true)
			lead := scanClaim(t, s)
			switch mode {
			case "waiting":
				v := waitingAccess(r)
				v.Text = "A current authentication challenge prevents access."
				v.Action = "Sign in to Acme."
				sendVerification(t, s, lead, v)
				for _, row := range readAttention(t, s, admin, 2) {
					if row.Key == r.Key && (row.Blocker == nil || !row.Blocker.Human || row.Blocker.Request != v.Action || row.Verification.Action == v.Action || row.Blocker.Group != "") {
						t.Fatal("specialist action missing or altered prior verification")
					}
				}
			case "failed":
				recoveryEvent(t, s, lead, codex.Event{Type: "error", Error: "No result."})
			case "cancelled":
				call(t, s, "comments.create", evidenceCommentInput(r, "Do not inspect this project."))
				sendVerification(t, s, lead, verifiedFixture(r))
			}
			next := scanClaim(t, s)
			if next["projectId"] != other.BaseID || strings.Contains(next["prompt"].(string), r.Key) {
				t.Fatal("peer did not get its own investigation")
			}
			sendVerification(t, s, next, waitingAccess(other))
			runnerClaim(t, s, "worker", idleOptions(), "")
			readAttention(t, s, admin, 2)
		})
	}
}

func TestBlockerWorkflowNoSpendOnEvictionOrDates(t *testing.T) {
	s, r, _ := blockerWorkflowFixture(t, false)
	sendVerification(t, s, scanClaim(t, s), waitingAccess(r))
	call(t, s, "comments.create", evidenceCommentInput(r, "Export https://example.com/exports/177"))
	sendVerification(t, s, scanClaim(t, s), waitingAccess(r))
	for _, body := range []string{"Status 2026-12-31", "See LONG-1234", "See https://example.com/home", "Any updates?", "Export https://example.com/exports/177"} {
		call(t, s, "comments.create", evidenceCommentInput(r, body))
		runnerClaim(t, s, "worker", idleOptions(), "")
	}
	row := readAttention(t, s, admin, 1)[0]
	call(t, s, "comments.create", map[string]any{"recordId": r.ID, "body": "Please continue with the confirmed date.", "attention": attentionComment{row.ID, row.Version, r.Version}})
	task := runnerClaim(t, s, "worker", idleOptions(), "task")
	if j := readAutonomous(t, s, task["id"].(string)); j.EvidenceFrom != row.ID {
		t.Fatal("lost direct member update")
	}
}

func TestBlockerWorkflowAfterHandoff(t *testing.T) {
	s, r, src := coordinationBlock(t, "Check the matching receipt.")
	if err := transferBlock(s, src, "inspector"); err != nil {
		t.Fatal(err)
	}
	r = &detail(t, s, r.ID).Record
	c := runnerClaim(t, s, "worker", idleOptions(), "chat")
	j := readAutonomous(t, s, c["id"].(string))
	if len(j.BlockerInputs) != 1 || j.AgentID != "inspector" || c["reviewOnly"] != true || !strings.Contains(c["prompt"].(string), "Inspector") {
		t.Fatal("not routed to the specialist")
	}
	sendVerification(t, s, c, verifiedFixture(r))
	qa := runnerClaim(t, s, "worker", idleOptions(), "chat")
	if strings.Contains(qa["prompt"].(string), "Inspector") {
		t.Fatal("QA inherited the specialist")
	}
	sendVerification(t, s, qa, verifiedFixture(r))
	readAttention(t, s, admin, 0)
}

func TestBlockerWorkflowWaitingCheckout(t *testing.T) {
	f := checkoutReviewFixture(t, "blocked")
	c := f.claim(t)
	e := f.event()
	e.Outcome, e.Text = "block", "The provider reports are missing. Check the original receipts."
	recoveryEvent(t, f.s, c, e)
	scan := runnerClaim(t, f.s, "worker", f.proof(), "chat")
	if j := readAutonomous(t, f.s, scan["id"].(string)); len(j.BlockerInputs) != 1 || scan["reviewOnly"] != true || scan["checkoutDigest"] != nil {
		t.Fatal("did not investigate the evidence gap after a checkout review")
	}
	sendVerification(t, f.s, scan, verifiedFixture(f.r))
	qa := runnerClaim(t, f.s, "worker", f.proof(), "chat")
	if j := readAutonomous(t, f.s, qa["id"].(string)); !j.BlockerReview || j.PriorTurns != f.src.PriorTurns+f.src.Turns+1 {
		t.Fatal("lost charge or checkout binding")
	}
	sendVerification(t, f.s, qa, verifiedFixture(f.r))
	readAttention(t, f.s, admin, 0)
	f.unchanged(t)
}

func TestBlockerWorkflowInterruptedReconciliation(t *testing.T) {
	f := checkoutReviewFixture(t, "internal")
	// A private project brief may run first. It cannot grant an independent
	// verdict for a request whose previous side effects are unknown.
	for range 2 {
		c := runnerClaim(t, f.s, "worker", f.o, "chat")
		j := readAutonomous(t, f.s, c["id"].(string))
		if len(j.BlockerInputs) == 0 {
			if j.VerificationOf != "" {
				t.Fatal("unexpected QA before investigation")
			}
			recoveryEvent(t, f.s, c, codex.Event{Type: "result", Text: "Existing effects are unknown."})
			continue
		}
		prompt := c["prompt"].(string)
		if !strings.Contains(prompt, `"interrupted":true`) || strings.Contains(prompt, "Private coordination request.") || strings.Contains(prompt, "private activity") || c["threadId"] != "" || c["executionAllowed"] != nil || c["reviewOnly"] != true {
			t.Fatal("inherited the interrupted turn")
		}
		sendVerification(t, f.s, c, waitingAccess(f.r))
		f.unchanged(t)
		runnerClaim(t, f.s, "worker", f.o, "")
		return
	}
	t.Fatal("no reconciliation")
}

func TestBlockerWorkflowEarlierLookupCannotOverrideCheckout(t *testing.T) {
	f := checkoutReviewFixture(t, "blocked")
	brief := runnerClaim(t, f.s, "worker", f.o, "chat")
	recoveryEvent(t, f.s, brief, codex.Event{Type: "result", Text: "Private research."})
	initial := runnerClaim(t, f.s, "worker", f.o, "chat")
	sendVerification(t, f.s, initial, waitingAccess(f.r))
	scan := runnerClaim(t, f.s, "worker", f.o, "chat")
	if len(readAutonomous(t, f.s, scan["id"].(string)).BlockerInputs) == 0 {
		t.Fatal("expected investigation")
	}
	sendVerification(t, f.s, scan, verifiedFixture(f.r))
	c := runnerClaim(t, f.s, "worker", f.proof(), "task")
	e := f.event()
	e.Outcome, e.Text = "block", "Physical inspection is required for the exact revision."
	recoveryEvent(t, f.s, c, e)
	row := readAttention(t, f.s, admin, 1)[0]
	if row.Blocker == nil || !row.Blocker.Human || row.Blocker.Kind != "external" {
		t.Fatalf("old lookup superseded current QA %#v %#v %q", row.Blocker, row.Verification, row.CheckoutCycle)
	}
	runnerClaim(t, f.s, "worker", f.proof(), "")
	f.unchanged(t)
}
