package core

import (
	"encoding/json"
	"github.com/cogniloom/dayguild/internal/integrations"
	"strings"
	"testing"
)

func TestSharedViewExcludesCiphertext(t *testing.T) {
	i := &SharedItem{Kind: "assetRevision", Private: "secret-ciphertext", Payload: json.RawMessage(`{"size":2}`)}
	b, e := json.Marshal(sharedView(i, ""))
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(string(b), "secret-ciphertext") || strings.Contains(string(b), "private") {
		t.Fatalf("ciphertext leaked: %s", b)
	}
}
func TestSharedCommandRejectsUnknownInput(t *testing.T) {
	s := &Service{}
	if _, e := s.SharedCommand(Principal{}, "brands.save", json.RawMessage(`{"unexpected":true}`)); e == nil {
		t.Fatal("unknown field accepted")
	}
}

func TestSharedRevisionBytes(t *testing.T) {
	b, m, e := sharedRevisionBytes("data:application/octet-stream;base64,AAEC")
	if e != nil || len(b) != 3 || b[2] != 2 || m != "application/octet-stream" {
		t.Fatalf("file decode %v %s %v", b, m, e)
	}
	if _, _, e = sharedRevisionBytes("data:text/plain;base64,!"); e == nil {
		t.Fatal("invalid base64 accepted")
	}
}

func TestSharedTodoistReconcileRejectsInvalidOutcome(t *testing.T) {
	s := &Service{}
	if _, e := s.ReconcileTodoistMapping(Principal{}, "id", 1, "", "uncertain"); e == nil {
		t.Fatal("uncertain is not a reconciliation decision")
	}
	if _, e := s.ReconcileTodoistMapping(Principal{}, "id", 1, "", "confirmed"); e == nil {
		t.Fatal("confirmed task ID required")
	}
}

func TestSharedInboxIncidentWorkflow(t *testing.T) {
	s, b, other, p, _ := accessFixture(t)
	s.SecurityKey = make([]byte, 32)
	first, e := s.PersistSharedIntake(p, b.ID, "connection", "nonce-a", integrations.IntakeEnvelope{Kind: "webhook", ExternalID: "report-a", Title: "Outage", Body: "Report body"})
	if e != nil {
		t.Fatal(e)
	}
	got, e := s.SharedCommand(p, "inbox.convert", mustJSON(map[string]any{"id": first.ID, "version": first.Version, "payload": map[string]any{"addComment": true}}))
	if e != nil {
		t.Fatal(e)
	}
	linked := got.(SharedView)
	if linked.RecordID == "" {
		t.Fatal("missing incident task")
	}
	if _, e = s.SharedCommand(p, "inbox.convert", mustJSON(map[string]any{"id": first.ID, "version": first.Version, "payload": map[string]any{"addComment": true}})); e != nil {
		t.Fatal("dedupe", e)
	}
	second, e := s.PersistSharedIntake(p, b.ID, "connection", "nonce-b", integrations.IntakeEnvelope{Kind: "webhook", ExternalID: "report-b", Title: "Related outage"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.SharedCommand(p, "inbox.convert", mustJSON(map[string]any{"id": second.ID, "version": second.Version, "recordId": linked.RecordID})); e != nil {
		t.Fatal(e)
	}
	if _, e = s.SharedCommand(p, "inbox.resolve", mustJSON(map[string]any{"id": linked.ID, "version": linked.Version, "recordId": linked.RecordID, "payload": map[string]any{"evidence": "Fixed error, deployment 42", "recoveryCheck": "Health check passes"}})); e != nil {
		t.Fatal(e)
	}
	e = s.Store.ReadAs(p, func(tx *Tx) error {
		count := 0
		for _, c := range all[Comment](tx, "comment") {
			if c.RecordID == linked.RecordID {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("duplicate comments: %d", count)
		}
		for _, i := range sharedList(tx, b.ID, "inbox", "") {
			var m map[string]any
			_ = json.Unmarshal(i.Payload, &m)
			if m["state"] != "resolved" {
				t.Fatal("report unresolved")
			}
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	hidden := rec(t, s, other, "Private incident", 1)
	third, e := s.PersistSharedIntake(p, b.ID, "connection", "nonce-c", integrations.IntakeEnvelope{Kind: "webhook", ExternalID: "report-c", Title: "Report"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.SharedCommand(p, "inbox.convert", mustJSON(map[string]any{"id": third.ID, "version": third.Version, "recordId": hidden.ID})); e == nil {
		t.Fatal("cross-base incident accepted")
	}
}

func TestSharedViewRunRedactsPrincipalProof(t *testing.T) {
	item := &SharedItem{Kind: "run", OwnerID: "owner", Payload: json.RawMessage(`{"state":"awaiting_review","attemptId":"attempt","costMicros":-1,"principalProof":{"TokenID":"private-token","SessionID":"private-session"},"initiator":{"id":"owner","email":"private-email","role":"admin"}}`)}
	view := sharedView(item, "")
	wire, e := json.Marshal(view)
	if e != nil {
		t.Fatal(e)
	}
	for _, secret := range []string{"principalProof", "initiator", "private-token", "private-session", "private-email"} {
		if strings.Contains(string(wire), secret) {
			t.Fatalf("leaked %s", secret)
		}
	}
	var payload map[string]any
	_ = json.Unmarshal(view.Payload, &payload)
	if payload["state"] != "awaiting_review" || payload["attemptId"] != "attempt" || payload["costMicros"] != float64(-1) || view.OwnerID != "owner" {
		t.Fatal("public run metadata lost")
	}
	if !strings.Contains(string(item.Payload), "principalProof") {
		t.Fatal("projection mutated durable proof")
	}
}
