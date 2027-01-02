package codex

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func receiptFixture(t *testing.T) (*Worker, Job, string) {
	t.Helper()
	w, j, dir := reviewFixture(t)
	reviewFile(t, filepath.Join(dir, "sample"), "corrected")
	req := reviewCandidate{Key: "EX-001", Version: 4, ProjectID: j.ProjectID, RecordID: j.RecordID, PreviousCheckoutDigest: workDigest(t.Context(), dir)}
	head, ok := reviewGit(t.Context(), dir, "rev-parse", "HEAD")
	if !ok || req.PreviousCheckoutDigest == "" {
		t.Fatal("missing initial checkout")
	}
	const result = "independent browser fixture"
	raw, err := json.Marshal(map[string]any{
		"issue": req.Key, "recordVersion": req.Version, "revision": strings.TrimSpace(string(head)), "checkoutSHA256": req.PreviousCheckoutDigest,
		"sha256": map[string]string{"checks.log": fmt.Sprintf("%x", sha256.Sum256([]byte(result)))},
	})
	if err != nil {
		t.Fatal(err)
	}
	packet := filepath.Join(dir, ".dayguild-evidence", req.Key, fmt.Sprintf("%x", sha256.Sum256(raw)))
	if err := os.MkdirAll(packet, 0700); err != nil {
		t.Fatal(err)
	}
	reviewFile(t, filepath.Join(packet, "manifest.json"), string(raw))
	reviewFile(t, filepath.Join(packet, "checks.log"), result)
	w.checkoutProofs = w.reviewable(t.Context(), []reviewCandidate{req})
	j.Lease, j.CheckoutDigest = "lease", workDigest(t.Context(), dir)
	if len(w.checkoutProofs) != 192 || !w.sameCheckout(t.Context(), j) || w.offlineCheckoutProfile(j) != receiptProfile {
		t.Fatal("missing packet proof")
	}
	return w, j, dir
}

func TestCheckoutReceiptGrants(t *testing.T) {
	w, j, dir := receiptFixture(t)
	for _, change := range []func(*Job){
		func(j *Job) { j.ID = "" }, func(j *Job) { j.Lease = "" }, func(j *Job) { j.AgentMCP = true }, func(j *Job) { j.PersonalTools = true },
		func(j *Job) { j.Interactive = true }, func(j *Job) { j.HumanApproval = true }, func(j *Job) { j.PublishResults = true },
		func(j *Job) { j.ReviewOnly = false }, func(j *Job) { j.CheckoutCorrection = true; j.ReviewOnly = false },
		func(j *Job) { j.APIKey = "key" }, func(j *Job) { j.WorkerToken = "worker" }, func(j *Job) { j.Mode = "byok" },
		func(j *Job) { j.ReportCounts = true }, func(j *Job) { j.ThreadID = "other" }, func(j *Job) { j.ProjectID = "different" },
	} {
		bad := j
		change(&bad)
		if w.checkoutGrant(bad) {
			t.Fatal("extra permission allowed on packet review")
		}
	}
	if err := os.Mkdir(filepath.Join(w.State, "work"), 0700); err != nil {
		t.Fatal(err)
	}
	s, err := w.startForJob(j)
	if err != nil {
		t.Fatal(err)
	}
	s.close()
	args := strings.Join(s.cmd.Args, " ")
	if s.workspace != dir || s.humanApproval || s.agentMCP || s.personal || strings.Contains(args, `":workspace_roots"="write"`) {
		t.Fatal("unsafe review profile")
	}
	for _, opt := range []string{`default_permissions="dayguild-receipt"`, `":workspace_roots"="read"`, `web_search="disabled"`, "mcp_servers={}", "--disable apps", "--disable plugins", "--disable hooks", "--disable multi_agent ", "--disable multi_agent_v2"} {
		if !strings.Contains(args, opt) {
			t.Fatal("missing offline policy", opt)
		}
	}
	var policy threadPolicy
	policy.Cwd, policy.RuntimeWorkspaceRoots = dir, []string{dir}
	policy.ActivePermissionProfile.ID, policy.ApprovalPolicy, policy.ApprovalsReviewer = receiptProfile, "never", "auto_review"
	policy.Sandbox.Type = "workspaceWrite"
	if !policy.offlineCheckoutApproved(dir, receiptProfile) {
		t.Fatal("valid review policy refused")
	}
	for _, change := range []func(*threadPolicy){
		func(p *threadPolicy) { p.ApprovalPolicy = "on-request" }, func(p *threadPolicy) { p.ActivePermissionProfile.ID = correctionProfile },
		func(p *threadPolicy) { p.ActivePermissionProfile.ID = "dayguild-review" }, func(p *threadPolicy) { p.Sandbox.NetworkAccess = true },
		func(p *threadPolicy) { p.Sandbox.WritableRoots = []string{dir} }, func(p *threadPolicy) { p.RuntimeWorkspaceRoots = nil },
	} {
		bad := policy
		change(&bad)
		if bad.offlineCheckoutApproved(dir, receiptProfile) {
			t.Fatal("unexpected runtime grant")
		}
	}
}

