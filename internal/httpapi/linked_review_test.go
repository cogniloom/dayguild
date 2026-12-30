package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/cogniloom/dayguild/internal/core"
)

func TestMCPLinkedReview(t *testing.T) {
	s, token := fixture(t)
	s.Service.SecurityKey = make([]byte, 32)
	call := func(op string, input any) map[string]any {
		t.Helper()
		result := sharedMCP(t, s, token, op, input)
		if result["isError"] != false {
			t.Fatalf("%s failed: %v", op, result["structuredContent"])
		}
		return result["structuredContent"].(map[string]any)["data"].(map[string]any)
	}
	type detail struct {
		Record   core.Computed
		Activity []core.Audit
		Comments []core.Comment
	}
	get := func(id string) detail {
		t.Helper()
		body, err := json.Marshal(call("records.get", map[string]string{"id": id}))
		if err != nil {
			t.Fatal(err)
		}
		var d detail
		if err := json.Unmarshal(body, &d); err != nil {
			t.Fatal(err)
		}
		if d.Record.ID != id {
			t.Fatalf("read back %q instead of %q", d.Record.ID, id)
		}
		return d
	}
	call("workspace.get", map[string]any{})
	base := call("bases.create", map[string]string{"name": "Design", "kind": "project", "prefix": "DES"})["id"].(string)
	parent := call("records.save", core.Record{
		BaseID: base, Kind: "task", Status: "backlog", Priority: "high",
		Title: "Implement responsive labels", Description: "Keep measurements and units together.",
	})["id"].(string)
	before := get(parent)
	checkParent := func() {
		t.Helper()
		after := get(parent)
		// The derived completion rolls up from the child. The persisted task and its history must not change.
		if after.Record.ChildCount != 1 || !reflect.DeepEqual(before.Record.Record, after.Record.Record) ||
			!reflect.DeepEqual(before.Activity, after.Activity) || !reflect.DeepEqual(before.Comments, after.Comments) {
			t.Fatal("review changed the technical task, its links or its history")
		}
	}

	// Standalone storage supports binary revisions. Hosted projects can still read historical revisions.
	asset := call("assets.save", map[string]any{"baseId": base, "version": 0, "recordId": parent,
		"payload": map[string]string{"title": "Label preview", "kind": "file"}})
	const pixel = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	const image = "data:image/png;base64," + pixel
	revision := call("assets.revise", map[string]any{"baseId": base, "recordId": parent, "parentId": asset["id"],
		"version": asset["version"], "payload": map[string]any{}, "content": image})["id"].(string)
	download := "/api/v1/assets/download?id=" + revision
	evidence := "Check phone readability.\n![Example](/assets/dawn-guide.webp)\n![Label with units](" + download +
		")\n[Reference](https://example.invalid/spec)\nNeither option publishes the site."
	const choice = "Request changes — Enlarge the units before review."
	question := evidence + "\nA. Accept — Keep the current label.\nB. " + choice
	child := call("records.save", core.Record{
		BaseID: base, ParentID: parent, Kind: "decision", Status: "review", Priority: "normal",
		Title: "Can you read the units?", Description: question,
	})["id"].(string)
	pending := get(child).Record.Record
	if pending.Kind != "decision" || pending.ParentID != parent || pending.Description != question {
		t.Fatal("linked question or evidence changed in transit")
	}
	checkParent()

	answer := pending
	answer.Description = "Decision recorded\n" + choice + "\nKeep each unit beside its value.\n\n" + evidence
	call("records.save", answer)
	answered := get(child)
	if answered.Record.Version != pending.Version+1 || answered.Record.ParentID != parent ||
		answered.Record.Description != answer.Description || answered.Record.Status != "review" {
		t.Fatal("answer was lost, detached or closed without approval")
	}
	var edits []core.Audit
	for _, event := range answered.Activity {
		if event.Action == "record.updated" {
			edits = append(edits, event)
		}
	}
	if len(edits) != 1 || edits[0].ActorID != "admin" || edits[0].EntityID != child {
		t.Fatal("answer missing authenticated audit attribution")
	}
	stale := pending
	stale.Description = "Decision recorded\nAccept\n\n" + evidence
	rejected := sharedMCP(t, s, token, "records.save", stale)
	if rejected["isError"] != true || rejected["structuredContent"].(map[string]any)["status"] != float64(409) {
		t.Fatal("stale answer did not return an MCP conflict")
	}
	if !reflect.DeepEqual(get(child), answered) {
		t.Fatal("stale reply changed the saved answer or its history")
	}
	checkParent()

	closeReview := answered.Record.Record
	closeReview.Status, closeReview.Progress = "done", 100
	call("records.save", closeReview)
	closed := get(child)
	if closed.Record.Version != answered.Record.Version+1 || closed.Record.Status != "done" || closed.Record.Progress != 100 ||
		closed.Record.Description != answer.Description || closed.Record.ParentID != parent {
		t.Fatal("closure did not preserve answer, evidence and parent")
	}
	found := false
	for _, event := range closed.Activity {
		found = found || reflect.DeepEqual(event, edits[0])
	}
	if !found {
		t.Fatal("closing the review removed the original answer attribution")
	}
	checkParent()

	// The reference stays visible on the decision. Reading the actual file requires current permission.
	auth := map[string]string{"Authorization": "Bearer " + token}
	id := map[string]string{"id": revision}
	proof := call("assets.get", id)
	if proof["content"] != image || proof["recordId"] != parent || proof["baseId"] != base {
		t.Fatal("incorrect asset revision")
	}
	w := request(s, "GET", download, nil, auth)
	if w.Code != 200 || base64.StdEncoding.EncodeToString(w.Body.Bytes()) != pixel || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("authorized attachment read failed")
	}
	policy := call("iam.get", map[string]any{})["policy"].(map[string]any)
	policy["rules"] = []core.AccessRule{{ID: "deny-file", Name: "Restrict proof", Effect: "deny",
		Actions: []string{"documents.read"}, BaseID: base}}
	call("iam.save", policy)
	if get(child).Record.Description != answer.Description {
		t.Fatal("file restriction changed the decision")
	}
	denied := sharedMCP(t, s, token, "assets.get", id)
	body, err := json.Marshal(denied)
	if err != nil || denied["isError"] != true || denied["structuredContent"].(map[string]any)["status"] != float64(404) ||
		bytes.Contains(body, []byte(pixel)) {
		t.Fatal("MCP disclosed restricted evidence")
	}
	if w := request(s, "GET", download, nil, auth); w.Code != 404 || bytes.Contains(w.Body.Bytes(), []byte("\x89PNG")) {
		t.Fatal("download disclosed restricted evidence")
	}
}
