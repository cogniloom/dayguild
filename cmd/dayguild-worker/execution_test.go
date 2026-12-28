package main

import (
	"path/filepath"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

func TestLocalExecutionConfig(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, k := range []string{"ID", "PATH", "FILES"} {
		t.Setenv("DAYGUILD_PROJECT_"+k, "")
	}
	pair := filepath.Join(home, "profiles", "pair-123")
	if err := privateDirectory(pair); err != nil {
		t.Fatal(err)
	}
	w := codex.Worker{Mode: "byos", State: filepath.Join(pair, "state")}
	if err := loadExecution(&w); err != nil || w.Execution.Mode != "" {
		t.Fatal("unexpected default", err)
	}
	for _, args := range [][]string{{"on"}, {"approve-for-me", "0"}, {"approve-for-me", "5"}, {"autonomy", "on"}} {
		if configureExecution(&w, args) == nil {
			t.Errorf("accepted %v", args)
		}
	}
	if err := configureExecution(&w, []string{"approve-for-me"}); err != nil {
		t.Fatal(err)
	}
	original := executionIdentity(w.Execution)
	if original == "" || w.Execution.Parallel != 4 || !w.Execution.Autonomy {
		t.Fatal("expected approval defaults")
	}
	if err := configureExecution(&w, []string{"bind", "project-1", pair}); err == nil {
		t.Fatal("mapped pairing data")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := configureExecution(&w, []string{"bind", "project-1", dir}); err != nil {
		t.Fatal(err)
	}
	if err := configureExecution(&w, []string{"autonomy", "off"}); err != nil {
		t.Fatal(err)
	}
	if err := configureExecution(&w, []string{"approve-for-me", "3"}); err != nil {
		t.Fatal(err)
	}
	fresh := codex.Worker{Mode: "byos", State: w.State}
	if err := loadExecution(&fresh); err != nil || fresh.Execution.Parallel != 3 || fresh.Execution.Autonomy || fresh.Execution.Projects["project-1"] != dir || executionIdentity(fresh.Execution) == original {
		t.Fatal("restart did not preserve flags", err)
	}
	if err := configureExecution(&fresh, []string{"off"}); err != nil {
		t.Fatal(err)
	}
	w.Execution = codex.Execution{}
	if err := loadExecution(&w); err != nil || w.Execution.Mode != "" || len(w.Execution.Projects) != 0 {
		t.Fatal("disable failed", err)
	}
}

func TestApprovedLocalSources(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	pair := filepath.Join(home, "profiles", "pair-123")
	folder := filepath.Join(home, "app")
	for _, path := range []string{pair, folder} {
		if e := privateDirectory(path); e != nil {
			t.Fatal(e)
		}
	}
	w := codex.Worker{Mode: "byos", State: filepath.Join(pair, "state")}
	if configureExecution(&w, []string{"source", "app", folder}) == nil {
		t.Fatal("enabled without grant")
	}
	for _, args := range [][]string{{"approve-for-me"}, {"isolation", "on"}, {"source", "owner/app", folder}} {
		if e := configureExecution(&w, args); e != nil {
			t.Fatal(e)
		}
	}
	for _, args := range [][]string{{"source", "app", folder}, {"source", "profiles", pair}, {"source", "owner/app", home}, {"sources", "https://example.com/whatever"}, {"sources", "../../private"}, {"sources", "owner/name?token=credential"}, {"bind", "app", folder}} {
		if configureExecution(&w, args) == nil {
			t.Fatal("accepted", args)
		}
	}
	fresh := codex.Worker{Mode: "byos", State: w.State}
	if e := loadExecution(&fresh); e != nil || !fresh.Execution.Isolated || fresh.Execution.Sources["owner/app"] != folder || len(fresh.Execution.Sources) != 1 {
		t.Fatal(e)
	}
	if e := configureExecution(&fresh, []string{"remove-source", "owner/app"}); e != nil || len(fresh.Execution.Sources) != 0 {
		t.Fatal(e)
	}
}

func TestLocalResultPublishingGrant(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	pair := filepath.Join(home, "profiles", "pair-123")
	if err := privateDirectory(pair); err != nil {
		t.Fatal(err)
	}
	w := codex.Worker{Mode: "byos", State: filepath.Join(pair, "state")}
	grant := []string{"publish", "project", "https://project.example.workers.dev"}
	if configureExecution(&w, grant) == nil {
		t.Fatal("enabled without execution")
	}
	if err := configureExecution(&w, []string{"approve-for-me"}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]string{{"publish", "other", "http://project.example.workers.dev"}, {"publish", "..", grant[2]}, {"publish", "project", grant[2], "relative"}, {"publish", "project", "--source"}} {
		if configureExecution(&w, bad) == nil {
			t.Fatal("unsafe local grant")
		}
	}
	if err := configureExecution(&w, grant); err != nil {
		t.Fatal(err)
	}
	original := w.Execution.Publishers["project"]
	if original.Source || original.Packager != "" || original.Grant == "" {
		t.Fatal("unexpected default or missing grant id")
	}
	fresh := codex.Worker{Mode: w.Mode, State: w.State}
	if err := loadExecution(&fresh); err != nil || fresh.Execution.Publishers["project"] != original {
		t.Fatal("grant missing on restart")
	}
	if err := configureExecution(&fresh, append(grant, "--source")); err != nil {
		t.Fatal(err)
	}
	if p := fresh.Execution.Publishers["project"]; !p.Source || p.Grant == original.Grant {
		t.Fatal("source opt-in must create a distinct grant")
	}
	if err := configureExecution(&fresh, []string{"unpublish", "project"}); err != nil || len(fresh.Execution.Publishers) != 0 {
		t.Fatal("unpublish did not remove local permission")
	}
}
