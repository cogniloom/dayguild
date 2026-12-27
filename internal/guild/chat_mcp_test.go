package guild

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGatewayDawnChatMCP(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	a := memberFixture(t, s, "a", "")
	worker := a.link()
	for _, name := range []string{"AtlasBay", "Juniper", "Clover"} {
		a.call("/guild/chat", fmt.Sprintf(`{"text":"Create project called %s"}`, name), "", 200)
	}
	a.call("/guild/chat", `{"text":"How are things going?"}`, "", 200)
	r := httptest.NewRequest("POST", s.c.Origin+"/guild/worker/claim", strings.NewReader(`{"mode":"byos"}`))
	r.Header.Set("Authorization", "Bearer "+worker)
	r.Header.Set("X-Dayguild-Chat-MCP", "1")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var turn map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &turn) != nil || turn["prompt"] != "How are things going?" {
		t.Fatal("wanted a plain chat claim", w.Code)
	}
	token, ok := turn["chatMcpToken"].(string)
	if !ok || token == "" || turn["agentMcp"] != nil || turn["personalTools"] != nil || strings.Contains(a.req("/guild/me", "", "", false).Body.String(), token) {
		t.Fatal("missing or exposed MCP grant")
	}
	const path = "/guild/worker/mcp"
	const list = `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`
	const tool = `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"project_status","arguments":{"query":"%s"}}}`
	a.call(path, list, worker, 401)
	a.call(path, list, "", 401)
	a.call(path, list, token[:len(token)-2]+"zz", 401)
	if got := a.req("/mcp", list, token, false); got.Code < 400 {
		t.Fatal("chat token authorized general MCP")
	}
	init := a.call(path, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`, token, 200)
	if init["result"].(map[string]any)["protocolVersion"] != "2025-06-18" {
		t.Fatal("wrong MCP version")
	}
	a.call(path, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, token, 202)
	discovery := a.call(path, list, token, 200)
	tools := discovery["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["name"] != "project_status" {
		t.Fatal("expected exactly one read tool")
	}
	for _, name := range []string{"AtlasBay", "Juniper", "Clover"} {
		if strings.Contains(w.Body.String()+fmt.Sprint(init, discovery), name) {
			t.Fatal("unexpected project data on claim or discovery")
		}
	}
	for _, name := range []string{"AtlasBay", "Juniper"} {
		rpc := a.call(path, fmt.Sprintf(tool, strings.ToLower(name)), token, 200)
		result := fmt.Sprint(rpc["result"])
		if !strings.Contains(result, name) || strings.Contains(result, "Clover") || strings.Contains(result, token) {
			t.Fatal("wanted only requested project data")
		}
	}
	for _, bad := range []string{
		strings.Replace(tool, "project_status", "records.save", 1),
		strings.Replace(tool, "project_status", "dayguild_tools", 1),
		strings.Replace(tool, "query", "workspace", 1),
	} {
		if a.call(path, fmt.Sprintf(bad, "x"), token, 200)["error"] == nil {
			t.Fatal("accepted unknown tool or arguments")
		}
	}
	a.event(turn, worker, `"type":"result","threadId":"fixture-private","text":"Done."`, 200)
	a.call(path, fmt.Sprintf(tool, "AtlasBay"), token, 401)
}
