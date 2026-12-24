package httpapi

import (
	"bytes"
	"encoding/json"
	"github.com/cogniloom/dayguild/internal/core"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func fixture(t *testing.T) (*Server, string) {
	t.Helper()
	st, e := core.NewStore(filepath.Join(t.TempDir(), "http.db"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { st.Close() })
	svc := &core.Service{Store: st}
	if e = svc.EnsureAdmin("admin@example.test", "Admin", "Test-password-not-a-secret-2026!"); e != nil {
		t.Fatal(e)
	}
	server, e := New(svc, Config{PublicURL: "https://strata.example.test", RunnerToken: "test-runner-token-not-a-production-secret-12345", Assets: fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<h1>Strata</h1>")}}})
	if e != nil {
		t.Fatal(e)
	}
	v, e := svc.AuthCommand(core.Principal{ID: "admin", Role: "admin"}, "tokens.create", json.RawMessage(`{"name":"test","scope":"admin","days":1}`))
	if e != nil {
		t.Fatal(e)
	}
	return server, v.(map[string]any)["secret"].(string)
}
func request(server *Server, method, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	server.Handler().ServeHTTP(w, req)
	return w
}
func object(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var v map[string]any
	if e := json.Unmarshal(w.Body.Bytes(), &v); e != nil {
		t.Fatal(w.Code, w.Body.String(), e)
	}
	return v
}
func TestHTTPAuthenticationCSRFOriginAndHeaders(t *testing.T) {
	s, _ := fixture(t)
	if w := request(s, "GET", "/api/v1/bootstrap", nil, nil); w.Code != 401 {
		t.Fatal(w.Code)
	}
	w := request(s, "POST", "/api/auth/login", map[string]string{"email": "admin@example.test", "password": "Test-password-not-a-secret-2026!"}, nil)
	if w.Code != 200 {
		t.Fatal(w.Body)
	}
	c := w.Result().Cookies()[0]
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode {
		t.Fatal(c)
	}
	csrf := object(t, w)["csrf"].(string)
	headers := map[string]string{"Cookie": c.Name + "=" + c.Value}
	w = request(s, "POST", "/api/v1/commands/bases.create", map[string]string{"name": "CSRF blocked", "kind": "project", "prefix": "NEW"}, headers)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	headers["X-CSRF-Token"] = csrf
	headers["Origin"] = "https://attacker.example"
	if request(s, "POST", "/api/v1/commands/bases.create", map[string]string{}, headers).Code != 403 {
		t.Fatal("bad origin allowed")
	}
	headers["Origin"] = "https://strata.example.test"
	w = request(s, "POST", "/api/v1/commands/bases.create", map[string]string{"name": "Authorized project", "kind": "project", "prefix": "NEW"}, headers)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	w = request(s, "GET", "/", nil, nil)
	if w.Header().Get("Content-Security-Policy") == "" || w.Header().Get("Strict-Transport-Security") == "" || w.Code != 200 {
		t.Fatal(w.Code, w.Header())
	}
	etag := w.Header().Get("ETag")
	if request(s, "GET", "/", nil, map[string]string{"If-None-Match": etag}).Code != 304 {
		t.Fatal("etag")
	}
}
func TestMCPBothProtocolEras(t *testing.T) {
	s, token := fixture(t)
	h := map[string]string{"Authorization": "Bearer " + token, "Accept": "application/json, text/event-stream", "MCP-Protocol-Version": "2025-11-25"}
	rpc := func(method string, params any) *httptest.ResponseRecorder {
		return request(s, "POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}, h)
	}
	w := rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "clientInfo": map[string]string{"name": "test", "version": "1"}, "capabilities": map[string]any{}})
	if w.Code != 200 || object(t, w)["result"].(map[string]any)["protocolVersion"] != "2025-11-25" {
		t.Fatal(w.Body)
	}
	for _, method := range []string{"tools/list", "resources/list", "prompts/list", "ping"} {
		t.Run(method, func(t *testing.T) {
			w := rpc(method, map[string]any{})
			if w.Code != 200 || object(t, w)["error"] != nil {
				t.Fatal(w.Code, w.Body)
			}
		})
	}
	w = rpc("tools/call", map[string]any{"name": "workspace_get", "arguments": map[string]any{}})
	if object(t, w)["result"].(map[string]any)["isError"] != false {
		t.Fatal(w.Body)
	}
	w = rpc("tools/call", map[string]any{"name": "records_get", "arguments": map[string]any{"id": "missing"}})
	if object(t, w)["result"].(map[string]any)["isError"] != true {
		t.Fatal(w.Body)
	}
	if request(s, "GET", "/mcp", nil, h).Code != 405 {
		t.Fatal("GET must be 405")
	}
	w = request(s, "POST", "/mcp", map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}, h)
	if w.Code != 202 || w.Body.Len() != 0 {
		t.Fatal(w.Code, w.Body)
	}
	h["MCP-Protocol-Version"] = "2026-07-28"
	meta := map[string]any{"io.modelcontextprotocol/protocolVersion": "2026-07-28", "io.modelcontextprotocol/clientCapabilities": map[string]any{}}
	h["Mcp-Method"] = "server/discover"
	w = rpc("server/discover", map[string]any{"_meta": meta})
	if w.Code != 200 || object(t, w)["result"].(map[string]any)["resultType"] != "complete" {
		t.Fatal(w.Code, w.Body)
	}
	h["Mcp-Method"] = "tools/call"
	h["Mcp-Name"] = "workspace_get"
	w = rpc("tools/call", map[string]any{"name": "workspace_get", "arguments": map[string]any{}, "_meta": meta})
	if w.Code != 200 || object(t, w)["result"] == nil {
		t.Fatal(w.Code, w.Body)
	}
	h["Mcp-Name"] = "wrong"
	w = rpc("tools/call", map[string]any{"name": "workspace_get", "_meta": meta})
	if w.Code != 400 || object(t, w)["error"].(map[string]any)["code"] != float64(-32020) {
		t.Fatal(w.Code, w.Body)
	}
	h["Mcp-Method"] = "tools/list"
	w = rpc("tools/list", map[string]any{})
	if w.Code != 400 {
		t.Fatal("missing metadata accepted")
	}
	h["MCP-Protocol-Version"] = "2099-01-01"
	w = rpc("tools/list", map[string]any{})
	if object(t, w)["error"].(map[string]any)["code"] != float64(-32022) {
		t.Fatal(w.Body)
	}
}
func TestMCPPermissionsAndToolSchemas(t *testing.T) {
	s, _ := fixture(t)
	v, e := s.Service.AuthCommand(core.Principal{ID: "admin", Role: "admin"}, "tokens.create", json.RawMessage(`{"name":"readonly","scope":"read","days":1}`))
	if e != nil {
		t.Fatal(e)
	}
	token := v.(map[string]any)["secret"].(string)
	h := map[string]string{"Authorization": "Bearer " + token, "Accept": "application/json, text/event-stream", "MCP-Protocol-Version": "2025-11-25"}
	w := request(s, "POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "bases_create", "arguments": map[string]string{"name": "Denied", "kind": "project", "prefix": "NO"}}}, h)
	result := object(t, w)["result"].(map[string]any)
	if result["isError"] != true {
		t.Fatal(w.Body)
	}
	seen := map[string]bool{}
	for _, tool := range Tools(core.Principal{Role: "admin"}) {
		name := tool["name"].(string)
		if seen[name] {
			t.Fatal("duplicate tool")
		}
		seen[name] = true
		if tool["inputSchema"].(map[string]any)["type"] != "object" {
			t.Fatal(tool)
		}
	}
	t.Logf("%d administrator tools; %d read-only tools", len(seen), len(Tools(core.Principal{Role: "viewer"})))
	if request(s, "POST", "/mcp", nil, nil).Code != 401 {
		t.Fatal("unauthorized MCP")
	}
}
