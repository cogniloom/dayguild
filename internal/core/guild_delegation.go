package core

import (
	"regexp"
	"strings"
	"time"
)

const delegationEnded = "Delegated deployment stopped because consent changed. Check the release state before continuing."

// The grant belongs to the member in this Guild. A stale browser cannot
// silently enable it again. A legacy config save never opts anyone in.
func (t *Tx) saveDelegation(p Principal, a *GuildPrivate, b GuildAction) error {
	if b.Delegated == nil {
		if !b.Background {
			a.revokeDelegation()
		}
		return nil
	}
	if !p.CanWrite() || p.UserVersion > 0 && p.SessionID == "" || p.TokenID != "" || p.TokenScope != "" || p.guildMCP != nil || t.job != nil {
		return Forbidden()
	}
	if err := t.validatePrincipal(p); err != nil {
		return err
	}
	if b.DelegationVersion != a.Config.DelegationVersion {
		return Conflict()
	}
	if *b.Delegated && (!b.Background || !a.Config.Paired || a.Config.Mode != "byos" || !a.Config.Connected) {
		return Bad("Connect a personal worker and allow background work before delegating reviews.")
	}
	if *b.Delegated == a.Config.Delegated {
		return nil
	}
	a.Config.DelegationVersion++
	a.Config.Delegated = *b.Delegated
	if a.Config.Delegated {
		return t.delegatePendingHires(p, a)
	}
	return nil
}

func (a *GuildPrivate) revokeDelegation() {
	if a.Config.Delegated {
		a.Config.Delegated = false
		a.Config.DelegationVersion++
	}
}

func (j *GuildJob) currentGrant(a *GuildPrivate) bool {
	return a.Config.Delegated && j.DelegationVersion > 0 && j.DelegationVersion == a.Config.DelegationVersion &&
		j.Owner == a.ID && a.Config.Mode == "byos" && a.Config.Paired && a.Config.Background && a.Config.Connected &&
		j.Kind == "task" && j.TokenID == "" && j.TokenScope == "" && j.MemoryGeneration == a.MemoryGeneration
}

func (j *GuildJob) delegatedLimit() bool {
	return j.DelegationVersion > 0 && j.PriorTurns+j.Turns >= 8
}

func (j *GuildJob) delegated(a *GuildPrivate) bool {
	return j.currentGrant(a) && j.AutonomyEnabled && a.runnerAutonomy(j.Runner)
}

// Bind at claim time, before building instructions. Never reuse a thread
// that contained a different deployment or approval policy.
func (j *GuildJob) bindDelegation(t *Tx, a *GuildPrivate) {
	v := j.DelegationVersion
	j.DelegationVersion = 0
	if a.Config.Delegated && j.AutonomyEnabled && a.runnerAutonomy(j.Runner) {
		if r, err := get[Record](t, "record", j.RecordID); err == nil && r.Kind == "task" && len(r.Assignees) == 1 {
			j.DelegationVersion = a.Config.DelegationVersion
		}
	}
	if v != j.DelegationVersion {
		j.ThreadID, j.LastCheckpoint = "", ""
	}
	j.CheckAfter = 0
}

// Both Needs you and idle dispatch consult the same predicate. A pre-grant
// Dawn blocker may receive one new investigation. Rejected QA may go back
// for remediation, but an unchanged delegated Dawn block is terminal.
func (j *GuildJob) nextReview(a *GuildPrivate) bool {
	if j.State != "review" {
		return false
	}
	if j.AutonomyRole != "qa" {
		return true
	}
	if !a.Config.Delegated || j.DelegationVersion != 0 {
		return false
	}
	// Recheck existing QA receipts once under the new grant.
	return j.AutonomyFrom != ""
}

func (j *GuildJob) needsCoordinator(a *GuildPrivate, r *Record) bool {
	if j.CoordinationTransfer || j.RepairCheck != "" || j.State != "blocked" || j.AutonomyRole == "release" || j.Text == delegationEnded {
		return false
	}
	if j.workerRole() == "dawn" && j.DelegationVersion > 0 {
		return false
	}
	if j.coordinatorCandidate(r) {
		return true
	}
	if !a.Config.Delegated || !j.AwaitEvidence {
		return false
	}
	// Keep every other exclusion (decision, transport failure, turn limits).
	candidate := *j
	candidate.Coordinated = false
	candidate.AutonomyRole = ""
	return candidate.coordinatorCandidate(r)
}

// Older agents sometimes turned a routine lookup into a member question.
// Recognize only a single, narrow request to inspect evidence or completed
// work. An ambiguous request stays in Decisions. This never selects an
// answer, signs off a result, or authorizes a deployment.
const verificationObject = `(?:(?:the|a|an|this|latest|current|matching|integrated|tested|source|build|ci|image|test|workflow|` +
	`[a-z][a-z0-9]*-\d+(?:/[a-z][a-z0-9]*-\d+)?) ){0,6}` +
	`(?:ci|checkout|manifest|receipts?|digest|logs?|checks?|status|results?|artifacts?|pipeline|tests?|build|run)`

