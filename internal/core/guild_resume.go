package core

import (
	"github.com/cogniloom/dayguild/internal/codex"
	"sort"
	"strings"
)

// Only a member's own edit can start additional work on their account.
// The source job stays intact. A follow-up gets a new lease and no inherited
// thread, reply, approval or model-supplied recipient mapping.
func (t *Tx) evidenceFollowup(j *GuildJob, owner string) (*GuildJob, error) {
	if j == nil || j.Recovery != "" && j.Recovery != codex.ReceiptOther || j.Owner != owner || j.Kind != "task" || j.State != "blocked" ||
		j.Turns == 0 || j.PriorTurns+j.Turns >= 8 || j.WaitingForBackground || j.Question != nil ||
		j.Decision != nil || j.Hire != nil || j.Pending != nil || j.InternalRequest != "" ||
		j.TokenID != "" || j.TokenScope != "" || len(j.LiveReplies) != 0 {
		return nil, nil
	}
	if j.DecisionFrom != "" {
		prior := t.priorDecision(j)
		if prior == nil || prior.Decision.Unconfirmed || prior.Decision.RecordVersion != j.SourceVersion {
			return nil, nil
		}
	}
	p, err := j.actor(t)
	if err != nil {
		return nil, nil
	}
	a := t.personal(owner)
	if !a.Config.Paired || !a.Config.Connected || !a.Config.Background || j.MemoryGeneration != a.MemoryGeneration {
		return nil, nil
	}
	r, err := get[Record](t, "record", j.RecordID)
	if err != nil || r.Kind != "task" || len(r.Assignees) != 1 || decisionForRecord(j, r) != nil {
		return nil, nil
	}
	evidence := t.taskEvidence(p, r)
	if evidence == nil || HashToken(string(mustJSON(evidence))) == j.EvidenceDigest {
		return nil, nil
	}
	// Count the previous turns toward the same eight-turn assignment budget.
	next := assignmentJob(owner, r, j.AgentID)
	next.PriorTurns = j.PriorTurns + j.Turns
	next.EvidenceFrom = j.ID
	next.continueRole(j)
	next.DecisionFrom = j.DecisionFrom
	next.Trail, next.HandoffFrom = j.Trail, j.HandoffFrom
	next.Model, next.Effort = j.Model, j.Effort
	next.MemoryGeneration = a.MemoryGeneration
	return next, t.put(guildRun, next)
}

// React to new member evidence at commit, never to an idle poll or service
// restart. A dependency must actually close or a referenced decision receive
// an answer. Ordinary edits, worker status and notification writes do nothing.
func (t *Tx) wakeEvidenceWaits(records []string, events []Audit) error {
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
		if (!t.closedTask(old) && t.closedTask(r)) || (r.Kind == "decision" && old.Description != r.Description && strings.HasPrefix(r.Description, "Decision recorded\n")) {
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
	for _, j := range decisionCandidates(jobs) {
		if j.Owner != t.actor.ID || j.State != "blocked" {
			continue
		}
		// Old runs have no evidence snapshot. Only a fresh comment by the
		// original member on this very task can reopen a legacy work result.
		if !j.AwaitEvidence && !(comments[j.RecordID] && j.EvidenceDigest == "" && j.Turns == 1 &&
			(j.DecisionFrom != "" || j.HandoffFrom != "") && !asksForDecision(j.Text)) {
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
