package core

import (
	"github.com/cogniloom/dayguild/internal/codex"
	"strings"
	"testing"
)

func localReviewEvent(digest string) codex.Event {
	return codex.Event{Type: "result", Outcome: "complete", Text: digest + "\nChecked the revised artifact against each row in the test report.", ThreadID: "independent", TurnID: "checked", Activity: &codex.Activity{Status: "completed", Items: []codex.ActivityItem{{ID: "probe", Type: "commandExecution", Status: "completed"}}}}
}

func queueLocalReview(t *testing.T, s *Service, r *Record, digest string) {
	t.Helper()
	for range 2 {
		state, err := s.GuildLocalReview(admin.ID, "worker", idleOptions().Installation.ID, GuildLocalEvidence{r.Key, r.Version, digest})
		if err != nil || state != "queued" {
			t.Fatal("failed to queue or deduplicate evidence", err, state)
		}
	}
}

func TestLocalReviewBlockedSpecialist(t *testing.T) {
	s, r := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	idleBlock(t, s)
	sendVerification(t, s, verificationClaim(t, s), repairGap(r, "The report could not be located."))
	claim := runnerClaim(t, s, "worker", idleOptions(), "task")
	recoveryEvent(t, s, claim, codex.Event{Type: "result", Outcome: "block", Text: "Private partial attempt. The revised artifact needs a test report."})
	src := readAutonomous(t, s, claim["id"].(string))
	if src.RepairFrom == "" || !src.AwaitEvidence {
		t.Fatal("missing blocked specialist")
	}
	digest := strings.Repeat("b1", 32)
	queueLocalReview(t, s, r, digest)
	qa := runnerClaim(t, s, "worker", idleOptions(), "task")
	if qa["reviewOnly"] != true || qa["executionAllowed"] != true || qa["interactive"] == true || qa["humanApproval"] == true || qa["publishResults"] == true || qa["threadId"] != "" || !strings.Contains(qa["prompt"].(string), digest) || strings.Contains(qa["prompt"].(string), "Private partial attempt") {
		t.Fatal("incorrect local review scope")
	}
	reader, err := s.GuildMCPActor(qa["chatMcpToken"].(string))
	if err != nil || reader.GuildMCPWritable() {
		t.Fatal("expected read-only tool access", err)
	}
	recoveryEvent(t, s, qa, localReviewEvent(digest))
	runnerClaim(t, s, "worker", idleOptions(), "")
	if cur := readAutonomous(t, s, src.ID); cur.Version != src.Version || cur.State != "blocked" {
		t.Fatal("source changed")
	}
	verifyLocalClose(t, s, r, src, digest)
}

