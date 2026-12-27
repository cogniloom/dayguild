package core

import (
	"encoding/json"
	"testing"
)

func TestAgentRetryConsumesVersion(t *testing.T) {
	s, id := dispatchFixture(t)
	var request json.RawMessage
	if err := s.Store.Write(admin, func(tx *Tx) error {
		i, err := sharedGet(tx, id)
		if err != nil {
			return err
		}
		d := runPayload(i)
		d.State, d.InputDigest, d.Error = "failed", runDigest("input"), "past result"
		d.Operations = []SharedOperation{{Op: "documents.save"}}
		if err = runPut(tx, i, d); err != nil {
			return err
		}
		request = mustRunJSON(SharedVersionInput{ID: id, Version: i.Version})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	reviewer := admin
	reviewer.SessionID = "test-browser"
	retry, err := s.AgentRunCommand(reviewer, "agentRuns.retry", request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.AgentRunCommand(reviewer, "agentRuns.retry", request); StatusOf(err) != 409 {
		t.Fatalf("replayed retry: %v", err)
	}
	if err = s.Store.Read(func(tx *Tx) error {
		item, err := sharedGet(tx, retry.(SharedView).ID)
		if err != nil {
			return err
		}
		d := runPayload(item)
		if d.State != "queued" || d.Error != "" || len(d.Operations) != 0 || d.Proof != proofOf(reviewer) {
			t.Error("retry retained prior attempt state")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if job, err := s.ClaimAgentRun(); err != nil || job == nil || job.Input != "input" {
		t.Fatal("retry lost original input", err)
	}
	if next, err := s.ClaimAgentRun(); err != nil || next != nil {
		t.Fatal("duplicate retry", err)
	}
}

func TestRunOperationsExact(t *testing.T) {
	a := []SharedOperation{{Op: "records.schedule", Input: json.RawMessage(`{"id":"a"}`)}}
	b := []SharedOperation{{Op: "records.schedule", Input: json.RawMessage(`{"id":"b"}`)}}
	if !sameRunOperations(a, a) || sameRunOperations(a, b) {
		t.Fatal("operation evidence mismatch")
	}
}
func TestRunApprovalStrictInput(t *testing.T) {
	if _, e := input[agentReviewInput](json.RawMessage(`{"id":"x","unknown":1}`)); e == nil {
		t.Fatal("unknown field accepted")
	}
}

func TestReconciliationRequiresExactVerifiedEvidence(t *testing.T) {
	d := runData{State: "uncertain", AttemptID: "attempt"}
	a := agentReconcileInput{AttemptID: "attempt", Outcome: "confirmed_failure", Evidence: "Provider confirms request failed"}
	if e := validateRunReconciliation(a, d); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []agentReconcileInput{{AttemptID: "old", Outcome: a.Outcome, Evidence: a.Evidence}, {AttemptID: a.AttemptID, Outcome: a.Outcome}, {AttemptID: a.AttemptID, Outcome: "retry", Evidence: a.Evidence}, {AttemptID: a.AttemptID, Outcome: "confirmed_completion", Evidence: a.Evidence}} {
		if validateRunReconciliation(bad, d) == nil {
			t.Fatal("invalid reconciliation accepted")
		}
	}
	d.State = "running"
	if validateRunReconciliation(a, d) == nil {
		t.Fatal("running attempt reconciled")
	}
}

func TestReviewRejectsNonHumanAndPreservesState(t *testing.T) {
	s, b, _, _, _ := accessFixture(t)
	item := &SharedItem{BaseID: b.ID, Kind: "run", OwnerID: admin.ID, CreatedBy: admin.ID, Payload: mustRunJSON(runData{State: "uncertain", AttemptID: "attempt"})}
	if e := s.Store.Write(admin, func(tx *Tx) error { return tx.put(SharedEntityKind, item) }); e != nil {
		t.Fatal(e)
	}
	body := mustRunJSON(agentReconcileInput{ID: item.ID, Version: item.Version, AttemptID: "attempt", Outcome: "confirmed_failure", Evidence: "verified"})
	if _, e := s.reviewAgentRun(admin, "agentRuns.reconcile", body, nil); e == nil {
		t.Fatal("sessionless principal approved")
	}
	if e := s.Store.Read(func(tx *Tx) error {
		got, e := sharedGet(tx, item.ID)
		if e != nil {
			return e
		}
		if runPayload(got).State != "uncertain" || got.Version != item.Version {
			t.Fatal("failed authorization changed run")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}

func TestApprovalMultipleOperationsRollback(t *testing.T) {
	s, b := setup(t)
	first := rec(t, s, b, "first", 1)
	second := rec(t, s, b, "second", 1)
	operations := []SharedOperation{
		{Op: "records.schedule", Input: mustRunJSON(map[string]any{"id": first.ID, "version": first.Version, "start": "2026-12-16", "due": "2026-12-17"})},
		{Op: "records.schedule", Input: mustRunJSON(map[string]any{"id": second.ID, "version": second.Version + 1, "start": "2026-12-16", "due": "2026-12-17"})},
	}
	role := &SharedItem{BaseID: b.ID, Kind: "role", OwnerID: admin.ID, Payload: mustRunJSON(map[string]any{"allowedCommands": []string{"records.schedule"}})}
	item := &SharedItem{BaseID: b.ID, Kind: "run", OwnerID: admin.ID}
	if e := s.Store.Write(admin, func(tx *Tx) error {
		if e := tx.put(SharedEntityKind, role); e != nil {
			return e
		}
		return runPut(tx, item, runData{State: "awaiting_review", RoleID: role.ID, RoleVersion: role.Version, Initiator: admin, AttemptID: "attempt", InputDigest: "input", ResultDigest: "result", Operations: operations})
	}); e != nil {
		t.Fatal(e)
	}
	reviewer := admin
	reviewer.SessionID = "test-browser"
	_, e := s.reviewAgentRun(reviewer, "agentRuns.approve", mustRunJSON(agentReviewInput{ID: item.ID, Version: item.Version, AttemptID: "attempt", InputDigest: "input", ResultDigest: "result", Operations: operations}), nil)
	if e == nil || StatusOf(e) != 409 {
		t.Fatalf("expected target conflict, got %v", e)
	}
	if e = s.Store.Read(func(tx *Tx) error {
		got, e := get[Record](tx, "record", first.ID)
		if e != nil {
			return e
		}
		if got.Start != first.Start || got.Due != first.Due || got.Version != first.Version {
			t.Fatal("first operation escaped rollback")
		}
		run, e := sharedGet(tx, item.ID)
		if e != nil {
			return e
		}
		if run.Version != item.Version || runPayload(run).State != "awaiting_review" {
			t.Fatal("failed approval changed run")
		}
		if len(sharedList(tx, b.ID, "approval", item.ID)) != 0 {
			t.Fatal("failed approval persisted decision")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}

func TestApprovalCreatesTaskAndCreatesAndUpdatesDocuments(t *testing.T) {
	s, b := setup(t)
	existing := &Document{BaseID: b.ID, Title: "existing", Body: "old"}
	if e := s.Store.Write(admin, func(tx *Tx) error { return tx.put("document", existing) }); e != nil {
		t.Fatal(e)
	}
	operations := []SharedOperation{
		{Op: "records.save", Input: mustRunJSON(Record{BaseID: b.ID, Title: "new task", Kind: "task", Status: "backlog", Priority: "normal"})},
		{Op: "documents.save", Input: mustRunJSON(Document{BaseID: b.ID, Title: "new document", Body: "new"})},
		{Op: "documents.save", Input: mustRunJSON(Document{Meta: existing.Meta, BaseID: b.ID, Title: "existing", Body: "updated"})},
	}
	role := &SharedItem{BaseID: b.ID, Kind: "role", OwnerID: admin.ID, Payload: mustRunJSON(map[string]any{"allowedCommands": []string{"records.save", "documents.save"}})}
	item := &SharedItem{BaseID: b.ID, Kind: "run", OwnerID: admin.ID}
	if e := s.Store.Write(admin, func(tx *Tx) error {
		if e := tx.put(SharedEntityKind, role); e != nil {
			return e
		}
		return runPut(tx, item, runData{State: "awaiting_review", RoleID: role.ID, RoleVersion: role.Version, Initiator: admin, AttemptID: "attempt", InputDigest: "input", ResultDigest: "result", Operations: operations})
	}); e != nil {
		t.Fatal(e)
	}
	reviewer := admin
	reviewer.SessionID = "test-browser"
	if _, e := s.reviewAgentRun(reviewer, "agentRuns.approve", mustRunJSON(agentReviewInput{ID: item.ID, Version: item.Version, AttemptID: "attempt", InputDigest: "input", ResultDigest: "result", Operations: operations}), nil); e != nil {
		t.Fatal(e)
	}
	if e := s.Store.Read(func(tx *Tx) error {
		tasks := all[Record](tx, "record")
		if len(tasks) != 1 || tasks[0].Title != "new task" {
			t.Fatal("new task missing")
		}
		docs := all[Document](tx, "document")
		if len(docs) != 2 {
			t.Fatal("new document missing")
		}
		updated, e := get[Document](tx, "document", existing.ID)
		if e != nil {
			return e
		}
		if updated.Body != "updated" {
			t.Fatal("document update missing")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}

func TestRunOperationsEmptyNormalization(t *testing.T) {
	for _, wire := range []string{`{}`, `{"operations":null}`, `{"operations":[]}`} {
		var input agentReviewInput
		if e := json.Unmarshal([]byte(wire), &input); e != nil {
			t.Fatal(e)
		}
		if !sameRunOperations(input.Operations, []SharedOperation{}) || !sameRunOperations(input.Operations, nil) {
			t.Fatalf("empty evidence mismatch for %s", wire)
		}
		if sameRunOperations(input.Operations, []SharedOperation{{Op: "records.save"}}) {
			t.Fatal("nonempty proposal matched empty evidence")
		}
	}
}
