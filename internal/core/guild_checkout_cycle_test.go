package core

import (
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

const cycleFinding = "Local defect: The schedule validator accepts invalid weekday codes. Fix the validator and add a regression test."

// Start with an actual, completed independent checkout review. The waiting
// verdict must stay private, and must not mutate the settled assignment.
func checkoutCycleFinding(t *testing.T, lastTurn bool) (checkoutReviewCase, *GuildJob) {
	t.Helper()
	f := checkoutReviewFixture(t, "blocked")
	f.o.CheckoutCorrection = !lastTurn
	finding := cycleFinding
	if lastTurn {
		// An existing checkout verdict predates the new worker capability
		// and the explicit local-defect prefix.
		finding = "Local validation accepts invalid currency codes. Fix the validator and add a regression test."
		changeRecovery(t, f.s, f.src.ID, func(j *GuildJob) {
			j.PriorTurns = 7 - j.Turns - j.CoordinationChecks
		})
		f.src = readAutonomous(t, f.s, f.src.ID)
	}
	first := f.claim(t)
	e := f.event()
	e.Outcome, e.Text = "block", finding
	recoveryEvent(t, f.s, first, e)
	qa := readAutonomous(t, f.s, first["id"].(string))
	if qa.State != "done" || len(qa.Verifications) != 1 || qa.Verifications[0].State != "waiting" ||
		qa.Verifications[0].Text != finding || qa.Verifications[0].AllCriteria ||
		lastTurn && qa.PriorTurns+qa.Turns != 8 {
		t.Fatal("expected a charged, private waiting verdict")
	}
	f.unchanged(t)
	assertRepairPrivate(t, f.s, f.r)
	f.o.CheckoutCorrection = true
	return f, qa
}

func claimCheckoutCorrection(t *testing.T, f checkoutReviewCase, first *GuildJob) map[string]any {
	t.Helper()
	// Discovery is essential when the first review spent turn eight.
	got := f.s.ReviewCandidates(admin.ID, "worker", f.o)
	if len(got) != 1 || got[0].RecordID != f.r.ID || got[0].Version != f.r.Version {
		t.Fatal("the worker cannot discover the checkout needing correction")
	}
	c := runnerClaim(t, f.s, "worker", f.proof(), "task")
	if c["checkoutCorrection"] != true || c["reviewOnly"] != nil || c["executionAllowed"] != true ||
		c["id"] == first.ID || c["id"] == f.src.ID || c["threadId"] != "" || c["checkoutDigest"] != f.digest ||
		c["recordId"] != f.r.ID || c["projectId"] != f.r.BaseID || c["workspaceSourceId"] != f.source || c["isolated"] != true {
		t.Fatal("expected a fresh correction confined to the reviewed issue copy")
	}
	for _, field := range []string{"agentMcp", "personalTools", "chatMcpToken", "humanApproval", "interactive", "publishResults", "recoveryEnabled"} {
		if c[field] != nil && c[field] != false {
			t.Fatal("unexpected correction privilege", field)
		}
	}
	prompt := c["prompt"].(string)
	if !strings.Contains(prompt, first.Verifications[0].Text) || !strings.Contains(prompt, f.r.Key) ||
		strings.Contains(prompt, "Private author report.") || strings.Contains(prompt, "private log expired") {
		t.Fatal("missing QA finding, wrong scope, or leaked earlier private report")
	}
	job := readAutonomous(t, f.s, c["id"].(string))
	if !job.CheckoutCorrection || !job.NoReplay || job.State != "running" || job.SourceVersion != f.r.Version ||
		job.workerRole() != "writer" || job.CycleFrom != first.ID || job.Turns != 1 || job.PriorTurns != first.PriorTurns+first.Turns ||
		job.DelegationVersion != f.src.DelegationVersion || job.Runner != f.src.Runner || job.InstallationID != f.src.InstallationID {
		t.Fatal("correction lost its one-shot scope or grant")
	}
	runnerClaim(t, f.s, "worker", f.proof(), "")
	f.unchanged(t)
	return c
}

func checkoutCorrectionResult(f checkoutReviewCase) codex.Event {
	e := f.event()
	e.ThreadID, e.TurnID = "specialist", "corrected"
	e.Text = "Fixed the local validator and ran the invalid-code regression test."
	e.CheckoutDigest = strings.Repeat("b7", 32)
	return e
}

func rejectCycleClaim(t *testing.T, f checkoutReviewCase, options GuildClaimOptions) {
	t.Helper()
	next, err := f.s.GuildClaimWithOptions(admin.ID, "worker", "byos", options)
	if err != nil || next["kind"] == "task" || next["checkoutDigest"] != nil || next["checkoutCorrection"] != nil {
		t.Fatal("unexpected checkout or assignment replay", err)
	}
}

func TestCheckoutCycleVerifiedCorrection(t *testing.T) {
	for _, mode := range []string{"ordinary", "eighth turn", "tested change with blocker"} {
		t.Run(mode, func(t *testing.T) {
			f, first := checkoutCycleFinding(t, mode != "ordinary")
			status := func(want string) {
				t.Helper()
				item := readAttention(t, f.s, admin, 1)[0]
				if item.ID != f.src.ID || item.CheckoutCycle != want {
					t.Fatalf("want original blocker at %q, got %q", want, item.CheckoutCycle)
				}
			}
			status("eligible")
			c := claimCheckoutCorrection(t, f, first)
			status("correcting")
			e := checkoutCorrectionResult(f)
			if mode == "tested change with blocker" {
				e.Outcome = "block"
				e.Text += " A fresh browser was unavailable for the final check."
			}
			recoveryEvent(t, f.s, c, e)
			fixed := readAutonomous(t, f.s, c["id"].(string))
			if fixed.CorrectedDigest != e.CheckoutDigest || fixed.live() || len(fixed.Verifications) != 0 {
				t.Fatal("specialist did not leave a distinct submission awaiting independent review")
			}
			f.unchanged(t)
			assertRepairPrivate(t, f.s, f.r)
			status("submitted")

			// A correction is never a verdict. The worker must provide a
			// fresh proof for exactly the digest returned by that turn.
			rejectCycleClaim(t, f, f.proof())
			other := f
			other.digest = strings.Repeat("ab", 32)
			rejectCycleClaim(t, f, other.proof())
			f.digest = e.CheckoutDigest
			qa := f.claim(t)
			status("verifying")
			if qa["id"] == c["id"] || qa["id"] == first.ID || qa["checkoutCorrection"] != nil {
				t.Fatal("final review reused the correction or the original review")
			}
			check := readAutonomous(t, f.s, qa["id"].(string))
			if check.CycleFrom != fixed.ID || check.PriorTurns != fixed.PriorTurns+fixed.Turns || check.Turns != 1 {
				t.Fatal("verification detached from the correction or lost the prior charges")
			}
			verified := f.event()
			verified.ThreadID, verified.TurnID = "final-review", "checked-fix"
			recoveryEvent(t, f.s, qa, verified)
			verifyLocalClose(t, f.s, f.r, f.src, f.digest)
			readAttention(t, f.s, admin, 0)
			before := readAutonomous(t, f.s, first.ID)
			if before.Version != first.Version || len(before.Verifications) != 1 || before.Verifications[0].State != "waiting" {
				t.Fatal("the initial finding was overwritten")
			}
			runnerClaim(t, f.s, "worker", f.proof(), "")
			f.unchanged(t)
		})
	}
}

// Earlier gateways discarded the output digest on a block. Reproduce the
// exact terminal record they wrote, including the original charged lease.
func legacyCheckoutFailure(t *testing.T) (checkoutReviewCase, *GuildJob) {
	t.Helper()
	f, first := checkoutCycleFinding(t, true)
	c := claimCheckoutCorrection(t, f, first)
	id := c["id"].(string)
	if err := f.s.Store.Write(admin, func(tx *Tx) error {
		j, err := get[GuildJob](tx, guildRun, id)
		if err != nil {
			return err
		}
		return j.finish(tx, "failed", "The specialist did not submit a tested change. The original task stays open.")
	}); err != nil {
		t.Fatal(err)
	}
	return f, readAutonomous(t, f.s, id)
}

func TestCheckoutCycleLegacyFailureOnlyRechecksChangedFilesOnce(t *testing.T) {
	for _, mode := range []string{"verified", "still blocked", "changed during review"} {
		t.Run(mode, func(t *testing.T) {
			f, failed := legacyCheckoutFailure(t)
			rejectCycleClaim(t, f, f.o)
			rejectCycleClaim(t, f, f.proof())
			assertRepairPrivate(t, f.s, f.r)
			f.digest = strings.Repeat("c4", 32)
			qa := f.claim(t)
			check := readAutonomous(t, f.s, qa["id"].(string))
			if check.CycleFrom != failed.ID || check.CheckoutCorrection || qa["checkoutCorrection"] != nil ||
				!strings.Contains(qa["prompt"].(string), `"unconfirmedCorrection":true`) ||
				check.PriorTurns != failed.PriorTurns+1 || check.Turns != 1 || !check.NoReplay {
				t.Fatal("expected one independent verification of the changed checkout")
			}
			e := f.event()
			switch mode {
			case "still blocked":
				e.Outcome, e.Text = "block", cycleFinding
			case "changed during review":
				e.CheckoutDigest = strings.Repeat("9e", 32)
			}
			recoveryEvent(t, f.s, qa, e)
			if mode == "verified" {
				verifyLocalClose(t, f.s, f.r, f.src, f.digest)
			} else {
				assertRepairPrivate(t, f.s, f.r)
			}
			if prior := readAutonomous(t, f.s, failed.ID); prior.Version != failed.Version || prior.State != "failed" || prior.CorrectedDigest != "" {
				t.Fatal("an independent check rewrote the original failed correction")
			}
			rejectCycleClaim(t, f, f.proof())
			f.digest = strings.Repeat("5f", 32)
			rejectCycleClaim(t, f, f.proof())
			f.unchanged(t)
		})
	}
}

func TestCheckoutCycleLegacyFailureGuards(t *testing.T) {
	for _, mode := range []string{"different message", "other failure", "uncharged", "extra turn", "other inputs", "other target", "other starting digest", "replaced grant", "local QA spent"} {
		t.Run(mode, func(t *testing.T) {
			f, failed := legacyCheckoutFailure(t)
			switch mode {
			case "replaced grant":
				setHiringDelegation(t, f.s, false, 1)
				setHiringDelegation(t, f.s, true, 2)
			case "local QA spent":
				// The old failure released its reservation. Recovery needs an
				// available review even when the failed turn is still recent.
				seedCheckoutCapacity(t, f.s, dailyBriefLimit, false)
			default:
				changeRecovery(t, f.s, failed.ID, func(j *GuildJob) {
					switch mode {
					case "different message":
						j.Text += " The command failed."
					case "other failure":
						j.State = "cancelled"
					case "uncharged":
						j.Turns = 0
					case "extra turn":
						j.Turns = 2
					case "other inputs":
						j.EvidenceDigest = HashToken("another evidence packet")
					case "other target":
						j.BriefTargets[0].Version++
					case "other starting digest":
						j.CheckoutDigest = strings.Repeat("c5", 32)
					}
				})
			}
			f.digest = strings.Repeat("c4", 32)
			rejectCycleClaim(t, f, f.proof())
			assertRepairPrivate(t, f.s, f.r)
		})
	}
}

func TestCheckoutCycleCorrectionGuards(t *testing.T) {
	for _, mode := range []string{"legacy worker", "missing proof", "other checkout", "revoked", "replaced grant", "unconfirmed reply", "usage", "paused", "nonisolated"} {
		t.Run(mode, func(t *testing.T) {
			f, _ := checkoutCycleFinding(t, false)
			options := f.proof()
			switch mode {
			case "legacy worker":
				options.CheckoutCorrection = false
			case "missing proof":
				options.CheckoutProofs = ""
			case "other checkout":
				options.CheckoutProofs = HashToken("other\n"+f.r.ID) + f.digest
			case "revoked", "replaced grant":
				setHiringDelegation(t, f.s, false, 1)
				if mode == "replaced grant" {
					setHiringDelegation(t, f.s, true, 2)
				}
			case "unconfirmed reply":
				changeRecovery(t, f.s, f.src.ID, func(j *GuildJob) { j.LiveReplies = []guildDecisionReply{{Unconfirmed: true}} })
			case "usage":
				setGuildUsage(t, f.s, codex.Limits{Primary: &codex.Window{UsedPercent: 100}})
			case "paused":
				setGuildPause(t, f.s, f.r.BaseID, true)
			case "nonisolated":
				options.Isolation = false
			}
			rejectCycleClaim(t, f, options)
			assertRepairPrivate(t, f.s, f.r)
		})
	}
}

func TestCheckoutCycleExternalWaitDoesNotStartCorrection(t *testing.T) {
	for _, finding := range []string{
		"Wait for the account holder. The hosted login requires approval.",
		"Local defect: Wait for the account holder before fixing the validator.",
		"The local validator passed all checks. Production deployment needs approval.",
	} {
		f := checkoutReviewFixture(t, "blocked")
		f.o.CheckoutCorrection = true
		c := f.claim(t)
		e := f.event()
		e.Outcome, e.Text = "block", finding
		recoveryEvent(t, f.s, c, e)
		j := readAutonomous(t, f.s, c["id"].(string))
		if len(j.Verifications) != 1 || j.Verifications[0].State != "waiting" {
			t.Fatal("expected a recorded waiting verdict", finding)
		}
		rejectCycleClaim(t, f, f.proof())
		f.unchanged(t)
		assertRepairPrivate(t, f.s, f.r)
	}
}

func TestCheckoutCycleExistingReadOnlyComment(t *testing.T) {
	f := checkoutReviewFixture(t, "blocked")
	f.o.CheckoutCorrection = true
	// This comment predates the finding, so validating that the evidence
	// is unchanged cannot by itself enforce the restriction.
	if err := f.s.Store.Write(admin, func(tx *Tx) error {
		return tx.put("comment", &Comment{RecordID: f.r.ID, AuthorID: admin.ID,
			Body: strings.Repeat("Earlier. ", 100) + "Do not edit files. Read only."})
	}); err != nil {
		t.Fatal(err)
	}
	c := f.claim(t)
	e := f.event()
	e.Outcome, e.Text = "block", cycleFinding
	recoveryEvent(t, f.s, c, e)
	if j := readAutonomous(t, f.s, c["id"].(string)); len(j.Verifications) != 1 || j.Verifications[0].State != "waiting" {
		t.Fatal("a read-only check should still be able to report a finding")
	}
	rejectCycleClaim(t, f, f.proof())
	f.unchanged(t)
}

func TestCheckoutCycleReadOnlySearchNeedsCurrentOfflineAssignment(t *testing.T) {
	for _, mode := range []string{"current", "missing scope", "history only", "stale parent"} {
		t.Run(mode, func(t *testing.T) {
			s, r := hiringFixture(t, false)
			setRoutingFixture(t, s, true)
			setHiringDelegation(t, s, true, 0)
			r.Description = "Implement a weekday validator."
			switch mode {
			case "history only":
				r.Description += "\n2025-01-03 04:00:00 UTC · Local work only."
			case "current", "stale parent":
				r.Description += " Local work only."
			}
			r = call(t, s, "records.save", r).(*Record)
			o, host := isolatedWorkspace(t, s, r.BaseID)
			o.Autonomy, o.AgentMCP, o.Recovery = true, true, "ready"
			writer := runnerClaim(t, s, "worker", o, "task")
			completeAutonomous(t, s, writer, "block", "Missing evidence.")
			parent := runnerClaim(t, s, "worker", o, "task")
			completeAutonomous(t, s, parent, "block", "Next step: Restore the log.\nContext: Need a local report.\nTried: The archived log expired.\nOnly you: Only the administrator can restore it.\nRecommendation: Restore this log.")
			completeProjectBrief(t, s, "worker", o)
			gap := repairGap(r, "The validator needs an independent test report.")
			gap.Action = "Find the logs."
			sendVerification(t, s, runnerClaim(t, s, "worker", o, "chat"), gap)
			search := runnerClaim(t, s, "worker", o, "task")
			recoveryEvent(t, s, search, codex.Event{Type: "result", Outcome: "block", Text: "No report found in available read-only sources."})
			src := readAutonomous(t, s, search["id"].(string))
			if search["reviewOnly"] != true || !src.RepairEvidenceOnly || src.RepairFrom != parent["id"] || !src.AwaitEvidence {
				t.Fatal("expected a settled read-only search on the original assignment")
			}
			o.CheckoutCorrection = true
			f := checkoutReviewCase{s, r, src, o, host.Sources[0].ID, strings.Repeat("3a", 32)}
			c := f.claim(t)
			e := f.event()
			e.Outcome, e.Text = "block", cycleFinding
			recoveryEvent(t, s, c, e)
			first := readAutonomous(t, s, c["id"].(string))
			if len(first.Verifications) != 1 || first.Verifications[0].State != "waiting" {
				t.Fatal("expected a recorded defect on the evidence search")
			}
			if mode == "current" {
				claimCheckoutCorrection(t, f, first)
				return
			}
			if mode == "stale parent" {
				changeRecovery(t, s, src.RepairFrom, func(j *GuildJob) { j.SourceVersion++ })
			}
			rejectCycleClaim(t, f, f.proof())
			f.unchanged(t)
			assertRepairPrivate(t, s, r)
		})
	}
}

func seedCheckoutCapacity(t *testing.T, s *Service, count int, specialist bool) {
	t.Helper()
	if err := s.Store.Write(admin, func(tx *Tx) error {
		for range count {
			j := newGuildJob(admin.ID, "brief")
			j.State, j.RecordID = "failed", ID()
			if specialist {
				j.RepairVersion = 1
			} else {
				j.LocalEvidence = HashToken(j.RecordID)
			}
			if err := tx.put(guildRun, j); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCheckoutCycleRequiresCapacityForBothTurns(t *testing.T) {
	for _, mode := range []string{"specialist spent", "local QA spent", "last local QA slot"} {
		t.Run(mode, func(t *testing.T) {
			f, first := checkoutCycleFinding(t, true)
			count := dailyBriefLimit
			if mode == "last local QA slot" {
				count--
			}
			seedCheckoutCapacity(t, f.s, count, mode == "specialist spent")
			if mode != "last local QA slot" {
				rejectCycleClaim(t, f, f.proof())
				assertRepairPrivate(t, f.s, f.r)
				return
			}
			// Its own reservation must not deny this correction its recheck.
			c := claimCheckoutCorrection(t, f, first)
			e := checkoutCorrectionResult(f)
			recoveryEvent(t, f.s, c, e)
			f.digest = e.CheckoutDigest
			qa := f.claim(t)
			recoveryEvent(t, f.s, qa, f.event())
			verifyLocalClose(t, f.s, f.r, f.src, f.digest)
		})
	}
}

func TestCheckoutCycleCannotRestartOrSelfApprove(t *testing.T) {
	for _, mode := range []string{"blocked without command", "unchanged", "missing digest", "invalid digest", "no command", "uncertain", "revoked", "stale source", "final QA blocked", "final QA stale"} {
		t.Run(mode, func(t *testing.T) {
			f, first := checkoutCycleFinding(t, true)
			c := claimCheckoutCorrection(t, f, first)
			e := checkoutCorrectionResult(f)
			switch mode {
			case "blocked without command":
				e.Outcome = "block"
				e.Activity = nil
				e.Text = "The schedule validator still accepts invalid weekday codes."
			case "unchanged":
				e.CheckoutDigest = f.digest
			case "missing digest":
				e.CheckoutDigest = ""
			case "invalid digest":
				e.CheckoutDigest = strings.Repeat("z", 64)
			case "no command":
				e.Activity.Items[0].Status = "failed"
			case "uncertain":
				e.Uncertain = true
			case "revoked":
				setHiringDelegation(t, f.s, false, 1)
			case "stale source":
				changeRecovery(t, f.s, f.src.ID, func(j *GuildJob) { j.SourceVersion++ })
			case "final QA blocked", "final QA stale":
				recoveryEvent(t, f.s, c, e)
				f.digest = e.CheckoutDigest
				c = f.claim(t)
				e = f.event()
				if mode == "final QA blocked" {
					e.Outcome, e.Text = "block", cycleFinding
				} else {
					e.CheckoutDigest = first.CheckoutDigest
				}
			}
			e.ID, e.Lease = c["id"].(string), c["lease"].(string)
			if err := f.s.GuildEvent(admin.ID, "worker", e); err != nil && StatusOf(err) != 409 {
				t.Fatal(err)
			}
			assertRepairPrivate(t, f.s, f.r)
			for _, digest := range []string{first.CheckoutDigest, checkoutCorrectionResult(f).CheckoutDigest} {
				f.digest = digest
				rejectCycleClaim(t, f, f.proof())
			}
			if mode != "stale source" && mode != "revoked" {
				f.unchanged(t)
			}
		})
	}
}
