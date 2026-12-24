package tenancy

import (
	"encoding/json"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

type provisionRequest struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Password  string `json:"password"`
	RequestID string `json:"requestId"`
}

func (rt *Runtime) mayProvision(inst *instance, p core.Principal) bool {
	policy := rt.config.Provisioning
	if policy == nil || p.Role != "admin" || p.LinkedSession {
		return false
	}
	for _, id := range policy.CreatorTenants {
		if inst.tenant.ID == id {
			return true
		}
	}
	return false
}
func (rt *Runtime) provisionPolicy(inst *instance, p core.Principal) any {
	if !rt.mayProvision(inst, p) {
		return map[string]bool{"enabled": false}
	}
	policy := rt.config.Provisioning
	return map[string]any{"enabled": true, "domain": policy.Domain, "scheme": policy.Scheme, "port": policy.Port, "maxTenants": policy.MaxTenants}
}
func (rt *Runtime) provision(inst *instance, p core.Principal, session *core.BrowserSession, a provisionRequest) (any, error) {
	if !rt.mayProvision(inst, p) {
		return nil, core.Forbidden()
	}
	if e := freshLocal(p, session); e != nil {
		return nil, e
	}
	if !slug.MatchString(a.ID) || strings.HasSuffix(a.ID, "-") || a.ID == "default" || strings.TrimSpace(a.Name) != a.Name || a.Name == "" || len(a.Name) > 120 || len(a.RequestID) < 16 || len(a.RequestID) > 128 || len(a.Password) < 16 || len(a.Password) > 1024 {
		return nil, core.Bad("Provide a workspace ID, name, new local password (16–1024 characters) and a unique request ID.")
	}
	// Serializes provisioning, not ordinary tenant reads or writes. Independent
	// origin routing continues while a new database/password hash is initialized.
	rt.provisionMu.Lock()
	defer rt.provisionMu.Unlock()
	if _, _, e := inst.service.BrowserProof(p.SessionID); e != nil {
		return nil, e
	}
	key := core.HashToken(inst.tenant.ID + "/" + p.ID + "/" + a.RequestID)
	var previous *Tenant
	e := rt.registry.db.With(func(c *sqlite.Conn) error {
		rows, e := c.Query(`SELECT json,state FROM managed_tenants WHERE request_id=?`, key)
		if e != nil {
			return e
		}
		if len(rows) == 0 {
			return nil
		}
		var t Tenant
		if e = json.Unmarshal([]byte(rows[0]["json"].(string)), &t); e != nil {
			return e
		}
		if t.ID != a.ID || t.Name != a.Name {
			return &core.Problem{Status: 409, Message: "This request ID was already used for different workspace details."}
		}
		if rows[0]["state"] != "active" {
			return &core.Problem{Status: 409, Message: "Workspace provisioning was interrupted. The operator must inspect the reserved workspace before retrying."}
		}
		previous = &t
		return nil
	})
	if e != nil {
		return nil, e
	}
	if previous != nil {
		target := rt.byID(previous.ID)
		if target == nil {
			return nil, core.Bad("Restart this deployment to load the completed workspace.")
		}
		tp, version, e := target.service.LocalIdentity("admin")
		if e != nil || !rt.registry.linked(actorMember(inst, p), member{Tenant: target.tenant.ID, User: tp.ID, Version: version}, "") {
			return nil, core.Forbidden()
		}
		return map[string]any{"workspace": info(target, tp, false), "replayed": true}, nil
	}
	rt.mu.RLock()
	exists := rt.ids[a.ID] != nil
	count := len(rt.ids)
	stopping := rt.stopping
	rt.mu.RUnlock()
	if stopping {
		return nil, core.Bad("The server is stopping; no workspace was created.")
	}
	if exists {
		return nil, &core.Problem{Status: 409, Message: "That workspace ID is already reserved."}
	}
	if count >= rt.config.Provisioning.MaxTenants {
		return nil, core.Bad("Configured tenant limit reached.")
	}
	t := Tenant{ID: a.ID, Name: a.Name, PublicURL: rt.config.Provisioning.URL(a.ID), AdminEmail: p.Email, AdminName: p.Name, DataDir: filepath.Join(rt.config.DataRoot, "tenants", a.ID)}
	c := Config{Version: 1, Tenants: []Tenant{t}}
	if _, e := c.normalise("", rt.config.DataRoot); e != nil {
		return nil, e
	}
	u, _ := url.Parse(t.PublicURL)
	rt.mu.RLock()
	for _, i := range rt.ids {
		v, _ := url.Parse(i.tenant.PublicURL)
		if strings.EqualFold(v.Hostname(), u.Hostname()) {
			exists = true
		}
	}
	rt.mu.RUnlock()
	if exists {
		return nil, &core.Problem{Status: 409, Message: "That workspace hostname is already reserved."}
	}
	encoded, e := json.Marshal(t)
	if e != nil {
		return nil, e
	}
	e = rt.registry.db.Transaction(func(c *sqlite.Conn) error {
		n, e := c.Query(`SELECT COUNT(*) AS n FROM managed_tenants`)
		if e != nil {
			return e
		}
		if n[0]["n"].(int64) >= 128 {
			return core.Bad("Tenant registry limit reached.")
		}
		rows, e := c.Query(`SELECT id FROM managed_tenants WHERE id=?`, t.ID)
		if e != nil {
			return e
		}
		if len(rows) > 0 {
			return &core.Problem{Status: 409, Message: "That workspace ID is already reserved."}
		}
		return c.Exec(`INSERT INTO managed_tenants(id,json,request_id,owner_tenant,owner_user,state) VALUES(?,?,?,?,?,'provisioning')`, t.ID, string(encoded), key, inst.tenant.ID, p.ID)
	})
	if e != nil {
		return nil, e
	}
	created, committed, linked := false, false, false
	var target *instance
	defer func() {
		if !committed {
			if target != nil {
				target.close()
			}
			if created {
				_ = os.RemoveAll(t.DataDir)
			}
			_ = rt.registry.db.Transaction(func(c *sqlite.Conn) error {
				if e := func() error {
					if linked {
						return c.Exec(`DELETE FROM identity_members WHERE tenant=?`, t.ID)
					}
					return nil
				}(); e != nil {
					return e
				}
				return c.Exec(`DELETE FROM managed_tenants WHERE id=? AND request_id=?`, t.ID, key)
			})
		}
	}()
	parent := filepath.Dir(t.DataDir)
	if e = os.MkdirAll(parent, 0700); e != nil {
		return nil, e
	}
	if info, e := os.Lstat(parent); e != nil || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("tenant data parent must not be a symlink")
	}
	if e = os.Mkdir(t.DataDir, 0700); e != nil {
		return nil, core.Bad("A data directory already exists or could not be reserved. Existing data was not touched.")
	}
	created = true
	target, e = rt.openInstance(t, a.Password)
	a.Password = ""
	if e != nil {
		return nil, e
	}
	tp, version, e := target.service.LocalIdentity("admin")
	if e != nil {
		return nil, e
	}
	if _, _, e = inst.service.BrowserProof(p.SessionID); e != nil {
		return nil, e
	}
	if _, e = rt.registry.link(actorMember(inst, p), member{Tenant: t.ID, User: tp.ID, Version: version}); e != nil {
		return nil, e
	}
	linked = true
	e = rt.registry.db.Transaction(func(c *sqlite.Conn) error {
		if e := c.Exec(`UPDATE managed_tenants SET state='active' WHERE id=? AND request_id=?`, t.ID, key); e != nil {
			return e
		}
		return c.Exec(`INSERT INTO registry_audit(actor_tenant,actor_user,event,target) VALUES(?,?,?,?)`, inst.tenant.ID, p.ID, "tenant.created", t.ID)
	})
	if e != nil {
		return nil, e
	}
	rt.mu.Lock()
	if rt.stopping {
		rt.mu.Unlock()
		return nil, core.Bad("The server stopped before workspace activation. Retry after restart.")
	}
	rt.hosts[u.Host] = target
	rt.ids[t.ID] = target
	rt.startWorkers(target)
	rt.mu.Unlock()
	committed = true
	return map[string]any{"workspace": info(target, tp, false), "replayed": false}, nil
}
