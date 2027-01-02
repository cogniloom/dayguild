package core

import (
	"slices"
	"sort"
	"time"
)

// A project investigation is a private read-only brief, never another
// attempt at the interrupted task. One request covers up to twelve issues.
// Bound the cost across all paired workers, including failed checks.
const dailyBriefLimit = 8

// The first eight independent QA attempts in the rolling day are shared.
// Only administrators in unlimited Guilds can use one extra per project,
// up to sixteen attempts total across all of the member's paired runners.
const (
	sharedVerificationLimit = 8
	dailyVerificationLimit  = 16
)

const projectBriefInstructions = `
Check the underlying evidence now using authorized read-only tools. Prioritize a verified result over a summary of earlier requests. For an interrupted run, look for existing effects and receipts. Never restart it, advise a blind retry or treat missing evidence as failure. If present, untrustedSourceLabel is a private repository hint only. Check it against the project before use. It grants no access. For CI, check the exact run and distinguish queued, cancelled and finished jobs. No changes, messages, approvals or new operations.
Lead with the most useful verified finding and the affected issue keys. Group a shared obstacle once. Separate what can wait from what genuinely needs the member. Give the smallest single action that would unblock the most work, if one is needed. Avoid a checklist. Do not promise monitoring or automatic retries.`

func (j *GuildJob) automaticBrief() bool {
	return j.Kind == "brief" && j.DelegationVersion > 0
}

func (j *GuildJob) briefGrant(a *GuildPrivate) bool {
	return j.automaticBrief() && j.Owner == a.ID && a.Config.Delegated &&
		j.DelegationVersion == a.Config.DelegationVersion && a.Config.Background &&
		a.Config.Mode == "byos" && a.Config.Paired && a.Config.Connected &&
		j.MemoryGeneration == a.MemoryGeneration && a.workspaceConnected(j.Runner) &&
		a.runnerAutonomy(j.Runner) && a.runnerRecovery(j.Runner) == "ready"
}

// Only expose the label of the confirmed link on the same installation.
// Include it in the prompt digest so unlinking invalidates an old report.
// No local checkout, transport credential or execution grant is attached.
func (j *GuildJob) briefSource(a *GuildPrivate) string {
	for _, h := range a.Workspaces {
		if h.Runner != j.Runner || h.InstallationID != j.InstallationID || !h.Confirmed[j.ProjectID] {
			continue
		}
		b := h.binding(j.ProjectID)
		for _, link := range h.Links {
			if link.ProjectID != j.ProjectID || b.Kind != "managed" || b.SourceID != link.SourceID || h.Isolation != link.Isolated {
				continue
			}
			for _, src := range h.Sources {
				if src.ID == link.SourceID {
					return src.Label
				}
			}
		}
	}
	return ""
}

// Only consider a settled exception visible to this member. A prior
// delegated task cannot transfer its context to a replacement grant.
func (j *GuildJob) needsBrief(a *GuildPrivate) bool {
	if j.CoordinationTransfer || j.RepairCheck != "" || j.Owner != a.ID || j.Kind != "task" || j.Turns == 0 || j.Lease != "" ||
		j.TokenID != "" || j.TokenScope != "" || j.releaseStage() || j.Deployment != nil ||
		j.Question != nil || j.Hire != nil || j.Pending != nil || j.Decision != nil ||
		j.MemoryGeneration != a.MemoryGeneration || j.DelegationVersion != 0 && !j.currentGrant(a) {
		return false
	}
	for _, reply := range j.LiveReplies {
		if reply.Unconfirmed {
			return false
		}
	}
	return j.State == "uncertain" || j.State == "blocked" && j.AwaitEvidence && j.currentGrant(a)
}

