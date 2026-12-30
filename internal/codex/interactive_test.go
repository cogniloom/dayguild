package codex

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func update(method string, p object) message {
	p["threadId"] = "thread"
	if _, ok := p["turnId"]; !ok {
		p["turnId"] = "turn"
	}
	data, _ := json.Marshal(p)
	return message{Method: method, Params: data}
}
func completion() message {
	return update("turn/completed", object{"turn": object{"id": "turn", "status": "completed"}})
}
func TestActivitySnapshot(t *testing.T) {
	for _, kind := range []string{"chat", "task"} {
		t.Run(kind, func(t *testing.T) {
			s := server{messages: make(chan message, 16)}
			s.messages <- update("item/agentMessage/delta", object{"itemId": "a", "delta": "Hi "})
			s.messages <- update("item/agentMessage/delta", object{"itemId": "a", "delta": "there"})
			s.messages <- update("item/agentMessage/delta", object{"itemId": "a", "delta": "SECRET", "turnId": "another"})
			s.messages <- update("item/reasoning/textDelta", object{"delta": "SECRET"})
			s.messages <- update("item/completed", object{"item": object{"type": "reasoning", "id": "r", "content": "SECRET"}})
			s.messages <- update("item/started", object{"item": object{"type": "mcpToolCall", "id": "t", "tool": "test", "server": "local", "arguments": "SECRET"}})
			s.messages <- update("turn/plan/updated", object{"plan": []object{{"step": "Review", "status": "inProgress"}}})
			s.messages <- update("turn/diff/updated", object{"diff": "+one"})
			s.messages <- update("thread/tokenUsage/updated", object{"tokenUsage": object{"total": object{"inputTokens": 15, "cachedInputTokens": 5, "outputTokens": 9, "totalTokens": 24}, "modelContextWindow": 1000}})
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			e := Event{ThreadID: "thread", TurnID: "turn"}
			finished := false
			var snapshots []Event
			answer, err := s.stream(ctx, Job{Kind: kind}, func(progress Event) error {
				snapshots = append(snapshots, progress)
				s.messages <- update("item/completed", object{"item": object{"type": "mcpToolCall", "id": "t", "result": "SECRET"}})
				s.messages <- update("item/completed", object{"item": object{"type": "agentMessage", "id": "a", "text": "final"}})
				s.messages <- completion()
				return nil
			}, &e, &finished, time.Millisecond)
			if err != nil || !finished || answer != "final" || len(snapshots) != 1 {
				t.Fatal(err, answer, len(snapshots))
			}
			a := snapshots[0].Activity
			if a.Diff != "+one" || len(a.Items) != 1 || a.Items[0].Status != "inProgress" || e.Activity.Items[0].Status != "completed" || a.Plan[0].Step != "Review" || a.Usage.Total != 24 || a.Usage.Context != 1000 {
				t.Fatalf("bad snapshot %+v", a)
			}
			if kind == "chat" && a.Message != "Hi there" || kind == "task" && (a.Message != "" || e.Activity.Message != "") {
				t.Fatal("message not filtered")
			}
			raw, _ := json.Marshal([]Event{snapshots[0], e})
			if strings.Contains(string(raw), "SECRET") {
				t.Fatal("protected data exposed")
			}
		})
	}
}

