package core

import (
	"github.com/cogniloom/dayguild/internal/codex"
	"sort"
	"strings"
	"unicode/utf8"
)

// A guard stays in the request only. The shared comment contains no private
// assignment identifiers or run output.
type attentionComment struct {
	ID            string `json:"id"`
	Version       int64  `json:"version"`
	RecordVersion int64  `json:"recordVersion"`
}

// Check the staged comment in the same transaction. Reject a stale selection
// or an update that cannot reach the prompt before publishing anything.
func (t *Tx) checkAttentionComment(p Principal, r *Record, c *Comment, guard *attentionComment) error {
	if t.store.guild == nil || p.TokenID != "" || p.TokenScope != "" || p.guildMCP != nil || t.job != nil || t.dryRun {
		return Forbidden()
	}
	if utf8.RuneCountInString(c.Body) > 480 {
		return Bad("Use at most 480 characters for an agent update.")
	}
	j, err := t.attentionTarget(p, guard.ID, guard.Version, guard.RecordVersion)
	if err != nil {
		return err
	}
	if j.RecordID != r.ID || !t.canResumeOnComment(j, p.ID) {
		return Conflict()
	}
	evidence := t.taskEvidence(p, r)
	if evidence == nil || len(evidence.Comments) == 0 || evidence.Comments[0] != strings.TrimSpace(c.Body) ||
		HashToken(string(mustJSON(evidence))) == j.EvidenceDigest {
		return Bad("Add a new update that the agent can use.")
	}
	t.directUpdate = j.ID
	return nil
}

// Old runs have no evidence snapshot. Only a fresh comment by the original
// member on this very task can reopen a legacy work result.
func (j *GuildJob) awaitsEvidence(comment bool) bool {
	return j.AwaitEvidence || comment && j.EvidenceDigest == "" && j.Turns == 1 &&
		(j.DecisionFrom != "" || j.HandoffFrom != "") && !asksForDecision(j.Text)
}

func (t *Tx) canResumeOnComment(j *GuildJob, owner string) bool {
	if j == nil || !j.awaitsEvidence(true) || j.heldDawnAssignment(t) {
		return false
	}
	r, p := t.evidenceTarget(j, owner)
	return r != nil && t.allowed(p, "comments.read", r.BaseID, r.ID) && t.allowed(p, "comments.write", r.BaseID, r.ID)
}

func (t *Tx) evidenceTarget(j *GuildJob, owner string) (*Record, Principal) {
	if j == nil || j.Recovery != "" && j.Recovery != codex.ReceiptOther || j.Owner != owner || j.Kind != "task" || j.State != "blocked" ||
		j.Turns == 0 || t.localReviewTurns(j) >= 8 || j.WaitingForBackground || j.Question != nil ||
		j.Decision != nil || j.Hire != nil || j.Pending != nil || j.InternalRequest != "" ||
		j.TokenID != "" || j.TokenScope != "" || len(j.LiveReplies) != 0 {
		return nil, Principal{}
	}
	if j.DecisionFrom != "" {
		prior := t.priorDecision(j)
		if prior == nil || prior.Decision.Unconfirmed || prior.Decision.RecordVersion != j.SourceVersion {
			return nil, Principal{}
		}
	}
	p, err := j.actor(t)
	if err != nil {
		return nil, Principal{}
	}
	a := t.personal(owner)
	if !a.Config.Paired || !a.Config.Connected || !a.Config.Background || j.MemoryGeneration != a.MemoryGeneration {
		return nil, Principal{}
	}
	r, err := get[Record](t, "record", j.RecordID)
	if err != nil || r.Kind != "task" || len(r.Assignees) != 1 || decisionForRecord(j, r) != nil {
		return nil, Principal{}
	}
	return r, p
}

