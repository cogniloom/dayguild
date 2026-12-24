package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func tracked(t *testing.T, s *Service, p Principal, key, op string, args any) RequestResult {
	t.Helper()
	v, e := s.RequestCommand(p, "requests.execute", mustJSON(RequestInput{key, op, mustJSON(args)}))
	if e != nil {
		t.Fatal(e)
	}
	return v.(RequestResult)
}
func receiptRecord(t *testing.T, r RequestResult) *Record {
	t.Helper()
	v, e := decode[Record](mustJSON(r.Result))
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func TestRequestConcurrentDuplicateCommitsOnce(t *testing.T) {
	s, b := setup(t)
	args := Record{BaseID: b.ID, Title: "Once", Kind: "task", Status: "backlog", Priority: "normal"}
	const n = 16
	out := make(chan RequestResult, n)
	errs := make(chan error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, e := s.RequestCommand(admin, "requests.execute", mustJSON(RequestInput{"concurrent-request-0001", "records.save", mustJSON(args)}))
			if e != nil {
				errs <- e
			} else {
				out <- v.(RequestResult)
			}
		}()
	}
	wg.Wait()
	close(out)
	close(errs)
	for e := range errs {
		t.Fatal(e)
	}
	first, replay := 0, 0
	ids := map[string]bool{}
	for r := range out {
		if r.Replayed {
			replay++
		} else {
			first++
		}
		ids[receiptRecord(t, r).ID] = true
	}
	if first != 1 || replay != n-1 || len(ids) != 1 {
		t.Fatal(first, replay, ids)
	}
	page, e := s.requestList(admin, "", 25)
	if e != nil || len(page.Receipts) != 1 {
		t.Fatal(page, e)
	}
	if e = s.Store.Read(func(tx *Tx) error {
		if len(all[Record](tx, "record")) != 1 {
			t.Fatal("duplicate effects")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	audit, e := s.Store.Audit("", 100)
	if e != nil {
		t.Fatal(e)
	}
	count := 0
	for _, a := range audit {
		if a.Action == "record.created" {
			count++
		}
	}
	if count != 1 {
		t.Fatal("duplicate audit", count)
	}
}
func TestRequestConflictCanonicalAndRollback(t *testing.T) {
	s, b := setup(t)
	key := "canonical-request-0001"
	args := fmt.Sprintf(`{"baseId":%q,"title":"First","kind":"task","status":"backlog","priority":"normal"}`, b.ID)
	r := tracked(t, s, admin, key, "records.save", json.RawMessage(args))
	reversed := fmt.Sprintf(`{ "priority":"normal", "status":"backlog","kind":"task", "title":"First","baseId":%q}`, b.ID)
	repeat := tracked(t, s, admin, key, "records.save", json.RawMessage(reversed))
	if !repeat.Replayed || receiptRecord(t, r).ID != receiptRecord(t, repeat).ID {
		t.Fatal("not canonical")
	}
	for _, bad := range []RequestInput{{key, "records.save", []byte(strings.ReplaceAll(args, "First", "Other"))}, {key, "comments.create", []byte(`{"body":"comment","recordId":"fake"}`)}} {
		_, e := s.RequestCommand(admin, "requests.execute", mustJSON(bad))
		if StatusOf(e) != 409 {
			t.Fatal("key reuse accepted", e)
		}
	}
	_, e := s.RequestCommand(admin, "requests.execute", mustJSON(RequestInput{"invalid-create-request", "records.save", []byte(`{"title":"Invalid"}`)}))
	if e == nil {
		t.Fatal("bad mutation")
	}
	var receipt *storedReceipt
	s.Store.Read(func(tx *Tx) error {
		receipt, e = tx.loadReceipt(admin.ID, digestString("invalid-create-request"))
		return e
	})
	if e != nil || receipt != nil {
		t.Fatal("failed command left receipt", e)
	}
	r2 := tracked(t, s, admin, "invalid-create-request", "records.save", json.RawMessage(args))
	if r2.Replayed {
		t.Fatal("rejected command consumed key")
	}
}
func TestRequestReplayUsesCurrentFieldsAndPermissions(t *testing.T) {
	s, b := setup(t)
	member := Principal{ID: "member", Role: "editor"}
	_ = s.Store.Write(admin, func(tx *Tx) error {
		return tx.put("user", &User{Meta: Meta{ID: member.ID}, Name: "Member", Role: "editor"})
	})
	args := Record{BaseID: b.ID, Title: "Original", Kind: "task", Status: "backlog", Priority: "normal", Description: "Private description", Estimate: 8}
	r := tracked(t, s, member, "protected-request-0001", "records.save", args)
	rec := receiptRecord(t, r)
	rec.Title = "Current"
	if _, e := s.Execute(admin, "records.save", mustJSON(rec)); e != nil {
		t.Fatal(e)
	}
	_ = s.Store.Write(admin, func(tx *Tx) error {
		p := tx.accessPolicy()
		p.FieldRules = append(p.FieldRules, FieldRule{ID: "hide-desc", Kind: "record", Field: "description", Actions: []string{"read"}, Effect: "deny", UserID: member.ID, BaseID: b.ID})
		return tx.put("access-policy", &p)
	})
	again := tracked(t, s, member, "protected-request-0001", "records.save", args)
	text := string(mustJSON(again.Result))
	if strings.Contains(text, "Private description") || !strings.Contains(text, "Current") || !again.Replayed {
		t.Fatal("stale private response replay", text)
	}
	_ = s.Store.Write(admin, func(tx *Tx) error {
		p := tx.accessPolicy()
		p.Rules = append(p.Rules, AccessRule{ID: "deny-record", Effect: "deny", Actions: []string{"records.read"}, UserID: member.ID, BaseID: b.ID})
		return tx.put("access-policy", &p)
	})
	_, e := s.RequestCommand(member, "requests.execute", mustJSON(RequestInput{"protected-request-0001", "records.save", mustJSON(args)}))
	if StatusOf(e) != 409 {
		t.Fatal(e)
	}
	page, e := s.requestList(member, "", 25)
	if e != nil || len(page.Receipts) != 1 || page.Receipts[0].ResultAvailable || page.Receipts[0].Target != nil {
		t.Fatal("history leaked target", page, e)
	}
}
func TestRequestUserTenantAndTokenIsolation(t *testing.T) {
	s, b := setup(t)
	s.TenantID = "alpha"
	other := Principal{ID: "other", Role: "editor", TenantID: "alpha"}
	_ = s.Store.Write(admin, func(tx *Tx) error { return tx.put("user", &User{Meta: Meta{ID: other.ID}, Role: "editor"}) })
	args := Record{BaseID: b.ID, Title: "Actor scoped", Kind: "task", Status: "backlog", Priority: "normal"}
	a := tracked(t, s, admin, "shared-request-key-001", "records.save", args)
	c := tracked(t, s, other, "shared-request-key-001", "records.save", args)
	if receiptRecord(t, a).ID == receiptRecord(t, c).ID {
		t.Fatal("cross-actor replay")
	}
	page, e := s.requestList(other, "", 25)
	if e != nil || len(page.Receipts) != 1 {
		t.Fatal(page, e)
	}
	if _, e = s.requestList(other, a.Receipt.ID, 25); StatusOf(e) != 400 {
		t.Fatal("foreign cursor", e)
	}
	wrong := other
	wrong.TenantID = "beta"
	_, e = s.RequestCommand(wrong, "requests.list", []byte(`{}`))
	if StatusOf(e) != 403 {
		t.Fatal("cross tenant", e)
	}
	other.Role = "viewer"
	other.TokenScope = "read"
	_, e = s.RequestCommand(other, "requests.execute", mustJSON(RequestInput{"shared-request-key-001", "records.save", mustJSON(args)}))
	if StatusOf(e) != 403 {
		t.Fatal("scope ceiling", e)
	}
}
func TestRequestDeleteAndRemovedTargetNeverReexecuted(t *testing.T) {
	s, b := setup(t)
	v, e := s.Execute(admin, "views.save", mustJSON(View{BaseID: b.ID, Name: "Disposable", Type: "table", Density: "compact"}))
	if e != nil {
		t.Fatal(e)
	}
	view := v.(*View)
	args := map[string]any{"id": view.ID, "version": view.Version}
	tracked(t, s, admin, "delete-view-request-1", "views.delete", args)
	repeat := tracked(t, s, admin, "delete-view-request-1", "views.delete", args)
	if !repeat.Replayed {
		t.Fatal("delete was repeated")
	}
	created := tracked(t, s, admin, "saved-view-request-01", "views.save", View{BaseID: b.ID, Name: "Another", Type: "table", Density: "compact"})
	var saved View
	_ = json.Unmarshal(mustJSON(created.Result), &saved)
	if _, e = s.Execute(admin, "views.delete", mustJSON(map[string]any{"id": saved.ID, "version": saved.Version})); e != nil {
		t.Fatal(e)
	}
	_, e = s.RequestCommand(admin, "requests.execute", mustJSON(RequestInput{"saved-view-request-01", "views.save", mustJSON(View{BaseID: b.ID, Name: "Another", Type: "table", Density: "compact"})}))
	if StatusOf(e) != 409 {
		t.Fatal("deleted result was recreated", e)
	}
}
func TestRequestRestartSnapshotPaginationAndNoPayloadRetention(t *testing.T) {
	s, b := setup(t)
	for i := 0; i < 5; i++ {
		tracked(t, s, admin, fmt.Sprintf("pagination-key-%04d", i), "records.save", Record{BaseID: b.ID, Title: "Private body marker", Kind: "task", Status: "backlog", Priority: "normal"})
	}
	p, e := s.requestList(admin, "", 2)
	if e != nil || len(p.Receipts) != 2 || p.NextCursor == "" {
		t.Fatal(p, e)
	}
	p2, e := s.requestList(admin, p.NextCursor, 2)
	if e != nil || len(p2.Receipts) != 2 || p2.Receipts[0].ID == p.Receipts[0].ID {
		t.Fatal(p2, e)
	}
	path := filepath.Join(t.TempDir(), "copy.db")
	if e = s.Store.Backup(path); e != nil {
		t.Fatal(e)
	}
	db, e := sqlite.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	_ = db.With(func(c *sqlite.Conn) error {
		rows, e := c.Query(`SELECT json FROM command_receipts`)
		if e != nil {
			return e
		}
		for _, row := range rows {
			if strings.Contains(row["json"].(string), "Private body marker") || strings.Contains(row["json"].(string), "pagination-key") {
				t.Fatal("retained submitted content")
			}
		}
		return nil
	})
	db.Close()
	st, e := NewStore(path)
	if e != nil {
		t.Fatal(e)
	}
	st.Close()
	st, e = NewStore(path)
	if e != nil {
		t.Fatal(e)
	}
	defer st.Close()
	restored := &Service{Store: st}
	r := tracked(t, restored, admin, "pagination-key-0000", "records.save", Record{BaseID: b.ID, Title: "Private body marker", Kind: "task", Status: "backlog", Priority: "normal"})
	if !r.Replayed {
		t.Fatal("restart/snapshot forgot receipt")
	}
}
func TestRequestSQLFailureRollsBackEntityAndReceipt(t *testing.T) {
	s, b := setup(t)
	if e := s.Store.db.With(func(c *sqlite.Conn) error {
		return c.Exec(`CREATE TRIGGER reject_receipt BEFORE INSERT ON command_receipts BEGIN SELECT RAISE(ABORT,'injected failure'); END`)
	}); e != nil {
		t.Fatal(e)
	}
	_, e := s.RequestCommand(admin, "requests.execute", mustJSON(RequestInput{"injected-failure-key1", "records.save", mustJSON(Record{BaseID: b.ID, Title: "Never committed", Kind: "task", Status: "backlog", Priority: "normal"})}))
	if e == nil || !strings.Contains(e.Error(), "injected failure") {
		t.Fatal("expected SQL failure", e)
	}
	s.Store.Read(func(tx *Tx) error {
		if len(all[Record](tx, "record")) != 0 {
			t.Fatal("memory committed partial write")
		}
		return nil
	})
	s.Store.db.With(func(c *sqlite.Conn) error {
		rows, e := c.Query(`SELECT count(*) AS n FROM entities WHERE kind='record'`)
		if e == nil && rows[0]["n"] != int64(0) {
			t.Fatal("SQL committed partial write")
		}
		return e
	})
}
func TestRequestInputBoundary(t *testing.T) {
	for _, raw := range []string{`null`, `[]`, `{"x":1,"x":2}`, `{"nested":{"x":1,"x":2}}`, `{} {}`, strings.Repeat("[", 66) + strings.Repeat("]", 66)} {
		if _, e := canonicalArguments([]byte(raw)); e == nil {
			t.Fatal("accepted", raw)
		}
	}
	a, e := canonicalArguments([]byte(`{"x":9007199254740993}`))
	if e != nil || !strings.Contains(string(a), "9007199254740993") {
		t.Fatal("lost precision", string(a), e)
	}
	s, _ := setup(t)
	for _, op := range []string{"tokens.create", "users.save", "security.password", "iam.save", "github.action", "requests.execute", "identity.invitations.create"} {
		_, e := s.RequestCommand(admin, "requests.execute", mustJSON(RequestInput{"unsupported-request1", op, []byte(`{}`)}))
		if StatusOf(e) != 400 {
			t.Fatal(op, e)
		}
	}
}
func TestStoreExclusiveWriterAndClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	one, e := NewStore(path)
	if e != nil {
		t.Fatal(e)
	}
	defer one.Close()
	if other, e := NewStore(path); e == nil {
		other.Close()
		t.Fatal("second live projection allowed")
	}
	alias := filepath.Join(filepath.Dir(path), "alias.db")
	if e = os.Link(path, alias); e != nil {
		t.Fatal(e)
	}
	if other, e := NewStore(alias); e == nil {
		other.Close()
		t.Fatal("hard-link bypass")
	}
	if e = one.Close(); e != nil {
		t.Fatal(e)
	}
	if e = one.Read(func(*Tx) error { return nil }); e == nil {
		t.Fatal("closed store served state")
	}
	two, e := NewStore(path)
	if e != nil {
		t.Fatal(e)
	}
	two.Close()
}
func TestRequestNoReceiptForRejectedSideEffect(t *testing.T) {
	s, _ := setup(t)
	call := &mutationCall{keyHash: digestString("rollback-scope-key"), fingerprint: "x", operation: "records.save"}
	var result any
	want := errors.New("reject transaction")
	e := s.writeRequest(admin, call, &result, func(tx *Tx) error {
		if e := tx.put("record", &Record{Meta: Meta{ID: "orphan"}}); e != nil {
			return e
		}
		return want
	})
	if !errors.Is(e, want) {
		t.Fatal(e)
	}
	s.Store.Read(func(tx *Tx) error {
		r, e := tx.loadReceipt(admin.ID, call.keyHash)
		if e != nil || r != nil {
			t.Fatal("receipt committed on error", e)
		}
		return nil
	})
}

// Exercise the entire exported allowlist so new result shapes cannot silently
// commit an effect without a valid receipt or fail only on a user's first retry.
func TestRequestEverySupportedMutationShape(t *testing.T) {
	s, b := setup(t)
	seen := map[string]bool{}
	apply := func(op string, args any) RequestResult {
		t.Helper()
		key := fmt.Sprintf("all-shapes-%03d-%s", len(seen), op)
		key = strings.ReplaceAll(key, ".", "-")
		first := tracked(t, s, admin, key, op, args)
		before := s.Store.Revision()
		again := tracked(t, s, admin, key, op, args)
		if first.Replayed || !again.Replayed || first.Receipt.ID != again.Receipt.ID || before != s.Store.Revision() {
			t.Fatal("replay changed state", op)
		}
		if string(mustJSON(first.Result)) != string(mustJSON(again.Result)) {
			t.Fatal("result shape drift", op, string(mustJSON(first.Result)), string(mustJSON(again.Result)))
		}
		seen[op] = true
		return first
	}
	apply("bases.create", map[string]any{"kind": "project", "name": "Additional base", "prefix": "ADD"})
	apply("bases.save", b)
	apply("records.import", recordImport{BaseID: b.ID, BaseVersion: b.Version + 1, Rows: []importRow{{Title: "Imported task", Kind: "task", Status: "backlog", Priority: "normal"}}})
	r := receiptRecord(t, apply("records.save", Record{BaseID: b.ID, Title: "First item", Kind: "task", Status: "backlog", Priority: "normal"}))
	second := receiptRecord(t, tracked(t, s, admin, "all-shapes-second-item", "records.save", Record{BaseID: b.ID, Title: "Second item", Kind: "task", Status: "backlog", Priority: "normal"}))
	apply("records.batch", map[string]any{"ids": []string{r.ID}, "versions": map[string]int64{r.ID: r.Version}, "field": "priority", "value": "high"})
	var view View
	_ = json.Unmarshal(mustJSON(apply("views.save", View{BaseID: b.ID, Name: "Tracked view", Type: "table", Density: "compact"}).Result), &view)
	apply("views.delete", map[string]any{"id": view.ID, "version": view.Version})
	var resource Resource
	_ = json.Unmarshal(mustJSON(apply("resources.save", Resource{Name: "Team member", Color: "#13795b", Kind: "person", HoursPerDay: 8, Weekdays: []int{1, 2, 3, 4, 5}, Rate: 100}).Result), &resource)
	var dep Dependency
	_ = json.Unmarshal(mustJSON(apply("dependencies.save", Dependency{From: r.ID, To: second.ID}).Result), &dep)
	apply("dependencies.delete", map[string]any{"id": dep.ID, "version": dep.Version})
	apply("times.save", TimeEntry{RecordID: r.ID, ResourceID: resource.ID, Date: "2026-09-07", Hours: 1, Note: "Delivery"})
	apply("comments.create", map[string]any{"recordId": r.ID, "body": "A useful update"})
	apply("automations.save", Rule{BaseID: b.ID, Name: "Mark new tasks", Trigger: "record.created", ActionField: "priority", ActionValue: "high"})
	apply("documents.save", Document{BaseID: b.ID, Title: "Working agreement", Body: "Only one copy"})
	apply("baselines.create", map[string]any{"baseId": b.ID, "name": "Delivery commitment"})
	pipeline := Pipeline{BaseID: b.ID, Name: "Verification", Ref: "main", Enabled: true, Steps: []Step{{ID: "check", Name: "Check", Command: "true", Stage: "ci", Timeout: 30}}}
	var pipe Pipeline
	_ = json.Unmarshal(mustJSON(apply("pipelines.save", pipeline).Result), &pipe)
	var run Run
	_ = json.Unmarshal(mustJSON(apply("pipelines.run", map[string]any{"id": pipe.ID, "recordId": r.ID}).Result), &run)
	apply("runs.cancel", map[string]any{"id": run.ID, "version": run.Version})
	// Active approval lease is supplied by the real runner in production. This
	// fixture isolates receipt replay from execution of external commands.
	if e := s.Store.Write(admin, func(tx *Tx) error {
		run.ID = ID()
		run.Version = 0
		run.Status = "approval"
		run.CancelRequested = false
		run.LeaseHash = "private-lease-canary"
		run.LeaseUntil = "2099-01-01T00:00:00Z"
		return tx.put("run", &run)
	}); e != nil {
		t.Fatal(e)
	}
	approval := apply("runs.approve", map[string]any{"id": run.ID, "version": run.Version})
	if strings.Contains(string(mustJSON(approval)), "private-lease-canary") {
		t.Fatal("lease leaked")
	}
	var current *Record
	if e := s.Store.Read(func(tx *Tx) error { var e error; current, e = get[Record](tx, "record", second.ID); return e }); e != nil {
		t.Fatal(e)
	}
	apply("records.archive", map[string]any{"id": current.ID, "version": current.Version, "archived": true})
	// Shared commands all return the same safe SharedView receipt shape. Domain
	// command validation has separate fixtures; exercise each registered receipt
	// identity here, including replay projection and atomic effect suppression.
	for _, op := range RequestOperations {
		if seen[op] {
			continue
		}
		var result any
		call := &mutationCall{keyHash: "shape-" + op, fingerprint: "same", operation: op}
		n := 0
		fn := func(tx *Tx) error {
			n++
			item := &SharedItem{BaseID: b.ID, Kind: "brand", Payload: []byte(`{}`)}
			if e := tx.put(SharedEntityKind, item); e != nil {
				return e
			}
			result = sharedView(item, "")
			return nil
		}
		if e := s.writeRequest(admin, call, &result, fn); e != nil {
			t.Fatal(op, e)
		}
		if e := s.writeRequest(admin, call, &result, fn); e != nil {
			t.Fatal(op, e)
		}
		if n != 1 || !call.replayed {
			t.Fatal(op, "mutation repeated")
		}
		var v SharedView
		if e := json.Unmarshal(mustJSON(result), &v); e != nil || v.ID == "" {
			t.Fatal(op, "missing safe result ID", e)
		}
		seen[op] = true
	}
	for _, op := range RequestOperations {
		if !seen[op] {
			t.Fatal("missing tracked command test", op)
		}
	}
}

func TestRequestAgentStartDoesNotDuplicate(t *testing.T) {
	s, id := dispatchFixture(t)
	var a AgentRunInput
	if e := s.Store.Read(func(tx *Tx) error {
		i, e := sharedGet(tx, id)
		if e != nil {
			return e
		}
		d := runPayload(i)
		a = AgentRunInput{BaseID: i.BaseID, RoleID: d.RoleID, ConnectionID: d.ConnectionID, DeadlineSeconds: 60, Input: "request input"}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	first := tracked(t, s, admin, "shared-start-idempotency", "agentRuns.start", a)
	rev := s.Store.Revision()
	again := tracked(t, s, admin, "shared-start-idempotency", "agentRuns.start", a)
	var one, two SharedView
	if e := json.Unmarshal(mustJSON(first.Result), &one); e != nil {
		t.Fatal(e)
	}
	if e := json.Unmarshal(mustJSON(again.Result), &two); e != nil {
		t.Fatal(e)
	}
	if !again.Replayed || one.ID == "" || one.ID != two.ID || rev != s.Store.Revision() {
		t.Fatal("duplicate run", one.ID, two.ID)
	}
}
