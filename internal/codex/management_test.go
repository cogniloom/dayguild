package codex

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestSignedOutDiscovery(t *testing.T) {
	if os.Getenv("DAYGUILD_TEST_CLI") != "1" {
		t.Skip("requires isolated CLI")
	}
	exe, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	w := Worker{Mode: "byos", Executable: exe, State: t.TempDir()}
	for _, name := range []string{"work", "codex"} {
		if err := os.Mkdir(filepath.Join(w.State, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	s, err := w.start()
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err = s.initialize(ctx); err != nil {
		t.Fatal(err)
	}
	f, err := s.discover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("skills=%d plugins=%d apps=%d mcp=%d profiles=%d providers=%d features=%d notices=%v", len(f.Skills), len(f.Plugins), len(f.Apps), len(f.MCP), len(f.Profiles), len(f.Providers), len(f.Features), f.Warnings)
	if s.version == "" {
		t.Fatal("missing reported version")
	}
	if len(f.Features) == 0 || len(f.Providers) == 0 {
		t.Fatal("missing feature or provider catalogue")
	}
}
func TestManagementCannotDispatchRemoteMethods(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	s := &server{}
	for _, name := range []string{"command/exec", "thread/shellCommand", "fs/writeFile", "account/login/start", "thread/delete"} {
		if s.manageThread(ctx, "t", Operation{Action: name}, &Event{}) == nil || s.seq != 0 {
			t.Fatal("unexpected method forwarded")
		}
	}
}
func TestControlCannotBeDeserialized(t *testing.T) {
	var j Job
	if json.Unmarshal([]byte(`{"interactive":true,"poll":"external"}`), &j) != nil || j.Poll != nil {
		t.Fatal("poll must be assigned only in the worker")
	}
}
