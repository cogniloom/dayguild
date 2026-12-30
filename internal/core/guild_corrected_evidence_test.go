package core

import (
	"strings"
	"testing"
)

func TestCorrectedArtifact(t *testing.T) {
	for _, scenario := range []string{"complete", "still waiting", "uncertain", "revoke", "downgrade", "old evidence", "different version", "failed check"} {
		t.Run(scenario, func(t *testing.T) {
			s, r := hiringFixture(t, false)
			s.Store.guild.Unlimited = true
			setHiringDelegation(t, s, true, 0)
			src := idleBlock(t, s)
			changeRecovery(t, s, src.ID, func(j *GuildJob) {
				j.PriorTurns = 7 - j.Turns
				if scenario == "uncertain" {
					j.State = "uncertain"
					j.AwaitEvidence = false
				}
			})
			src = readAutonomous(t, s, src.ID)
			prior, next, later := strings.Repeat("12", 32), strings.Repeat("34", 32), strings.Repeat("56", 32)
			submit := func(digest string) (string, error) {
				return s.GuildLocalReview(admin.ID, "worker", idleOptions().Installation.ID, GuildLocalEvidence{r.Key, r.Version, digest})
			}
			queueLocalReview(t, s, r, prior)
			first := runnerClaim(t, s, "worker", idleOptions(), "task")
			ev := localReviewEvent(prior)
			ev.Outcome = "block"
			if scenario == "failed check" {
				ev.Text = "No valid evidence"
			}
			recoveryEvent(t, s, first, ev)
			if scenario == "old evidence" {
				call(t, s, "comments.create", map[string]string{"recordId": r.ID, "body": "Requirements changed since the independent review."})
			}
			if scenario == "different version" {
				changeRecovery(t, s, src.ID, func(j *GuildJob) { j.SourceVersion++ })
			}
			switch scenario {
			case "failed check", "old evidence", "different version":
				if _, err := submit(next); err == nil {
					t.Fatal("stale or invalid check granted more work")
				}
				return
			}
			if state, err := submit(prior); err != nil || state != "done" {
				t.Fatal("repeated digest", state, err)
			}
			queueLocalReview(t, s, r, next)
			if _, err := submit(later); StatusOf(err) != 409 {
				t.Fatal("two simultaneous checks", err)
			}
			qa := runnerClaim(t, s, "worker", idleOptions(), "task")
			check := readAutonomous(t, s, qa["id"].(string))
			if check.PriorTurns != 8 || check.Turns != 1 || qa["reviewOnly"] != true || check.VerificationOf != src.ID || qa["publishResults"] == true || qa["interactive"] == true {
				t.Fatal("bad ninth turn")
			}
			ev = localReviewEvent(next)
			switch scenario {
			case "still waiting":
				ev.Outcome = "block"
			case "revoke":
				setHiringDelegation(t, s, false, 1)
			case "downgrade":
				s.Store.guild.Unlimited = false
			}
			if scenario == "revoke" {
				ev.ID, ev.Lease = qa["id"].(string), qa["lease"].(string)
				if err := s.GuildEvent(admin.ID, "worker", ev); StatusOf(err) != 409 {
					t.Fatal("late result after revocation", err)
				}
			} else {
				recoveryEvent(t, s, qa, ev)
			}
			if scenario == "complete" || scenario == "uncertain" {
				verifyLocalClose(t, s, r, src, next)
				return
			}
			if _, err := submit(later); err == nil {
				t.Fatal("tenth turn")
			}
			if err := s.Store.Read(func(tx *Tx) error {
				open, _ := get[Record](tx, "record", r.ID)
				if tx.closedTask(open) || tx.canResumeOnComment(src, admin.ID) {
					t.Fatal("closed or restarted a held task")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