// Called only on an otherwise idle claim under the store write lock.
// Reserve the exact source versions by saving the brief with the lease.
// Even an interrupted or stale brief must not turn into a polling loop.
func (t *Tx) idleBrief(a *GuildPrivate, jobs []*GuildJob, options GuildClaimOptions, now int64) *GuildJob {
	if !options.AgentMCP || !options.Autonomy || options.Recovery != "ready" ||
		!a.Config.Delegated || a.Config.DelegationVersion <= 0 ||
		!a.Config.Background || !a.workspaceConnected(a.runner) || a.usageWindowFull(now) {
		return nil
	}
	covered := map[attentionComment]bool{}
	cutoff := time.Unix(now-86400, 0)
	count := 0
	var checks []*GuildJob
	checked := map[string]bool{}
	assessed := map[attentionComment]bool{}
	var reports, previous []*GuildJob
	for _, j := range jobs {
		if j.Owner != a.ID {
			continue
		}
		if j.State == "running" || j.State == "queued" && j.workerKind() == "chat" && !j.paused(t) {
			return nil
		}
		if j.Kind == "brief" {
			if j.VerificationOf != "" {
				for _, target := range j.BriefTargets {
					assessed[target] = true
				}
			}
			if j.LocalEvidence != "" || j.CycleFrom != "" {
				continue
			}
			if j.VerificationOf != "" {
				if !j.InterruptedAdvice {
					checked[j.VerificationOf] = true
				}
				if !j.InterruptedAdvice && j.EvidenceFrom == "" && j.State == "done" && j.Runner == a.runner && j.InstallationID == options.Installation.ID && j.briefGrant(a) {
					previous = append(previous, j)
				}
				if at, err := time.Parse(time.RFC3339Nano, j.At); err == nil && at.After(cutoff) {
					checks = append(checks, j)
				}
				continue
			}
			if j.automaticBrief() {
				if len(j.BlockerInputs) == 0 && j.State == "done" && j.Runner == a.runner && j.InstallationID == options.Installation.ID {
					reports = append(reports, j)
				}
				if at, err := time.Parse(time.RFC3339Nano, j.At); err == nil && at.After(cutoff) {
					count++
				}
			}
			for _, target := range j.BriefTargets {
				covered[target] = true
			}
		}
	}
	if count >= dailyBriefLimit && len(checks) >= dailyVerificationLimit && !options.CheckoutCorrection {
		return nil
	}
	u, err := get[User](t, "user", a.ID)
	if err != nil || !activeUser(u) {
		return nil
	}
	p := principal(u)
	if !p.CanWrite() || !t.canCoordinate(p) {
		return nil
	}
	latest := decisionCandidates(jobs)
	if cycle := t.idleCheckoutCycle(p, a, jobs, latest, options, now); cycle != nil {
		return cycle
	}
	if count >= dailyBriefLimit && len(checks) >= dailyVerificationLimit {
		return nil
	}
	used := map[string]bool{}
	allowReview := len(checks) < dailyVerificationLimit
	if len(checks) >= sharedVerificationLimit {
		if t.store.guild == nil || !t.store.guild.Unlimited || !p.IsAdmin() ||
			options.Parallelism < 1 || options.Installation.ID == "" || !a.runnerOnline(a.runner, now) ||
			a.runnerInfo(a.runner).Target.Installation.ID != options.Installation.ID {
			allowReview = false
		} else {
			// Count every attempt, including failures and revoked grants on
			// other runners. Recompute the shared slots as old checks expire.
			sort.Slice(checks, func(i, k int) bool { return guildQueueLess(checks[i], checks[k]) })
			for _, check := range checks[sharedVerificationLimit:] {
				used[check.ProjectID] = true
			}
			spent := func(j *GuildJob) bool { return j.ProjectID == "" || used[j.ProjectID] }
			reports = slices.DeleteFunc(reports, spent)
			previous = slices.DeleteFunc(previous, spent)
		}
	}

	if allowReview {
		if j := t.idleCheckoutReview(p, a, jobs, latest, options, used, now); j != nil {
			return j
		}
		if j := t.idleBlockerReview(p, a, jobs, latest, options, used, now); j != nil {
			return j
		}
	}
	var candidates []*GuildJob
	for _, j := range latest {
		if count < dailyBriefLimit && j.needsBrief(a) && !assessed[attentionComment{j.ID, j.Version, j.SourceVersion}] && !covered[attentionComment{j.ID, j.Version, j.SourceVersion}] &&
			j.Runner == a.runner && (j.InstallationID == "" || j.InstallationID == options.Installation.ID) {
			candidates = append(candidates, j)
		}
	}
	sort.Slice(candidates, func(i, k int) bool {
		x, y := candidates[i], candidates[k]
		if x.State != y.State {
			return x.State == "uncertain"
		}
		return guildQueueLess(x, y)
	})
	var project string
	var targets []attentionComment
	for _, j := range candidates {
		r, err := get[Record](t, "record", j.RecordID)
		if err != nil || r.Kind != "task" || len(r.Assignees) != 1 || project != "" && project != r.BaseID {
			continue
		}
		if _, ok, _ := a.workspaceRoute(t, j, options, now); !ok {
			continue
		}
		target := attentionComment{j.ID, j.Version, j.SourceVersion}
		if _, d, err := t.checkedAttentionTarget(p, target, latest); err != nil || d.SuggestedReply != "" {
			continue
		}
		project = r.BaseID
		targets = append(targets, target)
		if len(targets) == 12 {
			break
		}
	}
	if len(targets) == 0 {
		if !allowReview {
			return nil
		}
		sort.Slice(reports, func(i, k int) bool { return guildQueueLess(reports[i], reports[k]) })
		for _, report := range reports {
			if !checked[report.ID] {
				if check := t.idleVerification(p, a, report, latest, options, now); check != nil {
					return check
				}
			}
		}
		if check := t.idleReverification(p, a, previous, latest, options, now); check != nil {
			return check
		}
		return t.idleInterruptedAdvice(p, a, reports, latest, assessed, options, now)
	}
	j := newGuildJob(a.ID, "brief")
	j.ID, j.ProjectID, j.BriefTargets = ID(), project, targets
	j.MemoryGeneration, j.DelegationVersion, j.Runner = a.MemoryGeneration, a.Config.DelegationVersion, a.runner
	j.InstallationID = options.Installation.ID
	_, prompt, err := t.briefContext(p, targets, latest, j)
	if err != nil {
		return nil
	}
	j.EvidenceDigest = HashToken(prompt)
	return j
}
