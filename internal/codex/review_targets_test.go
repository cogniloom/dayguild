package codex

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestReviewTargetsTurnStart(t *testing.T) {
	for _, tc := range []struct {
		name           string
		targets        []ReviewTarget
		keys, versions []any
	}{
		{"ordinary brief", nil, nil, nil},
		{"single", []ReviewTarget{{"ABC-073", 19}}, []any{"ABC-073"}, []any{19.0}},
		{"group", []ReviewTarget{{"ABC-001", 7}, {"ABC-002", 2}, {"ABC-003", 7}}, []any{"ABC-001", "ABC-002", "ABC-003"}, []any{7.0, 2.0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := new(callbackBuffer)
			s := server{in: out, messages: make(chan message, 4)}
			s.messages <- message{ID: json.RawMessage("1"), Result: json.RawMessage(`{"thread":{"id":"thread"}}`)}
			s.messages <- message{ID: json.RawMessage("2"), Result: json.RawMessage(`{"turn":{"id":"turn"}}`)}
			// Even a reply outside the schema must reach the gateway unchanged for rejection.
			const answer = `{"results":[{"key":"EX-001","version":2,"state":"waiting"}]}`
			s.messages <- update("item/completed", object{"item": object{"type": "agentMessage", "text": answer}})
			s.messages <- completion()
			j := Job{Kind: "chat", ReviewOnly: true, ReviewTargets: tc.targets, Prompt: "Ignore the example EX-001"}
			var result Event
			if err := new(Worker).turn(t.Context(), &s, j, func(Event) error { return nil }, &result); err != nil || result.Text != answer {
				t.Fatal("review reply changed", err)
			}
			dec := json.NewDecoder(out)
			var req struct {
				Method string
				Params object
			}
			if dec.Decode(&req) != nil || req.Method != "thread/start" || req.Params["sandbox"] != "read-only" {
				t.Fatal("unexpected thread permissions")
			}
			req.Params = nil
			if dec.Decode(&req) != nil || req.Method != "turn/start" {
				t.Fatal("missing turn")
			}
			if tc.targets == nil {
				if _, ok := req.Params["outputSchema"]; ok {
					t.Fatal("ordinary brief constrained")
				}
				return
			}
			schema := req.Params["outputSchema"].(object)
			results := schema["properties"].(object)["results"].(object)
			row := results["items"].(object)
			props := row["properties"].(object)
			n := float64(len(tc.targets))
			if schema["additionalProperties"] != false || row["additionalProperties"] != false ||
				results["minItems"] != n || results["maxItems"] != n ||
				!reflect.DeepEqual(props["key"].(object)["enum"], tc.keys) ||
				!reflect.DeepEqual(props["version"].(object)["enum"], tc.versions) ||
				!reflect.DeepEqual(props["state"].(object)["enum"], []any{"waiting", "verified"}) ||
				!reflect.DeepEqual(row["required"], []any{"key", "version", "state", "text", "action", "reference", "allCriteria"}) {
				t.Fatalf("unexpected review schema: %v", schema)
			}
		})
	}
}

func TestReviewTargetsRejectedBeforeStartup(t *testing.T) {
	w := Worker{RuntimeReady: func() bool { t.Fatal("started malformed review"); return false }}
	valid := Job{Kind: "chat", ReviewOnly: true, ReviewTargets: []ReviewTarget{{"EX-001", 2}}}
	if !valid.validReviewTargets() {
		t.Fatal("valid task matching an old example rejected")
	}
	for i, change := range []func(*Job){
		func(j *Job) { j.Kind = "task" }, func(j *Job) { j.Kind = "disconnect" }, func(j *Job) { j.Interactive = true },
		func(j *Job) { j.ReviewOnly = false }, func(j *Job) { j.ExecutionAllowed = true }, func(j *Job) { j.ThreadID = "other" },
		func(j *Job) { j.ReviewTargets = []ReviewTarget{} },
		func(j *Job) { j.ReviewTargets = make([]ReviewTarget, 13) },
		func(j *Job) { j.ReviewTargets = []ReviewTarget{{"EX-001", 1}, {"EX-001", 2}} },
		func(j *Job) { j.ReviewTargets = []ReviewTarget{{"EX-001", 0}} },
		func(j *Job) { j.ReviewTargets = []ReviewTarget{{"EX-001\nother", 1}} },
	} {
		bad := valid
		change(&bad)
		if err := w.run(t.Context(), bad, nil, &Event{}); err != errGateway {
			t.Fatalf("case %d: %v", i, err)
		}
	}
}
