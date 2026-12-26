package core

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
)

var threadPattern = regexp.MustCompile("^[A-Za-z0-9_-]{1,128}$")

type guildConversation struct {
	ID, RunnerID, Name, Goal, Updated string
	Archived                          bool
}

func (a *GuildPrivate) conversation(id string) *guildConversation {
	for k := range a.Conversations {
		if a.Conversations[k].ID == id {
			return &a.Conversations[k]
		}
	}
	return nil
}
func (a *GuildPrivate) rememberThread(j *GuildJob, name string) {
	if a.Config.Mode != "byos" || !threadPattern.MatchString(j.ThreadID) || j.MemoryGeneration != a.MemoryGeneration {
		return
	}
	a.ChatThread = j.ThreadID
	for i := range a.Conversations {
		t := &a.Conversations[i]
		if t.RunnerID == j.ThreadID {
			t.Updated = Now()
			j.ConversationID = t.ID
			return
		}
	}
	if name == "" {
		name = strings.Join(strings.Fields(j.Input), " ")
	}
	chars := []rune(name)
	if len(chars) > 60 {
		name = string(chars[:60]) + "…"
	}
	if name == "" {
		name = "Dawn conversation"
	}
	j.ConversationID = ID()
	a.Conversations = append(a.Conversations, guildConversation{ID: j.ConversationID, RunnerID: j.ThreadID, Updated: Now(), Name: name})
}
func (a *GuildPrivate) publicThreads() []map[string]any {
	result := []map[string]any{}
	for _, v := range a.Conversations {
		result = append(result, map[string]any{"id": v.ID, "name": v.Name, "active": a.ChatThread == v.RunnerID, "archived": v.Archived, "goal": v.Goal, "updated": v.Updated})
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
		if !a.Config.Connected || a.Config.Mode != "byos" {
			return Bad("Connect a personal runner to manage its conversations.")
		}
		for _, j := range all[GuildJob](t, guildRun) {
			if j.Owner == p.ID && j.live() && (j.Kind == "chat" || j.Kind == "thread") {
				return Bad("Wait for the current conversation to finish.")
			}
		}
		t.silent = true
		if b.Action == "new" {
			a.ChatThread = ""
			return t.put(guildPrivate, a)
		}
		entry := a.conversation(b.ID)
		if entry == nil {
			return Missing()
		}
		if entry.Archived != (b.Action == "unarchive") {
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
		a.ChatThread = c.RunnerID
	case "fork":
		for _, existing := range a.Conversations {
			if existing.RunnerID == j.ThreadID {
				return Conflict()
			}
		}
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

func (j *GuildJob) clearLive() {
	j.Pending = nil
	j.Question = nil
	j.Interactive = false
	j.LastAck = ""
	j.TurnRef = ""
}
func (j *GuildJob) updateLive(t *Tx, v codex.Event) error {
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
		j.Activity = v.Activity
	}
	if v.Ack != "" && j.LastAck != v.Ack {
		if j.Pending == nil || j.Pending.ID != v.Ack {
			return Conflict()
		}
		j.Pending = nil
		j.LastAck = v.Ack
	}
	if v.Question != nil {
		q := v.Question
		if len(q.RequestID) == 0 || len(q.RequestID) > 160 || len(q.Questions) < 1 || len(q.Questions) > 4 || len(mustJSON(q)) > 32768 {
			return Bad("Invalid question.")
		}
		for _, item := range q.Questions {
			if item.IsSecret || !threadPattern.MatchString(item.ID) || len(item.Options) > 32 {
				return Bad("Unsupported question.")
			}
		}
		if j.Question == nil || j.Question.RequestID != q.RequestID {
			body := "Open Dayguild to answer."
			if j.Pending != nil {
				body = "A new question arrived before your input was applied. Open Dayguild to review it."
			}
			j.Pending = nil
			if err := j.notice(t, "Codex has a question", body, q.RequestID); err != nil {
				return err
			}
		}
	}
	if j.Question != nil && v.Question == nil && j.Pending != nil && j.Pending.Kind == "answer" {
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
		switch c.Kind {
		case "steer":
			if j.Question != nil || !text(c.Text, 8192) || c.RequestID != "" || len(c.Answers) > 0 {
				return Bad("Enter an instruction for the current turn.")
			}
		case "answer":
			if j.Question == nil || j.Question.RequestID != c.RequestID || c.Text != "" || len(c.Answers) != len(j.Question.Questions) || len(mustJSON(c.Answers)) > 32768 {
				return Conflict()
			}
			for _, q := range j.Question.Questions {
				values := c.Answers[q.ID]
				if len(values) < 1 || len(values) > 8 {
					return Bad("Answer each question.")
				}
				for _, v := range values {
					if !text(v, 2048) || !q.IsOther && len(q.Options) > 0 && !slices.ContainsFunc(q.Options, func(o codex.Choice) bool { return o.Label == v }) {
						return Bad("Choose a valid answer.")
					}
				}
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
		if _, err := t.worker(id, token); err != nil {
			return err
		}
		j, err := get[GuildJob](t, guildRun, job)
		now := time.Now().Unix()
		if err != nil || j.Owner != id || j.State != "running" || j.Lease == "" || j.Lease != lease || j.Until <= now || j.Deadline <= now {
			return Conflict()
		}
		if _, err := j.actor(t); err != nil {
			return err
		}
		c = j.Pending
		return nil
	})
	return c, err
}
