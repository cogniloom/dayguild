package githubapp_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/githubapp"
	"github.com/cogniloom/dayguild/internal/httpapi"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestGitHubHTTPMCPAndSessionGuards(t *testing.T) {
	dir := t.TempDir()
	st, e := core.NewStore(filepath.Join(dir, "core.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer st.Close()
	base := &core.Service{Store: st}
	if e = base.EnsureAdmin("admin@example.test", "Admin", githubapp.TestPassword); e != nil {
		t.Fatal(e)
	}
	gh, _ := githubapp.NewTestService(t, base, dir)
	server, e := httpapi.New(base, httpapi.Config{PublicURL: "https://strata.example.test", RunnerToken: "test-runner-not-a-real-production-token-1234", GitHub: gh, Assets: fstest.MapFS{"index.html": {Data: []byte("<h1>Strata</h1>")}}})
	if e != nil {
		t.Fatal(e)
	}
	token := func(scope string) string {
		v, e := base.AuthCommand(core.Principal{ID: "admin", Role: "admin"}, "tokens.create", []byte(`{"name":"HTTP test","scope":"`+scope+`","days":1}`))
		if e != nil {
			t.Fatal(e)
		}
		return v.(map[string]any)["secret"].(string)
	}
	admin, read := token("admin"), token("read")
	request := func(method, path string, data any, h map[string]string) *httptest.ResponseRecorder {
		b, _ := json.Marshal(data)
		r := httptest.NewRequest(method, path, bytes.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
		for k, v := range h {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, r)
		return w
	}
	headers := func(token string) map[string]string { return map[string]string{"Authorization": "Bearer " + token} }
	path := "/api/v1/commands/github.status"
	if w := request("POST", path, map[string]any{}, nil); w.Code != 401 {
		t.Fatal(w.Code)
	}
	for _, tok := range []string{admin, read} {
		w := request("POST", path, map[string]any{}, headers(tok))
		if w.Code != 200 || !strings.Contains(w.Body.String(), "acme/platform") {
			t.Fatal(w.Code, w.Body.String())
		}
		for _, secret := range []string{"test-client-secret", "BEGIN RSA", "webhookSecret", "privateKey"} {
			if strings.Contains(w.Body.String(), secret) {
				t.Fatal("secret exposure")
			}
		}
	}
	if w := request("POST", "/api/v1/commands/github.action", map[string]any{"repoId": 101, "action": "issue.create", "data": map[string]string{"title": "blocked"}, "requestId": "abcdefghijklmnop"}, headers(read)); w.Code != 403 {
		t.Fatal(w.Code, w.Body.String())
	}
	h := headers(read)
	h["Accept"] = "application/json, text/event-stream"
	h["MCP-Protocol-Version"] = "2025-11-25"
	call := func(name string, args any) *httptest.ResponseRecorder {
		return request("POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}}, h)
	}
	w := call("github_objects", map[string]any{"repoId": 101, "kind": "issues"})
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Resource allocation") {
		t.Fatal(w.Code, w.Body.String())
	}
	w = call("github_action", map[string]any{"repoId": 101, "action": "issue.create", "data": map[string]string{"title": "blocked"}, "requestId": "abcdefghijklmnop"})
	if w.Code != 200 || !strings.Contains(w.Body.String(), "isError\":true") {
		t.Fatal(w.Code, w.Body.String())
	}
	w = request("POST", "/api/auth/login", map[string]string{"email": "admin@example.test", "password": githubapp.TestPassword}, nil)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var login map[string]any
	json.Unmarshal(w.Body.Bytes(), &login)
	cookie := w.Result().Cookies()[0]
	cookieHeaders := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}
	w = request("POST", "/api/github/connect/start", map[string]any{}, cookieHeaders)
	if w.Code != 403 {
		t.Fatal("missing CSRF", w.Code)
	}
	cookieHeaders["X-CSRF-Token"] = login["csrf"].(string)
	w = request("POST", "/api/github/connect/start", map[string]any{}, cookieHeaders)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	flow := w.Result().Cookies()[0]
	if !flow.HttpOnly || !flow.Secure || flow.SameSite != http.SameSiteLaxMode {
		t.Fatal(flow)
	}
	w = request("GET", "/api/github/oauth/callback?code=spoof&state=spoof", nil, nil)
	if w.Code != 400 {
		t.Fatal(w.Code)
	}
	w = request("GET", "/api/github/installed?installation_id=99999999", nil, nil)
	if w.Code != 303 || w.Header().Get("Location") != "/#github" {
		t.Fatal(w.Code, w.Header())
	}
	w = request("GET", "/api/github/artifacts/101/9001", nil, headers(admin))
	if w.Code != 303 || w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Header().Get("Location"), "blob.core.windows.net") {
		t.Fatal(w.Code, w.Body.String(), w.Header())
	}
	payload := map[string]any{"installation": map[string]int{"id": 77}, "zen": "test ping"}
	b, _ := json.Marshal(payload)
	mac := hmac.New(sha256.New, []byte("test-webhook-secret"))
	mac.Write(b)
	wh := map[string]string{"X-GitHub-Delivery": "http-delivery-test-1234", "X-GitHub-Event": "ping", "X-Hub-Signature-256": "sha256=" + hex.EncodeToString(mac.Sum(nil))}
	w = request("POST", "/api/github/webhook", payload, wh)
	if w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = request("POST", "/api/github/webhook", payload, wh)
	if w.Code != 202 || !strings.Contains(w.Body.String(), "duplicate\":true") {
		t.Fatal(w.Code, w.Body.String())
	}
	wh["X-Hub-Signature-256"] = "sha256=bad"
	w = request("POST", "/api/github/webhook", payload, wh)
	if w.Code != 403 && w.Code != 401 {
		t.Fatal(w.Code, w.Body.String())
	}
	_ = http.StatusOK
}
