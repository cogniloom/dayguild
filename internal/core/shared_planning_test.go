package core

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPlanningOperationInputStrict(t *testing.T) {
	_, err := input[SharedWriteInput](json.RawMessage(`{"baseId":"b","unexpected":true}`))
	if err == nil {
		t.Fatal("unknown field accepted")
	}
}
func TestPlanningRejectsUnsupportedOperation(t *testing.T) {
	if err := ApplySharedOperations(nil, Principal{}, []SharedOperation{{Op: "shell.execute"}}); err == nil {
		t.Fatal("unsupported operation accepted")
	}
}

func TestPlanningAtomicProposal(t *testing.T) {
	s, b := setup(t)
	s.SecurityKey = make([]byte, 32)
	r := rec(t, s, b, "Plan", 1)
	operation := func(due string) SharedOperation {
		raw, _ := json.Marshal(map[string]any{"id": r.ID, "version": r.Version, "start": "2026-12-15", "due": due})
		return SharedOperation{Op: "records.schedule", Input: raw}
	}
	raw, _ := json.Marshal(map[string]any{"baseId": b.ID, "revision": s.Store.Revision(), "operations": []SharedOperation{operation("2026-12-16")}})
	result, err := s.PlanningCommand(admin, "planning.preview", raw)
	if err != nil {
		t.Fatal(err)
	}
	proposal := result.(SharedView)
	var payload struct {
		Revision int64 `json:"revision"`
	}
	json.Unmarshal(proposal.Payload, &payload)
	apply, _ := json.Marshal(map[string]any{"id": proposal.ID, "version": proposal.Version, "revision": payload.Revision})
	if _, err = s.PlanningCommand(admin, "planning.apply", apply); err != nil {
		t.Fatal(err)
	}
	if _, err = s.PlanningCommand(admin, "planning.apply", apply); err == nil {
		t.Fatal("duplicate apply accepted")
	}
	s.Store.ReadAs(admin, func(tx *Tx) error {
		saved, e := get[Record](tx, "record", r.ID)
		if e != nil {
			return e
		}
		if saved.Due != "2026-12-16" {
			t.Fatal("schedule not applied")
		}
		return nil
	})
}

