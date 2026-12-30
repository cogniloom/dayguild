package core

import (
	"encoding/json"
	"errors"
	"time"
)

// A managed rollout is a short-lived, operator-supplied migration for an
// already delegated owner. No HTTP body, worker or model can supply a plan.
// A changed assignment, a revoked grant or a prior owner choice vetoes it.
type CoordinationRollout struct {
	Binding       string
	Delegation    int64
	HiringVersion int64
	Expires       int64
	Transfers     []CoordinationTarget
	Reviews       []CoordinationTarget
}

type CoordinationTarget struct {
	Key        string
	Version    int64
	JobVersion int64
	Job        string
	Recipient  string             `json:",omitempty"`
	Specialist *GuildHireProposal `json:",omitempty"`
}

func ParseCoordinationRollout(raw string) (*CoordinationRollout, error) {
	if raw == "" {
		return nil, nil
	}
	var plan CoordinationRollout
	invalid := errors.New("invalid or unscoped coordination rollout")
	if len(raw) > 16384 || json.Unmarshal([]byte(raw), &plan) != nil || !workspaceID.MatchString(plan.Binding) ||
		plan.Delegation <= 0 || plan.Expires <= 0 || len(plan.Transfers) > 64 || len(plan.Reviews) > 4 || len(plan.Transfers)+len(plan.Reviews) == 0 {
		return nil, invalid
	}
	seen := map[string]bool{}
	hires := 0
	for i, group := range [][]CoordinationTarget{plan.Transfers, plan.Reviews} {
		for _, v := range group {
			if v.Specialist != nil {
				hires++
				h, ok := specialistProposal(string(mustJSON(map[string]any{"proposeSpecialist": v.Specialist})))
				if i != 0 || hires > 1 || v.Recipient != "" || plan.HiringVersion < 1 || !ok || h == nil || *h != *v.Specialist {
					return nil, invalid
				}
			}
			if !evidenceKey.MatchString(v.Key) || seen[v.Key] || v.Version < 1 || v.JobVersion < 1 || !workspaceID.MatchString(v.Job) ||
				(i == 0 && v.Specialist == nil && (!entityIDPattern.MatchString(v.Recipient) || v.Recipient == "dawn")) || (i == 1 && v.Recipient != "") {
				return nil, invalid
			}
			seen[v.Key] = true
		}
	}
	return &plan, nil
}

func (v CoordinationTarget) matches(src *GuildJob, r *Record) bool {
	return src != nil && src.RecordID == r.ID && src.SourceVersion == r.Version && v.Key == r.Key && v.Version == r.Version &&
		v.JobVersion == src.Version && v.Job == HashToken(src.ID)
}

func (s *Service) ApplyCoordinationRollout(plan *CoordinationRollout, owner, token string, o GuildClaimOptions) error {
	if plan == nil || o.Installation.ID == "" || plan.Binding != HashToken(s.TenantID+"/"+owner+"/"+o.Installation.ID) ||
		!o.Autonomy || !o.AgentMCP || o.Parallelism < 1 || o.Recovery != "ready" || plan.Expires <= time.Now().Unix() {
		return nil
	}
	return s.Store.Write(Principal{}, func(t *Tx) error {
		a, err := t.worker(owner, token)
		if err != nil {
			return Forbidden()
		}
		if a.CoordinationVersion != 0 {
			return nil
		}
		return t.applyCoordination(a, plan, o.Installation.ID, time.Now().Unix())
	})
}

func (t *Tx) applyCoordination(a *GuildPrivate, plan *CoordinationRollout, installation string, now int64) error {
	u, err := get[User](t, "user", a.ID)
	if err != nil || !activeUser(u) || !principal(u).IsAdmin() || t.store.guild == nil || !t.store.guild.Unlimited ||
		a.CoordinationVersion != 0 || a.DawnCoordinates || plan.Expires <= now || plan.Expires > now+86400 ||
		!a.Config.Delegated || a.Config.DelegationVersion != plan.Delegation || !a.Config.Background ||
		!a.workspaceConnected(a.runner) || !a.runnerAutonomy(a.runner) || a.runnerRecovery(a.runner) != "ready" ||
		a.runnerInfo(a.runner).Target.Installation.ID != installation || installation == "" {
		return Forbidden()
	}
	p := principal(u)
	if !t.canCoordinate(p) || t.hasFieldRestrictions(p) || t.validatePrincipal(p) != nil {
		return Forbidden()
	}
	latest := decisionCandidates(all[GuildJob](t, guildRun))
	records := map[string]*Record{}
	for _, r := range all[Record](t, "record") {
		if !t.closedTask(r) && len(r.Assignees) == 1 && t.canRecord(p, r.ID, true) {
			if _, ok := records[r.Key]; ok {
				records[r.Key] = nil
			} else {
				records[r.Key] = r
			}
		}
	}
	// Authorize the new virtual resource against shared permissions before
	// staging any private changes. No credentials, seats or permissions move.
	specialist := ""
	for _, v := range plan.Transfers {
		if h := v.Specialist; h != nil {
			r := records[v.Key]
			if r == nil || specialist != "" {
				return Conflict()
			}
			src := latest[decisionAssignment{r.ID, r.Assignees[0]}]
			if !v.matches(src, r) || !a.HiringEnabled || a.HiringVersion != plan.HiringVersion || !src.needsSource() || src.RepairFrom != "" ||
				t.repairAgent(p, src, r) != "" || t.localReviewTurns(src) > 6 {
				return Conflict()
			}
			if _, exists := t.existingSpecialist(src, h); exists {
				return Conflict()
			}
			specialist = ID()
			if err := t.writeAs(p, func(tx *Tx) error { return newTeammate(tx, specialist, h.Name, h.Role) }); err != nil {
				return err
			}
			t.writer = nil
			t.event("resource.saved", specialist, h.Name, nil)
		}
	}
	a.DawnCoordinates = true
	a.CoordinationVersion++
	a.ReleaseReviews = plan.Reviews
	a.ReviewUntil = plan.Expires
	a.ReviewInstallation = installation
	a.ReviewGrant = plan.Delegation
	if err := t.put(guildPrivate, a); err != nil {
		return err
	}
	for _, group := range [][]CoordinationTarget{plan.Transfers, plan.Reviews} {
		for _, v := range group {
			r := records[v.Key]
			if r == nil {
				return Conflict()
			}
			src := latest[decisionAssignment{r.ID, r.Assignees[0]}]
			if !v.matches(src, r) || src.Owner != p.ID || !src.visibleTo(t, p) || src.Runner != a.runner || src.MemoryGeneration != a.MemoryGeneration {
				return Conflict()
			}
			if v.Specialist != nil {
				v.Recipient = specialist
			}
			if v.Recipient != "" {
				if src.InstallationID != installation {
					return Conflict()
				}
				if err := t.transferCoordination(p, a, src, v.Recipient); err != nil {
					return err
				}
			} else if !t.releaseReviewAllowed(a, src, r, now) {
				return Conflict()
			}
		}
	}
	t.verificationOnly = true // transferring a blocker is never new evidence
	t.event("guild.coordination", p.ID, "Dawn coordinates specialist assignments", nil)
	return nil
}
