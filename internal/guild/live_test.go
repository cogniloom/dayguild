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

func TestLiveDecisions(t *testing.T) {
	for _, scenario := range []string{"choice", "open", "fixed", "task", "uncertain", "no-ack"} {
		t.Run(scenario, func(t *testing.T) {
			s := fixtureGateway(t, t.TempDir())
			defer s.Close()
			a := memberFixture(t, s, "a", "")
			token := a.link()
			if scenario == "task" {
				a.call("/guild/config", `{"background":true}`, "", 200)
				for step, value := range []string{"Studio", "Plan", "Festival", "Summer", "Dawn only", "Scheduled", "confirm"} {
					a.call("/guild/setup", fmt.Sprintf(`{"step":%d,"answer":%q}`, step, value), "", 200)
				}
				var project string
				for _, item := range a.call("/api/v1/bootstrap", "", "", 200)["bases"].([]any) {
					base := item.(map[string]any)
					if base["kind"] == "project" {
						project = base["id"].(string)
					}
				}
				a.call("/api/v1/commands/records.save", fmt.Sprintf(`{"baseId":%q,"title":"Write schedule","priority":"normal","status":"backlog","kind":"task","assignees":["dawn"]}`, project), "", 200)
			} else {
				a.call("/guild/chat", `{"text":"Write schedule"}`, "", 200)
			}
			claim := func(code int) map[string]any { return a.call("/guild/worker/claim", `{"mode":"byos"}`, token, code) }
			me := func() map[string]any { return a.call("/guild/me", "", "", 200) }
			j := claim(200)
			poll := func(code int) map[string]any {
				return a.call("/guild/worker/live", fmt.Sprintf(`{"id":%q,"lease":%q}`, j["id"], j["lease"]), token, code)
			}
			progress := fmt.Sprintf(`"type":"progress","interactive":true,"threadId":"native-thread","turnId":"native-turn","question":{"requestId":"date","questions":[{"id":"day","question":"Which day?","options":[{"label":"Friday"}],"isOther":%t},{"id":"venue","question":"Where?"}]}`, scenario == "open")
			value := "Friday\n\nAfter sunset"
			if scenario == "choice" {
				value = "Friday"
			}
			if scenario == "task" {
				value = "Saturday"
				progress = strings.Replace(progress, "Which day?", `Tried: Checked shared calendar.\nOnly you: Your availability is private.\nQuestion: Which day?`, 1)
				progress = strings.Replace(progress, "Where?", `Tried: Compared venue quotes.\nOnly you: Booking requires your consent.\nQuestion: Where?`, 1)
			}
			a.event(j, token, progress, 200)
			ref := me()["jobs"].([]any)[0].(map[string]any)["turnRef"]
			input := fmt.Sprintf(`{"id":%q,"turnRef":%q,"kind":"decision","requestId":"date","answers":{"venue":["Main hall"],"day":[%q]}}`, j["id"], ref, value)
			a.call("/guild/live", strings.Replace(input, `"date"`, `"old"`, 1), "", 409)
			a.call("/guild/live", strings.Replace(input, `"Main hall"`, `"A","B"`, 1), "", 400)
			a.call("/guild/live", strings.Replace(input, "Main hall", strings.Repeat("X", 2049), 1), "", 400)
			a.call("/guild/live", input, "", 200)
			a.call("/guild/live", input, "", 409)
			waiting := me()["answeredDecisions"].([]any)
			if len(waiting) != 1 || waiting[0].(map[string]any)["followupState"] != "awaiting_runner" {
				t.Fatal("missing confirmation status before acknowledgement")
			}
			cmd := poll(200)
			claim(204)
			history := func() map[string]any {
				answers := me()["answeredDecisions"].([]any)
				if len(answers) != 1 {
					t.Fatalf("expected one reply, got %d", len(answers))
				}
				decision := answers[0].(map[string]any)
				if scenario == "task" && (!strings.Contains(fmt.Sprint(decision["context"]), "availability is private") || !strings.Contains(fmt.Sprint(decision["context"]), "Booking requires your consent")) {
					t.Fatal("lost member-only reasons from the live receipt")
				}
				if decision["answer"] != "1. "+value+"\n2. Main hall" || decision["question"] != "1. Which day?\n2. Where?" {
					t.Fatal("missing or reordered reply", decision)
				}
				return decision
			}
			if scenario == "choice" || scenario == "open" {
				if cmd["kind"] != "answer" || cmd["answers"].(map[string]any)["day"].([]any)[0] != value {
					t.Fatal("answer changed")
				}
				ack := fmt.Sprintf(`"type":"progress","interactive":true,"ack":%q`, cmd["id"])
				a.event(j, token, ack, 200)
				a.event(j, token, ack, 200)
				if history()["followupId"] != j["id"] {
					t.Fatal("answer took a different turn")
				}
				poll(204)
				return
			}
			if cmd["kind"] != "interrupt" || cmd["answers"] != nil {
				t.Fatal("sent invalid choice to a fixed-choice worker")
			}
			if scenario != "no-ack" {
				a.event(j, token, progress+fmt.Sprintf(`,"ack":%q`, cmd["id"]), 200)
				poll(204)
				claim(204)
			}
			terminal := `"type":"error","error":"Codex turn interrupted or failed. Check usage and retry explicitly","uncertain":true,"activity":{"status":"interrupted"}`
			if scenario == "uncertain" {
				terminal = `"type":"error","error":"Connection lost","uncertain":true,"activity":{"status":"interrupted"}`
			}
			a.event(j, token, terminal, 200)
			a.event(j, token, terminal, 409)
			poll(409)
			d := history()
			if scenario == "uncertain" || scenario == "no-ack" {
				if d["followupState"] != "uncertain" {
					t.Fatal("missing uncertainty")
				}
				claim(204)
				return
			}
			next := claim(200)
			if next["id"] == j["id"] || d["followupId"] != next["id"] || next["kind"] != j["kind"] {
				t.Fatal("wrong follow-up")
			}
			for _, text := range []string{"Write schedule", "Which day?", strings.Split(value, "\n")[0], "Main hall"} {
				if !strings.Contains(next["prompt"].(string), text) {
					t.Fatalf("follow-up missing %s", text)
				}
			}
			if scenario == "task" && !strings.Contains(next["prompt"].(string), "Booking requires your consent") {
				t.Fatal("lost scope of the second answer")
			}
			claim(204)
		})
	}
}

