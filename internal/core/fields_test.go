package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func fieldFixture(t *testing.T) (*Service, *Base, *Record, Principal, AccessPolicy) {
	t.Helper()
	s, b, _, p, iam := accessFixture(t)
	b.Fields = append(b.Fields, Field{ID: "confidential", Name: "Confidential amount", Type: "number"}, Field{ID: "private_text", Name: "Private text", Type: "text"}, Field{ID: "derived_secret", Name: "Derived amount", Type: "formula", Formula: "confidential * 2"}, Field{ID: "second_derivative", Name: "Second derivative", Type: "formula", Formula: "derived_secret + 10"}, Field{ID: "related_secret", Name: "Related secret", Type: "rollup", RelationField: "children", TargetField: "confidential", Aggregate: "sum"})
	b = call(t, s, "bases.save", b).(*Base)
	r := rec(t, s, b, "Visible work", 4)
	r.Fields["confidential"] = 137901
	r.Fields["private_text"] = "secret-red-canary"
	r = call(t, s, "records.save", r).(*Record)
	iam.FieldRules = []FieldRule{{ID: "secret-number", Name: "Private amount", Kind: "record", Field: "fields.confidential", Effect: "deny", UserID: p.ID, BaseID: b.ID, Actions: []string{"read"}}, {ID: "private-text", Name: "Private text", Kind: "record", Field: "fields.private_text", Effect: "deny", UserID: p.ID, BaseID: b.ID, Actions: []string{"read"}}}
	iam = savePolicy(t, s, iam)
	return s, b, r, p, iam
}
func memberDetail(t *testing.T, s *Service, p Principal, id string) *Computed {
	t.Helper()
	return as(t, s, p, "records.get", map[string]string{"id": id}).(map[string]any)["record"].(*Computed)
}
func projectedMap(v any) map[string]any {
	var out map[string]any
	_ = json.Unmarshal(mustJSON(v), &out)
	return out
}

