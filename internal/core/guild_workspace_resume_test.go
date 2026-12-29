package core

import (
	"github.com/cogniloom/dayguild/internal/codex"
	"strings"
	"testing"
)

func TestWorkspaceReadyResumesOnlySourceWaits(t *testing.T) {
	for _, msg := range []string{"Workspace lacks the application checkout.", "No usable Git checkout was found.", "Waiting for a device test.", "Repository found. No device available."} {
		t.Run(msg, func(t *testing.T) {
			s, r := queueFixture(t, true)
			c := claimQueueTask(t, s)
			if e := s.GuildEvent(admin.ID, "worker", codex.Event{ID: c["id"].(string), Lease: c["lease"].(string), Type: "result", Outcome: "block", Text: msg}); e != nil {
				t.Fatal(e)
			}
			// A previous directory inspection forbids transport replay, but
			// the member has explicitly provided new source material.
			if err := s.Store.Write(admin, func(tx *Tx) error {
				j, err := get[GuildJob](tx, guildRun, c["id"].(string))
				if err != nil {
					return err
				}
				j.NoReplay = true
				return tx.put(guildRun, j)
			}); err != nil {
				t.Fatal(err)
			}
			wake := func(project string) {
				if err := s.Store.Write(Principal{}, func(tx *Tx) error { return tx.wakeWorkspaceWaits(admin.ID, project) }); err != nil {
					t.Fatal(err)
				}
			}
			wake("another")
			idleEvidenceWorker(t, s)
			wake(r.BaseID)
			wake(r.BaseID)
			if strings.Contains(msg, "device") {
				idleEvidenceWorker(t, s)
				return
			}
			next := claimQueueTask(t, s)
			if next["id"] == c["id"] || !strings.Contains(next["prompt"].(string), msg) || !strings.Contains(next["instructions"].(string), "linked a project workspace") {
				t.Fatal(next)
			}
		})
	}
}

func TestWorkspaceRequestResumesRelatedBlocksOnOneConfirmedLink(t *testing.T) {
	s, r := queueFixture(t, true)
	o, v := workspaceFixture()
	link := WorkspaceLink{ProjectID: r.BaseID, SourceID: v.Sources[0].ID}
	jobs := map[string]bool{}
	for i, msg := range []string{
		"Next step: Make the integrated test source available in this workspace.",
		"Next step: Mount the client checkout and its evidence folder.",
		"Next step: Connect the scheduling repository.",
		"Next step: Make the build checkout accessible.",
		"Next step: Make the test account available to the team.",
		"Next step: Connect a physical phone.\nTried: Read the checkout.",
		"Next step: Confirm the deployment.\nNext step: Mount the test repository.",
	} {
		if i > 0 {
			parallelTask(t, s, r.BaseID)
		}
		j := runnerClaim(t, s, "worker", o, "task")
		completeAutonomous(t, s, j, "block", msg)
		if i < 4 {
			jobs[j["id"].(string)] = true
		}
	}
	report := func() {
		t.Helper()
		if _, err := s.ReportWorkspaces(admin.ID, "worker", o, v); err != nil {
			t.Fatal(err)
		}
	}
	report()
	if err := s.LinkWorkspace(admin, v.InstallationID, link, ""); err != nil {
		t.Fatal(err)
	}
	runnerClaim(t, s, "worker", o, "")
	v.Bound = []WorkspaceBinding{{r.BaseID, "managed", link.SourceID}}
	report()
	report()
	for len(jobs) > 0 {
		job := runnerClaim(t, s, "worker", o, "task")
		next := readAutonomous(t, s, job["id"].(string))
		if !jobs[next.EvidenceFrom] || job["workspaceSourceId"] != link.SourceID || !next.WorkspaceChanged || next.PriorTurns != 1 {
			t.Fatal("resumed unrelated work, changed source or reset turn budget")
		}
		delete(jobs, next.EvidenceFrom)
		completeAutonomous(t, s, job, "block", "Still waiting for the device.")
	}
	runnerClaim(t, s, "worker", o, "")
}
