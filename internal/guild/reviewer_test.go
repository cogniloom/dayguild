package guild

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/sqlite"
)

func reviewerBase(t *testing.T, s *Server, owner *testMember, parent, prefix string) (*core.Service, *core.Base) {
	t.Helper()
	i, release, err := s.acquire(owner.p.TenantID)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	b, err := i.svc.CreateBase(owner.p, "project", "Project "+prefix, prefix, parent)
	if err != nil {
		t.Fatal(err)
	}
	return i.svc, b
}

func reviewerCmd(t *testing.T, svc *core.Service, owner *testMember, op string, arg any) any {
	t.Helper()
	body, err := json.Marshal(arg)
	if err != nil {
		t.Fatal(err)
	}
	out, err := svc.Execute(owner.p, op, body)
	if err != nil {
		t.Fatalf("%s: %v", op, err)
	}
	return out
}

func TestGatewayProjectReviewer(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	owner := memberFixture(t, s, "a", "")
	svc, b := reviewerBase(t, s, owner, "", "BW")
	_, child := reviewerBase(t, s, owner, b.ID, "CH")
	_, other := reviewerBase(t, s, owner, "", "ZZ")
	reviewerCmd(t, svc, owner, "records.save", core.Record{BaseID: child.ID, Title: "Unrelated", Priority: "normal", Kind: "task", Status: "backlog"})
	hidden := reviewerCmd(t, svc, owner, "records.save", core.Record{BaseID: other.ID, Title: "Unrelated", Priority: "normal", Kind: "task", Status: "backlog"}).(*core.Record)
	reviewerCmd(t, svc, owner, "automations.save", core.Rule{BaseID: b.ID, Name: "Assign to Dawn", Enabled: true, Trigger: "record.created", ActionField: "assignees", ActionValue: []string{"dawn"}})
	owner.call("/guild/invite", fmt.Sprintf(`{"email":"b@example.test","projectId":%q,"sourceAccess":true}`, b.ID), "", 200)
	g := memberFixture(t, s, "b", s.c.Mail.(*messageSink).invites[0])
	if g.p.Role != "reviewer" || !g.p.SourceAccess || g.p.ReviewerProjectID != b.ID || g.p.CanWrite() {
		t.Fatal("wrong reviewer principal")
	}
	if g.call("/api/auth/me", "", "", 200)["csrf"] != g.csrf {
		t.Fatal("no session token")
	}
	me := g.call("/guild/me", "", "", 200)
	if me["reviewerProjectId"] != b.ID || me["sourceAccess"] != true || me["reviewerProjectName"] != b.Name || me["reviewerPaused"] != false {
		t.Fatal(me)
	}
	for _, k := range []string{"members", "jobs", "assistant", "notifications", "memoryNote", "profiles", "setup"} {
		if _, ok := me[k]; ok {
			t.Fatalf("reviewer saw %s", k)
		}
	}
	if raw := g.req("/guild/me", "", "", false).Body.String(); strings.Contains(raw, owner.p.Email) || strings.Contains(raw, other.ID) {
		t.Fatal("roster or project details in reviewer session")
	}
	for _, path := range []string{"/api/v1/events", "/api/v1/bootstrap", "/api/v1/assets/download", "/guild/hosts", "/guild/workspaces", "/guild/ideas/dayguild", "/guild/task-metrics", "/guild/link/info"} {
		g.call(path, "", "", 403)
	}
	for _, path := range []string{"/api/v1/command", "/guild/invite", "/guild/pair", "/guild/link/approve", "/guild/live", "/guild/chat", "/guild/job", "/guild/config", "/guild/decision", "/guild/workspaces", "/guild/create", "/guild/remove"} {
		g.call(path, "{}", "", 403)
	}
	g.call("/guild/switch", `{"id":"000000000000000000000000"}`, "", 403)
	owner.call("/guild/reviewer/issues", "", "", 403)
	scope := fmt.Sprintf(`{"projectId":%q}`, b.ID)
	if got := g.call("/guild/results/list", scope, "", 200); got["sourceAccess"] != true || got["owner"] != false || got["endpoint"] != nil {
		t.Fatal(got)
	}
	g.call("/guild/results/configure", scope, "", 403)
	g.call("/guild/results/list", fmt.Sprintf(`{"projectId":%q}`, child.ID), "", 404)
	g.call("/guild/results/list", fmt.Sprintf(`{"projectId":%q,"recordId":%q}`, b.ID, hidden.ID), "", 404)

	g.call("/guild/reviewer/create", `{"title":"Test","assignees":["dawn"]}`, "", 400)
	g.call("/guild/reviewer/create", fmt.Sprintf(`{"title":"Test","baseId":%q}`, other.ID), "", 400)
	g.call("/guild/reviewer/issues?recordId="+hidden.ID, "", "", 404)
	g.call("/guild/reviewer/comment", fmt.Sprintf(`{"recordId":%q,"body":"Test"}`, hidden.ID), "", 404)
	csrf := g.csrf
	g.csrf = ""
	g.call("/guild/reviewer/create", `{"title":"No CSRF"}`, "", 403)
	g.call("/guild/results/list", scope, "", 403)
	g.csrf = csrf
	id := g.call("/guild/reviewer/create", `{"title":"Broken lighting","description":"Shadow detail"}`, "", 200)["recordId"].(string)
	list := g.call("/guild/reviewer/issues", "", "", 200)["issues"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["id"] != id || list[0].(map[string]any)["description"] != "" {
		t.Fatal(list)
	}
	r := reviewerCmd(t, svc, owner, "records.get", map[string]string{"id": id}).(map[string]any)["record"].(*core.Computed)
	if len(r.Assignees) != 0 || r.BaseID != b.ID || r.Status != "backlog" {
		t.Fatal("reviewer triggered assignment or changed project")
	}
	g.call("/guild/reviewer/comment", fmt.Sprintf(`{"recordId":%q,"body":"@reviewers Steps"}`, id), "", 200)
	reviewerCmd(t, svc, owner, "comments.create", map[string]string{"recordId": id, "body": "Thanks name@reviewers @ReviewersOnly"})
	detail := g.call("/guild/reviewer/issues?recordId="+id, "", "", 200)["issues"].([]any)[0].(map[string]any)
	comments := detail["comments"].([]any)
	if detail["description"] != "Shadow detail" || len(comments) != 2 || comments[0].(map[string]any)["author"] != "You" || comments[1].(map[string]any)["author"] != "Project member" {
		t.Fatal(detail)
	}
	latestMention := func() any {
		return g.call("/guild/reviewer/issues", "", "", 200)["issues"].([]any)[0].(map[string]any)["latestMentionAt"]
	}
	if latestMention() != nil {
		t.Fatal("own comment or partial mention created an alert")
	}
	for _, body := range []string{"Hello @Person B!", "@REVIEWERS, please check."} {
		comment := reviewerCmd(t, svc, owner, "comments.create", map[string]string{"recordId": id, "body": body}).(*core.Comment)
		if latestMention() != comment.CreatedAt {
			t.Fatal("missing reviewer mention")
		}
	}
	reviewerCmd(t, svc, owner, "comments.create", map[string]string{"recordId": hidden.ID, "body": "@reviewers prior to join"})
	policy0, err := svc.AccessCommand(owner.p, "iam.get", nil)
	if err != nil {
		t.Fatal(err)
	}
	policy := policy0.(map[string]any)["policy"].(core.AccessPolicy)
	policy.Grants = []core.AccessGrant{{ID: "broad", UserID: g.p.ID, RoleID: "contributor"}}
	raw, _ := json.Marshal(policy)
	if _, err = svc.AccessCommand(owner.p, "iam.save", raw); err != nil {
		t.Fatal(err)
	}
	if !svc.Permission(g.p, "records.read", b.ID, id) || svc.Permission(g.p, "records.read", child.ID, "") || svc.Permission(g.p, "bases.read", other.ID, "") || svc.Permission(g.p, "records.write", b.ID, id) {
		t.Fatal("project ceiling expanded")
	}
	b.Paused = true
	b = reviewerCmd(t, svc, owner, "bases.save", b).(*core.Base)
	if g.call("/guild/me", "", "", 200)["reviewerPaused"] != true {
		t.Fatal("pause hidden")
	}
	g.call("/guild/reviewer/issues", "", "", 409)
	g.call("/guild/results/list", scope, "", 404)
	g.call("/guild/reviewer/create", `{"title":"Pause"}`, "", 409)
	g.call("/guild/reviewer/comment", fmt.Sprintf(`{"recordId":%q,"body":"Pause"}`, id), "", 409)
	b.Paused = false
	reviewerCmd(t, svc, owner, "bases.save", b)
	g.call("/guild/reviewer/issues", "", "", 200)
	owner.call("/guild/remove", fmt.Sprintf(`{"id":%q}`, g.p.ID), "", 200)
	g.call("/guild/reviewer/issues", "", "", 401)
	if _, err = svc.ReviewerCreate(g.p, "stale session", ""); core.StatusOf(err) != 401 {
		t.Fatal("stale principal after removal", err)
	}
	// Rejoining another project with source access off must not revive the
	// old browser session, previous scope, source access or broad IAM grant.
	owner.call("/guild/invite", fmt.Sprintf(`{"email":"b@example.test","projectId":%q}`, other.ID), "", 200)
	fresh := memberFixture(t, s, "b", s.c.Mail.(*messageSink).invites[1])
	if fresh.p.ID != g.p.ID || fresh.p.SourceAccess || fresh.p.ReviewerProjectID != other.ID || svc.Permission(fresh.p, "bases.read", b.ID, "") {
		t.Fatal("previous reviewer scope restored")
	}
	fresh.call("/guild/reviewer/issues?recordId="+id, "", "", 404)
	fresh.call("/guild/results/list", scope, "", 404)
	if fresh.call("/guild/results/list", fmt.Sprintf(`{"projectId":%q}`, other.ID), "", 200)["sourceAccess"] != false {
		t.Fatal("old download permission restored")
	}
	rejoined := fresh.call("/guild/reviewer/issues?recordId="+hidden.ID, "", "", 200)
	if rejoined["issues"].([]any)[0].(map[string]any)["latestMentionAt"] != nil {
		t.Fatal("pre-membership mention created an alert")
	}
	g.call("/guild/reviewer/issues", "", "", 401)
	if _, err = svc.ReviewerIssues(g.p, ""); core.StatusOf(err) != 401 {
		t.Fatal("old user version regained access", err)
	}
}

func TestGatewayReviewerInvitePolicy(t *testing.T) {
	data := t.TempDir()
	s := fixtureGateway(t, data)
	defer func() { s.Close() }()
	a := memberFixture(t, s, "a", "")
	svc, b := reviewerBase(t, s, a, "", "BW")
	for _, body := range []string{`{"email":"b@example.test","projectId":""}`, `{"email":"b@example.test","projectId":null}`, `{"email":"b@example.test","sourceAccess":true}`} {
		a.call("/guild/invite", body, "", 400)
	}
	a.call("/guild/invite", `{"email":"b@example.test","projectId":"missing"}`, "", 404)
	if len(s.c.Mail.(*messageSink).invites) != 0 {
		t.Fatal("sent invalid invite")
	}
	a.call("/guild/invite", fmt.Sprintf(`{"email":"b@example.test","projectId":%q}`, b.ID), "", 200)
	token := s.c.Mail.(*messageSink).invites[0]
	b.Paused = true
	b = reviewerCmd(t, svc, a, "bases.save", b).(*core.Base)
	identity := Identity{strings.Repeat("b", 32), "b@example.test", "Person b"}
	if err := s.login(httptest.NewRecorder(), httptest.NewRequest("GET", oauthApp+"/", nil), identity, token); core.StatusOf(err) != 409 {
		t.Fatal("accepted paused project", err)
	}
	b.Paused = false
	reviewerCmd(t, svc, a, "bases.save", b)
	s.Close()
	s = fixtureGateway(t, data)
	g := memberFixture(t, s, "b", token)
	if g.p.ReviewerProjectID != b.ID || g.p.SourceAccess {
		t.Fatal("scope lost on restart")
	}
	if err := s.login(httptest.NewRecorder(), httptest.NewRequest("GET", oauthApp+"/", nil), identity, token); core.StatusOf(err) != 403 {
		t.Fatal("invite replay", err)
	}
	g.call("/api/auth/logout", "{}", "", 200)
	g.call("/guild/me", "", "", 401)
	s.Close()
	s = fixtureGateway(t, data)
	g = memberFixture(t, s, "b", "")
	if g.p.Role != "reviewer" || g.p.ReviewerProjectID != b.ID || g.p.SourceAccess {
		t.Fatal("lost scope on re-login")
	}
}

func TestGatewayInterruptedMemberRemoval(t *testing.T) {
	dir := t.TempDir()
	s := fixtureGateway(t, dir)
	defer func() { s.Close() }()
	owner := memberFixture(t, s, "a", "")
	_, project := reviewerBase(t, s, owner, "", "BW")
	_, next := reviewerBase(t, s, owner, "", "ZZ")
	owner.call("/guild/invite", fmt.Sprintf(`{"email":"b@example.test","projectId":%q,"sourceAccess":true}`, project.ID), "", 200)
	guest := memberFixture(t, s, "b", s.c.Mail.(*messageSink).invites[0])
	memberFixture(t, s, "c", "") // A second member with a personal Guild.
	owner.call("/guild/invite", `{"email":"c@example.test"}`, "", 200)
	editor := memberFixture(t, s, "c", s.c.Mail.(*messageSink).invites[1])

	// Fail the second database commit after credentials have been revoked.
	if err := s.exec(`CREATE TRIGGER interrupt_removal BEFORE DELETE ON members BEGIN SELECT RAISE(ABORT,'test fault'); END`); err != nil {
		t.Fatal(err)
	}
	for _, m := range []*testMember{guest, editor} {
		owner.call("/guild/remove", fmt.Sprintf(`{"id":%q}`, m.p.ID), "", 500)
		m.call("/guild/me", "", "", 401)
	}
	s.Close()
	s = fixtureGateway(t, dir)
	if err := s.exec("DROP TRIGGER interrupt_removal"); err != nil {
		t.Fatal(err)
	}
	if rows, err := s.rows("SELECT account FROM members WHERE guild=?", owner.p.TenantID); err != nil || len(rows) != 3 {
		t.Fatal("expected stale registry memberships", err)
	}
	identity := Identity{strings.Repeat("b", 32), "b@example.test", "Person b"}
	if err := s.login(httptest.NewRecorder(), httptest.NewRequest("GET", oauthApp+"/", nil), identity, ""); core.StatusOf(err) != 403 {
		t.Fatal("stale reviewer login", err)
	}
	personal := memberFixture(t, s, "c", "")
	personal.call("/guild/switch", fmt.Sprintf(`{"id":%q}`, owner.p.TenantID), "", 403)

	owner = memberFixture(t, s, "a", "")
	owner.call("/guild/invite", fmt.Sprintf(`{"email":"b@example.test","projectId":%q}`, next.ID), "", 200)
	fresh := memberFixture(t, s, "b", s.c.Mail.(*messageSink).invites[0])
	if fresh.p.ReviewerProjectID != next.ID || fresh.p.SourceAccess {
		t.Fatal("re-invitation failed to replace revoked scope")
	}
	guest.s = s
	guest.call("/guild/me", "", "", 401)
	if rows, err := s.rows("SELECT account FROM members WHERE guild=?", owner.p.TenantID); err != nil || len(rows) != 2 {
		t.Fatal("removed members still occupy seats", err)
	}
}

func TestReviewerExistingMembershipMigration(t *testing.T) {
	db, err := sqlite.Open(t.TempDir() + "/old.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	err = db.Transaction(func(tx *sqlite.Conn) error {
		for _, q := range []string{
			"CREATE TABLE members(guild TEXT, account TEXT, PRIMARY KEY(guild,account))",
			"CREATE TABLE invites(hash TEXT PRIMARY KEY, guild TEXT, email TEXT NOT NULL, expires INTEGER NOT NULL, UNIQUE(guild,email))",
			"INSERT INTO members VALUES('guild','a')",
			"INSERT INTO invites VALUES('digest','guild','b@example.test',123)",
		} {
			if err := tx.Exec(q); err != nil {
				return err
			}
		}
		for range 2 {
			if err := migrateReviewerScopes(tx); err != nil {
				return err
			}
		}
		for _, q := range []string{
			"SELECT * FROM members WHERE account='a'",
			"SELECT * FROM invites WHERE hash='digest'",
		} {
			rows, err := tx.Query(q)
			if err != nil {
				return err
			}
			if len(rows) != 1 || rows[0]["reviewer_project"] != "" || rows[0]["source_access"] != int64(0) {
				t.Fatal("legacy membership changed")
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestGatewayReviewerDenyPolicy(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	owner := memberFixture(t, s, "a", "")
	svc, b := reviewerBase(t, s, owner, "", "BW")
	owner.call("/guild/invite", fmt.Sprintf(`{"email":"b@example.test","projectId":%q}`, b.ID), "", 200)
	g := memberFixture(t, s, "b", s.c.Mail.(*messageSink).invites[0])
	id := g.call("/guild/reviewer/create", `{"title":"Project issue","description":"Confidential notes"}`, "", 200)["recordId"].(string)
	reviewerCmd(t, svc, owner, "comments.create", map[string]string{"recordId": id, "body": "@reviewers private note"})
	policy0, err := svc.AccessCommand(owner.p, "iam.get", nil)
	if err != nil {
		t.Fatal(err)
	}
	policy := policy0.(map[string]any)["policy"].(core.AccessPolicy)
	policy.LegacyRoles = false
	policy.FieldRules = []core.FieldRule{{ID: "description", Kind: "record", Name: "Private descriptions", BaseID: b.ID, UserID: g.p.ID, Field: "description", Effect: "deny", Actions: []string{"read"}}}
	policy.Rules = []core.AccessRule{{ID: "comments", Name: "Private comments", BaseID: b.ID, UserID: g.p.ID, Effect: "deny", Actions: []string{"comments.read", "comments.write"}}}
	raw, _ := json.Marshal(policy)
	if _, err = svc.AccessCommand(owner.p, "iam.save", raw); err != nil {
		t.Fatal(err)
	}
	detail := g.call("/guild/reviewer/issues?recordId="+id, "", "", 200)["issues"].([]any)[0].(map[string]any)
	if detail["title"] != "Project issue" || detail["description"] != "" || len(detail["comments"].([]any)) != 0 || detail["latestMentionAt"] != nil {
		t.Fatal(detail)
	}
	g.call("/guild/reviewer/comment", fmt.Sprintf(`{"recordId":%q,"body":"Test"}`, id), "", 403)
	g.call("/guild/reviewer/create", `{"title":"Not allowed","description":"test"}`, "", 403)
}
