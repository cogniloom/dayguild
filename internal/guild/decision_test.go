package guild

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestGatewayDecisionReply(t *testing.T) {
	data := t.TempDir()
	s := fixtureGateway(t, data)
	defer func() { s.Close() }()
	a := memberFixture(t, s, "a", "")
	token := a.link()
	a.call("/guild/config", `{"background":true}`, "", 200)
	project := a.call("/api/v1/commands/bases.create", `{"kind":"project","name":"Festival","prefix":"FST"}`, "", 200)
	saved := a.call("/api/v1/commands/records.save", fmt.Sprintf(`{"baseId":%q,"title":"Book venue","kind":"task","status":"backlog","priority":"normal","assignees":["dawn"]}`, project["id"]), "", 200)
	a.call("/guild/invite", `{"email":"b@example.test"}`, "", 200)
	b := memberFixture(t, s, "b", s.c.Mail.(*messageSink).invites[0])
	claim := func(status int) map[string]any {
		return a.call("/guild/worker/claim", `{"mode":"byos"}`, token, status)
	}
	job := claim(200)
	a.event(job, token, `"type":"result","outcome":"block","text":"Tried: Checked prices and dates. Both venues are available.\nOnly you: The venue contract requires your consent.\nQuestion: Which venue should we choose?\nA) The park — outdoors\nB) The hall — indoors"`, 200)
	me := a.call("/guild/me", "", "", 200)
	decisions := me["decisions"].([]any)
	if len(decisions) != 1 {
		t.Fatal("missing decision")
	}
	card := decisions[0].(map[string]any)
	if card["recordId"] != saved["id"] || card["id"] != job["id"] || card["projectName"] != "Festival" || card["agentName"] != "Dawn" || len(card["choices"].([]any)) != 2 || card["detail"] == "" {
		t.Fatal("missing decision metadata")
	}
	payload := func(answer string) string {
		b, _ := json.Marshal(map[string]any{"id": card["id"], "version": card["version"], "recordVersion": card["recordVersion"], "answer": answer})
		return string(b)
	}
	const answer = "The park — outdoors\nReserve a canopy too."
	a.call("/guild/decision", payload("  "), "", 400)
	a.call("/guild/decision", payload(strings.Repeat("ø", 2049)), "", 400)
	b.call("/guild/decision", payload(answer), "", 404)
	a.call("/guild/config", `{"background":false}`, "", 200)
	receipt := a.call("/guild/decision", payload(answer), "", 200)
	if receipt["state"] != "blocked" || receipt["waitingForBackground"] != true || receipt["jobId"] == job["id"] || receipt["jobId"] == nil {
		t.Fatal("expected a separate waiting assignment")
	}
	claim(204)
	a.call("/guild/decision", payload("Other answer"), "", 409)
	a.call("/guild/job", fmt.Sprintf(`{"id":%q,"action":"retry"}`, job["id"]), "", 409)
	if st := b.req("/guild/me", "", "", false).Body.String(); strings.Contains(st, "canopy") || strings.Contains(st, "Which venue") {
		t.Fatal("private decision visible to another member")
	}
	s.Close()
	s = fixtureGateway(t, data)
	a.s = s
	again := a.call("/guild/decision", payload(answer), "", 200)
	if again["jobId"] != receipt["jobId"] {
		t.Fatal("lost response duplicated the run")
	}
	a.call("/guild/config", `{"background":true}`, "", 200)
	next := claim(200)
	prompt := next["prompt"].(string)
	if next["id"] != receipt["jobId"] || !strings.Contains(prompt, "Which venue") || strings.Count(prompt, "Reserve a canopy too.") != 1 || strings.Contains(next["instructions"].(string), "canopy") {
		t.Fatal("answer was missing, repeated or treated as instructions")
	}
	a.event(next, token, `"type":"result","outcome":"complete","text":"Venue selected."`, 200)
	claim(204)
	after := a.call("/guild/me", "", "", 200)
	history := after["answeredDecisions"].([]any)
	if len(after["decisions"].([]any)) != 0 || len(history) != 1 {
		t.Fatal("did not move to answered")
	}
	recorded := history[0].(map[string]any)
	if recorded["answer"] != answer || recorded["followupId"] != next["id"] || recorded["followupState"] != "review" {
		t.Fatal("missing saved decision or tracking")
	}
}