func TestInteractiveAnswer(t *testing.T) {
	in, out := io.Pipe()
	defer in.Close()
	defer out.Close()
	s := server{messages: make(chan message, 8), in: out}
	question := update("item/tool/requestUserInput", object{"questions": []object{{"id": "color", "header": "Color", "question": "Which?", "options": []object{{"label": "Blue"}}}}})
	question.ID = json.RawMessage("42")
	s.messages <- question
	response := make(chan string, 1)
	go func() {
		var data json.RawMessage
		_ = json.NewDecoder(in).Decode(&data)
		response <- string(data)
	}()
	var ready atomic.Bool
	var stale bool
	job := Job{Interactive: true, Kind: "chat", Poll: func(context.Context) (*Control, error) {
		if ready.Load() && !stale {
			stale = true
			return &Control{ID: "old", Kind: "steer", Text: "No longer current"}, nil
		}
		if ready.Swap(false) {
			return &Control{ID: "ctrl-1", Kind: "answer", RequestID: "42", Answers: map[string][]string{"color": {"Blue"}}}, nil
		}
		return nil, nil
	}}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	e := Event{ThreadID: "thread", TurnID: "turn"}
	finished := false
	ack := ""
	_, err := s.stream(ctx, job, func(progress Event) error {
		if progress.Question != nil {
			if progress.Question.RequestID != "42" || progress.Question.Questions[0].ID != "color" {
				t.Fatal("wrong question")
			}
			ready.Store(true)
		} else if progress.Ack != "" {
			ack = progress.Ack
			s.messages <- completion()
		}
		return nil
	}, &e, &finished, time.Millisecond)
	if err != nil || !finished || ack != "ctrl-1" {
		t.Fatal(err, ack)
	}
	select {
	case data := <-response:
		if data != `{"id":42,"result":{"answers":{"color":{"answers":["Blue"]}}}}` {
			t.Fatal("invalid native answer", data)
		}
	case <-ctx.Done():
		t.Fatal("no reply")
	}
}
func TestInteractiveSteer(t *testing.T) {
	in, out := io.Pipe()
	defer in.Close()
	defer out.Close()
	s := server{messages: make(chan message, 8), in: out}
	calls := make(chan message, 4)
	go func() {
		decoder := json.NewDecoder(in)
		for {
			var m message
			if decoder.Decode(&m) != nil {
				return
			}
			calls <- m
			s.messages <- update("item/agentMessage/delta", object{"itemId": "a", "delta": "early"})
			s.messages <- message{ID: m.ID, Result: json.RawMessage(`{"turnId":"turn"}`)}
		}
	}()
	job := Job{Interactive: true, Kind: "chat", Poll: func(context.Context) (*Control, error) {
		return &Control{ID: "ctrl-2", Kind: "steer", Text: "Shorten it"}, nil
	}}
	e := Event{ThreadID: "thread", TurnID: "turn"}
	finished := false
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	count := 0
	_, err := s.stream(ctx, job, func(progress Event) error {
		if progress.Ack != "ctrl-2" {
			t.Fatal("missing ack")
		}
		count++
		if count == 2 {
			s.messages <- completion()
		}
		return nil
	}, &e, &finished, 5*time.Millisecond)
	if err != nil || !finished || len(calls) != 1 || e.Activity.Message != "early" {
		t.Fatal("control replay or lost notification", err)
	}
	m := <-calls
	if m.Method != "turn/steer" || !strings.Contains(string(m.Params), `"expectedTurnId":"turn"`) {
		t.Fatal("unbound steering")
	}
}
func TestInvalidQuestionsAndBounds(t *testing.T) {
	var live liveTurn
	q := PromptQuestion{ID: "id", IsSecret: true, Question: "private"}
	if live.ask(json.RawMessage("1"), []PromptQuestion{q}) {
		t.Fatal("secret request accepted")
	}
	q.IsSecret = false
	if !live.ask(json.RawMessage("1"), []PromptQuestion{q}) {
		t.Fatal("bad request")
	}
	if err := live.answerRequest(context.Background(), nil, Control{RequestID: "wrong"}); !errors.Is(err, errControl) {
		t.Fatal("stale answer")
	}
	for i := range 50 {
		var n turnUpdate
		n.Item.ID = string(rune('A' + i))
		n.Item.Type = "collabAgentToolCall"
		n.Delta = strings.Repeat("😀", 5000)
		live.record("item/started", n, true)
		live.record("item/agentMessage/delta", n, true)
	}
	if len(live.activity.Items) != 24 || len(live.activity.Message) > 12288 || !utf8.ValidString(live.activity.Message) {
		t.Fatal("snapshot bounds")
	}
}