func TestFieldsHideValuesAndTransitiveCalculations(t *testing.T) {
	s, b, r, p, _ := fieldFixture(t)
	child := rec(t, s, b, "Child", 1)
	child.ParentID = r.ID
	child.Fields["confidential"] = 412783
	child = call(t, s, "records.save", child).(*Record)
	q := as(t, s, p, "records.list", Query{}).(QueryResult)
	raw := string(mustJSON(q))
	for _, canary := range []string{"137901", "275802", "275812", "412783", "secret-red-canary"} {
		if strings.Contains(raw, canary) {
			t.Fatal("hidden value leaked", canary, raw)
		}
	}
	c := memberDetail(t, s, p, r.ID)
	m := projectedMap(c)
	if m["title"] != "Visible work" || m["childCount"] != float64(1) || m["rollupEstimate"] != float64(1) {
		t.Fatal("computed wire shape was lost", m)
	}
	for _, f := range []string{"confidential", "private_text", "derived_secret", "second_derivative", "related_secret"} {
		if !fieldHidden(c.FieldAccess, "fields."+f) {
			t.Fatalf("%s not protected", f)
		}
	}
	if len(c.FieldErrors) != 0 {
		t.Fatal("derived errors leaked")
	}
	full := detail(t, s, r.ID)
	if number(full.Fields["confidential"]) != 137901 {
		t.Fatal("projection changed stored data")
	}
}
func TestFieldsPersistHiddenValuesAndRejectBlindGuesses(t *testing.T) {
	s, _, r, p, _ := fieldFixture(t)
	c := memberDetail(t, s, p, r.ID)
	projected := projectedMap(c.Record)
	delete(projected, "fieldAccess")
	projected["title"] = "Public edit"
	saved := as(t, s, p, "records.save", projected).(*Record)
	if saved.Title != "Public edit" || number(detail(t, s, r.ID).Fields["confidential"]) != 137901 || strings.Contains(string(mustJSON(saved)), "secret-red-canary") {
		t.Fatal("save lost or leaked hidden values", saved)
	}
	for _, guess := range []any{137901, 999, "137901"} {
		next := projectedMap(memberDetail(t, s, p, r.ID).Record)
		next["fields"].(map[string]any)["confidential"] = guess
		rev := s.Store.Revision()
		reject(t, s, p, "records.save", next, 403)
		if rev != s.Store.Revision() {
			t.Fatal("denied write changed store")
		}
	}
	next := projectedMap(memberDetail(t, s, p, r.ID).Record)
	next["fields"].(map[string]any)["confidential"] = nil
	// Forged masks do not suppress authorization or cause storage projection.
	next["fieldAccess"] = map[string]any{"hidden": []string{"title"}, "writable": []string{"fields.confidential"}}
	as(t, s, p, "records.save", next)
	if detail(t, s, r.ID).Title != "Public edit" {
		t.Fatal("client mask changed storage")
	}
}
func TestFieldsQueryAndBatchOracles(t *testing.T) {
	s, b, r, p, _ := fieldFixture(t)
	for _, f := range []string{"fields.confidential", "confidential", "fields.derived_secret", "fields.second_derivative"} {
		reject(t, s, p, "records.list", Query{BaseID: b.ID, Filters: []Filter{{Field: f, Op: "empty"}}, Search: "nevermatches"}, 403)
		reject(t, s, p, "records.list", Query{BaseID: b.ID, SortBy: f}, 403)
	}
	for _, guess := range []any{137901, nil, 999} {
		reject(t, s, p, "records.batch", map[string]any{"ids": []string{r.ID}, "versions": map[string]int64{r.ID: r.Version}, "field": "fields.confidential", "value": guess}, 403)
	}
	as(t, s, p, "records.batch", map[string]any{"ids": []string{r.ID}, "versions": map[string]int64{r.ID: r.Version}, "field": "priority", "value": "high"})
	if detail(t, s, r.ID).Priority != "high" || number(detail(t, s, r.ID).Fields["confidential"]) != 137901 {
		t.Fatal("public batch damaged hidden field")
	}
	if len(as(t, s, p, "records.list", Query{Search: "secret-red-canary"}).(QueryResult).Records) != 0 {
		t.Fatal("search found a hidden value")
	}
}
func TestFieldsReadOnlyAllowlistAndDenyPrecedence(t *testing.T) {
	s, b, r, p, iam := fieldFixture(t)
	iam.FieldRules = append(iam.FieldRules, FieldRule{ID: "approval", Name: "Status approval", Kind: "record", Field: "status", Effect: "allow", UserID: admin.ID, BaseID: b.ID, Actions: []string{"write"}})
	iam = savePolicy(t, s, iam)
	next := memberDetail(t, s, p, r.ID).Record
	next.Status = "active"
	reject(t, s, p, "records.save", next, 403)
	c := memberDetail(t, s, p, r.ID)
	if fieldHidden(c.FieldAccess, "status") || has(c.FieldAccess.Writable, "status") {
		t.Fatal(c.FieldAccess)
	}
	iam.FieldRules = append(iam.FieldRules, FieldRule{ID: "admin-deny", Name: "Admin data denial", Kind: "record", Field: "fields.private_text", Effect: "deny", UserID: admin.ID, BaseID: b.ID, Actions: []string{"read"}})
	savePolicy(t, s, iam)
	if strings.Contains(string(mustJSON(detail(t, s, r.ID))), "secret-red-canary") {
		t.Fatal("admin bypassed explicit field deny")
	}
	// Policy administration remains a documented recovery boundary.
	if _, e := s.AccessCommand(admin, "iam.get", nil); e != nil {
		t.Fatal(e)
	}
}
func TestFieldsFinancialSourcesMaskDerivedTotals(t *testing.T) {
	s, b, r, p, iam := fieldFixture(t)
	resource := call(t, s, "resources.save", Resource{Name: "Engineer", Kind: "person", Role: "Engineer", HoursPerDay: 8, Weekdays: []int{1, 2, 3, 4, 5}, Rate: 1234, Color: "#26735b", Skills: []string{}, Leave: []Leave{}}).(*Resource)
	r.Assignees = []string{resource.ID}
	r = call(t, s, "records.save", r).(*Record)
	call(t, s, "times.save", TimeEntry{RecordID: r.ID, ResourceID: resource.ID, Date: "2026-09-01", Hours: 2})
	iam.FieldRules = append(iam.FieldRules, FieldRule{ID: "rates", Name: "Private hourly rates", Kind: "resource", Field: "rate", Effect: "deny", UserID: p.ID, Actions: []string{"read"}}, FieldRule{ID: "budget", Name: "Private budget", Kind: "base", BaseID: b.ID, Field: "budget", Effect: "deny", UserID: p.ID, Actions: []string{"read"}})
	savePolicy(t, s, iam)
	boot, e := s.Bootstrap(p)
	if e != nil {
		t.Fatal(e)
	}
	raw := string(mustJSON(boot))
	if strings.Contains(raw, "1234") {
		t.Fatal("bootstrap leaked rate")
	}
	q := as(t, s, p, "records.list", Query{}).(QueryResult)
	m := projectedMap(q.Summary)
	if m["cost"] != nil || m["forecastCost"] != nil || m["actualHours"] != float64(2) {
		t.Fatal(m)
	}
	c := projectedMap(q.Records[0])
	if c["cost"] != nil || c["forecastCost"] != nil {
		t.Fatal(c)
	}
	reject(t, s, p, "records.list", Query{SortBy: "cost"}, 403)
	if len(as(t, s, p, "baselines.list", nil).([]*Baseline)) != 0 {
		t.Fatal("historical baseline leaked")
	}
}
func TestFieldsBuiltinsNullAndNoDateValidationOracle(t *testing.T) {
	s, b, r, p, iam := fieldFixture(t)
	r.Start = "2026-09-10"
	r.Due = "2026-09-15"
	r = call(t, s, "records.save", r).(*Record)
	for _, f := range []string{"title", "description", "assignees", "estimate", "progress", "start"} {
		iam.FieldRules = append(iam.FieldRules, FieldRule{ID: "hide-" + f, Name: "Hidden " + f, Kind: "record", BaseID: b.ID, UserID: p.ID, Field: f, Effect: "deny", Actions: []string{"read"}})
	}
	savePolicy(t, s, iam)
	c := memberDetail(t, s, p, r.ID)
	m := projectedMap(c)
	for _, f := range []string{"title", "description", "assignees", "estimate", "progress", "start", "rollupEstimate", "forecastCost", "completion", "overdue"} {
		if m[f] != nil {
			t.Fatalf("%s did not serialize as null: %v", f, m[f])
		}
	}
	for _, due := range []string{"2026-09-01", "2026-09-20"} {
		next := projectedMap(c.Record)
		next["due"] = due
		reject(t, s, p, "records.save", next, 403)
	}
	reject(t, s, p, "records.save", Record{BaseID: b.ID, Title: "Hidden-title creation", Kind: "task", Status: "backlog", Priority: "normal"}, 403)
}
func TestFieldsAutomationAndAuditCannotRevealPrivateInputs(t *testing.T) {
	s, b, r, p, iam := fieldFixture(t)
	rule := Rule{BaseID: b.ID, Name: "Private condition", Trigger: "status.changed", Conditions: []Filter{{Field: "fields.confidential", Op: "gt", Value: 1}}, ActionField: "priority", ActionValue: "high", Enabled: true}
	call(t, s, "automations.save", rule)
	next := memberDetail(t, s, p, r.ID).Record
	next.Title = "Public edit"
	reject(t, s, p, "records.save", next, 403)
	if len(as(t, s, p, "automations.list", nil).([]*Rule)) != 0 {
		t.Fatal("private automation values leaked")
	}
	iam.Roles = append(iam.Roles, AccessRole{ID: "audit-reader", Name: "Audit reader", Actions: []string{"audit.read"}})
	iam.Grants = append(iam.Grants, AccessGrant{ID: "audit", UserID: p.ID, RoleID: "audit-reader"})
	savePolicy(t, s, iam)
	a, e := s.ScopedAudit(p, r.ID, 100)
	if e != nil || len(a) != 0 {
		t.Fatal("historical unredacted values leaked", a, e)
	}
}
func TestFieldsTrustedGroupConditionsAndSimulator(t *testing.T) {
	s, b, r, p, iam := fieldFixture(t)
	iam.Groups = append(iam.Groups, AccessGroup{ID: "finance", Name: "Finance", Users: []string{p.ID}})
	iam.SubjectAttributes[p.ID] = map[string]string{"team": "finance"}
	iam.FieldRules = []FieldRule{{ID: "conditional", Name: "Finance only", Kind: "record", Field: "fields.confidential", Effect: "allow", GroupID: "finance", BaseID: b.ID, Actions: []string{"read"}, Conditions: []AccessCondition{{Left: "subject.team", Op: "eq", Value: "finance"}}}}
	iam = savePolicy(t, s, iam)
	if number(memberDetail(t, s, p, r.ID).Fields["confidential"]) != 137901 {
		t.Fatal("conditional allow did not work")
	}
	v, e := s.AccessCommand(admin, "iam.check", mustJSON(map[string]string{"userId": p.ID, "baseId": b.ID, "recordId": r.ID, "field": "fields.confidential", "kind": "record", "action": "read"}))
	if e != nil || !v.(AccessDecision).Allowed {
		t.Fatal(v, e)
	}
	iam.SubjectAttributes[p.ID]["team"] = "engineering"
	savePolicy(t, s, iam)
	if !fieldHidden(memberDetail(t, s, p, r.ID).FieldAccess, "fields.confidential") {
		t.Fatal("attribute revocation not enforced")
	}
}

