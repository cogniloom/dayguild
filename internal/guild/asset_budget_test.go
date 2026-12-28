package guild

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGatewayAssetBurstDoesNotBlockMemberActions(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	a := memberFixture(t, s, "x", "")
	// Requests for missing modules count too, even without built web assets.
	for i := 0; i <= 300; i++ {
		r := httptest.NewRequest(http.MethodGet, s.c.Origin+"/assets/no-such-module.js", nil)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if (i < 300 && w.Code == http.StatusTooManyRequests) || (i == 300 && w.Code != http.StatusTooManyRequests) {
			t.Fatalf("asset request %d returned %d", i+1, w.Code)
		}
	}
	a.call("/guild/me", "", "", http.StatusOK)
	// The request limit still applies to unauthenticated API traffic.
	for i := 1; i <= 300; i++ {
		r := httptest.NewRequest(http.MethodGet, s.c.Origin+"/guild/me", nil)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if (i < 300 && w.Code != http.StatusUnauthorized) || (i == 300 && w.Code != http.StatusTooManyRequests) {
			t.Fatalf("API request %d returned %d", i+1, w.Code)
		}
	}
}
