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
