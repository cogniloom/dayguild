package guild

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGatewayParallelWorkerAdvertisesLocalMode(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	a := memberFixture(t, s, "a", "")
	token := a.link()
	for _, tc := range []struct {
		limit, autonomy string
		n               int
		enabled         bool
	}{
		{"2", "1", 2, true},
		{"4", "0", 4, false},
		{"5", "1", 0, false},
		{"+1", "1", 0, false},
		{"0", "1", 0, false},
		{"1", "true", 1, false},
		{"1", "1", 1, true},
		{"", "", 0, false},
	} {
		req := httptest.NewRequest("POST", s.c.Origin+"/guild/worker/claim", strings.NewReader(`{"mode":"byos"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Dayguild-Parallelism", tc.limit)
		req.Header.Set("X-Dayguild-Autonomy", tc.autonomy)
		res := httptest.NewRecorder()
		s.ServeHTTP(res, req)
		if res.Code != 204 {
			t.Fatalf("unexpected claim status: %d", res.Code)
		}
		var state struct {
			Assistant struct {
				Parallelism int
				Autonomy    bool
			}
		}
		if json.Unmarshal(a.req("/guild/me", "", "", false).Body.Bytes(), &state) != nil || state.Assistant.Parallelism != tc.n || state.Assistant.Autonomy != tc.enabled {
			t.Fatalf("wrong advertised state for %+v: %+v", tc, state)
		}
	}
}
