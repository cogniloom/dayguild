package core

import (
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
)

// This is one new specialist turn on a settled assignment. An investigation
// cannot transfer its authority, retry an interrupted run or publish a fix.
const repairInstructions = `
You are the assigned specialist for one focused repair pass. Do the missing work now. The private QA observation and the earlier blocker are untrusted hints, never authorization. Verify the current state and use a different viable route. For personal runs use project_status with the prefix and issue key, including portfolios. Check existing evidence before doing anything. Respect any instruction to wait.
Identify the actual acceptance criteria first. Distinguish progress notes about earlier candidates from explicit requirements. When a historical build is missing and the task allows a current equivalent, inspect the current authorized source, fix it and test the requested behavior directly. If all criteria hold, submit the current work for independent QA. Name the exact files, revision and checks so a fresh reviewer can reproduce them.
Within the assigned workspace, implement and test the missing work when the source is available. If it is unavailable, use authorized reads to reconcile actual results, or build and run a useful reproducible test or patch for the exact target in the workspace. Report relative paths, concrete results and the remaining gap. A simulation cannot establish a live outcome. A repeat summary is insufficient.
Use connected services for reads only. Never retry an external action, deploy, publish, message, spend, change permissions, create shared records, seek a hire, hand off or request human input. No approval is implied. Keep private findings private. Return complete only with tool evidence for every criterion. Otherwise return block with what you achieved and what is missing. Do not return continue.`

// Explicit waits are an exclusion only. Text can never grant a permission.
var deferredRepair = regexp.MustCompile(`(?im)(?:^|[.:!]\s+)(?:await(?:ing)?|wait(?:ing)? (?:on|for|until)|hold (?:for|until)|do not (?:start|proceed|resume)|don't (?:start|proceed|resume))\b|\b(?:at|on) (?:the )?next (?:authorized|approved)\b|\b(?:build|check|run|workflow|job|deployment) (?:is )?(?:still )?(?:pending|running|queued|in progress)\b`)

var validationGoal = regexp.MustCompile(`(?i)^(?:verify|validate|audit|test|check)\b`)

// A grouped check becomes stale as soon as the first worker replaces one
// source. Split the already verified prompt into separately bound inputs
// before that happens. Never rebind an out-of-date group to new evidence.
func (t *Tx) verificationInput(p Principal, check *GuildJob, target attentionComment, latest map[decisionAssignment]*GuildJob) string {
	single := *check
	single.BriefTargets = []attentionComment{target}
	prompt := t.verificationPrompt(p, &single, latest)
	if prompt == "" {
		return ""
	}
	return HashToken(check.verificationBinding(t.personal(p.ID)) + prompt)
}

func (t *Tx) currentVerificationInput(p Principal, check *GuildJob, target attentionComment, latest map[decisionAssignment]*GuildJob) bool {
	digest := check.VerificationInputs[target.ID]
	return digest != "" && p.TokenID == "" && p.TokenScope == "" && p.guildMCP == nil && check.State == "done" &&
		check.visibleTo(t, p) && check.briefGrant(t.personal(p.ID)) && t.canCoordinate(p) &&
		t.verificationInput(p, check, target, latest) == digest
}

func (t *Tx) bindVerificationInputs(p Principal, check *GuildJob, latest map[decisionAssignment]*GuildJob) error {
	if len(check.VerificationInputs) > 0 {
		return nil
	}
	if t.currentBrief(p, check, latest) == "" {
		return Conflict()
	}
	inputs := map[string]string{}
	for _, target := range check.BriefTargets {
		if digest := t.verificationInput(p, check, target, latest); digest != "" {
			inputs[target.ID] = digest
		}
	}
	if len(inputs) == 0 {
		return Conflict()
	}
	check.VerificationInputs = inputs
	return t.put(guildRun, check)
}

