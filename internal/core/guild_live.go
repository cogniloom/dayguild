package core

import (
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
)

var threadPattern = regexp.MustCompile("^[A-Za-z0-9_-]{1,128}$")

type guildConversation struct {
	Runner                                         int `json:",omitempty"`
	ID, RunnerID, Name, Goal, Updated, AccessStamp string
	Archived                                       bool
}

func (a *GuildPrivate) resetConversations() {
	a.Conversations = nil
	a.ChatThread, a.LocalChat = "", ""
}

func (a *GuildPrivate) conversation(id string) *guildConversation {
	for k := range a.Conversations {
		if a.Conversations[k].ID == id {
			return &a.Conversations[k]
		}
	}
	return nil
}

func conversationName(text string) string {
	name := strings.Join(strings.Fields(text), " ")
	chars := []rune(name)
	if len(chars) > 60 {
		return string(chars[:60]) + "…"
	}
	if name == "" {
		return "Dawn conversation"
	}
	return name
}

func (a *GuildPrivate) rememberThread(j *GuildJob, name string) {
	if j.MemoryGeneration != a.MemoryGeneration {
		return
	}
	if j.Kind == "chat" && j.ConversationID != "" {
		c := a.conversation(j.ConversationID)
		if c == nil || c.ID != a.activeConversationID() {
			// Profile or pairing reset during the run. Never restore an old thread.
			return
		}
		c.Updated = Now()
		if a.Config.Mode == "byos" {
			// A changed project scope requires a fresh runner. Do not mark
			// the old thread safe if no usable replacement was returned.
			if !threadPattern.MatchString(j.ThreadID) {
				return
			}
			if c.RunnerID != j.ThreadID {
				for _, other := range a.Conversations {
					if other.RunnerID == j.ThreadID {
						return
					}
				}
				c.Runner = j.Runner
				c.RunnerID = j.ThreadID
				a.ChatThread, a.LocalChat = c.RunnerID, ""
			}
		}
		c.AccessStamp = j.EvidenceDigest
		return
	}
	// A fork or a pre-upgrade job can return a newly registered runner thread.
	if a.Config.Mode != "byos" || !threadPattern.MatchString(j.ThreadID) {
		return
	}
	a.ChatThread, a.LocalChat = j.ThreadID, ""
	for i := range a.Conversations {
		t := &a.Conversations[i]
		if t.RunnerID == j.ThreadID {
			t.Updated = Now()
			j.ConversationID = t.ID
			return
		}
	}
	if name == "" {
		name = j.Input
	}
	j.ConversationID = ID()
	a.Conversations = append(a.Conversations, guildConversation{Runner: j.Runner, ID: j.ConversationID, RunnerID: j.ThreadID, Updated: Now(), Name: conversationName(name), AccessStamp: j.EvidenceDigest})
}
func (a *GuildPrivate) publicThreads() []map[string]any {
	result := []map[string]any{}
	selected := a.activeConversationID()
	for _, v := range a.Conversations {
		result = append(result, map[string]any{"id": v.ID, "name": v.Name, "active": selected == v.ID, "local": v.RunnerID == "", "archived": v.Archived, "goal": v.Goal, "updated": v.Updated})
	}
	sort.Slice(result, func(i, j int) bool { return result[i]["updated"].(string) > result[j]["updated"].(string) })
	return result
}
func (s *Service) GuildThread(p Principal, b GuildAction) error {
	return s.Store.Write(p, func(t *Tx) error {
		if err := t.validatePrincipal(p); err != nil {
			return err
		}
		a := t.personal(p.ID)
		if !a.Config.Connected {
			return Bad("Connect a runner to manage its conversations.")
		}
		for _, j := range all[GuildJob](t, guildRun) {
			if j.Owner == p.ID && j.live() && (j.Kind == "chat" || j.Kind == "thread") {
				return Bad("Wait for the current conversation to finish.")
			}
		}
		t.silent = true
		if b.Action == "new" {
			a.ChatThread, a.LocalChat = "", ""
			return t.put(guildPrivate, a)
		}
		entry := a.conversation(b.ID)
		if entry == nil {
			return Missing()
		}
		if entry.Archived != (b.Action == "unarchive") {
			return Conflict()
		}
		if entry.RunnerID == "" {
			if b.Action != "resume" {
				return Bad("This chat can only be resumed.")
			}
			a.ChatThread, a.LocalChat = "", entry.ID
			entry.Updated = Now()
			return t.put(guildPrivate, a)
		}
		if a.Config.Mode != "byos" {
			return Conflict()
		}
		b.Text = strings.TrimSpace(b.Text)
		switch b.Action {
		case "archive", "unarchive", "resume", "fork", "compact", "clearGoal":
			b.Text = ""
		case "rename":
			if !text(b.Text, 96) {
				return Bad("Enter a conversation name up to 96 bytes.")
			}
		case "goal":
			if !text(b.Text, 2000) {
				return Bad("Enter a goal up to 2000 bytes.")
			}
		default:
			return Bad("Unknown conversation action.")
		}
		j := newGuildJob(p.ID, "thread")
		j.TokenID, j.TokenScope = p.TokenID, p.TokenScope
		j.ConversationID = entry.ID
		j.MemoryGeneration = a.MemoryGeneration
		j.Operation = &codex.Operation{Action: b.Action, Text: b.Text}
		j.Input = b.Action + " · " + entry.Name
		return t.put(guildRun, j)
	})
}
func (j *GuildJob) threadResult(t *Tx, a *GuildPrivate) error {
	c := a.conversation(j.ConversationID)
	if j.Kind != "thread" || j.Operation == nil || c == nil || j.MemoryGeneration != a.MemoryGeneration || !threadPattern.MatchString(j.ThreadID) {
		return Conflict()
	}
	if j.Operation.Action != "fork" && j.ThreadID != c.RunnerID {
		return Conflict()
	}
	c.Updated = Now()
	switch j.Operation.Action {
	case "resume":
		a.ChatThread, a.LocalChat = c.RunnerID, ""
	case "fork":
		for _, existing := range a.Conversations {
			if existing.RunnerID == j.ThreadID {
				return Conflict()
			}
		}
		j.EvidenceDigest = c.AccessStamp
		a.rememberThread(j, "Branch · "+c.Name)
	case "rename":
		c.Name = j.Operation.Text
	case "archive":
		c.Archived = true
		if a.ChatThread == c.RunnerID {
			a.ChatThread = ""
		}
	case "unarchive":
		c.Archived = false
	case "compact":
	case "goal":
		c.Goal = j.Operation.Text
	case "clearGoal":
		c.Goal = ""
	default:
		return Conflict()
	}
	if err := t.put(guildPrivate, a); err != nil {
		return err
	}
	return j.finish(t, "done", "Conversation updated.")
}

