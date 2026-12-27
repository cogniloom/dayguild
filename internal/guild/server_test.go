package guild

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/web"
)

type testMember struct {
	t       *testing.T
	s       *Server
	cookies []*http.Cookie
	csrf    string
	p       core.Principal
}
type messageSink struct{ invites []string }

func (m *messageSink) Send(_ context.Context, _, _, body string) error {
	if _, v, ok := strings.Cut(body, "/guild/join?token="); ok {
		m.invites = append(m.invites, strings.Fields(v)[0])
	}
	return nil
}
func fixtureGateway(t *testing.T, data string) *Server {
	t.Helper()
	return fixtureGatewayWithLedger(t, data, oauthLedger)
}
func fixtureGatewayWithLedger(t *testing.T, data, ledger string) *Server {
	t.Helper()
	assets, _ := fs.Sub(web.Assets, "public")
	s, e := New(Config{Data: data, Key: bytes.Repeat([]byte{7}, 32), Assets: assets, Origin: oauthApp, Accounts: oauthAccounts, Ledger: ledger, Mail: &messageSink{}})
	if e != nil {
		if strings.Contains(e.Error(), "requires SQLCipher") && os.Getenv("DAYGUILD_TEST_CIPHER") == "" {
			t.Skip("run staging tests with SQLCipher")
		}
		t.Fatal(e)
	}
	return s
}
func memberFixture(t *testing.T, s *Server, name, invite string) *testMember {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", oauthApp+"/", nil)
	if e := s.login(w, r, Identity{strings.Repeat(name, 32), name + "@example.test", "Person " + name}, invite); e != nil {
		t.Fatal(e)
	}
	a := &testMember{t: t, s: s, cookies: w.Result().Cookies()}
	for _, v := range a.cookies {
		r.AddCookie(v)
	}
	_, p, b, release, e := s.browser(r)
	if e != nil {
		t.Fatal(e)
	}
	release()
	a.csrf = b.CSRF
	a.p = p
	return a
}
func (a *testMember) req(path, body, token string, wait bool) *httptest.ResponseRecorder {
	method := "GET"
	if body != "" {
		method = "POST"
	}
	r := httptest.NewRequest(method, a.s.c.Origin+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", a.s.c.Origin)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	} else {
		for _, c := range a.cookies {
			r.AddCookie(c)
		}
		r.Header.Set("X-CSRF-Token", a.csrf)
	}
	if wait {
		r.Header.Set("Prefer", "wait=25")
	}
	w := httptest.NewRecorder()
	a.s.ServeHTTP(w, r)
	return w
}
func (a *testMember) call(path, body, token string, status int) map[string]any {
	a.t.Helper()
	w := a.req(path, body, token, false)
	if w.Code != status {
		a.t.Fatalf("%s wanted %d got %d: %.300s", path, status, w.Code, w.Body.String())
	}
	var v map[string]any
	if status == 200 && json.Unmarshal(w.Body.Bytes(), &v) != nil {
		a.t.Fatalf("invalid JSON %.150s", w.Body.String())
	}
	return v
}
func (a *testMember) event(job map[string]any, token, body string, status int) {
	a.t.Helper()
	a.call("/guild/worker/event", fmt.Sprintf(`{"id":%q,"lease":%q,%s}`, job["id"], job["lease"], body), token, status)
}
func (a *testMember) link(background ...bool) string {
	a.t.Helper()
	an := testMember{s: a.s, t: a.t}
	x := an.call("/guild/link/start", "{}", "", 200)
	id := x["id"].(string)
	secret := x["secret"].(string)
	poll := fmt.Sprintf(`{"id":%q}`, id)
	an.call("/guild/link/poll", poll, secret, 204)
	an.call("/guild/link/poll", poll, strings.Repeat("x", 64), 401)
	an.call("/guild/link/info?id="+id, "", "", 401)
	if a.call("/guild/link/info?id="+id, "", "", 200)["code"] != x["code"] {
		a.t.Fatal("wrong link code")
	}
	a.call("/guild/link/approve", poll, "", 400)
	approve := fmt.Sprintf(`{"id":%q,"consent":true}`, id)
	if len(background) > 0 {
		approve = fmt.Sprintf(`{"id":%q,"consent":true,"pairBackground":%t}`, id, background[0])
	}
	a.call("/guild/link/approve", approve, "", 200)
	a.call("/guild/link/approve", approve, "", 410)
	token := an.call("/guild/link/poll", poll, secret, 200)["token"].(string)
	an.call("/guild/link/poll", poll, secret, 410)
	login := an.call("/guild/worker/claim", `{"mode":"byos"}`, token, 200)
	if login["kind"] != "login" {
		a.t.Fatal(login["kind"])
	}
	a.event(login, token, `"type":"device","verificationUrl":"https://auth.openai.com/codex/device","userCode":"TEST-ONLY"`, 200)
	if !strings.Contains(a.req("/guild/me", "", "", false).Body.String(), "TEST-ONLY") {
		a.t.Fatal("missing device")
	}
	a.event(login, token, `"type":"status","connected":true,"models":[{"id":"test-model","efforts":["low","high"],"defaultEffort":"low","isDefault":true}]`, 200)
	a.event(login, token, `"type":"status","connected":true`, 409)
	return token
}
func TestGatewayAssignmentWakeAndResume(t *testing.T) {
	data := t.TempDir()
	s := fixtureGateway(t, data)
	defer func() { s.Close() }()
	a := memberFixture(t, s, "a", "")
	b := memberFixture(t, s, "b", "")
	if b.p.TenantID == a.p.TenantID || a.p.TenantID == "" || memberFixture(t, s, "a", "").p.TenantID != a.p.TenantID {
		t.Fatal("tenant isolation")
	}
	for _, path := range []string{"/", "/site", "/site.js", "/guild/me", "/api/auth/me"} {
		if w := a.req(path, "", "", false); w.Code != 200 {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	token := a.link()
	a.call("/guild/config", `{"background":true,"model":"test-model","effort":"high","autoClose":true}`, "", 200)
	a.call("/guild/config", `{"background":true,"model":"other","effort":"high"}`, "", 400)
	for step, answer := range []string{"Guild Secret Canary", "Build software", "Ship beta", "Initial project", "Analyst", "All tests pass", "confirm"} {
		a.call("/guild/setup", fmt.Sprintf(`{"step":%d,"answer":%q}`, step, answer), "", 200)
	}
	if st := b.req("/guild/me", "", "", false).Body.String(); strings.Contains(st, "Canary") || strings.Contains(st, "test-model") {
		t.Fatal("cross-tenant data")
	}
	i, done, e := s.acquire(a.p.TenantID)
	if e != nil {
		t.Fatal(e)
	}
	boot, e := i.svc.Bootstrap(a.p)
	if e != nil {
		t.Fatal(e)
	}
	var base string
	for _, b := range boot["bases"].([]*core.Base) {
		if b.Kind == "project" {
			base = b.ID
		}
	}
	if base == "" {
		t.Fatal("missing project")
	}
	wait := make(chan *httptest.ResponseRecorder, 1)
	go func() { wait <- a.req("/guild/worker/claim", `{"mode":"byos"}`, token, true) }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.wake.Lock()
		n := len(s.wake.listeners)
		s.wake.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no listener")
		}
		time.Sleep(time.Millisecond)
	}
	r := core.Record{BaseID: base, Kind: "task", Status: "backlog", Priority: "normal", Title: "Test assignment", Assignees: []string{"dawn"}}
	raw, _ := json.Marshal(r)
	if _, e = i.svc.Execute(a.p, "records.save", raw); e != nil {
		t.Fatal(e)
	}
	done()
	var job map[string]any
	select {
	case w := <-wait:
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &job) != nil {
			t.Fatalf("claim: %d %.150s", w.Code, w.Body.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("event did not wake waiting worker")
	}
	if job["kind"] != "task" || job["model"] != "test-model" || job["effort"] != "high" {
		t.Fatal("incorrect assignment")
	}
	a.call("/guild/worker/claim", `{"mode":"byos"}`, token, 204)
	a.event(job, token, `"type":"result","outcome":"complete","text":"Evidence here"`, 200)
	a.call("/guild/chat", `{"text":"Please survive restart"}`, "", 200)
	s.Close()
	s = fixtureGateway(t, data)
	a.s = s
	chat := a.call("/guild/worker/claim", `{"mode":"byos"}`, token, 200)
	if chat["kind"] != "chat" {
		t.Fatal("missing durable queue")
	}
	a.event(chat, token, `"type":"result","text":"Done"`, 200)
	a.call("/guild/control", `{"action":"unpair"}`, "", 200)
	a.call("/guild/worker/claim", `{"mode":"byos"}`, token, 403)
	for _, file := range mustFiles(t, data) {
		content, e := os.ReadFile(file)
		if e != nil {
			t.Fatal(e)
		}
		for _, sentinel := range []string{"Guild Secret Canary", "a@example.test", "Please survive restart", "SQLite format 3"} {
			if bytes.Contains(content, []byte(sentinel)) {
				t.Fatal("unencrypted storage", filepath.Base(file))
			}
		}
	}
}
func mustFiles(t *testing.T, path string) []string {
	t.Helper()
	list, e := filepath.Glob(path + "/*.db*")
	if e != nil || len(list) < 3 {
		t.Fatal("database files missing")
	}
	return list
}
func TestGatewayInvitationsAndLimits(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	a := memberFixture(t, s, "a", "")
	for _, name := range []string{"b", "c", "d"} {
		a.call("/guild/invite", fmt.Sprintf(`{"email":"%s@example.test"}`, name), "", 200)
	}
	a.call("/guild/invite", `{"email":"extra@example.test"}`, "", 400)
	invite := s.c.Mail.(*messageSink).invites[0]
	b := memberFixture(t, s, "b", invite)
	if b.p.TenantID != a.p.TenantID || b.p.IsAdmin() {
		t.Fatal("invitation scope")
	}
	a.link()
	if strings.Contains(b.req("/guild/me", "", "", false).Body.String(), "test-model") {
		t.Fatal("member sees owner connection")
	}
	b.call("/guild/invite", `{"email":"x@example.test"}`, "", 403)
	a.call("/guild/remove", fmt.Sprintf(`{"id":%q}`, b.p.ID), "", 200)
	b.call("/guild/me", "", "", 401)
	i, done, e := s.acquire(a.p.TenantID)
	if e != nil {
		t.Fatal(e)
	}
	defer done()
	for _, kind := range []string{"portfolio", "project"} {
		max := 1
		if kind == "project" {
			max = 5
		}
		for n := 0; n <= max; n++ {
			key := fmt.Sprintf("P%d", n)
			if kind == "portfolio" {
				key = "ROOT"
			}
			base := core.DefaultBase(kind, fmt.Sprintf("Base %d", n), key)
			raw, _ := json.Marshal(base)
			_, e = i.svc.Execute(a.p, "bases.save", raw)
			if (n < max && e != nil) || (n == max && e == nil) {
				t.Fatalf("%s limit %d: %v", kind, n, e)
			}
		}
	}
}

func TestGatewayHostPoolAndBrowserGuards(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	s.c.HostToken = core.Secret()
	a := memberFixture(t, s, "a", "")
	before := a.csrf
	a.csrf = ""
	a.call("/guild/pair", `{"mode":"byos"}`, "", 403)
	a.csrf = before
	token := a.link()
	a.call("/guild/host/claim", "{}", s.c.HostToken, 204)
	a.call("/guild/host/claim", "{}", token, 403)
	a.call("/guild/worker/claim", `{"mode":"byok"}`, token, 403)
	a.call("/guild/control", `{"action":"unpair"}`, "", 200)
	key := strings.Repeat("test-key", 7)
	paired := a.call("/guild/pair", fmt.Sprintf(`{"mode":"byok","apiKey":%q}`, key), "", 200)
	if paired["token"] != nil {
		t.Fatal("host credential returned to browser")
	}
	job := a.call("/guild/host/claim", "{}", s.c.HostToken, 200)
	if job["mode"] != "byok" || job["apiKey"] != key || job["workerToken"] == s.c.HostToken {
		t.Fatal("incorrect host pool binding")
	}
	for _, sentinel := range []string{key, s.c.HostToken, job["workerToken"].(string), job["lease"].(string)} {
		if strings.Contains(a.req("/guild/me", "", "", false).Body.String(), sentinel) {
			t.Fatal("credential disclosed to browser")
		}
	}
	a.event(job, job["workerToken"].(string), `"type":"status","connected":true`, 200)
	a.call("/guild/control", `{"action":"unpair"}`, "", 200)
	a.call("/guild/host/claim", "{}", s.c.HostToken, 204)
	for _, op := range []string{"users.save", "identity.invitations.create", "security.mfa.begin", "agentConnections.save"} {
		i, done, e := s.acquire(a.p.TenantID)
		if e != nil {
			t.Fatal(e)
		}
		switch op {
		case "users.save":
			_, e = i.svc.AuthCommand(a.p, op, nil)
		case "security.mfa.begin":
			_, e = i.svc.SecurityCommand(a.p, op, nil)
		default:
			_, e = i.svc.Execute(a.p, op, nil)
		}
		done()
		if core.StatusOf(e) != 403 {
			t.Fatalf("%s guard: %v", op, e)
		}
		if op == "users.save" && !strings.Contains(e.Error(), "Your guild") {
			t.Fatalf("missing Guild membership guidance: %v", e)
		}
	}
}
func TestGatewayHandoffUsesOriginatingMember(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	a := memberFixture(t, s, "a", "")
	for step, answer := range []string{"Guild", "Campaign", "Audience", "Launch", "Writer", "Reviewed", "confirm"} {
		a.call("/guild/setup", fmt.Sprintf(`{"step":%d,"answer":%q}`, step, answer), "", 200)
	}
	a.call("/guild/invite", `{"email":"b@example.test"}`, "", 200)
	b := memberFixture(t, s, "b", s.c.Mail.(*messageSink).invites[0])
	ta, tb := a.link(), b.link()
	for _, m := range []*testMember{a, b} {
		m.call("/guild/config", `{"background":true}`, "", 200)
	}
	i, done, e := s.acquire(a.p.TenantID)
	if e != nil {
		t.Fatal(e)
	}
	defer done()
	for _, user := range []*testMember{a, b} {
		if err := i.svc.SetGuildMemory(user.p, &core.GuildMemory{Project: "fixture", Topic: "writer", Revision: 1, Body: "private-" + user.p.ID}); err != nil {
			t.Fatal(err)
		}
	}
	boot, e := i.svc.Bootstrap(a.p)
	if e != nil {
		t.Fatal(e)
	}
	var project, writer string
	for _, b := range boot["bases"].([]*core.Base) {
		if b.Kind == "project" {
			project = b.ID
		}
	}
	for _, r := range boot["resources"].([]*core.Resource) {
		if r.Name == "Writer" {
			writer = r.ID
		}
	}
	if writer == "" || project == "" {
		t.Fatal("missing teammate or project")
	}
	b.call("/guild/profile", fmt.Sprintf(`{"resourceId":%q,"model":"test-model","effort":"high","instructions":"Summarize in a paragraph"}`, writer), "", 200)
	raw, _ := json.Marshal(core.Record{BaseID: project, Kind: "task", Status: "backlog", Priority: "normal", Title: "Write copy", Assignees: []string{"dawn"}})
	if _, e = i.svc.Execute(b.p, "records.save", raw); e != nil {
		t.Fatal(e)
	}
	const claim = "/guild/worker/claim"
	const mode = `{"mode":"byos"}`
	a.call(claim, mode, ta, 204)
	job := b.call(claim, mode, tb, 200)
	b.event(job, tb, fmt.Sprintf(`"type":"result","outcome":"handoff","handoff":%q,"text":"Please write copy"`, writer), 200)
	a.call(claim, mode, ta, 204)
	next := b.call(claim, mode, tb, 200)
	for _, claimed := range []map[string]any{job, next} {
		prompt := claimed["prompt"].(string)
		if strings.Contains(prompt, "private-"+a.p.ID) || !strings.Contains(prompt, "private-"+b.p.ID) {
			t.Fatal("task used wrong member memory")
		}
	}
	if next["effort"] != "high" || !strings.Contains(next["instructions"].(string), "Summarize") {
		t.Fatal("profile not applied")
	}
	b.event(next, tb, `"type":"result","outcome":"continue","text":"First draft","threadId":"sample"`, 200)
	next = b.call(claim, mode, tb, 200)
	if next["threadId"] != "sample" || !strings.Contains(next["prompt"].(string), "First draft") {
		t.Fatal("checkpoint lost")
	}
	b.event(next, tb, `"type":"result","outcome":"complete","text":"Finished draft"`, 200)
	b.call("/guild/job", fmt.Sprintf(`{"action":"approve","id":%q}`, next["id"]), "", 200)
	a.call(claim, mode, ta, 204)
	b.call(claim, mode, tb, 204)
}

func TestGatewayPrivateResponsePolicy(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	a := memberFixture(t, s, "a", "")
	for _, path := range []string{"/guild/me", "/guild/unknown"} {
		headers := a.req(path, "", "", false).Header()
		for name, value := range map[string]string{"Cache-Control": "no-store", "Referrer-Policy": "no-referrer", "X-Content-Type-Options": "nosniff", "X-Frame-Options": "DENY", "Permissions-Policy": "camera=(), microphone=(), geolocation=()"} {
			if headers.Get(name) != value {
				t.Errorf("%s %s: %q", path, name, headers.Get(name))
			}
		}
	}
}

func TestGatewayBackgroundChoiceAndOptOut(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	a := memberFixture(t, s, "a", "")
	for step, answer := range []string{"Guild", "Campaign", "Audience", "Launch", "Writer", "Reviewed", "confirm"} {
		a.call("/guild/setup", fmt.Sprintf(`{"step":%d,"answer":%q}`, step, answer), "", 200)
	}
	a.link(true)
	assertSettings := func(want bool) {
		t.Helper()
		config := a.call("/guild/me", "", "", 200)["assistant"].(map[string]any)
		if config["background"] != want || config["autoClose"] != false {
			t.Fatalf("background=%v autoClose=%v", config["background"], config["autoClose"])
		}
	}
	assertSettings(true)
	a.call("/guild/config", `{"background":false}`, "", 200)
	a.call("/guild/control", `{"action":"unpair"}`, "", 200)
	token := a.link()
	assertSettings(false)
	i, done, err := s.acquire(a.p.TenantID)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	boot, err := i.svc.Bootstrap(a.p)
	if err != nil {
		t.Fatal(err)
	}
	var base string
	for _, b := range boot["bases"].([]*core.Base) {
		if b.Kind == "project" {
			base = b.ID
		}
	}
	raw, _ := json.Marshal(core.Record{BaseID: base, Kind: "task", Status: "backlog", Priority: "normal", Title: "Check dispatch", Assignees: []string{"dawn"}})
	if _, err = i.svc.Execute(a.p, "records.save", raw); err != nil {
		t.Fatal(err)
	}
	claim := func(code int) map[string]any { return a.call("/guild/worker/claim", `{"mode":"byos"}`, token, code) }
	claim(204)
	a.call("/guild/config", `{"background":true}`, "", 200)
	job := claim(200)
	a.event(job, token, `"type":"result","outcome":"complete","text":"Done"`, 200)
	claim(204)
	assertSettings(true)
}

func TestGatewayTaskMetrics(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	a := memberFixture(t, s, "a", "")
	const path = "/guild/task-metrics"
	for _, query := range []string{"", "?minutes=1&minutes=5", "?minutes=1.5", "?minutes=0", "?minutes=1441"} {
		a.call(path+query, "", "", 400)
	}
	for _, query := range []string{"?minutes=1", "?minutes=1440"} {
		out := a.call(path+query, "", "", 200)
		if len(out) != 4 || out["created"] != 0.0 || out["worked"] != 0.0 || out["completed"] != 0.0 || out["asOf"] == nil {
			t.Fatalf("unexpected metrics: %v", out)
		}
	}
	visitor := &testMember{t: t, s: s}
	visitor.call(path+"?minutes=15", "", "", 401)
}

func TestMultiplePersonalRunners(t *testing.T) {
	data := t.TempDir()
	s := fixtureGateway(t, data)
	defer func() { s.Close() }()
	a := memberFixture(t, s, "a", "")
	first := a.link(true)
	a.reportHost(first, strings.Repeat("a", 32), "linux-amd64", "2.1.0", false, 204)
	second := a.link(false)
	if second == first {
		t.Fatal("shared credentials")
	}
	a.reportHost(second, strings.Repeat("b", 32), "linux-amd64", "2.1.0", false, 204)
	a.hosts(2)
	if a.call("/guild/me", "", "", 200)["pairBackground"] != true {
		t.Fatal("adding a runner changed background preference")
	}
	claim := func(token string, status int) map[string]any {
		return a.call("/guild/worker/claim", `{"mode":"byos"}`, token, status)
	}
	a.call("/guild/chat", `{"text":"Open a conversation"}`, "", 200)
	chat := claim(second, 200)
	a.event(chat, first, `"type":"heartbeat"`, 409)
	a.event(chat, second, `"type":"result","text":"Done","threadId":"native_second"`, 200)
	s.Close()
	s = fixtureGateway(t, data)
	a.s = s
	a.call("/guild/chat", `{"text":"Continue"}`, "", 200)
	claim(first, 204)
	more := claim(second, 200)
	if more["threadId"] != "native_second" {
		t.Fatal("lost native thread")
	}
	third := a.call("/guild/pair", `{"mode":"byos","addRunner":true}`, "", 200)["token"].(string)
	login := claim(third, 200)
	if login["kind"] != "login" {
		t.Fatal("missing dedicated login")
	}
	a.event(login, third, `"type":"status","connected":false`, 200)
	a.event(more, second, `"type":"result","text":"Continued","threadId":"native_second"`, 200)
	claim(first, 204)
	claim(second, 204)
	a.call("/guild/thread", `{"action":"new"}`, "", 200)
	a.call("/guild/chat", `{"text":"A fresh chat"}`, "", 200)
	claim(third, 204)
	a.event(claim(first, 200), first, `"type":"result","text":"Done"`, 200)
	a.call("/guild/control", `{"action":"unpair"}`, "", 200)
	for _, token := range []string{first, second, third} {
		claim(token, 403)
	}
	a.hosts(0)
}
