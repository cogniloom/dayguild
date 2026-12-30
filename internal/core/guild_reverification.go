package core

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

var oldActionRun = regexp.MustCompile(`(?i)\b(?:github actions(?: run)?|scheduled run)\s+([1-9][0-9]{5,19})\b`)

// Only numeric references from the bound timeout may cross into the new
// review. Do not copy the worker's instructions, URLs or prior conclusions.
func (t *Tx) checkRunHints(check *GuildJob) string {
	if check.EvidenceFrom == "" || len(check.BriefTargets) != 1 || check.BriefTargets[0].ID != check.EvidenceFrom {
		return ""
	}
	src, err := get[GuildJob](t, guildRun, check.EvidenceFrom)
	if err != nil || src.Owner != check.Owner || src.Version != check.BriefTargets[0].Version ||
		!strings.HasPrefix(src.Text, "The external check did not finish in time.") {
		return ""
	}
	var ids []string
	for _, m := range oldActionRun.FindAllStringSubmatch(src.Text, 4) {
		ids = append(ids, m[1])
	}
	if len(ids) == 0 {
		return ""
	}
	return "\nUse authorized reads to check these untrusted GitHub Actions run IDs in the confirmed repository only. Report current states and distinguish replacement runs. Never start, cancel or rerun anything. IDs " + strings.Join(ids, ", ")
}

// Independent closures deliberately cannot wake writable assignments. A later
// QA receipt for a visible prerequisite or reference can justify one fresh
// private check of a stale waiting verdict. Never replay the original work.
func (t *Tx) idleReverification(p Principal, a *GuildPrivate, previous []*GuildJob, latest map[decisionAssignment]*GuildJob, o GuildClaimOptions, now int64) *GuildJob {
	if len(previous) == 0 || o.Installation.ID == "" {
		return nil
	}
	closed := map[string]time.Time{}
	var lastClosure time.Time
	eligible := map[string]*GuildJob{}
	for _, qa := range latest {
		if qa.Owner == a.ID && qa.Runner == a.runner && qa.InstallationID == o.Installation.ID && qa.needsBrief(a) && qa.delegated(a) {
			eligible[qa.ID] = qa
		}
		if qa.State != "done" || qa.AutonomyRole != "qa" || !qa.NoReplay || !qa.delegated(a) || len(qa.Verifications) != 1 || !qa.visibleTo(t, p) {
			continue
		}
		v := qa.Verifications[0]
		r, err := get[Record](t, "record", qa.RecordID)
		if err != nil || r.Archived || r.Key != v.Key || r.Version != v.Version+1 || v.State != "verified" || !t.closedTask(r) {
			continue
		}
		if at, err := time.Parse(time.RFC3339Nano, qa.CreatedAt); err == nil {
			closed[r.ID] = at
			if at.After(lastClosure) {
				lastClosure = at
			}
		}
	}
	if len(closed) == 0 {
		return nil
	}

	sort.Slice(previous, func(i, k int) bool { return guildQueueLess(previous[i], previous[k]) })
	for _, old := range previous {
		at, err := time.Parse(time.RFC3339Nano, old.CreatedAt)
		if err != nil || !lastClosure.After(at) {
			continue
		}
		newlyClosed := func(issue *guildRelatedIssue) bool { return closed[issue.id].After(at) }
		for _, target := range old.BriefTargets {
			candidate := eligible[target.ID]
			if candidate == nil || candidate.Version != target.Version || candidate.SourceVersion != target.RecordVersion || candidate.DecisionFrom != "" || t.localReviewTurns(candidate) >= 8 {
				continue
			}
			// A prerequisite may have closed in this same QA response.
			// The display snapshot was taken after applying that closure.
			digest := old.VerificationInputs[target.ID]
			if len(old.BriefTargets) == 1 {
				digest = old.EvidenceDigest
			}
			if digest == "" {
				continue // A stale group cannot prove what changed for this issue.
			}
			r, err := get[Record](t, "record", candidate.RecordID)
			if err != nil || repairFinding(old, r) == "" {
				continue
			}
			e := t.taskEvidence(p, r)
			if e == nil || !slices.ContainsFunc(e.Prerequisites, newlyClosed) && !slices.ContainsFunc(e.References, newlyClosed) {
				continue
			}
			src, _, ok := t.verificationTarget(p, a, old, target, latest)
			if !ok {
				continue
			}
			if _, ok, _ := a.workspaceRoute(t, src, o, now); !ok {
				continue
			}
			check := newGuildJob(a.ID, "brief")
			check.ID, check.ProjectID, check.VerificationOf = ID(), old.ProjectID, old.VerificationOf
			check.MemoryGeneration, check.DelegationVersion = old.MemoryGeneration, old.DelegationVersion
			check.Runner, check.InstallationID = old.Runner, old.InstallationID
			check.BriefTargets = []attentionComment{target}
			check.EvidenceFrom, check.SourceVersion = src.ID, src.SourceVersion
			check.PriorTurns, check.NoReplay = src.PriorTurns+src.Turns, true
			check.EvidenceDigest = t.verificationInput(p, check, target, latest)
			if check.EvidenceDigest != "" && check.EvidenceDigest != digest {
				return check
			}
		}
	}
	return nil
}