func (j *GuildJob) saveUnconfirmedAnswer() {
	if j.Pending != nil && (j.Pending.Kind == "answer" || j.Pending.Kind == "approval" || j.Pending.Kind == "decision") {
		if prompt, answer := j.liveResponse(); prompt != nil && answer != "" {
			j.recordLiveReply(prompt, answer, j.ID)
			j.LiveReplies[len(j.LiveReplies)-1].Unconfirmed = true
		}
	}
}

func (j *GuildJob) clearLive() {
	j.ChatMCP, j.AgentMCP, j.ChatMCPHash = false, false, ""
	if j.Pending != nil && (j.Pending.Kind == "answer" || j.Pending.Kind == "approval") {
		j.saveUnconfirmedAnswer()
	}
	// If a worker disappears before confirming the interruption, retain the
	// member's reply with the unsuccessful run. Never start a second turn.
	if j.State != "answered" && j.Pending != nil && j.Pending.Kind == "decision" {
		prompt, answer := j.liveResponse()
		j.recordLiveReply(prompt, answer, j.ID)
	}
	j.Pending = nil
	j.Question = nil
	j.Interactive = false
	j.LastAck = ""
	j.TurnRef = ""
}

// Keep a multi-question reply together, in the order the member saw it.
func (j *GuildJob) liveResponse() (*GuildDecisionPrompt, string) {
	if j.Question == nil || j.Pending == nil || j.Question.RequestID != j.Pending.RequestID {
		return nil, ""
	}
	prompt := &GuildDecisionPrompt{Choices: []string{}}
	var questions, answers, context []string
	for i, q := range j.Question.Questions {
		prefix := ""
		if len(j.Question.Questions) > 1 {
			prefix = strconv.Itoa(i+1) + ". "
		} else {
			for _, o := range q.Options {
				prompt.Choices = append(prompt.Choices, o.Label)
			}
		}
		questions = append(questions, prefix+q.Question)
		if j.Kind == "task" && q.Header != "" {
			context = append(context, prefix+q.Header)
		}
		answers = append(answers, prefix+strings.Join(j.Pending.Answers[q.ID], ", "))
	}
	prompt.Question = strings.Join(questions, "\n")
	prompt.Context = strings.Join(context, "\n")
	return prompt, strings.Join(answers, "\n")
}

