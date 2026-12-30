package core

import (
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
)

// The pairing credential selects the slot. The installation and version
// identify the source of a snapshot within it, never a grant of access.
type runnerTarget struct {
	Installation GuildInstallation
	CodexVersion string
}

type runnerInfo struct {
	Target       runnerTarget
	Parallelism  int
	Features     *codex.Features `json:",omitempty"`
	DiscoveredAt int64           `json:",omitempty"`
	Refresh      bool            `json:",omitempty"`
}

func (i *runnerInfo) clearTools() {
	i.Features, i.DiscoveredAt, i.Refresh = nil, 0, false
}

type runnerReport struct {
	Pairing          int             `json:"pairing"`
	LoginTarget      string          `json:"loginTarget,omitempty"`
	SigningIn        bool            `json:"signingIn,omitempty"`
	InstallationHint string          `json:"installationHint,omitempty"`
	Platform         string          `json:"platform,omitempty"`
	Version          string          `json:"version,omitempty"`
	CodexVersion     string          `json:"codexVersion,omitempty"`
	Online           bool            `json:"online"`
	Connected        bool            `json:"connected"`
	Autonomy         bool            `json:"autonomy"`
	Parallelism      int             `json:"parallelism"`
	Recovery         string          `json:"recovery,omitempty"`
	Features         *codex.Features `json:"features,omitempty"`
	DiscoveredAt     int64           `json:"discoveredAt,omitempty"`
	Pending          bool            `json:"pending,omitempty"`
}

func (a *GuildPrivate) runnerInfo(slot int) runnerInfo {
	if slot < len(a.RunnerInfo) {
		return a.RunnerInfo[slot]
	}
	// Before per-claim reports, only a uniquely attributed installation
	// and a single pairing's execution limit can be recovered.
	var info runnerInfo
	if len(a.Runners) == 0 {
		info.Parallelism = a.Config.Parallelism
	}
	for _, h := range a.Hosts {
		if h.Pairing == slot+1 || h.Pairing == 0 && len(a.Runners) == 0 {
			if info.Target.Installation.ID != "" {
				info.Target.Installation = GuildInstallation{}
				break
			}
			info.Target.Installation = h.GuildInstallation
		}
	}
	return info
}

func (a *GuildPrivate) runnerOnline(slot int, now int64) bool {
	seen := a.Seen
	if len(a.Runners) > 0 {
		seen = a.Runners[slot].Seen
	}
	// A second installation with a copied credential can announce
	// presence while a long poll holds this slot. That isn't a claim.
	if slot < len(a.RunnerInfo) {
		id := a.RunnerInfo[slot].Target.Installation.ID
		if id != "" {
			for _, h := range a.Hosts {
				if h.ID == id && h.Pairing == slot+1 {
					seen = min(seen, h.LastSeen)
					break
				}
			}
		}
	}
	return seen > now-45
}

func (a *GuildPrivate) runnerReports(jobs []*GuildJob, now int64) (GuildConfig, []runnerReport) {
	config := a.Config
	reports := []runnerReport{}
	if config.Mode != "byos" || !config.Paired {
		return config, reports
	}
	// The old member-wide inventory has no trustworthy source. Preserve
	// the single-runner API only for a newly attributed snapshot.
	config.Features = nil
	if len(a.Runners) > 0 {
		config.Autonomy, config.Recovery, config.Parallelism = false, "", 0
	}
	for slot := range max(1, len(a.Runners)) {
		info := a.runnerInfo(slot)
		host := info.Target.Installation
		report := runnerReport{
			Pairing: slot + 1, Platform: host.Platform, Version: host.Version, CodexVersion: info.Target.CodexVersion,
			Online: a.runnerOnline(slot, now), Connected: a.workspaceConnected(slot),
			Autonomy: a.runnerAutonomy(slot), Recovery: a.runnerRecovery(slot), Parallelism: info.Parallelism,
		}
		if len(host.ID) == 32 {
			report.InstallationHint = host.ID[:8]
		}
		if report.Online {
			report.LoginTarget = a.runnerLoginTarget(slot)
		}
		if report.Connected {
			report.Features, report.DiscoveredAt = info.Features, info.DiscoveredAt
			if len(a.Runners) == 0 {
				config.Features = report.Features
			} else if report.Online {
				// Old clients receive the best available capability, not
				// whichever worker happened to poll last.
				config.Parallelism = max(config.Parallelism, report.Parallelism)
				if report.Autonomy && (!config.Autonomy || config.Recovery == "unavailable" || report.Recovery == "ready") {
					config.Autonomy, config.Recovery = true, report.Recovery
				}
			}
		}
		reports = append(reports, report)
	}
	for _, j := range jobs {
		if j.Owner == a.ID && j.Kind == "login" && j.State == "running" && j.Runner >= 0 && j.Runner < len(reports) {
			reports[j.Runner].SigningIn = true
		}
		if j.Owner == a.ID && j.Kind == "discover" && a.currentDiscovery(j, now) {
			reports[j.Runner].Pending = reports[j.Runner].Online
		}
	}
	return config, reports
}

