package core

// The selector binds a click in the member's private settings to the current
// pairing and installation. It is not a worker credential or an access grant.
func (a *GuildPrivate) runnerLoginTarget(slot int) string {
	if a.Config.Mode != "byos" || !a.Config.Paired || !a.Config.Connected || len(a.Runners) < 2 ||
		slot < 0 || slot >= len(a.Runners) || a.Runners[slot].Connected {
		return ""
	}
	id := a.runnerInfo(slot).Target.Installation.ID
	if id == "" {
		return ""
	}
	return HashToken("dayguild-login/" + a.recoveryPairFor(slot) + "/" + id)
}

func (t *Tx) queueRunnerLogin(p Principal, a *GuildPrivate, target string, now int64) error {
	if p.TokenID != "" || p.TokenScope != "" || p.guildMCP != nil {
		return Forbidden()
	}
	// Device codes are member-wide. Never shadow an existing account operation.
	for _, j := range all[GuildJob](t, guildRun) {
		if j.Owner == p.ID && j.live() && (j.Kind == "login" || j.Kind == "status" || j.Kind == "disconnect") {
			return Conflict()
		}
	}
	for slot := range a.Runners {
		if target != "" && a.runnerLoginTarget(slot) == target && a.runnerOnline(slot, now) {
			j := newGuildJob(p.ID, "login")
			j.Runner, j.LoginTarget = slot, target
			j.Deadline = now + 600
			return t.put(guildRun, j)
		}
	}
	return Conflict()
}