// Fixed choices are validated independently by Connect. Never send an
// invented label or silently select one on behalf of the member. Resume with
// their actual response only after the worker confirms the old turn ended.
func (j *GuildJob) finishLiveDecision(t *Tx, v codex.Event) error {
	prompt, answer := j.liveResponse()
	a := t.personal(j.Owner)
	if !v.ConfirmedInterrupt() || j.LastAck != j.Pending.ID || prompt == nil || a.MemoryGeneration != j.MemoryGeneration {
		return j.finish(t, "uncertain", "Your reply was saved. Check the original run before retrying.")
	}
	if j.Kind == "task" {
		_, err := t.answerDecision(j, prompt, answer)
		return err
	}
	a.rememberThread(j, "")
	if err := t.put(guildPrivate, a); err != nil {
		return err
	}
	next := newGuildJob(j.Owner, "chat")
	next.DecisionFrom = j.ID
	next.TokenID, next.TokenScope = j.TokenID, j.TokenScope
	next.Input, next.Model, next.Effort = j.Input, j.Model, j.Effort
	next.MemoryGeneration, next.ConversationID = j.MemoryGeneration, j.ConversationID
	next.Text = prompt.Question + "\nMember reply\n" + answer
	if err := t.put(guildRun, next); err != nil {
		return err
	}
	j.recordLiveReply(prompt, answer, next.ID)
	j.Pending = nil
	return j.finish(t, "answered", next.Text)
}

