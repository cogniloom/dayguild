package core

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"log/slog"
	"strconv"
	"time"
)

// Only local, transactional commands may run here. In particular, a job is not
// authority for shell execution, credential changes, HTTP requests or GitHub.
var JobOperations = []string{"records.save", "records.archive", "comments.create", "times.save", "documents.save"}

const jobDDL = `CREATE TABLE IF NOT EXISTS background_jobs (
 seq INTEGER PRIMARY KEY AUTOINCREMENT, id TEXT NOT NULL UNIQUE,
 actor TEXT NOT NULL, request_hash TEXT NOT NULL, state TEXT NOT NULL,
 due_at INTEGER NOT NULL, lease_until INTEGER NOT NULL DEFAULT 0,
 json TEXT NOT NULL CHECK(json_valid(json)), UNIQUE(actor,request_hash))`

// Job contains metadata only: no submitted content, credentials or worker lease.
type Job struct {
	Meta
	Operation   string     `json:"operation"`
	State       string     `json:"state"`
	RunAt       string     `json:"runAt"`
	Attempts    int        `json:"attempts"`
	MaxAttempts int        `json:"maxAttempts"`
	LastCode    string     `json:"lastCode"`
	CompletedAt string     `json:"completedAt,omitempty"`
	ReceiptID   string     `json:"receiptId,omitempty"`
	CanRetry    bool       `json:"canRetry"`
	History     []JobEvent `json:"history,omitempty"`
}
type JobEvent struct {
	State   string `json:"state"`
	At      string `json:"at"`
	Attempt int    `json:"attempt"`
	Code    string `json:"code,omitempty"`
}
type JobInput struct {
	RequestID   string          `json:"requestId"`
	Operation   string          `json:"operation"`
	Arguments   json.RawMessage `json:"arguments"`
	RunAt       string          `json:"runAt"` // RFC3339, an empty string means as soon as possible.
	MaxAttempts int             `json:"maxAttempts"`
}
type JobQuery struct {
	Cursor string `json:"cursor"`
	Limit  int    `json:"limit"`
	State  string `json:"state"`
}
type JobPage struct {
	Jobs       []Job            `json:"jobs"`
	NextCursor string           `json:"nextCursor"`
	Counts     map[string]int64 `json:"counts"`
	Supported  []string         `json:"supportedOperations"`
}
type storedJob struct {
	Job
	BaseID      string `json:"baseId,omitempty"`
	Actor       string `json:"actor"`
	UserVersion int64  `json:"userVersion"`
	TokenID     string `json:"tokenId,omitempty"`
	TokenScope  string `json:"tokenScope,omitempty"`
	KeyHash     string `json:"keyHash"`
	Fingerprint string `json:"fingerprint"`
	Payload     string `json:"payload"`
	Due         int64  `json:"due"`
	Lease       string `json:"lease"`
	LeaseUntil  int64  `json:"leaseUntil"`
}
type jobClaim struct {
	id, lease string
	ctx       context.Context
}

// Filter before pagination, counting and LIMIT 1 so even a long paused queue
// cannot starve the next active project. Scope is private job metadata.
const activeJobProjects = ` AND COALESCE(json_extract(json,'$.baseId'),'') NOT IN
 (SELECT id FROM entities WHERE kind='base' AND json_extract(json,'$.paused')=1)`

func jobProject(t *Tx, operation string, args []byte) string {
	var target struct{ ID, BaseID, RecordID string }
	if json.Unmarshal(args, &target) != nil {
		return ""
	}
	if operation == "records.archive" {
		target.RecordID = target.ID
	}
	if target.RecordID != "" {
		if r, err := get[Record](t.unrestricted(), "record", target.RecordID); err == nil {
			return r.BaseID
		}
	}
	return target.BaseID
}

func jobProjectsReady(c *sqlite.Conn) (bool, error) {
	rows, err := c.Query(`SELECT 1 FROM metadata WHERE key='job_projects_v1'`)
	return len(rows) != 0, err
}

