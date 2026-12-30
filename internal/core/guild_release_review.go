package core

import (
	"slices"
	"time"
)

func currentReviewLink(a *GuildPrivate, j *GuildJob) (*workspaceAffinity, bool) {
	for _, h := range a.Workspaces {
		if h.Runner != j.Runner || h.InstallationID != j.InstallationID || !h.Confirmed[j.ProjectID] {
			continue
		}
		for _, l := range h.Links {
			if l.ProjectID == j.ProjectID && j.briefSource(a) != "" {
				return &workspaceAffinity{j.InstallationID, j.ProjectID, l.SourceID, j.Runner, l.Isolated}, true
			}
		}
	}
	return nil, false
}

// A separately scoped release can supply a first independent artifact even
// after eight execution attempts. A legacy interruption with no installation
// can only be checked from the owner's original pairing, now linked to this
// project. Never adopt a different or revoked grant, thread or checkout.
func (t *Tx) releaseReviewAllowed(a *GuildPrivate, src *GuildJob, r *Record, now int64) bool {
	if !a.DawnCoordinates || a.CoordinationVersion != 1 || a.ReviewUntil <= now || a.ReviewGrant <= 0 ||
		a.ReviewGrant != a.Config.DelegationVersion || !a.Config.Delegated || a.ReviewInstallation == "" ||
		t.store.guild == nil || !t.store.guild.Unlimited || src.Owner != a.ID || src.Runner != a.runner ||
		a.runnerInfo(src.Runner).Target.Installation.ID != a.ReviewInstallation ||
		!slices.ContainsFunc(a.ReleaseReviews, func(v CoordinationTarget) bool { return v.matches(src, r) }) ||
		src.State != "uncertain" && (src.State != "blocked" || !src.AwaitEvidence) ||
		src.Lease != "" || src.ReleaseReview || !src.AutonomyEnabled || !a.runnerAutonomy(src.Runner) ||
		src.InternalRequest != "" || src.DecisionFrom != "" || len(src.LiveReplies) > 0 || src.Recovery != "" ||
		src.RecoveryPair != "" && src.RecoveryPair != a.recoveryPairFor(src.Runner) ||
		src.CorrectionFrom != "" || src.RepairFrom != "" || src.Deployment != nil || src.releaseStage() ||
		src.PriorTurns+src.Turns > 8 || r.Kind != "task" || r.Version != src.SourceVersion || t.closedTask(r) {
		return false
	}
	if _, actor := t.autonomyAssignment(src, a); actor.ID != a.ID || !actor.IsAdmin() || t.pausedPrerequisite(actor, r.ID) {
		return false
	}
	if src.DelegationVersion == 0 {
		return src.State == "uncertain" && src.InstallationID == "" && src.Workspace == nil && src.AutonomyFrom == "" && src.EvidenceFrom == "" && src.RecoveryFrom == ""
	}
	return src.delegated(a) && src.InstallationID == a.ReviewInstallation
}

func (t *Tx) releaseReviewPrompt(p Principal, a *GuildPrivate, src, j *GuildJob) string {
	r, err := get[Record](t, "record", src.RecordID)
	if err != nil || !p.IsAdmin() || !j.briefGrant(a) || j.Runner != src.Runner || j.InstallationID != a.ReviewInstallation ||
		j.SourceVersion != src.SourceVersion || j.RecordID != src.RecordID || j.ProjectID != r.BaseID ||
		!t.releaseReviewAllowed(a, src, r, time.Now().Unix()) || j.PriorTurns > 8 || !j.NoReplay {
		return ""
	}
	if src.AutonomyFrom != "" {
		prev := t.autonomySource(src)
		if prev == nil || prev.releaseStage() || prev.Deployment != nil {
			return ""
		}
	}
	binding := j.verificationBinding(a)
	if binding == "" || (binding == "unlinked") != (j.Workspace == nil) {
		return ""
	}
	if src.DelegationVersion == 0 && (j.Workspace == nil || j.briefSource(a) == "") {
		return ""
	}
	if w := j.Workspace; w != nil {
		if w.InstallationID != j.InstallationID || w.ProjectID != r.BaseID || w.Runner != j.Runner ||
			!slices.ContainsFunc(a.Workspaces, func(h workspaceCatalog) bool {
				return h.Runner == w.Runner && h.InstallationID == w.InstallationID && h.Confirmed[r.BaseID] && slices.Contains(h.Links, WorkspaceLink{ProjectID: r.BaseID, SourceID: w.SourceID, Isolated: w.Isolated})
			}) {
			return ""
		}
	}
	b, err := get[Base](t, "base", r.BaseID)
	if err != nil || b.Archived || b.Paused || !slices.ContainsFunc(b.Statuses, func(s Status) bool { return s.Category == "done" }) {
		return ""
	}
	// A release check only needs the current goal and visible evidence. Do
	// not send the original worker's context, handoff, or private replies.
	view := *t
	view.reader = &p
	visible, err := get[Record](&view, "record", r.ID)
	if err != nil {
		return ""
	}
	return string(mustJSON(map[string]any{"project": b.Name, "context": b.Description, "key": r.Key, "version": r.Version,
		"task":     map[string]string{"title": visible.Title, "description": visible.Description, "status": visible.Status},
		"evidence": t.taskEvidence(p, visible), "manifestSHA256": j.LocalEvidence, "interrupted": src.State == "uncertain"}))
}
