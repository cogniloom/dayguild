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
