package guild

import (
	"bufio"
	"bytes"
	"context"
	"encoding/pem"
	"fmt"
	"io/fs"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
	"github.com/cogniloom/dayguild/web"
)

// Real outbound TLS, a real compiled personal runner and an isolated stdio
// peer. The child has no access to a preexisting account or browser profile.
func TestConnectProcess(t *testing.T) {
	if os.Getenv("DAYGUILD_TEST_PROCESS") != "1" {
		t.Skip("requires disposable loopback TLS listener")
	}
	root := t.TempDir()
	for bin, pkg := range map[string]string{"dayguild-worker": "../../cmd/dayguild-worker", "codex": "../codex/testdata/fake"} {
		build := exec.Command("go", "build", "-buildvcs=false", "-o", filepath.Join(root, bin), pkg)
		if b, e := build.CombinedOutput(); e != nil {
			t.Fatalf("build %s: %v %s", bin, e, b)
		}
	}
	l := httptest.NewUnstartedServer(nil)
	origin := "https://" + l.Listener.Addr().String()
	assets, _ := fs.Sub(web.Assets, "public")
	s, e := New(Config{Data: filepath.Join(root, "server"), Key: bytes.Repeat([]byte{22}, 32), Assets: assets, Origin: origin, Accounts: oauthAccounts, Ledger: oauthLedger})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	l.Config.Handler = s
	l.StartTLS()
	defer l.Close()
	if e := os.WriteFile(filepath.Join(root, "ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: l.Certificate().Raw}), 0600); e != nil {
		t.Fatal(e)
	}
	a := memberFixture(t, s, "z", "")
	start := func(args ...string) (*exec.Cmd, *bufio.Scanner) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		t.Cleanup(cancel)
		cmd := exec.CommandContext(ctx, filepath.Join(root, "dayguild-worker"), args...)
		// The fixture owns the process lifecycle, never install an OS service.
		cmd.Env = []string{"PATH=" + root, "HOME=" + root, "DAYGUILD_HEADLESS=1", "DAYGUILD_CONTAINER=1", "SSL_CERT_FILE=" + filepath.Join(root, "ca.pem")}
		cmd.Dir = root
		pipe, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stderr = os.Stderr
		if e = cmd.Start(); e != nil {
			t.Fatal(e)
		}
		return cmd, bufio.NewScanner(pipe)
	}
	cmd, sc := start("connect", origin, "--headless")
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	if !sc.Scan() || !strings.Contains(sc.Text(), "container") || !strings.Contains(sc.Text(), "allowance") {
		t.Fatal("missing container usage disclosure")
	}
	if !sc.Scan() {
		t.Fatal("missing connection URL")
	}
	id, ok := strings.CutPrefix(sc.Text(), "Open "+origin+"/#connect=")
	if !ok || len(id) != 32 || !sc.Scan() {
		t.Fatal("unexpected connection URL")
	}
	code := a.call("/guild/link/info?id="+id, "", "", 200)["code"].(string)
	if !strings.HasSuffix(sc.Text(), code) {
		t.Fatal("runner and browser comparison codes differ")
	}
	a.call("/guild/link/approve", fmt.Sprintf(`{"id":%q,"consent":true}`, id), "", 200)
	await := func(marker string, max time.Duration) {
		t.Helper()
		deadline := time.Now().Add(max)
		for time.Now().Before(deadline) {
			if strings.Contains(a.req("/guild/me", "", "", false).Body.String(), marker) {
				return
			}
			time.Sleep(150 * time.Millisecond)
		}
		t.Fatalf("no %q before deadline", marker)
	}
	await("TEST-ONLY", 9*time.Second)
	await("offline-test", 9*time.Second)
	host := a.hosts(1)[0]
	if !installationID.MatchString(host.ID) || host.Version != codex.ConnectVersion() || host.Platform != codex.ConnectPlatform || !host.Online {
		t.Fatal("compiled worker did not report its installation and release")
	}
	a.call("/guild/chat", `{"text":"Confirm connection"}`, "", 200)
	await("Simulated subscription reply", 4*time.Second)
	a.call("/guild/control", `{"action":"discover"}`, "", 200)
	await("Capabilities refreshed", 6*time.Second)
	me := a.call("/guild/me", "", "", 200)
	if strings.Contains(fmt.Sprint(me["assistant"]), "/tmp/local-private") {
		t.Fatal("exposed local path")
	}
	threads := me["threads"].([]any)
	if len(threads) != 1 {
		t.Fatalf("expected one conversation")
	}
	threadKey := threads[0].(map[string]any)["id"].(string)
	thread := func(action, text string) {
		a.call("/guild/thread", fmt.Sprintf(`{"action":%q,"text":%q,"id":%q}`, action, text, threadKey), "", 200)
		for end := time.Now().Add(6 * time.Second); time.Now().Before(end); {
			pending := false
			for _, job := range a.call("/guild/me", "", "", 200)["jobs"].([]any) {
				x := job.(map[string]any)
				if x["kind"] == "thread" && x["state"] != "done" {
					pending = true
				}
			}
			if !pending {
				return
			}
			time.Sleep(180 * time.Millisecond)
		}
		t.Fatal("conversation action failed: " + action)
	}
	thread("rename", "Test conversation")
	thread("goal", "Complete fixture")
	thread("clearGoal", "")
	thread("compact", "")
	thread("archive", "")
	thread("unarchive", "")
	thread("resume", "")
	thread("fork", "")
	if len(a.call("/guild/me", "", "", 200)["threads"].([]any)) != 2 {
		t.Fatal("missing fork")
	}
	a.call("/guild/chat", `{"text":"exercise live controls"}`, "", 200)
	await("Prepare a draft", 6*time.Second)
	active := a.call("/guild/me", "", "", 200)["jobs"].([]any)[0].(map[string]any)
	a.call("/guild/live", fmt.Sprintf(`{"kind":"steer","text":"Keep it short","id":%q,"turnRef":%q}`, active["id"], active["turnRef"]), "", 200)
	await("Which color?", 7*time.Second)
	a.call("/guild/live", fmt.Sprintf(`{"kind":"answer","id":%q,"requestId":"985","answers":{"color":["amber"]},"turnRef":%q}`, active["id"], active["turnRef"]), "", 200)
	await("Guidance and choice accepted", 7*time.Second)
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	a.call("/guild/control", `{"action":"disconnect"}`, "", 200)
	cmd, _ = start("resume")
	await(`"kind":"disconnect","state":"done"`, 6*time.Second)
	if a.hosts(1)[0].ID != host.ID {
		t.Fatal("resuming created a different installation")
	}
	a.call("/guild/control", `{"action":"unpair"}`, "", 200)
}
