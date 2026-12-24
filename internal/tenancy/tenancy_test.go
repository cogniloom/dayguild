package tenancy

import (
	"bytes"
	"encoding/json"
	"github.com/cogniloom/dayguild/internal/snapshot"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

const testPassword = "Not-a-production-password-2026!"

func configFixture(t *testing.T) (Config, string) {
	t.Helper()
	dir := t.TempDir()
	if e := os.WriteFile(filepath.Join(dir, "bootstrap.password"), []byte(testPassword), 0600); e != nil {
		t.Fatal(e)
	}
	c := Config{Version: 1, Tenants: []Tenant{{ID: "alpha", Name: "Alpha workspace", PublicURL: "https://alpha.example.test", AdminEmail: "admin@example.test", AdminName: "Alpha administrator", AdminPasswordFile: "bootstrap.password"}, {ID: "beta", Name: "Beta workspace", PublicURL: "https://beta.example.test", AdminEmail: "admin@example.test", AdminName: "Beta administrator", AdminPasswordFile: "bootstrap.password"}}}
	path := filepath.Join(dir, "tenants.json")
	b, _ := json.Marshal(c)
	if e := os.WriteFile(path, b, 0600); e != nil {
		t.Fatal(e)
	}
	c, e := Load(path, filepath.Join(dir, "data"))
	if e != nil {
		t.Fatal(e)
	}
	return c, path
}
func tenantRequest(rt *Runtime, host, method, path string, payload any, headers map[string]string) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(payload)
	req := httptest.NewRequest(method, "https://"+host+path, bytes.NewReader(raw))
	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	rt.ServeHTTP(w, req)
	return w
}
func jsonObject(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	out := map[string]any{}
	if e := json.Unmarshal(w.Body.Bytes(), &out); e != nil {
		t.Fatal(e, w.Code, w.Body.String())
	}
	return out
}
func loginTenant(t *testing.T, rt *Runtime, host string) map[string]string {
	t.Helper()
	w := tenantRequest(rt, host, "POST", "/api/auth/login", map[string]any{"email": "admin@example.test", "password": testPassword}, nil)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	obj := jsonObject(t, w)
	c := w.Result().Cookies()[0]
	return map[string]string{"Cookie": c.Name + "=" + c.Value, "X-CSRF-Token": obj["csrf"].(string), "Origin": "https://" + host}
}
func TestTenantDataCookieTokenAndHostIsolation(t *testing.T) {
	c, _ := configFixture(t)
	rt, e := Open(c, fstest.MapFS{"index.html": {Data: []byte("<h1>Strata</h1>")}})
	if e != nil {
		t.Fatal(e)
	}
	defer rt.Close()
	alpha, beta := "alpha.example.test", "beta.example.test"
	ha, hb := loginTenant(t, rt, alpha), loginTenant(t, rt, beta)
	w := tenantRequest(rt, alpha, "POST", "/api/v1/commands/bases.create", map[string]string{"kind": "project", "name": "Private alpha project", "prefix": "ALP"}, ha)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	base := jsonObject(t, w)
	w = tenantRequest(rt, beta, "GET", "/api/v1/bootstrap", nil, hb)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	obj := jsonObject(t, w)
	if obj["tenantId"] != "beta" || len(obj["bases"].([]any)) != 0 || strings.Contains(w.Body.String(), base["id"].(string)) {
		t.Fatal("cross tenant data", w.Body.String())
	}
	cookieOnly := map[string]string{"Cookie": ha["Cookie"]}
	if w = tenantRequest(rt, beta, "GET", "/api/v1/bootstrap", nil, cookieOnly); w.Code != 401 {
		t.Fatal("cross tenant cookie authenticated", w.Code)
	}
	w = tenantRequest(rt, alpha, "POST", "/api/v1/commands/tokens.create", map[string]any{"name": "alpha token", "scope": "admin", "days": 1}, ha)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	tok := jsonObject(t, w)["secret"].(string)
	for _, endpoint := range []string{"/api/v1/bootstrap", "/mcp"} {
		w = tenantRequest(rt, beta, "GET", endpoint, nil, map[string]string{"Authorization": "Bearer " + tok})
		if w.Code != 401 {
			t.Fatal("cross tenant token authenticated", endpoint, w.Code)
		}
	}
	forged := map[string]string{"Cookie": ha["Cookie"], "X-Tenant-ID": "beta", "X-Forwarded-Host": beta}
	if w = tenantRequest(rt, alpha, "GET", "/api/v1/bootstrap", nil, forged); w.Code != 200 || jsonObject(t, w)["tenantId"] != "alpha" {
		t.Fatal("request header selected tenant", w.Code, w.Body.String())
	}
	if w = tenantRequest(rt, "unknown.example.test", "GET", "/api/v1/bootstrap", nil, forged); w.Code != 421 {
		t.Fatal("unknown host accepted", w.Code)
	}
	// Foreign Origin is rejected independently of the tenant selection.
	forged["Origin"] = "https://" + beta
	if w = tenantRequest(rt, alpha, "GET", "/api/v1/bootstrap", nil, forged); w.Code != 403 {
		t.Fatal("foreign origin accepted", w.Code)
	}
	a, _ := os.ReadFile(filepath.Join(c.Tenants[0].DataDir, "github.key"))
	b, _ := os.ReadFile(filepath.Join(c.Tenants[1].DataDir, "github.key"))
	if len(a) != 32 || len(b) != 32 || bytes.Equal(a, b) {
		t.Fatal("tenant credential keys not independent")
	}
}
func TestTenantRestartAndTargetedSnapshot(t *testing.T) {
	c, _ := configFixture(t)
	rt, e := Open(c, fstest.MapFS{})
	if e != nil {
		t.Fatal(e)
	}
	ha := loginTenant(t, rt, "alpha.example.test")
	hb := loginTenant(t, rt, "beta.example.test")
	rt.Close()
	rt, e = Open(c, fstest.MapFS{})
	if e != nil {
		t.Fatal(e)
	}
	for host, headers := range map[string]map[string]string{"alpha.example.test": ha, "beta.example.test": hb} {
		w := tenantRequest(rt, host, "GET", "/api/v1/bootstrap", nil, headers)
		if w.Code != 200 {
			t.Fatal("session lost across restart", w.Code)
		}
	}
	rt.Close()
	var buf bytes.Buffer
	if e = snapshot.Create(c.Tenants[0].DataDir, "alpha", "", &buf); e != nil {
		t.Fatal(e)
	}
	if e = snapshot.Restore(c.Tenants[1].DataDir, "beta", "", bytes.NewReader(buf.Bytes())); e == nil {
		t.Fatal("cross tenant restore accepted")
	}
	if e = snapshot.Restore(c.Tenants[0].DataDir, "alpha", "", bytes.NewReader(buf.Bytes())); e != nil {
		t.Fatal(e)
	}
	rt, e = Open(c, fstest.MapFS{})
	if e != nil {
		t.Fatal(e)
	}
	defer rt.Close()
	if w := tenantRequest(rt, "alpha.example.test", "GET", "/api/v1/bootstrap", nil, ha); w.Code != 401 {
		t.Fatal("restore resurrected session", w.Code)
	}
	if w := tenantRequest(rt, "beta.example.test", "GET", "/api/v1/bootstrap", nil, hb); w.Code != 200 {
		t.Fatal("restore affected other tenant", w.Code)
	}
}
func TestTenantManifestValidation(t *testing.T) {
	_, path := configFixture(t)
	original, _ := os.ReadFile(path)
	for name, edit := range map[string]func(*Config){
		"duplicate ID":      func(c *Config) { c.Tenants[1].ID = c.Tenants[0].ID },
		"duplicate origin":  func(c *Config) { c.Tenants[1].PublicURL = "https://ALPHA.example.test" },
		"path traversal":    func(c *Config) { c.Tenants[0].ID = "../beta" },
		"insecure external": func(c *Config) { c.Tenants[0].PublicURL = "http://alpha.example.test" },
		"userinfo":          func(c *Config) { c.Tenants[0].PublicURL = "https://user:secret@alpha.example.test" },
		"origin path":       func(c *Config) { c.Tenants[0].PublicURL = "https://alpha.example.test/private" },
		"wrong legacy ID":   func(c *Config) { c.Tenants[0].LegacyData = true },
		"empty list":        func(c *Config) { c.Tenants = nil },
	} {
		t.Run(name, func(t *testing.T) {
			var c Config
			_ = json.Unmarshal(original, &c)
			edit(&c)
			b, _ := json.Marshal(c)
			_ = os.WriteFile(path, b, 0600)
			if _, e := Load(path, t.TempDir()); e == nil {
				t.Fatal("invalid manifest accepted")
			}
		})
	}
	for _, raw := range [][]byte{append(original, []byte(" {}")...), []byte(`{"version":1,"tenants":[],"untrusted":true}`)} {
		_ = os.WriteFile(path, raw, 0600)
		if _, e := Load(path, t.TempDir()); e == nil {
			t.Fatal("malformed manifest accepted")
		}
	}
}
func TestTenantSecretsAndInterruptedRestore(t *testing.T) {
	c, path := configFixture(t)
	secret := filepath.Join(filepath.Dir(path), "runner.token")
	_ = os.WriteFile(secret, []byte(strings.Repeat("x", 64)), 0600)
	c.Tenants[0].RunnerTokenFile = secret
	c.Tenants[1].RunnerTokenFile = secret
	if rt, e := Open(c, fstest.MapFS{}); e == nil {
		rt.Close()
		t.Fatal("shared runner token accepted")
	}
	c.Tenants[1].RunnerTokenFile = ""
	_ = os.MkdirAll(c.Tenants[1].DataDir, 0700)
	_ = os.WriteFile(filepath.Join(c.Tenants[1].DataDir, snapshot.Guard), []byte("interrupted"), 0600)
	if rt, e := Open(c, fstest.MapFS{}); e == nil {
		rt.Close()
		t.Fatal("interrupted restore accepted")
	}
	huge := filepath.Join(filepath.Dir(path), "huge")
	_ = os.WriteFile(huge, bytes.Repeat([]byte("x"), 8193), 0600)
	if _, e := Secret(huge); e == nil {
		t.Fatal("unbounded secret accepted")
	}
}
func TestTenantHealthDoesNotSelectAWorkspace(t *testing.T) {
	c, _ := configFixture(t)
	rt, e := Open(c, fstest.MapFS{})
	if e != nil {
		t.Fatal(e)
	}
	defer rt.Close()
	r := httptest.NewRequest("GET", "http://127.0.0.1:7080/healthz", nil)
	r.RemoteAddr = "127.0.0.1:3210"
	w := httptest.NewRecorder()
	rt.ServeHTTP(w, r)
	if w.Code != 200 || w.Body.String() != `{"status":"ok"}` {
		t.Fatal(w.Code, w.Body.String())
	}
	r.RemoteAddr = "192.0.2.100:4321"
	w = httptest.NewRecorder()
	rt.ServeHTTP(w, r)
	if w.Code != http.StatusMisdirectedRequest {
		t.Fatal("remote loopback alias allowed", w.Code)
	}
	if _, e = io.ReadAll(w.Body); e != nil {
		t.Fatal(e)
	}
}
