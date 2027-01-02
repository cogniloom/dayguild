package core

import (
	"strings"
	"testing"
	"time"
)

func waitingCheckoutFixture(t *testing.T, legacy bool) (checkoutReviewCase, *GuildJob, GuildClaimOptions) {
	t.Helper()
	var f checkoutReviewCase
	if legacy {
		f, _ = legacyCheckoutFailure(t)
		f.digest = strings.Repeat("c4", 32)
	} else {
		start, first := checkoutCycleFinding(t, true)
		f = start
		c := claimCheckoutCorrection(t, f, first)
		e := checkoutCorrectionResult(f)
		recoveryEvent(t, f.s, c, e)
		f.digest = e.CheckoutDigest
	}
	c := f.claim(t)
	e := f.event()
	e.Outcome, e.Text = "block", "The regression passed but the required browser evidence was unavailable."
	recoveryEvent(t, f.s, c, e)
	final := readAutonomous(t, f.s, c["id"].(string))
	if final.PriorTurns != 9 || !final.waitingCheckout() {
		t.Fatal("missing final checkout wait")
	}
	f.digest = strings.Repeat("92", 32)
	o := f.proof()
	o.CheckoutProofs += strings.Repeat("08", 32)
	return f, final, o
}

func TestCheckoutReceiptSingleIndependentLease(t *testing.T) {
	for _, mode := range []string{"accepted", "legacy", "waiting", "stale digest", "uncertain", "no command", "revoked", "changed source"} {
		t.Run(mode, func(t *testing.T) {
			f, final, o := waitingCheckoutFixture(t, mode == "legacy")
			for range 2 {
				got := f.s.ReviewCandidates(admin.ID, "worker", f.o)
				if len(got) != 1 || got[0].PreviousCheckoutDigest != final.CheckoutDigest || got[0].Key != f.r.Key || got[0].Version != f.r.Version {
					t.Fatal("missing bound candidate", got)
				}
			}
			seedCheckoutCapacity(t, f.s, dailyBriefLimit-2, false)
			c := runnerClaim(t, f.s, "worker", o, "task")
			prompt := c["prompt"].(string)
			if c["checkoutCorrection"] != nil || c["reviewOnly"] != true || c["threadId"] != "" || c["isolated"] != true || c["checkoutDigest"] != f.digest ||
				!strings.Contains(prompt, final.CheckoutDigest) || !strings.Contains(prompt, o.CheckoutProofs[128:]) || strings.Contains(prompt, final.Verifications[0].Text) {
				t.Fatal("follow-up was not an independent review of the new packet")
			}
			for _, k := range []string{"agentMcp", "personalTools", "chatMcpToken", "interactive", "publishResults", "recoveryEnabled"} {
				if c[k] != nil && c[k] != false {
					t.Fatal("excess access", k)
				}
			}
			check := readAutonomous(t, f.s, c["id"].(string))
			if check.CheckoutReceipt != o.CheckoutProofs[128:] || !check.NoReplay || !check.CheckoutReview || check.CycleFrom != final.ID || check.PriorTurns != 10 || check.Turns != 1 {
				t.Fatal("follow-up was not bound to the exact final review and charged once")
			}
			if err := f.s.Store.Read(func(tx *Tx) error {
				if reservedCheckoutReviews(all[GuildJob](tx, guildRun), admin.ID, time.Now().Add(-24*time.Hour)) != 2 || tx.localReviewTurns(f.src) != 11 {
					t.Fatal("missing shared local review charge")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			runnerClaim(t, f.s, "worker", o, "")
			e := f.event()
			switch mode {
			case "waiting":
				e.Outcome, e.Text = "block", "The browser evidence does not establish persistence."
			case "stale digest":
				e.CheckoutDigest = final.CheckoutDigest
			case "no command":
				e.Activity = nil
			case "uncertain":
				e.Uncertain = true
			case "revoked":
				setHiringDelegation(t, f.s, false, 1)
			case "changed source":
				changeRecovery(t, f.s, f.src.ID, func(j *GuildJob) { j.SourceVersion++ })
			}
			e.ID, e.Lease = c["id"].(string), c["lease"].(string)
			if err := f.s.GuildEvent(admin.ID, "worker", e); err != nil && StatusOf(err) != 409 {
				t.Fatal(err)
			}
			if mode == "accepted" || mode == "legacy" {
				verifyLocalClose(t, f.s, f.r, f.src, f.digest)
			} else {
				assertRepairPrivate(t, f.s, f.r)
			}
			if mode != "revoked" && mode != "changed source" {
				f.unchanged(t)
			}
			if before := readAutonomous(t, f.s, final.ID); before.Version != final.Version || !before.waitingCheckout() {
				t.Fatal("previous verdict was overwritten")
			}
			if len(f.s.ReviewCandidates(admin.ID, "worker", f.o)) != 0 {
				t.Fatal("recheck offered again")
			}
			rejectCycleClaim(t, f, o)
			o.CheckoutProofs = o.CheckoutProofs[:64] + strings.Repeat("ea", 64)
			rejectCycleClaim(t, f, o)
		})
	}
}

func TestCheckoutReceiptGuards(t *testing.T) {
	for _, mode := range []string{"no proof", "ordinary proof", "legacy worker", "nonisolated", "earlier digest", "final digest", "malformed", "duplicate", "other workspace", "revoked grant", "different grant", "paused", "held", "daily cap", "changed target", "changed verdict", "uncertain parent", "unconfirmed decision", "leased final"} {
		t.Run(mode, func(t *testing.T) {
			f, final, o := waitingCheckoutFixture(t, false)
			switch mode {
			case "no proof":
				o.CheckoutProofs = ""
			case "ordinary proof":
				o.CheckoutProofs = f.proof().CheckoutProofs
			case "legacy worker":
				o.CheckoutCorrection = false
			case "nonisolated":
				o.Isolation = false
			case "earlier digest":
				o.CheckoutProofs = o.CheckoutProofs[:64] + strings.Repeat("3a", 32) + o.CheckoutProofs[128:]
			case "final digest":
				o.CheckoutProofs = o.CheckoutProofs[:64] + final.CheckoutDigest + o.CheckoutProofs[128:]
			case "malformed":
				o.CheckoutProofs = o.CheckoutProofs[:191] + "g"
			case "duplicate":
				o.CheckoutProofs += "," + f.proof().CheckoutProofs
			case "other workspace":
				o.CheckoutProofs = HashToken("other\n"+f.r.ID) + o.CheckoutProofs[64:]
			case "revoked grant", "different grant":
				setHiringDelegation(t, f.s, false, 1)
				if mode == "different grant" {
					setHiringDelegation(t, f.s, true, 2)
				}
			case "paused":
				setGuildPause(t, f.s, f.r.BaseID, true)
			case "held":
				if err := f.s.Store.Write(admin, func(tx *Tx) error {
					return tx.put("comment", &Comment{RecordID: f.r.ID, AuthorID: admin.ID, Body: "Do not run another review."})
				}); err != nil {
					t.Fatal(err)
				}
			case "daily cap":
				seedCheckoutCapacity(t, f.s, dailyBriefLimit-1, false)
			case "changed target":
				changeRecovery(t, f.s, final.ID, func(j *GuildJob) { j.BriefTargets[0].Version++ })
			case "changed verdict":
				changeRecovery(t, f.s, final.ID, func(j *GuildJob) { j.EvidenceDigest = HashToken("other result") })
			case "leased final":
				changeRecovery(t, f.s, final.ID, func(j *GuildJob) { j.Lease = "still running" })
			case "uncertain parent":
				changeRecovery(t, f.s, f.src.ID, func(j *GuildJob) { j.State = "uncertain" })
			case "unconfirmed decision":
				changeRecovery(t, f.s, f.src.ID, func(j *GuildJob) { j.LiveReplies = []guildDecisionReply{{Unconfirmed: true}} })
			}
			rejectCycleClaim(t, f, o)
			if mode == "held" {
				f.unchanged(t)
			} else {
				assertRepairPrivate(t, f.s, f.r)
			}
		})
	}
}
