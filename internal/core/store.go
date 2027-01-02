package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"os"
	"sort"
	"strconv"
	"sync"
)

// SchemaVersion is the compatibility floor for this executable. Older binaries
// must not open stores whose authorization features they do not enforce.
const SchemaVersion = "8"

type Store struct {
	guild           *GuildLimits
	onWork          func(string)
	readLimits      readLimits
	mu              sync.RWMutex
	lock            *os.File
	closed          bool
	db              *sqlite.DB
	docs            map[string]map[string]json.RawMessage
	revision        int64
	projectRevision int64
	subs            map[chan int64]struct{}
}
type Tx struct {
	uploads          map[string][]preparedTaskFile
	reviewCharges    map[localReviewSource]int
	verificationOnly bool   // A read-only QA result must not wake writable follow-ups.
	directUpdate     string // Explicit, version-checked member update, local to this commit.

	paused      map[string]bool // project state cached for this transaction
	readContext context.Context
	store       *Store
	changes     map[string]json.RawMessage
	events      []Audit
	actor       Principal
	reader      *Principal
	writer      *Principal
	policy      *AccessPolicy
	receipt     *storedReceipt
	dryRun      bool
	job         *storedJob
	jobContext  context.Context
	silent      bool // A lease-only refresh is durable but does not invalidate workspace views.
}

func NewStore(path string) (*Store, error) {
	return openStore(path, nil)
}

// NewStoreWithKey uses SQLCipher when key is non-nil.
func NewStoreWithKey(path string, key []byte) (*Store, error) {
	return openStore(path, key)
}

