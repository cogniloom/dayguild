package httpapi

import (
	"context"
	"github.com/cogniloom/dayguild/internal/core"
	"strings"
	"testing"
	"time"
)

func TestBackgroundJobsHTTPMCPAndTokenCeilings(t *testing.T) {
	s, token := fixture(t)
	s.Service.SecurityKey = []byte(strings.Repeat("K", 32))
	headers := map[string]string{"Authorization": "Bearer " + token}
	api := func(op string, body any) map[string]any {
		t.Helper()
		w := request(s, "POST", "/api/v1/commands/"+op, body, headers)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
		return object(t, w)
	}
	base := api("bases.create", map[string]any{"kind": "project", "name": "Queue API", "prefix": "QUE"})
	args := map[string]any{"requestId": "http-mcp-shared-job-01", "operation": "records.save", "runAt": time.Now().Add(time.Hour).UTC().Format(time.RFC3339), "arguments": map[string]any{"baseId": base["id"], "title": "Queue fixture", "kind": "task", "status": "backlog", "priority": "normal"}}
	first := api("jobs.enqueue", args)
	headers["Accept"] = "application/json, text/event-stream"
	headers["MCP-Protocol-Version"] = "2025-11-25"
	rpc := func(name string, args any) map[string]any {
		t.Helper()
		w := request(s, "POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}}, headers)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		return object(t, w)["result"].(map[string]any)
	}
	result := rpc("jobs_enqueue", args)
	if result["isError"] != false {
		t.Fatal(result)
	}
	again := result["structuredContent"].(map[string]any)["data"].(map[string]any)
	if first["id"] != again["id"] {
		t.Fatal("HTTP/MCP created duplicate jobs")
	}
	tools := Tools(core.Principal{ID: "admin", Role: "admin"})
	found := map[string]bool{}
	for _, tool := range tools {
		name := tool["name"].(string)
		if !strings.HasPrefix(name, "jobs_") {
			continue
		}
		found[name] = true
		annotation := tool["annotations"].(map[string]any)
		if name == "jobs_cancel" && annotation["readOnlyHint"] != false {
			t.Fatal("cancel advertised read-only")
		}
		if name == "jobs_enqueue" {
			if annotation["idempotentHint"] != true || annotation["openWorldHint"] != false {
				t.Fatal(annotation)
			}
			sc := tool["inputSchema"].(map[string]any)["properties"].(map[string]any)["arguments"].(map[string]any)
			if sc["type"] != "object" {
				t.Fatal("arguments schema", sc)
			}
		}
	}
	if len(found) != 6 {
		t.Fatal("missing job tools", found)
	}
	read := api("tokens.create", map[string]any{"name": "read only", "scope": "read", "days": 1})
	headers["Authorization"] = "Bearer " + read["secret"].(string)
	if w := request(s, "POST", "/api/v1/commands/jobs.cancel", map[string]any{"id": first["id"], "version": first["version"]}, headers); w.Code != 403 {
		t.Fatal("read token cancelled", w.Code)
	}
	if rpc("jobs_enqueue", args)["isError"] != true {
		t.Fatal("read MCP token enqueued")
	}
	p, err := s.Service.Bearer(read["secret"].(string))
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range Tools(p) {
		n := tool["name"].(string)
		if strings.HasPrefix(n, "jobs_") && n != "jobs_get" && n != "jobs_list" {
			t.Fatal("read token discovery exposes mutation", n)
		}
	}
	headers["Authorization"] = "Bearer " + token
	api("jobs.runNow", map[string]any{"id": first["id"], "version": first["version"]})
	if err := s.Service.ProcessJob(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := api("jobs.get", map[string]any{"id": first["id"]})
	if got["state"] != "succeeded" || got["receiptId"] == "" {
		t.Fatal(got)
	}
	if got["payload"] != nil || got["actor"] != nil || got["tokenId"] != nil || got["lease"] != nil {
		t.Fatal("internal metadata exposed")
	}
}
func TestBackgroundJobsCookieCSRF(t *testing.T) {
	s, _ := fixture(t)
	w := request(s, "POST", "/api/auth/login", map[string]string{"email": "admin@example.test", "password": "Test-password-not-a-secret-2026!"}, nil)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	cookie := w.Result().Cookies()[0]
	csrf := object(t, w)["csrf"].(string)
	h := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value, "Origin": "https://strata.example.test"}
	if request(s, "POST", "/api/v1/commands/jobs.enqueue", map[string]any{}, h).Code != 403 {
		t.Fatal("missing CSRF accepted")
	}
	h["X-CSRF-Token"] = csrf
	h["Origin"] = "https://evil.example"
	if request(s, "POST", "/api/v1/commands/jobs.cancel", map[string]any{}, h).Code != 403 {
		t.Fatal("foreign origin accepted")
	}
}
