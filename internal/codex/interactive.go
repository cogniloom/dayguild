package codex

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type Control struct {
	TurnRef   string              `json:"turnRef,omitempty"`
	ID        string              `json:"id"`
	Kind      string              `json:"kind"`
	Text      string              `json:"text,omitempty"`
	RequestID string              `json:"requestId,omitempty"`
	Answers   map[string][]string `json:"answers,omitempty"`
}
type Activity struct {
	Status  string         `json:"status"`
	Message string         `json:"message,omitempty"`
	Plan    []PlanStep     `json:"plan,omitempty"`
	Diff    string         `json:"diff,omitempty"`
	Usage   *Usage         `json:"usage,omitempty"`
	Items   []ActivityItem `json:"items,omitempty"`
}
type PlanStep struct {
	Step   string `json:"step"`
	Status string `json:"status"`
}
type Usage struct {
	Input   int64 `json:"input"`
	Output  int64 `json:"output"`
	Cached  int64 `json:"cached"`
	Total   int64 `json:"total"`
	Context int64 `json:"context"`
}
type ActivityItem struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Status string `json:"status"`
	Label  string `json:"label"`
}
type Question struct {
	Approval  *HumanCommand    `json:"approval,omitempty"`
	RequestID string           `json:"requestId"`
	Questions []PromptQuestion `json:"questions"`
}
type PromptQuestion struct {
	ID       string   `json:"id"`
	Header   string   `json:"header"`
	Question string   `json:"question"`
	IsOther  bool     `json:"isOther"`
	IsSecret bool     `json:"isSecret,omitempty"`
	Options  []Choice `json:"options,omitempty"`
}
type Choice struct {
	Label       string `json:"label"`
	Description string `json:"description"`
}

// Only public item metadata, explicit plan text and final-agent output are
// projected. Raw tool payloads, commands, reasoning and task JSON stay local.
type turnUpdate struct {
	ThreadID, TurnID, ItemID, Delta, Diff string
	RequestID                             json.RawMessage
	Status                                struct{ Type string }
	Item                                  struct{ ID, Type, Text, Phase, Status, Tool, Server string }
	Turn                                  struct{ ID, Status string }
	Plan                                  []PlanStep
	Questions                             []PromptQuestion
	TokenUsage                            struct {
		Total              struct{ InputTokens, OutputTokens, CachedInputTokens, TotalTokens int64 }
		ModelContextWindow int64
	}
}

type liveTurn struct {
	preserveCommand bool
	activity        Activity
	question        *Question
	request         json.RawMessage
	elicitation     map[string]object
	messageID       string
	planID          string
	explicitPlan    bool
	answer          string
	dirty           bool
}

var itemLabels = map[string]string{
	"commandExecution": "Command", "fileChange": "File change", "mcpToolCall": "MCP tool",
	"dynamicToolCall": "Tool", "collabAgentToolCall": "Agent collaboration", "subAgentActivity": "Subagent",
	"webSearch": "Web search", "imageView": "Image inspection", "imageGeneration": "Image generation",
	"enteredReviewMode": "Review started", "exitedReviewMode": "Review finished", "contextCompaction": "Context compaction",
	"plan": "Planning", "functionCallOutput": "Tool result", "sleep": "Waiting",
}

