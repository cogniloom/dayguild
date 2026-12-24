package guild

import (
	"fmt"
	"strings"
	"testing"
)

func TestLiveControlOwnershipAndExpiry(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	a := memberFixture(t, s, "a", "")
	a.call("/guild/invite", `{"email":"b@example.test"}`, "", 200)
	b := memberFixture(t, s, "b", s.c.Mail.(*messageSink).invites[0])
	if a.p.TenantID != b.p.TenantID {
		t.Fatal("expected same guild")
	}
	token := a.link()
	a.call("/guild/chat", `{"text":"Help with the schedule"}`, "", 200)
	claim := func() map[string]any { return a.call("/guild/worker/claim", `{"mode":"byos"}`, token, 200) }
	j := claim()
	poll := fmt.Sprintf(`{"id":%q,"lease":%q}`, j["id"], j["lease"])
	const progress = `"type":"progress","interactive":true,"threadId":"private-thread","turnId":"private-turn"`
	a.event(j, token, progress, 200)
	me := a.call("/guild/me", "", "", 200)
	job := me["jobs"].([]any)[0].(map[string]any)
	ref, ok := job["turnRef"].(string)
	if !ok || ref == "" || strings.Contains(fmt.Sprint(me), "private-") {
		t.Fatal("turn reference invalid")
	}
	steer := fmt.Sprintf(`{"id":%q,"turnRef":%q,"kind":"steer","text":"Thursday"}`, j["id"], ref)
	if strings.Contains(b.req("/guild/me", "", "", false).Body.String(), ref) {
		t.Fatal("another member can see the turn")
	}
	b.call("/guild/live", steer, "", 404)
	a.call("/guild/live", strings.Replace(steer, ref, "wrong", 1), "", 409)
	a.call("/guild/live", steer, "", 200)
	a.call("/guild/live", steer, "", 409)
	a.call("/guild/worker/live", fmt.Sprintf(`{"id":%q,"lease":"expired"}`, j["id"]), token, 409)
	cmd := a.call("/guild/worker/live", poll, token, 200)
	if cmd["text"] != "Thursday" || cmd["id"] != a.call("/guild/worker/live", poll, token, 200)["id"] {
		t.Fatal("lost pending instruction")
	}
	ack := progress + fmt.Sprintf(`,"ack":%q`, cmd["id"])
	a.event(j, token, ack, 200)
	a.event(j, token, ack, 200)
	a.call("/guild/worker/live", poll, token, 204)
	q := progress + `,"question":{"requestId":"date","questions":[{"id":"day","isSecret":true,"question":"Which day?","options":[{"label":"Friday"}]}]}`
	a.event(j, token, q, 400)
	a.event(j, token, strings.Replace(q, "Secret\":true", "Secret\":false", 1), 200)
	answer := fmt.Sprintf(`{"id":%q,"turnRef":%q,"kind":"answer","requestId":"date","answers":{"day":["Friday"]}}`, j["id"], ref)
	a.call("/guild/live", strings.Replace(answer, "Friday", "Saturday", 1), "", 400)
	a.call("/guild/live", answer, "", 200)
	a.call("/guild/job", fmt.Sprintf(`{"id":%q,"action":"cancel"}`, j["id"]), "", 200)
	a.call("/guild/worker/live", poll, token, 409)
	a.call("/guild/live", answer, "", 409)
	a.event(j, token, progress, 409)
	a.call("/guild/job", fmt.Sprintf(`{"id":%q,"action":"retry"}`, j["id"]), "", 200)
	later := claim()
	a.event(later, token, progress, 200)
	a.call("/guild/live", steer, "", 409)
}
