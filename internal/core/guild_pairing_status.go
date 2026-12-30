package core

import (
	"slices"

	"github.com/cogniloom/dayguild/internal/codex"
)

// Only an additional, disconnected pairing can check its own failed login.
// Its sole login and the one status lease remain in history even on errors.
// Any other control on this slot (including a disconnect) supersedes it.
func (a *GuildPrivate) timedOutLogin(jobs []*GuildJob, installation, except string) *GuildJob {
	if a.runner <= 0 || a.runner >= len(a.Runners) || a.Runners[a.runner].Connected ||
		!a.Config.Background || !a.Config.Delegated || a.Config.DelegationVersion <= 0 ||
		a.Config.Device != nil || !a.runnerAutonomy(a.runner) || a.runnerRecovery(a.runner) != "ready" ||
		installation == "" || a.runnerInfo(a.runner).Target.Installation.ID != installation {
		return nil
	}
	connected := false
	for slot := range a.Runners {
		connected = connected || a.workspaceConnected(slot)
	}
	if !connected {
		return nil
	}
	// Reported installation IDs are advisory. A copied credential or an
	// ambiguous host report cannot transfer the original sign-in.
	matches := 0
	for _, host := range a.Hosts {
		if host.Pairing == a.runner+1 || host.ID == installation {
			if host.Pairing != a.runner+1 || host.ID != installation {
				return nil
			}
			matches++
		}
	}
	if matches != 1 {
		return nil
	}
	var login *GuildJob
	for _, j := range jobs {
		if j.Owner != a.ID || j.ID == except || j.Kind != "login" && j.Kind != "status" && j.Kind != "disconnect" {
			continue
		}
		if j.live() {
			return nil
		}
		if j.Runner != a.runner {
			continue
		}
		if login != nil || j.Kind != "login" || j.State != "failed" || j.Lease != "" || j.Turns != 1 ||
			j.Text != "Codex did not respond in time" || j.MemoryGeneration != a.MemoryGeneration ||
			j.InstallationID != "" && j.InstallationID != installation ||
			j.LoginPair != "" && j.LoginPair != a.recoveryPair() ||
			(j.LoginPair != "" || j.DelegationVersion != 0) && j.DelegationVersion != a.Config.DelegationVersion {
			return nil
		}
		login = j
	}
	return login
}

func (a *GuildPrivate) idlePairingStatus(jobs []*GuildJob, options GuildClaimOptions) *GuildJob {
	login := a.timedOutLogin(jobs, options.Installation.ID, "")
	if login == nil {
		return nil
	}
	j := newGuildJob(a.ID, "status")
	j.ID, j.Runner, j.StatusFor = ID(), a.runner, login.ID
	j.MemoryGeneration, j.DelegationVersion, j.LoginPair = a.MemoryGeneration, a.Config.DelegationVersion, a.recoveryPair()
	return j
}

// Never apply an automatic observation through the member-wide status path.
// No shared model catalog, limit, device code, preference or grant is replaced.
func (j *GuildJob) pairingStatusEvent(t *Tx, a *GuildPrivate, v codex.Event, now int64) error {
	switch v.Type {
	case "heartbeat":
		if err := t.put(guildPrivate, a); err != nil {
			return err
		}
		return t.put(guildRun, j)
	case "error":
		return j.finish(t, "failed", "Could not confirm sign-in on the additional computer.")
	case "status":
	default:
		return Conflict()
	}
	login := a.timedOutLogin(all[GuildJob](t, guildRun), j.InstallationID, j.ID)
	if login == nil || login.ID != j.StatusFor || j.LoginPair != a.recoveryPair() ||
		j.MemoryGeneration != a.MemoryGeneration || j.DelegationVersion != a.Config.DelegationVersion {
		return j.finish(t, "cancelled", "The pairing or delegation changed.")
	}
	if v.Uncertain || v.RuntimeFailure || v.Error != "" || v.Interactive || v.Question != nil || v.UserCode != "" {
		return j.finish(t, "failed", "Could not confirm sign-in on the additional computer.")
	}
	if !v.Connected {
		return j.finish(t, "failed", "No active Codex sign-in on the additional computer. Sign in there to continue.")
	}
	if login.InstallationID == "" || login.LoginPair == "" {
		return j.finish(t, "failed", "A session was reported, but the original computer could not be verified. Confirm the connection manually.")
	}
	// Match the worker's model and effort selection without changing the
	// member's existing catalog to accommodate a different subscription.
	compatible := slices.ContainsFunc(v.Models, func(m codex.Model) bool {
		effort := a.Config.Effort
		if effort == "" {
			effort = m.DefaultEffort
		}
		return m.ID != "" && (m.ID == a.Config.Model || a.Config.Model == "" && m.IsDefault) &&
			effort != "" && slices.Contains(m.Efforts, effort)
	})
	if !compatible || v.RateLimits == nil ||
		v.RateLimits.Primary == nil && v.RateLimits.Secondary == nil {
		return j.finish(t, "failed", "Could not confirm the additional computer's model and usage availability.")
	}
	for _, w := range []*codex.Window{v.RateLimits.Primary, v.RateLimits.Secondary} {
		if w != nil && (w.UsedPercent < 0 || w.UsedPercent >= 100 && (w.ResetsAt == nil || *w.ResetsAt > now)) {
			return j.finish(t, "failed", "The additional computer has no confirmed usage capacity.")
		}
	}
	a.Runners[a.runner].Connected = true
	if err := t.put(guildPrivate, a); err != nil {
		return err
	}
	return j.finish(t, "done", "Confirmed sign-in on the additional computer.")
}