func limited(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
func (t *liveTurn) snapshot() *Activity {
	a := t.activity
	a.Items = slices.Clone(a.Items)
	a.Plan = slices.Clone(a.Plan)
	return &a
}
func completedCommand(i ActivityItem) bool {
	return i.Type == "commandExecution" && i.ID != "" && i.Status == "completed"
}

func (t *liveTurn) record(kind string, n turnUpdate, chat bool) {
	a := &t.activity
	switch kind {
	case "thread/status/changed":
		if t.question != nil || !slices.Contains([]string{"idle", "active", "systemError", "notLoaded"}, n.Status.Type) {
			return
		}
		a.Status = n.Status.Type
	case "item/plan/delta":
		if t.explicitPlan {
			return
		}
		if t.planID != n.ItemID || len(a.Plan) == 0 {
			t.planID = n.ItemID
			a.Plan = []PlanStep{{Status: "inProgress"}}
		}
		a.Plan[0].Step = limited(a.Plan[0].Step+limited(n.Delta, 256), 256)
	case "item/mcpToolCall/progress":
		// Keep tool-provided messages private. Surface only the lifecycle.
		for i := range a.Items {
			if a.Items[i].ID == n.ItemID && a.Items[i].Type == "mcpToolCall" {
				a.Items[i].Status = "inProgress"
			}
		}
	case "turn/plan/updated":
		t.explicitPlan = true
		a.Plan = nil
		for _, p := range n.Plan[:min(len(n.Plan), 16)] {
			if slices.Contains([]string{"pending", "inProgress", "completed"}, p.Status) {
				a.Plan = append(a.Plan, PlanStep{Step: limited(p.Step, 256), Status: p.Status})
			}
		}
	case "turn/diff/updated":
		a.Diff = limited(n.Diff, 8192)
	case "thread/tokenUsage/updated":
		u := n.TokenUsage.Total
		a.Usage = &Usage{Input: u.InputTokens, Output: u.OutputTokens, Cached: u.CachedInputTokens, Total: u.TotalTokens, Context: n.TokenUsage.ModelContextWindow}
	case "item/agentMessage/delta":
		if !chat {
			return
		}
		if t.messageID != n.ItemID {
			t.messageID = n.ItemID
			a.Message = ""
		}
		a.Message = limited(a.Message+limited(n.Delta, 12288), 12288)
	case "item/started", "item/completed":
		v := n.Item
		if v.Type == "agentMessage" {
			if kind == "item/completed" && v.Phase != "commentary" {
				t.answer = v.Text
			}
			if !chat {
				return
			}
			t.messageID = v.ID
			a.Message = limited(v.Text, 12288)
			break
		}
		if v.Type == "plan" && kind == "item/completed" && !t.explicitPlan && v.Text != "" {
			a.Plan = []PlanStep{{Status: "completed", Step: limited(v.Text, 256)}}
		}
		label, ok := itemLabels[v.Type]
		if !ok || v.ID == "" || len(v.ID) > 128 {
			return
		}
		if v.Type == "mcpToolCall" || v.Type == "dynamicToolCall" || v.Type == "collabAgentToolCall" {
			if identifier.MatchString(v.Server) {
				label += " · " + limited(v.Server, 40)
			}
			if identifier.MatchString(v.Tool) {
				label += " · " + limited(v.Tool, 60)
			}
		}
		status := "inProgress"
		if kind == "item/completed" {
			status = "completed"
		}
		if slices.Contains([]string{"failed", "declined", "cancelled", "interrupted", "completed"}, v.Status) {
			status = v.Status
		}
		item := ActivityItem{ID: v.ID, Type: v.Type, Status: status, Label: label}
		idx := slices.IndexFunc(a.Items, func(old ActivityItem) bool { return old.ID == v.ID })
		if idx >= 0 {
			a.Items[idx] = item
		} else {
			if len(a.Items) >= 24 {
				// A private artifact review must show a completed local
				// command in the final snapshot. Keep the newest one even
				// if the rest of the window fills with external checks.
				drop := 0
				if t.preserveCommand && completedCommand(a.Items[0]) && !completedCommand(item) && !slices.ContainsFunc(a.Items[1:], completedCommand) {
					drop = 1
				}
				a.Items = slices.Delete(a.Items, drop, drop+1)
			}
			a.Items = append(a.Items, item)
		}
	default:
		return
	}
	t.dirty = true
}

func requestName(raw json.RawMessage) string {
	if len(raw) == 0 || len(raw) > 130 {
		return ""
	}
	var str string
	if json.Unmarshal(raw, &str) == nil && identifier.MatchString(str) {
		return str
	}
	var i int64
	if string(raw) != "null" && json.Unmarshal(raw, &i) == nil {
		return strconv.FormatInt(i, 10)
	}
	return ""
}

func (t *liveTurn) ask(id json.RawMessage, questions []PromptQuestion) bool {
	name := requestName(id)
	if name == "" || t.question != nil || len(questions) == 0 || len(questions) > 4 {
		return false
	}
	seen := map[string]bool{}
	for _, q := range questions {
		if q.IsSecret || !identifier.MatchString(q.ID) || seen[q.ID] || len(q.Header) > 128 || strings.TrimSpace(q.Question) == "" || len(q.Question) > 1024 || len(q.Options) > 8 {
			return false
		}
		for _, o := range q.Options {
			if o.Label == "" || len(o.Label) > 128 || len(o.Description) > 256 {
				return false
			}
		}
		seen[q.ID] = true
	}
	t.request = id
	t.question = &Question{RequestID: name, Questions: questions}
	t.activity.Status = "waitingForInput"
	return true
}

var errControl = errors.New("Invalid or expired Codex input")

// Keep the event text used by existing Connect binaries. A lost connection,
// timeout or generic "interrupted" progress update is not a terminal receipt.
var errTurnStopped = errors.New("Codex turn interrupted or failed. Check usage and retry explicitly")

func (e Event) ConfirmedInterrupt() bool {
	return e.Type == "error" && e.Error == errTurnStopped.Error() && e.Activity != nil && e.Activity.Status == "interrupted"
}

func (t *liveTurn) answerRequest(ctx context.Context, s *server, c Control) error {
	if t.question == nil || t.question.RequestID != c.RequestID || len(c.Answers) != len(t.question.Questions) {
		return errControl
	}
	if t.elicitation != nil {
		values := c.Answers["mcp"]
		if c.Kind != "answer" || c.Text != "" || len(values) != 1 {
			return errControl
		}
		result, ok := t.elicitation[values[0]]
		if !ok {
			return errControl
		}
		return t.respond(ctx, s, result)
	}
	if t.question.Approval != nil {
		vals := c.Answers["command"]
		if len(vals) != 1 || c.Text != "" || c.Kind != "approval" {
			return errControl
		}
		decision, ok := map[string]string{"Approve once": "accept", "Decline": "decline"}[vals[0]]
		if !ok {
			return errControl
		}
		return t.respond(ctx, s, object{"decision": decision})
	}
	if c.Kind == "approval" {
		return errControl
	}
	response := object{}
	for _, q := range t.question.Questions {
		values := c.Answers[q.ID]
		if len(values) == 0 || len(values) > 8 {
			return errControl
		}
		for _, v := range values {
			if strings.TrimSpace(v) == "" || len(v) > 2048 {
				return errControl
			}
			if !q.IsOther && len(q.Options) > 0 && !slices.ContainsFunc(q.Options, func(o Choice) bool { return o.Label == v }) {
				return errControl
			}
		}
		response[q.ID] = object{"answers": values}
	}
	return t.respond(ctx, s, object{"answers": response})
}

func (t *liveTurn) respond(ctx context.Context, s *server, result object) error {
	if err := s.send(ctx, object{"id": t.request, "result": result}); err != nil {
		return err
	}
	t.clearRequest()
	return nil
}

func (t *liveTurn) clearRequest() {
	t.question = nil
	t.request = nil
	t.elicitation = nil
	t.activity.Status = "active"
}

func (t *liveTurn) control(ctx context.Context, s *server, e *Event, c Control) error {
	if !identifier.MatchString(c.ID) {
		return errControl
	}
	switch c.Kind {
	case "answer", "approval":
		return t.answerRequest(ctx, s, c)
	case "steer":
		if t.question != nil || strings.TrimSpace(c.Text) == "" || len(c.Text) > 8192 {
			return errControl
		}
		var result struct{ TurnID string }
		err := s.call(ctx, "turn/steer", object{"threadId": e.ThreadID, "expectedTurnId": e.TurnID, "input": []object{{"type": "text", "text": c.Text}}}, &result)
		if err != nil {
			return err
		}
		if result.TurnID != e.TurnID {
			return errControl
		}
	case "interrupt":
		if err := s.call(ctx, "turn/interrupt", object{"threadId": e.ThreadID, "turnId": e.TurnID}, nil); err != nil {
			return err
		}
		t.activity.Status = "interrupting"
	default:
		return errControl
	}
	return nil
}

type pollResult struct {
	control *Control
	err     error
}

func controls(ctx context.Context, j Job, period time.Duration) <-chan pollResult {
	if !j.Interactive || j.Poll == nil {
		return nil
	}
	out := make(chan pollResult)
	go func() {
		ticker := time.NewTicker(period)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			request, cancel := context.WithTimeout(ctx, 6*time.Second)
			control, err := j.Poll(request)
			cancel()
			if control == nil && err == nil {
				continue
			}
			select {
			case <-ctx.Done():
				return
			case out <- pollResult{control, err}:
			}
			if err != nil {
				return
			}
		}
	}()
	return out
}

