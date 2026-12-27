package core

import (
	"strings"
	"testing"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
)

func TestGuildHostHeartbeatFollowsLease(t *testing.T) {
	s, _ := queueFixture(t, true)
	a := GuildInstallation{strings.Repeat("a", 32), "linux-amd64", "2.1.0"}
	b := GuildInstallation{strings.Repeat("b", 32), "linux-amd64", "2.0.0"}
	job, err := s.GuildClaimWithOptions(admin.ID, "worker", "byos", GuildClaimOptions{Installation: a})
	if err != nil || job == nil || job["executionAllowed"] != nil {
		t.Fatalf("ordinary worker claim: %v", err)
	}
	if err = s.ObserveGuildHost(admin.ID, "worker", b); err != nil {
		t.Fatal(err)
	}
	// Age both hosts while the first worker holds a current lease.
	then := time.Now().Unix() - 60
	if err := s.Store.Write(admin, func(tx *Tx) error {
		p := tx.personal(admin.ID)
		for i := range p.Hosts {
			p.Hosts[i].LastSeen = then
		}
		return tx.put(guildPrivate, p)
	}); err != nil {
		t.Fatal(err)
	}
	event := codex.Event{Type: "heartbeat", ID: job["id"].(string), Lease: "wrong"}
	if s.GuildEvent(admin.ID, "worker", event) == nil {
		t.Fatal("accepted invalid lease")
	}
	hosts, err := s.GuildHosts(admin)
	if err != nil || len(hosts) != 2 || hosts[0].Online || hosts[1].Online {
		t.Fatalf("expired hosts: %+v %v", hosts, err)
	}
	event.Lease = job["lease"].(string)
	if err := s.GuildEvent(admin.ID, "worker", event); err != nil {
		t.Fatal(err)
	}
	hosts, err = s.GuildHosts(admin)
	if err != nil || len(hosts) != 2 || hosts[0].ID != a.ID || !hosts[0].Online || hosts[1].Online || hosts[1].LastSeen != then {
		t.Fatalf("lease heartbeat changed unrelated hosts: %+v %v", hosts, err)
	}
	if _, err := s.GuildHosts(Principal{ID: admin.ID, Role: "admin", TokenID: "scoped"}); err == nil {
		t.Fatal("scoped token can list hosts")
	}
}

func TestGuildHostCapacityDoesNotRevokePairing(t *testing.T) {
	a := GuildPrivate{}
	a.Config.Mode = "byos"
	a.Hosts = make([]connectHost, 256)
	known := GuildInstallation{ID: strings.Repeat("a", 32), Version: "2.1.0"}
	a.Hosts[0].ID = known.ID
	changed, err := a.observeHost(GuildInstallation{ID: strings.Repeat("b", 32)}, 100)
	if changed || StatusOf(err) != 429 || len(a.Hosts) != 256 {
		t.Fatalf("extra host should back off without replacing a host or revoking the pairing: %v", err)
	}
	if changed, err = a.observeHost(known, 101); !changed || err != nil || a.Hosts[0].GuildInstallation != known {
		t.Fatal("existing installation could not update at capacity")
	}
}
