package core

import (
	"encoding/json"
	"strings"
	"testing"
)

const resolvedBuildWait = "Fix localized pages. Test all layouts. No publishing.\n" +
	"2024-12-20 08:42:07 UTC · Earlier build tested. Await language patch before combined integration.\n" +
	"2024-12-20 08:47:45 UTC · Language wording ready. Local checks passed."

func TestTaskScopeKeepsCriteriaHistoryAndControls(t *testing.T) {
	s, r := queueFixture(t, true)
	r.Description = resolvedBuildWait + "\n2024-12-20 09:00:00 UTC · Acceptance criteria include keyboard navigation. Do not deploy."
	call(t, s, "records.save", r)
	claim := claimQueueTask(t, s)
	var payload struct {
		Task  Record
		Scope map[string]string
	}
	if err := json.Unmarshal([]byte(claim["prompt"].(string)), &payload); err != nil {
		t.Fatal(err)
	}
	scope := payload.Scope
	if payload.Task.Description != r.Description || scope["goal"] != r.Title ||
		!strings.Contains(scope["acceptanceCriteria"], "Test all layouts") ||
		!strings.Contains(scope["acceptanceCriteria"], "keyboard navigation") ||
		strings.Contains(scope["acceptanceCriteria"], "Earlier build tested") ||
		!strings.Contains(scope["datedHistory"], "Earlier build tested") ||
		!strings.Contains(scope["constraints"], "Do not deploy") ||
		!strings.Contains(scope["constraints"], "No publishing") ||
		!strings.Contains(claim["instructions"].(string), scopeReviewInstructions) {
		t.Fatal("lost the original request, constraints or later criteria", scope)
	}
	dated := taskScope(&Record{Title: "Check form", Description: "Accountable role — QA\nDec 20 15:41 UTC · Verify persistence.\n21 Dec · Historical test report."})
	if !strings.Contains(dated["acceptanceCriteria"].(string), "Verify persistence") || strings.Contains(dated["acceptanceCriteria"].(string), "Historical test") {
		t.Fatal("lost an initial dated goal or promoted a progress note")
	}
	artifact := taskScope(&Record{Title: "Block missing costs", Description: "Check costs locally. No pricing changes.\nLaptop artifacts/guard-2024-07-15/report.md · 18 tests passed. No live enforcement."})
	if strings.Contains(artifact["acceptanceCriteria"].(string), "report.md") || !strings.Contains(artifact["datedHistory"].(string), "report.md") {
		t.Fatal("turned a dated report into an original acceptance requirement")
	}
}

func TestOfflineReviewRequiresSpecificSupersession(t *testing.T) {
	if offlineReviewHeld(&Record{Description: resolvedBuildWait}) {
		t.Fatal("explicit delivery after an old wait should allow an independent inspection")
	}
	for _, description := range []string{
		"Await clarification before evaluation.",
		"Verify at the next separately authorized publication.",
		"Do not run tests until Saturday.",
		"Await language patch.\n2024-12-20 08:47:45 UTC · Language patch ready.",
		strings.Replace(resolvedBuildWait, "Language wording", "Other wording", 1),
		strings.Replace(resolvedBuildWait, "wording ready", "patch not ready", 1),
		strings.Replace(resolvedBuildWait, "08:47:45", "08:42:07", 1),
		strings.Replace(resolvedBuildWait, "08:47:45", "08:40:00", 1),
		strings.Replace(resolvedBuildWait, "2024-12-20 08:47:45", "2999-12-20 08:47:45", 1),
		strings.Replace(resolvedBuildWait, "\n2024-12-20 08:47:45 UTC · ", " ", 1),
		strings.NewReplacer("language", "approval", "Language", "Approval").Replace(resolvedBuildWait),
		resolvedBuildWait + "\nWait for the operator.",
		resolvedBuildWait + "\n2024-12-20 09:03:00 UTC · Do not proceed.",
		resolvedBuildWait + "\n2024-12-20 09:03:00 UTC · Hold until approved.",
		resolvedBuildWait + "\n2024-12-20 09:03:00 UTC · Owner says do not review before Friday.",
		resolvedBuildWait + "\n2024-12-20 09:03:00 UTC · Deployment is still pending.",
	} {
		if !offlineReviewHeld(&Record{Description: description}) {
			t.Errorf("ignored unresolved hold %q", description)
		}
	}
	for _, r := range []*Record{
		{Title: "Await clarification", Description: resolvedBuildWait},
		{Status: "on-hold", Description: resolvedBuildWait},
		{Tags: []string{"paused"}, Description: resolvedBuildWait},
	} {
		if !offlineReviewHeld(r) {
			t.Fatal("ignored a task hold")
		}
	}
	if !offlineReviewHeld(&Record{Description: resolvedBuildWait}, "Next step: Wait for an authorized release.") {
		t.Fatal("ignored a current request")
	}
}

func TestResolvedHistoryCanOnlyDispatchReadOnlyEvidence(t *testing.T) {
	for _, mode := range []string{"read only", "writable", "new hold"} {
		t.Run(mode, func(t *testing.T) {
			s, r := hiringFixture(t, false)
			setHiringDelegation(t, s, true, 0)
			r.Description = resolvedBuildWait
			r = call(t, s, "records.save", r).(*Record)
			if mode == "new hold" {
				err := s.Store.Write(admin, func(tx *Tx) error {
					return tx.put("comment", &Comment{RecordID: r.ID, AuthorID: admin.ID, Body: strings.Repeat("Earlier. ", 60) + "Do not investigate until tomorrow."})
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			idleBlock(t, s)
			gap := repairGap(r, "Layout evidence is incomplete.")
			if mode != "writable" {
				gap.Action = "Find the logs."
			}
			sendVerification(t, s, verificationClaim(t, s), gap)
			if mode != "read only" {
				runnerClaim(t, s, "worker", idleOptions(), "")
				return
			}
			claim := runnerClaim(t, s, "worker", idleOptions(), "task")
			if claim["reviewOnly"] != true || claim["publishResults"] != nil || claim["humanApproval"] != nil || !strings.Contains(claim["prompt"].(string), "No publishing.") {
				t.Fatal("stale history changed permissions or lost constraints")
			}
			if !idleStop(r.Description) {
				t.Fatal("relaxed a writable inactivity transfer")
			}
		})
	}
}

func TestCheckoutInspectionCannotAuthorizeRepair(t *testing.T) {
	r := &Record{Meta: Meta{Version: 2}, Key: "EX-001"}
	check := &GuildJob{CheckoutReview: true, Verifications: []guildVerification{repairGap(r, "The layout needs work.")}}
	for _, action := range []string{"", "Find the logs."} {
		check.Verifications[0].Action = action
		if finding, _ := specialistFinding(check, r); finding != "" || repairFinding(check, r) != "" {
			t.Fatal("automatic inspection granted a follow-up")
		}
	}
}