func (j *GuildJob) updateLive(t *Tx, v codex.Event) error {
	if j.reconsidering() {
		return j.updateReconsideration(t, v)
	}
	decision := j.Pending != nil && j.Pending.Kind == "decision"
	if decision && (v.Type == "error" || v.Type == "result") {
		return j.finishLiveDecision(t, v)
	}
	if v.Activity == nil && v.Question == nil && v.Ack == "" {
		return nil
	}
	if j.Kind != "chat" && j.Kind != "task" {
		return Conflict()
	}
	if v.Activity != nil {
		if len(v.Activity.Items) > 24 || len(v.Activity.Plan) > 16 || len(v.Activity.Message) > 12288 || len(v.Activity.Diff) > 8192 || len(mustJSON(v.Activity)) > 96<<10 {
			return Bad("Oversized turn update.")
		}
		// Only a changed work product counts. Status, token usage and repeated
		// snapshots also arrive on periodic worker updates.
		if j.Kind == "task" && v.Type == "progress" && v.Activity.Diff != "" && (j.Activity == nil || v.Activity.Diff != j.Activity.Diff) {
			if err := t.idleProgress(j, v.Activity.Diff); err != nil {
				return err
			}
		}
		j.Activity = v.Activity
	}
	// A repeated acknowledgement without a new prompt must not clear a
	// subsequent question or its pending answer.
	if v.Ack != "" && j.LastAck == v.Ack && v.Question == nil {
		return nil
	}
	if v.Ack != "" && j.LastAck != v.Ack {
		if j.Pending == nil || j.Pending.ID != v.Ack {
			return Conflict()
		}
		if j.Pending.Kind == "answer" || j.Pending.Kind == "approval" {
			prompt, answer := j.liveResponse()
			if prompt == nil || answer == "" {
				return Conflict()
			}
			j.recordLiveReply(prompt, answer, j.ID)
			reply := &j.LiveReplies[len(j.LiveReplies)-1]
			reply.LiveTurn, reply.LiveRequest = j.TurnRef, j.Pending.RequestID
			j.Question = nil
		}
		if !decision {
			j.Pending = nil
		}
		j.LastAck = v.Ack
	}
	// Connect may report the prompt as resolved during interruption. Keep
	// the original request binding until the terminal event arrives.
	if decision && j.LastAck == j.Pending.ID {
		return nil
	}
	if v.Question != nil {
		q := v.Question
		if len(q.RequestID) == 0 || len(q.RequestID) > 160 || len(q.Questions) < 1 || len(q.Questions) > 4 || len(mustJSON(q)) > 32768 {
			return Bad("Invalid question.")
		}
		// Old waiting snapshots can arrive with or after an acknowledgement.
		// Only suppress the exact request on this turn. Never reuse its answer.
		for _, reply := range j.LiveReplies {
			if reply.LiveTurn == j.TurnRef && reply.LiveRequest == q.RequestID {
				return nil
			}
		}
		seen := map[string]bool{}
		for _, item := range q.Questions {
			if item.IsSecret || seen[item.ID] || !threadPattern.MatchString(item.ID) || len(item.Options) > 32 {
				return Bad("Unsupported question.")
			}
			seen[item.ID] = true
		}
		if j.Question != nil && j.Question.RequestID == q.RequestID && (j.Question.Approval != nil || q.Approval != nil) && (j.Question.Approval == nil || q.Approval == nil || *j.Question.Approval != *q.Approval) {
			return Conflict()
		}
		if q.Approval != nil {
			if !j.CanApprove || j.Kind != "task" || !v.Interactive || v.Type != "progress" || j.TurnID == "" || !q.Approval.Valid() {
				return Conflict()
			}
			q.Questions = []codex.PromptQuestion{q.Approval.Prompt()}
		} else if j.Kind == "task" && j.RequireReason {
			v.Question = memberQuestions(q)
			if j.delegateQuestion(t) {
				// Stop the waiting turn before consulting Dawn. Never choose an
				// option, answer a native command or invent a member reply.
				v.Question = nil
			}
			if v.Question == nil {
				if v.Type != "progress" || !v.Interactive || j.TurnID == "" || j.Pending != nil {
					return Conflict()
				}
				j.Pending = &codex.Control{ID: ID(), Kind: "reconsider", RequestID: q.RequestID, Text: string(mustJSON(q.Questions))}
				j.Activity, j.Question, j.Interactive = nil, nil, false
				j.Text = "Checking available alternatives."
				return nil
			}
		}
		if j.Question == nil || j.Question.RequestID != q.RequestID {
			body := "Open Decisions to reply."
			if j.Pending != nil {
				body = "A new question arrived before your input was applied. Open Decisions to review it."
				j.saveUnconfirmedAnswer()
			}
			j.Pending = nil
			if q.Approval != nil {
				if err := j.notice(t, "Codex has a question", "Open Decisions to approve or decline a command.", q.RequestID); err != nil {
					return err
				}
			} else if !t.isDecisionFollowup(j) {
				if err := j.notice(t, "Codex has a question", body, q.RequestID); err != nil {
					return err
				}
			}
		}
	}
	if j.Question != nil && v.Question == nil && j.Pending != nil && (j.Pending.Kind == "answer" || j.Pending.Kind == "approval" || decision) {
		j.saveUnconfirmedAnswer()
		j.Pending = nil
	}
	j.Question = v.Question
	return nil
}

