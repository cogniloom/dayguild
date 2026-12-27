package guild

import (
	"encoding/json"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"testing"
)

func TestGatewayPlanExemption(t *testing.T) {
	data := t.TempDir()
	s := fixtureGateway(t, data)
	a := memberFixture(t, s, "a", "")
	b := memberFixture(t, s, "b", "")
	gid := a.p.TenantID
	if e := s.exec("INSERT INTO plan_exemptions VALUES(?)", a.p.ID); e != nil {
		t.Fatal(e)
	}
	b.call("/guild/invite", `{"email":"invite@example.test"}`, "", 200)
	s.Close()
	s = fixtureGateway(t, data)
	a = memberFixture(t, s, "a", "")
	b = memberFixture(t, s, "b", "")
	for _, m := range []*testMember{a, b} {
		v := m.call("/guild/me", "", "", 200)
		if (v["limits"].(map[string]any)["unlimited"] == true) != (m == a) || v["canCreateGuild"] != (m == a) {
			t.Fatal("plan mismatch")
		}
	}
	inst, release, err := s.acquire(gid)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 16; i++ {
		kind := "project"
		if i < 2 {
			kind = "portfolio"
		}
		body, _ := json.Marshal(core.DefaultBase(kind, fmt.Sprintf("Example %d", i), fmt.Sprintf("AB%d", i)))
		if _, e := inst.svc.Execute(a.p, "bases.save", body); e != nil {
			t.Fatal(e)
		}
	}
	release()
	b.call("/guild/create", "{}", "", 403)
	for i := 0; i < 8; i++ {
		a.call("/guild/invite", fmt.Sprintf(`{"email":"%c@example.test"}`, 99+i), "", 200)
	}
	msg := s.c.Mail.(*messageSink)
	guest := memberFixture(t, s, "c", msg.invites[0])
	guest.call("/guild/create", "{}", "", 403)
	guest.call("/guild/invite", `{"email":"x@example.test"}`, "", 403)
	a.call("/guild/create", "{}", "", 200)
	s.Close()
	s = fixtureGateway(t, data)
	defer s.Close()
	a = memberFixture(t, s, "a", "")
	if a.p.TenantID != gid || len(a.call("/guild/me", "", "", 200)["guilds"].([]any)) != 2 {
		t.Fatal("lost original or new Guild")
	}
	if rows, e := s.rows("PRAGMA foreign_key_check"); e != nil || len(rows) != 0 {
		t.Fatal("foreign keys", e)
	}
}