func (s *server) stream(ctx context.Context, j Job, send emit, e *Event, finished *bool, period time.Duration) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	updates := controls(ctx, j, period)
	ticks := time.NewTicker(time.Second)
	defer ticks.Stop()
	idle := time.NewTimer(3 * time.Minute)
	defer idle.Stop()
	t := liveTurn{activity: Activity{Status: "active"}, preserveCommand: (j.ReviewOnly || j.CheckoutCorrection) && j.Kind == "task"}
	defer func() {
		if !*finished {
			t.activity.Status = "interrupted"
		}
		e.Activity = t.snapshot()
	}()
	acked := map[string]bool{}
	publish := func(ack string) error {
		t.dirty = false
		progress := "Codex is working"
		if t.question != nil {
			progress = "Waiting for your answer"
			if t.question.Approval != nil {
				progress = "Waiting for command approval"
			}
		}
		return send(Event{Type: "progress", Text: progress, ThreadID: e.ThreadID, TurnID: e.TurnID, Activity: t.snapshot(), Question: t.question, Ack: ack})
	}
	for {
		var m message
		if len(s.pending) > 0 {
			m = s.pending[0]
			s.pending = s.pending[1:]
		} else {
			select {
			case <-ctx.Done():
				return "", errTimeout
			case <-idle.C:
				return "", errTimeout
			case <-ticks.C:
				if t.dirty {
					if err := publish(""); err != nil {
						return "", err
					}
				}
				continue
			case r := <-updates:
				if r.err != nil {
					return "", r.err
				}
				c := *r.control
				// A poll can already be in flight when a question replaces the
				// previous input form. The gateway drops that older command.
				// Never let the late response terminate the rest of the turn.
				if (c.Kind == "steer" && t.question != nil) || ((c.Kind == "answer" || c.Kind == "approval") && (t.question == nil || t.question.RequestID != c.RequestID)) {
					continue
				}
				if !acked[c.ID] {
					if len(acked) >= 128 {
						return "", errControl
					}
					if err := t.control(ctx, s, e, c); err != nil {
						return "", err
					}
					acked[c.ID] = true
					idle.Reset(3 * time.Minute)
				}
				if err := publish(c.ID); err != nil {
					return "", err
				}
				continue
			case msg, ok := <-s.messages:
				if !ok {
					return "", errServer
				}
				m = msg
			}
		}
		if ctx.Err() != nil {
			return "", errTimeout
		}
		var n turnUpdate
		valid := json.Unmarshal(m.Params, &n) == nil && n.ThreadID == e.ThreadID
		if len(m.ID) > 0 {
			live := valid && n.TurnID == e.TurnID && updates != nil
			if j.AgentMCP && (m.Method == elicitationMethod || m.Method == permissionsMethod) {
				if m.Method == permissionsMethod || !live || n.TurnID == "" || n.ThreadID == "" || (j.Kind != "task" && j.Kind != "chat") || !t.askElicitation(m, j.Kind == "task") {
					if err := s.declineRequest(ctx, m); err != nil {
						return "", err
					}
					continue
				}
			} else if !live {
				return "", s.reject(ctx, m)
			} else if m.Method == approvalMethod && s.humanApproval {
				if !t.askApproval(m) {
					return "", s.reject(ctx, m)
				}
			} else if m.Method != "item/tool/requestUserInput" || !t.ask(m.ID, n.Questions) {
				return "", s.reject(ctx, m)
			}
			if err := publish(""); err != nil {
				return "", err
			}
			idle.Reset(3 * time.Minute)
			continue
		}
		if !valid {
			continue
		}
		if m.Method == "turn/completed" && n.Turn.ID == e.TurnID {
			*finished = true
			t.activity.Status = "failed"
			if n.Turn.Status == "interrupted" {
				t.activity.Status = "interrupted"
			}
			if n.Turn.Status != "completed" {
				return "", errTurnStopped
			}
			t.activity.Status = "completed"
			return t.answer, nil
		}
		if m.Method == "serverRequest/resolved" && t.question != nil && requestName(n.RequestID) == requestName(t.request) {
			t.clearRequest()
			t.dirty = true
			continue
		}
		if m.Method != "thread/status/changed" && n.TurnID != e.TurnID {
			continue
		}
		if n.TurnID == e.TurnID {
			idle.Reset(3 * time.Minute)
		}
		// Source diffs from local execution may contain unrelated content.
		if s.workspace != "" && m.Method == "turn/diff/updated" {
			continue
		}
		t.record(m.Method, n, j.Kind == "chat")
	}
}
