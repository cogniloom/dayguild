package guild

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestLiveHandoffEscalation(t *testing.T) {
	const progress = `"type":"progress","interactive":true,"threadId":"first-thread","turnId":"first-turn"`
	const request = progress + `,"text":"Waiting for your answer","activity":{"status":"waitingForInput"},"question":{"requestId":"coordination","questions":[{"id":"route","question":"Do you approve the proposed handoff?","options":[{"label":"Approve handoff"},{"label":"Keep assignment"}]}]}`
	for _, scenario := range []string{"confirmed", "no-ack", "lost", "chat"} {
		t.Run(scenario, func(t *testing.T) {
			s := fixtureGateway(t, t.TempDir())
			defer s.Close()
			a := memberFixture(t, s, "a", "")
			token := a.link()
			a.call("/guild/config", `{"background":true}`, "", 200)
			claim := func(code int) map[string]any {
				return a.call("/guild/worker/claim", `{"mode":"byos"}`, token, code)
			}
			me := func() map[string]any { return a.call("/guild/me", "", "", 200) }
			var saved map[string]any
			if scenario == "chat" {
				a.call("/guild/chat", `{"text":"Discuss a handoff with me"}`, "", 200)
			} else {
				for step, value := range []string{"Studio", "Plan", "Festival", "Summer", "Writer", "Scheduled", "confirm"} {
					a.call("/guild/setup", fmt.Sprintf(`{"step":%d,"answer":%q}`, step, value), "", 200)
				}
				boot := a.call("/api/v1/bootstrap", "", "", 200)
				var project, writer string
				for _, item := range boot["bases"].([]any) {
					if base := item.(map[string]any); base["kind"] == "project" {
						project = base["id"].(string)
					}
				}
				for _, item := range boot["resources"].([]any) {
					if resource := item.(map[string]any); resource["name"] == "Writer" {
						writer = resource["id"].(string)
					}
				}
				saved = a.call("/api/v1/commands/records.save", fmt.Sprintf(`{"baseId":%q,"title":"Verify delivery","kind":"task","status":"backlog","priority":"normal","assignees":[%q]}`, project, writer), "", 200)
				// Exclude setup notices, then check delivery independently of
				// GuildView, which can hide a stored decision notification.
				a.call("/guild/read", "{}", "", 200)
				a.call("/guild/preferences", `{"emailEnabled":true}`, "", 200)
			}
			j := claim(200)
			poll := func(code int) map[string]any {
				return a.call("/guild/worker/live", fmt.Sprintf(`{"id":%q,"lease":%q}`, j["id"], j["lease"]), token, code)
			}
			a.event(j, token, progress, 200)
			before := me()
			ref := before["jobs"].([]any)[0].(map[string]any)["turnRef"]
			reply := fmt.Sprintf(`{"id":%q,"turnRef":%q,"kind":"decision","requestId":"coordination","answers":{"route":["Approve handoff"]}}`, j["id"], ref)
			a.event(j, token, request, 200)
			if scenario == "chat" {
				if me()["jobs"].([]any)[0].(map[string]any)["question"] == nil {
					t.Fatal("member-initiated conversation lost its question")
				}
				poll(204)
				a.call("/guild/live", reply, "", 200)
				if poll(200)["kind"] != "answer" {
					t.Fatal("chat reply was redirected")
				}
				return
			}

			quiet := func() map[string]any {
				t.Helper()
				view := me()
				for _, key := range []string{"decisions", "decisionFollowups", "answeredDecisions"} {
					if len(view[key].([]any)) != 0 {
						t.Fatalf("internal coordination appeared in %s", key)
					}
				}
				for _, item := range view["jobs"].([]any) {
					job := item.(map[string]any)
					if job["question"] != nil || job["text"] == "Waiting for your answer" {
						t.Fatal("internal question presented to member")
					}
				}
				return view
			}
			if !reflect.DeepEqual(before["notifications"], quiet()["notifications"]) {
				t.Fatal("notified member about internal coordination")
			}
			instance, release, err := s.acquire(a.p.TenantID)
			if err != nil {
				t.Fatal(err)
			}
			notice, err := instance.svc.NextNotice()
			release()
			if err != nil || notice != nil {
				t.Fatalf("unexpected notification delivery %v, error %v", notice, err)
			}
			a.call("/guild/live", reply, "", 409)
			cmd := poll(200)
			if cmd["kind"] != "interrupt" || cmd["answers"] != nil || cmd["id"] == nil {
				t.Fatal("expected an interrupt without a fabricated answer")
			}
			a.event(j, token, request, 200)
			if poll(200)["id"] != cmd["id"] {
				t.Fatal("repeated snapshot replaced pending interrupt")
			}
			if scenario != "no-ack" {
				a.event(j, token, request+fmt.Sprintf(`,"ack":%q`, cmd["id"]), 200)
				a.event(j, token, request, 200)
				poll(204)
				quiet()
			}
			claim(204)
			terminal := `"type":"error","error":"Codex turn interrupted or failed. Check usage and retry explicitly","uncertain":true,"activity":{"status":"interrupted"}`
			if scenario == "lost" {
				terminal = `"type":"error","error":"Connection lost","uncertain":true,"activity":{"status":"interrupted"}`
			}
			a.event(j, token, terminal, 200)
			a.event(j, token, terminal, 409)
			poll(409)
			after := quiet()
			current := a.call("/api/v1/commands/records.get", fmt.Sprintf(`{"id":%q}`, saved["id"]), "", 200)["record"].(map[string]any)
			if current["version"] != saved["version"] || !reflect.DeepEqual(current["assignees"], saved["assignees"]) {
				t.Fatal("internal interruption changed the assignment")
			}
			if scenario != "confirmed" {
				if after["jobs"].([]any)[0].(map[string]any)["state"] != "uncertain" {
					t.Fatal("unconfirmed stop must remain uncertain")
				}
				claim(204)
				return
			}
			next := claim(200)
			prompt := next["prompt"].(string)
			if next["kind"] != "task" || next["lease"] == j["lease"] || next["threadId"] != "" || !strings.Contains(prompt, "Verify delivery") ||
				strings.Contains(prompt, "recordedDecisionsNewestFirst") || strings.Contains(prompt, "Member reply") {
				t.Fatal("expected a fresh turn on the same task without a member answer")
			}
			// A second refusal to coordinate must not create a retry loop,
			// even if the runner reuses its local request ID.
			j = next
			a.event(j, token, request, 200)
			stop := poll(200)
			if stop["kind"] != "interrupt" || stop["id"] == cmd["id"] || stop["answers"] != nil {
				t.Fatal("second interruption was not scoped to the new turn")
			}
			a.event(j, token, progress+fmt.Sprintf(`,"ack":%q`, stop["id"]), 200)
			a.event(j, token, terminal, 200)
			claim(204)
			if quiet()["jobs"].([]any)[0].(map[string]any)["state"] != "blocked" {
				t.Fatal("repeated question should remain on the task")
			}
		})
	}
}