func TestScheduledSkillRunRestartDedup(t *testing.T) {
	s, b := setup(t)
	s.SecurityKey = make([]byte, 32)
	now := time.Now().UTC()
	role := &SharedItem{BaseID: b.ID, Kind: "role", OwnerID: admin.ID, CreatedBy: admin.ID, UpdatedBy: admin.ID, Payload: json.RawMessage(`{"name":"Writer","allowedCommands":[]}`)}
	conn := &SharedItem{BaseID: b.ID, Kind: "agentConnection", OwnerID: admin.ID, CreatedBy: admin.ID, UpdatedBy: admin.ID, Payload: json.RawMessage(`{"enabled":true}`)}
	if e := s.Store.Write(admin, func(tx *Tx) error {
		if e := tx.put(SharedEntityKind, role); e != nil {
			return e
		}
		return tx.put(SharedEntityKind, conn)
	}); e != nil {
		t.Fatal(e)
	}
	payload, _ := json.Marshal(map[string]any{"name": "Daily", "enabled": true, "schedule": map[string]any{"frequency": "daily", "timezone": "Europe/Zurich", "nextAt": now.Add(-time.Minute).Format(time.RFC3339)}, "execution": map[string]any{"enabled": true, "roleId": role.ID, "connectionId": conn.ID}})
	raw, _ := json.Marshal(SharedWriteInput{BaseID: b.ID, Payload: payload, Content: "private scheduled instructions"})
	if _, e := s.PlanningCommand(admin, "skills.save", raw); e != nil {
		t.Fatal(e)
	}
	if e := s.ScheduleSkills(now); e != nil {
		t.Fatal(e)
	}
	backup := filepath.Join(t.TempDir(), "reopened.db")
	if e := s.Store.Backup(backup); e != nil {
		t.Fatal(e)
	}
	reopened, e := NewStore(backup)
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	s.Store = reopened
	if e = s.ScheduleSkills(now); e != nil {
		t.Fatal(e)
	}
	if e = s.Store.ReadAs(admin, func(tx *Tx) error {
		runs := sharedList(tx, b.ID, "run", "")
		if len(runs) != 1 {
			t.Fatalf("got %d runs", len(runs))
		}
		if len(sharedList(tx, b.ID, "occurrence", "")) != 1 {
			t.Fatal("duplicate occurrence")
		}
		body, e := s.sharedContent(runs[0])
		if e != nil {
			return e
		}
		if body != "private scheduled instructions" {
			t.Fatal("input not pinned")
		}
		if strings.Contains(string(runs[0].Payload), "private scheduled") {
			t.Fatal("input leaked")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	if e := s.Store.Write(admin, func(tx *Tx) error {
		u, e := get[User](tx, "user", admin.ID)
		if e != nil {
			return e
		}
		u.Disabled = true
		return tx.put("user", u)
	}); e != nil {
		t.Fatal(e)
	}
	if e := s.ScheduleSkills(now.Add(24 * time.Hour)); e != nil {
		t.Fatal(e)
	}
	if e := s.Store.Read(func(tx *Tx) error {
		if len(sharedList(tx, b.ID, "run", "")) != 1 {
			t.Fatal("revoked owner scheduled run")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}

}
func TestPlanningProposalOperationsEncrypted(t *testing.T) {
	s, b := setup(t)
	s.SecurityKey = make([]byte, 32)
	body, _ := json.Marshal(Document{BaseID: b.ID, Title: "Draft", Body: "sensitive draft body"})
	raw, _ := json.Marshal(map[string]any{"baseId": b.ID, "revision": s.Store.Revision(), "operations": []SharedOperation{{Op: "documents.save", Input: body}}})
	result, e := s.PlanningCommand(admin, "planning.preview", raw)
	if e != nil {
		t.Fatal(e)
	}
	view := result.(SharedView)
	if e = s.Store.ReadAs(admin, func(tx *Tx) error {
		i, e := sharedGet(tx, view.ID)
		if e != nil {
			return e
		}
		if strings.Contains(string(i.Payload), "sensitive draft") {
			t.Fatal("plaintext proposal")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	get, _ := json.Marshal(SharedGetInput{ID: view.ID})
	result, e = s.PlanningCommand(admin, "planning.get", get)
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(string(result.(SharedView).Payload), "sensitive draft body") {
		t.Fatal("authorized proposal omitted operations")
	}
}

func TestConversationRunCitationSurvivesLifecycle(t *testing.T) {
	s, b := setup(t)
	s.SecurityKey = make([]byte, 32)
	source := rec(t, s, b, "Question context", 1)
	run := &SharedItem{BaseID: b.ID, Kind: "run", OwnerID: admin.ID, CreatedBy: admin.ID, UpdatedBy: admin.ID}
	d := runData{State: "queued", Sources: []SharedSource{{BaseID: b.ID, Kind: "record", ID: source.ID, Version: source.Version}}}
	run.Payload = mustRunJSON(d)
	if e := s.Store.Write(admin, func(tx *Tx) error { return tx.put(SharedEntityKind, run) }); e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(SharedWriteInput{BaseID: b.ID, Payload: json.RawMessage(`{"title":"Task question"}`)})
	value, e := s.PlanningCommand(admin, "conversations.save", raw)
	if e != nil {
		t.Fatal(e)
	}
	conversation := value.(SharedView)
	payload, _ := json.Marshal(map[string]any{"citations": []SharedSource{{BaseID: b.ID, Kind: SharedEntityKind, ID: run.ID, Version: run.Version}}})
	raw, _ = json.Marshal(SharedWriteInput{BaseID: b.ID, ParentID: conversation.ID, Payload: payload, Content: "Answer awaiting review"})
	value, e = s.PlanningCommand(admin, "conversations.message", raw)
	if e != nil {
		t.Fatal(e)
	}
	message := value.(SharedView)
	if !strings.Contains(string(message.Payload), run.ID) || message.Content != "Answer awaiting review" {
		t.Fatal("save response lost citation or body")
	}
	for _, state := range []string{"awaiting_review", "succeeded"} {
		if e = s.Store.Write(admin, func(tx *Tx) error {
			i, e := sharedGet(tx, run.ID)
			if e != nil {
				return e
			}
			d.State = state
			i.Payload = mustRunJSON(d)
			return tx.put(SharedEntityKind, i)
		}); e != nil {
			t.Fatal(e)
		}
		get, _ := json.Marshal(SharedGetInput{ID: message.ID})
		if _, e = s.PlanningCommand(admin, "conversations.get", get); e != nil {
			t.Fatalf("%s citation hidden: %v", state, e)
		}
	}
	// Changing pinned context still withholds the whole answer.
	if e = s.Store.Write(admin, func(tx *Tx) error {
		r, e := get[Record](tx, "record", source.ID)
		if e != nil {
			return e
		}
		r.Title = "Changed context"
		return tx.put("record", r)
	}); e != nil {
		t.Fatal(e)
	}
	get, _ := json.Marshal(SharedGetInput{ID: message.ID})
	if _, e = s.PlanningCommand(admin, "conversations.get", get); e == nil {
		t.Fatal("stale run context remained readable")
	}
}
