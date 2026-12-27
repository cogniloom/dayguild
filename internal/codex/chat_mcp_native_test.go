package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Exercise the actual app-server and HTTP MCP transport with a local model.
// No account credentials or calls to real project data are needed.
func TestNativeChatMCP(t *testing.T) { nativeLookup(t, "chat", false, false) }

func TestNativeAgentMCP(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		review     bool
	}{
		{"Dawn", "chat", false}, {"Specialist", "task", false}, {"QA", "task", true},
	} {
		t.Run(tc.name, func(t *testing.T) { nativeLookup(t, tc.kind, true, tc.review) })
	}
}

func nativeLookup(t *testing.T, kind string, agent, review bool) {
	if os.Getenv("DAYGUILD_TEST_NATIVE") != "1" {
		t.Skip("requires isolated CLI")
	}
	exe, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	namespace := "mcp__dayguild"
	expected := "Check the release."
	if agent {
		namespace = "mcp__dayguild_run"
	}
	if kind == "task" {
		expected = `{"outcome":"complete","text":"Check the release.","handoff":""}`
	}
	const secret = "local-chat-lease-token"
	const proof = "Atlas verification pending"
	var calls, queries atomic.Int32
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
			if !extra && r.Header.Get("Authorization") != "Bearer "+secret {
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
					Arguments             map[string]string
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
				result = object{"tools": []object{{"name": "project_status", "description": "Find visible project status", "inputSchema": schema, "annotations": object{"readOnlyHint": true}}, {"name": "other_tool", "description": "Should be filtered", "inputSchema": schema}}}
				if extra {
					result = object{"tools": []object{{"name": "custom_lookup", "description": "An existing tool", "inputSchema": schema, "annotations": object{"readOnlyHint": true}}}}
				}
			case "tools/call":
				if req.Params.Name != "project_status" || req.Params.Arguments["query"] != "Atlas" || req.Params.Arguments["focus"] != "launch" {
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
					found = len(tool.Tools) == 1 && tool.Tools[0].Name == "project_status"
				case "mcp__configured":
					configured = true
				case "message_user", "list_mcp_resources", "list_mcp_resource_templates", "read_mcp_resource":
					// Codex exposes MCP discovery, but the server has no resources.
				default:
					if !agent {
						t.Errorf("unexpected chat tool %q", tool.Name)
					}
				}
			}
			if agent && !configured {
				t.Error("lost configured MCP")
			}
			if !found {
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
				if queries.Load() != 0 || strings.Contains(string(raw), proof) {
					t.Error("automatic project data")
				}
				item := object{"type": "function_call", "name": "project_status", "namespace": namespace, "id": "fc_test", "call_id": "call_local", "arguments": `{"query":"Atlas","focus":"launch"}`}
				emit("response.output_item.added", object{"output_index": 0, "item": item})
				emit("response.output_item.done", object{"output_index": 0, "item": item})
			} else {
				confirmed := false
				for _, input := range req.Input {
					if input.Type == "function_call_output" && strings.Contains(string(input.Output), proof) {
						confirmed = true
					}
				}
				if !confirmed {
					t.Error("missing MCP result")
				}
				item := object{"type": "message", "id": "msg_done", "role": "assistant", "content": []object{}}
				emit("response.output_item.added", object{"output_index": 0, "item": item})
				emit("response.output_text.delta", object{"output_index": 0, "content_index": 0, "item_id": "msg_done", "delta": expected})
				item["content"] = []object{{"type": "output_text", "text": expected}}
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
	if agent {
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
	job := Job{Kind: kind, AgentMCP: agent, PersonalTools: agent, ReviewOnly: review, ExecutionAllowed: agent, ProjectID: "example", Model: "gpt-5.4", Effort: "low", ChatMCPToken: secret, Prompt: "How is Atlas?", Interactive: true, Poll: func(context.Context) (*Control, error) { return nil, nil }}
	run := func(settings string) error {
		t.Helper()
		configPath := filepath.Join(worker.State, "codex", "config.toml")
		if agent {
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
		if strings.Contains(strings.Join(s.cmd.Args, " "), secret) {
			t.Error("secret in command line")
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
		if result.Type != "result" || result.Text != "Check the release." || calls.Load() != 2 || queries.Load() != 1 {
			t.Fatalf("unexpected result %q for %d requests/%d lookups", result.Type, calls.Load(), queries.Load())
		}
		if data, err := os.ReadFile(configPath); err != nil || string(data) != settings {
			t.Fatal("modified private configuration")
		}
		return nil
	}
	if agent {
		config = `sandbox_mode="workspace-write"
approval_policy="on-request"
approvals_reviewer="guardian_subagent"
` + config
		if err := run(config + fmt.Sprintf("[mcp_servers.configured]\nurl=%q\n", mock.URL+"/configured")); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := run(config + fmt.Sprintf("[mcp_servers.extra]\nurl=%q\n", mock.URL+"/extra")); err == nil || calls.Load() != 0 || queries.Load() != 0 {
		t.Fatal("unrelated MCP server accepted")
	}
	if err := run(config); err != nil {
		t.Fatal(err)
	}
}
