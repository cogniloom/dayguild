package core

import (
	"strings"
	"time"
)

// The inbox is a projection of current private work. Never publish raw
// GuildJobs (worker credentials, private replies and recovery receipts).
type guildAttentionDetail struct {
	guildRecommendation
	Blocker              *guildBlocker      `json:"blocker,omitempty"`
	AssignmentTurns      int                `json:"assignmentTurns,omitempty"`
	AdditionalChecks     int                `json:"additionalChecks,omitempty"`
	ReviewTurnsRemaining *int               `json:"reviewTurnsRemaining,omitempty"`
	ArtifactRecheck      bool               `json:"artifactRecheck,omitempty"`
	SpecialistWaiting    bool               `json:"specialistWaiting,omitempty"`
	ReviewStale          bool               `json:"reviewStale,omitempty"`
	Verification         *guildVerification `json:"verification,omitempty"`
	Brief                *guildBrief        `json:"brief,omitempty"`
	WorkspaceWait        string             `json:"workspaceWait,omitempty"`
	ResumeReason         string             `json:"resumeReason,omitempty"`
	CheckoutCycle        string             `json:"checkoutCycle,omitempty"`
	NeedsSource          bool               `json:"needsSource,omitempty"`
	Version              int64              `json:"version"`
	RecordVersion        int64              `json:"recordVersion"`
	Key                  string             `json:"key"`
	Title                string             `json:"title"`
	AgentName            string             `json:"agentName"`
	AwaitEvidence        bool               `json:"awaitEvidence"`
}

// Describe the stopped attempt, never its private request, job references,
// original prompt or authorization. A status cannot authorize a follow-up.
func (j *GuildJob) resumeReason(p Principal, a *GuildPrivate) string {
	if !a.Config.Delegated || j.Owner != p.ID || p.TokenID != "" || p.TokenScope != "" || p.guildMCP != nil {
		return ""
	}
	if j.State == "uncertain" {
		switch {
		case j.DelegationVersion == 0:
			return "legacy"
		case j.InternalRequest != "":
			return "internal"
		default:
			return "interrupted"
		}
	}
	if j.State == "blocked" {
		switch {
		case j.UploadFrom != "" && j.uploadReviewReady(a):
			return "upload"
		case j.UploadFrom != "":
			return "uploadStopped"
		case j.CoordinationTransfer:
			return "transfer"
		case j.RepairCheck != "":
			return "specialist"
		}
	}
	return ""
}

func (a *GuildPrivate) linkedSignIn(h workspaceCatalog, now int64) bool {
	slot := h.Runner
	return a.Config.Mode == "byos" && a.Config.Paired && slot >= 0 && slot < max(1, len(a.Runners)) &&
		h.InstallationID != "" && a.runnerInfo(slot).Target.Installation.ID == h.InstallationID &&
		a.runnerOnline(slot, now) && !a.workspaceConnected(slot)
}

// In a multi-runner account the last worker to poll may have autonomy off
// while another connected worker is about to pick up the same assignment.
func (a *GuildPrivate) hasAutonomousRunner(now int64) bool {
	for slot := range max(1, len(a.Runners)) {
		if a.workspaceConnected(slot) && a.runnerAutonomy(slot) && a.runnerRecovery(slot) != "unavailable" && a.runnerOnline(slot, now) {
			return true
		}
	}
	return false
}

