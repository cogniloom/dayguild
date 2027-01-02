package core

import (
	"strings"
	"testing"
)

func TestUploadReviewReadsEveryNewFile(t *testing.T) {
	for _, mode := range []string{"verified", "incomplete", "waiting", "changed"} {
		t.Run(mode, func(t *testing.T) {
			s, r, src := uploadWaitFixture(t, true)
			saved := call(t, s, "records.save", waitUpload(*r, "fedcba9876543210")).(*Record)
			next := checkUploadWait(t, s, saved, src, true)
			saved = call(t, s, "records.save", waitUpload(*saved, "0123456789abcdef")).(*Record)
			checkUploadWait(t, s, saved, next, true)
			job := runnerClaim(t, s, "worker", idleOptions(), "chat")
			reviewClaimRows(t, job)
			if job["reviewOnly"] != true || job["executionAllowed"] == true || job["threadId"] != "" || !strings.Contains(job["prompt"].(string), "uploadTokens") {
				t.Fatal("missing fresh independent review")
			}
			actor, err := s.GuildMCPActor(job["chatMcpToken"].(string))
			if err != nil || actor.GuildMCPWritable() {
				t.Fatal("missing scoped file reader", err)
			}
			var receipts []string
			for _, file := range []string{"fedcba9876543210", "0123456789abcdef"} {
				result, err := s.Execute(actor, "records.get", mustJSON(TaskRead{r.ID, file}))
				if err != nil {
					t.Fatal(err)
				}
				out := result.(map[string]any)
				if out["data"] != "cmVwb3J0" || out["reviewReceipt"] == nil {
					t.Fatal("missing read receipt")
				}
				receipts = append(receipts, out["reviewReceipt"].(string))
				if mode == "incomplete" {
					break
				}
			}
			result := guildVerification{Key: saved.Key, Version: saved.Version, State: "verified", AllCriteria: true, Text: "I inspected both complete reports against all requirements.", Reference: strings.Join(receipts, ",")}
			if mode == "waiting" {
				result = repairGap(saved, "Missing the original signature.")
			}
			if mode == "changed" {
				call(t, s, "comments.create", evidenceCommentInput(saved, "Please inspect the additional evidence."))
			}
			sendVerification(t, s, job, result)
			check := readAutonomous(t, s, job["id"].(string))
			want := map[string]string{"verified": "done", "waiting": "done", "incomplete": "failed", "changed": "cancelled"}[mode]
			if check.State != want {
				t.Fatal(check.State, check.Text)
			}
			if (detail(t, s, r.ID).Progress == 100) != (mode == "verified") {
				t.Fatal("incorrect closure")
			}
			runnerClaim(t, s, "worker", idleOptions(), "")
		})
	}
}

func verifyInterruptedFiles(t *testing.T, f checkoutReviewCase, saved *Record, job map[string]any, revoke bool) {
	t.Helper()
	prompt := job["prompt"].(string)
	if job["reviewOnly"] != true || job["executionAllowed"] == true || job["threadId"] != "" || !strings.Contains(prompt, `"interrupted":true`) || strings.Contains(prompt, "private activity") || strings.Contains(prompt, "private interrupted operation") {
		t.Fatal("review must reconcile effects in a fresh read-only context")
	}
	actor, err := f.s.GuildMCPActor(job["chatMcpToken"].(string))
	if err != nil || actor.GuildMCPWritable() {
		t.Fatal("file reader", err)
	}
	var receipts []string
	for _, token := range []string{"fedcba9876543210", "0123456789abcdef"} {
		result, err := f.s.Execute(actor, "records.get", mustJSON(TaskRead{saved.ID, token}))
		if err != nil {
			t.Fatal(err)
		}
		receipts = append(receipts, result.(map[string]any)["reviewReceipt"].(string))
	}
	if revoke {
		setHiringDelegation(t, f.s, false, 1)
	}
	event := verificationEvent(guildVerification{Key: saved.Key, Version: saved.Version, State: "verified", AllCriteria: true, Text: "I inspected both reports and reconciled all prior effects.", Reference: strings.Join(receipts, ",")})

	event.ID, event.Lease = job["id"].(string), job["lease"].(string)
	if err := f.s.GuildEvent(admin.ID, "worker", event); err != nil && (!revoke || StatusOf(err) != 409) {
		t.Fatal(err)
	}
	if revoke {
		if j := readAutonomous(t, f.s, event.ID); j.State == "done" || len(j.Verifications) != 0 {
			t.Fatal("stale upload accepted")
		}
	}
}
