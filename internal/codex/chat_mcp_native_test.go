package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type nativeMCPCase struct {
	name, kind, writeDecision      string
	legacy, review, hosted, resume bool
}

// Exercise the actual app-server and HTTP MCP transport with a local model.
// No account credentials or calls to real project data are needed.
func TestNativeChatMCP(t *testing.T) { nativeMCP(t, nativeMCPCase{kind: "chat", legacy: true}) }

func TestNativeAgentMCP(t *testing.T) {
	for _, tc := range []nativeMCPCase{
		{name: "Dawn", kind: "chat"},
		{name: "Resume", kind: "chat", resume: true},
		{name: "Specialist", kind: "task"},
		{name: "QA", kind: "task", review: true},
		{name: "Brief", kind: "chat", review: true},
		{name: "DawnWrite", kind: "chat", writeDecision: "allow"},
		{name: "SpecialistWrite", kind: "task", writeDecision: "allow"},
		{name: "DawnDenied", kind: "chat", writeDecision: "deny"},
		{name: "HostedWrite", kind: "chat", writeDecision: "allow", hosted: true},
	} {
		t.Run(tc.name, func(t *testing.T) { nativeMCP(t, tc) })
	}
}

// Trust a single synthetic SessionStart hook in the test's disposable
// profile. The CLI supplies the key and hash for this exact fixture.
func nativeHookFixture(t *testing.T, ctx context.Context, w *Worker, config string) string {
	t.Helper()
	dir := filepath.Join(w.profileHome, ".codex")
	script := `cat > "$CODEX_HOME/hook-input"; if [ -n "$DAYGUILD_CHAT_MCP_TOKEN" ]; then echo leaked; else echo clean; fi > "$CODEX_HOME/hook-proof"`
	hooks, _ := json.Marshal(object{"hooks": object{"SessionStart": []object{{"hooks": []object{{"type": "command", "command": script}}}}}})
	if err := os.WriteFile(filepath.Join(dir, "hooks.json"), hooks, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := w.startForJob(Job{Kind: "discover"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err := s.initialize(ctx); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Data []struct {
			Hooks []struct{ Key, CurrentHash, EventName string }
		}
	}
	if err := s.call(ctx, "hooks/list", object{}, &result); err != nil || len(result.Data) != 1 || len(result.Data[0].Hooks) != 1 {
		t.Fatal("missing SessionStart fixture", err)
	}
	h := result.Data[0].Hooks[0]
	if h.EventName != "sessionStart" || h.Key == "" || h.CurrentHash == "" {
		t.Fatal("missing hook metadata")
	}
	return config + fmt.Sprintf("\n[hooks.state.%q]\ntrusted_hash=%q\n", h.Key, h.CurrentHash)
}

func nativeMCP(t *testing.T, tc nativeMCPCase) {
	if os.Getenv("DAYGUILD_TEST_NATIVE") != "1" {
		t.Skip("requires isolated CLI")
	}
	exe, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	agent, personal := !tc.legacy, !tc.legacy && !tc.hosted
	brief := tc.kind == "chat" && tc.review
	namespace := "mcp__dayguild"
	expected := "Check the release."
	if agent {
		namespace = "mcp__dayguild_run"
	}
	if tc.kind == "task" {
		expected = `{"outcome":"complete","text":"Check the release.","handoff":""}`
	}
	const secret = "local-chat-lease-token"
	var resumed atomic.Bool
	write := tc.writeDecision != ""
	toolName, proof, prompt := "project_status", "Atlas verification pending", "How is Atlas?"
	arguments := object{"query": "Atlas", "focus": "launch"}
	if write {
		toolName, proof, prompt = "dayguild_call", "Saved document version 3", "Update the Atlas launch notes."
		arguments = object{"name": "documents_save", "arguments": object{"id": "launch", "version": float64(2), "title": "Atlas", "body": "Ready for review."}}
	}
	payload, err := json.Marshal(arguments)
	if err != nil {
		t.Fatal(err)
	}
	var calls, queries, decisions atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 2<<20))
		if strings.Contains(string(raw), secret) {
			t.Error("token in request body")
		}
		switch r.URL.Path {
		case "/guild/worker/mcp", "/configured":
			extra := r.URL.Path == "/configured"
			if extra && r.Header.Get("Authorization") != "" {
				t.Error("grant leaked into configured server")
			}
			bearer := "Bearer " + secret
			if resumed.Load() {
				bearer += "-next"
			}
			if !extra && r.Header.Get("Authorization") != bearer {
				t.Error("missing MCP credential")
				w.WriteHeader(401)
				return
			}
			if r.Method != "POST" {
				w.WriteHeader(405)
				return
			}
			var req struct {
				ID     json.RawMessage
				Method string
				Params struct {
					ProtocolVersion, Name string
					Arguments             object
				}
			}
			if json.Unmarshal(raw, &req) != nil {
				t.Error("malformed MCP request")
				w.WriteHeader(400)
				return
			}

			var result object
			switch req.Method {
			case "initialize":
				result = object{"protocolVersion": req.Params.ProtocolVersion, "serverInfo": object{"name": "Dayguild", "version": "1"}, "capabilities": object{"tools": object{}}}
			case "notifications/initialized":
				w.WriteHeader(202)
				return
			case "tools/list":
				schema := object{"type": "object", "properties": object{"query": object{"type": "string"}, "focus": object{"type": "string"}}, "required": []string{"query"}}
				if write {
					schema = object{"type": "object", "properties": object{"name": object{"type": "string"}, "arguments": object{"type": "object", "additionalProperties": true}}, "required": []string{"name"}}
				}
				result = object{"tools": []object{{"name": toolName, "description": "Access Dayguild", "inputSchema": schema, "annotations": object{"readOnlyHint": !write, "openWorldHint": false}}, {"name": "other_tool", "description": "Should be filtered", "inputSchema": schema}}}
				if extra {
					result = object{"tools": []object{{"name": "custom_lookup", "description": "An existing tool", "inputSchema": schema, "annotations": object{"readOnlyHint": true}}}}
				}
			case "tools/call":
				if write && (tc.writeDecision != "allow" || decisions.Load() != 1) {
					t.Error("unapproved write")
				}
				if req.Params.Name != toolName || !reflect.DeepEqual(req.Params.Arguments, arguments) {
					t.Error("unexpected tool call")
				}
				queries.Add(1)
				result = object{"content": []object{{"type": "text", "text": proof}}}
			default:
				t.Errorf("unknown MCP request %s", req.Method)
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(object{"jsonrpc": "2.0", "id": req.ID, "result": result})
		case "/v1/responses":
			if r.Header.Get("Authorization") != "" {
				t.Error("model received credential")
			}
			n := calls.Add(1)
			var req struct {
				Text  json.RawMessage
				Tools []struct {
					Name, Type string
					Tools      []struct{ Name string }
				}
				Input []struct {
					Type   string
					Output json.RawMessage
				}
			}
			if json.Unmarshal(raw, &req) != nil {
				t.Error("malformed model request")
			}
			found, configured := false, false
			for _, tool := range req.Tools {
				switch tool.Name {
				case namespace:
					found = len(tool.Tools) == 1 && tool.Tools[0].Name == toolName
				case "mcp__configured":
					configured = len(tool.Tools) == 1 && tool.Tools[0].Name == "custom_lookup"
				case "shell", "shell_command", "exec_command":
					if !personal {
						t.Errorf("unexpected local execution tool %q", tool.Name)
					}
				}
			}
			// A non-read-only MCP call must pass Codex's automatic reviewer.
			// Supply a fixture response only for its separate decision request.
			decision := write && strings.Contains(string(req.Text), `"user_authorization"`)
			if !decision && configured != (personal || tc.legacy) {
				t.Error("wrong configured MCP visibility")
			}
			if personal && !decision {
				for _, skill := range []string{"check-fixture-release", "fixture-plugin-check"} {
					if !bytes.Contains(raw, []byte(skill)) {
						t.Errorf("missing skill %s in %s", skill, tc.name)
					}
				}
			}
			if !found && !decision {
				t.Error("wrong MCP tool selection")
			}
			id := fmt.Sprintf("resp_%d", n)
			w.Header().Set("Content-Type", "text/event-stream")
			emit := func(name string, v object) {
				v["type"] = name
				data, _ := json.Marshal(v)
				fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, data)
				w.(http.Flusher).Flush()
			}
			emit("response.created", object{"response": object{"id": id, "status": "in_progress"}})
			if n == 1 {
				if queries.Load() != 0 || !resumed.Load() && strings.Contains(string(raw), proof) {
					t.Error("automatic project data")
				}
				item := object{"type": "function_call", "name": toolName, "namespace": namespace, "id": "fc_test", "call_id": "call_local", "arguments": string(payload)}
				emit("response.output_item.added", object{"output_index": 0, "item": item})
				emit("response.output_item.done", object{"output_index": 0, "item": item})
			} else {
				reply := expected
				if decision {
					decisions.Add(1)
					reply = fmt.Sprintf(`{"outcome":%q,"rationale":"Local fixture"}`, tc.writeDecision)
				} else {
					confirmed := false
					for _, input := range req.Input {
						if input.Type == "function_call_output" && strings.Contains(string(input.Output), proof) {
							confirmed = true
						}
					}
					if confirmed != (tc.writeDecision != "deny") {
						t.Error("unexpected MCP result")
					}
				}
				item := object{"type": "message", "id": "msg_done", "role": "assistant", "content": []object{}}
				emit("response.output_item.added", object{"output_index": 0, "item": item})
				emit("response.output_text.delta", object{"output_index": 0, "content_index": 0, "item_id": "msg_done", "delta": reply})
				item["content"] = []object{{"type": "output_text", "text": reply}}
				emit("response.output_item.done", object{"output_index": 0, "item": item})
			}
			emit("response.completed", object{"response": object{"id": id, "status": "completed"}})
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer mock.Close()
	worker := Worker{Mode: "byos", Executable: exe, URL: mock.URL, State: t.TempDir()}
	for _, name := range []string{"work", "codex"} {
		if err := os.Mkdir(filepath.Join(worker.State, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if tc.hosted {
		worker.Mode = "byok"
	}
	if personal {
		worker.profileHome = t.TempDir()
		worker.Execution = Execution{Mode: "auto_review", Root: t.TempDir()}
		if err := os.Mkdir(filepath.Join(worker.profileHome, ".codex"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	config := fmt.Sprintf(`model_provider="fixture"
[model_providers.fixture]
name="Fixture"
base_url="%s/v1"
wire_api="responses"
`, mock.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	job := Job{Kind: tc.kind, AgentMCP: agent, PersonalTools: personal, ReviewOnly: tc.review, ExecutionAllowed: personal, ProjectID: "example", Model: "gpt-5.4", Effort: "low", ChatMCPToken: secret, Prompt: prompt, Interactive: true, Poll: func(context.Context) (*Control, error) { return nil, nil }}
	if brief {
		job.ExecutionAllowed, job.Interactive, job.Poll = false, false, nil
	}
	if personal {
		profile := filepath.Join(worker.profileHome, ".codex")
		plugin := filepath.Join(profile, "plugins", "cache", "local", "fixture", "1.0.0")
		for root, name := range map[string]string{profile: "check-fixture-release", plugin: "fixture-plugin-check"} {
			dir := filepath.Join(root, "skills", name)
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			skill := "---\nname: " + name + "\ndescription: Check the release.\n---\nRead the release receipt.\n"
			if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(skill), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Mkdir(filepath.Join(plugin, ".codex-plugin"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(plugin, ".codex-plugin", "plugin.json"), []byte(`{"name":"fixture","version":"1.0.0","description":"Test release skills","skills":"./skills/"}`), 0600); err != nil {
			t.Fatal(err)
		}
		config += "\n[plugins.\"fixture@local\"]\nenabled=true\n"
	}
	run := func(settings string) error {
		t.Helper()
		configPath := filepath.Join(worker.State, "codex", "config.toml")
		if personal {
			configPath = filepath.Join(worker.profileHome, ".codex", "config.toml")
		}
		if err := os.WriteFile(configPath, []byte(settings), 0600); err != nil {
			t.Fatal(err)
		}
		s, err := worker.startForJob(job)
		if err != nil {
			t.Fatal(err)
		}
		defer s.close()
		if err := s.initialize(ctx); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(strings.Join(s.cmd.Args, " "), secret) || strings.Contains(strings.Join(s.cmd.Env, "\n"), secret) {
			t.Error("secret in child process launch")
		}
		if brief && (s.humanApproval || s.workspace != filepath.Join(worker.State, "work") || !strings.Contains(strings.Join(s.cmd.Args, " "), `default_permissions="dayguild-review"`)) {
			t.Error("brief exceeded read-only workspace")
		}
		var result Event
		err = worker.turn(ctx, s, job, func(e Event) error {
			data, _ := json.Marshal(e)
			if strings.Contains(string(data), secret) || strings.Contains(string(data), proof) {
				t.Error("private tool data in progress")
			}
			return nil
		}, &result)
		if err != nil {
			return err
		}
		wantDecisions, wantCalls := int32(0), int32(1)
		if write {
			wantDecisions = 1
		}
		if tc.writeDecision == "deny" {
			wantCalls = 0
		}
		if result.Type != "result" || result.Text != "Check the release." || calls.Load() != 2+wantDecisions || decisions.Load() != wantDecisions || queries.Load() != wantCalls {
			t.Fatalf("unexpected result %q for %d requests/%d reviews/%d tool calls", result.Type, calls.Load(), decisions.Load(), queries.Load())
		}
		if data, err := os.ReadFile(configPath); err != nil || string(data) != settings {
			t.Fatal("modified private configuration")
		}
		job.ThreadID = result.ThreadID
		return nil
	}
	if personal {
		config = `sandbox_mode="workspace-write"
approval_policy="on-request"
approvals_reviewer="guardian_subagent"
` + config
		hook := runtime.GOOS != "windows"
		if hook {
			config = nativeHookFixture(t, ctx, &worker, config)
		}
		config += fmt.Sprintf("[mcp_servers.configured]\nurl=%q\n", mock.URL+"/configured")
		if err := run(config); err != nil {
			t.Fatal(err)
		}
		if tc.resume {
			calls.Store(0)
			queries.Store(0)
			resumed.Store(true)
			job.ChatMCPToken = secret + "-next"
			if err := run(config); err != nil {
				t.Fatal(err)
			}
		}
		if hook {
			dir := filepath.Join(worker.profileHome, ".codex")
			if b, err := os.ReadFile(filepath.Join(dir, "hook-proof")); err != nil || string(b) != "clean\n" {
				t.Fatal("trusted hook did not run with a clean environment", err)
			}
			if err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
				if err != nil || !info.Mode().IsRegular() {
					return err
				}
				b, err := os.ReadFile(path)
				if bytes.Contains(b, []byte(secret)) {
					t.Fatal("lease persisted in", filepath.Base(path))
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	if tc.legacy {
		config += fmt.Sprintf("[mcp_servers.configured]\nurl=%q\n", mock.URL+"/configured")
	}
	if err := run(config); err != nil {
		t.Fatal(err)
	}
}
