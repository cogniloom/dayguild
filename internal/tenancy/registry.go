package tenancy

import (
	"encoding/json"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"os"
	"path/filepath"
)

// The deployment registry stores explicit links, not shared passwords. No email
// matching, tenant role inheritance or automatic linking is performed.
type member struct {
	Tenant   string `json:"tenant"`
	User     string `json:"user"`
	Version  int64  `json:"version"`
	Identity string `json:"identity"`
}

type registry struct{ db *sqlite.DB }

func openRegistry(path string) (*registry, error) {
	db, e := sqlite.Open(path)
	if e != nil {
		return nil, e
	}
	e = db.Transaction(func(c *sqlite.Conn) error {
		for _, q := range []string{
			`CREATE TABLE IF NOT EXISTS registry_meta (key TEXT PRIMARY KEY,value TEXT NOT NULL)`,
			`INSERT OR IGNORE INTO registry_meta VALUES('schema','1')`,
			`CREATE TABLE IF NOT EXISTS identity_members (tenant TEXT NOT NULL,user_id TEXT NOT NULL,version INTEGER NOT NULL,identity_id TEXT NOT NULL,PRIMARY KEY(tenant,user_id))`,
			`CREATE INDEX IF NOT EXISTS identity_group ON identity_members(identity_id)`,
			`CREATE TABLE IF NOT EXISTS managed_tenants (id TEXT PRIMARY KEY,json TEXT NOT NULL,request_id TEXT NOT NULL UNIQUE,owner_tenant TEXT NOT NULL,owner_user TEXT NOT NULL,state TEXT NOT NULL)`,
			`CREATE TABLE IF NOT EXISTS registry_audit (id INTEGER PRIMARY KEY,at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,actor_tenant TEXT NOT NULL,actor_user TEXT NOT NULL,event TEXT NOT NULL,target TEXT NOT NULL)`,
		} {
			if e := c.Exec(q); e != nil {
				return e
			}
		}
		rows, e := c.Query(`SELECT value FROM registry_meta WHERE key='schema'`)
		if e != nil {
			return e
		}
		if len(rows) != 1 || rows[0]["value"] != "1" {
			return fmt.Errorf("unsupported workspace registry schema")
		}
		return nil
	})
	if e != nil {
		db.Close()
		return nil, e
	}
	return &registry{db: db}, nil
}

