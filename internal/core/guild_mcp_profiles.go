package core

import (
	"sort"
	"strings"
)

func (t *Tx) profileResource(p Principal, id string) (*Resource, error) {
	r, err := get[Resource](t, "resource", id)
	if err != nil || r.Archived || r.Kind != "agent" || !t.canEntity(p, "resource", mustJSON(r), false) {
		return nil, Bad("Choose an available virtual agent.")
	}
	return r, nil
}

func (a *GuildPrivate) profile(id string) (GuildProfile, bool) {
	for _, profile := range a.Profiles {
		if profile.ResourceID == id {
			return profile, true
		}
	}
	return GuildProfile{ResourceID: id}, false
}

// Browser and MCP saves share the profile limits and model validation.
func (a *GuildPrivate) saveProfile(profile GuildProfile) error {
	if len(profile.Instructions) > 12000 || strings.ContainsRune(profile.Instructions, 0) {
		return Bad("Use up to 12,000 bytes of instructions without null characters.")
	}
	found := false
	for i, v := range a.Profiles {
		if v.ResourceID == profile.ResourceID {
			a.Profiles[i] = profile
			found = true
		}
	}
	if !found {
		a.Profiles = append(a.Profiles, profile)
	}
	_, _, _, err := a.resolve(profile.ResourceID, "", "")
	return err
}

type guildMCPProfileReceipt struct {
	ResourceID string `json:"resourceId"`
	Configured bool   `json:"configured"`
	Version    string `json:"version"`
}

// The list contains no prompt bodies. Only a detail request for an individual
// visible agent can return that member's instructions, including an empty one.
type guildMCPProfile struct {
	guildMCPProfileReceipt
	Name         string  `json:"name"`
	Role         string  `json:"role,omitempty"`
	Model        string  `json:"model,omitempty"`
	Effort       string  `json:"effort,omitempty"`
	Instructions *string `json:"instructions,omitempty"`
}

func (profile GuildProfile) receipt(p Principal, r *Resource, configured bool) guildMCPProfileReceipt {
	// GuildPrivate.Version also changes on heartbeats and unrelated edits.
	// Bind this version to the member, the agent and its private settings.
	version := HashToken(string(mustJSON([]any{p.TenantID, p.ID, r.Version, configured, profile})))
	return guildMCPProfileReceipt{ResourceID: r.ID, Configured: configured, Version: version}
}

func (a *GuildPrivate) mcpProfile(p Principal, r *Resource, detail bool) guildMCPProfile {
	profile, configured := a.profile(r.ID)
	row := guildMCPProfile{guildMCPProfileReceipt: profile.receipt(p, r, configured),
		Name: r.Name, Role: r.Role, Model: profile.Model, Effort: profile.Effort}
	if detail {
		row.Instructions = &profile.Instructions
	}
	return row
}

func (s *Service) allowsMCPProfiles(p Principal) bool {
	return p.TenantID != "" && p.TenantID == s.TenantID && p.GuildMCPProfilesAllowed()
}

func (s *Service) GuildMCPProfiles(p Principal) (any, error) {
	if !s.allowsMCPProfiles(p) {
		return nil, Forbidden()
	}
	rows := []guildMCPProfile{}
	err := s.Store.ReadAs(p, func(t *Tx) error {
		a := t.personal(p.ID)
		for _, r := range all[Resource](t, "resource") {
			if r.Kind == "agent" && !r.Archived {
				rows = append(rows, a.mcpProfile(p, r, false))
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ResourceID < rows[j].ResourceID })
	return rows, nil
}

func (s *Service) GuildMCPProfile(p Principal, resourceID string) (any, error) {
	if !s.allowsMCPProfiles(p) {
		return nil, Forbidden()
	}
	var row guildMCPProfile
	err := s.Store.ReadAs(p, func(t *Tx) error {
		r, err := t.profileResource(p, resourceID)
		if err != nil {
			return err
		}
		row = t.personal(p.ID).mcpProfile(p, r, true)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return row, nil
}

// Instructions must be supplied. An explicit empty string clears the prompt.
type GuildMCPProfileUpdate struct {
	ResourceID   string  `json:"resourceId"`
	Version      string  `json:"version"`
	Instructions *string `json:"instructions"`
}

func (s *Service) SaveGuildMCPProfile(p Principal, resourceID, version, instructions string) (any, error) {
	receipts, err := s.saveMCPProfiles(p, []GuildMCPProfileUpdate{{resourceID, version, &instructions}})
	if err != nil {
		return nil, err
	}
	return receipts[0], nil
}

func (s *Service) SaveGuildMCPProfiles(p Principal, updates []GuildMCPProfileUpdate) (any, error) {
	receipts, err := s.saveMCPProfiles(p, updates)
	if err != nil {
		return nil, err
	}
	return receipts, nil
}

// Store.Write rechecks the run lease and member under the same lock as
// every resource and profile version. Commit the private row only once.
func (s *Service) saveMCPProfiles(p Principal, updates []GuildMCPProfileUpdate) ([]guildMCPProfileReceipt, error) {
	if !s.allowsMCPProfiles(p) {
		return nil, Forbidden()
	}
	if len(updates) == 0 || len(updates) > 32 {
		return nil, Bad("Supply 1 to 32 profile updates.")
	}
	receipts := make([]guildMCPProfileReceipt, 0, len(updates))
	err := s.Store.Write(p, func(t *Tx) error {
		a := t.personal(p.ID)
		seen := map[string]bool{}
		for _, update := range updates {
			if seen[update.ResourceID] || update.Instructions == nil || update.Version == "" {
				return Bad("Supply each agent once with its version and instructions.")
			}
			seen[update.ResourceID] = true
			r, err := t.profileResource(p, update.ResourceID)
			if err != nil {
				return err
			}
			profile, configured := a.profile(r.ID)
			if profile.receipt(p, r, configured).Version != update.Version {
				return Conflict()
			}
			// Do not invalidate existing conversations merely because the
			// gateway was upgraded or a specialist profile changed.
			if r.ID == "dawn" && profile.Instructions != *update.Instructions {
				a.DawnProfileGeneration = ID()
			}
			profile.Instructions = *update.Instructions
			if err := a.saveProfile(profile); err != nil {
				return err
			}
			receipts = append(receipts, profile.receipt(p, r, true))
		}
		// Keep the live chat selected through its final receipt. chatContext
		// starts a fresh model context when Dawn's instructions change.
		return t.put(guildPrivate, a)
	})
	if err != nil {
		return nil, err
	}
	return receipts, nil
}