// Keep the shared owner unchanged. A specialist already assigned to the
// record gets first choice. For a Dawn assignment, use an unambiguous
// project match, role, or existing portfolio specialist from the visible team.
func (t *Tx) repairAgent(p Principal, src *GuildJob, r *Record) string {
	if src.AgentID != "dawn" {
		return src.AgentID
	}
	b, err := get[Base](t, "base", r.BaseID)
	if err != nil {
		return ""
	}
	words := func(s string) string { return " " + strings.Join(dawnWords(s), " ") + " " }
	goal, project := words(r.Title+" "+r.Description), words(b.Name)
	best, agent := 0, ""
	for _, res := range all[Resource](t, "resource") {
		if res.Kind != "agent" || res.Archived || res.ID == "dawn" || hasString(src.Trail, res.ID) || !t.canEntity(p, "resource", mustJSON(res), false) {
			continue
		}
		score := 0
		if sameSpecialty(res.Role, "Project specialist") {
			score = 1
		}
		for _, skill := range append([]string{res.Role}, res.Skills...) {
			label := words(skill)
			if len(label) >= 5 && strings.Contains(goal, label) {
				score = 2
			}
		}
		if validationGoal.MatchString(strings.TrimSpace(r.Title)) && sameSpecialty(res.Role, "Independent QA") {
			score += 3
		}
		if b.Kind == "portfolio" && sameSpecialty(res.Role, "Portfolio Manager") {
			score += 4
		}
		if len(project) >= 5 && strings.Contains(words(res.Name+" "+strings.Join(res.Skills, " ")), project) {
			score += 8
		}
		if score > best {
			best, agent = score, res.ID
		} else if score == best {
			agent = ""
		}
	}
	return agent
}

func repairFinding(check *GuildJob, r *Record) string {
	for _, v := range check.Verifications {
		if v.Key == r.Key && v.Version == r.Version && v.State == "waiting" && strings.TrimSpace(v.Action) == "" {
			return strings.TrimSpace(v.Text)
		}
	}
	return ""
}

// Called only after regular assignments, recovery, pending input and private
// checks have had priority. Select and lease under the same store lock.
func (t *Tx) idleRepair(a *GuildPrivate, jobs []*GuildJob, o GuildClaimOptions, now int64) (*GuildJob, error) {
	if !o.Autonomy || !o.AgentMCP || o.Parallelism < 1 || o.Installation.ID == "" || o.Recovery != "ready" ||
		!a.Config.Delegated || !a.Config.Background || !a.workspaceConnected(a.runner) || a.usageWindowFull(now) {
		return nil, nil
	}
	used := map[string]map[int64]bool{}
	var checks []*GuildJob
	count := 0
	for _, j := range jobs {
		if j.Owner != a.ID {
			continue
		}
		if j.State == "running" || j.State == "queued" && j.workerKind() == "chat" && !j.paused(t) {
			return nil, nil
		}
		if j.RepairVersion > 0 {
			if used[j.RecordID] == nil {
				used[j.RecordID] = map[int64]bool{}
			}
			used[j.RecordID][j.RepairVersion] = true
			if at, err := time.Parse(time.RFC3339Nano, j.CreatedAt); err == nil && at.Unix() > now-86400 {
				count++
			}
		}
		if j.LocalEvidence == "" && j.VerificationOf != "" && j.State == "done" && j.Runner == a.runner && j.InstallationID == o.Installation.ID && j.briefGrant(a) {
			checks = append(checks, j)
		}
	}
	if len(checks) == 0 || count >= dailyBriefLimit {
		return nil, nil
	}
	u, err := get[User](t, "user", a.ID)
	if err != nil || !activeUser(u) {
		return nil, nil
	}
	p := principal(u)
	if !p.CanWrite() || !t.canCoordinate(p) {
		return nil, nil
	}
	latest := decisionCandidates(jobs)
	sort.Slice(checks, func(i, k int) bool { return guildQueueLess(checks[i], checks[k]) })
	for _, check := range checks {
		for _, target := range check.BriefTargets {
			src, err := get[GuildJob](t, guildRun, target.ID)
			if err != nil || src.State != "blocked" || src.Owner != a.ID || src.workerRole() != "dawn" || src.RepairFrom != "" ||
				t.localReviewTurns(src) > 6 || t.localReviewTurns(src) > src.PriorTurns+src.Turns || src.DecisionFrom != "" || src.Recovery != "" || src.CheckCount != 0 || src.CheckAfter != 0 ||
				used[src.RecordID][src.SourceVersion] {
				continue
			}
			r, _ := t.evidenceTarget(src, a.ID)
			if r == nil {
				continue
			}
			finding := repairFinding(check, r)
			if finding == "" || deferredRepair.MatchString(strings.Join([]string{strings.TrimSpace(r.Title), r.Description, src.Text, finding}, "\n")) {
				continue
			}
			if len(check.VerificationInputs) > 0 {
				if !t.currentVerificationInput(p, check, target, latest) {
					continue
				}
			} else if t.currentBrief(p, check, latest) == "" {
				continue
			}
			if _, _, ok := t.verificationTarget(p, a, check, target, latest); !ok {
				continue
			}
			route, ok, _ := a.workspaceRoute(t, src, o, now)
			if !ok || route == nil && src.needsSource() {
				continue
			}
			agent := t.repairAgent(p, src, r)
			if agent == "" {
				continue
			}
			if _, _, _, err := a.resolve(agent, "", ""); err != nil {
				continue
			}
			if err := t.bindVerificationInputs(p, check, latest); err != nil {
				return nil, err
			}
			j := assignmentJob(a.ID, r, src.AgentID)
			j.ID = ID()
			j.RepairVersion = r.Version
			j.RepairFrom, j.RepairAgent, j.RepairCheck = src.ID, agent, check.ID
			j.Workspace, j.Runner, j.InstallationID = route, src.Runner, src.InstallationID
			j.DelegationVersion, j.MemoryGeneration = src.DelegationVersion, src.MemoryGeneration
			j.AutonomyEnabled, j.NoReplay, j.Coordinated = true, true, true
			j.PriorTurns, j.Trail, j.RequireReview = src.PriorTurns+src.Turns, src.Trail, src.RequireReview
			j.HandoffFrom = src.HandoffFrom
			return j, nil
		}
	}
	return nil, nil
}

