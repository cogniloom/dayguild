package core

import (
	"encoding/json"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func accessFixture(t *testing.T) (*Service, *Base, *Base, Principal, AccessPolicy) {
	t.Helper()
	s, b := setup(t)
	s.TenantID = "alpha"
	other, e := s.CreateBase(admin, "project", "Private finance", "FIN", "")
	if e != nil {
		t.Fatal(e)
	}
	var member *User
	if e = s.Store.Write(admin, func(tx *Tx) error {
		member = &User{Meta: Meta{ID: "member"}, Name: "Member", Email: "member@example.test", Role: "member"}
		return tx.put("user", member)
	}); e != nil {
		t.Fatal(e)
	}
	iam := defaultAccess()
	iam.LegacyRoles = false
	iam.Grants = []AccessGrant{{ID: "project-grant", UserID: member.ID, RoleID: "contributor", BaseID: b.ID}, {ID: "resource-reader", UserID: member.ID, RoleID: "resource-directory"}}
	iam.Roles = append(iam.Roles, AccessRole{ID: "resource-directory", Name: "Resource directory", Actions: []string{"resources.read"}})
	saved, e := s.AccessCommand(admin, "iam.save", mustJSON(iam))
	if e != nil {
		t.Fatal(e)
	}
	return s, b, other, principal(member), *saved.(*AccessPolicy)
}
func as(t *testing.T, s *Service, p Principal, op string, arg any) any {
	t.Helper()
	v, e := s.Execute(p, op, mustJSON(arg))
	if e != nil {
		t.Fatalf("%s: %v", op, e)
	}
	return v
}
func reject(t *testing.T, s *Service, p Principal, op string, arg any, status int) {
	t.Helper()
	_, e := s.Execute(p, op, mustJSON(arg))
	if e == nil || StatusOf(e) != status {
		t.Fatalf("%s expected %d, got %v", op, status, e)
	}
}
func savePolicy(t *testing.T, s *Service, p AccessPolicy) AccessPolicy {
	t.Helper()
	v, e := s.AccessCommand(admin, "iam.save", mustJSON(p))
	if e != nil {
		t.Fatal(e)
	}
	return *v.(*AccessPolicy)
}

func TestAccessFilteringBeforeQueryAndPagination(t *testing.T) {
	s, b, other, p, _ := accessFixture(t)
	visible := rec(t, s, b, "Visible work", 4)
	hidden := rec(t, s, other, "Confidential acquisition", 800)
	call(t, s, "comments.create", map[string]any{"recordId": hidden.ID, "body": "Secret discussion"})
	call(t, s, "documents.save", Document{BaseID: other.ID, Title: "Private document", Body: "Secret"})
	call(t, s, "dependencies.save", Dependency{From: hidden.ID, To: visible.ID})
	q := as(t, s, p, "records.list", Query{Limit: 1}).(QueryResult)
	if q.Total != 1 || q.Summary.Estimate != 4 || len(q.Records) != 1 || q.Records[0].ID != visible.ID {
		t.Fatal(q)
	}
	search := as(t, s, p, "records.list", Query{Search: "Confidential"}).(QueryResult)
	if search.Total != 0 {
		t.Fatal("search leaked hidden task")
	}
	reject(t, s, p, "records.get", map[string]any{"id": hidden.ID}, 404)
	d := as(t, s, p, "records.get", map[string]any{"id": visible.ID}).(map[string]any)
	if len(d["dependencies"].([]*Dependency)) != 0 {
		t.Fatal("hidden dependency exposed")
	}
	if len(as(t, s, p, "documents.list", nil).([]*Document)) != 0 {
		t.Fatal("hidden document exposed")
	}
	boot, e := s.Bootstrap(p)
	if e != nil {
		t.Fatal(e)
	}
	raw := string(mustJSON(boot))
	if strings.Contains(raw, other.ID) || strings.Contains(raw, "passwordHash") {
		t.Fatal("bootstrap leaked", raw)
	}
	if len(boot["bases"].([]*Base)) != 1 {
		t.Fatal(boot)
	}
}
func TestAccessWriteTransactionAndProbing(t *testing.T) {
	s, b, other, p, _ := accessFixture(t)
	r := rec(t, s, b, "Visible", 2)
	hidden := rec(t, s, other, "Secret", 1)
	r.Title = "Updated"
	got := as(t, s, p, "records.save", r).(*Record)
	if got.Title != "Updated" {
		t.Fatal(got)
	}
	// Do not disclose hidden versions or validation details.
	hidden.Version = 999
	reject(t, s, p, "records.save", hidden, 403)
	reject(t, s, p, "records.save", Record{BaseID: other.ID, Title: "Unauthorized", Kind: "task", Status: "backlog", Priority: "normal"}, 403)
	rev := s.Store.Revision()
	reject(t, s, p, "records.batch", map[string]any{"ids": []string{got.ID, hidden.ID}, "versions": map[string]int64{got.ID: got.Version, hidden.ID: 999}, "field": "priority", "value": "high"}, 403)
	if s.Store.Revision() != rev || detail(t, s, got.ID).Priority != "normal" {
		t.Fatal("partial batch escaped")
	}
	reject(t, s, p, "comments.create", map[string]any{"recordId": hidden.ID, "body": "Probe"}, 403)
	reject(t, s, p, "records.save", Record{BaseID: b.ID, Title: "Linked probe", Kind: "task", Status: "backlog", Priority: "normal", ParentID: hidden.ID}, 403)
}
func TestAccessDenyPrecedenceAndTrustedAttributes(t *testing.T) {
	s, b, _, p, iam := accessFixture(t)
	r := rec(t, s, b, "Visible", 4)
	iam.SubjectAttributes[p.ID] = map[string]string{"team": "platform"}
	iam.BaseAttributes[b.ID] = map[string]string{"team": "platform"}
	iam.Rules = []AccessRule{{ID: "different-team", Name: "Deny other teams", Effect: "deny", BaseID: b.ID, Actions: []string{"records.read", "records.write"}, Conditions: []AccessCondition{{Left: "subject.team", Op: "neq", Right: "resource.team"}}}}
	iam = savePolicy(t, s, iam)
	as(t, s, p, "records.get", map[string]any{"id": r.ID})
	iam.BaseAttributes[b.ID]["team"] = "finance"
	iam = savePolicy(t, s, iam)
	reject(t, s, p, "records.get", map[string]any{"id": r.ID}, 404)
	iam.Rules = append(iam.Rules, AccessRule{ID: "admin-deny", Name: "Data denial applies to admins", Effect: "deny", UserID: admin.ID, BaseID: b.ID, Actions: []string{"records.read", "records.write"}})
	iam = savePolicy(t, s, iam)
	reject(t, s, admin, "records.get", map[string]any{"id": r.ID}, 404)
	if _, e := s.AccessCommand(admin, "iam.get", nil); e != nil {
		t.Fatal("admin recovery policy inaccessible", e)
	}
	delete(iam.SubjectAttributes, p.ID)
	iam = savePolicy(t, s, iam)
	as(t, s, p, "records.get", map[string]any{"id": r.ID}) // Missing != a value is deliberately false.
	iam.Rules = append(iam.Rules, AccessRule{ID: "require-team", Name: "Require team", Effect: "deny", Actions: []string{"records.read"}, Conditions: []AccessCondition{{Left: "subject.team", Op: "not_exists"}}})
	savePolicy(t, s, iam)
	reject(t, s, p, "records.get", map[string]any{"id": r.ID}, 404)
	if _, e := s.AccessCommand(p, "iam.save", mustJSON(iam)); StatusOf(e) != 403 {
		t.Fatal(e)
	}
}
func TestAccessGroupsAndInheritance(t *testing.T) {
	s, b, other, p, iam := accessFixture(t)
	child, e := s.CreateBase(admin, "project", "Child", "CHD", b.ID)
	if e != nil {
		t.Fatal(e)
	}
	r := rec(t, s, child, "Nested", 2)
	iam.Grants = []AccessGrant{{ID: "team", GroupID: "platform", RoleID: "contributor", BaseID: b.ID}}
	iam.Groups = []AccessGroup{{ID: "platform", Name: "Platform", Users: []string{p.ID}}}
	iam = savePolicy(t, s, iam)
	as(t, s, p, "records.get", map[string]any{"id": r.ID})
	if len(as(t, s, p, "bases.list", nil).([]*Base)) != 2 {
		t.Fatal("inheritance")
	}
	// A scoped schema grant cannot reparent the base into a different permission tree.
	iam.Roles = append(iam.Roles, AccessRole{ID: "schema-editor", Name: "Schema editor", Actions: []string{"bases.read", "bases.write"}})
	iam.Grants = append(iam.Grants, AccessGrant{ID: "schema", UserID: p.ID, RoleID: "schema-editor", BaseID: child.ID})
	iam = savePolicy(t, s, iam)
	child.ParentID = other.ID
	reject(t, s, p, "bases.save", child, 403)
	iam.Groups[0].Users = nil
	savePolicy(t, s, iam)
	reject(t, s, p, "records.get", map[string]any{"id": r.ID}, 404)
}
func TestAccessHiddenRelationshipsPreservedWithoutDisclosure(t *testing.T) {
	s, b, other, p, _ := accessFixture(t)
	b.Fields = append(b.Fields, Field{ID: "related", Name: "Related", Type: "relation"})
	b = call(t, s, "bases.save", b).(*Base)
	hidden := rec(t, s, other, "Secret", 9)
	r := rec(t, s, b, "Visible", 2)
	r.Fields = map[string]any{"related": []string{hidden.ID}}
	r = call(t, s, "records.save", r).(*Record)
	d := as(t, s, p, "records.get", map[string]any{"id": r.ID}).(map[string]any)["record"].(*Computed)
	if len(stringsFrom(d.Fields["related"])) != 0 {
		t.Fatal("read leaked relation")
	}
	d.Title = "Edited safely"
	saved := as(t, s, p, "records.save", d.Record).(*Record)
	if len(stringsFrom(saved.Fields["related"])) != 0 {
		t.Fatal("write response leaked relation")
	}
	full := detail(t, s, r.ID)
	if !has(stringsFrom(full.Fields["related"]), hidden.ID) {
		t.Fatal("hidden relation erased")
	}
	another := rec(t, s, other, "Other secret", 1)
	saved.Fields["related"] = []string{another.ID}
	reject(t, s, p, "records.save", saved, 403)
}
func TestAccessHiddenChildArchiveRollsBack(t *testing.T) {
	s, b, _, p, iam := accessFixture(t)
	parent := rec(t, s, b, "Summary", 0)
	child := rec(t, s, b, "Private child", 5)
	child.ParentID = parent.ID
	child = call(t, s, "records.save", child).(*Record)
	iam.Rules = []AccessRule{{ID: "child-deny", Name: "Private child", Effect: "deny", UserID: p.ID, RecordID: child.ID, Actions: []string{"records.read", "records.write"}}}
	savePolicy(t, s, iam)
	d := as(t, s, p, "records.get", map[string]any{"id": parent.ID}).(map[string]any)["record"].(*Computed)
	if d.ChildCount != 0 || d.RollupEstimate != 0 {
		t.Fatal("private child counted", d)
	}
	before := s.Store.Revision()
	reject(t, s, p, "records.archive", map[string]any{"id": parent.ID, "version": parent.Version, "archived": true}, 403)
	if s.Store.Revision() != before || detail(t, s, parent.ID).Archived || detail(t, s, child.ID).Archived {
		t.Fatal("archive was not atomic")
	}
}
func TestAccessHiddenParentSurvivesEdit(t *testing.T) {
	s, b, _, p, iam := accessFixture(t)
	parent := rec(t, s, b, "Private parent", 0)
	child := rec(t, s, b, "Child", 2)
	child.ParentID = parent.ID
	child = call(t, s, "records.save", child).(*Record)
	iam.Rules = []AccessRule{{ID: "parent-deny", Name: "Private parent", Effect: "deny", UserID: p.ID, RecordID: parent.ID, Actions: []string{"records.read", "records.write"}}}
	savePolicy(t, s, iam)
	d := as(t, s, p, "records.get", map[string]any{"id": child.ID}).(map[string]any)["record"].(*Computed)
	if d.ParentID != "" {
		t.Fatal("private parent leaked")
	}
	d.Title = "Edited child"
	got := as(t, s, p, "records.save", d.Record).(*Record)
	if got.ParentID != "" {
		t.Fatal("write leaked parent")
	}
	if detail(t, s, child.ID).ParentID != parent.ID {
		t.Fatal("hidden parent erased")
	}
}
func TestAccessTokenCeilingAndPolicyCAS(t *testing.T) {
	s, b, _, _, iam := accessFixture(t)
	r := rec(t, s, b, "Task", 1)
	v, e := s.AuthCommand(admin, "tokens.create", mustJSON(map[string]any{"name": "admin read only", "scope": "read", "days": 1}))
	if e != nil {
		t.Fatal(e)
	}
	p, e := s.Bearer(v.(map[string]any)["secret"].(string))
	if e != nil {
		t.Fatal(e)
	}
	as(t, s, p, "records.get", map[string]any{"id": r.ID})
	reject(t, s, p, "records.save", r, 403)
	if _, e = s.AccessCommand(p, "iam.save", mustJSON(iam)); StatusOf(e) != 403 {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	result := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, e := s.AccessCommand(admin, "iam.save", mustJSON(iam)); result <- e }()
	}
	wg.Wait()
	close(result)
	successes, conflicts := 0, 0
	for e := range result {
		if e == nil {
			successes++
		} else if StatusOf(e) == 409 {
			conflicts++
		} else {
			t.Fatal(e)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatal(successes, conflicts)
	}
}
func TestAccessValidationAndRevocation(t *testing.T) {
	s, b, _, p, iam := accessFixture(t)
	r := rec(t, s, b, "Task", 1)
	for name, change := range map[string]func(*AccessPolicy){"unknown action": func(i *AccessPolicy) { i.Roles[0].Actions = []string{"everything"} }, "unknown user": func(i *AccessPolicy) { i.Grants[0].UserID = "unknown" }, "reserved attribute": func(i *AccessPolicy) { i.SubjectAttributes[p.ID] = map[string]string{"role": "admin"} }, "invalid condition": func(i *AccessPolicy) {
		i.Rules = []AccessRule{{ID: "bad", Name: "Invalid", Effect: "allow", Actions: []string{"records.read"}, Conditions: []AccessCondition{{Left: "client.ip", Op: "eval"}}}}
	}} {
		t.Run(name, func(t *testing.T) {
			copy := clone(iam)
			change(&copy)
			if _, e := s.AccessCommand(admin, "iam.save", mustJSON(copy)); StatusOf(e) != 400 {
				t.Fatal(e)
			}
		})
	}
	if e := s.Store.Write(admin, func(tx *Tx) error {
		u, e := get[User](tx, "user", p.ID)
		if e != nil {
			return e
		}
		u.Disabled = true
		return tx.put("user", u)
	}); e != nil {
		t.Fatal(e)
	}
	reject(t, s, p, "records.list", Query{}, 401)
	reject(t, s, p, "records.save", r, 401)
}
func TestAccessAuditAndPlanningClosedToPartialWorkspaces(t *testing.T) {
	s, b, other, p, iam := accessFixture(t)
	rec(t, s, b, "Public", 1)
	rec(t, s, other, "Secret", 900)
	iam.Roles = append(iam.Roles, AccessRole{ID: "planner", Name: "Planner", Actions: []string{"schedule.manage", "audit.read"}})
	iam.Grants = append(iam.Grants, AccessGrant{ID: "planning", UserID: p.ID, RoleID: "planner"})
	savePolicy(t, s, iam)
	reject(t, s, p, "schedule.preview", map[string]any{"start": "2026-09-07"}, 403)
	audits, e := s.ScopedAudit(p, "", 100)
	if e != nil || len(audits) != 0 {
		t.Fatal("audit leaked", audits, e)
	}
	p.TenantID = "different"
	reject(t, s, p, "records.list", Query{}, 403)
}
func TestAccessReadProjectionNeverExposesInternalCredentials(t *testing.T) {
	s, _, _, p, _ := accessFixture(t)
	_ = s.Store.Write(admin, func(tx *Tx) error {
		for _, kind := range []string{"auth-factor", "browser-session"} {
			tx.changes[kind+"/private"] = json.RawMessage(`{"id":"private","secret":"very-secret","csrf":"private-csrf"}`)
		}
		return nil
	})
	e := s.Store.ReadAs(p, func(tx *Tx) error {
		for _, kind := range []string{"auth-factor", "browser-session", "access-policy", "token"} {
			if len(all[map[string]any](tx, kind)) > 0 || tx.raw(kind, "private") != nil {
				t.Fatal("internal entity leaked", kind)
			}
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
}

func TestAccessSchemaUpgradeAndCapabilityProjection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "core.db")
	store, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.db.With(func(c *sqlite.Conn) error { return c.Exec(`UPDATE metadata SET value='1' WHERE key='schema'`) }); err != nil {
		t.Fatal(err)
	}
	store.Close()
	store, err = NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err = store.db.With(func(c *sqlite.Conn) error {
		rows, e := c.Query(`SELECT value FROM metadata WHERE key='schema'`)
		if e == nil && (len(rows) != 1 || rows[0]["value"] != SchemaVersion) {
			t.Fatal(rows)
		}
		return e
	}); err != nil {
		t.Fatal(err)
	}
	s, b, _, member, policy := accessFixture(t)
	record := rec(t, s, b, "Review-only item", 1)
	policy.Rules = append(policy.Rules, AccessRule{ID: "read-only-record", Name: "No edits", Effect: "deny", Actions: []string{"records.write"}, UserID: member.ID, RecordID: record.ID})
	savePolicy(t, s, policy)
	result := as(t, s, member, "records.get", map[string]string{"id": record.ID}).(map[string]any)["record"].(*Computed)
	if has(result.Actions, "records.write") || !has(result.Actions, "comments.write") {
		t.Fatal(result.Actions)
	}
}
