package core

import (
	"strings"
	"testing"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
)

// Charges survive old grants and failed calls on any of the member's runners.
func seedVerificationAttempts(t *testing.T, s *Service, count int) string {
	t.Helper()
	var first string
	if err := s.Store.Write(admin, func(tx *Tx) error {
		for i := range count {
			j := newGuildJob(admin.ID, "brief")
			j.State, j.VerificationOf, j.ProjectID = "failed", ID(), ID()
			j.DelegationVersion, j.Runner = 99, i%2
			if err := tx.put(guildRun, j); err != nil {
				return err
			}
			if i == 0 {
				first = j.ID
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return first
}

func completeProjectBrief(t *testing.T, s *Service, token string, opts GuildClaimOptions) string {
	t.Helper()
	job := runnerClaim(t, s, token, opts, "chat")
	if readAutonomous(t, s, job["id"].(string)).VerificationOf != "" {
		t.Fatal("expected an investigation before QA")
	}
	runnerEvent(t, s, token, job, codex.Event{Type: "result", Text: "Private finding."})
	return job["id"].(string)
}

func TestVerificationProjectSlotsAndExpiry(t *testing.T) {
	s, first := hiringFixture(t, false)
	s.Store.guild.Unlimited = true
	setHiringDelegation(t, s, true, 0)
	oldest := seedVerificationAttempts(t, s, 8)
	claim := func(report string) {
		t.Helper()
		qa := runnerClaim(t, s, "worker", idleOptions(), "chat")
		if qa["reviewOnly"] != true || qa["executionAllowed"] != nil || readAutonomous(t, s, qa["id"].(string)).VerificationOf != report {
			t.Fatal("wrong project or permissions on extra check")
		}
		recoveryEvent(t, s, qa, codex.Event{Type: "error", Error: "unavailable"})
	}
	idleBlock(t, s)
	claim(completeProjectBrief(t, s, "worker", idleOptions()))
	parallelTask(t, s, first.BaseID)
	idleBlock(t, s)
	pending := completeProjectBrief(t, s, "worker", idleOptions())
	runnerClaim(t, s, "worker", idleOptions(), "")
	parallelProject(t, s, "BBB")
	idleBlock(t, s)
	claim(completeProjectBrief(t, s, "worker", idleOptions()))
	runnerClaim(t, s, "worker", idleOptions(), "")
	// The first extra slot now falls within the shared eight. Its old
	// failed report must stay consumed when another report gets a slot.
	changeRecovery(t, s, oldest, func(j *GuildJob) { j.At = time.Now().Add(-25 * time.Hour).UTC().Format(time.RFC3339Nano) })
	claim(pending)
	runnerClaim(t, s, "worker", idleOptions(), "")
}

func TestVerificationExtraSlotConstraints(t *testing.T) {
	for _, scenario := range []string{"offline", "usage", "revoked", "new grant", "wrong installation", "project spent", "standard plan", "no plan", "member", "editor"} {
		t.Run(scenario, func(t *testing.T) {
			s, r, src := reverificationFixture(t, "waiting")
			s.Store.guild.Unlimited = true
			attempt := seedVerificationAttempts(t, s, 7)
			opts := idleOptions()
			switch scenario {
			case "offline":
				if err := s.Store.Read(func(tx *Tx) error {
					a := tx.personal(admin.ID)
					a.Seen = 0
					if tx.idleBrief(a, all[GuildJob](tx, guildRun), opts, time.Now().Unix()) != nil {
						t.Fatal("offline runner qualified")
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				// A new authenticated claim restores presence.
				job := runnerClaim(t, s, "worker", opts, "chat")
				if readAutonomous(t, s, job["id"].(string)).EvidenceFrom != src.ID {
					t.Fatal("missing bound recheck")
				}
				return
			case "usage":
				setGuildUsage(t, s, codex.Limits{Primary: &codex.Window{UsedPercent: 100}})
			case "revoked", "new grant":
				setHiringDelegation(t, s, false, 1)
				if scenario == "new grant" {
					setHiringDelegation(t, s, true, 2)
				}
			case "wrong installation":
				opts.Installation.ID = strings.Repeat("9", 32)
			case "standard plan":
				s.Store.guild.Unlimited = false
			case "no plan":
				s.Store.guild = nil
			case "member", "editor":
				if err := s.Store.Write(admin, func(tx *Tx) error {
					user, err := get[User](tx, "user", admin.ID)
					if err != nil {
						return err
					}
					user.Role = scenario
					return tx.put("user", user)
				}); err != nil {
					t.Fatal(err)
				}
			case "project spent":
				seedVerificationAttempts(t, s, 1)
				changeRecovery(t, s, attempt, func(j *GuildJob) { j.ProjectID, j.At = r.BaseID, Now() })
			}
			runnerClaim(t, s, "worker", opts, "")
			if scenario == "standard plan" || scenario == "no plan" || scenario == "editor" {
				// They still get the normal eighth check when capacity opens.
				changeRecovery(t, s, attempt, func(j *GuildJob) { j.At = time.Now().Add(-25 * time.Hour).UTC().Format(time.RFC3339Nano) })
				job := runnerClaim(t, s, "worker", opts, "chat")
				if readAutonomous(t, s, job["id"].(string)).EvidenceFrom != src.ID {
					t.Fatal("baseline check was not preserved")
				}
			}
		})
	}
}

func TestVerificationLastSlotSharedAcrossPairedWorkers(t *testing.T) {
	s, _ := hiringFixture(t, false)
	s.Store.guild.Unlimited = true
	setHiringDelegation(t, s, true, 0)
	one, two := idleOptions(), idleOptions()
	two.Installation.ID = strings.Repeat("b", 32)
	second := appendRunner(t, s, two, true)
	idleBlock(t, s)
	completeProjectBrief(t, s, "worker", one)
	parallelProject(t, s, "BBB")
	for _, msg := range []string{"Missing run history.", "Next step: Restore the test log.\nContext: A test needs verification.\nTried: The archived log expired.\nOnly you: Only the administrator can restore it.\nRecommendation: Restore this log."} {
		task := runnerClaim(t, s, second, two, "task")
		runnerEvent(t, s, second, task, codex.Event{Type: "result", Outcome: "block", Text: msg})
	}
	completeProjectBrief(t, s, second, two)
	seedVerificationAttempts(t, s, 15)
	type claim struct {
		token string
		job   map[string]any
		err   error
	}
	results := make(chan claim, 2)
	for key, opts := range map[string]GuildClaimOptions{"worker": one, second: two} {
		go func() {
			job, err := s.GuildClaimWithOptions(admin.ID, key, "byos", opts)
			results <- claim{key, job, err}
		}()
	}
	a, b := <-results, <-results
	if a.err != nil || b.err != nil || (a.job == nil) == (b.job == nil) {
		t.Fatal("expected one lease shared by both runners", a.err, b.err)
	}
	if a.job == nil {
		a = b
	}
	if readAutonomous(t, s, a.job["id"].(string)).VerificationOf == "" {
		t.Fatal("missing verification")
	}
	runnerEvent(t, s, a.token, a.job, codex.Event{Type: "error", Error: "unavailable"})
	runnerClaim(t, s, "worker", one, "")
	runnerClaim(t, s, second, two, "")
}

func TestVerificationProjectSlotsRespectAssignmentLimit(t *testing.T) {
	s, _ := hiringFixture(t, false)
	s.Store.guild.Unlimited = true
	setHiringDelegation(t, s, true, 0)
	seedVerificationAttempts(t, s, 8)
	src := idleBlock(t, s)
	changeRecovery(t, s, src.ID, func(j *GuildJob) { j.PriorTurns = 8 - j.Turns })
	completeProjectBrief(t, s, "worker", idleOptions())
	runnerClaim(t, s, "worker", idleOptions(), "")
}