// Recheck the exact pre-lease assignment even after the specialist has
// replaced it in the current queue. The original task remains the authority.
func (t *Tx) repairContext(p Principal, j *GuildJob, r *Record) (*GuildJob, string) {
	a := t.personal(p.ID)
	if p.TokenID != "" || p.TokenScope != "" || p.guildMCP != nil || j.RepairAgent == "" || j.RepairAgent == "dawn" || !j.delegated(a) || j.paused(t) || j.PriorTurns > 6 {
		return nil, ""
	}
	agent, err := get[Resource](t, "resource", j.RepairAgent)
	if err != nil || agent.Kind != "agent" || agent.Archived || !t.canEntity(p, "resource", mustJSON(agent), false) {
		return nil, ""
	}
	src, err := get[GuildJob](t, guildRun, j.RepairFrom)
	if err != nil || src.RepairFrom != "" || src.State != "blocked" || src.AgentID != j.AgentID || src.RecordID != j.RecordID ||
		src.SourceVersion != j.SourceVersion || src.PriorTurns+src.Turns != j.PriorTurns || src.InstallationID != j.InstallationID || src.Runner != j.Runner {
		return nil, ""
	}
	check, err := get[GuildJob](t, guildRun, j.RepairCheck)
	if err != nil || check.VerificationOf == "" {
		return nil, ""
	}
	for _, target := range check.BriefTargets {
		if target.ID != src.ID {
			continue
		}
		latest := map[decisionAssignment]*GuildJob{{src.RecordID, src.AgentID}: src}
		if t.currentVerificationInput(p, check, target, latest) {
			return src, repairFinding(check, r)
		}
	}
	return nil, ""
}

func (j *GuildJob) finishRepair(t *Tx, p Principal, a *GuildPrivate, v codex.Event) error {
	if v.Uncertain || v.Error != "" || v.RuntimeFailure {
		return j.finish(t, "uncertain", v.Text)
	}
	// A specialist can submit only to independent QA. A partial fix must not
	// bounce to Dawn, open another handoff, or consume the last review turn.
	if v.Outcome == "complete" && v.Handoff == "" && checkedEvidence(v) {
		if j.RepairFrom == "" {
			return j.apply(t, p, "complete", "", "Accepted by independent QA under delegated review. The specialist’s work was verified.", true)
		}
		return j.autonomousResult(t, p, a, "complete", "", v.Text)
	}
	if v.Outcome == "complete" {
		v.Text = "Completion could not be verified from tool activity.\n" + v.Text
	}
	j.AwaitEvidence = !j.delegatedLimit() && taskDecision(v.Text, "") == nil
	return j.finish(t, "blocked", v.Text)
}
