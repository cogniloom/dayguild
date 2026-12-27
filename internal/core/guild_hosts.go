package core

import (
	"sort"
	"time"
)

// GuildInstallation is advisory metadata from a personal worker. Its random
// profile ID is never used to authenticate a claim or grant access to work.
type GuildInstallation struct {
	ID       string `json:"id"`
	Platform string `json:"platform"`
	Version  string `json:"version"`
}

type connectHost struct {
	GuildInstallation
	Pairing  int   `json:"pairing,omitempty"` // 1-based authenticated slot, zero on old reports
	LastSeen int64 `json:"lastSeen"`
}

type GuildHost struct {
	connectHost
	MemberID string `json:"memberId"`
	Member   string `json:"member"`
	Online   bool   `json:"online"`
}

func (a *GuildPrivate) observeHost(report GuildInstallation, now int64) (bool, error) {
	if a.Config.Mode != "byos" {
		return false, nil
	}
	changed := false
	if len(a.Runners) > 0 && now-a.Runners[a.runner].Seen >= 15 {
		a.Runners[a.runner].Seen = now
		changed = true
	}
	if report.ID == "" {
		return changed, nil
	}
	pairing := a.runner + 1
	current := connectHost{GuildInstallation: report, Pairing: pairing, LastSeen: now}
	for i, host := range a.Hosts {
		if host.ID == report.ID && (host.Pairing == 0 || host.Pairing == pairing) {
			if host.Pairing == pairing && host.GuildInstallation == report && now-host.LastSeen < 15 {
				return changed, nil
			}
			a.Hosts[i] = current
			return true, nil
		}
	}
	// Bound storage controlled by one bearer without truncating the Guild
	// inventory or evicting any existing profile on a burst of new IDs.
	if len(a.Hosts) >= 256 {
		// Workers treat other 4xx responses as a revoked pairing.
		return false, &Problem{429, "Too many installation IDs for this pairing."}
	}
	a.Hosts = append(a.Hosts, current)
	return true, nil
}

// An existing long poll keeps its place. A second installation can still
// report presence without changing the worker's grants or taking a lease.
func (s *Service) ObserveGuildHost(id, token string, report GuildInstallation) error {
	return s.Store.Write(Principal{}, func(t *Tx) error {
		a, err := t.worker(id, token)
		if err != nil || a.Config.Mode != "byos" {
			return Forbidden()
		}
		now := time.Now().Unix()
		changed, err := a.observeHost(report, now)
		if err != nil || !changed {
			return err
		}
		a.Seen = now
		t.silent = true
		return t.put(guildPrivate, a)
	})
}

// GuildHosts projects only inventory fields, even for the Guild owner.
// Do not use the bounded job history or require the viewer to be paired.
func (s *Service) GuildHosts(p Principal) ([]GuildHost, error) {
	out := []GuildHost{}
	if p.ID == "" || p.TokenID != "" || p.TenantID != s.TenantID {
		return nil, Forbidden()
	}
	err := s.Store.Read(func(t *Tx) error {
		if err := t.validatePrincipal(p); err != nil {
			return err
		}
		viewer, err := get[User](t, "user", p.ID)
		if err != nil || !activeUser(viewer) {
			return Forbidden()
		}
		users := []*User{viewer}
		if viewer.Role == "admin" && p.IsAdmin() {
			users = all[User](t, "user")
		}
		now := time.Now().Unix()
		for _, u := range users {
			if !activeUser(u) {
				continue
			}
			// Skip private conversations, credentials and model catalogs.
			a, err := get[struct {
				Config struct {
					Paired bool
					Mode   string
				}
				Runners []struct{ Seen int64 }
				Hosts   []connectHost
				Seen    int64
			}](t, guildPrivate, u.ID)
			if err != nil || !a.Config.Paired || a.Config.Mode != "byos" {
				continue
			}
			hosts := a.Hosts
			// A single legacy pairing has only the member timestamp. Never
			// copy that shared timestamp to multiple pre-upgrade runners.
			if len(a.Runners) == 0 {
				a.Runners = append(a.Runners, struct{ Seen int64 }{a.Seen})
			}
			reported := make(map[int]bool)
			unassigned := 0
			for _, h := range hosts {
				if h.Pairing == 0 {
					unassigned++
				} else {
					reported[h.Pairing] = true
				}
			}
			for slot, r := range a.Runners {
				if reported[slot+1] {
					continue
				}
				// Old installation rows acquire their slot on the next claim.
				// Avoid counting them twice while waiting for that first report.
				if unassigned > 0 && (r.Seen == 0 || len(a.Runners) == 1) {
					unassigned--
					continue
				}
				hosts = append(hosts, connectHost{Pairing: slot + 1, LastSeen: r.Seen})
			}
			for _, h := range hosts {
				out = append(out, GuildHost{h, u.ID, u.Name, h.LastSeen > now-45})
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Member != b.Member {
			return a.Member < b.Member
		}
		if a.MemberID != b.MemberID {
			return a.MemberID < b.MemberID
		}
		if a.Pairing != b.Pairing {
			return a.Pairing < b.Pairing
		}
		return a.ID < b.ID
	})
	return out, nil
}