func membership(c *sqlite.Conn, tenant, user string) (member, error) {
	r, e := c.Query(`SELECT tenant,user_id,version,identity_id FROM identity_members WHERE tenant=? AND user_id=?`, tenant, user)
	if e != nil {
		return member{}, e
	}
	if len(r) == 0 {
		return member{}, nil
	}
	return member{r[0]["tenant"].(string), r[0]["user_id"].(string), r[0]["version"].(int64), r[0]["identity_id"].(string)}, nil
}
func (db *registry) group(who member) ([]member, error) {
	out := []member{}
	e := db.db.With(func(c *sqlite.Conn) error {
		m, e := membership(c, who.Tenant, who.User)
		if e != nil {
			return e
		}
		if m.Version != who.Version {
			return nil
		}
		rows, e := c.Query(`SELECT tenant,user_id,version,identity_id FROM identity_members WHERE identity_id=? ORDER BY tenant,user_id`, m.Identity)
		if e != nil {
			return e
		}
		for _, r := range rows {
			out = append(out, member{r["tenant"].(string), r["user_id"].(string), r["version"].(int64), r["identity_id"].(string)})
		}
		return nil
	})
	return out, e
}
func (db *registry) linked(a, b member, identity string) bool {
	valid := false
	e := db.db.With(func(c *sqlite.Conn) error {
		x, e := membership(c, a.Tenant, a.User)
		if e != nil {
			return e
		}
		y, e := membership(c, b.Tenant, b.User)
		if e != nil {
			return e
		}
		valid = x.Version == a.Version && y.Version == b.Version && x.Identity != "" && x.Identity == y.Identity && (identity == "" || x.Identity == identity)
		return nil
	})
	return e == nil && valid
}
func (db *registry) link(a, b member) (string, error) {
	identity := ""
	e := db.db.Transaction(func(c *sqlite.Conn) error {
		if a.Tenant == b.Tenant {
			return core.Bad("Two identities in the same workspace cannot be linked.")
		}
		// A credential change invalidates the old membership's proof. Re-linking
		// requires fresh proofs and must not inherit that old identity cluster.
		for _, m := range []member{a, b} {
			if e := c.Exec(`DELETE FROM identity_members WHERE tenant=? AND user_id=? AND version<>?`, m.Tenant, m.User, m.Version); e != nil {
				return e
			}
		}
		x, e := membership(c, a.Tenant, a.User)
		if e != nil {
			return e
		}
		y, e := membership(c, b.Tenant, b.User)
		if e != nil {
			return e
		}
		identity = x.Identity
		if identity == "" {
			identity = core.Secret()[:32]
		}
		// Each shared identity has at most one local account in each workspace.
		rows, e := c.Query(`SELECT tenant,COUNT(DISTINCT user_id) AS n FROM identity_members WHERE identity_id IN (?,?) GROUP BY tenant`, identity, y.Identity)
		if e != nil {
			return e
		}
		for _, r := range rows {
			if r["n"].(int64) > 1 {
				return core.Bad("These linked identities already contain different accounts in one workspace. Unlink those accounts first.")
			}
		}
		for _, m := range []member{a, b} {
			rows, e := c.Query(`SELECT user_id FROM identity_members WHERE tenant=? AND identity_id IN (?,?)`, m.Tenant, identity, y.Identity)
			if e != nil {
				return e
			}
			for _, r := range rows {
				if r["user_id"] != m.User {
					return core.Bad("A different account in this workspace is already linked.")
				}
			}
		}
		count, e := c.Query(`SELECT COUNT(*) AS n FROM identity_members`)
		if e != nil {
			return e
		}
		if count[0]["n"].(int64) >= 10000 {
			return core.Bad("Identity link capacity reached.")
		}
		if y.Identity != "" && y.Identity != identity {
			if e := c.Exec(`UPDATE identity_members SET identity_id=? WHERE identity_id=?`, identity, y.Identity); e != nil {
				return e
			}
		}
		for _, m := range []member{a, b} {
			if e := c.Exec(`INSERT INTO identity_members(tenant,user_id,version,identity_id) VALUES(?,?,?,?) ON CONFLICT(tenant,user_id) DO UPDATE SET version=excluded.version,identity_id=excluded.identity_id`, m.Tenant, m.User, m.Version, identity); e != nil {
				return e
			}
		}
		return c.Exec(`INSERT INTO registry_audit(actor_tenant,actor_user,event,target) VALUES(?,?,?,?)`, a.Tenant, a.User, "identity.linked", b.Tenant)
	})
	return identity, e
}
func (db *registry) unlink(a, b member) error {
	return db.db.Transaction(func(c *sqlite.Conn) error {
		x, e := membership(c, a.Tenant, a.User)
		if e != nil {
			return e
		}
		y, e := membership(c, b.Tenant, b.User)
		if e != nil {
			return e
		}
		if x.Version != a.Version || x.Identity == "" || x.Identity != y.Identity {
			return core.Forbidden()
		}
		if e := c.Exec(`DELETE FROM identity_members WHERE tenant=? AND user_id=?`, b.Tenant, b.User); e != nil {
			return e
		}
		return c.Exec(`INSERT INTO registry_audit(actor_tenant,actor_user,event,target) VALUES(?,?,?,?)`, a.Tenant, a.User, "identity.unlinked", b.Tenant)
	})
}
func (db *registry) managed() ([]Tenant, error) {
	out := []Tenant{}
	e := db.db.With(func(c *sqlite.Conn) error {
		rows, e := c.Query(`SELECT json FROM managed_tenants WHERE state='active' ORDER BY id`)
		if e != nil {
			return e
		}
		for _, r := range rows {
			var t Tenant
			if e := json.Unmarshal([]byte(r["json"].(string)), &t); e != nil {
				return e
			}
			out = append(out, t)
		}
		return nil
	})
	return out, e
}

// RevokeTenantLinks is an offline restore guard. It must run before installing
// restored credentials. Other workspaces keep their data and local sessions.
func RevokeTenantLinks(c Config, id string) error {
	path := filepath.Join(c.DataRoot, "workspace-registry.db")
	if _, e := os.Stat(path); os.IsNotExist(e) {
		return nil
	} else if e != nil {
		return e
	}
	r, e := openRegistry(path)
	if e != nil {
		return e
	}
	defer r.db.Close()
	return r.db.Transaction(func(conn *sqlite.Conn) error {
		if e := conn.Exec(`DELETE FROM identity_members WHERE tenant=?`, id); e != nil {
			return e
		}
		return conn.Exec(`INSERT INTO registry_audit(actor_tenant,actor_user,event,target) VALUES('deployment','operator','tenant.restore.links-revoked',?)`, id)
	})
}
