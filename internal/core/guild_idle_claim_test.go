package core

import (
	"testing"
	"time"
)

// Pending work in one shared checkout should not consume every free slot.
// Exercise both a deferred review and a missed pre-dispatch assignment.
func TestGuildIdleSlotWhileAnotherProjectIsBusy(t *testing.T) {
	for _, kind := range []string{"review", "assignment"} {
		t.Run(kind, func(t *testing.T) {
			s, r := queueFixture(t, kind == "review")
			if kind == "review" {
				submitQueueResult(t, s, "complete", "")
			}
			setHiringDelegation(t, s, true, 0)
			busy := parallelProject(t, s, "BBB")
			queued := parallelTask(t, s, busy.BaseID)
			active := claimAutonomous(t, s)
			if active["projectId"] != busy.BaseID {
				t.Fatal("ordinary queued task lost priority")
			}
			other := claimAutonomous(t, s)
			if other["projectId"] != r.BaseID || (other["reviewOnly"] == true) != (kind == "review") {
				t.Fatal("free slot did not receive independent work")
			}
			if claimAutonomous(t, s) != nil {
				t.Fatal("exceeded pairing limit")
			}
			completeAutonomous(t, s, other, "complete", "Verified schedule")
			if kind == "assignment" {
				qa := claimAutonomous(t, s)
				if qa["projectId"] != r.BaseID || qa["reviewOnly"] != true {
					t.Fatal("missing QA for the recovered assignment")
				}
				completeAutonomous(t, s, qa, "complete", "Independently checked schedule")
			}
			if detail(t, s, r.ID).Status != "done" || claimAutonomous(t, s) != nil {
				t.Fatal("replayed work or overlapped a busy project")
			}
			if _, err := s.GuildAction(admin, "job", GuildAction{Action: "cancel", ID: active["id"].(string)}); err != nil {
				t.Fatal(err)
			}
			next := claimAutonomous(t, s)
			if next == nil || readAutonomous(t, s, next["id"].(string)).RecordID != queued.ID {
				t.Fatal("lost the original queued task")
			}
		})
	}
}

func TestGuildIdleSlotDuringDelayedCheck(t *testing.T) {
	s, r := hiringFixture(t, false)
	submitQueueResult(t, s, "complete", "")
	setHiringDelegation(t, s, true, 0)
	parallelTask(t, s, r.BaseID)
	first := claimAutonomous(t, s)
	completeAutonomous(t, s, first, "block", `{"pendingCheck":"CI run 4711, tests still queued"}`)
	wait := readAutonomous(t, s, first["id"].(string))
	if wait.CheckAfter <= time.Now().Unix() || wait.State != "queued" {
		t.Fatal("missing delayed check")
	}
	qa := claimAutonomous(t, s)
	if qa["reviewOnly"] != true || readAutonomous(t, s, qa["id"].(string)).RecordID != r.ID {
		t.Fatal("delayed check suppressed available QA")
	}
	completeAutonomous(t, s, qa, "complete", "Verified schedule")
	if claimAutonomous(t, s) != nil || readAutonomous(t, s, wait.ID).Version != wait.Version {
		t.Fatal("delayed check ran early or was modified")
	}
	wait.CheckAfter = time.Now().Unix() - 1
	if err := s.Store.Write(admin, func(tx *Tx) error { return tx.put(guildRun, wait) }); err != nil {
		t.Fatal(err)
	}
	if resumed := claimAutonomous(t, s); resumed["id"] != wait.ID {
		t.Fatal("due check did not resume")
	}
}

func TestGuildIdleSlotInIsolatedWorkspace(t *testing.T) {
	s, r := hiringFixture(t, false)
	o, v := isolatedWorkspace(t, s, r.BaseID)
	claim := func() map[string]any {
		t.Helper()
		j, err := s.GuildClaimWithOptions(admin.ID, "worker", "byos", o)
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	setHiringDelegation(t, s, true, 0)
	completeAutonomous(t, s, claim(), "complete", "Draft ready in the issue checkout")
	other := parallelTask(t, s, r.BaseID)
	o.Autonomy = true
	if j := claim(); j["recordId"] != other.ID {
		t.Fatal("queued task lost priority")
	}
	qa := claim()
	if qa["reviewOnly"] != true || qa["recordId"] != r.ID || qa["isolated"] != true || qa["workspaceSourceId"] != v.Sources[0].ID {
		t.Fatal("could not check an independent issue in its original checkout")
	}
	if claim() != nil {
		t.Fatal("exceeded capacity")
	}
}

func TestGuildIdleSlotRespectsAccountDrain(t *testing.T) {
	s, _ := hiringFixture(t, false)
	submitQueueResult(t, s, "complete", "")
	setHiringDelegation(t, s, true, 0)
	parallelProject(t, s, "BBB")
	active := claimAutonomous(t, s)
	if _, err := s.GuildAction(admin, "control", GuildAction{Action: "status"}); err != nil {
		t.Fatal(err)
	}
	if claimAutonomous(t, s) != nil {
		t.Fatal("QA bypassed an account operation")
	}
	if _, err := s.GuildAction(admin, "job", GuildAction{Action: "cancel", ID: active["id"].(string)}); err != nil {
		t.Fatal(err)
	}
	if j := claimAutonomous(t, s); j["kind"] != "status" {
		t.Fatal("lost account operation")
	}
}
