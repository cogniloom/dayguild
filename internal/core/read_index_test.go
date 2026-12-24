package core

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

func sameRead(t *testing.T, s *Service, p Principal, q Query) QueryResult {
	t.Helper()
	var indexed, full QueryResult
	var gotErr, wantErr error
	e := s.Store.ReadAs(p, func(tx *Tx) error {
		indexed, gotErr = queryMode(tx, q, true)
		// Each path receives a fresh transaction-local context and policy view.
		ref := &Tx{store: tx.store, changes: tx.changes, reader: tx.reader, policy: tx.policy}
		full, wantErr = queryMode(ref, q, false)
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	if (gotErr == nil) != (wantErr == nil) || gotErr != nil && (StatusOf(gotErr) != StatusOf(wantErr) || gotErr.Error() != wantErr.Error()) {
		t.Fatalf("query error mismatch indexed=%v exhaustive=%v", gotErr, wantErr)
	}
	if gotErr != nil {
		return indexed
	}
	actual := indexed
	actual.Diagnostics = nil
	// Compare wire semantics, including null projections, not Go map iteration.
	var a, b any
	json.Unmarshal(mustJSON(actual), &a)
	json.Unmarshal(mustJSON(full), &b)
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("indexed query differs from exhaustive read\n%s\n%s", mustJSON(actual), mustJSON(full))
	}
	if indexed.Diagnostics == nil || indexed.Diagnostics.Engine != "indexed-graph" {
		t.Fatal("missing indexed query provenance")
	}
	return indexed
}

func addUnrelated(t testing.TB, s *Service, b *Base, count int) {
	t.Helper()
	if e := s.Store.Write(admin, func(tx *Tx) error {
		for i := 0; i < count; i++ {
			r := &Record{Meta: Meta{ID: fmt.Sprintf("unrelated-%07d", i)}, BaseID: b.ID, Key: fmt.Sprintf("OTH-%07d", i), Title: "Unrelated work", Kind: "task", Status: "backlog", Priority: "normal", Fields: map[string]any{}, Estimate: 2, Position: float64(i)}
			if e := tx.put("record", r); e != nil {
				return e
			}
			if e := tx.put("comment", &Comment{Meta: Meta{ID: fmt.Sprintf("other-comment-%07d", i)}, RecordID: r.ID, Body: "Not part of the requested record"}); e != nil {
				return e
			}
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}

func TestIndexedProjectAndDetailAvoidUnrelatedWork(t *testing.T) {
	s, b := setup(t)
	other, e := s.CreateBase(admin, "project", "Other", "OTH", "")
	if e != nil {
		t.Fatal(e)
	}
	a := rec(t, s, b, "One item", 4)
	rec(t, s, b, "Another item", 2)
	addUnrelated(t, s, other, 1200)
	q := sameRead(t, s, admin, Query{BaseID: b.ID, Limit: 1})
	if q.Total != 2 || q.Diagnostics.EvaluatedRecords != 2 || q.Diagnostics.VisibleCandidates != 2 {
		t.Fatal(q.Diagnostics)
	}
	// Traverse multiple SQL pages, not only the small target project.
	seen := map[string]bool{}
	if e := s.Store.Read(func(tx *Tx) error {
		return tx.indexedEach("record", "baseId", []string{other.ID, other.ID}, func(id string) error {
			if seen[id] {
				t.Fatal("candidate repeated across pages", id)
			}
			seen[id] = true
			return nil
		})
	}); e != nil {
		t.Fatal(e)
	}
	if len(seen) != 1200 {
		t.Fatalf("paged lookup lost candidates: %d", len(seen))
	}
	d := call(t, s, "records.get", map[string]string{"id": a.ID}).(map[string]any)
	p := d["diagnostics"].(QueryDiagnostics)
	if p.EvaluatedRecords != 1 || p.RelatedRows != 0 || len(d["comments"].([]*Comment)) != 0 {
		t.Fatal("detail scanned unrelated objects", p)
	}
}

func TestIndexedCalculationClosureParity(t *testing.T) {
	s, b, other, member, iam := accessFixture(t)
	b.Fields = append(b.Fields, Field{ID: "linked", Name: "Linked work", Type: "relation"}, Field{ID: "linked_hours", Name: "Linked effort", Type: "rollup", RelationField: "linked", TargetField: "estimate", Aggregate: "sum"}, Field{ID: "forecast", Name: "Forecast", Type: "formula", Formula: "linked_hours + estimate"})
	b = call(t, s, "bases.save", b).(*Base)
	parent := rec(t, s, b, "Parent", 0)
	child := rec(t, s, b, "Child", 5)
	child.ParentID = parent.ID
	child = call(t, s, "records.save", child).(*Record)
	grand := rec(t, s, b, "Grandchild", 3)
	grand.ParentID = child.ID
	grand = call(t, s, "records.save", grand).(*Record)
	peer := rec(t, s, other, "Linked outside project", 7)
	parent.Fields["linked"] = []string{peer.ID}
	parent = call(t, s, "records.save", parent).(*Record)
	predecessor := rec(t, s, other, "Predecessor", 4)
	call(t, s, "dependencies.save", Dependency{From: predecessor.ID, To: grand.ID})
	resource := resource(t, s)
	call(t, s, "times.save", TimeEntry{RecordID: grand.ID, ResourceID: resource.ID, Date: "2026-09-07", Hours: 2})
	call(t, s, "comments.create", map[string]any{"recordId": parent.ID, "body": "Scoped discussion"})
	archive := rec(t, s, b, "Archived child", 100)
	archive.ParentID = parent.ID
	archive = call(t, s, "records.save", archive).(*Record)
	call(t, s, "records.archive", map[string]any{"id": archive.ID, "version": archive.Version, "archived": true})
	queries := []Query{{BaseID: b.ID}, {BaseID: b.ID, ShowArchived: true}, {BaseID: b.ID, Search: "child", SortBy: "forecastCost", SortDir: "desc", Limit: 1}, {BaseID: b.ID, Filters: []Filter{{Field: "estimate", Op: "gte", Value: 3}}, SortBy: "fields.forecast"}, {BaseID: b.ID, Offset: 100000}, {BaseID: other.ID}, {IncludeChildren: true}, {ShowArchived: true}}
	for _, p := range []Principal{admin, member} {
		for i, q := range queries {
			t.Run(fmt.Sprintf("%s/%d", p.ID, i), func(t *testing.T) { sameRead(t, s, p, q) })
		}
	}
	for _, p := range []Principal{admin, member} {
		actual := as(t, s, p, "records.get", map[string]string{"id": grand.ID}).(map[string]any)["record"].(*Computed)
		var expected *Computed
		s.Store.ReadAs(p, func(tx *Tx) error { expected = compute(tx)[grand.ID]; return nil })
		if !reflect.DeepEqual(projectedMap(actual), projectedMap(expected)) {
			t.Fatal("record closure mismatch")
		}
	}
	// A field-denied relation must not admit outside data into diagnostics.
	iam.FieldRules = []FieldRule{{ID: "hide-links", Name: "Private links", Kind: "record", Field: "fields.linked", Effect: "deny", UserID: member.ID, BaseID: b.ID, Actions: []string{"read"}}}
	savePolicy(t, s, iam)
	sameRead(t, s, member, Query{BaseID: b.ID})
}

func TestIndexedFieldsPreserveGlobalRateMaskAndDeniedFilters(t *testing.T) {
	s, b, r, p, iam := fieldFixture(t)
	unused := resource(t, s)
	iam.FieldRules = append(iam.FieldRules, FieldRule{ID: "private-rate", Name: "Private rate", Kind: "resource", Field: "rate", RecordID: unused.ID, UserID: p.ID, Effect: "deny", Actions: []string{"read"}})
	savePolicy(t, s, iam)
	q := sameRead(t, s, p, Query{BaseID: b.ID})
	if q.Diagnostics.EvaluatedRecords != 1 {
		t.Fatal(q.Diagnostics)
	}
	if !fieldHidden(q.Records[0].FieldAccess, "cost") {
		t.Fatal("indexed read bypassed conservative tenant-directory rate masking")
	}
	for _, field := range []string{"fields.confidential", "fields.derived_secret", "cost"} {
		sameRead(t, s, p, Query{BaseID: b.ID, SortBy: field, Search: "not-found"})
	}
	if memberDetail(t, s, p, r.ID).Cost != 0 {
		t.Fatal("hidden cost materialized")
	}
}

func TestIndexedCandidateCountsExcludeDeniedRecords(t *testing.T) {
	s, b, _, p, iam := accessFixture(t)
	a := rec(t, s, b, "Allowed", 1)
	denied := rec(t, s, b, "Never count this", 999)
	iam.Rules = []AccessRule{{ID: "deny-one", Name: "Hidden record", Effect: "deny", Actions: []string{"records.read"}, UserID: p.ID, BaseID: b.ID, RecordID: denied.ID}}
	savePolicy(t, s, iam)
	s.Store.readLimits.records = 1
	q := as(t, s, p, "records.list", Query{BaseID: b.ID}).(QueryResult)
	if q.Total != 1 || q.Records[0].ID != a.ID || q.Diagnostics.VisibleCandidates != 1 || q.Diagnostics.EvaluatedRecords != 1 {
		t.Fatal("permission projection did not precede budgets/counts", q.Diagnostics)
	}
	reject(t, s, p, "records.get", map[string]string{"id": denied.ID}, 404)
	if strings.Contains(string(mustJSON(q)), denied.ID) {
		t.Fatal("hidden identifier leaked")
	}
}

func TestIndexedGraphBudgetReturnsNoPartialResult(t *testing.T) {
	s, b := setup(t)
	parent := rec(t, s, b, "Parent", 0)
	child := rec(t, s, b, "Child", 8)
	child.ParentID = parent.ID
	call(t, s, "records.save", child)
	s.Store.readLimits.records = 1
	for _, op := range []string{"records.list", "records.get"} {
		data := mustJSON(Query{BaseID: b.ID})
		if op == "records.get" {
			data = mustJSON(map[string]string{"id": parent.ID})
		}
		out, e := s.Execute(admin, op, data)
		if StatusOf(e) != 422 {
			t.Fatalf("wanted bounded error: %s %v", op, e)
		}
		// The service may return its zero-value envelope internally, never data.
		if q, ok := out.(QueryResult); ok && (q.Total != 0 || len(q.Records) != 0 || q.Diagnostics != nil) {
			t.Fatal("partial query escaped")
		}
	}
}

func TestIndexedReadCancellationAndConfiguration(t *testing.T) {
	s, b := setup(t)
	r := rec(t, s, b, "Cancelled read", 1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, op := range []string{"records.list", "records.get"} {
		arg := mustJSON(Query{BaseID: b.ID})
		if op == "records.get" {
			arg = mustJSON(map[string]string{"id": r.ID})
		}
		_, e := s.ExecuteContext(ctx, admin, op, arg)
		if StatusOf(e) != 408 {
			t.Fatalf("%s failed to honor cancellation: %v", op, e)
		}
	}
	for _, value := range []string{"-1", "0", "99999999", "not-a-number"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("STRATA_QUERY_MAX_RECORDS", value)
			if _, e := loadReadLimits(); e == nil {
				t.Fatal("invalid operator limit accepted")
			}
		})
	}
	t.Setenv("STRATA_QUERY_MAX_RECORDS", "30000")
	t.Setenv("STRATA_QUERY_TIMEOUT_SECONDS", "6")
	limits, e := loadReadLimits()
	if e != nil || limits.records != 30000 || limits.timeout != 6*time.Second {
		t.Fatal(limits, e)
	}
}

func TestIndexedLookupsUseCanonicalIndexes(t *testing.T) {
	s, b := setup(t)
	r := rec(t, s, b, "Indexed", 1)
	if e := s.Store.db.With(func(c *sqlite.Conn) error {
		for field, expr := range readIndexFields {
			rows, e := c.Query(`EXPLAIN QUERY PLAN SELECT id FROM entities WHERE kind=? AND `+expr+`=? AND id>? ORDER BY id LIMIT 512`, "record", r.ID, "")
			if e != nil {
				return e
			}
			if len(rows) != 1 {
				t.Fatal(rows)
			}
			plan := rows[0]["detail"].(string)
			if !strings.Contains(plan, "SEARCH") || !strings.Contains(plan, "_lookup") {
				t.Fatalf("%s did not use a search index: %s", field, plan)
			}
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}

func TestIndexedWritesRollbackAndSnapshotParity(t *testing.T) {
	s, b := setup(t)
	r := rec(t, s, b, "Before", 1)
	var ids []string
	list := func(tx *Tx) error {
		return tx.indexedEach("record", "parentId", []string{r.ID}, func(id string) error { ids = append(ids, id); return nil })
	}
	child := rec(t, s, b, "Child", 2)
	e := s.Store.Write(admin, func(tx *Tx) error {
		x := clone(*child)
		x.ParentID = r.ID
		if e := tx.put("record", &x); e != nil {
			return e
		}
		if e := list(tx); e != nil {
			return e
		}
		if !reflect.DeepEqual(ids, []string{child.ID}) {
			t.Fatal("staged graph was stale", ids)
		}
		return Bad("rollback fixture")
	})
	if StatusOf(e) != 400 {
		t.Fatal(e)
	}
	ids = nil
	s.Store.Read(list)
	if len(ids) != 0 {
		t.Fatal("rolled-back index was visible")
	}
	child.ParentID = r.ID
	child = call(t, s, "records.save", child).(*Record)
	snapshot := filepath.Join(t.TempDir(), "index-snapshot.db")
	if e := s.Store.Backup(snapshot); e != nil {
		t.Fatal(e)
	}
	restored, e := NewStore(snapshot)
	if e != nil {
		t.Fatal(e)
	}
	defer restored.Close()
	sameRead(t, &Service{Store: restored}, admin, Query{BaseID: b.ID})
	if d := detail(t, &Service{Store: restored}, r.ID); d.ChildCount != 1 || d.RollupEstimate != 2 {
		t.Fatal("snapshot omitted indexed relationships", d)
	}
	child.ParentID = ""
	call(t, s, "records.save", child)
	ids = nil
	s.Store.Read(list)
	if len(ids) != 0 {
		t.Fatal("changed relationship left stale index entries")
	}
}

func TestIndexedSavedFilterCombinedLimit(t *testing.T) {
	s, b := setup(t)
	filters := make([]Filter, 20)
	for i := range filters {
		filters[i] = Filter{Field: "priority", Op: "eq", Value: "normal"}
	}
	view := call(t, s, "views.save", View{BaseID: b.ID, Name: "Many filters", Type: "table", Density: "compact", Filters: filters}).(*View)
	fail(t, s, "records.list", Query{ViewID: view.ID, Filters: filters}, 400)
}

func BenchmarkIndexedProjectRead(b *testing.B) {
	s, base := setup(b)
	// Both algorithms get the same test-only budget, so the slower oracle can
	// finish when the runner is busy. Production defaults remain unchanged.
	s.Store.readLimits.timeout = time.Minute
	other, e := s.CreateBase(admin, "project", "Other", "OTH", "")
	if e != nil {
		b.Fatal(e)
	}
	for i := 0; i < 10; i++ {
		rec(b, s, base, fmt.Sprintf("Visible %d", i), float64(i))
	}
	addUnrelated(b, s, other, 10000)
	for _, indexed := range []bool{false, true} {
		name := "exhaustive"
		if indexed {
			name = "indexed"
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if e := s.Store.ReadAs(admin, func(tx *Tx) error {
					q, e := queryMode(tx, Query{BaseID: base.ID}, indexed)
					if e != nil {
						return e
					}
					if q.Total != 10 {
						b.Fatal(q.Total)
					}
					return nil
				}); e != nil {
					b.Fatal(e)
				}
			}
		})
	}
}

func TestIndexedRepeatedQueriesRemainDeterministic(t *testing.T) {
	s, b := setup(t)
	for i := 0; i < 20; i++ {
		rec(t, s, b, "Same title", 1)
	}
	var previous []string
	for i := 0; i < 5; i++ {
		q := sameRead(t, s, admin, Query{BaseID: b.ID, SortBy: "title", Limit: 3, Offset: 4})
		ids := []string{}
		for _, r := range q.Records {
			ids = append(ids, r.ID)
		}
		if i > 0 && !reflect.DeepEqual(ids, previous) {
			t.Fatal("pagination is unstable")
		}
		previous = ids
	}
	// Index key pagination must never repeat IDs even over multiple SQL pages.
	var ids []string
	s.Store.Read(func(tx *Tx) error {
		return tx.indexedEach("record", "baseId", []string{b.ID, b.ID}, func(id string) error { ids = append(ids, id); return nil })
	})
	sort.Strings(ids)
	if len(ids) != 20 {
		t.Fatal(ids)
	}
	for i := 1; i < len(ids); i++ {
		if ids[i] == ids[i-1] {
			t.Fatal("duplicate candidate")
		}
	}
}
