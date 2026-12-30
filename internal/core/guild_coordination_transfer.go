package core

import (
	"regexp"
	"slices"
	"strings"
)

// Waiting for files or a scheduled check does not change who may own a
// blocker. An explicit instruction to leave the assignee alone does.
var coordinationHold = regexp.MustCompile(`(?i)\b(?:(?:do not|don['’]t|never|no|hold off(?: on)?|wait to)\s+` +
	`(?:re[- ]?assign(?:ment|ing)?|hand[ -]?off|transfer|chang(?:e|ing) (?:the )?(?:owner(?:ship)?|assignee|assignment|responsibility))|` +
	`(?:keep|leave) (?:this )?(?:assigned to dawn|with dawn|dawn (?:assigned|as (?:the )?(?:owner|assignee))))\b`)

// This only changes ownership. The original run and its receipts remain
// immutable. Use an empty service actor so guildCommit cannot dispatch a
// second, runnable assignment for the record change.
func (t *Tx) transferCoordination(p Principal, a *GuildPrivate, src *GuildJob, recipient string) error {
	if t.actor.ID != "" || !hiringOwner(p) || p.guildMCP != nil || t.validatePrincipal(p) != nil ||
		a == nil || a.ID != p.ID || !t.dawnCoordinates() || !t.canCoordinate(p) {
		return Forbidden()
	}
	if src == nil || recipient == "" || recipient == "dawn" {
		return Conflict()
	}
	jobs := all[GuildJob](t, guildRun)
	latest := decisionCandidates(jobs)
	target := attentionComment{src.ID, src.Version, src.SourceVersion}
	j, _, err := t.checkedAttentionTarget(p, target, latest)
	if err != nil || j.Owner != p.ID || j.AgentID != "dawn" || !j.delegated(a) || j.State != "blocked" ||
		j.Runner != a.runner || j.InstallationID == "" || j.InstallationID != a.runnerInfo(j.Runner).Target.Installation.ID ||
		j.Lease != "" || j.Turns < 1 || j.WaitingForBackground || j.Recovery != "" || j.CheckAfter != 0 ||
		j.InternalRequest != "" || t.isDecisionFollowup(j) || j.Deployment != nil || j.releaseStage() ||
		j.AutonomyRole != "" && j.AutonomyRole != "dawn" || j.HandoffID != "" || j.CorrectionFrom != "" ||
		j.CoordinationTransfer || len(j.Trail) >= 6 || slices.Contains(j.Trail, recipient) ||
		j.RepairFrom != "" && (j.RepairAgent != recipient || j.RepairCheck == "") {
		return Conflict()
	}
	agent, err := get[Resource](t, "resource", recipient)
	if err != nil || agent.Archived || agent.Kind != "agent" || !t.canEntity(p, "resource", mustJSON(agent), false) {
		return Conflict()
	}
	r, err := get[Record](t, "record", j.RecordID)
	if err != nil || r.Kind == "decision" || r.Version != j.SourceVersion || t.closedTask(r) ||
		len(r.Assignees) != 1 || r.Assignees[0] != "dawn" || t.pausedPrerequisite(p, r.ID) ||
		coordinationHold.MatchString(strings.Join([]string{r.Title, r.Description, j.Text}, "\n")) {
		return Conflict()
	}
	if evidence := t.taskEvidence(p, r); evidence != nil && slices.ContainsFunc(evidence.Comments, coordinationHold.MatchString) {
		return Conflict()
	}
	for _, other := range jobs {
		if !other.live() && other.Lease == "" && !other.waitingForConnection() {
			continue
		}
		if other.RecordID == r.ID || slices.ContainsFunc(other.BriefTargets, func(v attentionComment) bool { return v.ID == j.ID }) {
			return Conflict()
		}
	}
	checks := t.localReviewTurns(j) - j.PriorTurns - j.Turns

	// Scope both record validation and the shared audit to the member. No
	// private blocker, tool history or result goes into the shared record.
	actor, writer := t.actor, t.writer
	t.actor, t.writer = p, &p
	r.Assignees = []string{recipient}
	_, err = saveRecord(t, r)
	t.actor, t.writer = actor, writer
	if err != nil {
		return err
	}
	next := assignmentJob(p.ID, r, recipient)
	next.State, next.Text, next.HandoffFrom = "blocked", j.Text, j.ID
	next.Trail = append(slices.Clone(j.Trail), recipient)
	next.CoordinationTransfer, next.CoordinationChecks = true, checks
	next.PriorTurns, next.Turns = j.PriorTurns, j.Turns
	next.AwaitEvidence, next.EvidenceDigest = j.AwaitEvidence, j.EvidenceDigest
	next.RequireReason, next.RequireReview = j.RequireReason, j.RequireReview
	next.NoReplay, next.Coordinated, next.AutonomyEnabled = true, true, true
	next.Runner, next.InstallationID, next.Workspace = j.Runner, j.InstallationID, j.Workspace
	next.MemoryGeneration, next.DelegationVersion = j.MemoryGeneration, j.DelegationVersion
	next.RepairFrom, next.RepairAgent, next.RepairCheck = j.RepairFrom, j.RepairAgent, j.RepairCheck
	next.RepairEvidenceOnly = j.RepairEvidenceOnly
	return t.put(guildRun, next)
}
