package guild

import (
	"fmt"
	"strings"
	"testing"
)

func TestGatewayQuickSetup(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	owner := memberFixture(t, s, "a", "")
	view := owner.call("/guild/me", "", "", 200)
	version := view["setup"].(map[string]any)["version"]
	req := fmt.Sprintf(`{"quick":{"guildId":%q,"version":%v,"goal":"Repair export","projectName":"Files"}}`, owner.p.TenantID, version)
	owner.call("/guild/setup", strings.Replace(req, "{", `{"step":3,`, 1), "", 400)
	owner.call("/guild/setup", req, "", 200)
	owner.call("/guild/setup", req, "", 409)
	current := owner.call("/guild/me", "", "", 200)
	jobs := current["jobs"].([]any)
	if len(jobs) != 1 || current["name"] != view["name"] || current["setup"].(map[string]any)["done"] != true {
		t.Fatal("wrong workspace or assignment count")
	}
	job := jobs[0].(map[string]any)
	if job["waitingForBackground"] != true || job["projectName"] != "Files" || job["agentId"] != "dawn" || job["input"] != "WORK-001 · Repair export" {
		t.Fatal("missing or unauthorized assignment")
	}
	token := owner.link(false)
	owner.call("/guild/worker/claim", `{"mode":"byos"}`, token, 204)
	owner.call("/guild/config", `{"background":true}`, "", 200)
	claim := owner.call("/guild/worker/claim", `{"mode":"byos"}`, token, 200)
	if claim["id"] != job["id"] || !strings.Contains(claim["prompt"].(string), "Repair export") {
		t.Fatal("did not resume the initial task on connection")
	}
}