// Older queue rows retained only the encrypted command. Recover their project
// before any visibility or dispatch query, in bounded batches under the queue
// lock. Persist only the scope, preserving versions, leases and history. The
// marker and updates commit together, so a failed upgrade can safely restart.
func (s *Service) backfillJobProjects(t *Tx, c *sqlite.Conn) error {
	done, err := jobProjectsReady(c)
	if err != nil || done {
		return err
	}
	var after int64
	for {
		rows, err := c.Query(`SELECT seq,json FROM background_jobs
			WHERE seq>? AND state IN ('queued','running','retry_wait','dead_letter')
			AND json_extract(json,'$.baseId') IS NULL AND json_extract(json,'$.payload')<>''
			ORDER BY seq LIMIT 32`, after)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return c.Exec(`INSERT INTO metadata(key,value) VALUES('job_projects_v1','1')`)
		}
		for _, row := range rows {
			after = row["seq"].(int64)
			j, err := decode[storedJob](json.RawMessage(row["json"].(string)))
			if err != nil {
				return err
			}
			args, err := s.jobArguments(j)
			if err != nil {
				continue // A corrupt job still takes the normal invalid-command path.
			}
			if base := jobProject(t, j.Operation, args); base != "" {
				if err := c.Exec(`UPDATE background_jobs SET json=json_set(json,'$.baseId',?) WHERE seq=?`, base, after); err != nil {
					return err
				}
			}
		}
	}
}

func jobState(v string) bool {
	return has([]string{"queued", "running", "retry_wait", "succeeded", "dead_letter", "cancelled"}, v)
}
func jobActive(v string) bool { return v == "queued" || v == "running" || v == "retry_wait" }
func (j *storedJob) summary(history bool) Job {
	out := j.Job
	out.CanRetry = j.State == "dead_letter" && j.Payload != "" && j.Attempts < 20 && (j.LastCode == "temporarily_unavailable" || j.LastCode == "lease_expired")
	if !history {
		out.History = nil
	} else {
		out.History = append([]JobEvent(nil), out.History...)
	}
	return out
}
func (j *storedJob) transition(state, code string) {
	j.State = state
	j.LastCode = code
	j.UpdatedAt = Now()
	j.Version++
	j.History = append(j.History, JobEvent{State: state, At: j.UpdatedAt, Attempt: j.Attempts, Code: code})
	if len(j.History) > 64 {
		j.History = j.History[len(j.History)-64:]
	}
	if !jobActive(state) {
		j.CompletedAt = j.UpdatedAt
	} else {
		j.CompletedAt = ""
	}
}
func saveJob(c *sqlite.Conn, j *storedJob, insert bool) error {
	raw, e := json.Marshal(j)
	if e != nil {
		return e
	}
	if insert {
		return c.Exec(`INSERT INTO background_jobs(id,actor,request_hash,state,due_at,lease_until,json) VALUES(?,?,?,?,?,?,?)`, j.ID, j.Actor, j.KeyHash, j.State, j.Due, j.LeaseUntil, string(raw))
	}
	return c.Exec(`UPDATE background_jobs SET state=?,due_at=?,lease_until=?,json=? WHERE id=?`, j.State, j.Due, j.LeaseUntil, string(raw), j.ID)
}
func loadJob(c *sqlite.Conn, id string) (*storedJob, error) {
	rows, e := c.Query(`SELECT json FROM background_jobs WHERE id=?`, id)
	if e != nil {
		return nil, e
	}
	if len(rows) == 0 {
		return nil, Missing()
	}
	return decode[storedJob](json.RawMessage(rows[0]["json"].(string)))
}

// Job payloads have a separate AES-GCM domain bound to tenant, owner and job ID.
func (s *Service) jobCrypt(j *storedJob, data []byte, seal bool) ([]byte, error) {
	block, e := aes.NewCipher(s.SecurityKey)
	if e != nil {
		return nil, fmt.Errorf("background job encryption is not configured")
	}
	a, e := cipher.NewGCM(block)
	if e != nil {
		return nil, e
	}
	aad := []byte("strata/jobs/v1/" + s.TenantID + "/" + j.Actor + "/" + j.ID)
	if seal {
		n := make([]byte, a.NonceSize())
		if _, e = rand.Read(n); e != nil {
			return nil, e
		}
		return a.Seal(n, n, data, aad), nil
	}
	if len(data) < a.NonceSize() {
		return nil, fmt.Errorf("invalid encrypted job")
	}
	return a.Open(nil, data[:a.NonceSize()], data[a.NonceSize():], aad)
}

