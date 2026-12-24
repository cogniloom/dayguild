package core

import "testing"

func TestImportIsCreateOnlyAndAtomic(t *testing.T) {
	s, b := setup(t)
	row := importRow{Title: "Review migration", Kind: "task", Status: "active", Priority: "normal", Due: "2027-01-03", Tags: []string{"launch"}}
	a := recordImport{BaseID: b.ID, BaseVersion: b.Version, Rows: []importRow{row, {Title: "invalid"}}}
	before := s.Store.Revision()
	fail(t, s, "records.import", a, 400)
	a.Rows = make([]importRow, 51)
	fail(t, s, "records.import", a, 400)
	a.Rows = []importRow{row, row}
	a.BaseVersion++
	fail(t, s, "records.import", a, 409)
	a.BaseVersion--
	fail(t, s, "records.import", map[string]any{"baseId": b.ID, "baseVersion": b.Version, "rows": []any{map[string]any{"title": "Unexpected", "assignees": []string{"dawn"}}}}, 400)
	if before != s.Store.Revision() {
		t.Fatal("failed import changed project")
	}
	got := call(t, s, "records.import", a).([]*Record)
	if len(got) != 2 || got[0].ID == got[1].ID || got[0].Key == got[1].Key || len(got[0].Assignees) > 0 || got[0].Due != row.Due || got[1].Tags[0] != "launch" {
		t.Fatalf("imported %+v", got)
	}
}

func TestImportRespectsProjectAccess(t *testing.T) {
	s, b, other, member, _ := accessFixture(t)
	a := recordImport{BaseID: other.ID, BaseVersion: other.Version, Rows: []importRow{{Title: "Visible to project only", Status: "active", Kind: "task", Priority: "normal"}}}
	reject(t, s, member, "records.import", a, 403)
	a.BaseID = b.ID
	a.BaseVersion = b.Version
	as(t, s, member, "records.import", a)
}
