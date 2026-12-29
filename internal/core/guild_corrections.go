package core

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// Immutable member feedback, stored newest first on the member's private row.
// ID and Version identify the completed receipt, not a mutable row version
// that changes on every worker heartbeat.
type guildLesson struct {
	ID, RecordID, ProjectID, Text string
	Version                       int64
}

type visibleLesson struct {
	ID          string `json:"id"`
	Version     int64  `json:"version"`
	Key         string `json:"key"`
	ProjectID   string `json:"projectId"`
	ProjectName string `json:"projectName"`
	Text        string `json:"text"`
}

const maxGuildLessons = 64
const maxPromptLessons = 6

func correctionSession(p Principal) bool {
	return p.CanWrite() && p.UserVersion > 0 && p.SessionID != "" && p.TokenID == "" && p.TokenScope == "" && p.guildMCP == nil
}

// Closing the assignment changes the record exactly once. An intervening edit,
// even one that leaves the record Done, invalidates the old correction form.
func (t *Tx) correctionTarget(p Principal, j *GuildJob, latest map[decisionAssignment]*GuildJob) (*Record, string) {
	current := latest[decisionAssignment{j.RecordID, j.AgentID}]
	if j.Kind != "task" || j.State != "done" || !correctionSession(p) || j.Owner != p.ID ||
		j.TokenID != "" || j.TokenScope != "" || j.Turns == 0 ||
		current == nil || current.ID != j.ID || !j.visibleTo(t, p) || !t.canRecord(p, j.RecordID, true) {
		return nil, ""
	}
	r, err := get[Record](t, "record", j.RecordID)
	if err != nil || r.Archived || r.Kind != "task" || r.Version != j.SourceVersion+1 ||
		len(r.Assignees) != 1 || r.Assignees[0] != j.AgentID {
		return nil, ""
	}
	agent, err := get[Resource](t, "resource", j.AgentID)
	if err != nil || agent.Archived || agent.Kind != "agent" || !t.canEntity(p, "resource", mustJSON(agent), false) {
		return nil, ""
	}
	b, err := get[Base](t, "base", r.BaseID)
	if err != nil || b.Archived || b.Paused || !slices.ContainsFunc(b.Statuses, func(s Status) bool { return s.ID == r.Status && s.Category == "done" }) {
		return nil, ""
	}
	allowed, restricted := b.Transitions[r.Status]
	for _, category := range []string{"active", "todo"} {
		for _, status := range b.Statuses {
			if status.Category == category && (!restricted || slices.Contains(allowed, status.ID)) {
				return r, status.ID
			}
		}
	}
	return nil, ""
}

// Called inside the Guild action write. The ordinary commit hook queues a new
// assignment on reopening. Never replay a past lease, answer or approval.
func (t *Tx) correctWork(p Principal, a *GuildPrivate, b GuildAction) error {
	if !correctionSession(p) || a.ID != p.ID || t.store.guild == nil {
		return Forbidden()
	}
	if b.Action == "forget" {
		for i, l := range a.Lessons {
			if l.ID == b.ID && l.Version == b.Version {
				a.Lessons = slices.Delete(a.Lessons, i, i+1)
				t.silent = true
				return t.put(guildPrivate, a)
			}
		}
		return Conflict()
	}
	feedback := strings.TrimSpace(b.Text)
	if b.Action != "correct" || !text(feedback, 4000) || utf8.RuneCountInString(feedback) > 1000 {
		return Bad("Describe the correction in 1–1,000 characters.")
	}
	if !a.Config.Background || !a.Config.Connected || !a.Config.Paired {
		return Bad("Connect Codex and enable background work to start a correction.")
	}
	source, err := get[GuildJob](t, guildRun, b.ID)
	if err != nil || source.Owner != p.ID {
		return Missing()
	}
	r, status := t.correctionTarget(p, source, decisionCandidates(all[GuildJob](t, guildRun)))
	if r == nil || b.Version != source.Version || b.RecordVersion != r.Version {
		return Conflict()
	}
	if err := t.writeAs(p, func(tx *Tx) error {
		r.Status, r.Progress = status, 0
		if _, err := saveRecord(tx, r); err != nil {
			return err
		}
		// Respect project rules, but never let a status automation silently
		// close the correction or dispatch it to a different assignee.
		if tx.closedTask(r) || len(r.Assignees) != 1 || r.Assignees[0] != source.AgentID {
			return Conflict()
		}
		return nil
	}); err != nil {
		return err
	}
	lesson := guildLesson{ID: source.ID, Version: source.Version, RecordID: r.ID, ProjectID: r.BaseID, Text: feedback}
	a.Lessons = append([]guildLesson{lesson}, a.Lessons[:min(len(a.Lessons), maxGuildLessons-1)]...)
	return t.put(guildPrivate, a)
}

