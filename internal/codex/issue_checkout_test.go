package codex

import (
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestIsolatedIssueConcurrency(t *testing.T) {
	a := Job{ID: "one", Kind: "task", ProjectID: "project", RecordID: "first", Isolated: true, WorkspaceSourceID: "source", ThreadID: "t"}
	b := a
	b.ID, b.RecordID, b.ThreadID = "two", "second", ""
	if !a.CanOverlap(b) || !b.CanOverlap(a) {
		t.Fatal("different isolated issues serialized")
	}
	for _, change := range []func(*Job){
		func(j *Job) { j.Isolated = false }, func(j *Job) { j.RecordID = "" }, func(j *Job) { j.RecordID = a.RecordID },
		func(j *Job) { j.ProjectID = "different"; j.RecordID = a.RecordID; j.WorkspaceSourceID = "other" },
		func(j *Job) { j.ThreadID = a.ThreadID }, func(j *Job) { j.WorkspaceSourceID = "other" }, func(j *Job) { j.WorkspaceSourceID = "" },
	} {
		c := b
		change(&c)
		if a.CanOverlap(c) || c.CanOverlap(a) {
			t.Error("allowed conflicting lease", c)
		}
	}
}

func isolationFixture(t *testing.T) (*Worker, Job, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("requires Git")
	}
	w := catalogWorker(t)
	dir := w.Execution.Sources["owner/project"]
	w.Execution.Isolated = true
	j := Job{ID: "one", Kind: "task", ExecutionAllowed: true, ProjectID: "project", RecordID: "first", Isolated: true, WorkspaceSourceID: w.sourceID("owner/project", dir)}
	w.catalogReady = true
	w.managed = map[string]string{j.ProjectID: j.WorkspaceSourceID}
	for _, args := range [][]string{{"init", "--template="}, {"add", "sample"}, {"-c", "user.name=Tester", "-c", "user.email=test@example.test", "commit", "-m", "fixture"}, {"remote", "add", "origin", "https://example.test/never-fetch"}} {
		if args[0] == "add" {
			if err := os.WriteFile(filepath.Join(dir, "sample"), []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := checkoutGit(context.Background(), dir, args...); err != nil {
			t.Fatalf("%s: %v", args[0], err)
		}
	}
	return w, j, dir
}

func TestIsolatedIssueCheckout(t *testing.T) {
	w, a, source := isolationFixture(t)
	ctx := context.Background()
	b := a
	b.ID, b.RecordID = "two", "second"
	// Do not consume inherited Git state, hooks, remote URLs or credentials.
	t.Setenv("GIT_DIR", filepath.Join(source, "unrelated"))
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url.https://example.test/.insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", source)
	t.Setenv("GIT_TEMPLATE_DIR", filepath.Join(source, "template"))
	var wg sync.WaitGroup
	for _, j := range []Job{a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := w.prepareIssueCheckout(ctx, j); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	first, err := w.workspace(a)
	if err != nil {
		t.Fatal(err)
	}
	second, err := w.workspace(b)
	if err != nil || first == second || first == source || second == source {
		t.Fatal("checkouts shared", err)
	}
	if remote, err := checkoutGit(ctx, first, "remote"); err != nil || remote != "" {
		t.Fatal("unexpected remote", err)
	}
	head, err := checkoutGit(ctx, first, "rev-parse", "HEAD")
	if err != nil || len(head) < 3 {
		t.Fatal("missing HEAD", err)
	}
	object := filepath.Join(".git", "objects", head[:2], head[2:])
	aInfo, err := os.Stat(filepath.Join(source, object))
	if err != nil {
		t.Fatal(err)
	}
	bInfo, err := os.Stat(filepath.Join(first, object))
	if err != nil || os.SameFile(aInfo, bInfo) {
		t.Fatal("shared Git objects", err)
	}
	if err := os.WriteFile(filepath.Join(first, "sample"), []byte("work in progress"), 0600); err != nil {
		t.Fatal(err)
	}
	qa := a
	qa.ID, qa.ReviewOnly = "review", true
	if err := w.prepareIssueCheckout(ctx, qa); err != nil {
		t.Fatal(err)
	}
	if path, err := w.workspace(qa); err != nil || path != first {
		t.Fatal("QA lost its issue checkout", err)
	}
	for dir, want := range map[string]string{first: "work in progress", source: "original", second: "original"} {
		data, err := os.ReadFile(filepath.Join(dir, "sample"))
		if err != nil || string(data) != want {
			t.Fatal("lost progress or modified another workspace", err)
		}
	}
}

func TestIsolatedIssueRejectsUnsafeInput(t *testing.T) {
	w, j, source := isolationFixture(t)
	ctx := context.Background()
	w.Execution.Isolated = false
	if err := w.prepareIssueCheckout(ctx, j); err == nil {
		t.Fatal("claim enabled local execution")
	}
	w.Execution.Isolated = true
	for _, change := range []func(*Job){
		func(j *Job) { j.RecordID = "../other" }, func(j *Job) { j.WorkspaceSourceID = "" }, func(j *Job) { j.Isolated = false }, func(j *Job) { j.ExecutionAllowed = false },
	} {
		bad := j
		change(&bad)
		if err := w.prepareIssueCheckout(ctx, bad); err == nil {
			t.Fatal("invalid job created a checkout")
		}
		if dir, err := w.workspace(bad); err == nil || dir != "" {
			t.Fatal("unsafe fallback to shared source")
		}
	}
	if err := os.WriteFile(filepath.Join(source, "sample"), []byte("dirty"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := w.prepareIssueCheckout(ctx, j); err == nil {
		t.Fatal("dirty source accepted")
	}
	if _, err := os.Stat(w.issueRoot(j)); !os.IsNotExist(err) {
		t.Fatal("published incomplete copy")
	}
	if err := os.Mkdir(w.issueRoot(j), 0700); err != nil {
		t.Fatal(err)
	}
	if err := w.prepareIssueCheckout(ctx, j); err == nil {
		t.Fatal("reused an unrelated directory")
	}
}

func TestIsolationHeaders(t *testing.T) {
	w := catalogWorker(t)
	for _, optIn := range []bool{false, true} {
		w.Execution.Isolated = optIn
		want := ""
		if optIn {
			want = "1"
		}
		w.client = &http.Client{Transport: mockHTTP(func(r *http.Request) (*http.Response, error) {
			if got := r.Header.Get("X-Dayguild-Isolation"); got != want {
				t.Error("bad opt-in", got)
			}
			if r.URL.Path == "/guild/worker/workspaces" {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"links":[]}`))}, nil
			}
			return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
		})}
		w.syncWorkspaces(context.Background(), true)
		if err := w.post(context.Background(), "claim", object{"mode": "byos"}, &Job{}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestIssueCheckoutRejectsExternalConfig(t *testing.T) {
	w, j, source := isolationFixture(t)
	ctx := context.Background()
	if _, err := checkoutGit(ctx, source, "config", "--local", "filter.custom.clean", "false"); err != nil {
		t.Fatal(err)
	}
	if err := w.prepareIssueCheckout(ctx, j); err == nil {
		t.Fatal("external filter configuration accepted")
	}
}

func TestIssueCheckoutDoesNotRunHooks(t *testing.T) {
	w, j, source := isolationFixture(t)
	ctx := context.Background()
	hooks := canonicalTempDir(t)
	if err := os.WriteFile(filepath.Join(hooks, "post-checkout"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := checkoutGit(ctx, source, "config", "--local", "core.hooksPath", hooks); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.hooksPath")
	t.Setenv("GIT_CONFIG_VALUE_0", hooks)
	if err := w.prepareIssueCheckout(ctx, j); err != nil {
		t.Fatal("checkout failed with hostile hook settings", err)
	}
}
