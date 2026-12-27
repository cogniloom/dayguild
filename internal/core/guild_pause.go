package core

// Project creation receipts carry a project ID. Assignments (including
// older runs) derive their scope from the current shared record.
func (j *GuildJob) projectID(t *Tx) string {
	if j.RecordID != "" {
		if r, err := get[struct{ BaseID string }](t.unrestricted(), "record", j.RecordID); err == nil {
			return r.BaseID
		}
	}
	return j.ProjectID
}

func (j *GuildJob) paused(t *Tx) bool {
	return projectPaused(t, j.projectID(t))
}

func (j *GuildJob) visibleTo(t *Tx, p Principal) bool {
	if j.Owner != p.ID || j.RecordID != "" && (!t.canRecord(p, j.RecordID, false) || t.hasFieldRestrictions(p)) {
		return false
	}
	return j.ProjectID == "" || !projectPaused(t, j.ProjectID) && t.canEntity(p, "base", t.raw("base", j.ProjectID), false)
}

// A pause must revoke a running lease in the same commit, even if resume
// happens before the next heartbeat. Keep queued work and reviews intact.
func (t *Tx) pauseGuildJobs() error {
	for _, j := range all[GuildJob](t, guildRun) {
		if j.State != "running" || !j.paused(t) {
			continue
		}
		message := "Project paused during this run. Check progress before retrying."
		if j.Pending != nil {
			message += " Delivery of your last input is unconfirmed."
			j.saveUnconfirmedAnswer()
			j.Pending = nil
		}
		if err := j.finish(t, "uncertain", message); err != nil {
			return err
		}
	}
	return nil
}

const pausedAgentInstructions = "Do not work on paused projects, ask for their decisions, or create dependencies on them. Pausing a project suspends its links without completing the work. Resolve dependencies independently using active work where safe. If an essential prerequisite remains unavailable, defer the affected work with a short blocker and leave it incomplete."

// Scope pause information to the initiating member. Include project names
// and prefixes only, never paused task contents or private decision text.
func (t *Tx) pausedAgentContext(p Principal, recordID string) map[string]any {
	paused := map[string]string{}
	for _, b := range all[Base](t, "base") {
		if b.Paused && t.canEntity(p, "base", t.raw("base", b.ID), false) {
			paused[b.Prefix] = b.Name
		}
	}
	if len(paused) == 0 {
		return nil
	}
	body := map[string]any{"pausedProjects": paused}
	if recordID != "" && t.pausedPrerequisite(p, recordID) {
		body["pausedPrerequisite"] = true
	}
	return body
}

func (t *Tx) pausedPrerequisite(p Principal, recordID string) bool {
	// Links on summary ancestors also apply to the assigned task. Ordinary
	// projected reads omit paused edges, so check both endpoints' permissions
	// explicitly before disclosing the existence of a suspended prerequisite.
	targets := map[string]bool{}
	for id := recordID; id != "" && !targets[id] && t.canRecord(p, id, false); {
		r, err := get[Record](t, "record", id)
		if err != nil {
			break
		}
		targets[id] = true
		id = r.ParentID
	}
	for _, link := range all[Dependency](t.unrestricted(), "dependency") {
		if targets[link.To] && t.pausedPredecessor(p, link.From) {
			return true
		}
	}
	return false
}