// Recheck the source record as the member before projecting feedback. Lessons
// never cross Guild, member, project or scoped API boundaries.
func (t *Tx) visibleLessons(p Principal, a *GuildPrivate, projectID string) []visibleLesson {
	out := []visibleLesson{}
	if a.ID != p.ID || p.TokenID != "" || p.TokenScope != "" || p.guildMCP != nil ||
		(projectID == "" && !correctionSession(p)) || len(a.Lessons) == 0 || t.hasFieldRestrictions(p) {
		return out
	}
	for _, l := range a.Lessons {
		if projectID != "" && l.ProjectID != projectID || !t.canRecord(p, l.RecordID, false) {
			continue
		}
		r, err := get[Record](t, "record", l.RecordID)
		if err != nil || r.BaseID != l.ProjectID || r.Archived {
			continue
		}
		b, err := get[Base](t, "base", l.ProjectID)
		if err != nil || b.Archived || b.Paused {
			continue
		}
		out = append(out, visibleLesson{l.ID, l.Version, r.Key, l.ProjectID, b.Name, l.Text})
	}
	return out
}

// Keep the most recent reports for the issue first. The model receives no
// receipt IDs, author identifiers, old approvals or private decision answers.
func (t *Tx) projectLessons(p Principal, a *GuildPrivate, r *Record) []map[string]string {
	visible := t.visibleLessons(p, a, r.BaseID)
	var out []map[string]string
	for _, sameIssue := range []bool{true, false} {
		for _, l := range visible {
			if (l.Key == r.Key) == sameIssue {
				entry := map[string]string{"issue": l.Key, "feedback": l.Text}
				// Full task evidence deliberately excludes completion receipts.
				// Include a bounded excerpt for this exact reopening only.
				if sameIssue && len(out) == 0 {
					prior, err := get[GuildJob](t, guildRun, l.ID)
					if err == nil && prior.Version == l.Version && prior.State == "done" && prior.RecordID == r.ID &&
						prior.SourceVersion+2 == r.Version && prior.MemoryGeneration == a.MemoryGeneration && prior.visibleTo(t, p) {
						entry["previousResult"] = decisionPreview(prior.Text, 2048)
					}
				}
				out = append(out, entry)
				if len(out) == maxPromptLessons {
					return out
				}
			}
		}
	}
	return out
}

// Do not replay a completed task when its correction was forgotten, evicted
// or superseded before the worker got a turn.
func (t *Tx) correctionAvailable(p Principal, a *GuildPrivate, j *GuildJob) bool {
	prev, err := get[GuildJob](t, guildRun, j.CorrectionFrom)
	if err != nil || prev.Owner != p.ID || prev.State != "done" || prev.RecordID != j.RecordID ||
		prev.SourceVersion+2 != j.SourceVersion || j.TokenID != "" || j.TokenScope != "" {
		return false
	}
	for _, lesson := range t.visibleLessons(p, a, j.projectID(t)) {
		if lesson.ID == prev.ID && lesson.Version == prev.Version {
			return true
		}
	}
	return false
}
