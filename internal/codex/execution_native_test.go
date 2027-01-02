//go:build !windows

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
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestNativeProjectExecution uses a real App Server, a new signed-out profile
// and a loopback Responses fixture. The command must actually run and its
// output must reach the next model request before completion is accepted.
func TestNativeProjectExecution(t *testing.T) {
	testProjectExecution(t, false)
}

// Code-mode models call exec, which starts the companion code-mode host and
// invokes exec_command from its JavaScript isolate. Testing the direct tool
// alone would miss a package with a missing or unusable host.
func TestNativeCodeModeProjectExecution(t *testing.T) {
	testProjectExecution(t, true)
}

func testProjectExecution(t *testing.T, codeMode bool) {
	t.Helper()
	if os.Getenv("DAYGUILD_TEST_NATIVE") != "1" {
		t.Skip("requires isolated CLI")
	}
	project, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	job := Job{Kind: "task", ProjectID: "project-id", ExecutionAllowed: true, HumanApproval: true, Interactive: true, Poll: func(context.Context) (*Control, error) { return nil, nil },
		Prompt: "Create artifact.txt in this project and verify it.", Model: "gpt-5.4", Effort: "low"}
	nativeProjectTurn(t, nil, project, job, codeMode, "dayguild", `printf verified > artifact.txt && cat artifact.txt`, "verified")
	if b, err := os.ReadFile(filepath.Join(project, "artifact.txt")); err != nil || string(b) != "verified" {
		t.Fatalf("expected a verified file in the granted workspace: %v", err)
	}

	// Review in a new worker. The project is mounted read-only while the
	// test compiler and its cache can use the job's private scratch space.
	for name, contents := range map[string]string{
		"go.mod": "module example.test/fixture\n\ngo 1.23.0\n",
		"artifact_test.go": `package fixture
import ("os"; "testing")
func TestArtifact(t *testing.T) {
    data, err := os.ReadFile("artifact.txt")
    if err != nil || string(data) != "verified" { t.Fatal("incorrect artifact") }
}
`,
	} {
		if err := os.WriteFile(filepath.Join(project, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	job.Prompt, job.ReviewOnly = "Independently verify the existing artifact.", true
	nativeProjectTurn(t, nil, project, job, codeMode, "dayguild-review", `test ! -w . && go test -count=1 -v ./...`, "PASS: TestArtifact")
}

func TestNativeCheckoutCorrection(t *testing.T) {
	if os.Getenv("DAYGUILD_TEST_NATIVE") != "1" {
		t.Skip("requires isolated CLI")
	}
	for _, mode := range []string{"direct", "code", "no evidence folder"} {
		t.Run(mode, func(t *testing.T) {
			worker, job, dir := correctionFixture(t)
			job.Prompt, job.Model, job.Effort = "Fix the sample and check the result.", "gpt-5.4", "low"
			command := `test -r .dayguild-evidence/manifest.json && ! (printf unsafe > .dayguild-evidence/manifest.json) && `
			if mode == "no evidence folder" {
				if err := os.RemoveAll(filepath.Join(dir, ".dayguild-evidence")); err != nil {
					t.Fatal(err)
				}
				job.CheckoutDigest = workDigest(t.Context(), dir)
				worker.checkoutProofs = worker.checkoutKey(job) + job.CheckoutDigest
				command = ""
			}
			before, ok := worker.correctionSnapshot(t.Context(), job)
			if !ok {
				t.Fatal("missing initial proof")
			}
			command += `! (printf unsafe > .git/probe) && printf corrected > sample && test "$(cat sample)" = corrected && printf checked`
			result := nativeProjectTurn(t, worker, dir, job, mode == "code", correctionProfile, command, "checked")
			if err := worker.confirmCorrection(t.Context(), job, before, &result); err != nil ||
				result.CheckoutDigest != workDigest(t.Context(), dir) || !slices.ContainsFunc(result.Activity.Items, completedCommand) {
				t.Fatal("missing correction proof or command", err)
			}
		})
	}
}

func TestNativeCheckoutReceipt(t *testing.T) {
	if os.Getenv("DAYGUILD_TEST_NATIVE") != "1" {
		t.Skip("requires isolated CLI")
	}
	for _, mode := range []string{"direct", "code"} {
		t.Run(mode, func(t *testing.T) {
			w, j, dir := receiptFixture(t)
			j.Prompt, j.Model, j.Effort = "Inspect the packet and check the sample without edits.", "gpt-5.4", "low"
			cmd := `test "$(cat sample)" = corrected && test "$(cat .dayguild-evidence/EX-001/*/checks.log)" = "independent browser fixture" && ! (printf unsafe > sample) && ! (printf unsafe > .dayguild-evidence/probe) && printf checked`
			result := nativeProjectTurn(t, w, dir, j, mode == "code", receiptProfile, cmd, "checked")
			if err := w.confirmCheckout(t.Context(), j, &result); err != nil || result.CheckoutDigest != j.CheckoutDigest || !slices.ContainsFunc(result.Activity.Items, completedCommand) {
				t.Fatal("missing stable packet proof", err)
			}
		})
	}
}

func nativeProjectTurn(t *testing.T, worker *Worker, project string, job Job, codeMode bool, profile, command, expected string) Event {
	t.Helper()
	exe, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	if worker == nil {
		worker = &Worker{Mode: "byos", State: t.TempDir(),
			Execution: Execution{Mode: "auto_review", Projects: map[string]string{"project-id": project}}}
	}
	worker.Executable = exe
	for _, name := range []string{"work", "codex"} {
		if err := os.Mkdir(filepath.Join(worker.State, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	tool, kind := "exec_command", "function_call"
	if codeMode {
		tool, kind = "exec", "custom_tool_call"
	}
	type modelItem struct {
		Type   string
		Output json.RawMessage
	}
	var requests atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools []struct{ Name string }
			Input []modelItem
		}
		if r.Method != "POST" || r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "" ||
			json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&req) != nil {
			t.Error("unexpected model request")
			http.Error(w, "unexpected model request", 400)
			return
		}
		n := requests.Add(1)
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
			if (job.CheckoutCorrection || profile == receiptProfile) && slices.ContainsFunc(req.Tools, func(v struct{ Name string }) bool {
				return strings.Contains(v.Name, "agent") || strings.Contains(v.Name, "mcp") || strings.Contains(v.Name, "web_search")
			}) {
				t.Error("unexpected external or agent tool")
			}
			if !slices.ContainsFunc(req.Tools, func(v struct{ Name string }) bool { return v.Name == tool }) {
				t.Errorf("Codex did not offer %s", tool)
			}
			args, _ := json.Marshal(object{"cmd": command, "yield_time_ms": 60000})
			item := object{"type": kind, "name": tool, "id": "fc_task", "call_id": "call_task"}
			if codeMode {
				item["input"] = "// @exec: {\"yield_time_ms\": 65000}\ntext(await tools.exec_command(" + string(args) + "))"
			} else {
				item["arguments"] = string(args)
			}
			emit("response.output_item.added", object{"output_index": 0, "item": item})
			emit("response.output_item.done", object{"output_index": 0, "item": item})
		} else {
			if !slices.ContainsFunc(req.Input, func(v modelItem) bool {
				return v.Type == kind+"_output" && strings.Contains(string(v.Output), expected)
			}) {
				t.Errorf("Codex did not return %q for %s", expected, profile)
			}
			item := object{"type": "message", "id": "msg_done", "role": "assistant", "content": []object{}}
			text := `{"outcome":"complete","text":"Verified the artifact","handoff":""}`
			emit("response.output_item.added", object{"output_index": 0, "item": item})
			emit("response.output_text.delta", object{"output_index": 0, "content_index": 0, "item_id": "msg_done", "delta": text})
			item["content"] = []object{{"type": "output_text", "text": text}}
			emit("response.output_item.done", object{"output_index": 0, "item": item})
		}
		emit("response.completed", object{"response": object{"id": id, "status": "completed"}})
	}))
	defer model.Close()
	config := fmt.Sprintf(`model_provider="fixture"
[model_providers.fixture]
name="Fixture"
base_url="%s/v1"
wire_api="responses"
`, model.URL)
	if codeMode {
		config += "\n[features]\ncode_mode=true\ncode_mode_only=true\n"
	}
	if err := os.WriteFile(filepath.Join(worker.State, "codex", "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	s, err := worker.startForJob(job)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err := s.initialize(ctx); err != nil {
		t.Fatal(err)
	}
	var result Event
	if err := worker.turn(ctx, s, job, func(Event) error { return nil }, &result); err != nil {
		t.Fatal(err)
	}
	if result.Type != "result" || result.Outcome != "complete" || result.Uncertain || requests.Load() != 2 {
		t.Fatalf("unexpected result %q/%q after %d requests", result.Type, result.Outcome, requests.Load())
	}
	// Resume without overrides so we can inspect the policy Codex applied.
	var effective threadPolicy
	if err := s.call(ctx, "thread/resume", object{"threadId": result.ThreadID, "excludeTurns": true}, &effective); err != nil {
		t.Fatal(err)
	}
	approval := "on-request"
	if job.CheckoutCorrection || profile == receiptProfile {
		approval = "never"
	}
	if effective.Cwd != project || effective.ApprovalPolicy != approval ||
		effective.ApprovalsReviewer != "auto_review" || effective.Sandbox.Type != "workspaceWrite" ||
		effective.ActivePermissionProfile.ID != profile || effective.Sandbox.NetworkAccess {
		t.Fatalf("unexpected effective permissions %+v", effective)
	}
	return result
}