// Only a member's own edit can start additional work on their account.
// The source job stays intact. A follow-up gets a new lease and no inherited
// thread, reply, approval or model-supplied recipient mapping.
func (t *Tx) evidenceFollowup(j *GuildJob, owner string) (*GuildJob, error) {
	r, p := t.evidenceTarget(j, owner)
	if r == nil {
		return nil, nil
	}
	evidence := t.taskEvidence(p, r)
	if evidence == nil || HashToken(string(mustJSON(evidence))) == j.EvidenceDigest {
		return nil, nil
	}
	return t.queueEvidenceFollowup(j, r, false)
}
func (t *Tx) queueEvidenceFollowup(j *GuildJob, r *Record, workspaceChanged bool) (*GuildJob, error) {
	// Count the previous turns toward the same eight-turn assignment budget.
	next := assignmentJob(j.Owner, r, j.AgentID)
	next.WorkspaceChanged = workspaceChanged
	next.PriorTurns = t.localReviewTurns(j)
	next.EvidenceFrom = j.ID
	next.continueRole(j)
	if next.heldDawnAssignment(t) {
		return nil, nil
	}
	if workspaceChanged {
		next.Workspace = nil
	}
	next.DecisionFrom = j.DecisionFrom
	next.Trail, next.HandoffFrom = j.Trail, j.HandoffFrom
	next.Model, next.Effort = j.Model, j.Effort
	next.MemoryGeneration = j.MemoryGeneration
	return next, t.put(guildRun, next)
}

// React to new member evidence at commit, never to an idle poll or service
// restart. A dependency must actually close or a referenced decision receive
// an answer. Ordinary edits, worker status and notification writes do nothing.
func (t *Tx) wakeEvidenceWaits(records []string, events []Audit, directUpdate string) error {
	if t.actor.guildMCP != nil || t.actor.ID == "" || t.actor.TokenID != "" || t.actor.TokenScope != "" {
		return nil
	}
	comments := map[string]bool{}
	for _, event := range events {
		if event.Action == "comment.added" && event.ActorID == t.actor.ID {
			comments[event.EntityID] = true
		}
	}
	changed := map[string]bool{}
	for _, id := range records {
		old, err := decode[Record](t.store.docs["record"][id])
		if err != nil {
			continue
		}
		r, err := get[Record](t, "record", id)
		if err != nil || r.Archived || r.Key == "" {
			continue
		}
		if (!t.closedTask(old) && t.closedTask(r)) || (r.Kind == "decision" && old.Description != r.Description &&
			recordedDecision(r.Description) && decisionLines(old.Description) != decisionLines(r.Description)) {
			changed[id] = true
		}
	}
	if len(comments) == 0 && len(changed) == 0 {
		return nil
	}
	// Preselect only real successors, and records explicitly naming a changed
	// issue in the same project. Access is checked again for the actual prompt.
	successors := map[string]bool{}
	keys := map[string]map[string]bool{}
	if len(changed) > 0 {
		for id := range changed {
			if !t.canRecord(t.actor, id, false) {
				continue
			}
			r, _ := get[Record](t, "record", id)
			if keys[r.BaseID] == nil {
				keys[r.BaseID] = map[string]bool{}
			}
			keys[r.BaseID][strings.ToUpper(r.Key)] = true
		}
		for _, link := range all[Dependency](t, "dependency") {
			if changed[link.From] && t.canRecord(t.actor, link.From, false) {
				successors[link.To] = true
			}
		}
	}
	var ready []*GuildJob
	jobs := all[GuildJob](t, guildRun)
	// Once a private lookup owns a wait, new evidence goes through that
	// read-only path. Only an explicit, version-checked agent update can
	// start a writable follow-up. A general comment is not a retry request.
	privateWait := map[string]bool{}
	for _, scan := range jobs {
		if scan.Owner == t.actor.ID && scan.Kind == "brief" {
			for id := range scan.BlockerInputs {
				privateWait[id] = true
			}
		}
	}
	for _, j := range decisionCandidates(jobs) {
		if j.Owner != t.actor.ID || j.State != "blocked" || privateWait[j.ID] && directUpdate != j.ID {
			continue
		}
		if !j.awaitsEvidence(comments[j.RecordID]) {
			continue
		}
		if !comments[j.RecordID] && !successors[j.RecordID] {
			if len(keys) == 0 {
				continue
			}
			r, err := get[Record](t, "record", j.RecordID)
			if err != nil || len(keys[r.BaseID]) == 0 {
				continue
			}
			found := false
			for _, key := range guildIssueKey.FindAllString(r.Description, 128) {
				if keys[r.BaseID][strings.ToUpper(key)] {
					found = true
					break
				}
			}
			if !found {
				continue
			}
		}
		ready = append(ready, j)
	}
	sort.Slice(ready, func(i, k int) bool { return guildQueueLess(ready[i], ready[k]) })
	for _, j := range ready {
		if _, err := t.evidenceFollowup(j, t.actor.ID); err != nil {
			return err
		}
	}
	return nil
}
