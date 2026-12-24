package tenancy

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func ws(t *testing.T, rt *Runtime, host, op string, args any, h map[string]string, status int) *httptest.ResponseRecorder {
	t.Helper()
	method := "POST"
	if op == "" {
		method = "GET"
	}
	w := tenantRequest(rt, host, method, "/api/workspaces"+op, args, h)
	if w.Code != status {
		t.Fatalf("%s expected %d, got %d: %s", op, status, w.Code, w.Body.String())
	}
	return w
}
func flowFrom(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	redirect := jsonObject(t, w)["redirect"].(string)
	u, e := url.Parse(redirect)
	if e != nil {
		t.Fatal(e)
	}
	parts := strings.Split(u.Fragment, "/")
	if len(parts) != 3 {
		t.Fatal("missing handoff")
	}
	return parts[2]
}
func openWorkspaces(t *testing.T) (*Runtime, Config) {
	t.Helper()
	c, _ := configFixture(t)
	rt, e := Open(c, fstest.MapFS{})
	if e != nil {
		t.Fatal(e)
	}
	return rt, c
}
func connect(t *testing.T, rt *Runtime, ha, hb map[string]string) {
	t.Helper()
	f := flowFrom(t, ws(t, rt, "alpha.example.test", "/connect/start", map[string]string{"origin": "https://beta.example.test"}, ha, 200))
	ws(t, rt, "beta.example.test", "/connect/info", map[string]string{"flow": f}, hb, 200)
	f = flowFrom(t, ws(t, rt, "beta.example.test", "/connect/approve", map[string]string{"flow": f}, hb, 200))
	ws(t, rt, "alpha.example.test", "/connect/finish", map[string]string{"flow": f}, ha, 200)
}
func switchTenant(t *testing.T, rt *Runtime, ha map[string]string) (map[string]string, string) {
	t.Helper()
	f := flowFrom(t, ws(t, rt, "alpha.example.test", "/switch/start", map[string]string{"tenantId": "beta"}, ha, 200))
	anon := map[string]string{"Origin": "https://beta.example.test"}
	bound := ws(t, rt, "beta.example.test", "/switch/begin", map[string]string{"flow": f}, anon, 200)
	f = flowFrom(t, ws(t, rt, "alpha.example.test", "/switch/authorize", map[string]string{"flow": f}, ha, 200))
	anon["Cookie"] = bound.Result().Cookies()[0].String()
	end := ws(t, rt, "beta.example.test", "/switch/finish", map[string]string{"flow": f}, anon, 200)
	h := map[string]string{"Origin": "https://beta.example.test"}
	for _, c := range end.Result().Cookies() {
		if c.Name == "__Host-strata_session" {
			h["Cookie"] = c.Name + "=" + c.Value
		}
	}
	w := tenantRequest(rt, "beta.example.test", "GET", "/api/auth/me", nil, h)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	h["X-CSRF-Token"] = jsonObject(t, w)["csrf"].(string)
	return h, f
}
func TestWorkspaceLinkRequiresBothAccountsAndSameSourceSession(t *testing.T) {
	rt, _ := openWorkspaces(t)
	defer rt.Close()
	ha := loginTenant(t, rt, "alpha.example.test")
	hb := loginTenant(t, rt, "beta.example.test")
	initial := jsonObject(t, ws(t, rt, "alpha.example.test", "", nil, ha, 200))
	if len(initial["workspaces"].([]any)) != 1 {
		t.Fatal("same email implicitly linked accounts")
	}
	f := flowFrom(t, ws(t, rt, "alpha.example.test", "/connect/start", map[string]string{"origin": "https://beta.example.test"}, ha, 200))
	arg := map[string]string{"flow": f}
	ws(t, rt, "alpha.example.test", "/connect/info", arg, ha, 403)
	ws(t, rt, "beta.example.test", "/connect/approve", arg, map[string]string{"Origin": "https://beta.example.test"}, 401)
	arg["flow"] = flowFrom(t, ws(t, rt, "beta.example.test", "/connect/approve", arg, hb, 200))
	otherBrowser := loginTenant(t, rt, "alpha.example.test")
	ws(t, rt, "alpha.example.test", "/connect/finish", arg, otherBrowser, 403)
	ws(t, rt, "alpha.example.test", "/connect/finish", arg, ha, 200)
	ws(t, rt, "alpha.example.test", "/connect/finish", arg, ha, 400)
	if len(jsonObject(t, ws(t, rt, "alpha.example.test", "", nil, ha, 200))["workspaces"].([]any)) != 2 {
		t.Fatal("link not listed")
	}
}
func TestWorkspaceSwitchRejectsLoginCSRFReplayAndForeignCookie(t *testing.T) {
	rt, _ := openWorkspaces(t)
	defer rt.Close()
	ha := loginTenant(t, rt, "alpha.example.test")
	hb := loginTenant(t, rt, "beta.example.test")
	connect(t, rt, ha, hb)
	f := flowFrom(t, ws(t, rt, "alpha.example.test", "/switch/start", map[string]string{"tenantId": "beta"}, ha, 200))
	arg := map[string]string{"flow": f}
	anon := map[string]string{"Origin": "https://beta.example.test"}
	ws(t, rt, "alpha.example.test", "/switch/authorize", arg, ha, 400)
	bound := ws(t, rt, "beta.example.test", "/switch/begin", arg, anon, 200)
	ws(t, rt, "beta.example.test", "/switch/begin", arg, anon, 400)
	ws(t, rt, "alpha.example.test", "/switch/authorize", arg, loginTenant(t, rt, "alpha.example.test"), 403)
	arg["flow"] = flowFrom(t, ws(t, rt, "alpha.example.test", "/switch/authorize", arg, ha, 200))
	ws(t, rt, "beta.example.test", "/switch/finish", arg, anon, 403)
	anon["Cookie"] = "strata_workspace_flow=wrong"
	ws(t, rt, "beta.example.test", "/switch/finish", arg, anon, 403)
	anon["Cookie"] = bound.Result().Cookies()[0].String()
	result := ws(t, rt, "beta.example.test", "/switch/finish", arg, anon, 200)
	ws(t, rt, "beta.example.test", "/switch/finish", arg, anon, 400)
	for _, c := range result.Result().Cookies() {
		if c.Name == "__Host-strata_session" {
			if !c.HttpOnly || !c.Secure || c.Domain != "" || c.SameSite != http.SameSiteStrictMode {
				t.Fatal("unsafe destination cookie")
			}
		}
	}
	foreign := tenantRequest(rt, "beta.example.test", "GET", "/api/v1/bootstrap", nil, map[string]string{"Cookie": ha["Cookie"]})
	if foreign.Code != 401 {
		t.Fatal("source cookie itself acquired target authority")
	}
}
func TestWorkspaceGrantRevocationAndUnlink(t *testing.T) {
	for _, action := range []string{"logout", "unlink", "account-change"} {
		t.Run(action, func(t *testing.T) {
			rt, _ := openWorkspaces(t)
			defer rt.Close()
			ha := loginTenant(t, rt, "alpha.example.test")
			hb := loginTenant(t, rt, "beta.example.test")
			connect(t, rt, ha, hb)
			linked, _ := switchTenant(t, rt, ha)
			w := tenantRequest(rt, "beta.example.test", "POST", "/api/v1/commands/tokens.create", map[string]any{"name": "persist", "scope": "admin", "days": 1}, linked)
			if w.Code != 403 {
				t.Fatal("linked session minted a persistent token", w.Code)
			}
			switch action {
			case "logout":
				tenantRequest(rt, "alpha.example.test", "POST", "/api/auth/logout", map[string]any{}, ha)
			case "unlink":
				ws(t, rt, "alpha.example.test", "/unlink", map[string]string{"tenantId": "beta"}, ha, 200)
			case "account-change":
				p, v, e := rt.byID("alpha").service.LocalIdentity("admin")
				if e != nil {
					t.Fatal(e)
				}
				args, _ := json.Marshal(map[string]any{"id": p.ID, "version": v, "name": "Changed owner", "email": p.Email, "role": "admin"})
				if _, e := rt.byID("alpha").service.AuthCommand(p, "users.save", args); e != nil {
					t.Fatal(e)
				}
			}
			if w := tenantRequest(rt, "beta.example.test", "GET", "/api/v1/bootstrap", nil, linked); w.Code != 401 {
				t.Fatal("linked session survived revocation", w.Code)
			}
		})
	}
}
func TestWorkspaceRoleIsNotInherited(t *testing.T) {
	rt, _ := openWorkspaces(t)
	defer rt.Close()
	ha := loginTenant(t, rt, "alpha.example.test")
	hb := loginTenant(t, rt, "beta.example.test")
	w := tenantRequest(rt, "beta.example.test", "POST", "/api/v1/commands/users.save", map[string]any{"name": "Viewer", "email": "viewer@example.test", "role": "viewer", "password": testPassword}, hb)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = tenantRequest(rt, "beta.example.test", "POST", "/api/auth/login", map[string]any{"email": "viewer@example.test", "password": testPassword}, nil)
	hb = map[string]string{"Origin": "https://beta.example.test", "Cookie": w.Result().Cookies()[0].String(), "X-CSRF-Token": jsonObject(t, w)["csrf"].(string)}
	connect(t, rt, ha, hb)
	linked, _ := switchTenant(t, rt, ha)
	w = tenantRequest(rt, "beta.example.test", "POST", "/api/v1/commands/bases.create", map[string]string{"kind": "project", "name": "Escalation", "prefix": "ESC"}, linked)
	if w.Code != 403 {
		t.Fatal("source admin role inherited by viewer", w.Code)
	}
}
func TestWorkspaceOriginsBearerAndUnknownTenant(t *testing.T) {
	rt, _ := openWorkspaces(t)
	defer rt.Close()
	ha := loginTenant(t, rt, "alpha.example.test")
	for name, header := range map[string]map[string]string{
		"missing csrf":   {"Cookie": ha["Cookie"], "Origin": ha["Origin"]},
		"missing origin": {"Cookie": ha["Cookie"], "X-CSRF-Token": ha["X-CSRF-Token"]},
		"foreign origin": {"Cookie": ha["Cookie"], "Origin": "https://evil.test", "X-CSRF-Token": ha["X-CSRF-Token"]},
		"bearer":         {"Cookie": ha["Cookie"], "Origin": ha["Origin"], "X-CSRF-Token": ha["X-CSRF-Token"], "Authorization": "Bearer test"},
	} {
		t.Run(name, func(t *testing.T) {
			ws(t, rt, "alpha.example.test", "/connect/start", map[string]string{"origin": "https://beta.example.test"}, header, 403)
		})
	}
	for _, origin := range []string{"https://evil.test", "https://beta.example.test/evil", "https://beta.example.test@evil.test", "http://169.254.169.254", "https://alpha.example.test"} {
		ws(t, rt, "alpha.example.test", "/connect/start", map[string]string{"origin": origin}, ha, 400)
	}
	ws(t, rt, "alpha.example.test", "/switch/start", map[string]string{"tenantId": "beta"}, ha, 403)
}
func TestWorkspaceProvisionPersistenceIdempotencyAndIsolation(t *testing.T) {
	c, _ := configFixture(t)
	c.Provisioning = &Provisioning{Domain: "example.test", CreatorTenants: []string{"alpha"}, MaxTenants: 4}
	rt, e := Open(c, fstest.MapFS{})
	if e != nil {
		t.Fatal(e)
	}
	ha := loginTenant(t, rt, "alpha.example.test")
	hb := loginTenant(t, rt, "beta.example.test")
	args := map[string]string{"id": "gamma", "name": "Gamma delivery", "password": testPassword, "requestId": "request-1234567890123456"}
	ws(t, rt, "beta.example.test", "/provision", args, hb, 403)
	ws(t, rt, "alpha.example.test", "/provision", args, ha, 200)
	w := ws(t, rt, "alpha.example.test", "/provision", args, ha, 200)
	if jsonObject(t, w)["replayed"] != true {
		t.Fatal("create retry not deduplicated")
	}
	args["name"] = "Changed name"
	ws(t, rt, "alpha.example.test", "/provision", args, ha, 409)
	args["name"] = "Gamma delivery"
	args["requestId"] = "different-1234567890123456"
	ws(t, rt, "alpha.example.test", "/provision", args, ha, 409)
	hg := loginTenant(t, rt, "gamma.example.test")
	if w = tenantRequest(rt, "gamma.example.test", "GET", "/api/v1/bootstrap", nil, hg); w.Code != 200 || jsonObject(t, w)["tenantId"] != "gamma" {
		t.Fatal("managed tenant not isolated")
	}
	if w = tenantRequest(rt, "gamma.example.test", "GET", "/api/v1/bootstrap", nil, map[string]string{"Cookie": ha["Cookie"]}); w.Code != 401 {
		t.Fatal("tenant source cookie accepted")
	}
	rt.Close()
	rt, e = Open(c, fstest.MapFS{})
	if e != nil {
		t.Fatal(e)
	}
	defer rt.Close()
	if rt.byID("gamma") == nil {
		t.Fatal("provisioned tenant lost on restart")
	}
	if w = tenantRequest(rt, "gamma.example.test", "GET", "/api/v1/bootstrap", nil, hg); w.Code != 200 {
		t.Fatal("managed tenant session lost")
	}
	if len(jsonObject(t, ws(t, rt, "alpha.example.test", "", nil, ha, 200))["workspaces"].([]any)) != 2 {
		t.Fatal("identity link lost on restart")
	}
	keyA, _ := os.ReadFile(filepath.Join(c.DataRoot, "tenants/alpha/github.key"))
	keyG, _ := os.ReadFile(filepath.Join(c.DataRoot, "tenants/gamma/github.key"))
	if string(keyA) == string(keyG) {
		t.Fatal("encryption key reused")
	}
}
func TestWorkspaceProvisionNeverReplacesExistingDirectory(t *testing.T) {
	c, _ := configFixture(t)
	c.Provisioning = &Provisioning{Domain: "example.test", CreatorTenants: []string{"alpha"}}
	rt, e := Open(c, fstest.MapFS{})
	if e != nil {
		t.Fatal(e)
	}
	defer rt.Close()
	ha := loginTenant(t, rt, "alpha.example.test")
	dir := filepath.Join(c.DataRoot, "tenants/gamma")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(dir, "keep")
	_ = os.WriteFile(file, []byte("Do not replace"), 0600)
	ws(t, rt, "alpha.example.test", "/provision", map[string]string{"id": "gamma", "name": "Gamma", "password": testPassword, "requestId": "abcdefgh1234567890"}, ha, 400)
	b, e := os.ReadFile(file)
	if e != nil || string(b) != "Do not replace" {
		t.Fatal("existing tenant data touched")
	}
	_ = rt.registry.db.With(func(c *sqlite.Conn) error {
		r, e := c.Query(`SELECT id FROM managed_tenants WHERE id='gamma'`)
		if e != nil || len(r) != 0 {
			t.Fatal("failed reservation left active")
		}
		return e
	})
}
func TestHandoffsAreBoundedExpiringAndOneUse(t *testing.T) {
	h := newHandoffs()
	token, e := h.issue(handoff{Kind: "connect"})
	if e != nil {
		t.Fatal(e)
	}
	if e = h.use(token, "switch", "started", func(*handoff) error { return nil }); e == nil {
		t.Fatal("purpose confused")
	}
	h.entries[core.HashToken(token)].Expires = time.Now().Add(-time.Second)
	if e = h.use(token, "connect", "started", func(*handoff) error { return nil }); e == nil {
		t.Fatal("expired handoff accepted")
	}
	for i := 0; i < maxHandoffs; i++ {
		if _, e = h.issue(handoff{Kind: "connect", Source: member{Tenant: fmt.Sprintf("tenant-%d", i/maxTenantHandoffs), User: fmt.Sprintf("user-%d", i/maxSourceHandoffs)}}); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = h.issue(handoff{Kind: "connect"}); core.StatusOf(e) != 429 {
		t.Fatal("unbounded flow storage")
	}
}
func TestCookieHostCollisionRejected(t *testing.T) {
	c, _ := configFixture(t)
	c.Tenants[1].PublicURL = "https://alpha.example.test:444"
	if _, e := c.normalise("", c.DataRoot); e == nil {
		t.Fatal("tenant cookies could collide across ports")
	}
}

func TestLinkApprovalRevokedBeforeSourceReturn(t *testing.T) {
	rt, _ := openWorkspaces(t)
	defer rt.Close()
	ha := loginTenant(t, rt, "alpha.example.test")
	hb := loginTenant(t, rt, "beta.example.test")
	f := flowFrom(t, ws(t, rt, "alpha.example.test", "/connect/start", map[string]string{"origin": "https://beta.example.test"}, ha, 200))
	a := map[string]string{"flow": f}
	a["flow"] = flowFrom(t, ws(t, rt, "beta.example.test", "/connect/approve", a, hb, 200))
	tenantRequest(rt, "beta.example.test", "POST", "/api/auth/logout", map[string]any{}, hb)
	ws(t, rt, "alpha.example.test", "/connect/finish", a, ha, 403)
}
func TestRestoreRevokesSharedIdentityProofs(t *testing.T) {
	rt, c := openWorkspaces(t)
	defer rt.Close()
	ha := loginTenant(t, rt, "alpha.example.test")
	hb := loginTenant(t, rt, "beta.example.test")
	connect(t, rt, ha, hb)
	linked, _ := switchTenant(t, rt, ha)
	if e := RevokeTenantLinks(c, "alpha"); e != nil {
		t.Fatal(e)
	}
	if w := tenantRequest(rt, "beta.example.test", "GET", "/api/v1/bootstrap", nil, linked); w.Code != 401 {
		t.Fatal("restore revocation ignored", w.Code)
	}
	if w := tenantRequest(rt, "beta.example.test", "GET", "/api/v1/bootstrap", nil, hb); w.Code != 200 {
		t.Fatal("other workspace local session removed")
	}
}
func TestRegistryDoesNotMergeDifferentAccountsInOneTenant(t *testing.T) {
	rt, _ := openWorkspaces(t)
	defer rt.Close()
	a := member{Tenant: "alpha", User: "one", Version: 1}
	b := member{Tenant: "beta", User: "two", Version: 1}
	c := member{Tenant: "alpha", User: "another", Version: 1}
	if _, e := rt.registry.link(a, b); e != nil {
		t.Fatal(e)
	}
	if _, e := rt.registry.link(c, b); e == nil {
		t.Fatal("two different alpha accounts merged into one identity")
	}
	if !rt.registry.linked(a, b, "") {
		t.Fatal("rejected merge destroyed the existing identity")
	}
}
func TestWorkspaceMFARequirementCannotBeDowngraded(t *testing.T) {
	rt, _ := openWorkspaces(t)
	defer rt.Close()
	ha := loginTenant(t, rt, "alpha.example.test")
	hb := loginTenant(t, rt, "beta.example.test")
	// Enroll via the actual public security command, and use its one-time
	// recovery code for a new local target session after enrollment revocation.
	begin := tenantRequest(rt, "beta.example.test", "POST", "/api/v1/commands/security.mfa.begin", map[string]string{"password": testPassword}, hb)
	if begin.Code != 200 {
		t.Fatal(begin.Code, begin.Body.String())
	}
	secret := jsonObject(t, begin)["secret"].(string)
	confirm := tenantRequest(rt, "beta.example.test", "POST", "/api/v1/commands/security.mfa.confirm", map[string]string{"code": fixtureOTP(t, secret)}, hb)
	if confirm.Code != 200 {
		t.Fatal(confirm.Code, confirm.Body.String())
	}
	code := jsonObject(t, confirm)["recoveryCodes"].([]any)[0].(string)
	w := tenantRequest(rt, "beta.example.test", "POST", "/api/auth/login", map[string]string{"email": "admin@example.test", "password": testPassword, "code": code}, nil)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	hb = map[string]string{"Origin": "https://beta.example.test", "Cookie": w.Result().Cookies()[0].String(), "X-CSRF-Token": jsonObject(t, w)["csrf"].(string)}
	connect(t, rt, ha, hb)
	ws(t, rt, "alpha.example.test", "/switch/start", map[string]string{"tenantId": "beta"}, ha, 400)
}
func fixtureOTP(t *testing.T, secret string) string {
	t.Helper()
	key, e := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if e != nil {
		t.Fatal(e)
	}
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(time.Now().Unix()/30))
	m := hmac.New(sha1.New, key)
	m.Write(counter[:])
	sum := m.Sum(nil)
	off := int(sum[len(sum)-1] & 15)
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[off:off+4])&0x7fffffff)%1000000)
}

func TestWorkspaceSecureCookieCannotBeShadowedByLegacyName(t *testing.T) {
	rt, _ := openWorkspaces(t)
	defer rt.Close()
	h := loginTenant(t, rt, "alpha.example.test")
	if !strings.Contains(h["Cookie"], "__Host-strata_session=") {
		t.Fatal("secure cookie missing host prefix")
	}
	shadow := map[string]string{"Origin": h["Origin"], "Cookie": strings.ReplaceAll(h["Cookie"], "__Host-strata_session", "strata_session")}
	if got := tenantRequest(rt, "alpha.example.test", "GET", "/api/auth/me", nil, shadow).Code; got != 401 {
		t.Fatalf("legacy secure cookie accepted: %d", got)
	}
	ws(t, rt, "alpha.example.test", "", nil, shadow, 401)
}