func openStore(path string, key []byte) (*Store, error) {
	limits, e := loadReadLimits()
	if e != nil {
		return nil, e
	}
	lock, e := lockStore(path)
	if e != nil {
		return nil, e
	}
	db, e := sqlite.OpenKey(path, key)
	if e != nil {
		if lock != nil {
			lock.Close()
		}
		return nil, e
	}
	s := &Store{readLimits: limits, lock: lock, db: db, docs: map[string]map[string]json.RawMessage{}, subs: map[chan int64]struct{}{}}
	e = db.Transaction(func(c *sqlite.Conn) error {
		for _, q := range []string{
			jobDDL,
			`CREATE INDEX IF NOT EXISTS jobs_owner ON background_jobs(actor,seq DESC)`,
			`CREATE INDEX IF NOT EXISTS jobs_owner_state ON background_jobs(actor,state,seq DESC)`,
			`CREATE INDEX IF NOT EXISTS jobs_due ON background_jobs(state,due_at,seq)`,
			`CREATE INDEX IF NOT EXISTS jobs_lease ON background_jobs(state,lease_until)`,
			`CREATE TABLE IF NOT EXISTS task_files (base TEXT NOT NULL, record TEXT NOT NULL, token TEXT NOT NULL, name TEXT NOT NULL, alt TEXT NOT NULL, media TEXT NOT NULL, size INTEGER NOT NULL, pixels INTEGER NOT NULL, data TEXT NOT NULL, PRIMARY KEY(record,token))`,
			`CREATE INDEX IF NOT EXISTS task_file_sizes ON task_files(base,size)`,
			`CREATE TABLE IF NOT EXISTS entities (kind TEXT NOT NULL,id TEXT NOT NULL,json TEXT NOT NULL CHECK(json_valid(json)),PRIMARY KEY(kind,id))`,
			`CREATE TABLE IF NOT EXISTS metadata (key TEXT PRIMARY KEY,value TEXT NOT NULL)`,
			`CREATE TABLE IF NOT EXISTS audit (id TEXT PRIMARY KEY,entity_id TEXT NOT NULL,at TEXT NOT NULL,json TEXT NOT NULL)`,
			`CREATE INDEX IF NOT EXISTS audit_entity ON audit(entity_id,at DESC)`,
			`CREATE INDEX IF NOT EXISTS audit_at ON audit(at DESC)`,
			`CREATE TABLE IF NOT EXISTS command_receipts (seq INTEGER PRIMARY KEY AUTOINCREMENT,actor TEXT NOT NULL,key_hash TEXT NOT NULL,receipt_id TEXT NOT NULL UNIQUE,json TEXT NOT NULL CHECK(json_valid(json)),UNIQUE(actor,key_hash))`,
			`CREATE INDEX IF NOT EXISTS command_receipts_actor ON command_receipts(actor,seq DESC)`,
			`INSERT OR IGNORE INTO metadata VALUES('schema','` + SchemaVersion + `')`,
			`INSERT OR IGNORE INTO metadata VALUES('revision','0')`,
		} {
			if err := c.Exec(q); err != nil {
				return err
			}
		}
		versions, err := c.Query(`SELECT value FROM metadata WHERE key='schema'`)
		if err != nil {
			return err
		}
		if len(versions) == 1 && (versions[0]["value"] == "1" || versions[0]["value"] == "2" || versions[0]["value"] == "3" || versions[0]["value"] == "4" || versions[0]["value"] == "5" || versions[0]["value"] == "6" || versions[0]["value"] == "7") {
			if err = c.Exec(`UPDATE metadata SET value=? WHERE key='schema'`, SchemaVersion); err != nil {
				return err
			}
			versions[0]["value"] = SchemaVersion
		}
		if len(versions) != 1 || versions[0]["value"] != SchemaVersion {
			return fmt.Errorf("unsupported database schema; use a compatible application version")
		}
		for _, q := range readIndexDDL {
			if err = c.Exec(q); err != nil {
				return err
			}
		}
		rows, err := c.Query(`SELECT kind,id,json FROM entities`)
		if err != nil {
			return err
		}
		for _, r := range rows {
			kind, id := r["kind"].(string), r["id"].(string)
			if s.docs[kind] == nil {
				s.docs[kind] = map[string]json.RawMessage{}
			}
			s.docs[kind][id] = json.RawMessage(r["json"].(string))
		}
		rows, err = c.Query(`SELECT value FROM metadata WHERE key='revision'`)
		if err != nil {
			return err
		}
		if len(rows) != 1 {
			return fmt.Errorf("database revision is missing")
		}
		s.revision, err = strconv.ParseInt(rows[0]["value"].(string), 10, 64)
		// Invalidate older tab snapshots when reconnecting after a restart.
		s.projectRevision = s.revision
		if err != nil || s.revision < 0 {
			return fmt.Errorf("database revision is invalid")
		}
		return nil
	})
	if e != nil {
		db.Close()
		if lock != nil {
			lock.Close()
		}
		return nil, e
	}
	return s, nil
}
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	err := s.db.Close()
	if s.lock != nil {
		err = errors.Join(err, s.lock.Close())
	}
	return err
}
func (s *Store) Backup(path string) error { return s.db.Backup(path) }

// ProjectRevision lets an open editor distinguish a visibility change from
// ordinary activity. Sending a revision avoids disclosing names or IDs.
func (s *Store) ProjectRevision() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.projectRevision
}

