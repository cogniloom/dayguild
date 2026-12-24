package httpapi

import (
	"context"
	"encoding/json"
	"github.com/cogniloom/dayguild/internal/core"
	"net/http"
	"strings"
	"testing"
	"time"
)

type lifecycleMailer struct{ messages []string }

func (m *lifecycleMailer) Send(_ context.Context, to, subject, body string) error {
	m.messages = append(m.messages, to+"\n"+subject+"\n"+body)
	return nil
}

func TestIdentityPublicEndpointsAndEnumerationReceipt(t *testing.T) {
	s, _ := fixture(t)
	s.Service.SecurityKey = make([]byte, 32)
	box := &lifecycleMailer{}
	s.Service.IdentityMailer = box
	path := "/api/auth/recovery/request"
	unknown := request(s, "POST", path, map[string]string{"email": "unknown@example.test"}, nil)
	known := request(s, "POST", path, map[string]string{"email": "admin@example.test"}, nil)
	if known.Code != 202 || unknown.Code != 202 || known.Body.String() != unknown.Body.String() {
		t.Fatal("non-uniform account receipt", known.Code, unknown.Code)
	}
	if known.Header().Get("Cache-Control") != "no-store" || len(known.Result().Cookies()) != 0 {
		t.Fatal("cached or auto-login recovery")
	}
	if e := s.Service.DeliverIdentityMail(context.Background()); e != nil {
		t.Fatal(e)
	}
	if len(box.messages) != 1 {
		t.Fatal("unknown account sent mail or known account missing")
	}
	for _, path := range []string{"/api/auth/identity/check", "/api/auth/identity/complete", "/api/auth/recovery/request"} {
		w := request(s, "GET", path, nil, nil)
		if w.Code != 405 {
			t.Fatal(path, w.Code)
		}
		w = request(s, "POST", path, map[string]string{"purpose": "invite", "token": "invalid"}, map[string]string{"Origin": "https://hostile.test"})
		if w.Code != 403 {
			t.Fatal("cross-origin", path, w.Code)
		}
	}
	w := request(s, "POST", "/api/auth/identity/check", map[string]string{"purpose": "invite", "token": "invalid", "unknown": "value"}, nil)
	if w.Code != 400 {
		t.Fatal("unknown input field", w.Code)
	}
	for i := 0; i < 9; i++ {
		w = request(s, "POST", "/api/auth/identity/check", map[string]string{"purpose": "invite", "token": "invalid"}, map[string]string{"X-Forwarded-For": "198.51.100." + strings.Repeat("1", i+1)})
	}
	if w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatal("spoofed forwarding bypassed limit", w.Code)
	}
}

func TestIdentityInvitationThroughMCPAndPublicAcceptance(t *testing.T) {
	s, token := fixture(t)
	s.Service.SecurityKey = make([]byte, 32)
	auth := map[string]string{"Authorization": "Bearer " + token}
	w := request(s, "POST", "/api/v1/commands/bases.create", map[string]any{"name": "Delivery", "kind": "project", "prefix": "DEL"}, auth)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	base := object(t, w)
	args := map[string]any{"requestId": core.Secret(), "name": "Reader", "email": "reader@example.test", "baseId": base["id"], "roleId": "reader", "kind": "guest", "accessExpiresAt": time.Now().Add(time.Hour).UTC().Format(time.RFC3339), "inviteDays": 1, "delivery": "manual"}
	auth["MCP-Protocol-Version"] = "2025-11-25"
	auth["Accept"] = "application/json, text/event-stream"
	call := func(name string, arguments any) map[string]any {
		w := request(s, "POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": arguments}}, auth)
		if w.Code != 200 {
			t.Fatal("MCP request", w.Code)
		}
		return object(t, w)["result"].(map[string]any)
	}
	result := call("identity_invitations_create", args)
	if result["isError"] == true {
		t.Fatal("MCP invitation rejected")
	}
	raw := result["content"].([]any)[0].(map[string]any)["text"].(string)
	var receipt map[string]any
	if e := json.Unmarshal([]byte(raw), &receipt); e != nil {
		t.Fatal(e)
	}
	link := receipt["link"].(string)
	secret := strings.Split(link, "/#invite/")[1]
	w = request(s, "POST", "/api/auth/identity/complete", map[string]string{"purpose": "invite", "token": secret, "password": "Scoped-guest-password-2026"}, nil)
	if w.Code != 200 || len(w.Result().Cookies()) != 0 {
		t.Fatal("public acceptance or unwanted session", w.Code)
	}
	w = request(s, "POST", "/api/auth/identity/complete", map[string]string{"purpose": "invite", "token": secret, "password": "Scoped-guest-password-2026"}, nil)
	if w.Code != 400 {
		t.Fatal("replayed link", w.Code)
	}
	w = request(s, "POST", "/api/auth/login", map[string]string{"email": "reader@example.test", "password": "Scoped-guest-password-2026"}, nil)
	if w.Code != http.StatusOK {
		t.Fatal("guest login", w.Code)
	}
	cookie := w.Result().Cookies()[0]
	csrf := object(t, w)["csrf"].(string)
	w = request(s, "POST", "/api/v1/commands/identity.list", map[string]any{}, map[string]string{"Cookie": cookie.String(), "X-CSRF-Token": csrf})
	if w.Code != 403 {
		t.Fatal("guest administration", w.Code)
	}
	principal, e := s.Service.Bearer(token)
	if e != nil {
		t.Fatal(e)
	}
	readonly, e := s.Service.AuthCommand(principal, "tokens.create", json.RawMessage(`{"name":"Read only","scope":"read","days":1}`))
	if e != nil {
		t.Fatal(e)
	}
	auth["Authorization"] = "Bearer " + readonly.(map[string]any)["secret"].(string)
	if call("identity_invitations_create", args)["isError"] != true {
		t.Fatal("read token granted membership")
	}
}
