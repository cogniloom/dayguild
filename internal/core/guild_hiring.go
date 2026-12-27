package core

import (
	"strings"
	"unicode"
)

const specialistInstructions = `
Only when a missing role prevents completion, exhaust the existing team (including related roles and skills) and safe alternatives first. Prefer a direct handoff to an existing capable agent. A new role cannot fix missing access, unavailable tools, a service outage or a required human decision.
If no specialist can do the work, you may propose one shared virtual agent. Return outcome block with text containing ONLY this JSON object, replacing the example values:
{"proposeSpecialist":{"name":"Nia","role":"Accessibility auditor","reason":"Explain the gap, what you checked and why this task needs the role."}}
Use a unique short name and a concise role, one line per field. Never ask for a hire through a question or claim approval. Only the owner can approve creation and assignment in Decisions.`

type GuildHireProposal struct {
	Name   string `json:"name"`
	Role   string `json:"role"`
	Reason string `json:"reason"`
}

type GuildHireAction struct {
	ID            string `json:"id"`
	Version       int64  `json:"version"`
	RecordVersion int64  `json:"recordVersion"`
	Action        string `json:"action"`
}

func hiringOwner(p Principal) bool {
	return p.ID != "" && p.IsAdmin() && p.TokenID == "" && p.TokenScope == ""
}

func (s *Service) GuildHiring(p Principal, enabled bool, version int64) error {
	if !hiringOwner(p) {
		return Forbidden()
	}
	return s.Store.Write(p, func(t *Tx) error {
		a := t.personal(p.ID)
		if version != a.HiringVersion {
			return Conflict()
		}
		if enabled == a.HiringEnabled {
			return nil
		}
		a.HiringEnabled = enabled
		a.HiringVersion++
		return t.put(guildPrivate, a)
	})
}

func (j *GuildJob) canProposeHire(p Principal, a *GuildPrivate) bool {
	return hiringOwner(p) && j.Owner == p.ID && j.workerRole() == "dawn" && j.Kind == "task" &&
		j.TokenID == "" && j.TokenScope == "" && len(j.Trail) < 6 &&
		a.HiringEnabled && j.HiringVersion > 0 && j.HiringVersion == a.HiringVersion
}

// Use the existing block result so versioned Connect clients need no new
// permissions or tools. Only a complete typed proposal can open a hire card.
func specialistProposal(msg string) (*GuildHireProposal, bool) {
	if !strings.HasPrefix(strings.TrimSpace(msg), "{") {
		return nil, false
	}
	x, err := input[struct {
		ProposeSpecialist *GuildHireProposal `json:"proposeSpecialist"`
	}]([]byte(msg))
	if err != nil || x.ProposeSpecialist == nil {
		return nil, false
	}
	h := x.ProposeSpecialist
	h.Name, h.Role, h.Reason = strings.TrimSpace(h.Name), strings.TrimSpace(h.Role), strings.TrimSpace(h.Reason)
	for _, field := range []string{h.Name, h.Role, h.Reason} {
		if strings.IndexFunc(field, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
			return nil, true
		}
	}
	if !text(h.Name, 120) || !text(h.Role, 120) || !concreteReason(h.Reason) || strings.EqualFold(h.Name, "Dawn") ||
		h.Reason == "Explain the gap, what you checked and why this task needs the role." {
		return nil, true
	}
	return h, true
}

func sameSpecialty(a, b string) bool {
	return strings.EqualFold(strings.Join(strings.Fields(a), " "), strings.Join(strings.Fields(b), " "))
}

// Prefer an exact role or skill match among recipients offered to this run.
// Other matches and name collisions veto duplicate creation but cannot
// authorize a transfer. Never expose a hidden resource in the status.
func (t *Tx) existingSpecialist(j *GuildJob, h *GuildHireProposal) (string, bool) {
	var recipient string
	found := false
	for _, r := range all[Resource](t.unrestricted(), "resource") {
		if r.Archived {
			continue
		}
		if sameSpecialty(r.Name, h.Name) {
			found = true
		}
		if r.Kind != "agent" {
			continue
		}
		match := sameSpecialty(r.Role, h.Role) || sameSpecialty(r.Name, h.Role)
		for _, skill := range r.Skills {
			match = match || sameSpecialty(skill, h.Role)
		}
		if match {
			found = true
			if hasString(j.HandoffTargets, r.ID) && (recipient == "" || r.ID < recipient) {
				recipient = r.ID
			}
		}
	}
	return recipient, found
}