func (s *Store) Revision() int64 { s.mu.RLock(); defer s.mu.RUnlock(); return s.revision }
func (s *Store) Read(fn func(*Tx) error) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return fmt.Errorf("tenant store is closed")
	}
	return fn(&Tx{store: s, changes: map[string]json.RawMessage{}})
}
func (s *Store) Write(p Principal, fn func(*Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return fmt.Errorf("tenant store is closed")
	}
	tx := &Tx{store: s, changes: map[string]json.RawMessage{}, actor: p}
	if e := tx.validatePrincipal(p); e != nil {
		return e
	}
	if e := fn(tx); e != nil {
		return e
	}
	if tx.dryRun {
		return nil
	}
	// Fence in-flight automation in the same commit, after authorizing the
	// project change. These internal transitions are not user edits.
	projectChanged := false
	for key := range tx.changes {
		kind, id := splitKey(key)
		if kind != "base" {
			continue
		}
		old, _ := decode[Base](s.docs[kind][id])
		paused := projectPaused(tx, id)
		if paused == (old != nil && old.Paused) {
			continue
		}
		projectChanged = true
		if paused && old != nil {
			if e := tx.pauseAutomation(id); e != nil {
				return e
			}
		}
	}
	if s.guild != nil && len(tx.changes) > 0 {
		if e := tx.guildCommit(); e != nil {
			return e
		}
	}
	// A write can indirectly close, edit or reassign the worker's own task.
	// Recheck the staged state before persisting either changes or receipts.
	if p.guildMCP != nil && p.guildMCP.writing {
		if e := tx.validateGuildMCP(p); e != nil {
			return &Problem{409, "This change would invalidate the active turn. Use the normal assignment result or handoff for your own task."}
		}
	}
	if len(tx.changes) == 0 && len(tx.events) == 0 && tx.receipt == nil && tx.job == nil {
		return nil
	}
	next := s.revision + 1
	if tx.silent {
		next = s.revision
	}
	err := s.db.Transaction(func(c *sqlite.Conn) error {
		keys := make([]string, 0, len(tx.changes))
		for k := range tx.changes {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			kind, id := splitKey(k)
			v := tx.changes[k]
			if kind == "record" {
				if err := tx.syncTaskFiles(c, id, v); err != nil {
					return err
				}
			}
			if v == nil {
				if e := c.Exec(`DELETE FROM entities WHERE kind=? AND id=?`, kind, id); e != nil {
					return e
				}
			} else if e := c.Exec(`INSERT INTO entities(kind,id,json) VALUES(?,?,?) ON CONFLICT(kind,id) DO UPDATE SET json=excluded.json`, kind, id, string(v)); e != nil {
				return e
			}
		}
		for _, a := range tx.events {
			b, e := json.Marshal(a)
			if e != nil {
				return e
			}
			if e = c.Exec(`INSERT INTO audit VALUES(?,?,?,?)`, a.ID, a.EntityID, a.At, string(b)); e != nil {
				return e
			}
		}
		if tx.receipt != nil {
			raw, e := json.Marshal(tx.receipt)
			if e != nil {
				return e
			}
			if e = c.Exec(`INSERT INTO command_receipts(actor,key_hash,receipt_id,json) VALUES(?,?,?,?)`, tx.receipt.Actor, tx.receipt.KeyHash, tx.receipt.ID, string(raw)); e != nil {
				return e
			}
		}
		if e := tx.completeJob(c); e != nil {
			return e
		}
		return c.Exec(`UPDATE metadata SET value=? WHERE key='revision'`, strconv.FormatInt(next, 10))
	})
	if err != nil {
		return err
	}
	for k, v := range tx.changes {
		kind, id := splitKey(k)
		if v == nil {
			delete(s.docs[kind], id)
			if len(s.docs[kind]) == 0 {
				delete(s.docs, kind)
			}
		} else {
			if s.docs[kind] == nil {
				s.docs[kind] = map[string]json.RawMessage{}
			}
			s.docs[kind][id] = v
		}
	}
	s.revision = next
	if projectChanged {
		s.projectRevision = next
	}
	// Notify only after commit. A signal contains no data, and never grants
	// a lease. An offline client always finds its durable queue on reconnect.
	if s.onWork != nil {
		for key, raw := range tx.changes {
			kind, _ := splitKey(key)
			if kind != guildRun || raw == nil {
				continue
			}
			if j, e := decode[GuildJob](raw); e == nil && j.State == "queued" {
				s.onWork(j.Owner)
			}
		}
	}
	if tx.silent {
		return nil
	}
	for ch := range s.subs {
		select {
		case ch <- next:
		default:
		}
	}
	return nil
}
func splitKey(k string) (string, string) {
	for i, r := range k {
		if r == '/' {
			return k[:i], k[i+1:]
		}
	}
	panic("invalid entity key")
}
func (t *Tx) raw(kind, id string) json.RawMessage {
	k := kind + "/" + id
	if b, ok := t.changes[k]; ok {
		return t.project(kind, b)
	}
	return t.project(kind, t.store.docs[kind][id])
}
func get[T any](t *Tx, kind, id string) (*T, error) { return decode[T](t.raw(kind, id)) }
func all[T any](t *Tx, kind string) []*T {
	result := make([]*T, 0, len(t.store.docs[kind]))
	seen := map[string]bool{}
	prefix := kind + "/"
	for k, b := range t.changes {
		if len(k) > len(prefix) && k[:len(prefix)] == prefix {
			seen[k] = true
			if b != nil {
				if v, e := decode[T](t.project(kind, b)); e == nil {
					result = append(result, v)
				}
			}
		}
	}
	for id, b := range t.store.docs[kind] {
		if !seen[prefix+id] {
			if v, e := decode[T](t.project(kind, b)); e == nil {
				result = append(result, v)
			}
		}
	}
	return result
}
func (t *Tx) put(kind string, obj Entity) error {
	if kind == SharedEntityKind {
		if e := t.validateShared(obj.(*SharedItem)); e != nil {
			return e
		}
	}
	clearFieldProjection(obj)
	m := obj.Metadata()
	if m.ID == "" {
		m.ID = ID()
	}
	if !entityIDPattern.MatchString(m.ID) {
		return Bad("Invalid entity identifier.")
	}
	old := t.raw(kind, m.ID)
	var before Meta
	if len(old) > 0 {
		if err := json.Unmarshal(old, &before); err != nil {
			return err
		}
		if m.Version != before.Version {
			return Conflict()
		}
		m.CreatedAt = before.CreatedAt
		m.Version = before.Version + 1
	} else {
		if m.Version != 0 {
			return Missing()
		}
		m.CreatedAt = Now()
		m.Version = 1
	}
	m.UpdatedAt = Now()
	b, e := json.Marshal(obj)
	if e != nil {
		return fmt.Errorf("encode %s: %w", kind, e)
	}
	if kind == "base" {
		delete(t.paused, m.ID)
	}
	t.changes[kind+"/"+m.ID] = b
	return nil
}
func (t *Tx) remove(kind, id string, version int64) error {
	b := t.raw(kind, id)
	if b == nil {
		return Missing()
	}
	var m Meta
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	if m.Version != version {
		return Conflict()
	}
	t.changes[kind+"/"+id] = nil
	return nil
}
func (t *Tx) event(action, id, name string, details any) {
	t.events = append(t.events, Audit{ID: ID(), ActorID: t.actor.ID, Actor: t.actor.Name, Action: action, EntityID: id, Name: name, At: Now(), Details: details})
}
func (s *Store) Subscribe() (chan int64, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := make(chan int64, 1)
	s.subs[ch] = struct{}{}
	return ch, func() { s.mu.Lock(); defer s.mu.Unlock(); delete(s.subs, ch) }
}
func (s *Store) Audit(entity string, limit int) ([]Audit, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var out = []Audit{}
	err := s.db.With(func(c *sqlite.Conn) error {
		q := `SELECT json FROM audit`
		args := []any{}
		if entity != "" {
			q += ` WHERE entity_id=?`
			args = append(args, entity)
		}
		q += ` ORDER BY at DESC,id DESC LIMIT ?`
		args = append(args, limit)
		rows, e := c.Query(q, args...)
		if e != nil {
			return e
		}
		for _, r := range rows {
			var a Audit
			if e = json.Unmarshal([]byte(r["json"].(string)), &a); e != nil {
				return e
			}
			out = append(out, a)
		}
		return nil
	})
	return out, err
}
