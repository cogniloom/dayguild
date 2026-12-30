package core

import (
	"reflect"
	"slices"
	"strings"
)

// Only adding file references can carry the existing review grant forward.
// A new goal, changed status or revised constraints still get a visible wait.
func uploadOnly(old, current Record, files []preparedTaskFile) bool {
	for _, file := range files {
		token := "[[asset:" + file.Token + "]]"
		if strings.Contains(old.Description, token) {
			return false
		}
		current.Description = strings.Replace(current.Description, token, "", 1)
	}
	current.Meta = old.Meta
	current.Description = strings.TrimSpace(current.Description)
	old.Description = strings.TrimSpace(old.Description)
	return reflect.DeepEqual(old, current)
}

// A file addition is evidence, never authority to run the original operation.
// Use a new version-bound, zero-turn wait so the prior receipt stays intact.
// Guild commit stages this before syncTaskFiles in the same store transaction.
// An invalid reference, quota failure or rollback discards both changes.
func (t *Tx) retainUploadWait(old, r *Record, files []preparedTaskFile) error {
	if old == nil || old.Kind != "task" || r.Kind != "task" || old.BaseID != r.BaseID ||
		t.closedTask(old) || r.Version != old.Version+1 || len(r.Assignees) != 1 || !slices.Equal(old.Assignees, r.Assignees) {
		return nil
	}
	jobs := all[GuildJob](t, guildRun)
	src := decisionCandidates(jobs)[decisionAssignment{r.ID, r.Assignees[0]}]
	if src == nil || src.SourceVersion != old.Version ||
		src.State != "uncertain" && (src.State != "blocked" || !src.AwaitEvidence) ||
		src.Turns == 0 && src.UploadFrom == "" || src.Lease != "" || src.WaitingForBackground ||
		src.Question != nil || src.Pending != nil || src.Decision != nil || src.Hire != nil ||
		decisionForRecord(src, old) != nil || src.TokenID != "" || src.TokenScope != "" {
		return nil
	}
	next := assignmentJob(src.Owner, r, src.AgentID)
	// Keep an interruption visible across successive uploads. QA must still
	// reconcile possible effects and a comment must never replay the work.
	next.State, next.UploadFrom = src.State, src.ID
	next.PriorTurns, next.RequireReview = t.localReviewTurns(src), src.RequireReview
	next.AwaitEvidence, next.NoReplay = true, true
	next.Trail = slices.Clone(src.Trail)
	next.Text = "Files added. Review the current task before starting any new work."
	if src.State == "uncertain" {
		next.Text = "Files added after an interruption. Check what already happened before starting any new work."
	}
	p, err := next.actor(t)
	if err != nil {
		return nil
	}

	// Never broaden a revoked grant, a changed workspace, a pending decision
	// or an upload from a different member or integration into a new review.
	a := t.personal(src.Owner)
	if t.actor.ID == src.Owner && t.actor.TokenID == "" && t.actor.TokenScope == "" && t.actor.guildMCP == nil &&
		src.delegated(a) && src.InstallationID != "" && src.InstallationID == a.runnerInfo(src.Runner).Target.Installation.ID &&
		src.AgentID != "dawn" && src.Deployment == nil && !src.releaseStage() && !src.ReleaseReview &&
		next.PriorTurns > 0 && next.PriorTurns < 8 && t.uploadParentAllowed(src) &&
		src.Recovery == "" && (src.RecoveryPair == "" || src.RecoveryPair == a.recoveryPairFor(src.Runner)) &&
		src.InternalRequest == "" && src.CorrectionFrom == "" && !t.isDecisionFollowup(src) &&
		src.CheckAfter == 0 && src.CheckCount == 0 && !src.WorkspaceChanged && t.canCoordinate(p) &&
		uploadOnly(*old, *r, files) && !t.repairHeld(p, r, true, src.Text) {
		next.UploadTokens = slices.Clone(src.UploadTokens)
		for _, file := range files {
			next.UploadTokens = append(next.UploadTokens, file.Token)
		}
		next.MemoryGeneration, next.DelegationVersion = src.MemoryGeneration, src.DelegationVersion
		next.AutonomyEnabled, next.Runner, next.InstallationID, next.Workspace = true, src.Runner, src.InstallationID, src.Workspace
		next.RecoveryPair = a.recoveryPairFor(src.Runner)
		next.Text = "Files added. This version needs an independent evidence check."
		if src.State == "uncertain" {
			next.Text = "Files added after an interruption. Independent QA needs to check the files and reconcile any previous effects."
		}
	}
	return t.put(guildRun, next)
}

func (t *Tx) uploadParentAllowed(src *GuildJob) bool {
	if src.AutonomyFrom == "" {
		return true
	}
	prev := t.autonomySource(src)
	return prev != nil && prev.Deployment == nil && !prev.releaseStage()
}

// Check the live grant again on every read-only admission. The caller also
// validates the current task, route, holds, existing checks and turn budget.
func (j *GuildJob) uploadReviewReady(a *GuildPrivate) bool {
	return j.UploadFrom != "" && j.Kind == "task" && (j.State == "blocked" || j.State == "uncertain") && j.NoReplay && j.AwaitEvidence &&
		j.Turns == 0 && j.PriorTurns > 0 && j.PriorTurns < 8 && j.Lease == "" &&
		j.delegated(a) && a.workspaceConnected(j.Runner) && a.runnerRecovery(j.Runner) == "ready" &&
		j.InstallationID != "" && j.InstallationID == a.runnerInfo(j.Runner).Target.Installation.ID &&
		j.RecoveryPair != "" && j.RecoveryPair == a.recoveryPairFor(j.Runner)
}
