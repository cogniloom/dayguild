package core

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectPauseVisibilityAndResume(t *testing.T) {
	s, b := setup(t)
	other, e := s.CreateBase(admin, "project", "Active", "ACT", "")
	if e != nil {
		t.Fatal(e)
	}
	hidden := rec(t, s, b, "Hidden project task", 8)
	decision := call(t, s, "records.save", Record{BaseID: b.ID, Kind: "decision", Status: "review", Priority: "normal", Title: "Hidden decision"}).(*Record)
	archived := rec(t, s, b, "Hidden archived task", 1)
	call(t, s, "records.archive", map[string]any{"id": archived.ID, "version": archived.Version, "archived": true})
	visible := rec(t, s, other, "Keep working", 2)
	call(t, s, "comments.create", map[string]string{"recordId": hidden.ID, "body": "Hidden comment"})
	call(t, s, "documents.save", Document{BaseID: b.ID, Title: "Hidden document"})
	call(t, s, "times.save", TimeEntry{RecordID: hidden.ID, ResourceID: resource(t, s).ID, Date: "2026-09-07", Hours: 1})
	call(t, s, "dependencies.save", Dependency{From: hidden.ID, To: visible.ID})
	if !detail(t, s, visible.ID).Blocked {
		t.Fatal("missing initial blocker")
	}
	b.Paused = true
	stale := *b
	b = call(t, s, "bases.save", b).(*Base)
	if !b.Paused || b.CanPause == nil || !*b.CanPause {
		t.Fatal("missing project pause state")
	}
	fail(t, s, "bases.save", stale, 409)
	for _, q := range []Query{{BaseID: b.ID}, {BaseID: b.ID, ShowArchived: true}, {ShowArchived: true}, {Search: "Hidden"}} {
		if result := call(t, s, "records.list", q).(QueryResult); result.Total != 0 || result.Summary.Count != 0 {
			t.Fatal(result)
		}
	}
	query := call(t, s, "records.list", Query{}).(QueryResult)
	if query.Total != 1 || query.Summary.Estimate != 2 || query.Summary.Blocked != 0 || query.Records[0].ID != visible.ID {
		t.Fatal(query)
	}
	for _, id := range []string{hidden.ID, decision.ID, archived.ID} {
		fail(t, s, "records.get", map[string]string{"id": id}, 404)
	}
	for _, op := range []string{"documents.list", "times.list", "dependencies.list", "views.list"} {
		got := call(t, s, op, map[string]string{"baseId": b.ID})
		if string(mustJSON(got)) != "[]" {
			t.Fatalf("%s returned %s", op, mustJSON(got))
		}
	}
	for _, data := range []any{call(t, s, "audit.list", nil), call(t, s, "workspace.get", nil), call(t, s, "records.get", map[string]string{"id": visible.ID})} {
		body := string(mustJSON(data))
		if strings.Contains(body, hidden.ID) || strings.Contains(body, "Hidden ") {
			t.Fatalf("paused item disclosed: %s", body)
		}
	}
	if d := detail(t, s, visible.ID); d.Blocked || !d.PausedPrerequisite || !strings.Contains(string(mustJSON(d)), `"pausedPrerequisite":true`) {
		t.Fatalf("missing suspension signal %+v", d)
	}
	fail(t, s, "records.save", decision, 409)
	fail(t, s, "comments.create", map[string]string{"recordId": hidden.ID, "body": "blocked"}, 409)
	fail(t, s, "records.batch", map[string]any{"ids": []string{hidden.ID}}, 409)
	fail(t, s, "records.save", Record{BaseID: b.ID, Kind: "task", Status: "backlog", Priority: "normal", Title: "new work"}, 409)
	for _, d := range []Dependency{{From: decision.ID, To: visible.ID}, {From: visible.ID, To: decision.ID}} {
		fail(t, s, "dependencies.save", d, 409)
	}
	// Older clients can still edit the schema, but cannot silently resume.
	var legacy map[string]any
	if e := json.Unmarshal(mustJSON(b), &legacy); e != nil {
		t.Fatal(e)
	}
	delete(legacy, "paused")
	legacy["name"] = "Renamed"
	b = call(t, s, "bases.save", legacy).(*Base)
	if !b.Paused {
		t.Fatal("missing field resumed work")
	}
	path := filepath.Join(t.TempDir(), "copy.db")
	if e := s.Store.Backup(path); e != nil {
		t.Fatal(e)
	}
	store, e := NewStore(path)
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	s = &Service{Store: store}
	fail(t, s, "records.get", map[string]string{"id": hidden.ID}, 404)
	b.Paused = false
	call(t, s, "bases.save", b)
	if d := detail(t, s, hidden.ID); d.ActualHours != 1 || d.Version != hidden.Version {
		t.Fatalf("changed during pause %+v", d)
	}
	if d := detail(t, s, decision.ID); d.Status != "review" || d.Version != decision.Version {
		t.Fatal(d)
	}
	if d := detail(t, s, visible.ID); !d.Blocked || d.PausedPrerequisite {
		t.Fatal("dependency did not return")
	}
	if len(call(t, s, "dependencies.list", nil).([]*Dependency)) != 1 {
		t.Fatal("link changed during pause")
	}
}

