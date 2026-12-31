package codex

import (
	"os"
	"path/filepath"
	"testing"
)

func correctionFixture(t *testing.T) (*Worker, Job, string) {
	t.Helper()
	w, j, dir := reviewFixture(t)
	reviewFile(t, filepath.Join(dir, "sample"), "original attempt")
	if err := os.Mkdir(filepath.Join(dir, ".dayguild-evidence"), 0700); err != nil {
		t.Fatal(err)
	}
	reviewFile(t, filepath.Join(dir, ".dayguild-evidence", "manifest.json"), "original evidence")
	w.checkoutProofs = w.reviewable(t.Context(), []reviewCandidate{{ProjectID: j.ProjectID, RecordID: j.RecordID}})
	if len(w.checkoutProofs) != 128 {
		t.Fatal("missing correction proof")
	}
	j.Lease, j.CheckoutCorrection, j.ReviewOnly, j.CheckoutDigest = "lease", true, false, w.checkoutProofs[64:]
	return w, j, dir
}

func TestCheckoutCorrectionGrant(t *testing.T) {
	w, j, dir := correctionFixture(t)
	for _, change := range []func(*Job){
		func(j *Job) { j.CheckoutDigest = "" }, func(j *Job) { j.ID = "" }, func(j *Job) { j.Lease = "" },
		func(j *Job) { j.Kind = "chat" }, func(j *Job) { j.ReviewOnly = true }, func(j *Job) { j.Isolated = false },
		func(j *Job) { j.RecordID = "elsewhere" }, func(j *Job) { j.WorkspaceSourceID = "" }, func(j *Job) { j.ProjectID = "other" },
		func(j *Job) { j.ExecutionAllowed = false }, func(j *Job) { j.ThreadID = "earlier" }, func(j *Job) { j.RecoveryEnabled = true },
		func(j *Job) { j.PublishResults = true }, func(j *Job) { j.HumanApproval = true }, func(j *Job) { j.Interactive = true },
		func(j *Job) { j.AgentMCP = true }, func(j *Job) { j.PersonalTools = true }, func(j *Job) { j.ChatMCPToken = "other" },
		func(j *Job) { j.Operation = &Operation{} }, func(j *Job) { j.ReceiptChecks = []ReceiptCheck{{ID: "test"}} },
		func(j *Job) { j.APIKey = "other" }, func(j *Job) { j.WorkerToken = "other" },
	} {
		bad := j
		change(&bad)
		if w.sameCheckout(t.Context(), bad) || w.run(t.Context(), bad, nil, &Event{}) != errStaleCheckout {
			t.Fatal("correction accepted an invalid grant")
		}
	}
	reviewFile(t, filepath.Join(dir, "sample"), "different")
	if w.run(t.Context(), j, nil, &Event{}) != errStaleCheckout {
		t.Fatal("stale original reached the runtime")
	}
	j.RecordID = "missing"
	w.checkoutProofs = w.checkoutKey(j) + j.CheckoutDigest
	if w.run(t.Context(), j, nil, &Event{}) != errStaleCheckout {
		t.Fatal("missing issue reached the runtime")
	}
	j.CheckoutDigest = ""
	if w.run(t.Context(), j, nil, &Event{}) != errStaleCheckout {
		t.Fatal("missing proof reached the runtime")
	}
	if _, err := os.Lstat(w.issueRoot(j)); !os.IsNotExist(err) {
		t.Fatal("correction provisioned an issue")
	}
}

func TestCheckoutCorrectionProof(t *testing.T) {
	for _, mode := range []string{"changed", "block", "unchanged", "head", "index", "receipt", "ignored receipt", "removed", "unlink", "revoke", "handoff", "continue"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			w, j, dir := correctionFixture(t)
			manifest := filepath.Join(dir, ".dayguild-evidence", "manifest.json")
			if mode == "ignored receipt" {
				reviewFile(t, filepath.Join(dir, ".gitignore"), ".dayguild-evidence/\n")
				j.CheckoutDigest = workDigest(ctx, dir)
				w.checkoutProofs = w.checkoutKey(j) + j.CheckoutDigest
			}
			before, ok := w.correctionSnapshot(ctx, j)
			if !ok || before.digest != j.CheckoutDigest {
				t.Fatal("missing original proof")
			}
			e := Event{Type: "result", Outcome: "complete", Text: "Changed the implementation.", ThreadID: "thread", TurnID: "turn", CheckoutDigest: "model"}
			if mode != "unchanged" && mode != "block" {
				reviewFile(t, filepath.Join(dir, "sample"), "corrected")
			}
			switch mode {
			case "block":
				e.Outcome = "block"
			case "head":
				if _, err := checkoutGit(ctx, dir, "-c", "user.name=Tester", "-c", "user.email=test@example.test", "commit", "--allow-empty", "-m", "different revision"); err != nil {
					t.Fatal(err)
				}
			case "index":
				if _, err := checkoutGit(ctx, dir, "add", "sample"); err != nil {
					t.Fatal(err)
				}
			case "receipt", "ignored receipt":
				reviewFile(t, manifest, "altered")
			case "removed":
				if err := os.Remove(manifest); err != nil {
					t.Fatal(err)
				}
			case "unlink":
				w.managed = nil
			case "revoke":
				w.Execution.Autonomy = false
			case "handoff":
				e.Handoff = "other"
			case "continue":
				e.Outcome = "continue"
			}
			err := w.confirmCorrection(ctx, j, before, &e)
			if mode == "changed" || mode == "block" {
				if err != nil || e.CheckoutDigest == "" || e.CheckoutDigest != workDigest(ctx, dir) || (e.CheckoutDigest != j.CheckoutDigest) != (mode == "changed") {
					t.Fatal("missing terminal worker proof", err)
				}
			} else if err != errStaleCheckout || e.CheckoutDigest != "" || e.Text != "" || e.Outcome != "" || e.Type != "" ||
				e.Handoff != "" || e.ThreadID != "thread" || e.TurnID != "turn" || !e.Uncertain {
				t.Fatal("unexpected verdict or lost turn receipt")
			}
		})
	}
}