func TestInteractiveInterruptBeforeReply(t *testing.T) {
	in, out := io.Pipe()
	defer in.Close()
	defer out.Close()
	s := server{messages: make(chan message, 4), in: out}
	go func() {
		var m message
		if json.NewDecoder(in).Decode(&m) != nil || m.Method != "turn/interrupt" {
			return
		}
		s.messages <- update("turn/completed", object{"turn": object{"id": "turn", "status": "interrupted"}})
		s.messages <- message{ID: m.ID, Result: json.RawMessage(`{}`)}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	j := Job{Interactive: true, Poll: func(context.Context) (*Control, error) { return &Control{ID: "stop", Kind: "interrupt"}, nil }}
	ack := false
	e := Event{ThreadID: "thread", TurnID: "turn"}
	finished := false
	_, err := s.stream(ctx, j, func(progress Event) error { ack = progress.Ack == "stop"; return nil }, &e, &finished, time.Millisecond)
	if err == nil || !finished || !ack || e.Activity.Status != "interrupted" {
		t.Fatalf("interrupt: %+v %v", e, err)
	}
	e.Type, e.Error = "error", err.Error()
	if !e.ConfirmedInterrupt() {
		t.Fatal("terminal receipt did not confirm interruption")
	}
	e.Error = errTimeout.Error()
	if e.ConfirmedInterrupt() {
		t.Fatal("a timed out worker is not a confirmed interruption")
	}
}

func TestInteractiveApprovalsRejected(t *testing.T) {
	for _, method := range []string{"item/tool/requestUserInput", "item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/permissions/requestApproval", "mcpServer/elicitation/request"} {
		in, out := io.Pipe()
		s := server{messages: make(chan message, 1), in: out}
		sent := make(chan message, 1)
		go func() { var m message; _ = json.NewDecoder(in).Decode(&m); sent <- m }()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		req := update(method, object{"questions": []object{{"id": "id", "question": "Private", "isSecret": true}}})
		req.ID = json.RawMessage("1")
		s.messages <- req
		finished := false
		_, err := s.stream(ctx, Job{Interactive: true, Poll: func(context.Context) (*Control, error) { return nil, nil }}, func(Event) error { t.Fatal("exposed request"); return nil }, &Event{ThreadID: "thread", TurnID: "turn"}, &finished, time.Second)
		in.Close()
		out.Close()
		cancel()
		if response := <-sent; err == nil || len(response.Error) == 0 || len(response.Result) != 0 {
			t.Fatal("unexpected approval", method)
		}
	}
}

// No login or model turn. Confirm the pinned CLI accepts the opt-in flag and
// leaves the local command tools off when live controls are enabled.
func TestInteractiveCLI(t *testing.T) {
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
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	s, err := w.startWithInput(true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err := s.initialize(ctx); err != nil {
		t.Fatal("initialize", err)
	}
	var config struct {
		Config struct{ Features map[string]any }
	}
	if err := s.call(ctx, "config/read", object{}, &config); err != nil {
		t.Fatal(err)
	}
	if config.Config.Features["default_mode_request_user_input"] != true || config.Config.Features["shell_tool"] != false || config.Config.Features["unified_exec"] != false {
		t.Fatal("interactive configuration mismatch")
	}
}

func TestRequiredHumanApproval(t *testing.T) {
	for label, decision := range map[string]string{"Approve once": "accept", "Decline": "decline"} {
		t.Run(decision, func(t *testing.T) {
			in, out := io.Pipe()
			defer in.Close()
			defer out.Close()
			s := server{workspace: "/project", humanApproval: true, messages: make(chan message, 4), in: out}
			m := update(approvalMethod, object{"kind": "humanCommand", "itemId": "i", "command": "echo hello", "cwd": "/project", "reason": "test"})
			m.ID = json.RawMessage(`"callback"`)
			s.messages <- m
			data := make(chan string, 1)
			go func() { var v json.RawMessage; _ = json.NewDecoder(in).Decode(&v); data <- string(v) }()
			replies := make(chan *Control, 2)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			j := Job{Interactive: true, Kind: "task", Poll: func(context.Context) (*Control, error) {
				select {
				case c := <-replies:
					return c, nil
				default:
					return nil, nil
				}
			}}
			finished := false
			_, err := s.stream(ctx, j, func(e Event) error {
				if q := e.Question; q != nil {
					if q.Approval == nil || q.Approval.Command != "echo hello" || q.RequestID == "callback" {
						t.Fatal("unbound approval")
					}
					for _, id := range []string{"stale", q.RequestID} {
						replies <- &Control{ID: "response", Kind: "approval", RequestID: id, Answers: map[string][]string{"command": {label}}}
					}
				} else if e.Ack == "response" {
					s.messages <- completion()
				}
				return nil
			}, &Event{ThreadID: "thread", TurnID: "turn"}, &finished, time.Millisecond)
			if err != nil || !finished {
				t.Fatal(err)
			}
			if got := <-data; got != `{"id":"callback","result":{"decision":"`+decision+`"}}` {
				t.Fatal(got)
			}
		})
	}
}
func TestApprovalBoundaries(t *testing.T) {
	for _, p := range []object{{"kind": "command", "command": "echo hello"}, {"kind": "humanCommand", "command": "TOKEN=secret curl"}, {"kind": "humanCommand", "command": "echo \u202ehello"}, {"kind": "humanCommand", "command": ""}} {
		p["cwd"] = "/project"
		p["itemId"] = "i"
		m := update(approvalMethod, p)
		m.ID = json.RawMessage("1")
		if new(liveTurn).askApproval(m) {
			t.Fatal("unsupported command exposed")
		}
	}
}

func TestArtifactCommandSurvivesLongReview(t *testing.T) {
	for _, review := range []bool{false, true} {
		tr := liveTurn{preserveCommand: review}
		add := func(id, kind, status string) {
			var n turnUpdate
			n.Item.ID, n.Item.Type, n.Item.Status = id, kind, status
			tr.record("item/completed", n, false)
		}
		add("old", "commandExecution", "completed")
		add("new", "commandExecution", "completed")
		for i := range 40 {
			add("mcp-"+string(rune('A'+i)), "mcpToolCall", "completed")
		}
		items := tr.snapshot().Items
		if len(items) != 24 || (items[0].ID == "new") != review || items[23].ID != "mcp-h" {
			t.Fatal(review, items)
		}
		add("new", "commandExecution", "failed")
		for _, item := range tr.snapshot().Items {
			if completedCommand(item) {
				t.Fatal("retained superseded command")
			}
		}
	}
}