func (s *Service) GuildLive(p Principal, c codex.Control) error {
	return s.Store.Write(p, func(t *Tx) error {
		if err := t.validatePrincipal(p); err != nil {
			return err
		}
		j, err := get[GuildJob](t, guildRun, c.ID)
		if err != nil || j.Owner != p.ID {
			return Missing()
		}
		if _, err = j.actor(t); err != nil {
			return err
		}
		if c.TurnRef == "" || c.TurnRef != j.TurnRef || j.Deadline <= time.Now().Unix() || !j.Interactive || j.State != "running" || j.Until <= time.Now().Unix() || j.Pending != nil || j.TurnID == "" {
			return Conflict()
		}
		if j.Question != nil && j.Question.Approval != nil && c.Kind != "approval" {
			return Conflict()
		}
		switch c.Kind {
		case "approval":
			if !j.CanApprove || j.Question == nil || j.Question.Approval == nil || j.Question.RequestID != c.RequestID || c.Text != "" || len(c.Answers) != 1 {
				return Conflict()
			}
			vals := c.Answers["command"]
			if len(vals) != 1 || (vals[0] != "Approve once" && vals[0] != "Decline") {
				return Bad("Choose Approve once or Decline.")
			}
		case "steer":
			if j.Question != nil || !text(c.Text, 8192) || c.RequestID != "" || len(c.Answers) > 0 {
				return Bad("Enter an instruction for the current turn.")
			}
		case "answer", "decision":
			if j.Question == nil || j.Question.RequestID != c.RequestID || c.Text != "" || len(c.Answers) != len(j.Question.Questions) || len(mustJSON(c.Answers)) > 32768 {
				return Conflict()
			}
			fixed := false
			for _, q := range j.Question.Questions {
				values := c.Answers[q.ID]
				if len(values) < 1 || len(values) > 8 || c.Kind == "decision" && len(values) != 1 {
					return Bad("Answer each question.")
				}
				for _, v := range values {
					if !text(v, 2048) {
						return Bad("Choose a valid answer.")
					}
					if !q.IsOther && len(q.Options) > 0 && !slices.ContainsFunc(q.Options, func(o codex.Choice) bool { return o.Label == v }) {
						if c.Kind != "decision" {
							return Bad("Choose a valid answer.")
						}
						fixed = true
					}
				}
			}
			if !fixed {
				c.Kind = "answer"
			} else if j.delegatedLimit() || j.AutonomyRole == "release" {
				// Changing a closed set of choices requires interrupting the
				// current run. Never stop it for a reply we cannot deliver.
				return Bad("Choose one of the available options to continue this turn.")
			} else if t.personal(j.Owner).MemoryGeneration != j.MemoryGeneration {
				return Conflict()
			}
		default:
			return Bad("Unsupported turn action.")
		}
		t.silent = true
		c.ID = ID()
		j.Pending = &c
		return t.put(guildRun, j)
	})
}

func (s *Service) GuildPoll(id, token, job, lease string) (*codex.Control, error) {
	var c *codex.Control
	err := s.Store.Read(func(t *Tx) error {
		a, err := t.worker(id, token)
		if err != nil {
			return err
		}
		j, err := get[GuildJob](t, guildRun, job)
		now := time.Now().Unix()
		if err != nil || j.Owner != id || j.Runner != a.runner || j.State != "running" || j.Lease == "" || j.Lease != lease || j.Until <= now || j.Deadline <= now {
			return Conflict()
		}
		if _, err := j.actor(t); err != nil {
			return err
		}
		c = j.Pending
		if c != nil && (c.Kind == "decision" || j.reconsidering()) {
			if j.LastAck == c.ID {
				c = nil
			} else {
				// There is no native answer until the full reply can be used.
				c = &codex.Control{ID: c.ID, Kind: "interrupt", TurnRef: j.TurnRef}
			}
		}
		return nil
	})
	return c, err
}
