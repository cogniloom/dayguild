package guild

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
)

func TestGatewayDawnHiring(t *testing.T) {
	for _, tc := range []struct{ action, state, answer string }{
		{"approve", "handed_off", "Approved and assigned"},
		{"decline", "declined", "Declined"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			data := t.TempDir()
			s := fixtureGateway(t, data)
			defer func() { s.Close() }()
			owner := memberFixture(t, s, "a", "")
			token := owner.link()
			owner.call("/guild/invite", `{"email":"b@example.test"}`, "", 200)
			guest := memberFixture(t, s, "b", s.c.Mail.(*messageSink).invites[0])
			me := func() map[string]any { return owner.call("/guild/me", "", "", 200) }
			claim := func(status int) map[string]any {
				return owner.call("/guild/worker/claim", `{"mode":"byos"}`, token, status)
			}
			resources := func() []any {
				return owner.call("/api/v1/bootstrap", "", "", 200)["resources"].([]any)
			}
			const enable = `{"enabled":true,"version":0}`
			guest.call("/guild/hiring", enable, "", 403)
			if g := me(); g["hiringEnabled"] != false || g["hiringVersion"] != float64(0) {
				t.Fatal("hiring must start disabled and require owner consent")
			}
			owner.call("/guild/hiring", enable, "", 200)
			if g := me(); g["hiringEnabled"] != true || g["hiringVersion"].(float64) <= 0 {
				t.Fatal("missing versioned hiring preference")
			}
			owner.call("/guild/hiring", `{"enabled":false,"version":0}`, "", 409)

			owner.call("/guild/config", `{"background":true}`, "", 200)
			project := owner.call("/api/v1/commands/bases.create", `{"kind":"project","name":"Festival","prefix":"FST"}`, "", 200)
			saved := owner.call("/api/v1/commands/records.save", fmt.Sprintf(`{"baseId":%q,"title":"Check keyboard navigation","kind":"task","status":"backlog","priority":"normal","assignees":["dawn"]}`, project["id"]), "", 200)
			record := func() map[string]any {
				return owner.call("/api/v1/commands/records.get", fmt.Sprintf(`{"id":%q}`, saved["id"]), "", 200)["record"].(map[string]any)
			}
			initial := len(resources())
			unchanged := func() {
				t.Helper()
				r := record()
				if len(resources()) != initial || r["version"] != saved["version"] || !reflect.DeepEqual(r["assignees"], []any{"dawn"}) {
					t.Fatal("created or assigned a specialist without approval")
				}
				claim(204)
			}
			dawn := claim(200)
			const proposal = `{"proposeSpecialist":{"name":"Nia","role":"Accessibility auditor","reason":"Current agents lack this expertise."}}`
			owner.event(dawn, token, fmt.Sprintf(`"type":"result","outcome":"block","text":%q`, proposal), 200)
			cards := me()["decisions"].([]any)
			if len(cards) != 1 {
				t.Fatalf("expected one hiring request, got %d", len(cards))
			}
			card := cards[0].(map[string]any)
			hire := card["hire"].(map[string]any)
			if card["id"] != dawn["id"] || card["recordId"] != saved["id"] || card["recordVersion"] != saved["version"] ||
				card["agentId"] != "dawn" || hire["name"] != "Nia" || hire["role"] != "Accessibility auditor" || hire["reason"] != "Current agents lack this expertise." {
				t.Fatal("proposal did not preserve the role, reason or assignment")
			}
			payload := func(field, value string) string {
				b, err := json.Marshal(map[string]any{"id": card["id"], "version": card["version"], "recordVersion": card["recordVersion"], field: value})
				if err != nil {
					t.Fatal(err)
				}
				return string(b)
			}
			if code := guest.req("/guild/hire", payload("action", "approve"), "", false).Code; code != 403 && code != 404 {
				t.Fatalf("guest approval returned %d", code)
			}
			owner.call("/guild/decision", payload("answer", "Approved and assigned"), "", 409)
			owner.call("/guild/job", fmt.Sprintf(`{"id":%q,"action":"approve"}`, dawn["id"]), "", 409)
			unchanged()

			body := payload("action", tc.action)
			first := owner.call("/guild/hire", body, "", 200)
			if job, _ := first["jobId"].(string); job == "" || first["state"] != tc.state {
				t.Fatalf("incorrect hiring receipt: %v", first)
			}
			// A lost response and a gateway restart must not create another agent or assignment.
			s.Close()
			s = fixtureGateway(t, data)
			owner.s = s
			again := owner.call("/guild/hire", body, "", 200)
			if again["state"] != first["state"] || again["jobId"] != first["jobId"] || again["resourceId"] != first["resourceId"] {
				t.Fatal("replaying the same choice changed its receipt")
			}
			after := me()
			history := after["answeredDecisions"].([]any)
			if len(after["decisions"].([]any)) != 0 || len(history) != 1 || history[0].(map[string]any)["answer"] != tc.answer {
				t.Fatal("expected a single answered hiring decision")
			}
			if tc.action == "decline" {
				unchanged()
				return
			}
			id, _ := first["resourceId"].(string)
			list := resources()
			if id == "" || id == "dawn" || len(list) != initial+1 {
				t.Fatal("approval must add exactly one specialist")
			}
			var agent map[string]any
			for _, item := range list {
				if r := item.(map[string]any); r["id"] == id {
					agent = r
				}
			}
			if agent["kind"] != "agent" || agent["name"] != hire["name"] || agent["role"] != hire["role"] || agent["userId"] != "" || agent["archived"] != false {
				t.Fatal("approved specialist is missing or differs from the proposal")
			}
			r := record()
			if !reflect.DeepEqual(r["assignees"], []any{id}) || r["status"] != saved["status"] {
				t.Fatal("approval did not hand the open task to the approved specialist")
			}
			next := claim(200)
			var prompt struct{ Agent, Role string }
			if next["id"] == dawn["id"] || next["kind"] != "task" || json.Unmarshal([]byte(next["prompt"].(string)), &prompt) != nil ||
				prompt.Agent != hire["name"] || prompt.Role != hire["role"] {
				t.Fatal("the owner's worker did not receive the specialist assignment")
			}
			owner.event(next, token, `"type":"result","outcome":"complete","text":"Keyboard checks complete."`, 200)
			claim(204)
		})
	}
}
