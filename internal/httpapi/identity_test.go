package httpapi

import (
	"encoding/json"
	"github.com/cogniloom/dayguild/internal/core"
	"net/http"
	"strings"
	"testing"
)

func TestIAMHTTPAndMCPUseSamePolicy(t *testing.T) {
	s, token := fixture(t)
	auth := map[string]string{"Authorization": "Bearer " + token}
	w := request(s, "POST", "/api/v1/commands/bases.create", map[string]any{"name": "Sensitive base", "kind": "project", "prefix": "SEN"}, auth)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	base := object(t, w)
	w = request(s, "POST", "/api/v1/commands/records.save", map[string]any{"baseId": base["id"], "title": "Hidden work", "kind": "task", "status": "backlog", "priority": "normal"}, auth)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	record := object(t, w)
	w = request(s, "POST", "/api/v1/commands/iam.get", map[string]any{}, auth)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	policy := object(t, w)["policy"].(map[string]any)
	policy["rules"] = []map[string]any{{"id": "data-denial", "name": "Explicit admin data denial", "effect": "deny", "actions": []string{"records.read", "records.write"}, "baseId": base["id"]}}
	w = request(s, "POST", "/api/v1/commands/iam.save", policy, auth)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = request(s, "POST", "/api/v1/commands/records.get", map[string]any{"id": record["id"]}, auth)
	if w.Code != 404 {
		t.Fatal("REST leaked", w.Code, w.Body.String())
	}
	h := map[string]string{"Authorization": "Bearer " + token, "MCP-Protocol-Version": "2025-11-25", "Accept": "application/json, text/event-stream"}
	w = request(s, "POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "records_get", "arguments": map[string]any{"id": record["id"]}}}, h)
	if w.Code != 200 || object(t, w)["result"].(map[string]any)["isError"] != true || strings.Contains(w.Body.String(), "Hidden work") {
		t.Fatal("MCP leaked", w.Code, w.Body.String())
	}
	w = request(s, "POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": map[string]any{"name": "iam_check", "arguments": map[string]any{"userId": "admin", "action": "records.read", "baseId": base["id"], "recordId": record["id"]}}}, h)
	if w.Code != 200 || object(t, w)["result"].(map[string]any)["isError"] != false || !strings.Contains(w.Body.String(), "Explicit deny") {
		t.Fatal(w.Code, w.Body.String())
	}
	// IAM mutation remains inaccessible to a read-only administrator token.
	p, e := s.Service.Bearer(token)
	if e != nil {
		t.Fatal(e)
	}
	v, e := s.Service.AuthCommand(p, "tokens.create", json.RawMessage(`{"name":"read","scope":"read","days":1}`))
	if e != nil {
		t.Fatal(e)
	}
	h["Authorization"] = "Bearer " + v.(map[string]any)["secret"].(string)
	w = request(s, "POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 3, "method": "tools/list", "params": map[string]any{}}, h)
	if strings.Contains(w.Body.String(), "iam_save") || strings.Contains(w.Body.String(), "security_mfa") {
		t.Fatal("privileged discovery leaked", w.Body.String())
	}
}
func TestAccountSecurityHTTPRevalidationAndRateLimit(t *testing.T) {
	s, token := fixture(t)
	s.Service.SecurityKey = make([]byte, 32)
	w := request(s, "POST", "/api/auth/login", map[string]string{"email": "admin@example.test", "password": "Test-password-not-a-secret-2026!"}, nil)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]
	h := map[string]string{"Cookie": cookie.String(), "X-CSRF-Token": object(t, w)["csrf"].(string)}
	if w = request(s, "POST", "/api/v1/commands/security.mfa.begin", map[string]string{"password": "wrong"}, h); w.Code != 400 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = request(s, "GET", "/api/auth/me", nil, h); w.Code != 200 {
		t.Fatal("incorrect verification incorrectly logged out session", w.Code)
	}
	if w = request(s, "POST", "/api/v1/commands/security.mfa.begin", map[string]string{"password": "Test-password-not-a-secret-2026!"}, map[string]string{"Authorization": "Bearer " + token}); w.Code != 403 {
		t.Fatal("bearer could enroll MFA", w.Code)
	}
	for i := 0; i < 8; i++ {
		w = request(s, "POST", "/api/v1/commands/security.password", map[string]string{"password": "wrong", "newPassword": "A long new password 12345"}, h)
	}
	if w.Code != 429 {
		t.Fatal("password guesses not limited", w.Code, w.Body.String())
	}
	if s.securityAttempt("admin") {
		t.Fatal("security limiter did not block")
	}
}
func TestRevokedPersistentCookieFailsOnEveryRoute(t *testing.T) {
	s, _ := fixture(t)
	w := request(s, "POST", "/api/auth/login", map[string]string{"email": "admin@example.test", "password": "Test-password-not-a-secret-2026!"}, nil)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	c := w.Result().Cookies()[0]
	p, _, e := s.Service.BrowserIdentity(c.Value)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Service.RevokeBrowserSession(p, p.SessionID); e != nil {
		t.Fatal(e)
	}
	for _, path := range []string{"/api/auth/me", "/api/v1/bootstrap", "/api/v1/events"} {
		w = request(s, http.MethodGet, path, nil, map[string]string{"Cookie": c.Name + "=" + c.Value})
		if w.Code != 401 {
			t.Fatal(path, w.Code, w.Body.String())
		}
	}
}
func TestIAMBootstrapDoesNotExposeCredentials(t *testing.T) {
	s, _ := fixture(t)
	// Core schema migration is exercised by snapshot/tenant restart tests, and this
	// API must not reveal MFA hashes/secrets through its entity schemas or bootstrap.
	w := request(s, "POST", "/api/auth/login", map[string]string{"email": "admin@example.test", "password": "Test-password-not-a-secret-2026!"}, nil)
	c := w.Result().Cookies()[0]
	w = request(s, "GET", "/api/v1/bootstrap", nil, map[string]string{"Cookie": c.Name + "=" + c.Value})
	if w.Code != http.StatusOK || object(t, w)["version"] != core.Version {
		t.Fatal("bootstrap must use the centralized application version")
	}
	if strings.Contains(w.Body.String(), "passwordHash") || strings.Contains(w.Body.String(), "browser-session") {
		t.Fatal(w.Body.String())
	}
}