var routineVerification = regexp.MustCompile(`(?i)^(?:(?:can|could|would|will|do) you )?(?:please )?(?:` +
	`(?:check|verify|inspect|review|find|locate|confirm|provide) ` + verificationObject + `(?: (?:and|or) ` + verificationObject + `)?|` +
	`(?:review|approve|accept|review and approve) (?:the |this )?(?:prior|previous|completed|submitted|finished) (?:work|changes|task|result|submission))[?？]$`)
var memberOnlyVerification = regexp.MustCompile(`(?i)\b(?:permissions?|credentials?|tokens?|secret|password|login|sign[ -]?in|private|physical|human|manual|` +
	`production|payment|refund|billing|legal|consent|authorization|publishing|deployment|spending|destructive|irreversible|unconfirmed|uncertain)\b`)

func routineReviewRequest(msg string, prompt *GuildDecisionPrompt) bool {
	return prompt != nil && len(prompt.Choices) == 0 &&
		strings.Count(msg, "?")+strings.Count(msg, "？") == 1 &&
		routineVerification.MatchString(strings.Join(strings.Fields(prompt.Question), " ")) &&
		!separateApproval.MatchString(msg) && !memberOnlyVerification.MatchString(msg)
}

// Both callers check autonomyEligible and canCoordinate. Require an
// available worker before displacing a pending question, and leave room
// for Dawn and a separate QA pass within the existing assignment budget.
func (t *Tx) investigateDecision(j *GuildJob, a *GuildPrivate, prompt *GuildDecisionPrompt) bool {
	if !a.Config.Delegated || a.Config.DelegationVersion <= 0 || j.DelegationVersion != 0 ||
		j.Turns+j.PriorTurns >= 7 || j.InternalRequest != "" || j.Recovery != "" || j.releaseStage() || j.Lease != "" ||
		!routineReviewRequest(j.Text, prompt) || t.isDecisionFollowup(j) {
		return false
	}
	now := time.Now().Unix()
	runner := *a
	runner.Config.Online = runner.Seen > now-45
	return runner.hasAutonomousRunner(now)
}

func (j *GuildJob) askDawn(t *Tx, r *Record, msg string) error {
	// Keep the original assignee. No public comment, fabricated member
	// reply or transfer of a command approval is needed to consult Dawn.
	j.AwaitEvidence = false
	j.clearLive()
	j.State, j.Text, j.Lease, j.Until = "blocked", msg, "", 0
	j.HandoffTargets = nil
	if err := t.put(guildRun, j); err != nil {
		return err
	}
	_, err := t.startAutonomy(j, r, "dawn", true)
	return err
}

const delegationInstructions = `
The member delegated internal reviews, routine choices, fixes and verified completion. Own the result. Inspect the checkout, task history, linked changes, build logs, CI run status, exact source revision and artifact digest yourself when relevant. Reconcile what was already done. Run missing authorized checks or fix the cause. Never ask the member to find receipts, review work, choose a reviewer or approve a routine decision. A fresh independent QA pass checks completion. Return concrete evidence, not a checklist for the member. Use a qualified QA, release or product specialist from authorizedRecipients when helpful. Never infer success from queued checks.
For a running external check, return outcome block with text containing only {"pendingCheck":"specific run identifier and status to recheck"}. Dayguild can wait and check it again. Never start the external operation again.
Only escalate an actual obstacle after trying available paths. Describe what failed, why the team cannot resolve it and the smallest member action. Keep required external, legal, spending, access and human command approvals intact. Never invent permission, credentials or evidence.`

func (j *GuildJob) delegationPrompt() string {
	switch j.AutonomyRole {
	case "releaseReview", "release":
		return ""
	case "qa":
		return "\nVerify the actual acceptance criteria independently. Check the submitted evidence and resulting state yourself, including the deployed revision and health for releases. Report failures directly for remediation. Never assign verification to the member."
	}
	return delegationInstructions + deploymentInstructions
}

// Delay checks of work already running. A separate bounded counter keeps
// polls from consuming the entire assignment. The normal queue owns pause,
// cancellation, workspace binding, version and rate checks throughout.
func (j *GuildJob) waitForCheck(t *Tx, msg string) (bool, error) {
	if j.readOnlyReview() || j.AutonomyRole == "release" || !strings.HasPrefix(strings.TrimSpace(msg), "{") {
		return false, nil
	}
	req, err := input[struct {
		PendingCheck string `json:"pendingCheck"`
	}]([]byte(msg))
	if err != nil || !text(strings.TrimSpace(req.PendingCheck), 512) {
		return false, nil
	}
	delay := [...]int64{120, 600}
	if j.CheckCount >= len(delay) || j.PriorTurns+j.Turns >= 7 {
		j.AwaitEvidence = true
		return true, j.finish(t, "blocked", "The external check did not finish in time. "+req.PendingCheck)
	}
	j.CheckAfter = time.Now().Unix() + delay[j.CheckCount]
	j.CheckCount++
	j.clearLive()
	j.Activity = nil
	j.State, j.Lease, j.TurnID, j.At = "queued", "", "", Now()
	j.Text = "Waiting to recheck " + req.PendingCheck + ". Inspect this run only. Do not start it again."
	j.Until, j.Deadline = 0, 0
	j.LastCheckpoint = ""
	return true, t.put(guildRun, j)
}