func (j *GuildJob) proposeSpecialist(t *Tx, p Principal, h *GuildHireProposal) error {
	if h == nil || !j.canProposeHire(p, t.personal(p.ID)) {
		return j.finish(t, "blocked", "A virtual hiring proposal was unavailable.")
	}
	if recipient, exists := t.existingSpecialist(j, h); exists {
		if recipient != "" {
			return j.apply(t, p, "handoff", recipient, "Assigned to an existing specialist for this task.", false)
		}
		return j.finish(t, "blocked", "The proposed specialist overlaps with an existing team member.")
	}
	for _, prev := range decisionCandidates(all[GuildJob](t, guildRun)) {
		if prev.Owner == j.Owner && prev.Hire != nil && (sameSpecialty(prev.Hire.Role, h.Role) || sameSpecialty(prev.Hire.Name, h.Name)) && t.pendingDecision(p, prev) != nil {
			return j.finish(t, "blocked", "Another proposal for this specialist is already pending.")
		}
	}
	j.Hire = h
	return j.finish(t, "blocked", "Dawn proposed a virtual specialist for this task.")
}

// Only this explicit owner action can create a proposed specialist. The
// server retrieves the exact reviewed profile from the original private run.
// Creation, transfer, receipt and normal assignment scheduling commit together.
func (s *Service) GuildHire(p Principal, x GuildHireAction) (*GuildJob, error) {
	if !hiringOwner(p) {
		return nil, Forbidden()
	}
	if x.ID == "" || x.Version <= 0 || x.RecordVersion <= 0 || (x.Action != "approve" && x.Action != "decline") {
		return nil, Bad("Review the current hiring proposal and approve or decline it.")
	}
	answer := "Approved and assigned"
	if x.Action == "decline" {
		answer = "Declined"
	}
	var j *GuildJob
	err := s.Store.Write(p, func(t *Tx) error {
		var e error
		j, e = get[GuildJob](t, guildRun, x.ID)
		if e != nil || j.Owner != p.ID || j.Kind != "task" || j.workerRole() != "dawn" {
			return Missing()
		}
		if j.Hire == nil || j.SourceVersion != x.RecordVersion || !t.canRecord(p, j.RecordID, true) || t.hasFieldRestrictions(p) {
			return Conflict()
		}
		if receipt := j.Decision; receipt != nil {
			if receipt.Version != x.Version || receipt.Answer != answer {
				return Conflict()
			}
			return nil
		}
		if j.Version != x.Version {
			return Conflict()
		}
		prompt := t.pendingDecision(p, j)
		latest := decisionCandidates(all[GuildJob](t, guildRun))[decisionAssignment{j.RecordID, j.AgentID}]
		if prompt == nil || latest == nil || latest.ID != j.ID {
			return Conflict()
		}
		j.Decision = &guildDecisionReply{GuildDecisionPrompt: *prompt, ID: j.ID, Version: j.Version, FollowupID: j.ID,
			RecordVersion: j.SourceVersion, Answer: answer, AskedAt: j.UpdatedAt, AnsweredAt: Now()}
		if x.Action == "decline" {
			j.State, j.Text = "declined", "Virtual hire declined. The assignment is unchanged."
			return t.put(guildRun, j)
		}
		id := ID()
		if e = t.writeAs(p, func(tx *Tx) error {
			if err := newTeammate(tx, id, j.Hire.Name, j.Hire.Role); err != nil {
				return err
			}
			tx.event("resource.saved", id, j.Hire.Name, nil)
			return nil
		}); e != nil {
			return e
		}
		j.HandoffTargets = []string{id}
		if e = j.apply(t, p, "handoff", id, "Assigned to the approved virtual specialist.", false); e != nil {
			return e
		}
		if j.State != "handed_off" {
			return Conflict()
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return j, nil
}
