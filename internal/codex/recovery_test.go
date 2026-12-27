package codex

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testThread = "00000000-0000-0000-0000-aaaaaaaaaaaa"
const testTurn = "11111111-1111-1111-1111-111111111111"
const receiptStart = `{"type":"session_meta","payload":{"id":"` + testThread + `","originator":"dayguild"}}
{"type":"event_msg","payload":{"type":"task_started","turn_id":"` + testTurn + `"}}
{"type":"turn_context","payload":{"turn_id":"` + testTurn + `"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":"PRIVATE"}}
`
const receiptEnd = `{"type":"event_msg","payload":{"type":"task_complete","turn_id":"` + testTurn + `"}}
`
const receiptAbort = `{"type":"event_msg","payload":{"type":"turn_aborted","turn_id":"` + testTurn + `","reason":"interrupted"}}
`
const receiptCall = `{"type":"response_item","payload":{"type":"custom_tool_call","call_id":"call","name":"exec","status":"completed"}}
`
const receiptOutput = `{"type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"call","output":"failed to spawn code-mode host /private-path/Dayguild Connect/codex-code-mode-host: host executable was not found"}}
`

func TestLocalRecoveryReceipt(t *testing.T) {
	c := ReceiptCheck{ThreadID: testThread, TurnID: testTurn}
	good := receiptStart + receiptCall + receiptOutput + receiptEnd
	for _, tc := range []struct{ name, data, want string }{
		{"host", good, ReceiptMissingHost},
		{"windows", strings.Replace(good, "/codex-code-mode-host:", `\\codex-code-mode-host.exe:`, 1), ReceiptMissingHost},
		{"multiple", receiptStart + receiptCall + receiptOutput + strings.ReplaceAll(receiptCall+receiptOutput, `"call"`, `"other"`) + receiptEnd, ReceiptMissingHost},
		{"interrupted", receiptStart + receiptAbort, ReceiptAborted},
		{"tool then failure", receiptStart + `{"type":"response_item","payload":{"type":"function_call","name":"send"}}` + "\n" + receiptCall + receiptOutput + receiptEnd, ReceiptOther},
		{"uncertain call", receiptStart + receiptCall + receiptAbort, ReceiptOther},
		{"unmatched result", receiptStart + receiptOutput + receiptEnd, ReceiptOther},
		{"relative path", strings.Replace(good, "/private-path/", "relative/", 1), ReceiptOther},
		{"ignored text", strings.Replace(good, "failed to spawn", "invented error failed to spawn", 1), ReceiptOther},
		{"assistant answer", strings.Replace(receiptStart, "user", "assistant", 1) + receiptAbort, ReceiptOther},
		{"different owner", strings.Replace(good, "dayguild", "external", 1), ReceiptOther},
		{"different turn", strings.Replace(good, testTurn, "other", 1), ReceiptOther},
		{"replayed history", good + good, ReceiptOther},
		{"wrong tool", strings.Replace(good, `"exec"`, `"publish"`, 1), ReceiptOther},
		{"unknown event", receiptStart + `{"type":"event_msg","payload":{"type":"new_tool"}}` + "\n" + receiptAbort, ReceiptOther},
		{"malformed", receiptStart + "junk", ReceiptUnknown},
		{"incomplete", receiptStart + receiptCall + receiptOutput, ReceiptUnknown},
		{"normal block", receiptStart + receiptEnd, ReceiptOther},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := inspectReceipt(strings.NewReader(tc.data), c); got != tc.want {
				t.Fatalf("got %s want %s", got, tc.want)
			}
		})
	}
}

func TestReceiptWorkerTransport(t *testing.T) {
	state, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(state, "codex", "sessions", "2026", "12", "01")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "rollout-sample-"+testThread+".jsonl")
	if err := os.WriteFile(file, []byte(receiptStart+receiptCall+receiptOutput+receiptEnd), 0600); err != nil {
		t.Fatal(err)
	}
	c := ReceiptCheck{ID: "job", Version: 4, ThreadID: testThread, TurnID: testTurn}
	w := Worker{Mode: "byos", URL: "https://example.test", State: state, Executable: "stub", Token: "personal", Execution: Execution{Mode: "auto_review", Autonomy: true, Parallel: 4}}
	var requests int
	w.client = &http.Client{Transport: mockHTTP(func(req *http.Request) (*http.Response, error) {
		requests++
		if req.Header.Get("Authorization") != "Bearer personal" {
			t.Fatal("missing authentication")
		}
		switch req.URL.Path {
		case "/guild/worker/claim":
			if req.Header.Get("X-Dayguild-Recovery") != "ready" {
				t.Fatal("not negotiated")
			}
			b, _ := json.Marshal(object{"receiptChecks": []ReceiptCheck{c}})
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(b)))}, nil
		case "/guild/worker/recovery":
			b, _ := io.ReadAll(req.Body)
			var results []ReceiptResult
			if json.Unmarshal(b, &results) != nil || len(results) != 1 || results[0].ReceiptCheck != c || results[0].Verdict != ReceiptMissingHost || strings.Contains(string(b), "PRIVATE") || strings.Contains(string(b), "private-path") {
				t.Fatal("unsafe or incorrect report")
			}
			return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
		}
		t.Fatal("unexpected request")
		return nil, nil
	})}
	var j Job
	if err := w.post(context.Background(), "claim", object{"mode": "byos"}, &j); err != nil || j.ID != "" || requests != 2 {
		t.Fatal("receipt check became a run", err)
	}
	w.RuntimeReady = func() bool { return false }
	if w.recoveryMode() != "unavailable" || w.reportReceipts(context.Background(), []ReceiptCheck{c}) == nil {
		t.Fatal("broken runtime authorized recovery")
	}
	w.Execution.Autonomy = false
	if w.recoveryMode() != "" {
		t.Fatal("autonomy disabled")
	}
	if err := os.WriteFile(filepath.Join(dir, "rollout-duplicate-"+testThread+".jsonl"), []byte(receiptStart+receiptAbort), 0600); err != nil {
		t.Fatal(err)
	}
	if w.checkReceipt(c) != ReceiptUnknown {
		t.Fatal("ambiguous receipt accepted")
	}
	c.ThreadID = "../*"
	if w.checkReceipt(c) != ReceiptUnknown {
		t.Fatal("invalid ID accepted")
	}
}

func TestRecoveryRedeliversOnlyTerminalEvent(t *testing.T) {
	launches, posts := 0, 0
	var first string
	w := Worker{URL: "https://example.test", RuntimeReady: func() bool { launches++; return false }}
	w.client = &http.Client{Transport: mockHTTP(func(req *http.Request) (*http.Response, error) {
		posts++
		b, _ := io.ReadAll(req.Body)
		if first == "" {
			first = string(b)
		}
		var evt Event
		if json.Unmarshal(b, &evt) != nil || evt.ID != "task" || evt.Lease != "lease" || !evt.RuntimeFailure || evt.Uncertain || evt.Type != "error" || first != string(b) {
			t.Fatal("incorrect delivery")
		}
		status := 503
		if posts == 4 {
			status = 200
		}
		return &http.Response{StatusCode: status, Body: http.NoBody}, nil
	})}
	w.handle(context.Background(), Job{Kind: "task", ID: "task", Lease: "lease", RecoveryEnabled: true})
	if launches != 1 || posts != 4 {
		t.Fatal("lost receipt or repeated launch", launches, posts)
	}
}
