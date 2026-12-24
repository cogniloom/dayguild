package runner

import (
	"context"
	"encoding/json"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/httpapi"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func runnerFixture(t *testing.T, steps []core.Step) (*Worker, *core.Service, *core.Claim) {
	t.Helper()
	st, e := core.NewStore(filepath.Join(t.TempDir(), "runner.db"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { st.Close() })
	svc := &core.Service{Store: st}
	a := core.Principal{ID: "test-admin", Role: "admin"}
	b, _ := json.Marshal(core.Pipeline{Name: "Fixture", Ref: "main", Enabled: true, Steps: steps})
	v, e := svc.Execute(a, "pipelines.save", b)
	if e != nil {
		t.Fatal(e)
	}
	b, _ = json.Marshal(map[string]string{"id": v.(*core.Pipeline).ID})
	if _, e = svc.Execute(a, "pipelines.run", b); e != nil {
		t.Fatal(e)
	}
	c, e := svc.Claim("test-runner")
	if e != nil {
		t.Fatal(e)
	}
	secret := "runner-fixture-token-not-production-0000001"
	server, e := httpapi.New(svc, httpapi.Config{PublicURL: "http://runner.test", RunnerToken: secret})
	if e != nil {
		t.Fatal(e)
	}
	http := httptest.NewServer(server.Handler())
	t.Cleanup(http.Close)
	w, e := New(Config{API: http.URL, Token: secret, WorkDir: t.TempDir(), AllowedHosts: []string{"github.com"}, ApprovalTimeout: 8 * time.Second, Secrets: map[string]string{"FIXTURE_SECRET": "hide-this-exact-value"}})
	if e != nil {
		t.Fatal(e)
	}
	return w, svc, c
}
func runState(t *testing.T, s *core.Service, id string) *core.Run {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"id": id})
	v, e := s.Execute(core.Principal{ID: "test-admin", Role: "admin"}, "runs.get", b)
	if e != nil {
		t.Fatal(e)
	}
	return v.(*core.Run)
}
func TestRunnerExecutesAndRedactsLogs(t *testing.T) {
	w, s, c := runnerFixture(t, []core.Step{{ID: "ci", Name: "Tests", Stage: "ci", Command: "test \"$CI\" = true; printf '%s' \"$FIXTURE_SECRET\"; printf '\nreal command executed\n'", Timeout: 5}})
	w.execute(context.Background(), c)
	r := runState(t, s, c.Run.ID)
	if r.Status != "passed" || len(r.Results) != 1 || strings.Contains(r.Results[0].Log, "hide-this-exact-value") || !strings.Contains(r.Results[0].Log, "real command executed") {
		t.Fatal(r)
	}
	files, e := os.ReadDir(w.config.WorkDir)
	if e != nil || len(files) != 0 {
		t.Fatal("job workspace not cleaned", files, e)
	}
}
func TestRunnerFailedSecurityPreventsDeployment(t *testing.T) {
	w, s, c := runnerFixture(t, []core.Step{{ID: "ci", Name: "Tests", Stage: "ci", Command: "true", Timeout: 5}, {ID: "security", Name: "Security", Stage: "security", Command: "echo 'security rejected'; exit 7", Timeout: 5}, {ID: "deploy", Name: "Deploy", Stage: "deploy", Command: "echo 'must not execute'", Timeout: 5}})
	w.execute(context.Background(), c)
	r := runState(t, s, c.Run.ID)
	if r.Status != "failed" || len(r.Results) != 2 || r.Results[1].ExitCode != 7 {
		t.Fatal(r)
	}
}
func TestRunnerDeploymentWaitsForApproval(t *testing.T) {
	w, s, c := runnerFixture(t, []core.Step{{ID: "ci", Name: "Tests", Stage: "ci", Command: "echo verified", Timeout: 5}, {ID: "security", Name: "Security", Stage: "security", Command: "echo scanned", Timeout: 5}, {ID: "deploy", Name: "Deploy", Stage: "deploy", Command: "echo deployed-after-approval", Timeout: 5}})
	done := make(chan struct{})
	go func() { defer close(done); w.execute(context.Background(), c) }()
	deadline := time.Now().Add(5 * time.Second)
	approved := false
	for time.Now().Before(deadline) {
		r := runState(t, s, c.Run.ID)
		if r.Status == "approval" {
			if len(r.Results) != 2 {
				t.Fatal("early approval", r)
			}
			b, _ := json.Marshal(map[string]any{"id": r.ID, "version": r.Version})
			_, e := s.Execute(core.Principal{ID: "approver", Role: "admin"}, "runs.approve", b)
			if e != nil {
				t.Fatal(e)
			}
			approved = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !approved {
		t.Fatal("approval never requested")
	}
	select {
	case <-done:
	case <-time.After(8 * time.Second):
		t.Fatal("runner did not finish")
	}
	r := runState(t, s, c.Run.ID)
	if r.Status != "passed" || r.ApprovedBy != "approver" || len(r.Results) != 3 || !strings.Contains(r.Results[2].Log, "deployed-after-approval") {
		t.Fatal(r)
	}
}
func TestRunnerTimeoutKillsChildProcesses(t *testing.T) {
	w, s, c := runnerFixture(t, []core.Step{{ID: "ci", Name: "Timeout", Stage: "ci", Command: "sleep 30 & wait", Timeout: 1}})
	start := time.Now()
	w.execute(context.Background(), c)
	r := runState(t, s, c.Run.ID)
	if r.Status != "failed" || time.Since(start) > 5*time.Second || !strings.Contains(r.Results[0].Log, "timed out") {
		t.Fatal(r)
	}
}
func TestRunnerHostAllowlistAndEnvironment(t *testing.T) {
	w, _, _ := runnerFixture(t, []core.Step{{ID: "ci", Name: "Test", Stage: "ci", Command: "true", Timeout: 1}})
	for _, repo := range []string{"https://github.com/a/b", "https://GITHUB.COM/a/b"} {
		if e := w.CheckoutAllowed(repo); e != nil {
			t.Fatal(e)
		}
	}
	for _, repo := range []string{"https://github.com.evil.test/a", "https://github.com:8443/a", "file:///tmp/a", "https://u:p@github.com/a", "http://github.com/a", "https://127.0.0.1/a"} {
		if e := w.CheckoutAllowed(repo); e == nil {
			t.Fatal("unsafe repo", repo)
		}
	}
	_, e := New(Config{API: "http://localhost:7000", Token: strings.Repeat("x", 32), WorkDir: t.TempDir(), Secrets: map[string]string{"LD_PRELOAD": "evil"}})
	if e == nil {
		t.Fatal("unsafe env accepted")
	}
}
func TestLogBounds(t *testing.T) {
	b := &logBuffer{}
	n, e := b.Write([]byte(strings.Repeat("x", 100000)))
	if n != 100000 || e != nil || len(b.String()) > 61000 {
		t.Fatal(n, e, len(b.String()))
	}
}

func TestLogRedactionAcrossWritesAndTruncation(t *testing.T) {
	secret := "very-private-value"
	for split := 1; split < len(secret); split++ {
		b := &logBuffer{secrets: []string{secret}}
		b.Write([]byte("prefix " + secret[:split]))
		if got := b.String(); got != "prefix [REDACTED]" {
			t.Fatalf("partial secret escaped at %d: %q", split, got)
		}
		b.Write([]byte(secret[split:] + " done"))
		if got := b.String(); got != "prefix [REDACTED] done" {
			t.Fatalf("split redaction failed: %q", got)
		}
	}
	b := &logBuffer{secrets: []string{"abc", "abcdef"}}
	b.Write([]byte("abcdef"))
	if b.String() != "[REDACTED]" {
		t.Fatal("overlapping secret redaction", b.String())
	}
	b = &logBuffer{secrets: []string{secret}}
	b.Write([]byte(strings.Repeat("x", 59997) + secret))
	if got := b.String(); !strings.HasSuffix(got, "[REDACTED]\n[log truncated at 60 KB]") {
		t.Fatal("truncation exposed secret prefix")
	}
	b = &logBuffer{}
	b.Write([]byte(strings.Repeat("x", 60000)))
	if strings.Contains(b.String(), "truncated") {
		t.Fatal("exact-capacity log marked truncated")
	}
	b.Write([]byte("x"))
	if !strings.Contains(b.String(), "truncated") {
		t.Fatal("overflow not marked")
	}
}

func TestOverlappingAndInvalidUTF8Secrets(t *testing.T) {
	for _, tc := range []struct {
		input   string
		secrets []string
		want    string
	}{
		{"ababa", []string{"aba"}, "[REDACTED]"},
		{"abcd", []string{"abc", "bcd"}, "[REDACTED]"},
		{"begin xxx\xffx end", []string{"xxx\xffx"}, "begin [REDACTED] end"},
		{"normal text", []string{"", "secret"}, "normal text"},
		{"-secret-", []string{"-secret-"}, "[REDACTED]"},
	} {
		if got := redactLog(tc.input, tc.secrets); got != tc.want {
			t.Errorf("redaction %q = %q, want %q", tc.input, got, tc.want)
		}
	}
}
