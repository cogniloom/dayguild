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

// TestNativeConversation drives the actual bundled App Server across restarts.
// Only its model transport is simulated. No profile, token or account required.
func TestNativeConversation(t *testing.T) {
	if os.Getenv("DAYGUILD_TEST_NATIVE") != "1" {
		t.Skip("requires isolated CLI")
	}
	exe, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected model request to %s", r.URL.Path)
			http.Error(w, "unknown", 400)
			return
		}
		n := calls.Add(1)
		if n == 2 {
			var req struct {
				Input []struct{ Type, Output string }
			}
			err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&req)
			found := false
			for _, item := range req.Input {
				if item.Type == "function_call_output" && strings.Contains(item.Output, "Friday") {
					found = true
				}
			}
			if !found {
				t.Errorf("missing answer in model input, parsing error %v", err)
			}
		}
		id := fmt.Sprintf("resp_%d", n)
		msg := fmt.Sprintf("msg_%d", n)
		w.Header().Set("Content-Type", "text/event-stream")
		emit := func(name string, v object) {
			v["type"] = name
			data, _ := json.Marshal(v)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, data)
			w.(http.Flusher).Flush()
		}
		emit("response.created", object{"response": object{"id": id, "status": "in_progress"}})
		if n == 1 {
			item := object{"type": "function_call", "name": "request_user_input", "id": "fc_test", "call_id": "call_local", "arguments": `{"questions":[{"header":"Schedule","id":"day","question":"Which day?","options":[{"label":"Friday","description":"Friday works"},{"label":"Thursday","description":"Thursday works"}]}]}`}
			emit("response.output_item.added", object{"output_index": 0, "item": item})
			emit("response.output_item.done", object{"output_index": 0, "item": item})
			emit("response.completed", object{"response": object{"id": id, "status": "completed"}})
			return
		}
		item := object{"type": "message", "id": msg, "role": "assistant", "content": []object{}}
		emit("response.output_item.added", object{"output_index": 0, "item": item})
		emit("response.output_text.delta", object{"output_index": 0, "content_index": 0, "item_id": msg, "delta": "Local fixture"})
		item["content"] = []object{{"type": "output_text", "text": "Local fixture"}}
		emit("response.output_item.done", object{"output_index": 0, "item": item})
		emit("response.completed", object{"response": object{"id": id, "status": "completed", "usage": object{"input_tokens": 11, "output_tokens": 2, "total_tokens": 13}}})
	}))
	defer mock.Close()
	worker := Worker{Mode: "byos", Executable: exe, State: t.TempDir()}
	for _, name := range []string{"work", "codex"} {
		if err := os.Mkdir(filepath.Join(worker.State, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	conf := fmt.Sprintf(`model_provider="fixture"
[model_providers.fixture]
name="Fixture"
base_url="%s/v1"
wire_api="responses"
`, mock.URL)
	if err := os.WriteFile(filepath.Join(worker.State, "codex", "config.toml"), []byte(conf), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	session := func(fn func(*server)) {
		t.Helper()
		s, err := worker.startWithInput(true)
		if err != nil {
			t.Fatal(err)
		}
		defer s.close()
		if err = s.initialize(ctx); err != nil {
			t.Fatal(err)
		}
		fn(s)
	}
	var id string
	var answered bool
	queue := make(chan *Control, 1)
	chat := func(s *server) {
		j := Job{Kind: "chat", Model: "gpt-5.4", Effort: "low", Prompt: "Test local response", ThreadID: id, Interactive: true, Poll: func(context.Context) (*Control, error) {
			select {
			case c := <-queue:
				return c, nil
			default:
				return nil, nil
			}
		}}
		result := Event{}
		if e := worker.turn(ctx, s, j, func(v Event) error {
			if v.Question != nil && !answered {
				if len(v.Question.Questions) != 1 || v.Question.Questions[0].ID != "day" {
					return fmt.Errorf("invalid question")
				}
				answered = true
				queue <- &Control{ID: "answer1", Kind: "answer", RequestID: v.Question.RequestID, Answers: map[string][]string{"day": {"Friday"}}}
			}
			return nil
		}, &result); e != nil {
			t.Fatal("turn", e, calls.Load())
		}
		if result.ThreadID == "" || result.Text != "Local fixture" || result.Type != "result" {
			t.Fatal("unexpected response")
		}
		id = result.ThreadID
	}
	session(chat)
	session(chat)
	if !answered || calls.Load() != 3 {
		t.Fatal("expected a question, its answer and a follow-up turn")
	}
	for _, op := range []Operation{{"rename", "Native test"}, {"goal", "Check the client"}, {"clearGoal", ""}, {"archive", ""}, {"unarchive", ""}, {"resume", ""}, {"fork", ""}, {"compact", ""}} {
		session(func(s *server) {
			var e Event
			if err := s.manageThread(ctx, id, op, &e); err != nil {
				t.Fatalf("%s: %v", op.Action, err)
			}
			if e.Type != "thread" || e.ThreadID == "" || (op.Action == "fork") != (e.ThreadID != id) {
				t.Fatal("unexpected thread", op.Action)
			}
			t.Log(op.Action, "completed")
		})
	}
}
