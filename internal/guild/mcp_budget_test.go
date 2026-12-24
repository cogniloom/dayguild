package guild

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// Exercise the actual gateway and MCP dispatch in an empty, isolated test store.
// The marketing comparison quotes these limits for the hosted public beta.
func TestGatewayMCPPublishedBudget(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	issue := func(m *testMember) string {
		instance, release, err := s.acquire(m.p.TenantID)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		result, err := instance.svc.AuthCommand(m.p, "tokens.create", []byte(`{"name":"Fixture","scope":"read","days":1}`))
		if err != nil {
			t.Fatal(err)
		}
		return result.(map[string]any)["secret"].(string)
	}
	a := memberFixture(t, s, "a", "")
	b := memberFixture(t, s, "b", "")
	first, second, other := issue(a), issue(a), issue(b)
	ping := func(token string, want int) {
		t.Helper()
		req := httptest.NewRequest("POST", s.c.Origin+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("MCP-Protocol-Version", "2025-11-25")
		res := httptest.NewRecorder()
		s.ServeHTTP(res, req)
		if res.Code != want || (want == 200 && !strings.Contains(res.Body.String(), `"result"`)) {
			t.Fatalf("expected %d, got %d %.100s", want, res.Code, res.Body.String())
		}
	}
	for i := 0; i < 90; i++ {
		ping(first, 200)
	}
	ping(second, 429)
	for i := 0; i < 9; i++ {
		ping(other, 200)
	}
	ping(other, 429)
}
