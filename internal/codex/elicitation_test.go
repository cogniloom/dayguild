package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

type callbackBuffer struct{ bytes.Buffer }

func (*callbackBuffer) Close() error { return nil }

func mcpToolApproval(params object) object {
	return object{
		"serverName": "demo", "mode": "form", "message": `Allow the demo MCP server to run tool "review"?`,
		"_meta": object{
			"codex_approval_kind": "mcp_tool_call", "tool_name": "review", "tool_params": params,
			"tool_description": "untrusted hidden metadata", "tool_params_display": []object{{"value": "hidden metadata"}},
		},
		"requestedSchema": object{"type": "object", "properties": object{}},
	}
}

func mcpForm(name string, field object) object {
	return object{"serverName": "demo", "mode": "form", "_meta": nil, "environmentId": nil, "message": "Choose the preview settings.",
		"requestedSchema": object{"type": "object", "properties": object{name: field}, "required": []string{name}}}
}

func mcpCallback(params object) message {
	m := update(elicitationMethod, params)
	m.ID = json.RawMessage("0")
	return m
}

func TestAgentMCPLiveChoices(t *testing.T) {
	for _, tc := range []struct {
		kind                     string
		params                   object
		question, answer, result string
	}{
		{"chat", mcpToolApproval(object{"query": "Atlas"}), `Allow demo to run review once with {"query":"Atlas"}?`, "Approve once", `{"action":"accept","content":{}}`},
		{"task", mcpToolApproval(object{}), "Allow demo to run review once?", "Decline", `{"action":"decline"}`},
		{"chat", mcpForm("color", object{"type": "string", "enum": []string{"Blue", "Red"}}), "color?", "Blue", `{"action":"accept","content":{"color":"Blue"}}`},
		{"task", mcpForm("preview", object{"type": "boolean"}), "preview?", "No", `{"action":"accept","content":{"preview":false}}`},
	} {
		t.Run(tc.answer, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			out := new(callbackBuffer)
			s := server{agentMCP: true, in: out, messages: make(chan message, 4)}
			// A callback may race the turn/start response.
			s.messages <- mcpCallback(tc.params)
			s.messages <- message{ID: json.RawMessage("1"), Result: json.RawMessage("{}")}
			if err := s.call(ctx, "turn/start", object{}, nil); err != nil || len(s.pending) != 1 {
				t.Fatal("missing callback", err)
			}
			out.Reset()
			replies := make(chan *Control, 2)
			job := Job{Kind: tc.kind, Interactive: true, AgentMCP: true, Poll: func(context.Context) (*Control, error) {
				select {
				case reply := <-replies:
					return reply, nil
				default:
					return nil, nil
				}
			}}
			finished := false
			answer, err := s.stream(ctx, job, func(e Event) error {
				if q := e.Question; q != nil {
					body, _ := json.Marshal(q)
					if q.Approval != nil || len(q.Questions) != 1 || q.RequestID == "0" || q.RequestID == "" || strings.Contains(string(body), "hidden") || out.Len() != 0 {
						t.Fatal("unbound or automatic callback", q)
					}
					p := q.Questions[0]
					if p.ID != "mcp" || p.IsSecret || p.IsOther || p.Options[0].Label != "Decline" || !strings.HasSuffix(p.Question, tc.question) {
						t.Fatalf("incorrect prompt %+v", p)
					}
					if tc.kind == "task" && (!strings.HasPrefix(p.Question, "Tried: ") || !strings.Contains(p.Question, "\nOnly you: ") || !strings.Contains(p.Question, "\nQuestion: ")) {
						t.Fatal("missing escalation reason")
					}
					for _, id := range []string{"0", q.RequestID} {
						replies <- &Control{ID: "reply", Kind: "answer", RequestID: id, Answers: map[string][]string{"mcp": {tc.answer}}}
					}
				} else if e.Ack == "reply" {
					s.messages <- update("item/completed", object{"item": object{"type": "agentMessage", "id": "a", "text": "Done"}})
					s.messages <- completion()
				}
				return nil
			}, &Event{ThreadID: "thread", TurnID: "turn"}, &finished, time.Millisecond)
			if err != nil || !finished || answer != "Done" {
				t.Fatal("turn did not continue", err)
			}
			if got := strings.TrimSpace(out.String()); got != `{"id":0,"result":`+tc.result+`}` {
				t.Fatal(got)
			}
		})
	}
}

