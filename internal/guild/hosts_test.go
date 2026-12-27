package guild

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/core"
)

// Keep the inventory projection explicit. In particular, even the Guild
// owner must not receive another member's private runner configuration.
type hostRow struct {
	Pairing                                 int
	ID, MemberID, Member, Platform, Version string
	LastSeen                                int64
	Online                                  bool
}

func (a *testMember) hosts(count int) []hostRow {
	a.t.Helper()
	w := a.req("/guild/hosts", "", "", false)
	var inventory struct {
		GuildID, UserID string
		Hosts           []hostRow
		Releases        map[string]string
	}
	d := json.NewDecoder(w.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&inventory); err != nil {
		a.t.Fatal(err)
	}
	if w.Code != 200 || inventory.GuildID != a.p.TenantID || inventory.UserID != a.p.ID ||
		inventory.Hosts == nil || len(inventory.Hosts) != count {
		a.t.Fatalf("unexpected inventory scope or size: status %d, got %d hosts, want %d", w.Code, len(inventory.Hosts), count)
	}
	return inventory.Hosts
}

func (a *testMember) reportHost(token, id, platform, version string, wait bool, status int) {
	a.t.Helper()
	req := httptest.NewRequest("POST", a.s.c.Origin+"/guild/worker/claim", strings.NewReader(`{"mode":"byos"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Dayguild-Installation", id)
	req.Header.Set("X-Dayguild-Platform", platform)
	req.Header.Set("X-Dayguild-Connect-Version", version)
	if wait {
		req.Header.Set("Prefer", "wait=25")
	}
	w := httptest.NewRecorder()
	a.s.ServeHTTP(w, req)
	if w.Code != status {
		a.t.Fatalf("claim returned %d, want %d", w.Code, status)
	}
}

func TestGatewayConnectHostsScope(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	s.c.HostToken = core.Secret()
	owner := memberFixture(t, s, "a", "")
	owner.call("/guild/invite", `{"email":"b@example.test"}`, "", 200)
	guest := memberFixture(t, s, "b", s.c.Mail.(*messageSink).invites[0])
	other := memberFixture(t, s, "b", "") // Same account, different Guild.
	token := guest.link()
	guest.call("/guild/hosts", "", token, 401)
	legacy := owner.hosts(1)[0]
	if legacy.MemberID != guest.p.ID || legacy.ID != "" || legacy.Version != "" || !legacy.Online {
		t.Fatal("expected one legacy pairing with no invented installation or version")
	}
	first, second := strings.Repeat("1", 32), strings.Repeat("2", 32)
	guest.reportHost(token, first, "linux-amd64", "2.0.1", false, 204)
	// Another installation checks in while the first owns the long poll.
	_, release := s.wake.listen(guest.p.TenantID+"/"+guest.p.ID, 0)
	guest.reportHost(token, second, "linux-amd64", "2.0.2", true, 429)
	release()
	guest.reportHost(token, first, "linux-amd64", "2.1.0", false, 204)
	other.hosts(0)
	owner.reportHost(owner.link(), first, "linux-amd64", "2.0.0", false, 204)
	want := []hostRow{
		{MemberID: owner.p.ID, Member: "Person a", ID: first, Version: "2.0.0"},
		{MemberID: guest.p.ID, Member: "Person b", ID: first, Version: "2.1.0"},
		{MemberID: guest.p.ID, Member: "Person b", ID: second, Version: "2.0.2"},
	}
	for i, h := range owner.hosts(3) {
		expected := want[i]
		if !h.Online || h.LastSeen == 0 || h.Platform != "linux-amd64" ||
			h.MemberID != expected.MemberID || h.Member != expected.Member ||
			h.ID != expected.ID || h.Version != expected.Version {
			t.Fatalf("unexpected host at index %d", i)
		}
	}
	for _, h := range guest.hosts(2) {
		if h.MemberID != guest.p.ID {
			t.Fatal("guest saw another member's host")
		}
	}
	owner.call("/guild/pair", `{"mode":"byok","apiKey":"private-test-api-key"}`, "", 200)
	owner.hosts(2)
	owner.call("/guild/remove", fmt.Sprintf(`{"id":%q}`, guest.p.ID), "", 200)
	owner.hosts(0)
	guest.call("/guild/hosts", "", "", 401)
}

func TestGatewayConnectHostReportsAndRotation(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	a := memberFixture(t, s, "a", "")
	token := a.link()
	id := strings.Repeat("f", 32)
	a.reportHost(token+"invalid", id, "linux-amd64", "2.0.0", false, 403)
	a.reportHost(token, "bad id", "linux-amd64", "2.0.0", false, 204)
	if a.hosts(1)[0].ID != "" {
		t.Fatal("invalid report registered a host")
	}
	a.reportHost(token, id, "../path", "<script>", false, 204)
	if h := a.hosts(1)[0]; h.ID != id || h.Platform != "" || h.Version != "" {
		t.Fatal("untrusted platform or version was stored")
	}
	a.call("/guild/pair", `{"mode":"byos"}`, "", 200)
	a.reportHost(token, id, "linux-amd64", "2.1.0", false, 403)
	if h := a.hosts(1)[0]; h.Online || h.LastSeen != 0 || h.ID != "" {
		t.Fatal("new pairing inherited the old installation")
	}
	a.call("/guild/control", `{"action":"unpair"}`, "", 200)
	a.hosts(0)
}

func TestIndependentRunnerWaits(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	a := memberFixture(t, s, "a", "")
	first, second := a.link(), a.link()
	key := a.p.TenantID + "/" + a.p.ID
	ch, release := s.wake.listen(key, 0)
	defer release()
	a.reportHost(first, strings.Repeat("a", 32), "linux-amd64", "2.1.0", true, 429)
	a.call("/guild/chat", `{"text":"Wake another runner"}`, "", 200)
	a.reportHost(second, strings.Repeat("b", 32), "linux-amd64", "2.1.0", true, 200)
	select {
	case <-ch:
	default:
		t.Fatal("first runner missed wake")
	}
}

func TestIndependentUnidentifiedHosts(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	a := memberFixture(t, s, "a", "")
	first, second := a.link(), a.link()
	rows := a.hosts(2)
	for i, h := range rows {
		if h.Pairing != i+1 || !h.Online || h.ID != "" {
			t.Fatalf("missing unidentified pairing: %+v", h)
		}
	}
	id := strings.Repeat("c", 32)
	a.reportHost(second, id, "linux-amd64", "2.1.0", false, 204)
	rows = a.hosts(2)
	if rows[0].ID != "" || rows[1].ID != id {
		t.Fatal("identified host displaced another pairing")
	}
	a.reportHost(first, id, "linux-amd64", "2.1.0", false, 204)
	rows = a.hosts(2)
	if rows[0].ID != id || rows[1].ID != id || rows[0].Pairing == rows[1].Pairing {
		t.Fatal("shared installation ID merged two credentials")
	}
}