// Queue operations share the core lock, so cancellation and lease changes cannot
// interleave with a business transaction. Jobs are indexed SQL rows, not part of
// the legacy whole-tenant entity cache.
func (s *Service) jobWrite(p Principal, fn func(*Tx, *sqlite.Conn) error) error {
	return s.Store.writeJobs(p, fn)
}
func (st *Store) writeJobs(p Principal, fn func(*Tx, *sqlite.Conn) error) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.closed {
		return fmt.Errorf("tenant store is closed")
	}
	t := &Tx{store: st, changes: map[string]json.RawMessage{}}
	if e := t.validatePrincipal(p); e != nil {
		return e
	}
	return st.db.Transaction(func(c *sqlite.Conn) error { return fn(t, c) })
}

func (s *Service) JobCommand(p Principal, op string, data json.RawMessage) (any, error) {
	if e := s.checkIdentity(p); e != nil {
		return nil, e
	}
	if p.ID == "" || p.UserVersion == 0 {
		return nil, Forbidden()
	}
	if op == "jobs.enqueue" {
		return s.enqueueJob(p, data)
	}
	// Scope recovery is internal maintenance. Keep the actual job reads under
	// ReadAs and the caller's actor predicate. Avoid a write lock after upgrade.
	var ready bool
	if e := s.Store.db.With(func(c *sqlite.Conn) error {
		var err error
		ready, err = jobProjectsReady(c)
		return err
	}); e != nil {
		return nil, e
	}
	if !ready {
		if e := s.jobWrite(p, s.backfillJobProjects); e != nil {
			return nil, e
		}
	}
	if op == "jobs.list" {
		q, e := input[JobQuery](data)
		if e != nil {
			return nil, e
		}
		if q.State != "" && !jobState(q.State) {
			return nil, Bad("Unknown job state.")
		}
		if q.Limit == 0 {
			q.Limit = 25
		}
		if q.Limit < 1 || q.Limit > 100 {
			return nil, Bad("Use a job page size of 1–100.")
		}
		var cursor int64
		if q.Cursor != "" {
			cursor, e = strconv.ParseInt(q.Cursor, 10, 64)
			if e != nil || cursor < 1 {
				return nil, Bad("Invalid job cursor.")
			}
		}
		out := JobPage{Jobs: []Job{}, Counts: map[string]int64{}, Supported: append([]string(nil), JobOperations...)}
		e = s.Store.ReadAs(p, func(t *Tx) error {
			return t.store.db.With(func(c *sqlite.Conn) error {
				query := `SELECT seq,json FROM background_jobs WHERE actor=?` + activeJobProjects
				args := []any{p.ID}
				if q.State != "" {
					query += ` AND state=?`
					args = append(args, q.State)
				}
				if cursor > 0 {
					query += ` AND seq<?`
					args = append(args, cursor)
				}
				query += ` ORDER BY seq DESC LIMIT ?`
				args = append(args, q.Limit+1)
				rows, e := c.Query(query, args...)
				if e != nil {
					return e
				}
				for i, row := range rows {
					if i == q.Limit {
						out.NextCursor = strconv.FormatInt(rows[i-1]["seq"].(int64), 10)
						break
					}
					j, e := decode[storedJob](json.RawMessage(row["json"].(string)))
					if e != nil {
						return e
					}
					out.Jobs = append(out.Jobs, j.summary(false))
				}
				rows, e = c.Query(`SELECT state,COUNT(*) AS n FROM background_jobs WHERE actor=?`+activeJobProjects+` GROUP BY state`, p.ID)
				if e != nil {
					return e
				}
				for _, r := range rows {
					out.Counts[r["state"].(string)] = r["n"].(int64)
				}
				return nil
			})
		})
		return out, e
	}
	a, e := input[struct {
		ID      string `json:"id"`
		Version int64  `json:"version"`
	}](data)
	if e != nil {
		return nil, e
	}
	var out Job
	if op == "jobs.get" {
		e = s.Store.ReadAs(p, func(t *Tx) error {
			return t.store.db.With(func(c *sqlite.Conn) error {
				j, e := loadJob(c, a.ID)
				if e != nil {
					return e
				}
				if j.Actor != p.ID || projectPaused(t, j.BaseID) {
					return Missing()
				}
				out = j.summary(true)
				return nil
			})
		})
		return out, e
	}
	if p.TokenScope == "read" {
		return nil, Forbidden()
	}
	if !has([]string{"jobs.cancel", "jobs.runNow", "jobs.retry"}, op) {
		return nil, Bad("Unknown job operation.")
	}
	// An owner may always cancel their work, even after losing edit permissions.
	if op != "jobs.cancel" && (!p.CanWrite() || p.LinkedSession) {
		return nil, Forbidden()
	}
	e = s.jobWrite(p, func(t *Tx, c *sqlite.Conn) error {
		j, e := loadJob(c, a.ID)
		if e != nil {
			return e
		}
		if j.Actor != p.ID {
			return Missing()
		}
		if op != "jobs.cancel" && projectPaused(t, j.BaseID) {
			return projectPausedError()
		}
		if a.Version != j.Version {
			return Conflict()
		}
		switch op {
		case "jobs.cancel":
			if !jobActive(j.State) && j.State != "dead_letter" {
				return Conflict()
			}
			j.Payload = ""
			j.Lease = ""
			j.LeaseUntil = 0
			j.transition("cancelled", "")
		case "jobs.runNow":
			if j.State != "queued" && j.State != "retry_wait" {
				return Conflict()
			}
			if j.UserVersion != p.UserVersion || (p.TokenID != "" && p.TokenID != j.TokenID) {
				return Forbidden()
			}
			j.Due = time.Now().Unix()
			j.RunAt = time.Unix(j.Due, 0).UTC().Format(time.RFC3339)
			j.transition("queued", "")
		case "jobs.retry":
			if !j.summary(false).CanRetry {
				return Bad("This failure cannot be retried. Read the current item and schedule a new change.")
			}
			if j.UserVersion != p.UserVersion || (p.TokenID != "" && p.TokenID != j.TokenID) {
				return Forbidden()
			}
			if e := checkJobCapacity(c, p.ID); e != nil {
				return e
			}
			j.MaxAttempts = min(j.Attempts+5, 20)
			j.Due = time.Now().Unix()
			j.RunAt = time.Unix(j.Due, 0).UTC().Format(time.RFC3339)
			j.transition("queued", "")
		}
		out = j.summary(true)
		return saveJob(c, j, false)
	})
	return out, e
}

