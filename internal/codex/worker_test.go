package codex

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"

	"testing"
	"time"
)

// Re-exec this test binary in place of Codex. The mock sees only child stdio
// and its private work directory, including the scenario written by the test.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "app-server" {
		mock()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func mock() {
	if os.Getenv("DAYGUILD_SECRET") != "" || os.Getenv("OPENAI_API_KEY") != "" || os.Getenv("CODEX_HOME") != filepath.Join(os.Getenv("HOME"), "codex") {
		os.Exit(2)
	}
	data, _ := os.ReadFile("scenario")
	scenario := string(data)
	enc := json.NewEncoder(os.Stdout)
	dec := json.NewDecoder(os.Stdin)
	notify := func(method string, p object) { _ = enc.Encode(object{"method": method, "params": p}) }
	connected := scenario != "device" && scenario != "cancel"
	for {
		var r struct {
			ID     int
			Method string
			Params object
		}
		if dec.Decode(&r) != nil {
			return
		}
		answer := object{}
		switch r.Method {
		case "initialize":
			if scenario == "retry" {
				if _, err := os.Stat("retried"); err != nil {
					os.WriteFile("retried", nil, 0600)
					return
				}
			}
		case "initialized":
			continue
		case "account/login/start":
			if r.Params["type"] == "apiKey" {
				if r.Params["apiKey"] != "fake-key" {
					return
				}
				answer["type"] = "apiKey"
				scenario = "api"
			} else {
				answer = object{"type": "chatgptDeviceCode", "verificationUrl": "https://auth.openai.com/codex/device", "userCode": "test", "loginId": "login"}
				notify("account/login/completed", object{"loginId": "other", "success": false})
				notify("account/login/completed", object{"loginId": "login", "success": true})
				connected = true
			}
		case "account/login/cancel":
			os.WriteFile("cancelled", nil, 0600)
		case "account/read":
			if connected {
				typ := "chatgpt"
				if scenario == "api" {
					typ = "apiKey"
				}
				answer["account"] = object{"type": typ, "email": "sensitive"}
			}
		case "account/logout":
		case "model/list":
			answer["data"] = []object{{"model": "model-1", "isDefault": true, "defaultReasoningEffort": "medium", "supportedReasoningEfforts": []object{{"reasoningEffort": "medium"}}}}
		case "account/rateLimits/read":
			answer["rateLimits"] = object{"primary": object{"usedPercent": 58}, "credits": "private"}
		case "thread/resume", "thread/start":
			if scenario == "review-export" {
				if !strings.Contains(fmt.Sprint(r.Params["developerInstructions"]), "dayguild-review") {
					return
				}
				answer = object{"thread": object{"id": "thread-A"}, "cwd": r.Params["cwd"], "approvalPolicy": "on-request", "approvalsReviewer": "auto_review", "runtimeWorkspaceRoots": []any{r.Params["cwd"]}, "activePermissionProfile": object{"id": "dayguild"}, "sandbox": object{"type": "workspaceWrite"}}
				break
			}
			if scenario == "resume" && (r.Method != "thread/resume" || r.Params["threadId"] != "thread-A" || r.Params["excludeTurns"] != true) {
				return
			}
			if r.Method == "thread/start" && r.Params["excludeTurns"] != nil || r.Params["sandbox"] != "read-only" || r.Params["approvalPolicy"] != "on-request" {
				return
			}
			answer["thread"] = object{"id": "thread-A"}
		case "turn/start":
			if r.Params["effort"] != "medium" || r.Params["model"] != "model-1" {
				return
			}
			f, _ := os.OpenFile("turns", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
			f.WriteString("x")
			f.Close()
			if scenario == "crash" {
				return
			}
			answer["turn"] = object{"id": "turn-B"}
			if scenario != "interrupt" {
				text := "Hello"
				if r.Params["outputSchema"] != nil {
					text = `{"outcome":"handoff","text":"Draft","handoff":"design"}`
				}
				if scenario == "review-export" {
					dir := filepath.Join(os.TempDir(), "dayguild-review")
					if os.WriteFile(filepath.Join(dir, "view.png"), []byte("\x89PNG\r\n\x1a\npreview"), 0600) != nil || os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"title":"View","files":[{"name":"view.png","kind":"image"}]}`), 0600) != nil {
						return
					}
					text = `{"outcome":"complete","text":"Rendered preview","handoff":""}`
				}
				notify("item/completed", object{"threadId": "thread-A", "turnId": "turn-B", "item": object{"type": "agentMessage", "text": text}})
				notify("item/completed", object{"threadId": "thread-A", "turnId": "other", "item": object{"type": "agentMessage", "text": "other"}})
				notify("turn/completed", object{"threadId": "thread-A", "turn": object{"id": "turn-B", "status": "completed"}})
			}
		case "turn/interrupt":
			os.WriteFile("cancelled", nil, 0600)
		default:
			return
		}
		if enc.Encode(object{"id": r.ID, "result": answer}) != nil {
			return
		}
	}
}

func TestWorkerJobs(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "host")
	t.Setenv("DAYGUILD_SECRET", "host")
	for _, scenario := range []string{"device", "cancel", "api", "retry", "resume", "task", "crash", "interrupt", "bad-model", "logout"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			w := Worker{Mode: "byos", Executable: exe, State: t.TempDir()}
			dir := filepath.Join(w.State, "work")
			if os.Mkdir(dir, 0700) != nil || os.WriteFile(filepath.Join(dir, "scenario"), []byte(scenario), 0600) != nil {
				t.Fatal("setup")
			}
			j := Job{Kind: "chat", Prompt: "hello"}
			switch scenario {
			case "device", "cancel":
				j.Kind = "login"
			case "api":
				w.Mode = "byok"
				j.APIKey = "fake-key"
			case "resume":
				j.ThreadID = "thread-A"
			case "bad-model":
				j.Effort = "unsupported"
			case "task":
				j.Kind = "task"
			case "logout":
				j.Kind = "disconnect"
			}
			var e Event
			device := false
			err = w.run(ctx, j, func(p Event) error {
				if p.Type == "device" && p.UserCode == "test" {
					device = true
				}
				if scenario == "cancel" || scenario == "interrupt" && p.TurnID != "" {
					return errLease
				}
				return nil
			}, &e)
			switch scenario {
			case "bad-model":
				if err == nil || e.Uncertain {
					t.Fatal("unsupported effort accepted")
				}
			case "crash":
				data, _ := os.ReadFile(filepath.Join(dir, "turns"))
				if err == nil || !e.Uncertain || string(data) != "x" {
					t.Fatal("turn replayed or uncertainty lost")
				}
			case "cancel", "interrupt":
				if _, stat := os.Stat(filepath.Join(dir, "cancelled")); stat != nil || err != errLease {
					t.Fatal("did not cancel")
				}
			case "device":
				data, _ := json.Marshal(e)
				if !device || !e.Connected || len(e.Models) != 1 || e.RateLimits.Primary.UsedPercent != 58 || strings.Contains(string(data), "sensitive") || strings.Contains(string(data), "private") {
					t.Fatalf("login: %+v %v", e, err)
				}
			case "task":
				if err != nil || e.Outcome != "handoff" || e.Handoff != "design" || e.Text != "Draft" {
					t.Fatalf("task: %+v %v", e, err)
				}
			case "logout":
				if err != nil || e.Type != "status" || e.Connected {
					t.Fatal("disconnect")
				}
			default:
				if err != nil || e.Type != "result" || e.Text != "Hello" || e.TurnID != "turn-B" || e.Uncertain {
					t.Fatalf("chat: %+v %v", e, err)
				}
			}
		})
	}
}

type mockHTTP func(*http.Request) (*http.Response, error)

func (f mockHTTP) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestChatMCPScope(t *testing.T) {
	const secret = "local-chat-lease-token"
	client := &http.Client{Transport: mockHTTP(func(r *http.Request) (*http.Response, error) {
		header := r.Header.Get("X-Dayguild-Chat-MCP")
		agent := r.Header.Get("X-Dayguild-Agent-MCP")
		if r.URL.Path == "/guild/worker/event" {
			if header != "" || agent != "" {
				t.Error("capability advertised outside claims")
			}
			return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
		}
		if header != "1" || agent != "1" {
			t.Error("missing MCP negotiation")
		}
		body := `{"kind":"chat","id":"id","lease":"lease","chatMcpToken":"` + secret + `"}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	w := Worker{Mode: "byos", State: t.TempDir(), Token: "worker", URL: "https://example.org", Executable: exe, client: client}
	if err := os.Mkdir(filepath.Join(w.State, "work"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"claim", "host/claim"} {
		var j Job
		if err := w.post(context.Background(), path, object{}, &j); err != nil || j.ChatMCPToken != secret {
			t.Fatal("missing chat capability")
		}
	}
	if err := w.post(context.Background(), "event", object{}, nil); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []Job{{Kind: "task", ChatMCPToken: secret}, {Kind: "chat", ChatMCPToken: w.Token}, {Kind: "chat", ChatMCPToken: "bad\nheader"}} {
		if _, err := w.startForJob(invalid); err != errGateway {
			t.Fatal("invalid chat capability accepted")
		}
	}
	for _, j := range []Job{{Kind: "chat", ChatMCPToken: secret}, {Kind: "chat"}, {Kind: "task"}, {Kind: "thread"}} {
		s, err := w.startForJob(j)
		if err != nil {
			t.Fatal(err)
		}
		s.close()
		args := strings.Join(s.cmd.Args, " ")
		env := strings.Join(s.cmd.Env, "\n")
		want := j.ChatMCPToken != ""
		if strings.Contains(args, secret) || strings.Contains(args, w.URL+chatMCPPath) != want || strings.Contains(env, chatMCPEnv+"="+secret) != want {
			t.Error("chat lookup escaped its process scope")
		}
	}
}

func TestTransport(t *testing.T) {
	n := 0
	client := &http.Client{Transport: mockHTTP(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer test" || r.URL.Path != "/guild/worker/event" || r.Method != "POST" {
			t.Error("wrong request")
		}
		n++
		code := 409
		switch n {
		case 1:
			code = 503
		case 2:
			code = 204
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	w := Worker{URL: "https://example.org", Token: "test", client: client}
	j := Job{ID: "job", Lease: "lease"}
	if err := w.event(context.Background(), j, Event{Type: "result"}); err != nil {
		t.Fatal(err)
	}
	if err := w.event(context.Background(), j, Event{Type: "result"}); err != errLease || n != 3 {
		t.Fatal("conflict retried")
	}
}

func TestIsolation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if os.WriteFile(filepath.Join(dir, testBinary("codex")), []byte("test"), 0700) != nil {
		t.Fatal("setup")
	}
	w := Worker{URL: "https://example.org", Token: "one", Mode: "byos", State: filepath.Join(dir, "state")}
	lock, err := w.prepare()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.prepare(); err == nil {
		t.Fatal("concurrent state sharing")
	}
	lock.Close()
	lock, err = w.prepare()
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	lock.Close()
	w.Token = "two"
	if _, err := w.prepare(); err == nil {
		t.Fatal("state reused across tokens")
	}
	w.URL = "http://example.org"
	w.Token = "one"
	if _, err := w.prepare(); err == nil {
		t.Fatal("insecure channel")
	}
}

func TestSubscriptionPipeline(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, testBinary("mock-codex"))
	build := exec.Command("go", "build", "-buildvcs=false", "-o", exe, "./testdata/fake")
	if result, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build mock: %v %s", err, result)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	w := Worker{Mode: "byos", Executable: exe, State: dir, URL: "https://example.org", Token: "personal"}
	for _, name := range []string{"work", "codex"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	jobs := []string{"login", "status", "chat", "task", "disconnect", "status"}
	var events []Event
	for _, kind := range jobs {
		var mu sync.Mutex
		w.client = &http.Client{Transport: mockHTTP(func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			defer mu.Unlock()
			if r.Header.Get("Authorization") != "Bearer personal" {
				t.Error("wrong pairing")
			}
			body := ""
			switch r.URL.Path {
			case "/guild/worker/claim":
				body = `{"kind":"` + kind + `","id":"x","lease":"test","prompt":"Hello"}`
			case "/guild/worker/event":
				var e Event
				if err := json.NewDecoder(r.Body).Decode(&e); err != nil || e.Lease != "test" || e.ID != "x" {
					t.Error("event envelope")
				}
				if e.Type != "heartbeat" && e.Type != "progress" {
					events = append(events, e)
				}
			default:
				t.Error("unsupported route")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		var j Job
		if err := w.post(ctx, "claim", object{"mode": w.Mode}, &j); err != nil {
			t.Fatal(err)
		}
		w.handle(ctx, j)
	}
	if len(events) != 7 || events[0].UserCode != "TEST-ONLY" || !events[1].Connected || !events[2].Connected || len(events[2].Models) != 1 || events[2].RateLimits.Primary.UsedPercent != 12 || !strings.HasPrefix(events[3].Text, "Simulated") || events[4].Outcome != "block" || events[5].Connected || events[6].Connected {
		t.Fatalf("pipeline: %+v", events)
	}
}

func TestScopedProposals(t *testing.T) {
	w := Worker{State: canonicalTempDir(t), Project: Project{ID: "base1", Path: canonicalTempDir(t), Files: "plan.md,plan.md"}}
	path := filepath.Join(w.Project.Path, "plan.md")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	j := Job{Kind: "task", ProjectID: "other"}
	if files, err := w.Project.attach(&j); err != nil || len(files) != 0 || j.Prompt != "" {
		t.Fatal("cross project disclosure")
	}
	j.ProjectID = "base1"
	files, err := w.Project.attach(&j)
	if err != nil || len(files) != 1 || !strings.HasSuffix(j.Prompt, `[{"name":"plan.md","content":"original"}]`) {
		t.Fatal("expected one snapshot with only the filename and text")
	}
	e := Event{Outcome: "complete"}
	if w.stage(files, []proposal{{"../plan.md", "invalid"}}, &e) == nil {
		t.Fatal("path traversal accepted")
	}
	if w.stage(files, []proposal{{"plan.md", "new"}}, &e) != nil || e.Outcome != "block" {
		t.Fatal("missing review")
	}
	data, _ := os.ReadFile(path)
	artifacts, _ := filepath.Glob(filepath.Join(w.State, "proposal-*.json"))
	if string(data) != "original" || len(artifacts) != 1 {
		t.Fatal("expected staged changes only")
	}
	var staged []fileVersion
	data, err = os.ReadFile(artifacts[0])
	want := fileVersion{Name: "plan.md", Before: fmt.Sprintf("%x", sha256.Sum256([]byte("original"))), Content: "new"}
	if err != nil || json.Unmarshal(data, &staged) != nil || len(staged) != 1 || staged[0] != want {
		t.Fatal("expected local proposal with the original file digest")
	}
	if err := os.Symlink(path, filepath.Join(w.Project.Path, "link.md")); err != nil {
		const privilegeNotHeld = syscall.Errno(1314)
		if runtime.GOOS == "windows" && (os.IsPermission(err) || errors.Is(err, privilegeNotHeld)) {
			t.Skip("symlink permission required")
		}
		t.Fatal(err)
	}
	w.Project.Files = "link.md"
	if _, err := w.Project.attach(&j); err == nil {
		t.Fatal("symlink accepted")
	}
}

func testBinary(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}