func TestLiveAnsweredQuestionCannotReopen(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	a := memberFixture(t, s, "a", "")
	token := a.link()
	a.call("/guild/chat", `{"text":"Plan an event"}`, "", 200)
	j := a.call("/guild/worker/claim", `{"mode":"byos"}`, token, 200)
	me := func() map[string]any { return a.call("/guild/me", "", "", 200) }
	current := func() map[string]any { return me()["jobs"].([]any)[0].(map[string]any) }
	const progress = `"type":"progress","interactive":true,"threadId":"t","turnId":"u"`
	const day = progress + `,"question":{"requestId":"date","questions":[{"id":"day","question":"Which day?"}]}`
	const place = progress + `,"question":{"requestId":"place","questions":[{"id":"venue","question":"Where?"}]}`
	a.event(j, token, day, 200)
	reply := fmt.Sprintf(`{"id":%q,"turnRef":%q,"kind":"decision","requestId":"date","answers":{"day":["Friday"]}}`, j["id"], current()["turnRef"])
	a.call("/guild/live", reply, "", 200)
	poll := fmt.Sprintf(`{"id":%q,"lease":%q}`, j["id"], j["lease"])
	cmd := a.call("/guild/worker/live", poll, token, 200)
	ack := fmt.Sprintf(`,"ack":%q`, cmd["id"])
	// An ACK can arrive with the last waiting snapshot. Later progress
	// can repeat it, even after the next request has been displayed.
	for _, event := range []string{day + ack, day} {
		a.event(j, token, event, 200)
		if current()["question"] != nil {
			t.Fatal("answered question reopened")
		}
	}
	a.call("/guild/live", reply, "", 409)
	a.event(j, token, place, 200)
	for _, event := range []string{day, progress + ack} {
		a.event(j, token, event, 200)
		q, _ := current()["question"].(map[string]any)
		if q["requestId"] != "place" {
			t.Fatal("stale delivery displaced a newer question")
		}
	}
	view := me()
	if len(view["answeredDecisions"].([]any)) != 1 {
		t.Fatal("duplicated receipt")
	}
	if current()["followup"] != true || strings.Contains(fmt.Sprint(view["notifications"]), "Codex has a question") {
		t.Fatal("live follow-up opened another inbox alert")
	}
	a.call("/guild/worker/live", poll, token, 204)

	// A later turn can legitimately reuse the runner's local request ID.
	a.call("/guild/job", fmt.Sprintf(`{"id":%q,"action":"cancel"}`, j["id"]), "", 200)
	a.call("/guild/job", fmt.Sprintf(`{"id":%q,"action":"retry"}`, j["id"]), "", 200)
	later := a.call("/guild/worker/claim", `{"mode":"byos"}`, token, 200)
	a.event(later, token, day, 200)
	if current()["question"] == nil {
		t.Fatal("suppressed a question on another turn")
	}
	a.call("/guild/live", reply, "", 409)
}
