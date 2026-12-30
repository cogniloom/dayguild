package core

import (
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

func TestRepairFromDawnUsesVisibleSpecialist(t *testing.T) {
	for _, mode := range []string{"valid", "revoked", "archive", "duplicate", "previous", "explicit wait"} {
		t.Run(mode, func(t *testing.T) {
			s, r := hiringFixture(t, false)
			setHiringDelegation(t, s, true, 0)
			if err := s.Store.Write(admin, func(tx *Tx) error {
				if mode == "duplicate" {
					if err := newTeammate(tx, "otherQA", "Additional reviewer", "Independent QA"); err != nil {
						return err
					}
				}
				return newTeammate(tx, "inspector", "Inspector", "Independent QA")
			}); err != nil {
				t.Fatal(err)
			}
			r.Title = "Validate the calendar"
			if mode == "explicit wait" {
				r.Title += " at the next authorized transfer"
			}
			r.Assignees = []string{"dawn"}
			r = call(t, s, "records.save", r).(*Record)
			first := runnerClaim(t, s, "worker", idleOptions(), "task")
			completeAutonomous(t, s, first, "block", "Next step: Check the draft.\nContext: Dates need verification.\nTried: The archived log expired.\nOnly you: Only the administrator can restore it.\nRecommendation: Restore this log.")
			if mode == "previous" {
				changeRecovery(t, s, first["id"].(string), func(j *GuildJob) { j.Trail = []string{"inspector", "dawn"} })
			}
			sendVerification(t, s, verificationClaim(t, s), repairGap(r, "The August schedule lacks Tuesday. Test the current calendar."))
			if mode == "duplicate" || mode == "previous" || mode == "explicit wait" {
				runnerClaim(t, s, "worker", idleOptions(), "")
				return
			}
			other := idleOptions()
			other.Installation.ID = strings.Repeat("b", 32)
			runnerClaim(t, s, "worker", other, "")
			c := runnerClaim(t, s, "worker", idleOptions(), "task")
			j := readAutonomous(t, s, c["id"].(string))
			if j.ID == "" || j.AgentID != "dawn" || j.workerRole() != "inspector" || !strings.Contains(c["prompt"].(string), "Inspector") || strings.Contains(c["prompt"].(string), "authorizedRecipients") {
				t.Fatal("specialist routing failed")
			}
			if mode == "valid" {
				completeRepairTurn(t, s, c, "commandExecution", "Added Tuesday.")
				// A different installation cannot collect the independent review.
				runnerClaim(t, s, "worker", other, "")
				qa := runnerClaim(t, s, "worker", idleOptions(), "task")
				if qa["reviewOnly"] != true {
					t.Fatal("missing fresh review")
				}
				completeAutonomous(t, s, qa, "complete", "No evidence.")
				if detail(t, s, r.ID).Version != r.Version || readAutonomous(t, s, qa["id"].(string)).State != "blocked" {
					t.Fatal("closed on an unsupported assurance")
				}
				runnerClaim(t, s, "worker", idleOptions(), "")
				return
			}
			if mode == "revoked" {
				setHiringDelegation(t, s, false, 1)
			} else if err := s.Store.Write(admin, func(tx *Tx) error {
				x, err := get[Resource](tx, "resource", "inspector")
				if err != nil {
					return err
				}
				x.Archived = true
				return tx.put("resource", x)
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.GuildMCPActor(c["chatMcpToken"].(string)); err == nil {
				t.Fatal("stale worker could use MCP")
			}
			if readAutonomous(t, s, j.ID).State == "running" {
				recoveryEvent(t, s, c, codex.Event{Type: "result", Outcome: "complete", Text: "Unexpected"})
			}
			if detail(t, s, r.ID).Version != r.Version || readAutonomous(t, s, j.ID).State == "submitted" {
				t.Fatal("accepted a stale result")
			}
		})
	}
}

func TestRepairDefersAndRespectsSingleLease(t *testing.T) {
	for _, tc := range []string{"deadline", "external", "no source", "interactive", "cap"} {
		t.Run(tc, func(t *testing.T) {
			s, r := hiringFixture(t, false)
			setHiringDelegation(t, s, true, 0)
			if tc == "deadline" {
				r.Description = "Check the draft. Wait until Friday."
				r = call(t, s, "records.save", r).(*Record)
			}
			src := idleBlock(t, s)
			if tc == "no source" {
				changeRecovery(t, s, src.ID, func(j *GuildJob) { j.Text = "Next step: Connect the repository." })
			}
			gap := repairGap(r, "The draft lacks a calendar row.")
			if tc == "external" {
				gap.Text = "The external check is still running."
			}
			sendVerification(t, s, verificationClaim(t, s), gap)
			if tc == "cap" {
				if err := s.Store.Write(admin, func(tx *Tx) error {
					for i := 0; i < dailyBriefLimit; i++ {
						j := newGuildJob(admin.ID, "task")
						j.RecordID = ID()
						j.RepairVersion = 1 // The member already retried and cleared the runtime marker.
						j.State = "cancelled"
						if err := tx.put(guildRun, j); err != nil {
							return err
						}
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			if tc != "interactive" {
				runnerClaim(t, s, "worker", idleOptions(), "")
				return
			}
			c := runnerClaim(t, s, "worker", idleOptions(), "task")
			for _, event := range []codex.Event{{Interactive: true}, {Ack: "unexpected"}, {Question: &codex.Question{RequestID: "unexpected"}}} {
				event.Type, event.ID, event.Lease = "progress", c["id"].(string), c["lease"].(string)
				if err := s.GuildEvent(admin.ID, "worker", event); err == nil {
					t.Fatal("accepted interactive event")
				}
			}
			runnerClaim(t, s, "worker", idleOptions(), "")
			completeAutonomous(t, s, c, "continue", "The draft needs another row.")
			runnerClaim(t, s, "worker", idleOptions(), "")
			if rows := readAttention(t, s, admin, 1); rows[0].Verification != nil || !rows[0].SpecialistWaiting || rows[0].Text != "The draft needs another row." {
				t.Fatal("a partial result without a member request added to the review count")
			}
		})
	}
}