func TestProjectPauseScopeAndPlanning(t *testing.T) {
	s, b, other, member, _ := accessFixture(t)
	b.Fields = append(b.Fields, Field{ID: "related", Name: "Related work", Type: "relation"})
	b = call(t, s, "bases.save", b).(*Base)
	r := rec(t, s, other, "Unassigned prerequisite", 5)
	u := resource(t, s)
	v := call(t, s, "records.save", Record{BaseID: b.ID, Kind: "task", Title: "Active work", Status: "backlog", Priority: "normal", Estimate: 2, Assignees: []string{u.ID}, Fields: map[string]any{"related": []string{r.ID}}}).(*Record)
	w := call(t, s, "records.save", Record{BaseID: b.ID, Kind: "task", Title: "Next", Status: "backlog", Priority: "normal", Estimate: 1, Assignees: []string{u.ID}}).(*Record)
	call(t, s, "dependencies.save", Dependency{From: r.ID, To: v.ID})
	call(t, s, "dependencies.save", Dependency{From: w.ID, To: r.ID})
	if a := as(t, s, member, "bases.list", nil).([]*Base)[0]; a.CanPause == nil || *a.CanPause {
		t.Fatal("unexpected permission")
	}
	b.Paused = true
	reject(t, s, member, "bases.save", b, 403)
	other.Paused = true
	other = call(t, s, "bases.save", other).(*Base)
	if d := as(t, s, member, "records.get", map[string]string{"id": v.ID}).(map[string]any)["record"].(*Computed); d.PausedPrerequisite {
		t.Fatal("revealed inaccessible predecessor")
	}
	reject(t, s, member, "dependencies.save", Dependency{From: r.ID, To: v.ID}, 403)
	// New links cannot create a cycle hidden by the temporary pause.
	fail(t, s, "dependencies.save", Dependency{From: v.ID, To: w.ID}, 400)
	d := detail(t, s, v.ID)
	if len(stringsFrom(d.Fields["related"])) != 0 {
		t.Fatal("leaked relation")
	}
	d.Title = "Active work edited"
	call(t, s, "records.save", d.Record)
	history := string(mustJSON(call(t, s, "audit.list", map[string]string{"id": v.ID})))
	if strings.Contains(history, r.ID) || !strings.Contains(history, `"before"`) || !strings.Contains(history, "Active work edited") {
		t.Fatal("expected active edit history without paused relations", history)
	}
	plan := call(t, s, "schedule.preview", ScheduleInput{Start: "2026-09-07"}).(ScheduleResult)
	if len(plan.Entries) != 2 || len(plan.Unscheduled) != 0 || plan.Entries[r.ID].ID != "" {
		t.Fatal(plan)
	}
	committed := call(t, s, "schedule.commit", ScheduleInput{Start: plan.Start, Revision: plan.Revision}).(ScheduleResult)
	if len(committed.Entries) != 2 || len(committed.Unscheduled) != 0 {
		t.Fatal(committed)
	}
	baseline := call(t, s, "baselines.create", map[string]any{"name": "Active only"}).(*Baseline)
	if len(baseline.Records) != 2 {
		t.Fatal(baseline)
	}
	other.Paused = false
	call(t, s, "bases.save", other)
	if after := detail(t, s, r.ID); after.Start != "" || after.Version != r.Version {
		t.Fatal("scheduled paused record")
	}
	if after := detail(t, s, v.ID); !has(stringsFrom(after.Fields["related"]), r.ID) || !after.Blocked {
		t.Fatal("lost relationship")
	}
}

func TestProjectPauseOnlyAppliesToProjects(t *testing.T) {
	s, _ := setup(t)
	for _, kind := range []string{"portfolio", "custom", "product"} {
		b := DefaultBase(kind, "No pause", "NOP")
		b.Paused = true
		fail(t, s, "bases.save", b, 400)
	}
}