// Use a real isolated checkout. Every negative case must be silent even
// when the worker would have a valid ordinary checkout proof.
func TestCheckoutReceiptProof(t *testing.T) {
	for _, mode := range []string{"valid", "late ignored file", "no packet", "wrong key", "wrong version", "wrong revision", "wrong original", "wrong manifest", "stale output", "missing output", "extra output", "ignored extra", "changed source", "changed test", "staged", "link", "oversized", "empty", "traversal", "duplicate issue", "duplicate path", "duplicate nested"} {
		t.Run(mode, func(t *testing.T) {
			w, j, dir := reviewFixture(t)
			ctx := t.Context()
			file := filepath.Join(dir, "sample")
			reviewFile(t, file, "corrected")
			reviewFile(t, filepath.Join(dir, "tests.js"), "test(42)")
			reviewFile(t, filepath.Join(dir, ".gitignore"), "*.tmp\n")
			before := workDigest(ctx, dir)
			head, ok := reviewGit(ctx, dir, "rev-parse", "HEAD")
			if !ok || before == "" {
				t.Fatal("missing initial proof")
			}
			req := reviewCandidate{Key: "EX-001", Version: 4, ProjectID: j.ProjectID, RecordID: j.RecordID, PreviousCheckoutDigest: before}
			output := "checked local regression"
			if mode == "empty" {
				output = ""
			}
			hashes := map[string]string{"checks/browser.log": fmt.Sprintf("%x", sha256.Sum256([]byte(output)))}
			m := map[string]any{"issue": req.Key, "recordVersion": req.Version, "revision": strings.TrimSpace(string(head)), "checkoutSHA256": before, "sha256": hashes}
			switch mode {
			case "wrong key":
				m["issue"] = "EX-002"
			case "wrong version":
				m["recordVersion"] = req.Version - 1
			case "wrong revision":
				m["revision"] = strings.Repeat("a", 40)
			case "wrong original":
				m["checkoutSHA256"] = strings.Repeat("b", 64)
			case "traversal":
				hashes["../other"] = hashes["checks/browser.log"]
			}
			raw, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "duplicate issue":
				raw = []byte(`{"iss\u0075e":"EX-999",` + string(raw[1:]))
			case "duplicate path":
				raw = []byte(strings.Replace(string(raw), `"sha256":{`, `"sha256":{"checks\/browser.log":"wrong",`, 1))
			case "duplicate nested":
				raw = []byte(`{"metadata":[{"passed":false,"passed":true}],` + string(raw[1:]))
			}
			digest := fmt.Sprintf("%x", sha256.Sum256(raw))
			if mode == "wrong manifest" {
				digest = strings.Repeat("c", 64)
			}
			folder := filepath.Join(dir, ".dayguild-evidence", req.Key, digest)
			if err := os.MkdirAll(filepath.Join(folder, "checks"), 0700); err != nil {
				t.Fatal(err)
			}
			if mode != "no packet" {
				reviewFile(t, filepath.Join(folder, "manifest.json"), string(raw))
			}
			path := filepath.Join(folder, "checks", "browser.log")
			switch mode {
			case "link":
				if err := os.Symlink(file, path); err != nil {
					t.Skip(err)
				}
			case "missing output":
			case "stale output":
				reviewFile(t, path, output+" changed")
			default:
				reviewFile(t, path, output)
			}
			switch mode {
			case "staged":
				if _, ok := reviewGit(ctx, dir, "add", "--", path); !ok {
					t.Fatal("could not stage fixture")
				}
			case "changed source":
				reviewFile(t, file, "another change")
			case "changed test":
				reviewFile(t, filepath.Join(dir, "tests.js"), "test(0)")
			case "extra output":
				reviewFile(t, filepath.Join(folder, "extra.log"), "stale")
			case "ignored extra":
				reviewFile(t, filepath.Join(folder, "checks", "extra.tmp"), "ignored")
			case "oversized":
				if err := os.Truncate(path, 32<<20); err != nil {
					t.Fatal(err)
				}
			}
			proof := w.reviewable(ctx, []reviewCandidate{req})
			if mode != "valid" && mode != "late ignored file" {
				if proof != "" {
					t.Fatal("ineligible evidence advertised")
				}
				return
			}
			j.CheckoutDigest = workDigest(ctx, dir)
			j.Lease = "lease"
			w.checkoutProofs = proof
			if len(proof) != 192 || proof != w.checkoutKey(j)+j.CheckoutDigest+digest || j.CheckoutDigest == before || !w.sameCheckout(ctx, j) {
				t.Fatal("missing bound read-only proof")
			}
			writable := j
			writable.CheckoutCorrection = true
			writable.ReviewOnly = false
			if w.offeredCheckout(writable) {
				t.Fatal("packet offered for writable lease")
			}
			if mode == "late ignored file" {
				reviewFile(t, filepath.Join(folder, "late.tmp"), "must not be reviewed")
			} else {
				reviewFile(t, path, "stale")
			}
			if w.sameCheckout(ctx, j) {
				t.Fatal("stale packet accepted")
			}
		})
	}
}
