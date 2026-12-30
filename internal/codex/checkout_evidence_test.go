package codex

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func reviewFixture(t *testing.T) (*Worker, Job, string) {
	t.Helper()
	w, j, _ := isolationFixture(t)
	w.Execution.Autonomy = true
	var err error
	w.Executable, err = os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	j.ReviewOnly = true
	if err := w.prepareIssueCheckout(t.Context(), j); err != nil {
		t.Fatal(err)
	}
	dir, err := w.workspace(j)
	if err != nil {
		t.Fatal(err)
	}
	return w, j, dir
}

func reviewFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestCheckoutEvidenceFingerprint(t *testing.T) {
	w, j, dir := reviewFixture(t)
	ctx := t.Context()
	req := reviewCandidate{j.ProjectID, j.RecordID}
	if got := w.reviewable(ctx, []reviewCandidate{req}); got != "" {
		t.Fatal("clean copy advertised")
	}
	sample := filepath.Join(dir, "sample")
	reviewFile(t, sample, "unpublished")
	// Never follow a caller's Git environment outside the issue copy.
	t.Setenv("GIT_DIR", filepath.Join(dir, "absent"))
	t.Setenv("GIT_INDEX_FILE", filepath.Join(dir, "absent"))
	index := filepath.Join(dir, ".git", "index")
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(j.WorkspaceSourceID+"\n"+j.RecordID)))
	claims := []reviewCandidate{req, req, {j.ProjectID, "../elsewhere"}, {"fixed", j.RecordID}, {j.ProjectID, "missing"}}
	proof := w.reviewable(ctx, claims)
	if !strings.HasPrefix(proof, key) || len(proof) != 128 || proof != w.reviewable(ctx, claims) {
		t.Fatal("missing, unstable or duplicate evidence")
	}
	w.checkoutProofs, j.CheckoutDigest = proof, proof[64:]
	if !w.sameCheckout(ctx, j) {
		t.Fatal("fresh review rejected")
	}
	e := Event{Type: "result", Outcome: "complete", Text: "reviewed", ThreadID: "thread", TurnID: "turn"}
	if err := w.confirmCheckout(ctx, j, &e); err != nil || e.CheckoutDigest != j.CheckoutDigest {
		t.Fatal("missing terminal proof", err)
	}
	if data, err := os.ReadFile(index); err != nil || !bytes.Equal(data, before) {
		t.Fatal("modified checkout index", err)
	}
	if data, err := os.ReadFile(sample); err != nil || string(data) != "unpublished" {
		t.Fatal("modified work", err)
	}
	if data, err := os.ReadFile(filepath.Join(w.Execution.Sources["owner/project"], "sample")); err != nil || string(data) != "original" {
		t.Fatal("modified source", err)
	}
	b := j
	b.RecordID = "missing"
	if _, err := os.Lstat(w.issueRoot(b)); !os.IsNotExist(err) {
		t.Fatal("discovery created a new issue")
	}
	reviewFile(t, sample, "replacement")
	if w.sameCheckout(ctx, j) || w.confirmCheckout(ctx, j, &e) != errStaleCheckout || e.CheckoutDigest != "" || e.Outcome != "" || e.Text != "" || e.Type != "" || e.ThreadID != "thread" || e.TurnID != "turn" {
		t.Fatal("stale verdict survived or lost receipt")
	}
	if err := w.run(ctx, j, nil, &Event{}); err != errStaleCheckout {
		t.Fatal("stale proof reached runtime", err)
	}
	if err := os.Remove(sample); err != nil {
		t.Fatal(err)
	}
	if deleted := workDigest(ctx, dir); deleted == "" || deleted == j.CheckoutDigest {
		t.Fatal("deleted file missing from digest")
	}
}

