package core

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var admin = Principal{ID: "admin", Name: "Test administrator", Role: "admin"}

func setup(t testing.TB) (*Service, *Base) {
	t.Helper()
	st, e := NewStore(filepath.Join(t.TempDir(), "test.db"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { st.Close() })
	s := &Service{Store: st}
	e = st.Write(admin, func(tx *Tx) error {
		return tx.put("user", &User{Meta: Meta{ID: "admin"}, Name: "Admin", Email: "admin@example.test", Role: "admin", PasswordHash: "fixture"})
	})
	if e != nil {
		t.Fatal(e)
	}
	b, e := s.CreateBase(admin, "project", "Test project", "TST", "")
	if e != nil {
		t.Fatal(e)
	}
	return s, b
}
func call(t testing.TB, s *Service, op string, arg any) any {
	t.Helper()
	data, _ := json.Marshal(arg)
	v, e := s.Execute(admin, op, data)
	if e != nil {
		t.Fatalf("%s: %v", op, e)
	}
	return v
}
func fail(t testing.TB, s *Service, op string, arg any, status int) {
	t.Helper()
	data, _ := json.Marshal(arg)
	_, e := s.Execute(admin, op, data)
	if e == nil || StatusOf(e) != status {
		t.Fatalf("%s wanted %d, got %v", op, status, e)
	}
}
func rec(t testing.TB, s *Service, b *Base, title string, hours float64) *Record {
	t.Helper()
	return call(t, s, "records.save", Record{BaseID: b.ID, Title: title, Kind: "task", Status: "backlog", Priority: "normal", Estimate: hours}).(*Record)
}
func resource(t testing.TB, s *Service) *Resource {
	t.Helper()
	return call(t, s, "resources.save", Resource{Name: "Engineer", Kind: "person", HoursPerDay: 8, Weekdays: []int{1, 2, 3, 4, 5}, Rate: 100, Color: "#13795b"}).(*Resource)
}
func detail(t testing.TB, s *Service, id string) *Computed {
	t.Helper()
	return call(t, s, "records.get", map[string]any{"id": id}).(map[string]any)["record"].(*Computed)
}
func TestRecordsPersistAndConflicts(t *testing.T) {
	s, b := setup(t)
	r := rec(t, s, b, "Unicode 日本語 & <script>", 8)
	if r.Key != "TST-001" || r.Version != 1 {
		t.Fatal(r)
	}
	stale := clone(*r)
	r.Title = "Revised"
	r = call(t, s, "records.save", r).(*Record)
	fail(t, s, "records.save", stale, 409)
	if detail(t, s, r.ID).Title != "Revised" {
		t.Fatal("lost update")
	}
	snapshot := filepath.Join(t.TempDir(), "copy.db")
	if e := s.Store.Backup(snapshot); e != nil {
		t.Fatal(e)
	}
	other, e := NewStore(snapshot)
	if e != nil {
		t.Fatal(e)
	}
	defer other.Close()
	if detail(t, &Service{Store: other}, r.ID).Title != "Revised" {
		t.Fatal("not durable")
	}
}
func TestViewerCannotWrite(t *testing.T) {
	s, b := setup(t)
	data, _ := json.Marshal(Record{BaseID: b.ID, Title: "Denied"})
	_, e := s.Execute(Principal{Role: "viewer"}, "records.save", data)
	if StatusOf(e) != 403 {
		t.Fatal(e)
	}
}
func TestHierarchyRollupAndActuals(t *testing.T) {
	s, b := setup(t)
	parent := rec(t, s, b, "Epic", 99)
	r := resource(t, s)
	child := call(t, s, "records.save", Record{BaseID: b.ID, Title: "Child", Kind: "task", Status: "active", Priority: "normal", ParentID: parent.ID, Estimate: 8, Assignees: []string{r.ID}}).(*Record)
	call(t, s, "times.save", TimeEntry{RecordID: child.ID, ResourceID: r.ID, Date: "2026-09-07", Hours: 2})
	d := detail(t, s, parent.ID)
	if d.Estimate != 0 || d.RollupEstimate != 8 || d.ActualHours != 2 || d.Cost != 200 {
		t.Fatal(d)
	}
	fail(t, s, "times.save", TimeEntry{RecordID: parent.ID, ResourceID: r.ID, Date: "2026-09-07", Hours: 1}, 400)
	child.ParentID = child.ID
	fail(t, s, "records.save", child, 400)
}
func TestTimedZeroEstimateCannotBecomeSummary(t *testing.T) {
	s, b := setup(t)
	p := rec(t, s, b, "Existing actual", 0)
	r := resource(t, s)
	call(t, s, "times.save", TimeEntry{RecordID: p.ID, ResourceID: r.ID, Date: "2026-09-07", Hours: 1})
	fail(t, s, "records.save", Record{BaseID: b.ID, Title: "Would hide actual", Kind: "task", Status: "backlog", Priority: "normal", ParentID: p.ID}, 400)
}
func TestSchemaRejectsInvalidExistingData(t *testing.T) {
	s, b := setup(t)
	rec(t, s, b, "Existing", 2)
	oldRevision := s.Store.Revision()
	b.Fields = append(b.Fields, Field{ID: "required_text", Name: "Required", Type: "text", Required: true})
	fail(t, s, "bases.save", b, 400)
	if s.Store.Revision() != oldRevision {
		t.Fatal("partial schema write")
	}
}
func TestFormulaValidationAndCalculation(t *testing.T) {
	s, b := setup(t)
	b.Fields = []Field{{ID: "value", Name: "Value", Type: "number"}, {ID: "score", Name: "Score", Type: "formula", Formula: "round(value * 2 / max(1, estimate))"}}
	b = call(t, s, "bases.save", b).(*Base)
	r := call(t, s, "records.save", Record{BaseID: b.ID, Title: "Calculated", Kind: "task", Status: "backlog", Priority: "normal", Estimate: 4, Fields: map[string]any{"value": 12}}).(*Record)
	d := detail(t, s, r.ID)
	if d.ComputedFields["score"] != float64(6) {
		t.Fatal(d.ComputedFields)
	}
	r.Fields["score"] = 100
	fail(t, s, "records.save", r, 400)
	b.Fields[1].Formula = "missing+1"
	fail(t, s, "bases.save", b, 400)
}
func TestFormulaErrorsPropagate(t *testing.T) {
	s, b := setup(t)
	b.Fields = []Field{{ID: "den", Name: "Denominator", Type: "number"}, {ID: "a", Name: "First", Type: "formula", Formula: "1 / den"}, {ID: "b", Name: "Second", Type: "formula", Formula: "a + 1"}}
	b = call(t, s, "bases.save", b).(*Base)
	r := rec(t, s, b, "Divide by zero", 1)
	for i := 0; i < 20; i++ {
		d := detail(t, s, r.ID)
		if len(d.FieldErrors) != 2 || d.ComputedFields["a"] != nil || d.ComputedFields["b"] != nil {
			t.Fatal(d.ComputedFields, d.FieldErrors)
		}
	}
}
func TestFormulaLanguage(t *testing.T) {
	for _, v := range []struct {
		expr string
		want float64
	}{{"2+3*4", 14}, {"max(2,9)-abs(-3)", 6}, {"ceil(2.1)+floor(4.8)", 7}} {
		t.Run(v.expr, func(t *testing.T) {
			n, e := Formula(v.expr, func(string) (float64, error) { return 0, nil })
			if e != nil || n != v.want {
				t.Fatal(n, e)
			}
		})
	}
	for _, expr := range []string{"1/0", "os.Exit(1)", "a[1]", "foo(1)", "\"x\"", "1 << 40"} {
		t.Run("reject_"+expr, func(t *testing.T) {
			if _, e := Formula(expr, func(string) (float64, error) { return 1, nil }); e == nil {
				t.Fatal("accepted", expr)
			}
		})
	}
}
func TestRelationRollup(t *testing.T) {
	s, b := setup(t)
	b.Fields = []Field{{ID: "links", Name: "Links", Type: "relation"}, {ID: "effort", Name: "Related effort", Type: "rollup", RelationField: "links", TargetField: "estimate", Aggregate: "sum"}}
	b = call(t, s, "bases.save", b).(*Base)
	a := rec(t, s, b, "A", 4)
	c := rec(t, s, b, "B", 6)
	r := rec(t, s, b, "Related", 0)
	r.Fields["links"] = []string{a.ID, c.ID}
	r = call(t, s, "records.save", r).(*Record)
	if detail(t, s, r.ID).ComputedFields["effort"] != float64(10) {
		t.Fatal(detail(t, s, r.ID))
	}
}
func TestTypedFields(t *testing.T) {
	for _, tc := range []struct {
		kind  string
		value any
	}{{"number", "wrong"}, {"date", "2026-02-31"}, {"url", "javascript:alert(1)"}, {"checkbox", "true"}, {"select", "no"}, {"multiselect", []any{1}}, {"relation", []string{"missing"}}} {
		t.Run(tc.kind, func(t *testing.T) {
			s, b := setup(t)
			b.Fields = []Field{{ID: "test", Name: "Test", Type: tc.kind, Options: []string{"yes"}}}
			b = call(t, s, "bases.save", b).(*Base)
			fail(t, s, "records.save", Record{BaseID: b.ID, Title: "Invalid", Kind: "task", Status: "backlog", Priority: "normal", Fields: map[string]any{"test": tc.value}}, 400)
		})
	}
}
func TestWorkflowWIPAndAtomicBulk(t *testing.T) {
	s, b := setup(t)
	b.Statuses[2].WIP = 1
	b = call(t, s, "bases.save", b).(*Base)
	a := rec(t, s, b, "A", 1)
	c := rec(t, s, b, "B", 1)
	rev := s.Store.Revision()
	fail(t, s, "records.batch", map[string]any{"ids": []string{a.ID, c.ID}, "versions": map[string]int64{a.ID: a.Version, c.ID: c.Version}, "field": "status", "value": "active"}, 400)
	if detail(t, s, a.ID).Status != "backlog" || s.Store.Revision() != rev {
		t.Fatal("bulk was not atomic")
	}
	b.Transitions = map[string][]string{"backlog": {"planned"}}
	call(t, s, "bases.save", b)
	a.Status = "done"
	fail(t, s, "records.save", a, 400)
}
func TestAutomationSinglePass(t *testing.T) {
	s, b := setup(t)
	call(t, s, "automations.save", Rule{BaseID: b.ID, Name: "Prioritize bugs", Enabled: true, Trigger: "record.created", Conditions: []Filter{{Field: "kind", Op: "eq", Value: "bug"}}, ActionField: "priority", ActionValue: "urgent"})
	r := call(t, s, "records.save", Record{BaseID: b.ID, Title: "Bug", Kind: "bug", Status: "backlog", Priority: "normal"}).(*Record)
	if r.Priority != "urgent" {
		t.Fatal(r)
	}
	if rec(t, s, b, "Task", 1).Priority != "normal" {
		t.Fatal("condition ignored")
	}
}
func TestArchiveRestoreEnforcesWIP(t *testing.T) {
	s, b := setup(t)
	b.Statuses[2].WIP = 1
	call(t, s, "bases.save", b)
	a := rec(t, s, b, "A", 1)
	a.Status = "active"
	a = call(t, s, "records.save", a).(*Record)
	call(t, s, "records.archive", map[string]any{"id": a.ID, "version": a.Version, "archived": true})
	c := rec(t, s, b, "B", 1)
	c.Status = "active"
	call(t, s, "records.save", c)
	a = &detail(t, s, a.ID).Record
	fail(t, s, "records.archive", map[string]any{"id": a.ID, "version": a.Version, "archived": false}, 400)
	if !detail(t, s, a.ID).Archived {
		t.Fatal("partial restore")
	}
}
func TestArchiveHierarchy(t *testing.T) {
	s, b := setup(t)
	a := rec(t, s, b, "Parent", 0)
	c := call(t, s, "records.save", Record{BaseID: b.ID, Title: "Child", Kind: "task", Status: "backlog", Priority: "normal", ParentID: a.ID}).(*Record)
	call(t, s, "records.archive", map[string]any{"id": a.ID, "version": a.Version, "archived": true})
	d := detail(t, s, c.ID)
	if !d.Archived {
		t.Fatal("child remained active")
	}
	fail(t, s, "records.archive", map[string]any{"id": c.ID, "version": d.Version, "archived": false}, 400)
}
func TestFilters(t *testing.T) {
	cases := []struct {
		value  any
		filter Filter
		want   bool
	}{{"2026-09-07", Filter{Op: "gte", Value: "2026-09-01"}, true}, {"2026-09-07", Filter{Op: "gt", Value: "2026-10-01"}, false}, {float64(10), Filter{Op: "gt", Value: 5}, true}, {"abc", Filter{Op: "gt", Value: 0}, false}, {[]string{"abc"}, Filter{Op: "contains", Value: "ab"}, false}, {[]string{"a", "b"}, Filter{Op: "intersects", Value: []string{"b"}}, true}}
	for i, c := range cases {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			if got := matches(c.value, c.filter); got != c.want {
				t.Fatal(got, c)
			}
		})
	}
}
func TestSavedViewAndSearch(t *testing.T) {
	s, b := setup(t)
	rec(t, s, b, "Find this needle", 2)
	rec(t, s, b, "Other", 5)
	v := call(t, s, "views.save", View{BaseID: b.ID, Name: "Small", Type: "table", Density: "compact", Filters: []Filter{{Field: "estimate", Op: "lt", Value: 3}}, SortBy: "title", SortDir: "asc"}).(*View)
	q := call(t, s, "records.list", Query{ViewID: v.ID, Search: "needle"}).(QueryResult)
	if q.Total != 1 || q.Summary.Estimate != 2 {
		t.Fatal(q)
	}
}
func TestPBKDF2AndPassword(t *testing.T) {
	if hex.EncodeToString(PBKDF2SHA256([]byte("password"), []byte("salt"), 1)) != "120fb6cffcf8b32c43e7225256c4f837a86548c92ccc35480805987cb70be17b" {
		t.Fatal("vector mismatch")
	}
	h, e := PasswordHash("A-long-fixture-password-2026!")
	if e != nil || !CheckPassword("A-long-fixture-password-2026!", h) || CheckPassword("wrong", h) {
		t.Fatal(e)
	}
	if _, e = PasswordHash("short"); e == nil {
		t.Fatal("short password")
	}
}
func TestTokenScopeRevocationAndUserInvalidation(t *testing.T) {
	s, _ := setup(t)
	data := json.RawMessage(`{"name":"test","scope":"read","days":1}`)
	v, e := s.AuthCommand(admin, "tokens.create", data)
	if e != nil {
		t.Fatal(e)
	}
	m := v.(map[string]any)
	secret := m["secret"].(string)
	p, e := s.Bearer(secret)
	if e != nil || p.CanWrite() {
		t.Fatal(p, e)
	}
	tok := m["token"].(*Token)
	if tok.Hash != "" {
		t.Fatal("hash exposed")
	}
	b, _ := json.Marshal(map[string]any{"id": tok.ID, "version": tok.Version})
	if _, e = s.AuthCommand(admin, "tokens.delete", b); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Bearer(secret); StatusOf(e) != 401 {
		t.Fatal(e)
	}
	if _, e = s.SessionUser("admin", 999); StatusOf(e) != 401 {
		t.Fatal(e)
	}
}
func TestConcurrentOptimisticWrites(t *testing.T) {
	s, b := setup(t)
	r := rec(t, s, b, "Original", 1)
	done := make(chan error, 20)
	for i := 0; i < 20; i++ {
		go func(i int) {
			a := clone(*r)
			a.Title = fmt.Sprint(i)
			data, _ := json.Marshal(a)
			_, e := s.Execute(admin, "records.save", data)
			done <- e
		}(i)
	}
	success := 0
	for i := 0; i < 20; i++ {
		e := <-done
		if e == nil {
			success++
		} else if StatusOf(e) != 409 {
			t.Fatal(e)
		}
	}
	if success != 1 {
		t.Fatal(success)
	}
}
func TestPipelineApprovalAndLease(t *testing.T) {
	s, b := setup(t)
	p := call(t, s, "pipelines.save", Pipeline{Name: "Delivery", BaseID: b.ID, Ref: "main", Enabled: true, Steps: []Step{{ID: "ci", Name: "Tests", Stage: "ci", Command: "true", Timeout: 5}, {ID: "security", Name: "Security", Stage: "security", Command: "true", Timeout: 5}, {ID: "deploy", Name: "Deploy", Stage: "deploy", Command: "true", Timeout: 5}}}).(*Pipeline)
	r := call(t, s, "pipelines.run", map[string]string{"id": p.ID}).(*Run)
	fail(t, s, "runs.approve", map[string]any{"id": r.ID, "version": r.Version}, 400)
	claim, e := s.Claim("test-worker")
	if e != nil || claim == nil {
		t.Fatal(e)
	}
	u := RunUpdate{ID: r.ID, Lease: claim.Lease, Status: "running", Results: []StepResult{}}
	rev := s.Store.Revision()
	v, e := s.UpdateRun(u)
	if e != nil || s.Store.Revision() != rev || v["version"] != claim.Run.Version {
		t.Fatal("heartbeat changed semantic revision", e, v)
	}
	u.Status = "approval"
	if _, e = s.UpdateRun(u); e == nil {
		t.Fatal("approved without gates")
	}
	for _, step := range p.Steps {
		u.Results = append(u.Results, StepResult{ID: step.ID, Name: step.Name, Stage: step.Stage, Status: "passed"})
	}
	u.Status = "passed"
	if _, e = s.UpdateRun(u); e == nil {
		t.Fatal("deployment without approval")
	}
	u.Results = u.Results[:2]
	u.Status = "approval"
	if _, e = s.UpdateRun(u); e != nil {
		t.Fatal(e)
	}
	run := call(t, s, "runs.get", map[string]string{"id": r.ID}).(*Run)
	call(t, s, "runs.approve", map[string]any{"id": r.ID, "version": run.Version})
	u.Status = "passed"
	u.Results = append(u.Results, StepResult{ID: "deploy", Name: "Deploy", Stage: "deploy", Status: "passed"})
	if _, e = s.UpdateRun(u); e != nil {
		t.Fatal(e)
	}
	if _, e = s.UpdateRun(u); e == nil {
		t.Fatal("terminal replay accepted")
	}
}
func TestExpiredLeaseIsNotRetried(t *testing.T) {
	s, _ := setup(t)
	p := call(t, s, "pipelines.save", Pipeline{Name: "CI", Ref: "main", Enabled: true, Steps: []Step{{ID: "ci", Name: "Test", Stage: "ci", Command: "true", Timeout: 5}}}).(*Pipeline)
	call(t, s, "pipelines.run", map[string]string{"id": p.ID})
	c, e := s.Claim("worker")
	if e != nil {
		t.Fatal(e)
	}
	e = s.Store.Write(admin, func(tx *Tx) error {
		r, _ := get[Run](tx, "run", c.Run.ID)
		r.LeaseUntil = time.Now().Add(-time.Minute).Format(time.RFC3339Nano)
		return tx.put("run", r)
	})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.ReapRuns(); e != nil {
		t.Fatal(e)
	}
	next, e := s.Claim("worker")
	if e != nil || next != nil {
		t.Fatal("replayed", next, e)
	}
}
func TestPipelineRejectsUnsafeConfiguration(t *testing.T) {
	for _, repo := range []string{"http://github.com/a/b", "https://u:p@github.com/a/b", "file:///tmp/repo"} {
		t.Run(repo, func(t *testing.T) {
			s, _ := setup(t)
			fail(t, s, "pipelines.save", Pipeline{Name: "Bad", Repository: repo, Ref: "main", Steps: []Step{{ID: "test", Name: "Test", Stage: "ci", Command: "true", Timeout: 5}}}, 400)
		})
	}
	s, _ := setup(t)
	fail(t, s, "pipelines.save", Pipeline{Name: "No gates", Ref: "main", Steps: []Step{{ID: "deploy", Name: "Deploy", Stage: "deploy", Command: "true", Timeout: 5}}}, 400)
}
func BenchmarkQuery1000(b *testing.B) {
	s, base := setup(b)
	e := s.Store.Write(admin, func(tx *Tx) error {
		for i := 0; i < 1000; i++ {
			r := &Record{Meta: Meta{ID: fmt.Sprint("row_", i)}, BaseID: base.ID, Key: fmt.Sprint("TST-", i), Title: strings.Repeat("Work ", 4), Kind: "task", Status: "backlog", Priority: "normal", Estimate: 4, Fields: map[string]any{}}
			if e := tx.put("record", r); e != nil {
				return e
			}
		}
		return nil
	})
	if e != nil {
		b.Fatal(e)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		call(b, s, "records.list", Query{BaseID: base.ID, Limit: 100})
	}
}

func TestStoreRejectsUnsupportedSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "future.db")
	db, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	err = db.With(func(c *sqlite.Conn) error {
		if e := c.Exec("CREATE TABLE metadata (key TEXT PRIMARY KEY, value TEXT NOT NULL)"); e != nil {
			return e
		}
		return c.Exec("INSERT INTO metadata VALUES ('schema','999')")
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(path)
	if err == nil {
		store.Close()
		t.Fatal("future schema was accepted")
	}
	if !strings.Contains(err.Error(), "unsupported database schema") {
		t.Fatal(err)
	}
}
