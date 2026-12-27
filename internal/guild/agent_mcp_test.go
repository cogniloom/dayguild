package guild

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/core"
)

func TestGatewayAgentMCPHeaders(t *testing.T) {
	for _, header := range []string{"X-Dayguild-Chat-MCP", "X-Dayguild-Agent-MCP"} {
		for _, values := range [][]string{nil, {"true"}, {"1, 1"}, {"1", "1"}, {"1"}} {
			r := httptest.NewRequest("POST", "/guild/worker/claim", nil)
			for _, value := range values {
				r.Header.Add(header, value)
			}
			valid := len(values) == 1 && values[0] == "1"
			got := workerMCPOptions(r)
			if got.ChatMCP != (valid && header == "X-Dayguild-Chat-MCP") || got.AgentMCP != (valid && header == "X-Dayguild-Agent-MCP") {
				t.Fatal("invalid header negotiation", header, values)
			}
		}
	}
}

func TestGatewayAgentMCPEligibility(t *testing.T) {
	for _, mode := range []string{"byos", "byok"} {
		t.Run(mode, func(t *testing.T) {
			s := fixtureGateway(t, t.TempDir())
			defer s.Close()
			a := memberFixture(t, s, "a", "")
			var route, body, auth, worker string
			claim := func(kind string, tools, personal bool) map[string]any {
				t.Helper()
				r := httptest.NewRequest("POST", s.c.Origin+route, strings.NewReader(body))
				r.Header.Set("Authorization", "Bearer "+auth)
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("X-Dayguild-Agent-MCP", "1")
				r.Header.Set("X-Dayguild-Chat-MCP", "1")
				w := httptest.NewRecorder()
				s.ServeHTTP(w, r)
				var job map[string]any
				if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &job) != nil || job["kind"] != kind ||
					(job["personalTools"] == true) != personal || (job["agentMcp"] == true) != tools ||
					(job["chatMcpToken"] != nil) != tools || job["executionAllowed"] != nil {
					t.Fatal("wrong negotiated claim", kind, w.Code)
				}
				return job
			}
			if mode == "byos" {
				worker = a.link()
				route, body, auth = "/guild/worker/claim", `{"mode":"byos"}`, worker
				a.call("/guild/control", `{"action":"discover"}`, "", 200)
				info := claim("discover", false, true)
				a.event(info, worker, `"type":"features","features":{}`, 200)
			} else {
				s.c.HostToken = core.Secret()
				route, body, auth = "/guild/host/claim", "{}", s.c.HostToken
				a.call("/guild/pair", `{"mode":"byok","apiKey":"test-only-secret-key"}`, "", 200)
				login := claim("login", false, false)
				worker = login["workerToken"].(string)
				a.event(login, worker, `"type":"status","connected":true`, 200)
			}
			a.call("/guild/chat", `{"text":"Anything new?"}`, "", 200)
			turn := claim("chat", true, mode == "byos")
			if turn["prompt"] != "Anything new?" || !strings.Contains(turn["instructions"].(string), "approval requirements") || strings.Contains(turn["instructions"].(string), "chat only") {
				t.Fatal("unexpected chat prompt")
			}
			const list = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
			access := turn["chatMcpToken"].(string)
			a.call("/guild/worker/mcp", list, access, 200)
			a.event(turn, worker, `"type":"result","threadId":"personal-1","text":"Hello."`, 200)
			a.call("/guild/worker/mcp", list, access, 401)
			if mode == "byos" {
				id := selectedChat(t, a, turn["id"])
				a.call("/guild/thread", fmt.Sprintf(`{"action":"resume","id":%q}`, id), "", 200)
				claim("thread", false, true)
			}
		})
	}
}
