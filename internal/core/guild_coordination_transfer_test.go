package core

import (
	"slices"
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

func coordinationBlock(t *testing.T, description string) (*Service, *Record, *GuildJob) {
	t.Helper()
	s, r := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		return newTeammate(tx, "inspector", "Inspector", "Independent QA")
	}); err != nil {
		t.Fatal(err)
	}
	r.Title, r.Description, r.Assignees = "Validate the calendar", description, []string{"dawn"}
	r = call(t, s, "records.save", r).(*Record)
	claim := runnerClaim(t, s, "worker", idleOptions(), "task")
	completeAutonomous(t, s, claim, "block", "Next step: Make the source files accessible.\nContext: Missing checkout.\nTried: Inspected the project.\nOnly you: Only the administrator can restore it.\nRecommendation: Link the checkout.")
	j := readAutonomous(t, s, claim["id"].(string))
	if j.State != "blocked" || !j.AwaitEvidence {
		t.Fatal("expected a settled blocker")
	}
	return s, r, j
}

func transferBlock(s *Service, src *GuildJob, recipient string) error {
	return s.Store.Write(Principal{}, func(tx *Tx) error {
		a := tx.personal(admin.ID)
		a.DawnCoordinates = true
		if err := tx.put(guildPrivate, a); err != nil {
			return err
		}
		return tx.transferCoordination(admin, a, src, recipient)
	})
}

