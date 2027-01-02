package core

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

// Exercise the actual claim delivered to Connect. Copy only the issued
// template, never a fixture key supplied independently of the instructions.
func reviewClaimRows(t *testing.T, claim map[string]any) []guildVerification {
	t.Helper()
	var job codex.Job
	if err := json.Unmarshal(mustJSON(claim), &job); err != nil {
		t.Fatal(err)
	}
	if job.Kind != "chat" || !job.ReviewOnly || len(job.ReviewTargets) == 0 {
		t.Fatal("missing review identities")
	}
	_, raw, ok := strings.Cut(job.Instructions, "\n{\"results\":")
	if !ok {
		t.Fatal("missing result template")
	}
	raw = "{\"results\":" + raw
	var template struct{ Results []guildVerification }
	if json.Unmarshal([]byte(raw), &template) != nil || len(template.Results) != len(job.ReviewTargets) ||
		parseVerifications(raw, len(job.ReviewTargets)) != nil {
		t.Fatal("invalid or directly reusable result template")
	}
	var prompt struct {
		codex.ReviewTarget
		Issues []codex.ReviewTarget
	}
	if err := json.Unmarshal([]byte(job.Prompt), &prompt); err != nil {
		t.Fatal(err)
	}
	if len(prompt.Issues) == 0 {
		prompt.Issues = []codex.ReviewTarget{prompt.ReviewTarget}
	}
	if len(prompt.Issues) != len(job.ReviewTargets) {
		t.Fatal("review scope differs from prompt")
	}
	for i, row := range template.Results {
		target := job.ReviewTargets[i]
		if target != prompt.Issues[i] || target.Key != row.Key || target.Version != row.Version || row.State != "waiting" || row.Text != "" || row.AllCriteria {
			t.Fatal("wrong review target or prefilled finding")
		}
		template.Results[i].Text = "The provider has no matching receipt."
	}
	return template.Results
}

func TestReviewIdentityScanToIndependentReview(t *testing.T) {
	s, r, other := blockerWorkflowFixture(t, true)
	c := scanClaim(t, s)
	rows := reviewClaimRows(t, c)
	if len(rows) != 1 || rows[0].Key != r.Key || rows[0].Version != r.Version || strings.Contains(c["instructions"].(string), other.Key) {
		t.Fatal("specialist received a peer's task")
	}
	v := &rows[0]
	v.State, v.AllCriteria, v.Reference, v.Text = "verified", true, "receipt-10345", "I checked all required fields in the export."
	sendVerification(t, s, c, rows...)
	seen := map[string]bool{}
	for range 2 {
		qa := runnerClaim(t, s, "worker", idleOptions(), "chat")
		results := reviewClaimRows(t, qa)
		if len(results) != 1 || seen[results[0].Key] || strings.Contains(qa["instructions"].(string), v.Reference) {
			t.Fatal("review isolation lost")
		}
		seen[results[0].Key] = true
		sendVerification(t, s, qa, results...)
	}
	if !seen[r.Key] || !seen[other.Key] {
		t.Fatal("missing independent review")
	}
	readAttention(t, s, admin, 2)
}

func TestReviewIdentityRejectsMismatchedFindings(t *testing.T) {
	for _, mode := range []string{"wrong key", "wrong version", "example", "empty finding"} {
		t.Run(mode, func(t *testing.T) {
			s, r, _ := blockerWorkflowFixture(t, false)
			c := scanClaim(t, s)
			rows := reviewClaimRows(t, c)
			switch mode {
			case "wrong key":
				rows[0].Key = "OTHER-022"
			case "wrong version":
				rows[0].Version++
			case "example":
				rows[0].Key, rows[0].Version = "EX-001", 2
			case "empty finding":
				rows[0].Text = ""
			}
			sendVerification(t, s, c, rows...)
			if readAutonomous(t, s, c["id"].(string)).State != "failed" || detail(t, s, r.ID).Version != r.Version {
				t.Fatal("accepted a misbound or empty result")
			}
			runnerClaim(t, s, "worker", idleOptions(), "")
		})
	}
}

func TestReviewIdentityBatchAndInterruption(t *testing.T) {
	s, r := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	idleBlock(t, s)
	parallelTask(t, s, r.BaseID)
	idleBlock(t, s)
	qa := verificationClaim(t, s)
	rows := reviewClaimRows(t, qa)
	if len(rows) != 2 || rows[0].Key == rows[1].Key {
		t.Fatal("incomplete batch")
	}
	rows[0], rows[1] = rows[1], rows[0]
	sendVerification(t, s, qa, rows...)
	if readAutonomous(t, s, qa["id"].(string)).State != "done" {
		t.Fatal("valid out-of-order results rejected")
	}

	s, _, _, o := interruptedFixture(t, "group")
	claim := runnerClaim(t, s, "worker", o, "chat")
	rows = reviewClaimRows(t, claim)
	if len(rows) != 2 {
		t.Fatal("missing interrupted task")
	}
	sendVerification(t, s, claim, rows...)
	if readAutonomous(t, s, claim["id"].(string)).State != "done" {
		t.Fatal("interruption report rejected")
	}
}
