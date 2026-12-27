package codex

import (
	"os"
	"path/filepath"
	"testing"
)

// Use actual directories even when the OS temporary root is a symlink.
func canonicalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestExecutionGrants(t *testing.T) {
	state, root, mapped := canonicalTempDir(t), canonicalTempDir(t), canonicalTempDir(t)
	w := Worker{Mode: "byos", State: state, Execution: Execution{Mode: "auto_review", Parallel: 2, Autonomy: true, Root: root, Projects: map[string]string{"known": mapped}}}
	j := Job{Kind: "task", ProjectID: "known", ExecutionAllowed: true}
	if got, e := w.workspace(j); e != nil || got != mapped || !w.autonomous() || w.parallelism() != 2 {
		t.Fatalf("grant %q %v", got, e)
	}
	for _, test := range []Job{{Kind: "chat", ExecutionAllowed: true, ProjectID: "known"}, {Kind: "status", ExecutionAllowed: true, ProjectID: "known"}, {Kind: "task", ProjectID: "known"}} {
		if got, e := w.workspace(test); e != nil || got != "" {
			t.Errorf("unexpected grant %s", got)
		}
	}
	j.ProjectID = "unmapped"
	fallback, e := w.workspace(j)
	if e != nil || filepath.Dir(fallback) != root {
		t.Fatal(e)
	}
	if again, e := w.workspace(j); e != nil || again != fallback {
		t.Fatal("unstable workspace")
	}
	j.ProjectID = "other"
	if other, e := w.workspace(j); e != nil || other == fallback {
		t.Fatal("reused workspace")
	}
	for _, bad := range []string{"", "..", "../../escape", "/absolute"} {
		j.ProjectID = bad
		if _, e := w.workspace(j); e == nil {
			t.Error("allowed invalid project key")
		}
	}
	for _, bad := range []string{root, mapped, state, fallback, filepath.Dir(state)} {
		w.Execution.Projects["other"] = bad
		if w.ValidateExecution() == nil {
			t.Errorf("accepted overlapping path %q", bad)
		}
	}
	delete(w.Execution.Projects, "other")
	if err := os.Symlink(mapped, filepath.Join(root, "link")); err == nil {
		w.Execution.Projects["known"] = filepath.Join(root, "link")
		if w.ValidateExecution() == nil {
			t.Error("accepted symlink")
		}
		w.Execution.Projects["known"] = mapped
	}
	w.Mode = "byok"
	if w.ValidateExecution() == nil || w.parallelism() != 1 || w.autonomous() {
		t.Fatal("allowed hosted worker")
	}
	w.Mode = "byos"
	w.Execution.Parallel = 5
	if w.ValidateExecution() == nil {
		t.Fatal("accepted excessive concurrency")
	}
	w.Execution.Parallel = 1
	w.Execution.Mode = "invalid"
	if w.ValidateExecution() == nil {
		t.Fatal("unknown mode")
	}
	w.Execution = Execution{}
	if w.ValidateExecution() != nil || w.autonomous() || w.parallelism() != 1 {
		t.Fatal("old worker defaults")
	}
}

func TestExecutionConfirmsActualPolicy(t *testing.T) {
	v := threadPolicy{Cwd: "project", RuntimeWorkspaceRoots: []string{"project"}, ApprovalPolicy: "on-request", ApprovalsReviewer: "auto_review"}
	v.ActivePermissionProfile.ID = "dayguild"
	v.Sandbox.Type = "workspaceWrite"
	if !v.approved("project", false) || v.approved("project", true) {
		t.Fatal("known policy refused")
	}
	for _, change := range []func(*threadPolicy){
		func(p *threadPolicy) { p.Sandbox.Type = "dangerFullAccess" },
		func(p *threadPolicy) { p.Sandbox.NetworkAccess = true },
		func(p *threadPolicy) { p.ApprovalsReviewer = "user" },
		func(p *threadPolicy) { p.ApprovalPolicy = "never" },
		func(p *threadPolicy) { p.ActivePermissionProfile.ID = "" },
		func(p *threadPolicy) { p.Cwd = "other" },
		func(p *threadPolicy) { p.RuntimeWorkspaceRoots = []string{"a", "b"} },
		func(p *threadPolicy) { p.Sandbox.WritableRoots = []string{"a"} },
	} {
		c := v
		change(&c)
		if c.approved("project", false) {
			t.Error("unexpected runtime policy accepted")
		}
	}
}