func TestFieldsFilteredViewDefinitionsAreWithheld(t *testing.T) {
	s, b, r, p, _ := fieldFixture(t)
	v := call(t, s, "views.save", &View{BaseID: b.ID, Name: "Private filter", Type: "table", Density: "comfortable", Filters: []Filter{{Field: "fields.confidential", Op: "eq", Value: 137901}}}).(*View)
	boot, e := s.Bootstrap(p)
	if e != nil {
		t.Fatal(e)
	}
	raw := string(mustJSON(boot))
	if strings.Contains(raw, "137901") || strings.Contains(raw, v.ID) {
		t.Fatal("private filter definition leaked")
	}
	// Unfiltered views still work and preserve the exact authorized row count.
	q := as(t, s, p, "records.list", Query{BaseID: b.ID}).(QueryResult)
	if q.Total != 1 || q.Records[0].ID != r.ID {
		t.Fatal(q.Total)
	}
}

func TestFieldsSimulatorTracksDerivedAvailability(t *testing.T) {
	s, b, r, p, _ := fieldFixture(t)
	for _, f := range []string{"fields.derived_secret", "fields.second_derivative", "unknown-field"} {
		v, e := s.AccessCommand(admin, "iam.check", mustJSON(map[string]string{"userId": p.ID, "baseId": b.ID, "recordId": r.ID, "field": f, "action": "read", "kind": "record"}))
		if e != nil {
			t.Fatal(e)
		}
		if v.(AccessDecision).Allowed {
			t.Fatalf("simulator allowed %s", f)
		}
	}
	v, e := s.AccessCommand(admin, "iam.check", mustJSON(map[string]string{"userId": p.ID, "baseId": b.ID, "recordId": r.ID, "field": "title", "action": "write", "kind": "record"}))
	if e != nil || !v.(AccessDecision).Allowed {
		t.Fatal("public write simulation", v, e)
	}
}

func TestSummaryFieldMasksHaveCanonicalWireOrder(t *testing.T) {
	records := []*Computed{{Record: Record{FieldAccess: &FieldAccess{Hidden: []string{"forecastCost", "cost", "estimate"}}}}}
	for i := 0; i < 256; i++ {
		got := summarize(records)
		if strings.Join(got.Hidden, ",") != "cost,estimate,forecastCost" {
			t.Fatal("nondeterministic mask order", got.Hidden)
		}
	}
}
