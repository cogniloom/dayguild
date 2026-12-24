package githubapp

import (
	"context"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"time"
)

// Cached repository data is released only under a recently verified access lease.
// Local denies and signed uninstall/removal webhooks take effect immediately.
// This is an upper bound for missed webhook detection, not instant revocation.
const accessLease = 30 * time.Minute

func (s *Service) accessCurrent(r Repository, i Installation) bool {
	threshold := s.now().Add(-accessLease).Unix()
	return r.Active && i.Active && r.CheckedAt > threshold && i.CheckedAt > threshold
}
func installationAllows(i Installation, action string) bool {
	requirements := map[string][]string{
		"issues.read": {"issues"}, "issues.write": {"issues"}, "pulls.read": {"pull_requests"}, "pulls.write": {"pull_requests"}, "pulls.merge": {"contents"},
		"actions.read": {"actions", "checks", "statuses"}, "actions.run": {"actions"}, "actions.cancel": {"actions"}, "code.read": {"contents"}, "deployments.read": {"deployments"}, "security.read": {"security_events", "vulnerability_alerts"},
	}
	level := "read"
	if !isReadAction(action) {
		level = "write"
	}
	for _, permission := range requirements[action] {
		v := i.Permissions[permission]
		if v != "write" && (v != "read" || level == "write") {
			return false
		}
	}
	return true
}
func (s *Service) revokeInstallation(id int64) error {
	e := s.store.db.Transaction(func(c *sqlite.Conn) error {
		inst, e := load[Installation](s.store, c, "installation", fmt.Sprint(id))
		if e != nil {
			return e
		}
		inst.Active = false
		if e = s.store.put(c, "installation", fmt.Sprint(id), inst); e != nil {
			return e
		}
		repos, e := list[Repository](s.store, c, "repo")
		if e != nil {
			return e
		}
		for _, r := range repos {
			if r.InstallationID != id {
				continue
			}
			r.Active = false
			if e = s.store.put(c, "repo", fmt.Sprint(r.ID), r); e != nil {
				return e
			}
			if e = s.store.deleteRepoData(c, r.ID); e != nil {
				return e
			}
		}
		return s.store.event(c, Event{Type: "strata", Action: "installation.revoked", Title: "GitHub installation access revoked during verification", At: s.timestamp()})
	})
	s.client.invalidate()
	return e
}
func (s *Service) revokeRepo(id int64) error {
	e := s.store.db.Transaction(func(c *sqlite.Conn) error {
		r, e := s.store.repo(c, id)
		if e != nil {
			return e
		}
		r.Active = false
		if e = s.store.put(c, "repo", fmt.Sprint(id), r); e != nil {
			return e
		}
		return s.store.deleteRepoData(c, id)
	})
	s.client.invalidate()
	return e
}

// VerifyAccess revalidates installation grants and each selected repository using
// metadata-only tokens. Transient failures never extend access leases.
func (s *Service) VerifyAccess(ctx context.Context) error {
	app, e := s.store.App()
	if core.StatusOf(e) == 404 {
		return nil
	}
	if e != nil {
		return e
	}
	var installations []Installation
	if e = s.store.db.With(func(c *sqlite.Conn) error {
		var e error
		installations, e = list[Installation](s.store, c, "installation")
		return e
	}); e != nil {
		return e
	}
	var firstError error
	for _, i := range installations {
		if !i.Active {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		b, _, err := s.client.appRequest(ctx, "GET", fmt.Sprintf("/app/installations/%d", i.ID), nil)
		if err != nil {
			if api, ok := err.(*APIError); ok && (api.Status == 404 || api.Status == 401) {
				if e = s.revokeInstallation(i.ID); e != nil {
					return e
				}
			}
			if firstError == nil {
				firstError = err
			}
			continue
		}
		v := obj(b)
		if num(v["id"]) != i.ID || num(v["app_id"]) != app.ID || v["suspended_at"] != nil {
			if e = s.revokeInstallation(i.ID); e != nil {
				return e
			}
			continue
		}
		i.Permissions = map[string]string{}
		for k, val := range m(v["permissions"]) {
			i.Permissions[k] = str(val)
		}
		i.CheckedAt = s.now().Unix()
		var repos []Repository
		e = s.store.db.Transaction(func(c *sqlite.Conn) error {
			old, e := load[Installation](s.store, c, "installation", fmt.Sprint(i.ID))
			if e != nil {
				return e
			}
			if !old.Active || old.AccessVersion != i.AccessVersion {
				return nil
			}
			if e = s.store.put(c, "installation", fmt.Sprint(i.ID), i); e != nil {
				return e
			}
			repos, e = list[Repository](s.store, c, "repo")
			return e
		})
		if e != nil {
			return e
		}
		for _, r := range repos {
			if !r.Active || r.InstallationID != i.ID {
				continue
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			b, _, err = s.client.request(ctx, r, "GET", "/installation/repositories?per_page=100", "metadata", "read", nil)
			if err != nil {
				if api, ok := err.(*APIError); ok && api.RetryAt.IsZero() && (api.Status == 403 || api.Status == 404 || api.Status == 301 || api.Status == 302 || api.Status == 422) {
					if e = s.revokeRepo(r.ID); e != nil {
						return e
					}
				}
				if firstError == nil {
					firstError = err
				}
				continue
			}
			// The installation token is restricted to this repository ID. The
			// documented installation listing remains valid across repository renames.
			var metadata map[string]any
			for _, value := range arr(obj(b)["repositories"]) {
				candidate := m(value)
				if num(candidate["id"]) == r.ID {
					metadata = candidate
					break
				}
			}
			updated, err := repositoryFrom(metadata, i.ID)
			if err != nil || updated.ID != r.ID {
				if e = s.revokeRepo(r.ID); e != nil {
					return e
				}
				continue
			}
			e = s.store.db.Transaction(func(c *sqlite.Conn) error {
				current, e := s.store.repo(c, r.ID)
				if e != nil {
					return e
				}
				inst, e := load[Installation](s.store, c, "installation", fmt.Sprint(i.ID))
				if e != nil {
					return e
				}
				if !current.Active || !inst.Active || current.InstallationID != i.ID || current.AccessVersion != r.AccessVersion || inst.AccessVersion != i.AccessVersion {
					return nil
				}
				updated.AccessVersion = current.AccessVersion
				updated.BaseIDs = current.BaseIDs
				updated.Attributes = current.Attributes
				updated.LastSync = current.LastSync
				updated.CheckedAt = s.now().Unix()
				if e = s.store.put(c, "repo", fmt.Sprint(r.ID), updated); e != nil {
					return e
				}
				if current.CheckedAt == 0 || current.FullName != updated.FullName {
					if e = c.Exec(`DELETE FROM gh_queue WHERE tenant=? AND repo=?`, s.store.tenant, r.ID); e != nil {
						return e
					}
					return s.enqueueAll(c, updated)
				}
				return nil
			})
			if e != nil {
				return e
			}
		}
	}
	return firstError
}
