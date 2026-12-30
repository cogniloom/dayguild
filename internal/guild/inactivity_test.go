package guild

import (
	"fmt"
	"testing"
	"time"
)

func TestGatewayInactivityRestartAndWake(t *testing.T) {
	dir := t.TempDir()
	s := fixtureGateway(t, dir)
	defer func() { s.Close() }()
	a := memberFixture(t, s, "a", "")
	token := a.link(true)
	a.call("/guild/invite", `{"email":"b@example.test"}`, "", 200)
	b := memberFixture(t, s, "b", s.c.Mail.(*messageSink).invites[0])
	for step, answer := range []string{"Guild", "Build", "Local checks", "Test project", "Writer, Reviewer", "Tests", "confirm"} {
		a.call("/guild/setup", fmt.Sprintf(`{"step":%d,"answer":%q}`, step, answer), "", 200)
	}
	boot := a.call("/api/v1/bootstrap", "", "", 200)
	var project string
	for _, v := range boot["bases"].([]any) {
		if row := v.(map[string]any); row["kind"] == "project" {
			project = row["id"].(string)
		}
	}
	agents := map[string]string{}
	for _, v := range boot["resources"].([]any) {
		if row := v.(map[string]any); row["kind"] == "agent" {
			agents[row["name"].(string)] = row["id"].(string)
		}
	}
	record := a.call("/api/v1/commands/records.save", fmt.Sprintf(
		`{"baseId":%q,"title":"Test ownership","kind":"task","status":"backlog","priority":"normal","assignees":[%q]}`, project, agents["Writer"]), "", 200)
	const route = "/guild/inactivity"
	read := fmt.Sprintf(`{"id":%q,"recordVersion":%v,"action":"read"}`, record["id"], record["version"])
	b.call(route, read, "", 403)
	q := a.call(route, read, "", 200)
	arm := fmt.Sprintf(`{"id":%q,"recordVersion":%v,"version":%v,"action":"arm","target":%q,"count":1,"unit":"minutes"}`,
		record["id"], record["version"], q["version"], agents["Reviewer"])
	b.call(route, arm, "", 403)
	armed := a.call(route, arm, "", 200)
	a.call(route, arm, "", 409)
	when, err := time.Parse(time.RFC3339Nano, armed["next"].(string))
	if err != nil || a.call(route, read, "", 200)["next"] != armed["next"] {
		t.Fatal("deadline was not persisted", err)
	}
	s.Close()
	s = fixtureGateway(t, dir)
	a.s = s
	// No request needs to reopen the tenant after a gateway restart.
	id := a.p.TenantID + "/" + a.p.ID
	wake, release := s.wake.listen(id, 0)
	defer release()
	if err := s.checkInactivity(when); err != nil {
		t.Fatal(err)
	}
	select {
	case <-wake:
	case <-time.After(time.Second):
		t.Fatal("reassignment did not signal the post-commit wake hub")
	}
	if err := s.checkInactivity(when.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	rows, err := s.rows("SELECT guild FROM inactivity_watch")
	if err != nil || len(rows) != 0 {
		t.Fatal("spent rule still scheduled", err)
	}
	r := a.call("/api/v1/commands/records.get", fmt.Sprintf(`{"id":%q}`, record["id"]), "", 200)["record"].(map[string]any)
	owners := r["assignees"].([]any)
	if len(owners) != 1 || owners[0] != agents["Reviewer"] || r["version"] != record["version"].(float64)+1 {
		t.Fatal("expected one change of ownership")
	}
	a.call("/guild/worker/claim", `{"mode":"byos"}`, token, 200)
	a.call("/guild/worker/claim", `{"mode":"byos"}`, token, 204)
}