func (s *Service) enqueueJob(p Principal, data json.RawMessage) (any, error) {
	if !p.CanWrite() || p.LinkedSession {
		return nil, Forbidden()
	}
	a, e := input[JobInput](data)
	if e != nil {
		return nil, e
	}
	if !requestKeyPattern.MatchString(a.RequestID) {
		return nil, Bad("Use a request ID of 16–128 letters, numbers, hyphens or underscores.")
	}
	if !has(JobOperations, a.Operation) {
		return nil, Bad("This operation cannot run as a background job.")
	}
	if len(a.Arguments) > 64<<10 {
		return nil, Bad("Job arguments exceed 64 KB.")
	}
	args, e := canonicalArguments(a.Arguments)
	if e != nil {
		return nil, e
	}
	attempts := a.MaxAttempts
	if attempts == 0 {
		attempts = 5
	}
	if attempts < 1 || attempts > 10 {
		return nil, Bad("Use 1–10 automatic attempts.")
	}
	var requested int64
	if a.RunAt != "" {
		date, e := time.Parse(time.RFC3339, a.RunAt)
		if e != nil {
			return nil, Bad("Run time must include an RFC3339 timezone offset.")
		}
		requested = date.Unix()
	}
	fingerprint := digestString(a.Operation + "\x00" + string(args) + "\x00" + strconv.FormatInt(requested, 10) + "\x00" + strconv.Itoa(attempts))
	key := digestString(a.RequestID)
	var existing *storedJob
	find := func(t *Tx, c *sqlite.Conn) error {
		rows, e := c.Query(`SELECT json FROM background_jobs WHERE actor=? AND request_hash=?`, p.ID, key)
		if e != nil || len(rows) == 0 {
			return e
		}
		existing, e = decode[storedJob](json.RawMessage(rows[0]["json"].(string)))
		if e != nil {
			return e
		}
		// A repeated submission can arrive before the first read or claim.
		if existing.BaseID == "" && existing.Fingerprint == fingerprint {
			existing.BaseID = jobProject(t, a.Operation, args)
		}
		if projectPaused(t, existing.BaseID) {
			return projectPausedError()
		}
		return nil
	}
	e = s.Store.ReadAs(p, func(t *Tx) error {
		return t.store.db.With(func(c *sqlite.Conn) error { return find(t, c) })
	})
	if e != nil {
		return nil, e
	}
	if existing != nil {
		if existing.Fingerprint != fingerprint {
			return nil, Conflict()
		}
		return existing.summary(true), nil
	}
	now := time.Now().Unix()
	if a.RunAt != "" && (requested < now-60 || requested > now+366*86400) {
		return nil, Bad("Schedule within the next 366 days.")
	}
	// Execute the real validator, including complete field/automation authorization,
	// but suppress durability and notifications after validation succeeds.
	if _, e = s.execute(p, a.Operation, args, &mutationCall{preview: true}); e != nil {
		return nil, e
	}
	j := &storedJob{Job: Job{Meta: Meta{ID: ID(), CreatedAt: Now()}, Operation: a.Operation, MaxAttempts: attempts}, Actor: p.ID, UserVersion: p.UserVersion, TokenID: p.TokenID, TokenScope: p.TokenScope, KeyHash: key, Fingerprint: fingerprint, Due: max(now, requested)}
	j.RunAt = time.Unix(j.Due, 0).UTC().Format(time.RFC3339)
	j.transition("queued", "")
	ciphertext, e := s.jobCrypt(j, args, true)
	if e != nil {
		return nil, e
	}
	j.Payload = base64.RawStdEncoding.EncodeToString(ciphertext)
	e = s.jobWrite(p, func(t *Tx, c *sqlite.Conn) error {
		// A second caller could enqueue between preflight and this transaction.
		if e := find(t, c); e != nil {
			return e
		}
		if existing != nil {
			if existing.Fingerprint != fingerprint {
				return Conflict()
			}
			j = existing
			return nil
		}
		j.BaseID = jobProject(t, j.Operation, args)
		if projectPaused(t, j.BaseID) {
			return projectPausedError()
		}
		if e := checkJobCapacity(c, p.ID); e != nil {
			return e
		}
		return saveJob(c, j, true)
	})
	return j.summary(true), e
}

