package core

import (
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

func TestAttentionAndDawnShowRemainingChecks(t *testing.T) {
	s, r := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	src := idleBlock(t, s)
	changeRecovery(t, s, src.ID, func(j *GuildJob) { j.PriorTurns = 7 - j.Turns })
	check := func(want int) {
		t.Helper()
		d := readAttention(t, s, admin, 1)[0]
		if d.AssignmentTurns != 7 || d.AdditionalChecks != 1-want || d.ReviewTurnsRemaining == nil || *d.ReviewTurnsRemaining != want || (want == 0 && d.AwaitEvidence) || d.ReviewStale {
			t.Fatalf("inconsistent attention row %+v", d)
		}
		if err := s.Store.Read(func(tx *Tx) error {
			chat := newGuildJob(admin.ID, "chat")
			chat.AgentMCP = true
			value, err := tx.dawnLookup(admin, chat, "TST", r.Key)
			if err != nil {
				return err
			}
			row := value.(dawnLookupResult).Projects[0].Sample[0]
			if row.Key != r.Key || row.MemberRunTurns != 7 || row.MemberReviewTurnsRemaining == nil || *row.MemberReviewTurnsRemaining != want || (want == 0 && row.MemberRunNeeds != "turn limit") {
				t.Fatalf("wrong usage or assignment history %+v", row)
			}
			chat.TokenID = "scoped"
			value, err = tx.dawnLookup(admin, chat, "TST", r.Key)
			if err != nil {
				return err
			}
			if strings.Contains(string(mustJSON(value)), "memberReviewTurnsRemaining") {
				t.Fatal("exposed private budget")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	check(1)
	digest := strings.Repeat("07", 32)
	queueLocalReview(t, s, r, digest)
	check(0)
	qa := runnerClaim(t, s, "worker", idleOptions(), "task")
	event := localReviewEvent(digest)
	event.Outcome = "block"
	recoveryEvent(t, s, qa, event)
	check(0)
	setHiringDelegation(t, s, false, 1)
	if row := readAttention(t, s, admin, 1)[0]; row.ReviewTurnsRemaining != nil || row.ReviewStale {
		t.Fatal("kept revoked status")
	}
}

func TestAttentionMarksExpiredCheckWithoutItsAdvice(t *testing.T) {
	s, r := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	idleBlock(t, s)
	sibling := call(t, s, "records.save", Record{BaseID: r.BaseID, Kind: "task", Title: "Check downstream change", Description: "Depends on " + r.Key, Status: "backlog", Priority: "normal", Assignees: []string{"writer"}}).(*Record)
	idleBlock(t, s)
	sendVerification(t, s, verificationClaim(t, s), repairGap(r, "The report could not be located."), guildVerification{Key: sibling.Key, Version: sibling.Version, State: "waiting", Action: "Find the missing report.", Text: "Obsolete private note."})
	for _, row := range readAttention(t, s, admin, 2) {
		if row.ReviewStale || row.Verification == nil {
			t.Fatal("current result marked stale")
		}
	}
	digest := strings.Repeat("05", 32)
	queueLocalReview(t, s, r, digest)
	qa := runnerClaim(t, s, "worker", idleOptions(), "task")
	recoveryEvent(t, s, qa, localReviewEvent(digest))
	stale := readAttention(t, s, admin, 1)[0]
	if stale.Key != sibling.Key || !stale.ReviewStale || stale.Verification != nil || strings.Contains(string(mustJSON(stale)), "Obsolete private note.") {
		t.Fatalf("expected expired check without advice: %+v", stale)
	}
	digest = strings.Repeat("08", 32)
	queueLocalReview(t, s, sibling, digest)
	if next := readAttention(t, s, admin, 1)[0]; next.ReviewStale || next.Verification == nil || next.Verification.State != "running" {
		t.Fatal("new check hidden by stale one")
	}
	qa = runnerClaim(t, s, "worker", idleOptions(), "task")
	recoveryEvent(t, s, qa, codex.Event{Type: "error", Error: "failed"})
}

func TestAttentionArtifactRecheck(t *testing.T) {
	s, r := hiringFixture(t, false)
	s.Store.guild.Unlimited = true
	setHiringDelegation(t, s, true, 0)
	src := idleBlock(t, s)
	changeRecovery(t, s, src.ID, func(j *GuildJob) { j.PriorTurns = 7 - j.Turns })
	check := func(want bool, checks int) {
		t.Helper()
		d := readAttention(t, s, admin, 1)[0]
		if d.ArtifactRecheck != want || d.ReviewTurnsRemaining == nil || *d.ReviewTurnsRemaining != 0 ||
			d.AssignmentTurns != 7 || d.AdditionalChecks != checks || d.AwaitEvidence {
			t.Fatalf("incorrect status for %d checks: %+v", checks, d)
		}
		if err := s.Store.Read(func(tx *Tx) error {
			chat := newGuildJob(admin.ID, "chat")
			chat.AgentMCP = true
			value, err := tx.dawnLookup(admin, chat, "TST", r.Key)
			if err != nil {
				return err
			}
			row := value.(dawnLookupResult).Projects[0].Sample[0]
			if row.MemberArtifactRecheck != want || row.MemberReviewTurnsRemaining == nil || *row.MemberReviewTurnsRemaining != 0 ||
				(row.MemberRunNeeds == "corrected evidence") != want {
				t.Fatalf("Dawn disagrees with attention: %+v", row)
			}
			chat.TokenID = "scoped"
			value, err = tx.dawnLookup(admin, chat, "TST", r.Key)
			if err != nil {
				return err
			}
			if strings.Contains(string(mustJSON(value)), "memberArtifactRecheck") {
				t.Fatal("exposed private review state")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	digest := strings.Repeat("07", 32)
	queueLocalReview(t, s, r, digest)
	check(false, 1)
	qa := runnerClaim(t, s, "worker", idleOptions(), "task")
	event := localReviewEvent(digest)
	event.Outcome = "block"
	recoveryEvent(t, s, qa, event)
	check(true, 1)
	queueLocalReview(t, s, r, strings.Repeat("08", 32))
	check(false, 2)
}

func TestAttentionShowsCurrentSpecialistBlocker(t *testing.T) {
	for _, report := range []struct {
		text string
		wait bool
	}{
		{"The signed build is still unavailable.", true},
		{"Next step: Authorize access to the build.\nThe signed build is still unavailable.", false},
		{"The build is private.\nOnly you: Please authorize access.", false},
	} {
		s, r := hiringFixture(t, false)
		setHiringDelegation(t, s, true, 0)
		idleBlock(t, s)
		sendVerification(t, s, verificationClaim(t, s), repairGap(r, "Find the original report."))
		claim := runnerClaim(t, s, "worker", idleOptions(), "task")
		completeAutonomous(t, s, claim, "block", report.text)
		item := readAttention(t, s, admin, 1)[0]
		if item.Verification != nil || item.SpecialistWaiting != report.wait || item.Text != report.text {
			t.Fatalf("expected the current specialist result, got %+v", item)
		}
	}
}

func TestAttentionRecheckRequiresCurrentEvidence(t *testing.T) {
	s, r := hiringFixture(t, false)
	s.Store.guild.Unlimited = true
	setHiringDelegation(t, s, true, 0)
	src := idleBlock(t, s)
	changeRecovery(t, s, src.ID, func(j *GuildJob) {
		j.PriorTurns, j.State, j.AwaitEvidence = 7-j.Turns, "uncertain", false
	})
	digest := strings.Repeat("12", 32)
	queueLocalReview(t, s, r, digest)
	qa := runnerClaim(t, s, "worker", idleOptions(), "task")
	event := localReviewEvent(digest)
	event.Outcome = "block"
	recoveryEvent(t, s, qa, event)
	check := func(want bool) {
		t.Helper()
		if d := readAttention(t, s, admin, 1)[0]; d.ArtifactRecheck != want || d.ReviewStale == want {
			t.Fatalf("incorrect artifact status: %+v", d)
		}
		if err := s.Store.Read(func(tx *Tx) error {
			chat := newGuildJob(admin.ID, "chat")
			chat.AgentMCP = true
			value, err := tx.dawnLookup(admin, chat, "TST", r.Key)
			if err != nil {
				return err
			}
			row := value.(dawnLookupResult).Projects[0].Sample[0]
			if row.MemberArtifactRecheck != want || row.MemberRunNeeds != "check outcome" {
				t.Fatalf("incorrect status for interrupted work: %+v", row)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	check(true)
	call(t, s, "comments.create", evidenceCommentInput(r, "Changed requirements."))
	check(false)
}
