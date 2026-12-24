package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"io"
	"regexp"
	"sort"
	"unicode/utf8"
)

// RequestOperations is deliberately an allowlist: authentication secrets and
// external effects have separate protocols and cannot enter this replay path.
var RequestOperations = []string{"bases.create", "bases.save", "records.save", "records.import", "records.batch", "records.archive", "views.save", "views.delete", "resources.save", "dependencies.save", "dependencies.delete", "times.save", "comments.create", "automations.save", "documents.save", "baselines.create", "pipelines.save", "pipelines.run", "runs.approve", "runs.cancel"}

func init() {
	RequestOperations = append(RequestOperations, "brands.save", "assets.save", "assets.archive", "assets.revise", "assets.comment", "assets.review", "inbox.convert", "inbox.resolve", "planning.apply", "conversations.save", "conversations.message", "skills.save", "roles.save", "agentConnections.save", "agentRuns.start", "agentRuns.cancel", "agentRuns.approve", "agentRuns.reject", "agentRuns.retry", "agentRuns.reconcile")
}

var requestKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)

type RequestInput struct {
	RequestID string          `json:"requestId"`
	Operation string          `json:"operation"`
	Arguments json.RawMessage `json:"arguments"`
}
type RequestResult struct {
	Receipt     RequestReceipt `json:"receipt"`
	Replayed    bool           `json:"replayed"`
	ResultState string         `json:"resultState"`
	Result      any            `json:"result"`
}
type RequestReceipt struct {
	ID              string         `json:"id"`
	Operation       string         `json:"operation"`
	CompletedAt     string         `json:"completedAt"`
	Revision        int64          `json:"revision"`
	ResultAvailable bool           `json:"resultAvailable"`
	Target          *RequestTarget `json:"target,omitempty"`
}
type RequestTarget struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	BaseID string `json:"baseId,omitempty"`
}
type RequestPage struct {
	Receipts   []RequestReceipt `json:"receipts"`
	NextCursor string           `json:"nextCursor"`
	Supported  []string         `json:"supportedOperations"`
}

// Only references and structural authorization anchors are retained. No request
// arguments, historical field values, command output or credential material.
type receiptRef struct {
	Kind    string          `json:"kind"`
	ID      string          `json:"id"`
	Deleted bool            `json:"deleted,omitempty"`
	Anchor  json.RawMessage `json:"anchor,omitempty"`
}
type storedReceipt struct {
	ID          string       `json:"id"`
	Actor       string       `json:"actor"`
	KeyHash     string       `json:"keyHash"`
	Fingerprint string       `json:"fingerprint"`
	Operation   string       `json:"operation"`
	CompletedAt string       `json:"completedAt"`
	Revision    int64        `json:"revision"`
	Effects     []receiptRef `json:"effects"`
	Results     []receiptRef `json:"results"`
	Shape       string       `json:"shape"`
	Count       int          `json:"count,omitempty"`
}
type mutationCall struct {
	preview                         bool
	job                             *jobClaim
	keyHash, fingerprint, operation string
	receipt                         RequestReceipt
	replayed                        bool
}

func digestString(v string) string { h := sha256.Sum256([]byte(v)); return hex.EncodeToString(h[:]) }

