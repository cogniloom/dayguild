package studio

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mock(t *testing.T) (*session, *bytes.Buffer, *[]obj) {
	t.Helper()
	cat, e := load()
	if e != nil {
		t.Fatal(e)
	}
	var output bytes.Buffer
	var sent []obj
	s := newSession(cat, t.TempDir(), &output, func(v obj) error { sent = append(sent, v); return nil })
	return s, &output, &sent
}
func TestManifest(t *testing.T) {
	s, _, _ := mock(t)
	for kind, n := range map[string]int{client: 110, server: 10, notice: 88} {
		c := s.cat[kind]
		if len(c.Methods) != n {
			t.Fatalf("%s count", kind)
		}
		for name := range c.Methods {
			s.describe(name)
		}
		if dir := os.Getenv("STUDIO_SCHEMA"); dir != "" {
			b, e := os.ReadFile(filepath.Join(dir, kind+".json"))
			if e != nil {
				t.Fatal(e)
			}
			var doc struct {
				Definitions obj
				OneOf       []struct {
					Description string
					Properties  struct {
						Method struct{ Enum []string }
						Params any
					}
				}
			}
			if e = json.Unmarshal(b, &doc); e != nil {
				t.Fatal(e)
			}
			if len(doc.OneOf) != n || jsonText(c.Definitions) != jsonText(doc.Definitions) {
				t.Fatal("definition drift", kind)
			}
			for _, op := range doc.OneOf {
				name := op.Properties.Method.Enum[0]
				m, ok := c.Methods[name]
				if !ok || m.Description != op.Description || jsonText(m.Params) != jsonText(op.Properties.Params) {
					t.Fatal("method drift", name)
				}
			}
		}
	}
	for a, m := range aliases {
		if err := s.command(a); err != nil {
			t.Errorf("%s %s %v", a, m, err)
		}
	}
}