func checkJobCapacity(c *sqlite.Conn, actor string) error {
	for _, limit := range []struct {
		actor string
		max   int64
	}{{actor, 100}, {"", 10000}} {
		query := `SELECT COUNT(*) AS n FROM background_jobs WHERE state IN ('queued','running','retry_wait')`
		args := []any{}
		if limit.actor != "" {
			query += ` AND actor=?`
			args = append(args, limit.actor)
		}
		rows, e := c.Query(query, args...)
		if e != nil {
			return e
		}
		if rows[0]["n"].(int64) >= limit.max {
			return &Problem{429, "Background queue capacity reached. Cancel or complete pending jobs before scheduling more."}
		}
	}
	return nil
}

func (s *Service) claimJob(ctx context.Context) (*storedJob, error) {
	var chosen *storedJob
	e := s.jobWrite(Principal{}, func(t *Tx, c *sqlite.Conn) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if e := s.backfillJobProjects(t, c); e != nil {
			return e
		}
		now := time.Now().Unix()
		rows, e := c.Query(`SELECT json FROM background_jobs WHERE ((state IN ('queued','retry_wait') AND due_at<=?) OR (state='running' AND lease_until<=?))`+activeJobProjects+` ORDER BY due_at,seq LIMIT 1`, now, now)
		if e != nil || len(rows) == 0 {
			return e
		}
		j, e := decode[storedJob](json.RawMessage(rows[0]["json"].(string)))
		if e != nil {
			return e
		}
		if j.Attempts >= j.MaxAttempts {
			j.Lease = ""
			j.LeaseUntil = 0
			j.transition("dead_letter", "lease_expired")
			return saveJob(c, j, false)
		}
		j.Attempts++
		j.Lease = Secret()
		j.LeaseUntil = now + 60
		j.transition("running", "")
		if e = saveJob(c, j, false); e != nil {
			return e
		}
		chosen = j
		return nil
	})
	return chosen, e
}
func (t *Tx) fenceJob(claim *jobClaim) (*storedJob, error) {
	if e := claim.ctx.Err(); e != nil {
		return nil, e
	}
	var j *storedJob
	e := t.store.db.With(func(c *sqlite.Conn) error { var e error; j, e = loadJob(c, claim.id); return e })
	if e != nil {
		return nil, e
	}
	if j.State != "running" || j.LeaseUntil <= time.Now().Unix() || subtle.ConstantTimeCompare([]byte(j.Lease), []byte(claim.lease)) != 1 {
		return nil, errors.New("job lease is no longer active")
	}
	if projectPaused(t, j.BaseID) {
		return nil, projectPausedError()
	}
	return j, nil
}
func (t *Tx) completeJob(c *sqlite.Conn) error {
	if t.job == nil {
		return nil
	}
	if e := t.jobContext.Err(); e != nil {
		return e
	}
	if t.job.LeaseUntil <= time.Now().Unix() {
		return &Problem{503, "Job lease expired before commit."}
	}
	j := t.job
	j.Payload = ""
	j.Lease = ""
	j.LeaseUntil = 0
	if t.receipt != nil {
		j.ReceiptID = t.receipt.ID
	}
	j.transition("succeeded", "")
	return saveJob(c, j, false)
}
func (s *Service) jobArguments(j *storedJob) ([]byte, error) {
	raw, e := base64.RawStdEncoding.DecodeString(j.Payload)
	if e != nil {
		return nil, e
	}
	return s.jobCrypt(j, raw, false)
}
func (s *Service) executeClaim(ctx context.Context, j *storedJob) error {
	args, e := s.jobArguments(j)
	if e != nil {
		return Bad("Invalid encrypted job.")
	}
	if !has(JobOperations, j.Operation) {
		return Bad("Unsupported stored job operation.")
	}
	p, e := s.SessionUser(j.Actor, j.UserVersion)
	if e != nil {
		return e
	}
	p.TenantID = s.TenantID
	p.TokenID = j.TokenID
	p.TokenScope = j.TokenScope
	if p.TokenScope == "read" {
		return Forbidden()
	}
	if p.TokenScope == "write" && p.Role == "admin" {
		p.Role = "editor"
	}
	if j.TokenID != "" {
		if e = s.Store.Read(func(t *Tx) error {
			tok, e := get[Token](t, "token", j.TokenID)
			if e != nil || tok.Scope != j.TokenScope {
				return Forbidden()
			}
			return nil
		}); e != nil {
			return e
		}
	}
	if e = s.checkIdentity(p); e != nil {
		return e
	}
	call := &mutationCall{keyHash: digestString("background-job/" + j.ID), fingerprint: digestString(j.Operation + "\x00" + string(args)), operation: j.Operation, job: &jobClaim{id: j.ID, lease: j.Lease, ctx: ctx}}
	_, e = s.execute(p, j.Operation, args, call)
	return e
}

