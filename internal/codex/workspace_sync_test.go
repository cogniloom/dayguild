package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func catalogWorker(t *testing.T) *Worker {
	t.Helper()
	return &Worker{
		URL: "https://example.test", Token: "personal", Mode: "byos", State: canonicalTempDir(t), installationID: strings.Repeat("a", 32),
		Execution: Execution{Mode: "auto_review", Root: canonicalTempDir(t), Parallel: 2,
			Projects: map[string]string{"fixed": canonicalTempDir(t)},
			Sources:  map[string]string{"owner/project": canonicalTempDir(t)}},
	}
}

func TestWorkspaceSourceValidation(t *testing.T) {
	w := catalogWorker(t)
	if err := w.ValidateExecution(); err != nil {
		t.Fatal(err)
	}
	source := w.Execution.Sources["owner/project"]
	other := canonicalTempDir(t)
	child := filepath.Join(source, "child")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{w.State, w.Execution.Root, w.Execution.Projects["fixed"], source, child, filepath.Dir(source), "relative"} {
		w.Execution.Sources["another"] = path
		if w.ValidateExecution() == nil {
			t.Errorf("allowed unsafe directory %q", path)
		}
	}
	delete(w.Execution.Sources, "another")
	for _, label := range []string{"", "..", "owner/../project", "bad\nname", "file:///tmp", "a/b/c", "https://secret@host", strings.Repeat("x", 101)} {
		w.Execution.Sources[label] = other
		if w.ValidateExecution() == nil {
			t.Errorf("allowed unsafe label %q", label)
		}
		delete(w.Execution.Sources, label)
	}
	if err := os.Symlink(other, filepath.Join(source, "link")); err == nil {
		w.Execution.Sources["other"] = filepath.Join(source, "link")
		if w.ValidateExecution() == nil {
			t.Fatal("symlink accepted")
		}
	}
}

