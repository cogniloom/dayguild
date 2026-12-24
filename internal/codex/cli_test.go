package codex

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Run in a network-disabled sandbox. No existing host identity is accessed.
func TestSignedOutCLI(t *testing.T) {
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
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	s, err := w.start()
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err := s.initialize(ctx); err != nil {
		t.Fatal("initialize", err)
	}
	var status struct{ Account any }
	if err := s.call(ctx, "account/read", object{"refreshToken": false}, &status); err != nil || status.Account != nil {
		t.Fatal("Expected signed out account", err)
	}
	t.Log("Codex initialized and confirmed signed out")
	if err := s.send(ctx, object{"id": 99, "method": "account/login/start", "params": object{"type": "chatgptDeviceCode"}}); err != nil {
		t.Fatal(err)
	}
	for {
		msg, err := s.next(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if string(msg.ID) != "99" {
			continue
		}
		if !strings.Contains(string(msg.Error), "https://auth.openai.com/api/accounts/deviceauth/usercode") {
			t.Fatal("Unexpected device flow response")
		}
		break
	}
	t.Log("Device request reached App Server and returned an offline error")
}

func TestEphemeralKeyCLI(t *testing.T) {
	if os.Getenv("DAYGUILD_TEST_CLI") != "1" {
		t.Skip("requires isolated CLI")
	}
	exe, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	w := Worker{Mode: "byok", Executable: exe, State: t.TempDir()}
	for _, name := range []string{"work", "codex"} {
		if err := os.Mkdir(filepath.Join(w.State, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	const sentinel = "offline-sentinel-not-a-real-key"
	for i := 0; i < 2; i++ {
		s, err := w.start()
		if err != nil {
			t.Fatal(err)
		}
		if err := s.initialize(ctx); err != nil {
			s.close()
			t.Fatal("initialize", err)
		}
		if i == 0 {
			if err := s.call(ctx, "account/login/start", object{"type": "apiKey", "apiKey": sentinel}, nil); err != nil {
				s.close()
				t.Fatal("API key setup", err)
			}
		}
		var status struct{ Account *struct{ Type string } }
		err = s.call(ctx, "account/read", object{"refreshToken": false}, &status)
		if i == 0 {
			models, catalogErr := s.catalog(ctx)
			if catalogErr != nil || len(models) == 0 {
				s.close()
				t.Fatal("model catalog", catalogErr)
			}
			var thread struct{ Thread struct{ ID string } }
			threadErr := s.call(ctx, "thread/start", object{"model": models[0].ID, "sandbox": "read-only", "approvalPolicy": "on-request", "developerInstructions": "Offline thread protocol check."}, &thread)
			if threadErr != nil || thread.Thread.ID == "" {
				s.close()
				t.Fatal("thread/start", threadErr)
			}
			t.Log("Codex returned a model catalog and created a read-only thread without a turn")
		}
		s.close()
		if err != nil || i == 0 && (status.Account == nil || status.Account.Type != "apiKey") || i == 1 && status.Account != nil {
			t.Fatal("Ephemeral storage check failed", err)
		}
	}
	if err := filepath.Walk(w.State, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if strings.Contains(string(data), sentinel) {
				t.Fatal("Key persisted to", filepath.Base(path))
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