// Backoff is deterministic, capped and spread by job ID to avoid synchronized retries.
func jobBackoff(id string, attempt int) int64 {
	jitter := int64(0)
	for _, b := range []byte(id) {
		jitter = (jitter + int64(b)) % 7
	}
	return min(int64(5)<<min(max(attempt-1, 0), 8), int64(900)) + jitter
}
func (s *Service) failJob(j *storedJob, cause error) error {
	return s.jobWrite(Principal{}, func(t *Tx, c *sqlite.Conn) error {
		current, e := loadJob(c, j.ID)
		if e != nil {
			return e
		}
		if current.State != "running" || subtle.ConstantTimeCompare([]byte(current.Lease), []byte(j.Lease)) != 1 {
			return nil
		}
		current.Lease = ""
		current.LeaseUntil = 0
		// Pause and resume may both have occurred between execution and the
		// failure transaction. A pause is never a terminal version conflict.
		if errors.Is(cause, errProjectPaused) || projectPaused(t, current.BaseID) {
			current.Attempts--
			current.transition("queued", "project_paused")
			return saveJob(c, current, false)
		}
		if errors.Is(cause, context.Canceled) {
			current.Attempts--
			current.Due = time.Now().Unix()
			current.transition("queued", "worker_stopped")
			return saveJob(c, current, false)
		}
		code := "temporarily_unavailable"
		permanent := false
		switch StatusOf(cause) {
		case 401:
			code = "account_changed"
			permanent = true
		case 403:
			code = "permission_denied"
			permanent = true
		case 404:
			code = "item_unavailable"
			permanent = true
		case 409:
			code = "version_conflict"
			permanent = true
		case 400:
			code = "invalid_command"
			permanent = true
		}
		if permanent || current.Attempts >= current.MaxAttempts {
			current.transition("dead_letter", code)
			if permanent {
				current.Payload = ""
			}
		} else {
			current.Due = time.Now().Unix() + jobBackoff(current.ID, current.Attempts)
			current.RunAt = time.Unix(current.Due, 0).UTC().Format(time.RFC3339)
			current.transition("retry_wait", code)
		}
		return saveJob(c, current, false)
	})
}

