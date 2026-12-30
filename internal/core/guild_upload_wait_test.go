package core

import (
	"reflect"
	"testing"
)

func uploadWaitFixture(t *testing.T, specialist bool) (*Service, *Record, *GuildJob) {
	t.Helper()
	s, r := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	setRoutingFixture(t, s, true)
	src := idleBlock(t, s)
	if specialist {
		sendVerification(t, s, verificationClaim(t, s), repairGap(r, "The source log is missing. Verify the current version of the report."))
		work := runnerClaim(t, s, "worker", idleOptions(), "task")
		completeAutonomous(t, s, work, "block", "Next step: Provide the original report.\nThe original report could not be located.")
		src = readAutonomous(t, s, work["id"].(string))
		if src.RepairFrom == "" {
			t.Fatal("missing specialist")
		}
	}
	if row := readAttention(t, s, admin, 1)[0]; row.ID != src.ID || !row.AwaitEvidence || row.RecordVersion != r.Version {
		t.Fatal("no current evidence request")
	}
	return s, r, src
}

func waitUpload(r Record, token string) TaskSave {
	r.Description += "\n[[asset:" + token + "]]"
	return TaskSave{r, []TaskUpload{{Token: token, Name: "report.txt", Data: "cmVwb3J0"}}}
}

func checkUploadWait(t *testing.T, s *Service, r *Record, src *GuildJob, ready bool) *GuildJob {
	t.Helper()
	row := readAttention(t, s, admin, 1)[0]
	if row.ID == src.ID || row.RecordVersion != r.Version || row.State != src.State || row.Key != r.Key || row.Text == "" {
		t.Fatal("lost the wait on the new revision")
	}
	next := readAutonomous(t, s, row.ID)
	if next.UploadFrom != src.ID || next.AgentID != src.AgentID || next.Owner != src.Owner || !next.NoReplay || !next.AwaitEvidence ||
		next.Turns != 0 || next.ThreadID != "" || next.RepairCheck != "" || next.AutonomyFrom != "" || next.Deployment != nil || next.Lease != "" || len(next.LiveReplies) != 0 {
		t.Fatal("wrong ownership or reused a prior attempt")
	}
	if !reflect.DeepEqual(readAutonomous(t, s, src.ID), src) {
		t.Fatal("changed the original job")
	}
	if err := s.Store.Read(func(tx *Tx) error {
		if next.PriorTurns != tx.localReviewTurns(src) {
			t.Fatal("lost prior charges")
		}
		if next.uploadReviewReady(tx.personal(admin.ID)) != ready {
			t.Fatalf("expected review eligibility %t, prior turns %d, grant %d", ready, next.PriorTurns, next.DelegationVersion)
		}
		count := 0
		for _, j := range all[GuildJob](tx, guildRun) {
			if j.Kind == "task" && j.RecordID == r.ID && j.SourceVersion == r.Version {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("expected one wait, got %d", count)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return next
}

func TestUploadWaitPreservesAssignment(t *testing.T) {
	for _, stage := range []string{"coordinator", "specialist"} {
		t.Run(stage, func(t *testing.T) {
			s, r, src := uploadWaitFixture(t, stage == "specialist")
			req := waitUpload(*r, "fedcba9876543210")
			const key = "attach-new-evidence-0001"
			first := tracked(t, s, admin, key, "records.save", req)
			if first.Replayed || !tracked(t, s, admin, key, "records.save", req).Replayed {
				t.Fatal("expected a single save")
			}
			saved := receiptRecord(t, first)
			if saved.Version != r.Version+1 || saved.Status != r.Status || saved.Progress != r.Progress || !reflect.DeepEqual(saved.Assignees, r.Assignees) {
				t.Fatal("unexpected board changes")
			}
			u := req.Uploads[0]
			if call(t, s, "records.get", TaskRead{r.ID, u.Token}).(map[string]any)["data"] != u.Data {
				t.Fatal("missing file")
			}
			next := checkUploadWait(t, s, saved, src, true)
			call(t, s, "comments.create", evidenceCommentInput(saved, "Please inspect the attached file."))
			checkUploadWait(t, s, saved, src, true)
			third := call(t, s, "records.save", waitUpload(*saved, "0123456789abcdef")).(*Record)
			checkUploadWait(t, s, third, next, true)
		})
	}
}

func TestUploadWaitRollbackAndUnrelatedEdit(t *testing.T) {
	s, r, src := uploadWaitFixture(t, false)
	req := waitUpload(*r, "fedcba9876543210")
	// Fails inside the SQLite transaction, after guildCommit staged a wait.
	req.Uploads = append(req.Uploads, req.Uploads[0])
	reject(t, s, admin, "records.save", req, 400)
	if detail(t, s, r.ID).Version != r.Version || readAttention(t, s, admin, 1)[0].ID != src.ID {
		t.Fatal("failed upload changed the assignment")
	}
	r.Title = "Revised goal"
	call(t, s, "records.save", r)
	if err := s.Store.Read(func(tx *Tx) error {
		for _, j := range all[GuildJob](tx, guildRun) {
			if j.UploadFrom != "" {
				t.Fatal("unrelated edit or rejected upload created a wait")
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestUploadWaitWithoutDelegation(t *testing.T) {
	s, r := pauseGuildFixture(t)
	src := readAutonomous(t, s, blockForEvidence(t, s))
	// The outstanding assignment may be older than the visible job history.
	if err := s.Store.Write(admin, func(tx *Tx) error {
		for range 101 {
			other := assignmentJob(admin.ID, r, "reviewer")
			other.State = "cancelled"
			if err := tx.put(guildRun, other); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	saved := call(t, s, "records.save", waitUpload(*r, "fedcba9876543210")).(*Record)
	checkUploadWait(t, s, saved, src, false)
	idleEvidenceWorker(t, s)
}

func TestUploadWaitNoNewAuthority(t *testing.T) {
	for _, test := range []string{"revoked", "changed goal", "changed installation", "changed pairing", "hold", "limit", "before claim"} {
		t.Run(test, func(t *testing.T) {
			s, r, src := uploadWaitFixture(t, false)
			switch test {
			case "revoked":
				setHiringDelegation(t, s, false, 1)
				setHiringDelegation(t, s, true, 2)
			case "changed goal":
				r.Description = "Replace the original report."
			case "changed installation":
				changeRecovery(t, s, src.ID, func(j *GuildJob) { j.InstallationID = "other" })
			case "changed pairing":
				changeRecovery(t, s, src.ID, func(j *GuildJob) { j.RecoveryPair = "previous" })
			case "hold":
				changeRecovery(t, s, src.ID, func(j *GuildJob) { j.Text = "Do not review until approval." })
			case "limit":
				changeRecovery(t, s, src.ID, func(j *GuildJob) { j.PriorTurns = 8 - j.Turns })
			}
			src = readAutonomous(t, s, src.ID)
			saved := call(t, s, "records.save", waitUpload(*r, "fedcba9876543210")).(*Record)
			if test == "before claim" {
				checkUploadWait(t, s, saved, src, true)
				setHiringDelegation(t, s, false, 1)
				setHiringDelegation(t, s, true, 2)
			}
			checkUploadWait(t, s, saved, src, false)
			runnerClaim(t, s, "worker", idleOptions(), "")
			third := call(t, s, "records.save", waitUpload(*saved, "0123456789abcdef")).(*Record)
			unchanged := readAttention(t, s, admin, 1)[0]
			if unchanged.RecordVersion != third.Version {
				t.Fatal("new wait disappeared")
			}
			runnerClaim(t, s, "worker", idleOptions(), "")
		})
	}
}

func TestUploadAfterInterruption(t *testing.T) {
	for _, mode := range []string{"evidence", "internal", "legacy", "hold", "reply", "spent", "changed", "revoked", "during review"} {
		t.Run(mode, func(t *testing.T) {
			f := checkoutReviewFixture(t, "interrupted")
			changeRecovery(t, f.s, f.src.ID, func(j *GuildJob) {
				switch mode {
				case "internal":
					j.InternalRequest = "Prior private question."
				case "legacy":
					j.DelegationVersion = 0
				case "hold":
					j.Text = "Do not review."
				case "reply":
					j.DecisionFrom = "earlier"
				case "spent":
					j.PriorTurns = 8 - j.Turns
				}
			})
			original := readAutonomous(t, f.s, f.src.ID)
			first := waitUpload(*f.r, "fedcba9876543210")
			if mode == "changed" {
				first.Title += " with a new goal"
			}
			if mode == "revoked" {
				setHiringDelegation(t, f.s, false, 1)
			}
			ready := mode == "evidence" || mode == "during review"
			saved := call(t, f.s, "records.save", first).(*Record)
			next := checkUploadWait(t, f.s, saved, original, ready)
			saved = call(t, f.s, "records.save", waitUpload(*saved, "0123456789abcdef")).(*Record)
			next = checkUploadWait(t, f.s, saved, next, ready)
			if next.State != "uncertain" || next.InternalRequest != "" || next.DecisionFrom != "" || next.Activity != nil || next.ThreadID != "" {
				t.Fatal("lost the interruption or imported private work")
			}
			if ready {
				job := runnerClaim(t, f.s, "worker", f.proof(), "chat")
				verifyInterruptedFiles(t, f, saved, job, mode == "during review")
			} else if next.DelegationVersion != 0 && mode != "spent" {
				t.Fatal("unexpected grant")
			}
			runnerClaim(t, f.s, "worker", f.proof(), "")
			if !reflect.DeepEqual(original, readAutonomous(t, f.s, original.ID)) {
				t.Fatal("modified original run")
			}
			if (detail(t, f.s, saved.ID).Progress == 100) != (mode == "evidence") {
				t.Fatal("unexpected closure")
			}
		})
	}
}