// Both callers select only the latest visible job per record and assignee
// across all owners, before any history truncation.
func (t *Tx) attentionDetail(p Principal, a *GuildPrivate, j *GuildJob, recovery string, now int64) *guildAttentionDetail {
	var wait string
	reason := j.resumeReason(p, a)
	switch j.State {
	case "queued":
		if j.heldDawnAssignment(t) {
			// A new connection cannot resume a coordinator-only assignment.
			break
		}
		if j.AutonomyRole != "" && !a.hasAutonomousRunner(now) {
			wait = "Start Dayguild Connect with autonomous execution enabled so the team can continue."
		}
		if j.Workspace != nil {
			wait = "The original checkout is no longer linked. Check the last run before moving this task to another checkout."
		}
		for _, h := range a.Workspaces {
			for _, link := range h.Links {
				if link.ProjectID != j.projectID(t) {
					continue
				}
				if j.Workspace != nil {
					route := workspaceAffinity{h.InstallationID, link.ProjectID, link.SourceID, h.Runner, link.Isolated}
					if *j.Workspace != route {
						continue
					}
					wait = ""
				}
				switch {
				case p.TokenID == "" && p.TokenScope == "" && p.guildMCP == nil && a.linkedSignIn(h, now):
					wait = "The computer linked to this project is online. Sign in to Codex on that computer to allow pickup."
					reason = "signin"
				case !a.workspaceConnected(h.Runner) || now-h.Seen > workspaceFresh:
					wait = "Start Dayguild Connect on the computer linked to this project."
				case h.Isolation != link.Isolated:
					wait = "Restore the checkout mode used for this project in Dayguild Connect."
				case j.AutonomyRole != "" && (!a.hasAutonomousRunner(now) || !a.runnerAutonomy(h.Runner) || a.runnerRecovery(h.Runner) == "unavailable"):
					wait = "Enable autonomous execution in Dayguild Connect on the computer linked to this project."
				case !h.has(link.SourceID):
					wait = "The linked folder is unavailable. Reconnect it or choose another folder."
				}
			}
		}
		if wait == "" {
			return nil
		}
	case "review", "blocked", "failed", "uncertain":
	default:
		return nil
	}
	switch recovery {
	case "waiting", "checking", "held", "stopped":
		return nil
	}
	if j.Kind != "task" || j.Hire != nil || j.Decision != nil || j.Question != nil || j.Pending != nil ||
		!p.CanWrite() || !t.canRecord(p, j.RecordID, true) {
		return nil
	}
	if _, err := j.actor(t); err != nil {
		return nil
	}
	r, err := get[Record](t, "record", j.RecordID)
	if err != nil || decisionForRecord(j, r) != nil || j.unstartedUsageBlock(r) {
		// Decision prompts (including repeats and follow-ups) belong only
		// to Decisions. A never-started quota hold resumes by itself.
		return nil
	}
	if j.waitingForConnection() && a.Config.Connected && a.Config.Background && a.Config.Paired && a.Config.Online && !j.heldDawnAssignment(t) {
		return nil
	}
	if a.hasAutonomousRunner(now) && (j.nextReview(a) || j.needsCoordinator(a, r)) {
		if task, actor := t.autonomyEligible(j, a); task != nil && (j.State == "review" || t.canCoordinateTask(j, actor)) {
			return nil
		}
	}
	agent, err := get[Resource](t, "resource", j.AgentID)
	if err != nil || !t.canEntity(p, "resource", mustJSON(agent), false) {
		return nil
	}
	var advice guildRecommendation
	if j.State == "blocked" && j.RequireReason && j.AwaitEvidence {
		advice, _ = recommendation(j.Text)
	}
	canUpdate := p.TokenID == "" && p.TokenScope == "" && t.canResumeOnComment(j, p.ID)
	if !canUpdate {
		advice.SuggestedReply = ""
	}
	// A specialist's report supersedes the earlier QA request. Only an
	// explicit new request needs attention. Never present the old finding
	// as a review of work performed after it.
	waiting := j.RepairFrom != "" && j.State == "blocked" && j.AwaitEvidence &&
		j.delegated(a) && advice.SuggestedReply == "" && !specialistNeedsMember(j.Text)
	var remaining *int
	var turns, checks int
	if (j.State == "blocked" || j.State == "uncertain") && j.delegated(a) {
		turns = j.PriorTurns + j.Turns
		checks = t.localReviewTurns(j) - turns
		n := max(0, 8-turns-checks)
		remaining = &n
	}
	return &guildAttentionDetail{
		ResumeReason:    reason,
		AssignmentTurns: turns, AdditionalChecks: checks,
		ReviewTurnsRemaining: remaining,
		SpecialistWaiting:    waiting,
		guildRecommendation:  advice,
		WorkspaceWait:        wait, NeedsSource: j.needsSource(), Version: j.Version, RecordVersion: r.Version, Key: r.Key, Title: r.Title, AgentName: agent.Name,
		AwaitEvidence: canUpdate,
	}
}

// Project this only after checking the earlier receipt against today's
// evidence. Rebuilding the receipt itself needs a plain attentionDetail.
func (t *Tx) visibleArtifactRecheck(p Principal, src *GuildJob, latest map[decisionAssignment]*GuildJob) bool {
	if p.TokenID != "" || p.TokenScope != "" || p.guildMCP != nil || src.Owner != p.ID ||
		src.PriorTurns+src.Turns >= 8 || t.localReviewTurns(src) != 8 {
		return false
	}
	prior := t.waitingArtifact(src, t.personal(p.ID))
	return prior != nil && t.currentBrief(p, prior, latest) != ""
}

func specialistNeedsMember(report string) bool {
	for i, line := range strings.SplitN(strings.TrimSpace(report), "\n", 7) {
		if i == 6 {
			break
		}
		key, value, ok := strings.Cut(line, ":")
		if ok && (key == "Next step" || key == "Only you") && strings.TrimSpace(value) != "" {
			return true
		}
	}
	return false
}

// A retry can reuse a job ID. Compare both versions and recompute eligibility
// inside the write lock so a stale tab cannot act on a different result.
func (t *Tx) attentionTarget(p Principal, id string, version, recordVersion int64) (*GuildJob, error) {
	j, _, err := t.checkedAttentionTarget(p, attentionComment{id, version, recordVersion}, decisionCandidates(all[GuildJob](t, guildRun)))
	return j, err
}

func (t *Tx) checkedAttentionTarget(p Principal, target attentionComment, latest map[decisionAssignment]*GuildJob) (*GuildJob, *guildAttentionDetail, error) {
	j, err := get[GuildJob](t, guildRun, target.ID)
	if err != nil || !j.visibleTo(t, p) {
		return nil, nil, Missing()
	}
	if target.Version <= 0 || target.RecordVersion <= 0 || j.Version != target.Version || j.SourceVersion != target.RecordVersion {
		return nil, nil, Conflict()
	}
	current := latest[decisionAssignment{j.RecordID, j.AgentID}]
	if current == nil || current.ID != j.ID {
		return nil, nil, Conflict()
	}
	a := t.personal(p.ID)
	now := time.Now().Unix()
	a.Config.Online = a.Seen > now-45
	detail := t.attentionDetail(p, a, j, t.recoveryStatus(j, a, now), now)
	if detail == nil {
		return nil, nil, Conflict()
	}
	return j, detail, nil
}
