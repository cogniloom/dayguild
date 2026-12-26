package core

// Existing Guild jobs only store the record ID. Use the current record to
// apply the same project state to old and newly queued work.
func (j *GuildJob) projectID(t *Tx) string {
	if j.RecordID != "" {
		if r, err := get[Record](t.unrestricted(), "record", j.RecordID); err == nil {
			return r.BaseID
		}
	}
	return ""
}

// A pause must revoke a running lease in the same commit, even if resume
// happens before the next heartbeat. Keep queued work and reviews intact.
func (t *Tx) pauseGuildJobs() error {
	for _, j := range all[GuildJob](t, guildRun) {
		if j.State != "running" || !recordPaused(t, j.RecordID) {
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
	if recordID == "" {
		return body
	}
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
			body["pausedPrerequisite"] = true
			break
		}
	}
	return body
}