func (a *GuildPrivate) prepareRunnerInfo(jobs []*GuildJob) bool {
	legacy := len(a.RunnerInfo) == 0
	changed := false
	for len(a.RunnerInfo) < max(1, len(a.Runners)) {
		a.RunnerInfo = append(a.RunnerInfo, a.runnerInfo(len(a.RunnerInfo)))
		changed = true
	}
	if legacy || a.Config.Features != nil {
		// A prior member discovery is consent for one attributed refresh
		// on each existing connected pairing. Never copy the actual names.
		var last *GuildJob
		awaiting := false
		now := time.Now().Unix()
		for _, j := range jobs {
			if j.Owner != a.ID || j.Kind != "discover" {
				continue
			}
			if j.State == "done" && (last == nil || j.UpdatedAt > last.UpdatedAt) {
				last = j
			}
			if legacy && j.Discovery == nil && j.discoveryPending(now) && j.TokenID == "" && j.TokenScope == "" {
				awaiting = true
			}
		}
		if awaiting || a.Config.Features != nil && (last == nil || last.TokenID == "" && last.TokenScope == "") {
			for i := range a.RunnerInfo {
				a.RunnerInfo[i].Refresh = a.workspaceConnected(i)
			}
		}
		a.Config.Features = nil
		changed = true
	}
	return changed
}

func (a *GuildPrivate) observeRunner(options GuildClaimOptions, jobs []*GuildJob) bool {
	changed := a.prepareRunnerInfo(jobs)
	info := &a.RunnerInfo[a.runner]
	target := runnerTarget{options.Installation, options.CodexVersion}
	if info.Target != target {
		// An update invalidates an old snapshot, but consent cannot
		// transfer to a different profile using a copied credential.
		oldID := info.Target.Installation.ID
		same := oldID != "" && oldID == options.Installation.ID
		refresh := info.Refresh && (same || oldID == "") || same && info.Features != nil
		if same && !refresh {
			// A member may have requested discovery immediately before
			// restarting the same installation on a newer version.
			now := time.Now().Unix()
			for _, j := range jobs {
				if j.Owner == a.ID && j.Runner == a.runner && j.Kind == "discover" && a.currentDiscovery(j, now) {
					refresh = true
					break
				}
			}
		}
		*info = runnerInfo{Target: target, Refresh: refresh && a.workspaceConnected(a.runner)}
		changed = true
	}
	if info.Parallelism != options.Parallelism {
		info.Parallelism = options.Parallelism
		changed = true
	}
	return changed
}

func (a *GuildPrivate) currentDiscovery(j *GuildJob, now int64) bool {
	if j.Discovery == nil || !a.workspaceConnected(j.Runner) || j.Runner >= len(a.RunnerInfo) ||
		*j.Discovery != a.RunnerInfo[j.Runner].Target || j.TokenID != "" || j.TokenScope != "" {
		return false
	}
	return j.discoveryPending(now)
}

func (j *GuildJob) discoveryPending(now int64) bool {
	if j.State == "running" {
		return j.Deadline > now && j.Until > now
	}
	// One full turn can take 920 seconds. A machine that disappears
	// before claiming a request should not discover indefinitely later.
	if j.State != "queued" {
		return false
	}
	at, err := time.Parse(time.RFC3339Nano, j.At)
	return err == nil && at.Unix() > now-1800
}

func (a *GuildPrivate) discoveryJob(slot int) *GuildJob {
	j := newGuildJob(a.ID, "discover")
	j.ID = ID() // idle refreshes are leased in the same transaction
	target := a.RunnerInfo[slot].Target
	j.Runner, j.Discovery, j.InstallationID = slot, &target, target.Installation.ID
	return j
}

func (t *Tx) requestRunnerDiscovery(p Principal, a *GuildPrivate, now int64) error {
	if p.TokenID != "" || p.TokenScope != "" || p.guildMCP != nil || t.validatePrincipal(p) != nil {
		return Forbidden()
	}
	jobs := all[GuildJob](t, guildRun)
	a.prepareRunnerInfo(jobs)
	pending := map[int]bool{}
	for _, j := range jobs {
		if j.Owner == p.ID && j.Kind == "discover" && j.live() {
			if a.currentDiscovery(j, now) {
				pending[j.Runner] = true
			} else if err := j.finish(t, "cancelled", "Discovery superseded."); err != nil {
				return err
			}
		}
	}
	requested := false
	for slot := range a.RunnerInfo {
		if !a.workspaceConnected(slot) || !a.runnerOnline(slot, now) {
			continue
		}
		requested = true
		a.RunnerInfo[slot].Refresh = false
		if !pending[slot] {
			if err := t.put(guildRun, a.discoveryJob(slot)); err != nil {
				return err
			}
		}
	}
	if !requested {
		return Bad("Start a connected Dayguild runner to discover its tools.")
	}
	t.silent = true
	return nil
}