func TestAgentMCPDeclinesWithoutInterrupting(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out := new(callbackBuffer)
	s := server{agentMCP: true, in: out, messages: make(chan message, 8)}
	for _, p := range []object{
		{"mode": "url", "url": "https://example.test/secret"},
		{"mode": "openai/userVerification", "challenge": "secret"},
		mcpToolApproval(object{"password": "secret"}),
		mcpForm("reply", object{"type": "string"}),
	} {
		s.messages <- mcpCallback(p)
	}
	wrong := mcpToolApproval(object{})
	wrong["turnId"] = "stale"
	s.messages <- mcpCallback(wrong)
	s.messages <- message{ID: json.RawMessage("1"), Method: permissionsMethod, Params: json.RawMessage(`{"permissions":{"network":{"enabled":true}},"threadId":"thread","turnId":"turn"}`)}
	s.messages <- completion()
	finished := false
	job := Job{Kind: "chat", Interactive: true, AgentMCP: true, Poll: func(context.Context) (*Control, error) { return nil, nil }}
	_, err := s.stream(ctx, job, func(Event) error { t.Fatal("private callback exposed"); return nil }, &Event{ThreadID: "thread", TurnID: "turn"}, &finished, time.Second)
	want := strings.Repeat(`{"id":0,"result":{"action":"decline"}}`+"\n", 5) + `{"id":1,"result":{"permissions":{},"scope":"turn"}}` + "\n"
	if err != nil || !finished || out.String() != want {
		t.Fatal(err, out.String())
	}
}

func TestAgentMCPRequiresLiveTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	poll := func(context.Context) (*Control, error) { return nil, nil }
	for _, job := range []Job{
		{Kind: "chat", AgentMCP: true, Interactive: true},
		{Kind: "task", AgentMCP: true, Poll: poll},
		{Kind: "discover", AgentMCP: true, Interactive: true, Poll: poll},
	} {
		out := new(callbackBuffer)
		s := server{agentMCP: true, in: out, messages: make(chan message, 2)}
		s.messages <- mcpCallback(mcpToolApproval(object{}))
		s.messages <- completion()
		finished := false
		_, err := s.stream(ctx, job, func(Event) error { t.Fatal("non-interactive approval"); return nil }, &Event{ThreadID: "thread", TurnID: "turn"}, &finished, time.Second)
		if err != nil || !finished || strings.TrimSpace(out.String()) != `{"id":0,"result":{"action":"decline"}}` {
			t.Fatal("non-interactive request", err, out.String())
		}
	}
	out := new(callbackBuffer)
	s := server{agentMCP: true, in: out, messages: make(chan message, 2)}
	s.messages <- mcpCallback(mcpToolApproval(object{}))
	s.messages <- message{ID: json.RawMessage("1"), Result: json.RawMessage("{}")}
	if err := s.call(ctx, "config/read", object{}, nil); err != nil || len(s.pending) > 0 || !strings.Contains(out.String(), `"action":"decline"`) {
		t.Fatal("elicitation outside a live turn", err, out.String())
	}
}

func TestAgentMCPChoiceBinding(t *testing.T) {
	var live liveTurn
	m := mcpCallback(mcpToolApproval(object{}))
	if !live.askElicitation(m, false) || live.askElicitation(m, false) {
		t.Fatal("overlapping callbacks")
	}
	id := live.question.RequestID
	for _, c := range []Control{
		{Kind: "approval", RequestID: id, Answers: map[string][]string{"mcp": {"Approve once"}}},
		{Kind: "answer", RequestID: id, Answers: map[string][]string{"mcp": {"Always allow"}}},
		{Kind: "answer", RequestID: id, Answers: map[string][]string{"mcp": {"Approve once", "Decline"}}},
		{Kind: "answer", RequestID: id, Answers: map[string][]string{"mcp": {"Approve once"}}, Text: "instructions"},
	} {
		if !errors.Is(live.answerRequest(context.Background(), nil, c), errControl) {
			t.Fatal("forged response accepted")
		}
	}
	live.clearRequest()
	if !live.askElicitation(m, false) || live.question.RequestID == id {
		t.Fatal("native request id reused")
	}
}

func TestAgentMCPUntrustedForms(t *testing.T) {
	for _, p := range []object{
		mcpToolApproval(object{"query": "https://example.test"}),
		mcpToolApproval(object{"query": "demo\u202e"}),
		mcpToolApproval(object{"query": object{"nested": "value"}}),
		mcpToolApproval(object{"scope": "session"}),
		mcpToolApproval(object{"query": "sk-1234567890123456"}),
		mcpForm("otp", object{"type": "boolean"}),
		mcpForm("reply", object{"type": "boolean", "isSecret": true}),
		mcpForm("reply", object{"type": "string", "enum": []string{"Yes"}, "format": "password"}),
		mcpForm("confirm", object{"type": "boolean", "title": "Enter your password"}),
		mcpForm("url", object{"type": "string", "enum": []string{"https://example.test"}}),
		mcpForm("color", object{"type": "string", "enum": []string{"Red", "Decline"}}),
		mcpForm("color", object{"type": "string", "enum": []string{"Blue", "Blue"}}),
	} {
		if new(liveTurn).askElicitation(mcpCallback(p), false) {
			t.Fatal("unsafe form exposed", p)
		}
	}
}
