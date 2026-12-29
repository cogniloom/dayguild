package core

import (
	"regexp"
	"sort"
)

// A hint from the agent's report, never a permission or a path. Avoid
// classifying generic "workspace" mentions or unrelated access failures.
const sourceNoun = `\b(?:checkout|source (?:code|files|tree|repository)|repository|repo|project files|application source|git working tree)\b`
const missingVerb = `\b(?:no|missing|absent|unavailable|lacks?|without|inaccessible|cannot access|could not find|not (?:available|present|found|mounted))\b`

var sourceBlock = regexp.MustCompile(`(?i)(?:` + missingVerb + `[^.!?\n]{0,80}` + sourceNoun + `|` + sourceNoun + `[^.!?\n]{0,50}` + missingVerb + `)`)

// Agents also request the actual checkout directly, without saying it is
// missing. Match only a leading request for source, never instructions
// quoted inside a report or generic requests for workspace access.
var sourceRequest = regexp.MustCompile(`(?i)^next step:[ \t]+(?:please[ \t]+)?(?:(?:mount|link|connect|reconnect|supply|provide) [^.!?\r\n]{0,80}` + sourceNoun + `|make [^.!?\r\n]{0,80}(?:` + sourceNoun + `|\bsource\b)[^.!?\r\n]{0,48}\b(?:available|accessible)\b)`)

func (j *GuildJob) needsSource() bool {
	return j.State == "blocked" && (sourceBlock.MatchString(j.Text) || sourceRequest.MatchString(j.Text))
}

// Called on the paired computer's first acknowledgement of a member's
// explicit workspace link. Reuse normal evidence safeguards and turn budget.
// This is new input for a completed block, not transport recovery. A
// successful file inspection can set NoReplay. Uncertain attempts, stopped
// recoveries and pending input remain excluded by evidenceTarget.
func (t *Tx) wakeWorkspaceWaits(owner, projectID string) error {
	a := t.personal(owner)
	if a.Config.Mode != "byos" {
		return nil
	}
	var ready []*GuildJob
	for _, j := range decisionCandidates(all[GuildJob](t, guildRun)) {
		if j.Owner != owner || !j.AwaitEvidence || !j.needsSource() || j.projectID(t) != projectID || j.paused(t) {
			continue
		}
		ready = append(ready, j)
	}
	sort.Slice(ready, func(i, k int) bool { return guildQueueLess(ready[i], ready[k]) })
	for _, j := range ready {
		r, _ := t.evidenceTarget(j, owner)
		if r == nil || r.BaseID != projectID {
			continue
		}
		if _, err := t.queueEvidenceFollowup(j, r, true); err != nil {
			return err
		}
	}
	return nil
}
