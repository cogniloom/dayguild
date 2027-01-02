package core

import (
	"encoding/json"
	"sort"
	"strings"
	"time"
)

type guildActivityEvent struct {
	ID       string `json:"id"`
	At       string `json:"at"`
	Actor    string `json:"actor"`
	Action   string `json:"action"`
	BaseID   string `json:"baseId"`
	Project  string `json:"project"`
	RecordID string `json:"recordId"`
	Key      string `json:"key"`
	Title    string `json:"title"`
	Kind     string `json:"kind"`
}

type guildActivity struct {
	At           string               `json:"at"`
	Events       []guildActivityEvent `json:"events"`
	LastProgress string               `json:"lastProgress,omitempty"`
}

func (j *GuildJob) completedTools() int {
	if j.Activity == nil {
		return 0
	}
	seen := map[string]bool{}
	for _, item := range j.Activity.Items {
		if item.Status != "completed" || item.ID == "" {
			continue
		}
		switch item.Type {
		case "commandExecution", "fileChange", "webSearch", "mcpToolCall", "dynamicToolCall", "collabAgentToolCall", "imageGeneration":
			seen[item.ID] = true
		}
	}
	return len(seen)
}

// A bounded projection of task events, never the audit payload. Use live
// labels and permissions, including for previously visible records. Tool
// receipts belong only to the member whose worker performed the check.
func (s *Service) GuildActivity(p Principal) (guildActivity, error) {
	feed := guildActivity{Events: []guildActivityEvent{}}
	err := s.Store.Read(func(t *Tx) error {
		if err := t.validatePrincipal(p); err != nil {
			return err
		}
		if p.TokenID != "" || p.TokenScope != "" || p.guildMCP != nil || p.Role == "reviewer" || p.TenantID != "" && s.TenantID != "" && p.TenantID != s.TenantID {
			return Forbidden()
		}
		feed.At = Now()
		if t.hasFieldRestrictions(p) {
			return nil
		}
		policy := t.accessPolicy()
		t.policy = &policy
		cache := map[string]*guildActivityEvent{}
		visible := func(id string) *guildActivityEvent {
			if known, ok := cache[id]; ok {
				return known
			}
			cache[id] = nil
			r, err := get[Record](t, "record", id)
			if err != nil || r.Archived || r.Kind != "task" || !t.recordAllowed(p, r, false) || projectPaused(t, r.BaseID) {
				return nil
			}
			b, err := get[Base](t, "base", r.BaseID)
			if err != nil || b.Archived || b.Paused {
				return nil
			}
			e := &guildActivityEvent{BaseID: r.BaseID, Project: b.Name, RecordID: id, Title: decisionPreview(r.Title, 140), Key: r.Key}
			cache[id] = e
			return e
		}
		add := func(row guildActivityEvent, id, at, actor, action, kind string) {
			if at == "" || id == "" {
				return
			}
			row.ID, row.At, row.Actor, row.Action, row.Kind = id, at, actor, action, kind
			feed.Events = append(feed.Events, row)
		}
		audits, err := s.Store.Audit("", 250)
		if err != nil {
			return err
		}
		for _, event := range audits {
			base := visible(event.EntityID)
			if base == nil || !t.allowed(p, "audit.read", base.BaseID, base.RecordID) {
				continue
			}
			actor := event.Actor
			if strings.TrimSpace(actor) == "" {
				actor = "Dayguild"
			}
			switch event.Action {
			case "record.created":
				add(*base, event.ID, event.At, actor, "created the task", "update")
			case "comment.added":
				if t.allowed(p, "comments.read", base.BaseID, base.RecordID) {
					add(*base, event.ID, event.At, actor, "commented", "update")
				}
			case "automation.executed":
				if t.allowed(p, "automations.read", base.BaseID, "") {
					add(*base, event.ID, event.At, "Automation", "applied a rule", "automation")
				}
			case "record.updated":
				details, _ := event.Details.(map[string]any)
				before, _ := details["before"].(map[string]any)
				after, _ := details["after"].(map[string]any)
				if before["baseId"] != base.BaseID || after["baseId"] != base.BaseID {
					continue
				}
				switch {
				case !sameActivityField(before, after, "assignees"):
					add(*base, event.ID, event.At, actor, "changed the assignment", "assignment")
				case !sameActivityField(before, after, "status") || !sameActivityField(before, after, "progress"):
					add(*base, event.ID, event.At, actor, "updated task status or progress", "update")
				default:
					add(*base, event.ID, event.At, actor, "edited the task", "update")
				}
			}
		}
		a := t.personal(p.ID)
		for _, j := range all[GuildJob](t, guildRun) {
			if j.Kind != "task" || j.Owner != p.ID || j.TokenID != "" || j.TokenScope != "" || j.MemoryGeneration != a.MemoryGeneration || j.RecordID == "" {
				continue
			}
			base := visible(j.RecordID)
			if base == nil || !t.allowed(p, "resources.read", "", "") {
				continue
			}
			agentID := j.workerRole()
			actor := j.runLabel()
			if agentID != "" {
				agent, err := get[Resource](t, "resource", agentID)
				if err != nil || agent.Archived || !t.canEntity(p, "resource", t.raw("resource", agentID), false) {
					continue
				}
				actor = agent.Name
			}
			if actor == "" {
				continue
			}
			if j.AutonomyRole == "" && j.RepairFrom == "" && j.RecoveryFrom == "" && j.EvidenceFrom == "" && j.DecisionFrom == "" {
				add(*base, "assigned-"+j.ID, j.CreatedAt, actor, "was assigned the task", "assignment")
			}
			if pickup := j.visiblePickup(); pickup != nil {
				// Keep the latest pickup stage separate from completed work.
				switch {
				case pickup.TurnStartedAt != "":
					add(*base, "started-"+j.ID, pickup.TurnStartedAt, actor, "started a Codex turn", "update")
				case pickup.ReadyAt != "":
					add(*base, "ready-"+j.ID, pickup.ReadyAt, actor, "confirmed the worker was ready", "update")
				case pickup.ReceivedAt != "":
					add(*base, "received-"+j.ID, pickup.ReceivedAt, actor, "acknowledged the assignment", "update")
				default:
					add(*base, "claimed-"+j.ID, pickup.ClaimedAt, "Dayguild", "reserved a worker for "+actor, "update")
				}
			}
			if len(j.Verifications) > 0 && j.AutonomyRole == "qa" && j.State == "done" {
				add(*base, "verified-"+j.ID, j.CreatedAt, actor, "verified the result", "work")
			} else if j.completedTools() > 0 && j.LastWorkedAt != "" && j.Activity.Status == "completed" && j.TurnID != "" {
				add(*base, "tools-"+j.ID, j.LastWorkedAt, actor, "completed tool checks", "work")
			}
		}
		sort.Slice(feed.Events, func(i, k int) bool {
			x, y := feed.Events[i], feed.Events[k]
			l, _ := time.Parse(time.RFC3339Nano, x.At)
			r, _ := time.Parse(time.RFC3339Nano, y.At)
			if l.Equal(r) {
				return x.ID > y.ID
			}
			return l.After(r)
		})
		for _, e := range feed.Events {
			if e.Kind == "work" {
				feed.LastProgress = e.At
				break
			}
		}
		feed.Events = feed.Events[:min(24, len(feed.Events))]
		return nil
	})
	return feed, err
}

func sameActivityField(a, b map[string]any, field string) bool {
	x, _ := json.Marshal(a[field])
	y, _ := json.Marshal(b[field])
	return string(x) == string(y)
}
