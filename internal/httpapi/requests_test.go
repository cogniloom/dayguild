package httpapi

import (
	"encoding/json"
	"github.com/cogniloom/dayguild/internal/core"
	"strings"
	"testing"
)

func TestRequestsHTTPAndMCPShareAtomicReceipt(t *testing.T) {
	s, token := fixture(t)
	h := map[string]string{"Authorization": "Bearer " + token, "MCP-Protocol-Version": "2025-11-25", "Accept": "application/json, text/event-stream"}
	args := map[string]any{"requestId": "http-mcp-shared-request-01", "operation": "bases.create", "arguments": map[string]string{"name": "Tracked delivery", "kind": "project", "prefix": "TRK"}}
	first := request(s, "POST", "/api/v1/commands/requests.execute", args, h)
	if first.Code != 200 {
		t.Fatal(first.Code, first.Body.String())
	}
	result := object(t, first)
	base := result["result"].(map[string]any)
	if result["replayed"] != false {
		t.Fatal("not first commit")
	}
	w := request(s, "POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "requests_execute", "arguments": args}}, h)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	rpc := object(t, w)["result"].(map[string]any)
	if rpc["isError"] != false {
		t.Fatal(w.Body.String())
	}
	replay := rpc["structuredContent"].(map[string]any)["data"].(map[string]any)
	if replay["replayed"] != true || replay["resultState"] != "current" || replay["result"].(map[string]any)["id"] != base["id"] || replay["receipt"].(map[string]any)["id"] != result["receipt"].(map[string]any)["id"] {
		t.Fatal("MCP did not resolve HTTP receipt")
	}
	list := request(s, "POST", "/api/v1/commands/bases.list", map[string]any{}, h)
	var bases []core.Base
	if e := json.Unmarshal(list.Body.Bytes(), &bases); e != nil || len(bases) != 1 {
		t.Fatal("duplicate base", e)
	}
	views := request(s, "POST", "/api/v1/commands/views.list", map[string]any{"baseId": base["id"]}, h)
	var items []core.View
	if e := json.Unmarshal(views.Body.Bytes(), &items); e != nil || len(items) == 0 {
		t.Fatal("missing default views", e)
	}
	n := len(items)
	for i := 0; i < 3; i++ {
		if w := request(s, "POST", "/api/v1/commands/requests.execute", args, h); w.Code != 200 {
			t.Fatal(w.Body)
		}
	}
	views = request(s, "POST", "/api/v1/commands/views.list", map[string]any{"baseId": base["id"]}, h)
	if e := json.Unmarshal(views.Body.Bytes(), &items); e != nil || len(items) != n {
		t.Fatal("replayed secondary writes", e)
	}
	page := object(t, request(s, "POST", "/api/v1/commands/requests.list", map[string]any{}, h))
	if len(page["receipts"].([]any)) != 1 {
		t.Fatal("receipt count")
	}
}

func TestRequestsCannotBypassScopeCSRFOrPolicy(t *testing.T) {
	s, token := fixture(t)
	p, e := s.Service.Bearer(token)
	if e != nil {
		t.Fatal(e)
	}
	v, e := s.Service.AuthCommand(p, "tokens.create", json.RawMessage(`{"name":"read","scope":"read","days":1}`))
	if e != nil {
		t.Fatal(e)
	}
	read := map[string]string{"Authorization": "Bearer " + v.(map[string]any)["secret"].(string)}
	args := map[string]any{"requestId": "forbidden-http-request-01", "operation": "bases.create", "arguments": map[string]string{"name": "Must not exist", "kind": "project", "prefix": "BAD"}}
	if w := request(s, "POST", "/api/v1/commands/requests.execute", args, read); w.Code != 403 {
		t.Fatal(w.Code, w.Body.String())
	}
	login := request(s, "POST", "/api/auth/login", map[string]string{"email": "admin@example.test", "password": "Test-password-not-a-secret-2026!"}, nil)
	c := login.Result().Cookies()[0]
	if w := request(s, "POST", "/api/v1/commands/requests.execute", args, map[string]string{"Cookie": c.Name + "=" + c.Value}); w.Code != 403 {
		t.Fatal("CSRF bypass", w.Code)
	}
	h := map[string]string{"Authorization": "Bearer " + token}
	w := request(s, "POST", "/api/v1/commands/requests.execute", args, h)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	b := object(t, w)["result"].(map[string]any)
	policy := object(t, request(s, "POST", "/api/v1/commands/iam.get", map[string]any{}, h))["policy"].(map[string]any)
	policy["rules"] = []map[string]any{{"id": "deny-base", "name": "Revoked access", "effect": "deny", "actions": []string{"bases.read", "bases.write"}, "baseId": b["id"]}}
	if w = request(s, "POST", "/api/v1/commands/iam.save", policy, h); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if w = request(s, "POST", "/api/v1/commands/requests.execute", args, h); w.Code != 409 {
		t.Fatal("replay bypassed policy", w.Code, w.Body)
	}
	w = request(s, "POST", "/api/v1/commands/requests.list", map[string]any{}, h)
	if strings.Contains(w.Body.String(), b["id"].(string)) || strings.Contains(w.Body.String(), "Must not exist") {
		t.Fatal("history leaked target")
	}
	for _, tool := range Tools(core.Principal{Role: "viewer"}) {
		if tool["name"] == "requests_execute" {
			t.Fatal("read-only discovery exposes writes")
		}
	}
	found := false
	for _, tool := range Tools(core.Principal{Role: "admin"}) {
		if tool["name"] == "requests_execute" {
			found = true
			if tool["annotations"].(map[string]any)["idempotentHint"] != true {
				t.Fatal("missing idempotent annotation")
			}
		}
	}
	if !found {
		t.Fatal("missing tool")
	}
}