func TestCoordinationTransferPreservesBlockedAssignment(t *testing.T) {
	for _, mode := range []string{"source", "final check", "specialist", "specialist final check"} {
		t.Run(mode, func(t *testing.T) {
			description := ""
			if mode == "source" {
				description = "Await matched silent captures."
			}
			s, r, src := coordinationBlock(t, description)
			checks := 0
			var review *GuildJob
			if strings.HasPrefix(mode, "specialist") {
				changeRecovery(t, s, src.ID, func(j *GuildJob) {
					j.Text = "Calendar needs another pass."
					if mode == "specialist final check" {
						j.PriorTurns = 6 - j.Turns
					}
				})
				sendVerification(t, s, verificationClaim(t, s), repairGap(r, "The August schedule lacks Tuesday. Test the current calendar."))
				claim := runnerClaim(t, s, "worker", idleOptions(), "task")
				completeAutonomous(t, s, claim, "block", "Private partial work. Await an additional receipt.")
				src = readAutonomous(t, s, claim["id"].(string))
				if src.RepairAgent != "inspector" || src.RepairFrom == "" {
					t.Fatal("missing specialist turn")
				}
				if transferBlock(s, src, "writer") == nil {
					t.Fatal("lost the original specialist")
				}
			}
			if strings.HasSuffix(mode, "final check") {
				if mode == "final check" {
					changeRecovery(t, s, src.ID, func(j *GuildJob) { j.PriorTurns = 7 - j.Turns })
					src = readAutonomous(t, s, src.ID)
				}
				digest := strings.Repeat("12", 32)
				queueLocalReview(t, s, r, digest)
				claim := runnerClaim(t, s, "worker", idleOptions(), "task")
				result := localReviewEvent(digest)
				result.Outcome = "block"
				recoveryEvent(t, s, claim, result)
				review = readAutonomous(t, s, claim["id"].(string))
				if review.PriorTurns != 7 || review.State != "done" || len(review.Verifications) != 1 || review.Verifications[0].State != "waiting" {
					t.Fatal("expected a waiting receipt on the final turn")
				}
				checks = 1
			}
			if err := transferBlock(s, src, "inspector"); err != nil {
				t.Fatal(err)
			}
			if err := s.Store.Read(func(tx *Tx) error {
				current, err := get[Record](tx, "record", r.ID)
				if err != nil || current.Version != r.Version+1 || !slices.Equal(current.Assignees, []string{"inspector"}) ||
					current.Status != r.Status || current.Progress != r.Progress || current.Description != description || tx.closedTask(current) {
					t.Fatal("transfer changed the task beyond its assignee", err)
				}
				jobs := all[GuildJob](tx, guildRun)
				next := decisionCandidates(jobs)[decisionAssignment{r.ID, "inspector"}]
				if next == nil || !next.CoordinationTransfer || next.State != "blocked" || next.Text != src.Text ||
					next.HandoffFrom != src.ID || !next.NoReplay || !next.AwaitEvidence || !next.delegated(tx.personal(admin.ID)) ||
					next.SourceVersion != current.Version || next.Turns != src.Turns || next.PriorTurns != src.PriorTurns ||
					next.CoordinationChecks != checks || tx.localReviewTurns(next) != tx.localReviewTurns(src) ||
					next.RepairFrom != src.RepairFrom || next.RepairCheck != src.RepairCheck || next.RepairAgent != src.RepairAgent ||
					!slices.Equal(next.Trail, append(slices.Clone(src.Trail), "inspector")) ||
					next.ThreadID != "" || next.Lease != "" || next.CanApprove || next.Activity != nil || next.AgentMCP {
					t.Fatal("inconsistent successor or inherited runtime authority")
				}
				if slices.ContainsFunc(jobs, func(j *GuildJob) bool { return j.live() }) {
					t.Fatal("ownership change queued work")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				runnerClaim(t, s, "worker", idleOptions(), "")
			}
			if review != nil {
				if old := readAutonomous(t, s, review.ID); old.Version != review.Version || old.VerificationOf != src.ID || old.SourceVersion != r.Version || !slices.Equal(old.Verifications, review.Verifications) {
					t.Fatal("historical review changed or moved to the new assignment")
				}
			}
			if prior := readAutonomous(t, s, src.ID); prior.Version != src.Version || prior.State != "blocked" || prior.Text != src.Text {
				t.Fatal("original receipt changed")
			}
			row := readAttention(t, s, admin, 1)[0]
			if row.Text != src.Text || row.Verification != nil || row.AdditionalChecks != checks || row.ReviewTurnsRemaining == nil ||
				*row.ReviewTurnsRemaining != 8-src.Turns-src.PriorTurns-checks || row.AwaitEvidence != (checks == 0) {
				t.Fatal("lost the current blocker or restored spent turns")
			}
			if transferBlock(s, src, "inspector") == nil {
				t.Fatal("repeated the same transfer")
			}
		})
	}
}

func TestCoordinationTransferExclusions(t *testing.T) {
	for _, mode := range []string{"revoked", "stale", "live brief", "local review", "hold", "uncertain", "lease", "pending", "question", "decision", "other member", "token", "paused", "cycle", "scheduled", "wrong installation"} {
		t.Run(mode, func(t *testing.T) {
			description := ""
			if mode == "hold" {
				description = "Do not reassign the task."
			}
			s, r, src := coordinationBlock(t, description)
			switch mode {
			case "revoked":
				setHiringDelegation(t, s, false, 1)
				setHiringDelegation(t, s, true, 2)
			case "stale":
				changeRecovery(t, s, src.ID, func(j *GuildJob) { j.Text += " More evidence." })
			case "live brief":
				runnerClaim(t, s, "worker", idleOptions(), "chat")
			case "local review":
				queueLocalReview(t, s, r, strings.Repeat("b3", 32))
			case "paused":
				setGuildPause(t, s, r.BaseID, true)
			case "hold":
			default:
				changeRecovery(t, s, src.ID, func(j *GuildJob) {
					switch mode {
					case "uncertain":
						j.State = "uncertain"
					case "lease":
						j.Lease = "live"
					case "pending":
						j.Pending = &codex.Control{}
					case "question":
						j.Question = &codex.Question{}
					case "decision":
						j.Decision = &guildDecisionReply{}
					case "other member":
						j.Owner = "another"
					case "token":
						j.TokenScope = "read"
					case "cycle":
						j.Trail = []string{"inspector", "dawn"}
					case "scheduled":
						j.CheckAfter = 1
					case "wrong installation":
						j.InstallationID = strings.Repeat("c", 32)
					}
				})
				src = readAutonomous(t, s, src.ID)
			}
			if err := transferBlock(s, src, "inspector"); err == nil {
				t.Fatal("ineligible transfer accepted")
			}
			if err := s.Store.Read(func(tx *Tx) error {
				current, err := get[Record](tx, "record", r.ID)
				if err != nil || current.Version != r.Version || tx.dawnCoordinates() {
					t.Fatal("failed transfer partially committed")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