// ProcessJob runs at most one local transaction. Claim, cancellation and commit
// use a fencing token; the business effect, receipt and success state commit
// atomically. A crashed worker's uncommitted lease may safely be reclaimed.
func (s *Service) ProcessJob(ctx context.Context) error {
	j, e := s.claimJob(ctx)
	if e != nil || j == nil {
		return e
	}
	if e = s.executeClaim(ctx, j); e != nil {
		return s.failJob(j, e)
	}
	return nil
}
func (s *Service) RunJobs(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	failed := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			err := s.ProcessJob(ctx)
			if ctx.Err() != nil {
				return
			}
			if err != nil && !failed {
				slog.Warn("background queue storage unavailable; polling will retry", "tenantId", s.TenantID)
			}
			if err == nil && failed {
				slog.Info("background queue storage recovered", "tenantId", s.TenantID)
			}
			failed = err != nil
		}
	}
}

// QuarantineJobsOnRestore prevents a point-in-time backup from replaying a job
// whose effect may have been observed outside that snapshot. A normal restart
// resumes jobs; an explicit restore always requires new scheduling consent.
func QuarantineJobsOnRestore(c *sqlite.Conn) error {
	tables, e := c.Query(`SELECT name FROM sqlite_master WHERE type='table' AND name='background_jobs'`)
	if e != nil || len(tables) == 0 {
		return e
	}
	for {
		rows, e := c.Query(`SELECT json FROM background_jobs WHERE state IN ('queued','running','retry_wait','dead_letter') LIMIT 100`)
		if e != nil {
			return e
		}
		if len(rows) == 0 {
			return nil
		}
		for _, row := range rows {
			j, e := decode[storedJob](json.RawMessage(row["json"].(string)))
			if e != nil {
				return e
			}
			j.Payload = ""
			j.Lease = ""
			j.LeaseUntil = 0
			j.transition("cancelled", "backup_restored")
			if e = saveJob(c, j, false); e != nil {
				return e
			}
		}
	}
}