func verifyLocalClose(t *testing.T, s *Service, r *Record, src *GuildJob, digest string) {
	t.Helper()
	if err := s.Store.Read(func(tx *Tx) error {
		done, err := get[Record](tx, "record", r.ID)
		if err != nil || !tx.closedTask(done) || done.Progress != 100 || done.Version != r.Version+1 {
			t.Fatal("unverified change or missing close", err)
		}
		qa := decisionCandidates(all[GuildJob](tx, guildRun))[decisionAssignment{r.ID, src.AgentID}]
		if qa.AutonomyRole != "qa" || qa.AutonomyFrom != src.ID || qa.State != "done" || len(qa.Verifications) != 1 || qa.Verifications[0].Reference != "sha256:"+digest {
			t.Fatal("missing private receipt")
		}
		for _, c := range all[Comment](tx, "comment") {
			if strings.Contains(c.Body, digest) || strings.Contains(c.Body, "each row") {
				t.Fatal("private review leaked")
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestLocalReviewInterruptionAndGuards(t *testing.T) {
	for _, scenario := range []string{"verified", "no command", "wrong digest", "blocked", "wrong version", "bad token", "wrong installation", "revoked", "comment", "unconfirmed", "limit", "wrong pairing", "newer grant", "stale assignment"} {
		t.Run(scenario, func(t *testing.T) {
			s, r := hiringFixture(t, false)
			setHiringDelegation(t, s, true, 0)
			task := runnerClaim(t, s, "worker", idleOptions(), "task")
			recoveryEvent(t, s, task, codex.Event{Type: "progress", ThreadID: "t", TurnID: "z", Activity: &codex.Activity{Diff: "private activity"}})
			changeRecovery(t, s, task["id"].(string), func(j *GuildJob) { j.Until = 1 })
			if err := s.ExpireGuildLeases(); err != nil {
				t.Fatal(err)
			}
			src := readAutonomous(t, s, task["id"].(string))
			if src.State != "uncertain" {
				t.Fatal("expected interrupted assignment")
			}
			digest := strings.Repeat("d3", 32)
			ref := GuildLocalEvidence{r.Key, r.Version, digest}
			token, install := "worker", idleOptions().Installation.ID
			switch scenario {
			case "bad token":
				token = "other"
			case "wrong installation":
				install = strings.Repeat("9", 32)
			case "wrong version":
				ref.Version++
			case "unconfirmed":
				changeRecovery(t, s, src.ID, func(j *GuildJob) { j.LiveReplies = []guildDecisionReply{{Unconfirmed: true}} })
			case "limit":
				changeRecovery(t, s, src.ID, func(j *GuildJob) { j.PriorTurns = 7 })
			case "newer grant":
				changeRecovery(t, s, src.ID, func(j *GuildJob) { j.DelegationVersion++ })
			case "wrong pairing":
				token = appendRunner(t, s, idleOptions(), true)
			default:
				queueLocalReview(t, s, r, digest)
				qa := runnerClaim(t, s, "worker", idleOptions(), "task")
				if qa["id"] == src.ID || qa["reviewOnly"] != true || !strings.Contains(qa["prompt"].(string), `"interrupted":true`) {
					t.Fatal("interrupted run replayed")
				}
				ev := localReviewEvent(digest)
				switch scenario {
				case "no command":
					ev.Activity.Items[0].Type = "webSearch"
				case "wrong digest":
					ev.Text = "wrong\nThe other artifact passed its tests."
				case "blocked":
					ev.Outcome = "block"
				case "revoked":
					setHiringDelegation(t, s, false, 1)
				case "comment":
					call(t, s, "comments.create", map[string]string{"recordId": r.ID, "body": "New relevant evidence"})
				case "stale assignment":
					changeRecovery(t, s, src.ID, func(j *GuildJob) { j.SourceVersion++ })
				}
				if scenario == "revoked" {
					ev.ID, ev.Lease = qa["id"].(string), qa["lease"].(string)
					if err := s.GuildEvent(admin.ID, "worker", ev); StatusOf(err) != 409 {
						t.Fatal("late result after revocation", err)
					}
				} else {
					recoveryEvent(t, s, qa, ev)
				}
				if cur := readAutonomous(t, s, src.ID); cur.State != "uncertain" || cur.Turns != src.Turns {
					t.Fatal("interrupted task changed")
				}
				if scenario == "verified" {
					verifyLocalClose(t, s, r, src, digest)
					return
				}
				if err := s.Store.Read(func(tx *Tx) error {
					open, _ := get[Record](tx, "record", r.ID)
					if tx.closedTask(open) {
						t.Fatal("unverified task closed")
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				return
			}
			if state, err := s.GuildLocalReview(admin.ID, token, install, ref); err == nil || state != "" {
				t.Fatal("unexpected permission", state)
			}
		})
	}
}

func TestLocalReviewConsumesLastTurn(t *testing.T) {
	s, r := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	src := idleBlock(t, s)
	changeRecovery(t, s, src.ID, func(j *GuildJob) { j.PriorTurns = 7 - j.Turns })
	digest := strings.Repeat("07", 32)
	queueLocalReview(t, s, r, digest)
	qa := runnerClaim(t, s, "worker", idleOptions(), "task")
	event := localReviewEvent(digest)
	event.Outcome = "block"
	recoveryEvent(t, s, qa, event)
	if _, err := s.GuildLocalReview(admin.ID, "worker", idleOptions().Installation.ID, GuildLocalEvidence{r.Key, r.Version, strings.Repeat("08", 32)}); StatusOf(err) != 429 {
		t.Fatal("allowed another turn", err)
	}
	src = readAutonomous(t, s, src.ID)
	if err := s.Store.Read(func(tx *Tx) error {
		if tx.canResumeOnComment(src, admin.ID) {
			t.Fatal("allowed a ninth turn via a comment")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestLocalReviewPreservesSiblingVerification(t *testing.T) {
	s, r := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	idleBlock(t, s)
	other := parallelTask(t, s, r.BaseID)
	sibling := idleBlock(t, s)
	manual := parallelTask(t, s, r.BaseID)
	wait := idleBlock(t, s)
	action := repairGap(manual, "The original files are private.")
	action.Action = "Restore the source files."
	sendVerification(t, s, verificationClaim(t, s), repairGap(r, "Monday is missing."), repairGap(other, "Friday is missing."), action)
	check := func(n int) {
		t.Helper()
		for _, row := range readAttention(t, s, admin, n) {
			if row.ID == wait.ID && row.Verification != nil && *row.Verification == action {
				return
			}
		}
		t.Fatal("the current sibling lost its member action")
	}
	check(3)
	digest := strings.Repeat("12", 32)
	queueLocalReview(t, s, r, digest)
	check(3)
	qa := runnerClaim(t, s, "worker", idleOptions(), "task")
	recoveryEvent(t, s, qa, localReviewEvent(digest))
	check(2)
	claim := runnerClaim(t, s, "worker", idleOptions(), "task")
	if j := readAutonomous(t, s, claim["id"].(string)); j.RepairFrom != sibling.ID {
		t.Fatal("unaffected sibling lost its independent repair")
	}
	check(1)
}

func TestLocalReviewNewArtifactWithinBudget(t *testing.T) {
	s, r := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	src := idleBlock(t, s)
	changeRecovery(t, s, src.ID, func(j *GuildJob) { j.PriorTurns = 6 - j.Turns })
	first, next := strings.Repeat("13", 32), strings.Repeat("14", 32)
	queueLocalReview(t, s, r, first)
	qa := runnerClaim(t, s, "worker", idleOptions(), "task")
	submit := func(digest string) (string, error) {
		return s.GuildLocalReview(admin.ID, "worker", idleOptions().Installation.ID, GuildLocalEvidence{r.Key, r.Version, digest})
	}
	if _, err := submit(next); StatusOf(err) != 409 {
		t.Fatal("accepted simultaneous reviews of one issue", err)
	}
	event := localReviewEvent(first)
	event.Outcome = "block"
	recoveryEvent(t, s, qa, event)
	if state, err := submit(first); err != nil || state != "done" {
		t.Fatal("did not return the existing check", state, err)
	}
	queueLocalReview(t, s, r, next)
	qa = runnerClaim(t, s, "worker", idleOptions(), "task")
	if j := readAutonomous(t, s, qa["id"].(string)); j.LocalEvidence != next || j.PriorTurns != 7 || j.Turns != 1 {
		t.Fatal("new artifact did not get exactly the remaining turn")
	}
	if state, err := submit(first); err != nil || state != "done" {
		t.Fatal("new artifact obscured the prior receipt", state, err)
	}
	recoveryEvent(t, s, qa, localReviewEvent(next))
	verifyLocalClose(t, s, r, src, next)
}

func TestLocalReviewChargeScopedToRecordVersion(t *testing.T) {
	s, r := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	src := idleBlock(t, s)
	changeRecovery(t, s, src.ID, func(j *GuildJob) { j.PriorTurns = 7 - j.Turns })
	digest := strings.Repeat("15", 32)
	queueLocalReview(t, s, r, digest)
	qa := runnerClaim(t, s, "worker", idleOptions(), "task")
	event := localReviewEvent(digest)
	event.Outcome = "block"
	recoveryEvent(t, s, qa, event)
	r.Title = "Revised schedule"
	r = call(t, s, "records.save", r).(*Record)
	if _, err := s.GuildAction(admin, "job", GuildAction{Action: "retry", ID: src.ID}); err != nil {
		t.Fatal(err)
	}
	retry := runnerClaim(t, s, "worker", idleOptions(), "task")
	if retry["id"] != src.ID || r.Version == src.SourceVersion {
		t.Fatal("expected a fresh record version using the original assignment ID")
	}
	recoveryEvent(t, s, retry, codex.Event{Type: "error", Uncertain: true, Error: "Connection lost."})
	queueLocalReview(t, s, r, digest)
	qa = runnerClaim(t, s, "worker", idleOptions(), "task")
	if j := readAutonomous(t, s, qa["id"].(string)); j.PriorTurns != 1 || j.SourceVersion != r.Version {
		t.Fatal("a prior record version spent the new assignment's budget")
	}
}

func TestLocalReviewCancelledBeforeLeaseReleasesTurn(t *testing.T) {
	s, r := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	src := idleBlock(t, s)
	changeRecovery(t, s, src.ID, func(j *GuildJob) { j.PriorTurns = 7 - j.Turns })
	queueLocalReview(t, s, r, strings.Repeat("16", 32))
	o, report := workspaceFixture()
	if _, err := s.ReportWorkspaces(admin.ID, "worker", o, report); err != nil {
		t.Fatal(err)
	}
	link := WorkspaceLink{ProjectID: r.BaseID, SourceID: report.Sources[0].ID}
	if err := s.LinkWorkspace(admin, report.InstallationID, link, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.LinkWorkspace(admin, report.InstallationID, WorkspaceLink{ProjectID: r.BaseID}, link.SourceID); err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("17", 32)
	queueLocalReview(t, s, r, digest)
	qa := runnerClaim(t, s, "worker", idleOptions(), "task")
	if j := readAutonomous(t, s, qa["id"].(string)); j.PriorTurns != 7 || j.LocalEvidence != digest {
		t.Fatal("the unclaimed workspace cancellation spent the last turn")
	}
	recoveryEvent(t, s, qa, localReviewEvent(digest))
	verifyLocalClose(t, s, r, src, digest)
}

func TestLocalReviewDoesNotReplaceLiveOrRebindStaleVerification(t *testing.T) {
	s, r := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	idleBlock(t, s)
	other := parallelTask(t, s, r.BaseID)
	idleBlock(t, s)
	group := verificationClaim(t, s)
	digest := strings.Repeat("18", 32)
	ref := GuildLocalEvidence{r.Key, r.Version, digest}
	if _, err := s.GuildLocalReview(admin.ID, "worker", idleOptions().Installation.ID, ref); StatusOf(err) != 409 {
		t.Fatal("displaced an active grouped review", err)
	}
	sendVerification(t, s, group, repairGap(r, "Monday is missing."), repairGap(other, "Friday is missing."))
	other.Title = "Changed acceptance criteria"
	call(t, s, "records.save", other)
	queueLocalReview(t, s, r, digest)
	if j := readAutonomous(t, s, group["id"].(string)); j.State != "done" || len(j.VerificationInputs) != 0 {
		t.Fatal("rebound a stale grouped verdict to different requirements")
	}
}