func TestCheckoutEvidenceStagesAndSafety(t *testing.T) {
	w, j, dir := reviewFixture(t)
	ctx := t.Context()
	sample := filepath.Join(dir, "sample")
	digests := map[string]bool{}
	checkNew := func() {
		t.Helper()
		digest := workDigest(ctx, dir)
		if digest == "" || digests[digest] {
			t.Fatal("change not reflected in evidence")
		}
		digests[digest] = true
	}
	// The same working content with different staged objects is not the same review.
	for _, stage := range []string{"stage one", "stage two"} {
		reviewFile(t, sample, stage)
		if _, err := checkoutGit(ctx, dir, "add", "sample"); err != nil {
			t.Fatal(err)
		}
		reviewFile(t, sample, "working content")
		checkNew()
	}
	file := filepath.Join(dir, "extra file")
	reviewFile(t, file, "first")
	checkNew()
	reviewFile(t, file, "other")
	checkNew()
	if err := os.Truncate(file, (32<<20)+1); err != nil {
		t.Fatal(err)
	}
	if workDigest(ctx, dir) != "" {
		t.Fatal("oversized evidence accepted")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sample, file); err == nil {
		if workDigest(ctx, dir) != "" {
			t.Fatal("symlink accepted")
		}
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := checkoutGit(ctx, dir, "config", "--local", "filter.custom.clean", "false"); err != nil {
		t.Fatal(err)
	}
	if workDigest(ctx, dir) != "" {
		t.Fatal("external filter configuration accepted")
	}
	reviewFile(t, filepath.Join(w.issueRoot(j), "identity"), "wrong")
	if w.reviewable(ctx, []reviewCandidate{{j.ProjectID, j.RecordID}}) != "" {
		t.Fatal("wrong checkout identity accepted")
	}
}

func TestCheckoutEvidenceGrant(t *testing.T) {
	w, j, dir := reviewFixture(t)
	ctx := t.Context()
	reviewFile(t, filepath.Join(dir, "new"), "local only")
	req := []reviewCandidate{{j.ProjectID, j.RecordID}}
	w.checkoutProofs = w.reviewable(ctx, req)
	if len(w.checkoutProofs) != 128 {
		t.Fatal("missing proof")
	}
	j.CheckoutDigest = w.checkoutProofs[64:]
	for _, change := range []func(*Job){
		func(j *Job) { j.Kind = "chat" }, func(j *Job) { j.Isolated = false }, func(j *Job) { j.ReviewOnly = false },
		func(j *Job) { j.WorkspaceSourceID = "other" }, func(j *Job) { j.RecordID = "other" }, func(j *Job) { j.ExecutionAllowed = false },
		func(j *Job) { j.RecoveryEnabled = true }, func(j *Job) { j.PublishResults = true }, func(j *Job) { j.ThreadID = "other" }, func(j *Job) { j.HumanApproval = true },
		func(j *Job) { j.Interactive = true }, func(j *Job) { j.AgentMCP = true }, func(j *Job) { j.PersonalTools = true },
		func(j *Job) { j.ChatMCPToken = "token" }, func(j *Job) { j.Operation = &Operation{} }, func(j *Job) { j.ReceiptChecks = []ReceiptCheck{{ID: "other"}} },
	} {
		bad := j
		change(&bad)
		if w.sameCheckout(ctx, bad) {
			t.Fatal("unsafe review allowed")
		}
	}
	w.Execution.Autonomy = false
	if w.sameCheckout(ctx, j) || w.reviewable(ctx, req) != "" {
		t.Fatal("disabled autonomy ignored")
	}
	w.Execution.Autonomy = true
	w.RuntimeReady = func() bool { return false }
	if w.sameCheckout(ctx, j) || w.reviewable(ctx, req) != "" {
		t.Fatal("unavailable recovery ignored")
	}
	w.RuntimeReady = nil
	w.checkoutProofs = ""
	if w.sameCheckout(ctx, j) {
		t.Fatal("unadvertised proof accepted")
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
	if s.workspace != dir || s.humanApproval || !strings.Contains(args, `default_permissions="dayguild-review"`) || !strings.Contains(args, `":workspace_roots"="read"`) || !strings.Contains(args, `web_search="disabled"`) || !strings.Contains(args, "mcp_servers={}") {
		t.Fatal("review session did not use local read-only policy")
	}
}

func TestCheckoutEvidenceProtocol(t *testing.T) {
	w, j, dir := reviewFixture(t)
	ctx := t.Context()
	reviewFile(t, filepath.Join(dir, "unpublished"), "private data")
	wantDigest := workDigest(ctx, dir)
	if len(wantDigest) != 64 {
		t.Fatal("expected digest")
	}
	proof := w.checkoutKey(j) + wantDigest
	j.Lease, j.CheckoutDigest = "lease", wantDigest
	optIn, linked := true, true
	reply := j
	w.client = &http.Client{Transport: mockHTTP(func(r *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(r.Body)
		if err != nil || bytes.Contains(raw, []byte(dir)) || bytes.Contains(raw, []byte("unpublished")) || bytes.Contains(raw, []byte("private data")) {
			t.Error("disclosed local data")
		}
		candidates, sent := r.Header.Get("X-Dayguild-Review-Candidates"), r.Header.Get("X-Dayguild-Checkout-Proofs")
		body := ""
		switch r.URL.Path {
		case "/guild/worker/workspaces":
			if (candidates == "1") != optIn || sent != "" {
				t.Error("wrong candidates negotiation")
			}
			body = fmt.Sprintf(`{"links":[{"projectId":"project","sourceId":%q,"isolated":true}],"reviews":[{"projectId":"project","recordId":"first"}]}`, j.WorkspaceSourceID)
			if !linked {
				body = `{"links":[]}`
			}
		case "/guild/worker/claim":
			if candidates != "" || optIn && linked && sent != proof || (!optIn || !linked) && sent != "" {
				t.Error("incorrect claim proof")
			}
			raw, _ := json.Marshal(reply)
			body = string(raw)
		default:
			if candidates != "" || sent != "" {
				t.Error("proof leaked to another endpoint")
			}
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	w.managed = nil
	w.syncWorkspaces(ctx, true)
	var claim Job
	if err := w.post(ctx, "claim", object{}, &claim); err != nil || !w.sameCheckout(ctx, claim) {
		t.Fatal("expected valid checkout claim", err)
	}
	if err := w.post(ctx, "event", object{}, nil); err != nil {
		t.Fatal(err)
	}
	reply = Job{ReceiptChecks: []ReceiptCheck{{ID: "test"}}, CheckoutDigest: wantDigest}
	if err := w.post(ctx, "claim", object{}, &Job{}); err != errGateway {
		t.Fatal("recovery combined with checkout", err)
	}
	reply = j
	optIn, w.Execution.Autonomy = false, false
	w.syncWorkspaces(ctx, true)
	if err := w.post(ctx, "claim", object{}, &Job{}); err != errGateway || w.checkoutProofs != "" {
		t.Fatal("disabled claim accepted", err)
	}
	optIn, w.Execution.Autonomy = true, true
	w.syncWorkspaces(ctx, true)
	linked = false
	w.syncWorkspaces(ctx, true)
	if err := w.post(ctx, "claim", object{}, &Job{}); err != errGateway || w.checkoutProofs != "" {
		t.Fatal("removed link accepted", err)
	}
}