func TestWorkspaceReportBeforeClaim(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		w := catalogWorker(t)
		// A restarted service must not reuse a previously acknowledged binding.
		w.managed, w.catalogReady = map[string]string{"obsolete": "old-source"}, true
		reportCount := 0
		dir := w.Execution.Sources["owner/project"]
		id := w.sourceID("owner/project", dir)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		w.client = &http.Client{Transport: mockHTTP(func(r *http.Request) (*http.Response, error) {
			if r.Header.Get("Authorization") != "Bearer personal" || r.Header.Get("X-Dayguild-Installation") != w.installationID || r.Header.Get("X-Dayguild-Parallelism") != "2" {
				t.Error("missing pairing or worker settings")
			}
			raw, _ := io.ReadAll(r.Body)
			code, body := 200, ""
			switch r.URL.Path {
			case "/guild/worker/workspaces":
				reportCount++
				if legacy {
					code = 404
					break
				}
				var report workspaceReport
				if strings.Contains(string(raw), t.Name()) || json.Unmarshal(raw, &report) != nil ||
					report.InstallationID != w.installationID || len(report.Sources) != 1 || report.Sources[0].ID != id || report.Sources[0].Label != "owner/project" || len(report.Bound) != reportCount || report.Bound[0].ProjectID != "fixed" || report.Bound[0].Kind != "local" {
					t.Error("unsafe or incomplete report")
					return nil, errGateway
				}
				if reportCount == 2 && (report.Bound[1].Kind != "managed" || report.Bound[1].SourceID != id) {
					t.Error("unacknowledged binding")
				}
				body = fmt.Sprintf(`{"links":[{"projectId":"remote","sourceId":%q}]}`, id)
			case "/guild/worker/claim":
				if legacy && (reportCount != 1 || r.Header.Get("X-Dayguild-Workspaces") != "") || !legacy && (reportCount != 2 || r.Header.Get("X-Dayguild-Workspaces") != "1") {
					t.Error("claim before synchronization")
				}
				code = 403
			default:
				t.Error("unexpected route")
			}
			return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		err := w.dispatch(ctx, 1, func(context.Context, Job) { t.Error("unexpected job") })
		cancel()
		if err != ErrRevoked {
			t.Fatal("worker didn't claim normally", err)
		}
		j := Job{Kind: "task", ExecutionAllowed: true, ProjectID: "remote", WorkspaceSourceID: id}
		got, err := w.workspace(j)
		if !legacy && (err != nil || got != dir) || legacy && (err == nil || got != "") {
			t.Fatal("source mismatch", err)
		}
	}
}

func TestWorkspaceLinksOnlyAuthorizedAndIdle(t *testing.T) {
	w := catalogWorker(t)
	dir := w.Execution.Sources["owner/project"]
	id := w.sourceID("owner/project", dir)
	link := fmt.Sprintf(`{"projectId":"current","sourceId":%q}`, id)
	valid := `{"links":[` + link + `]}`
	reply := valid
	w.client = &http.Client{Transport: mockHTTP(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})}
	ctx := context.Background()
	w.syncWorkspaces(ctx, false)
	if len(w.managed) != 0 {
		t.Fatal("applied during active job")
	}
	w.syncWorkspaces(ctx, true)
	if w.managed["current"] != id {
		t.Fatal("not applied when idle")
	}
	for _, bad := range []string{
		`{}`, `{"links":null}`, strings.Replace(valid, `"projectId"`, `"isolated":true,"projectId"`, 1), strings.Replace(valid, id, "/tmp", 1), strings.Replace(valid, "current", "fixed", 1),
		`{"links":[` + link + "," + strings.Replace(link, "current", "other", 1) + `]}`,
		strings.Replace(valid, "current", "../path", 1),
	} {
		reply = bad
		w.syncWorkspaces(ctx, true)
		if w.catalogReady || len(w.managed) != 1 || w.managed["current"] != id {
			t.Error("accepted invalid mapping")
		}
	}
	reply = valid
	w.syncWorkspaces(ctx, true)
	if !w.catalogReady {
		t.Fatal("valid snapshot not restored")
	}
	for _, job := range []Job{
		{Kind: "chat", ExecutionAllowed: true, ProjectID: "current", WorkspaceSourceID: id},
		{Kind: "task", ProjectID: "current", WorkspaceSourceID: id},
		{Kind: "task", ExecutionAllowed: true, ProjectID: "other", WorkspaceSourceID: id},
		{Kind: "task", ExecutionAllowed: true, ProjectID: "current", WorkspaceSourceID: "/tmp"},
	} {
		if got, err := w.workspace(job); err == nil || got != "" {
			t.Error("invalid claim reached workspace")
		}
	}
	reply = `{"links":[]}`
	w.syncWorkspaces(ctx, true)
	if got, err := w.workspace(Job{Kind: "task", ExecutionAllowed: true, ProjectID: "current", WorkspaceSourceID: id}); err == nil || got != "" {
		t.Error("revoked link retained")
	}
}

func TestWorkspaceUnlinkDuringSync(t *testing.T) {
	w := catalogWorker(t)
	ctx := context.Background()
	dir := w.Execution.Sources["owner/project"]
	job := Job{Kind: "task", ProjectID: "app", ExecutionAllowed: true, WorkspaceSourceID: w.sourceID("owner/project", dir)}
	link := fmt.Sprintf(`{"links":[{"projectId":"app","sourceId":%q}]}`, job.WorkspaceSourceID)
	calls := 0
	w.client = &http.Client{Transport: mockHTTP(func(r *http.Request) (*http.Response, error) {
		calls++
		body := link
		if calls == 2 {
			body = `{"links":[]}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	w.syncWorkspaces(ctx, true)
	if w.catalogReady || calls != 2 {
		t.Fatal("lost unlink during acknowledgment")
	}
	if got, err := w.workspace(job); err == nil || got != "" {
		t.Fatal("accepted stale source after unlink")
	}
	w.syncWorkspaces(ctx, true)
	if got, err := w.workspace(job); err != nil || got != dir {
		t.Fatal("fresh link inaccessible", err)
	}
	// An unlink during a long poll can yield an ordinary assignment before
	// the next idle sync. It must use only its local project folder.
	ordinary := job
	ordinary.WorkspaceSourceID = ""
	if got, err := w.workspace(ordinary); err != nil || filepath.Dir(got) != w.Execution.Root {
		t.Fatal("ordinary assignment used a cached link", err)
	}
	w.installationID = strings.Repeat("b", 32)
	if got, err := w.workspace(job); err == nil || got != "" {
		t.Fatal("source migrated across installations")
	}
	w.installationID = strings.Repeat("a", 32)
	delete(w.Execution.Sources, "owner/project")
	if got, err := w.workspace(job); err == nil || got != "" {
		t.Fatal("removed source accessible to old claim")
	}
}

func TestWorkspaceOfflineVolumeHoldsOnlyItsAssignments(t *testing.T) {
	w := catalogWorker(t)
	dir := w.Execution.Sources["owner/project"]
	id := w.sourceID("owner/project", dir)
	w.catalogReady = true
	w.managed = map[string]string{"project": id}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := w.ValidateExecution(); err != nil {
		t.Fatal(err)
	}
	if len(w.workspaceReport().Sources) > 0 {
		t.Fatal("missing source advertised")
	}
	if _, err := w.workspace(Job{Kind: "task", ExecutionAllowed: true, ProjectID: "project", WorkspaceSourceID: id}); err == nil {
		t.Fatal("missing source accepted")
	}
	if path, err := w.workspace(Job{Kind: "task", ExecutionAllowed: true, ProjectID: "fixed"}); err != nil || path != w.Execution.Projects["fixed"] {
		t.Fatal("unrelated project blocked", err)
	}
}
