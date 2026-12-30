package core

import (
	"regexp"
	"sort"
)

// A hint from the agent's report, never a permission or a path. Avoid
// classifying generic "workspace" mentions or unrelated access failures.
const sourceNoun = `\b(?:checkout|source (?:code|files|tree|repository)|repository|repo|project files|application source|git working tree)\b`

// A source can be present while a receipt, recording or other item in
// it is missing. Require the missing predicate to refer to the source.
const missingSource = `(?:missing|absent|unavailable|inaccessible|not (?:available|present|found|mounted))\b`

var sourceBlock = regexp.MustCompile(`(?i)(?:\b(?:no|lacks?|without|cannot access|could not find|` + missingSource + `) (?:[\pL0-9_-]+ ){0,6}` + sourceNoun +
	`|` + sourceNoun + ` (?:and (?:\w+ ){1,3})?(?:(?:is|are|was|were|remains?) )?(?:still )?` + missingSource +
	`(?:$|[.!?;,:\n]| (?:here|locally|in|on|from|for|to)\b))`)
var missingInSource = regexp.MustCompile(`(?i)\b(?:in|inside|from|within|under|of|using|on) `)
var sourceNounFirst = regexp.MustCompile(`(?i)^` + sourceNoun)

// Agents also request the actual checkout directly, without saying it is
// missing. Match only a leading request for source, never instructions
// quoted inside a report or generic requests for workspace access.
var sourceRequest = regexp.MustCompile(`(?i)^next step:[ \t]+(?:please[ \t]+)?(?:(?:mount|link|connect|reconnect|supply|provide) [^.!?\r\n]{0,80}` + sourceNoun + `|make [^.!?\r\n]{0,80}(?:` + sourceNoun + `|\bsource\b)[^.!?\r\n]{0,48}\b(?:available|accessible)\b)`)

func (j *GuildJob) needsSource() bool {
	if j.State != "blocked" {
		return false
	}
	if sourceRequest.MatchString(j.Text) {
		return true
	}
	for _, mention := range sourceBlock.FindAllString(j.Text, -1) {
		if sourceNounFirst.MatchString(mention) || !missingInSource.MatchString(mention) {
			return true
		}
	}
	return false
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
