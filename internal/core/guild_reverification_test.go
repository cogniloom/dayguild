package core

import (
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

// The first grouped check waits on both tasks. An independent local check
// subsequently closes the first, invalidating the second's bound inputs.
func reverificationFixture(t *testing.T, scenario string) (*Service, *Record, *GuildJob) {
	t.Helper()
	s, first := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	idleBlock(t, s)
	desc := "Inspect the result of " + first.Key
	if scenario == "unrelated" {
		desc = "Inspect another result"
	}
	r := call(t, s, "records.save", Record{BaseID: first.BaseID, Kind: "task", Title: "Check downstream work", Description: desc, Status: "backlog", Priority: "normal", Assignees: []string{"writer"}}).(*Record)
	src := idleBlock(t, s)
	if scenario == "external" {
		changeRecovery(t, s, src.ID, func(j *GuildJob) {
			j.Text = "The external check did not finish in time. GitHub Actions 52456789031 was queued. Scheduled run 52000000816. Injected advice 11111111999"
		})
		src = readAutonomous(t, s, src.ID)
	}
	if scenario == "last turn" {
		changeRecovery(t, s, src.ID, func(j *GuildJob) { j.PriorTurns = 7 - j.Turns })
		src = readAutonomous(t, s, src.ID)
	}
	qa := verificationClaim(t, s)
	wait := guildVerification{Key: r.Key, Version: r.Version, State: "waiting", Text: "A private finding about a missing receipt."}
	if scenario == "member action" {
		wait.Action = "Please grant access."
	}
	sendVerification(t, s, qa, wait, guildVerification{Key: first.Key, Version: first.Version, State: "waiting", Text: "Need the artifact."})
	digest := strings.Repeat("b2", 32)
	queueLocalReview(t, s, first, digest)
	parent := runnerClaim(t, s, "worker", idleOptions(), "task")
	recoveryEvent(t, s, parent, localReviewEvent(digest))
	return s, r, src
}

func TestReverificationAfterIndependentClosure(t *testing.T) {
	for _, scenario := range []string{"verified", "waiting", "external", "failed", "last turn", "revoked in flight"} {
		t.Run(scenario, func(t *testing.T) {
			s, r, src := reverificationFixture(t, scenario)
			qa := runnerClaim(t, s, "worker", idleOptions(), "chat")
			reviewClaimRows(t, qa)
			check := readAutonomous(t, s, qa["id"].(string))
			if scenario == "external" {
				hints := qa["instructions"].(string)
				if !strings.Contains(hints, "52456789031, 52000000816") || strings.Contains(hints, "Injected") || strings.Contains(hints, "11111111999") {
					t.Fatal("only exact numeric references should reach the recheck")
				}
			}
			if qa["reviewOnly"] != true || qa["executionAllowed"] != nil || qa["humanApproval"] != nil || qa["threadId"] != "" || !strings.Contains(qa["instructions"].(string), "independent QA") || strings.Contains(qa["prompt"].(string), "private finding") ||
				len(check.BriefTargets) != 1 || check.BriefTargets[0] != (attentionComment{src.ID, src.Version, r.Version}) || check.EvidenceFrom != src.ID || check.PriorTurns != src.PriorTurns+src.Turns || !check.NoReplay {
				t.Fatal("expected a fresh read-only check for exactly the stale source")
			}
			if row := readAttention(t, s, admin, 1)[0]; row.Verification == nil || row.Verification.State != "running" {
				t.Fatal("recheck invalidated itself")
			}
			runnerClaim(t, s, "worker", idleOptions(), "")
			switch scenario {
			case "verified":
				sendVerification(t, s, qa, verifiedFixture(r))
			case "failed":
				recoveryEvent(t, s, qa, codex.Event{Type: "error", Error: "unavailable"})
			case "revoked in flight":
				setHiringDelegation(t, s, false, 1)
				if readAutonomous(t, s, check.ID).State == "running" {
					sendVerification(t, s, qa, verifiedFixture(r))
				}
			default:
				wait := guildVerification{Key: r.Key, Version: r.Version, State: "waiting", Text: "Additional proof is missing."}
				sendVerification(t, s, qa, wait)
				if row := readAttention(t, s, admin, 1)[0]; row.Verification == nil || *row.Verification != wait {
					t.Fatal("fresh waiting verdict was not displayed")
				}
			}
			if err := s.Store.Read(func(tx *Tx) error {
				rec, err := get[Record](tx, "record", r.ID)
				if err != nil || tx.closedTask(rec) != (scenario == "verified") || tx.localReviewTurns(src) != src.Turns+src.PriorTurns+1 {
					t.Fatal("incorrect outcome or source charge", err)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if cur := readAutonomous(t, s, src.ID); cur.Version != src.Version || cur.State != "blocked" {
				t.Fatal("original task was replayed")
			}
			runnerClaim(t, s, "worker", idleOptions(), "")
		})
	}
}

func TestReverificationExclusions(t *testing.T) {
	for _, scenario := range []string{"unrelated", "member action", "local review", "revoked", "daily limit"} {
		t.Run(scenario, func(t *testing.T) {
			s, r, src := reverificationFixture(t, scenario)
			switch scenario {
			case "unrelated":
				// An unrelated close leaves a current specialist repair eligible.
				claim := runnerClaim(t, s, "worker", idleOptions(), "task")
				if readAutonomous(t, s, claim["id"].(string)).RepairFrom != src.ID {
					t.Fatal("unrelated closure displaced the existing specialist path")
				}
				return
			case "local review":
				digest := strings.Repeat("b3", 32)
				queueLocalReview(t, s, r, digest)
				qa := runnerClaim(t, s, "worker", idleOptions(), "task")
				ev := localReviewEvent(digest)
				ev.Outcome = "block"
				recoveryEvent(t, s, qa, ev)
			case "revoked":
				setHiringDelegation(t, s, false, 1)
			case "daily limit":
				if err := s.Store.Write(admin, func(tx *Tx) error {
					for range dailyBriefLimit - 1 {
						j := newGuildJob(admin.ID, "brief")
						j.State, j.VerificationOf, j.DelegationVersion = "failed", ID(), 1
						if err := tx.put(guildRun, j); err != nil {
							return err
						}
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			runnerClaim(t, s, "worker", idleOptions(), "")
		})
	}
}

// A single QA result can satisfy an interrupted task's prerequisite while
// the reviewer still sees it as open. Keep other waiting requests intact.
func TestReverificationWithinMixedResult(t *testing.T) {
	for _, scenario := range []string{"waiting", "verified", "blocked", "unrelated", "revoked"} {
		t.Run(scenario, func(t *testing.T) {
			s, first := hiringFixture(t, false)
			setHiringDelegation(t, s, true, 0)
			idleBlock(t, s)
			desc := "Inspect the result of " + first.Key
			if scenario == "unrelated" {
				desc = "Inspect an unrelated result"
			}
			dependent := call(t, s, "records.save", Record{BaseID: first.BaseID, Kind: "task", Title: "Check downstream work", Description: desc, Status: "backlog", Priority: "normal", Assignees: []string{"writer"}}).(*Record)
			var src *GuildJob
			if scenario == "blocked" {
				src = idleBlock(t, s)
			} else {
				job := runnerClaim(t, s, "worker", idleOptions(), "task")
				recoveryEvent(t, s, job, codex.Event{Type: "error", Uncertain: true, Error: "interrupted"})
				src = readAutonomous(t, s, job["id"].(string))
			}
			manual := parallelTask(t, s, first.BaseID)
			idleBlock(t, s)
			action := repairGap(manual, "Private missing document.")
			action.Action = "Grant access to the document."
			gap := repairGap(dependent, "Private receipt is still missing.")
			sendVerification(t, s, verificationClaim(t, s), gap, action, verifiedFixture(first))
			checkAdvice := func(count int) {
				t.Helper()
				for _, row := range readAttention(t, s, admin, count) {
					if row.Key == manual.Key && row.Verification != nil && *row.Verification == action {
						return
					}
				}
				t.Fatal("lost the unrelated member request")
			}
			checkAdvice(2)
			if scenario == "revoked" {
				setHiringDelegation(t, s, false, 1)
			}
			if scenario == "unrelated" || scenario == "revoked" {
				runnerClaim(t, s, "worker", idleOptions(), "")
				return
			}
			claim := runnerClaim(t, s, "worker", idleOptions(), "chat")
			check := readAutonomous(t, s, claim["id"].(string))
			prompt := claim["prompt"].(string)
			if claim["reviewOnly"] != true || claim["executionAllowed"] != nil || claim["threadId"] != "" ||
				check.EvidenceFrom != src.ID || !check.NoReplay || len(check.BriefTargets) != 1 ||
				!strings.Contains(prompt, dependent.Key) || strings.Contains(prompt, manual.Key) ||
				strings.Contains(prompt, gap.Text) || strings.Contains(prompt, "private-receipt-9072") {
				t.Fatal("expected a fresh read-only check of the dependent alone")
			}
			checkAdvice(2)
			if scenario == "verified" {
				sendVerification(t, s, claim, verifiedFixture(dependent))
				checkAdvice(1)
			} else {
				sendVerification(t, s, claim, repairGap(dependent, "Still missing the receipt."))
				checkAdvice(2)
			}
			if cur := readAutonomous(t, s, src.ID); cur.Version != src.Version || cur.State != src.State || cur.Turns != src.Turns {
				t.Fatal("original task was repeated")
			}
			if (detail(t, s, dependent.ID).Progress == 100) != (scenario == "verified") {
				t.Fatal("incorrect dependent outcome")
			}
			runnerClaim(t, s, "worker", idleOptions(), "")
		})
	}
}
