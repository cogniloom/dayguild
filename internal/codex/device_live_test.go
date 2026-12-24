package codex

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// This opt-in test only requests and immediately cancels a disposable device
// challenge. It never uses an existing session, shows a code, or starts a turn.
func TestSignedOutDeviceChallenge(t *testing.T) {
	exe := os.Getenv("DAYGUILD_DEVICE_TEST_BINARY")
	if exe == "" {
		t.Skip("requires explicit CLI path")
	}
	w := Worker{Mode: "byos", Executable: exe, State: t.TempDir()}
	for _, d := range []string{"work", "codex"} {
		if e := os.Mkdir(filepath.Join(w.State, d), 0700); e != nil {
			t.Fatal(e)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s, e := w.start()
	if e != nil {
		t.Fatal(e)
	}
	defer s.close()
	if s.initialize(ctx) != nil {
		t.Fatal("initialize failed")
	}
	var status struct{ Account any }
	if s.call(ctx, "account/read", object{"refreshToken": false}, &status) != nil || status.Account != nil {
		t.Fatal("expected a signed-out profile")
	}
	var v struct{ LoginID, VerificationURL, UserCode, Type string }
	if e := s.call(ctx, "account/login/start", object{"type": "chatgptDeviceCode"}, &v); e != nil {
		t.Fatal("unable to start device auth")
	}
	if v.LoginID == "" {
		t.Fatal("missing login identifier")
	}
	var result struct{ Status string }
	if s.call(ctx, "account/login/cancel", object{"loginId": v.LoginID}, &result) != nil || result.Status != "canceled" {
		t.Fatal("cancellation was not confirmed")
	}
	if v.UserCode == "" || v.VerificationURL != "https://auth.openai.com/codex/device" || v.Type != "chatgptDeviceCode" {
		t.Fatal("unexpected response format")
	}
	if s.call(ctx, "account/read", object{"refreshToken": false}, &status) != nil || status.Account != nil {
		t.Fatal("unexpected session")
	}
	t.Log("verified live device authorization challenge and cancellation, still signed out")
}
