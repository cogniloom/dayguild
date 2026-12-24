package githubapp

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"strings"
)

type Store struct {
	db     *sqlite.DB
	tenant string
	aead   cipher.AEAD
}

func NewStore(path, tenant string, key []byte) (*Store, error) {
	return openStore(path, tenant, key, nil)
}
func openStore(path, tenant string, key, databaseKey []byte) (*Store, error) {
	if !ident.MatchString(tenant) {
		return nil, fmt.Errorf("invalid integration tenant ID")
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("integration encryption key must contain 32 bytes")
	}
	block, e := aes.NewCipher(key)
	if e != nil {
		return nil, e
	}
	aead, e := cipher.NewGCM(block)
	if e != nil {
		return nil, e
	}
	db, e := sqlite.OpenKey(path, databaseKey)
	if e != nil {
		return nil, e
	}
	s := &Store{db, tenant, aead}
	e = db.Transaction(func(c *sqlite.Conn) error {
		for _, q := range []string{
			`CREATE TABLE IF NOT EXISTS gh_meta (key TEXT PRIMARY KEY,value TEXT NOT NULL)`,
			`INSERT OR IGNORE INTO gh_meta VALUES('schema','1')`,
			`CREATE TABLE IF NOT EXISTS gh_documents (tenant TEXT NOT NULL,kind TEXT NOT NULL,id TEXT NOT NULL,json TEXT NOT NULL,PRIMARY KEY(tenant,kind,id))`,
			`CREATE TABLE IF NOT EXISTS gh_objects (tenant TEXT NOT NULL,repo INTEGER NOT NULL,kind TEXT NOT NULL,id TEXT NOT NULL,number INTEGER NOT NULL,title TEXT NOT NULL,state TEXT NOT NULL,updated TEXT NOT NULL,json TEXT NOT NULL,PRIMARY KEY(tenant,repo,kind,id))`,
			`CREATE INDEX IF NOT EXISTS gh_objects_query ON gh_objects(tenant,repo,kind,updated DESC,id)`,
			`CREATE TABLE IF NOT EXISTS gh_queue (tenant TEXT NOT NULL,id TEXT NOT NULL,repo INTEGER NOT NULL,state TEXT NOT NULL,due INTEGER NOT NULL,json TEXT NOT NULL,PRIMARY KEY(tenant,id))`,
			`CREATE INDEX IF NOT EXISTS gh_queue_ready ON gh_queue(tenant,state,due)`,
			`CREATE TABLE IF NOT EXISTS gh_deliveries (tenant TEXT NOT NULL,id TEXT NOT NULL,digest TEXT NOT NULL,event TEXT NOT NULL,at TEXT NOT NULL,PRIMARY KEY(tenant,id))`,
			`CREATE TABLE IF NOT EXISTS gh_events (tenant TEXT NOT NULL,id TEXT NOT NULL,repo INTEGER NOT NULL,at TEXT NOT NULL,json TEXT NOT NULL,PRIMARY KEY(tenant,id))`,
			`CREATE INDEX IF NOT EXISTS gh_events_read ON gh_events(tenant,repo,at DESC)`,
			`CREATE TABLE IF NOT EXISTS gh_requests (tenant TEXT NOT NULL,id TEXT NOT NULL,digest TEXT NOT NULL,state TEXT NOT NULL,result TEXT NOT NULL,PRIMARY KEY(tenant,id))`,
		} {
			if e := c.Exec(q); e != nil {
				return e
			}
		}
		if databaseKey != nil {
			fingerprint := fmt.Sprintf("%x", sha256.Sum256(key))
			if err := c.Exec(`INSERT OR IGNORE INTO gh_meta VALUES('integration_key',?)`, fingerprint); err != nil {
				return err
			}
			check, err := c.Query(`SELECT value FROM gh_meta WHERE key='integration_key'`)
			if err != nil {
				return err
			}
			if len(check) != 1 || check[0]["value"] != fingerprint {
				return fmt.Errorf("incorrect integration key")
			}
		}
		rows, e := c.Query(`SELECT value FROM gh_meta WHERE key='schema'`)
		if e != nil {
			return e
		}
		if len(rows) != 1 || rows[0]["value"] != "1" {
			return fmt.Errorf("unsupported GitHub database schema")
		}
		return nil
	})
	if e != nil {
		db.Close()
		return nil, e
	}
	return s, nil
}
func (s *Store) Close() error             { return s.db.Close() }
func (s *Store) Backup(path string) error { return s.db.Backup(path) }
func (s *Store) put(c *sqlite.Conn, kind, id string, v any) error {
	return c.Exec(`INSERT INTO gh_documents VALUES(?,?,?,?) ON CONFLICT(tenant,kind,id) DO UPDATE SET json=excluded.json`, s.tenant, kind, id, jsonText(v))
}
func (s *Store) raw(c *sqlite.Conn, kind, id string) ([]byte, error) {
	r, e := c.Query(`SELECT json FROM gh_documents WHERE tenant=? AND kind=? AND id=?`, s.tenant, kind, id)
	if e != nil {
		return nil, e
	}
	if len(r) == 0 {
		return nil, core.Missing()
	}
	return []byte(r[0]["json"].(string)), nil
}
func load[T any](s *Store, c *sqlite.Conn, kind, id string) (T, error) {
	var v T
	b, e := s.raw(c, kind, id)
	if e != nil {
		return v, e
	}
	e = json.Unmarshal(b, &v)
	return v, e
}
func list[T any](s *Store, c *sqlite.Conn, kind string) ([]T, error) {
	rows, e := c.Query(`SELECT json FROM gh_documents WHERE tenant=? AND kind=? ORDER BY id`, s.tenant, kind)
	if e != nil {
		return nil, e
	}
	out := []T{}
	for _, r := range rows {
		var v T
		if e = json.Unmarshal([]byte(r["json"].(string)), &v); e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, nil
}
func (s *Store) seal(kind, id string, b []byte) string {
	nonce := make([]byte, s.aead.NonceSize())
	if _, e := rand.Read(nonce); e != nil {
		panic(e)
	}
	v := s.aead.Seal(nonce, nonce, b, []byte(s.tenant+"/"+kind+"/"+id))
	return base64.RawStdEncoding.EncodeToString(v)
}
func (s *Store) open(kind, id, v string) ([]byte, error) {
	b, e := base64.RawStdEncoding.DecodeString(v)
	if e != nil || len(b) < s.aead.NonceSize() {
		return nil, fmt.Errorf("invalid encrypted integration secret")
	}
	return s.aead.Open(nil, b[:s.aead.NonceSize()], b[s.aead.NonceSize():], []byte(s.tenant+"/"+kind+"/"+id))
}
func (s *Store) SaveApp(a App) error {
	return s.db.Transaction(func(c *sqlite.Conn) error {
		return s.put(c, "secret", "app", s.seal("secret", "app", []byte(jsonText(a))))
	})
}
func (s *Store) App() (App, error) {
	var a App
	e := s.db.With(func(c *sqlite.Conn) error {
		v, e := load[string](s, c, "secret", "app")
		if e != nil {
			return e
		}
		b, e := s.open("secret", "app", v)
		if e != nil {
			return e
		}
		return json.Unmarshal(b, &a)
	})
	return a, e
}
func (s *Store) repo(c *sqlite.Conn, id int64) (Repository, error) {
	return load[Repository](s, c, "repo", fmt.Sprint(id))
}
func (s *Store) putObject(c *sqlite.Conn, v Object) error {
	if v.ID == "" {
		return core.Bad("GitHub returned an object without an identifier.")
	}
	// Only newer representations replace existing ones. Workers fetch authoritative
	// state after webhooks; they do not trust arrival order to overwrite object state.
	return c.Exec(`INSERT INTO gh_objects VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(tenant,repo,kind,id) DO UPDATE SET number=excluded.number,title=excluded.title,state=excluded.state,updated=excluded.updated,json=excluded.json WHERE excluded.updated>=gh_objects.updated`, s.tenant, v.RepoID, v.Kind, v.ID, v.Number, v.Title, v.State, v.UpdatedAt, jsonText(v))
}
func (s *Store) queue(c *sqlite.Conn, t Task) error {
	t.Generation = core.ID()
	if t.ID == "" {
		t.ID = fmt.Sprintf("%d:%s:%s", t.RepoID, t.Kind, core.HashToken(t.Path)[:24])
	}
	if t.State == "" {
		t.State = "pending"
	}
	return c.Exec(`INSERT INTO gh_queue VALUES(?,?,?,?,?,?) ON CONFLICT(tenant,id) DO UPDATE SET state='pending',due=MIN(gh_queue.due,excluded.due),json=excluded.json`, s.tenant, t.ID, t.RepoID, t.State, t.Due, jsonText(t))
}
func (s *Store) event(c *sqlite.Conn, e Event) error {
	if e.ReadAction == "" {
		e.ReadAction = eventReadAction(e.Type, e.Action)
	}
	if e.ID == "" {
		e.ID = core.ID()
	}
	return c.Exec(`INSERT OR IGNORE INTO gh_events VALUES(?,?,?,?,?)`, s.tenant, e.ID, e.RepoID, e.At, jsonText(e))
}
func (s *Store) deleteRepoData(c *sqlite.Conn, id int64) error {
	for _, table := range []string{"gh_objects", "gh_queue", "gh_events"} {
		if e := c.Exec(`DELETE FROM `+table+` WHERE tenant=? AND repo=?`, s.tenant, id); e != nil {
			return e
		}
	}
	// Links retain only identifiers; no inaccessible external content is returned.
	return nil
}
func (s *Store) query(c *sqlite.Conn, a Args, allowed []int64) (Page, error) {
	out := Page{Items: []Object{}, Offset: a.Offset, Limit: a.Limit}
	if len(allowed) == 0 {
		return out, nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(allowed)), ",")
	w := `tenant=? AND repo IN (` + marks + `) AND kind=?`
	args := []any{s.tenant}
	for _, id := range allowed {
		args = append(args, id)
	}
	args = append(args, a.Kind)
	if a.State != "" {
		w += ` AND state=?`
		args = append(args, a.State)
	}
	if a.Search != "" {
		w += ` AND (instr(lower(title),lower(?))>0 OR CAST(number AS TEXT)=?)`
		args = append(args, a.Search, strings.TrimPrefix(a.Search, "#"))
	}
	r, e := c.Query(`SELECT COUNT(*) AS n FROM gh_objects WHERE `+w, args...)
	if e != nil {
		return out, e
	}
	out.Total = r[0]["n"].(int64)
	rows, e := c.Query(`SELECT json FROM gh_objects WHERE `+w+` ORDER BY updated DESC,id DESC LIMIT ? OFFSET ?`, append(args, a.Limit, a.Offset)...)
	if e != nil {
		return out, e
	}
	for _, row := range rows {
		var v Object
		if e = json.Unmarshal([]byte(row["json"].(string)), &v); e != nil {
			return out, e
		}
		v.Payload = nil
		out.Items = append(out.Items, v)
	}
	return out, nil
}