func TestConfirmation(t *testing.T) {
	s, b, sent := mock(t)
	if s.command("new") != nil || s.confirm == nil || len(*sent) != 0 {
		t.Fatal("premature send")
	}
	if s.command("confirm wrong") == nil {
		t.Fatal("accepted wrong code")
	}
	code := s.confirm.code
	if s.command("confirm "+code) != nil || len(*sent) != 1 || s.command("confirm "+code) == nil {
		t.Fatal("confirmation replay")
	}
	p := as((*sent)[0]["params"])
	if p["sandbox"] != "read-only" || p["approvalPolicy"] != "on-request" {
		t.Fatal(p)
	}
	s.receive(message{ID: json.RawMessage("1"), Result: obj{"thread": obj{"id": "thread"}}})
	if s.thread != "thread" {
		t.Fatal(b)
	}
	if s.command("send hi") != nil || s.confirm == nil {
		t.Fatal(b)
	}
	s.command("confirm " + s.confirm.code)
	s.receive(message{ID: json.RawMessage("2"), Result: obj{"turn": obj{"id": "turn", "status": "inProgress"}}})
	if s.command("interrupt") != nil || s.confirm == nil {
		t.Fatal(b)
	}
	s.command("confirm " + s.confirm.code)
	if (*sent)[2]["method"] != "turn/interrupt" {
		t.Fatal("interrupt")
	}
}
func TestPrivacyAndRestrictions(t *testing.T) {
	s, b, sent := mock(t)
	for _, cmd := range []string{
		`call thread/start {"sandbox":"danger-full-access"}`, `call thread/shellCommand {"threadId":"t","command":"noop"}`,
		`call account/login/start {"type":"apiKey","apiKey":"test"}`, `call config/value/write {"keyPath":"approval_policy","value":"never","mergeStrategy":"replace"}`,
		`call command/exec {"command":["true"],"sandboxPolicy":{"type":"dangerFullAccess"}}`, `call account/read {"refreshToken":true}`, `call fs/readFile {"path":"/etc/passwd"}`, `call fs/readFile {"path":".env"}`, `call turn/start {"input":[]}`, `call invalid {}`,
	} {
		if s.command(cmd) == nil {
			t.Error(cmd)
		}
	}
	if len(*sent) != 0 || s.confirm != nil {
		t.Fatal("unsafe request")
	}
	s.command("watch on")
	s.receive(message{Method: "item/reasoning/textDelta", Params: obj{"delta": "private-text"}})
	s.receive(message{Method: "item/completed", Params: obj{"item": obj{"type": "reasoning", "text": "private-text"}}})
	for _, fragment := range []string{"test\x1b[31m\n", "sk-te", "stingsecret\n"} {
		s.receive(message{Method: "item/agentMessage/delta", Params: obj{"delta": fragment}})
	}
	s.display(obj{"refreshToken": "private-text", "apiKey": "private-text", "environment": obj{"example": "private-text"}})
	if strings.ContainsAny(b.String(), "\x1b\r") || strings.Contains(b.String(), "private-text") || strings.Contains(b.String(), "testingsecret") || !strings.Contains(b.String(), "test") {
		t.Fatal("redaction or streaming failed")
	}
}
func TestServerRequests(t *testing.T) {
	s, _, sent := mock(t)
	s.receive(message{ID: json.RawMessage(`"id-1"`), Method: "item/tool/requestUserInput", Params: obj{"questions": []any{obj{"id": "pick"}}}})
	if len(*sent) != 0 || s.command(`reply 1 {"pick":["blue"]}`) != nil || s.confirm == nil || len(*sent) != 0 {
		t.Fatal("automatic reply")
	}
	s.command("confirm " + s.confirm.code)
	if jsonText((*sent)[0]) != `{"id":"id-1","result":{"answers":{"pick":{"answers":["blue"]}}}}` {
		t.Fatal((*sent)[0])
	}
	s.receive(message{ID: json.RawMessage("2"), Method: "item/commandExecution/requestApproval", Params: obj{"command": "echo hi"}})
	if s.command("allow 2") != nil || len(*sent) != 1 {
		t.Fatal("automatic approval")
	}
	s.command("cancel")
	s.command("deny 2")
	if as((*sent)[1]["result"])["decision"] != "decline" {
		t.Fatal("missing denial")
	}
	s.receive(message{ID: json.RawMessage("3"), Method: "account/chatgptAuthTokens/refresh"})
	if (*sent)[2]["error"] == nil {
		t.Fatal("refresh must be refused")
	}
}
func TestStateIsolation(t *testing.T) {
	root := filepath.Join(t.TempDir(), "studio")
	if e := private(root); e != nil {
		t.Fatal(e)
	}
	if e := private(root); e != nil {
		t.Fatal(e)
	}
	other := t.TempDir()
	os.Chmod(other, 0700)
	os.WriteFile(filepath.Join(other, "worker"), []byte("existing"), 0600)
	if e := private(other); e == nil {
		t.Fatal("adopted existing worker state")
	}
}
func TestPinnedSignedOut(t *testing.T) {
	exe := os.Getenv("STUDIO_CODEX")
	if exe == "" {
		t.Skip("set STUDIO_CODEX to the pinned binary")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	root := filepath.Join(t.TempDir(), "empty")
	events, send, stop, e := process(ctx, exe, root)
	if e != nil {
		t.Fatal(e)
	}
	defer stop()
	cat, e := load()
	if e != nil {
		t.Fatal(e)
	}
	var output bytes.Buffer
	s := newSession(cat, root, &output, send)
	if e = s.initialize(ctx, events); e != nil {
		t.Fatal(e)
	}
	for _, cmd := range []string{"account", "threads", "models", "skills", "mcp"} {
		if e = s.command(cmd); e != nil {
			t.Fatal(e)
		}
		for len(s.calls) > 0 {
			select {
			case m, ok := <-events:
				if !ok {
					t.Fatal("server stopped")
				}
				if m.Method == "" && len(m.Error) > 0 && string(m.Error) != "null" {
					t.Fatalf("request failed %s", cmd)
				}
				if cmd == "account" && m.Method == "" && as(m.Result)["account"] != nil {
					t.Fatal("expected signed-out")
				}
				if e = s.receive(m); e != nil {
					t.Fatal(e)
				}
			case <-ctx.Done():
				t.Fatalf("timeout %s", cmd)
			}
		}
		t.Log(cmd, "ok")
	}
}

func TestStudioModelSettingsAndManagement(t *testing.T) {
	s, b, sent := mock(t)
	if err := s.command("models"); err != nil {
		t.Fatal(err)
	}
	s.receive(message{ID: json.RawMessage("1"), Result: obj{"data": []any{obj{
		"id": "fixture", "defaultReasoningEffort": "medium", "reasoning": "private-text",
		"supportedReasoningEfforts": []any{obj{"reasoningEffort": "high", "description": "High effort", "reasoningContent": "private-text"}},
	}}}})
	if !strings.Contains(b.String(), "high") || !strings.Contains(b.String(), "medium") || strings.Contains(b.String(), "private-text") {
		t.Fatal("model options missing or unfiltered")
	}
	s.thread = "fixture"
	for _, cmd := range []string{"model test", "effort high", "personality friendly", "send Hello"} {
		if e := s.command(cmd); e != nil {
			t.Fatal(e)
		}
	}
	if s.confirm == nil || s.command("confirm "+s.confirm.code) != nil {
		t.Fatal("confirmation failed")
	}
	params := as((*sent)[1]["params"])
	if params["effort"] != "high" || params["personality"] != "friendly" || params["model"] != "test" {
		t.Fatal(params)
	}
	if s.command("model another") != nil || s.effort != "" {
		t.Fatal("stale effort")
	}
	s.calls = map[int]string{}
	for _, cmd := range []string{"rename Demo", "fork", "compact", "goal Write a draft", "clear-goal"} {
		if err := s.command(cmd); err != nil || s.confirm == nil {
			t.Fatal(cmd, err)
		}
		s.command("cancel")
	}
}

func TestProjectPathBoundaries(t *testing.T) {
	s, _, _ := mock(t)
	s.edit = true
	if err := os.Mkdir(s.dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.project(s.dir, true); err == nil {
		t.Fatal("selected Studio state")
	}
	if _, err := s.path(".", true); err == nil {
		t.Fatal("allowed project root write")
	}
	if _, err := s.path(filepath.Join("docs", "new.txt"), true); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(s.dir, "link")); err != nil {
		t.Skip(err)
	}
	if _, err := s.path(filepath.Join("link", "new.txt"), true); err == nil {
		t.Fatal("followed directory link")
	}
}