// Canonicalize key ordering and whitespace, without losing integer precision or
// accepting duplicate object keys. Numeric spellings remain significant.
func canonicalArguments(raw json.RawMessage) ([]byte, error) {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	if !utf8.Valid(raw) {
		return nil, Bad("Command arguments must be valid UTF-8.")
	}
	if len(raw) > 2<<20 {
		return nil, Bad("Command arguments exceed 2 MB.")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var parse func(int) (any, error)
	parse = func(depth int) (any, error) {
		if depth > 64 {
			return nil, Bad("Command arguments are nested too deeply.")
		}
		tok, e := d.Token()
		if e != nil {
			return nil, Bad("Invalid command arguments.")
		}
		if delim, ok := tok.(json.Delim); ok {
			switch delim {
			case '{':
				obj := map[string]any{}
				for d.More() {
					k, e := d.Token()
					if e != nil {
						return nil, Bad("Invalid object key.")
					}
					key, ok := k.(string)
					if !ok {
						return nil, Bad("Invalid object key.")
					}
					if _, exists := obj[key]; exists {
						return nil, Bad("Duplicate command argument key.")
					}
					v, e := parse(depth + 1)
					if e != nil {
						return nil, e
					}
					obj[key] = v
				}
				end, e := d.Token()
				if e != nil || end != json.Delim('}') {
					return nil, Bad("Invalid object.")
				}
				return obj, nil
			case '[':
				arr := []any{}
				for d.More() {
					v, e := parse(depth + 1)
					if e != nil {
						return nil, e
					}
					arr = append(arr, v)
				}
				end, e := d.Token()
				if e != nil || end != json.Delim(']') {
					return nil, Bad("Invalid array.")
				}
				return arr, nil
			default:
				return nil, Bad("Invalid command arguments.")
			}
		}
		return tok, nil
	}
	value, e := parse(0)
	if e != nil {
		return nil, e
	}
	if _, ok := value.(map[string]any); !ok {
		return nil, Bad("Command arguments must be an object.")
	}
	if _, e = d.Token(); e != io.EOF {
		return nil, Bad("Only one command object is permitted.")
	}
	return json.Marshal(value)
}

func (s *Service) RequestCommand(p Principal, op string, data json.RawMessage) (any, error) {
	if e := s.checkIdentity(p); e != nil {
		return nil, e
	}
	if p.TenantID != "" && s.TenantID != "" && p.TenantID != s.TenantID {
		return nil, Forbidden()
	}
	switch op {
	case "requests.list":
		a, e := input[struct {
			Cursor string `json:"cursor"`
			Limit  int    `json:"limit"`
		}](data)
		if e != nil {
			return nil, e
		}
		return s.requestList(p, a.Cursor, a.Limit)
	case "requests.get":
		a, e := input[struct {
			RequestID string `json:"requestId"`
		}](data)
		if e != nil {
			return nil, e
		}
		if !requestKeyPattern.MatchString(a.RequestID) {
			return nil, Bad("Use a request ID of 16–128 letters, numbers, hyphens or underscores.")
		}
		var result RequestReceipt
		e = s.Store.ReadAs(p, func(t *Tx) error {
			r, e := t.loadReceipt(p.ID, digestString(a.RequestID))
			if e != nil {
				return e
			}
			if r == nil {
				return Missing()
			}
			result = t.receiptSummary(p, r)
			return nil
		})
		return result, e
	case "requests.execute":
		a, e := input[RequestInput](data)
		if e != nil {
			return nil, e
		}
		if !requestKeyPattern.MatchString(a.RequestID) {
			return nil, Bad("Use a request ID of 16–128 letters, numbers, hyphens or underscores.")
		}
		if !has(RequestOperations, a.Operation) {
			return nil, Bad("This command has no generic retry contract. Use its dedicated endpoint.")
		}
		if has([]string{"resources.save", "pipelines.save", "pipelines.run", "runs.approve", "runs.cancel"}, a.Operation) && !p.IsAdmin() {
			return nil, Forbidden()
		}
		if e = requireWrite(p); e != nil {
			return nil, e
		}
		args, e := canonicalArguments(a.Arguments)
		if e != nil {
			return nil, e
		}
		call := &mutationCall{keyHash: digestString(a.RequestID), fingerprint: digestString(a.Operation + "\x00" + string(args)), operation: a.Operation}
		// Lookup precedes validation of IDs which a committed delete has removed.
		var result any
		found, e := s.replayRequest(p, call, &result)
		if e != nil {
			return nil, e
		}
		if !found {
			if a.Operation == "bases.create" {
				result, e = s.templateCommand(p, args, call)
			} else {
				result, e = s.execute(p, a.Operation, args, call)
			}
			if e != nil {
				// Another request may have committed between lookup and preflight. Never
				// retry the mutation; resolve only the same durable receipt, if present.
				if ok, replayErr := s.replayRequest(p, call, &result); ok || replayErr != nil {
					if replayErr != nil {
						return nil, replayErr
					}
					e = nil
				}
			}
			if e != nil {
				return nil, e
			}
		}
		state := "committed"
		if call.replayed {
			state = "current"
		}
		return RequestResult{Receipt: call.receipt, Replayed: call.replayed, ResultState: state, Result: result}, nil
	default:
		return nil, Bad("Unknown request operation.")
	}
}
func (s *Service) replayRequest(p Principal, call *mutationCall, result *any) (bool, error) {
	found := false
	e := s.Store.ReadAs(p, func(t *Tx) error {
		r, e := t.loadReceipt(p.ID, call.keyHash)
		if e != nil || r == nil {
			return e
		}
		found = true
		return t.replayReceipt(p, call, r, result)
	})
	return found, e
}
func (t *Tx) loadReceipt(actor, key string) (*storedReceipt, error) {
	var out *storedReceipt
	e := t.store.db.With(func(c *sqlite.Conn) error {
		rows, e := c.Query(`SELECT json FROM command_receipts WHERE actor=? AND key_hash=?`, actor, key)
		if e != nil {
			return e
		}
		if len(rows) == 0 {
			return nil
		}
		out = new(storedReceipt)
		if e = json.Unmarshal([]byte(rows[0]["json"].(string)), out); e != nil {
			return e
		}
		if out.Actor != actor || out.KeyHash != key {
			return fmt.Errorf("invalid command receipt")
		}
		return nil
	})
	return out, e
}
func (s *Service) writeRequest(p Principal, call *mutationCall, result *any, fn func(*Tx) error) error {
	return s.Store.WriteAs(p, func(t *Tx) error {
		if call != nil && call.preview {
			t.dryRun = true
			if e := fn(t); e != nil {
				return e
			}
			if len(t.changes) > 5000 {
				return Bad("A tracked command may affect at most 5,000 entities. Split this operation into smaller batches.")
			}
			return nil
		}
		if call != nil && call.job != nil {
			var e error
			t.job, e = t.fenceJob(call.job)
			if e != nil {
				return e
			}
			t.jobContext = call.job.ctx
		}
		if call != nil {
			r, e := t.loadReceipt(p.ID, call.keyHash)
			if e != nil {
				return e
			}
			if r != nil {
				if t.job != nil {
					t.job.ReceiptID = r.ID
				}
				return t.replayReceipt(p, call, r, result)
			}
		}
		if e := fn(t); e != nil {
			return e
		}
		if call == nil {
			return nil
		}
		r := &storedReceipt{ID: ID(), Actor: p.ID, KeyHash: call.keyHash, Fingerprint: call.fingerprint, Operation: call.operation, CompletedAt: Now(), Revision: t.store.revision + 1, Results: []receiptRef{}, Effects: []receiptRef{}}
		if e := describeReceipt(r, *result); e != nil {
			return e
		}
		keys := make([]string, 0, len(t.changes))
		for key := range t.changes {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		if len(keys) > 5000 {
			return Bad("A tracked command may affect at most 5,000 entities. Split this operation into smaller batches.")
		}
		for _, key := range keys {
			kind, id := splitKey(key)
			ref := receiptRef{Kind: kind, ID: id}
			if t.changes[key] == nil {
				ref.Deleted = true
				ref.Anchor = receiptAnchor(t.store.docs[kind][id])
			}
			r.Effects = append(r.Effects, ref)
		}
		t.receipt = r
		call.receipt = t.receiptSummary(p, r)
		return t.receiptResult(p, r, result)
	})
}
func describeReceipt(r *storedReceipt, result any) error {
	add := func(kind string, e Entity) {
		r.Results = append(r.Results, receiptRef{Kind: kind, ID: e.Metadata().ID})
	}
	r.Shape = "entity"
	switch v := result.(type) {
	case SharedView:
		r.Results = append(r.Results, receiptRef{Kind: SharedEntityKind, ID: v.ID})
	case *SharedView:
		r.Results = append(r.Results, receiptRef{Kind: SharedEntityKind, ID: v.ID})
	case *Base:
		add("base", v)
	case *Record:
		add("record", v)
	case []*Record:
		r.Shape = "array"
		for _, x := range v {
			add("record", x)
		}
	case *View:
		add("view", v)
	case *Resource:
		add("resource", v)
	case *Dependency:
		add("dependency", v)
	case *TimeEntry:
		add("time", v)
	case *Comment:
		add("comment", v)
	case *Rule:
		add("rule", v)
	case *Document:
		add("document", v)
	case *Baseline:
		add("baseline", v)
	case *Pipeline:
		add("pipeline", v)
	case *Run:
		add("run", v)
	case map[string]bool:
		if v["deleted"] {
			r.Shape = "deleted"
		} else {
			return fmt.Errorf("unrecognized receipt result")
		}
	case map[string]any:
		n, ok := v["count"].(int)
		if !ok {
			return fmt.Errorf("unrecognized receipt result")
		}
		r.Shape = "count"
		r.Count = n
	default:
		return fmt.Errorf("unsupported tracked result %T", result)
	}
	return nil
}

// A delete retains scope, not the deleted object's text or fields. Access is
// evaluated against both its original scope and any current object at that ID.
func receiptAnchor(raw json.RawMessage) json.RawMessage {
	var m map[string]json.RawMessage
	_ = json.Unmarshal(raw, &m)
	out := map[string]json.RawMessage{}
	for _, k := range []string{"id", "baseId", "recordId", "from", "to", "parentId"} {
		if v, ok := m[k]; ok {
			out[k] = v
		}
	}
	return mustJSON(out)
}
func (t *Tx) receiptVisible(p Principal, r *storedReceipt, write bool) bool {
	for _, ref := range r.Effects {
		current := t.unrestricted().raw(ref.Kind, ref.ID)
		if ref.Deleted {
			if !t.canEntity(p, ref.Kind, ref.Anchor, write) {
				return false
			}
			if current != nil && !t.canEntity(p, ref.Kind, current, write) {
				return false
			}
		} else if !t.canEntity(p, ref.Kind, current, write) {
			return false
		}
	}
	return true
}
func (t *Tx) receiptSummary(p Principal, r *storedReceipt) RequestReceipt {
	out := RequestReceipt{ID: r.ID, Operation: r.Operation, CompletedAt: r.CompletedAt, Revision: r.Revision, ResultAvailable: t.receiptVisible(p, r, false)}
	if out.ResultAvailable && len(r.Results) == 1 {
		ref := r.Results[0]
		raw := t.unrestricted().raw(ref.Kind, ref.ID)
		var scope struct {
			BaseID   string `json:"baseId"`
			RecordID string `json:"recordId"`
		}
		_ = json.Unmarshal(raw, &scope)
		if ref.Kind == "base" {
			scope.BaseID = ref.ID
		}
		out.Target = &RequestTarget{Kind: ref.Kind, ID: ref.ID, BaseID: scope.BaseID}
	}
	return out
}
func (t *Tx) replayReceipt(p Principal, call *mutationCall, r *storedReceipt, result *any) error {
	if r.Operation != call.operation || r.Fingerprint != call.fingerprint {
		return &Problem{409, "This request ID is already bound to a different command. No changes were made."}
	}
	// Replaying is still a write-capability operation, never an elevation shortcut.
	if !p.CanWrite() || !t.receiptVisible(p, r, true) {
		return &Problem{409, "This request already committed, but its result is no longer available under your current permissions. No changes were repeated."}
	}
	if e := t.receiptResult(p, r, result); e != nil {
		return e
	}
	call.replayed = true
	call.receipt = t.receiptSummary(p, r)
	return nil
}

// Initial and replay replies share the same current authorization projection.
func (t *Tx) receiptResult(p Principal, r *storedReceipt, result *any) error {
	view := &Tx{store: t.store, changes: t.changes, reader: &p, policy: t.policy}
	results := []json.RawMessage{}
	for _, ref := range r.Results {
		raw := view.raw(ref.Kind, ref.ID)
		if raw == nil {
			return &Problem{409, "This request already committed; its result is no longer available. No changes were repeated."}
		}
		if ref.Kind == SharedEntityKind {
			// Receipts identify the current object without retaining or replaying its
			// content, credentials, source references or provider-generated metadata.
			var item SharedItem
			if e := json.Unmarshal(raw, &item); e != nil {
				return e
			}
			safe := SharedView{Meta: item.Meta, BaseID: item.BaseID, Kind: item.Kind, ParentID: item.ParentID, RecordID: item.RecordID, OwnerID: item.OwnerID, Archived: item.Archived, Payload: json.RawMessage(`{}`)}
			raw = mustJSON(safe)
		}
		results = append(results, raw)
	}
	switch r.Shape {
	case "entity":
		if len(results) != 1 {
			return fmt.Errorf("invalid receipt result")
		}
		*result = results[0]
	case "array":
		*result = results
	case "deleted":
		*result = map[string]bool{"deleted": true}
	case "count":
		*result = map[string]any{"count": r.Count}
	default:
		return fmt.Errorf("invalid receipt result type")
	}
	return nil
}
func (s *Service) requestList(p Principal, cursor string, limit int) (RequestPage, error) {
	out := RequestPage{Receipts: []RequestReceipt{}, Supported: append([]string{}, RequestOperations...)}
	if limit <= 0 {
		limit = 25
	}
	if limit > 100 {
		return out, Bad("Operation history accepts at most 100 rows per page.")
	}
	if cursor != "" && !entityIDPattern.MatchString(cursor) {
		return out, Bad("Invalid history cursor.")
	}
	e := s.Store.ReadAs(p, func(t *Tx) error {
		return t.store.db.With(func(c *sqlite.Conn) error {
			var before int64
			if cursor != "" {
				rows, e := c.Query(`SELECT seq FROM command_receipts WHERE actor=? AND receipt_id=?`, p.ID, cursor)
				if e != nil {
					return e
				}
				if len(rows) != 1 {
					return Bad("Invalid history cursor.")
				}
				before = rows[0]["seq"].(int64)
			}
			q := `SELECT seq,json FROM command_receipts WHERE actor=?`
			args := []any{p.ID}
			if before > 0 {
				q += ` AND seq<?`
				args = append(args, before)
			}
			q += ` ORDER BY seq DESC LIMIT ?`
			args = append(args, limit+1)
			rows, e := c.Query(q, args...)
			if e != nil {
				return e
			}
			more := len(rows) > limit
			if more {
				rows = rows[:limit]
			}
			for _, row := range rows {
				var r storedReceipt
				if e = json.Unmarshal([]byte(row["json"].(string)), &r); e != nil {
					return e
				}
				if r.Actor != p.ID {
					return fmt.Errorf("invalid receipt actor")
				}
				out.Receipts = append(out.Receipts, t.receiptSummary(p, &r))
			}
			if more {
				out.NextCursor = out.Receipts[len(out.Receipts)-1].ID
			}
			return nil
		})
	})
	return out, e
}
