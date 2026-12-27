package core

import (
	"bytes"
	"testing"
	"time"
)

func dispatchFixture(t *testing.T) (*Service, string) {
	s, b := setup(t)
	s.SecurityKey = bytes.Repeat([]byte{7}, 32)
	id := ID()
	role := &SharedItem{Meta: Meta{ID: ID()}, BaseID: b.ID, Kind: "role", Payload: mustRunJSON(map[string]any{"name": "role"}), OwnerID: admin.ID}
	conn := &SharedItem{Meta: Meta{ID: ID()}, BaseID: b.ID, Kind: "agentConnection", OwnerID: admin.ID, Payload: mustRunJSON(map[string]any{"adapter": "http", "enabled": true, "endpoint": "https://example.com"})}
	err := s.Store.Write(admin, func(tx *Tx) error {
		if e := s.sharedSeal(role, "instructions"); e != nil {
			return e
		}
		if e := s.sharedSeal(conn, "token"); e != nil {
			return e
		}
		if e := tx.put(SharedEntityKind, role); e != nil {
			return e
		}
		if e := tx.put(SharedEntityKind, conn); e != nil {
			return e
		}
		r := &SharedItem{Meta: Meta{ID: id}, BaseID: b.ID, Kind: "run", OwnerID: admin.ID}
		if e := s.sharedSeal(r, "input"); e != nil {
			return e
		}
		return runPut(tx, r, runData{State: "queued", RoleID: role.ID, ConnectionID: conn.ID, RoleVersion: role.Version, ConnectionVersion: conn.Version, Initiator: admin, AttemptID: ID(), Deadline: time.Now().Add(time.Minute).Format(time.RFC3339Nano)})
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, id
}
func TestDispatchCompletionAndFence(t *testing.T) {
	s, id := dispatchFixture(t)
	d, e := s.ClaimAgentRun()
	if e != nil || d == nil {
		t.Fatalf("claim: %v %v", d, e)
	}
	if d.Input != "input" || d.Instructions != "instructions" || d.Token != "token" {
		t.Fatal(d)
	}
	if e = s.CompleteAgentRun(id, d.AttemptID, d.Generation, "evidence", 0, nil); e != nil {
		t.Fatal(e)
	}
	if e = s.CompleteAgentRun(id, d.AttemptID, d.Generation, "late", 0, nil); e == nil {
		t.Fatal("accepted late completion")
	}
	s.Store.Read(func(tx *Tx) error {
		i, _ := sharedGet(tx, id)
		if runPayload(i).State != "awaiting_review" {
			t.Fatal(runPayload(i))
		}
		return nil
	})
}
func TestDispatchBlankResult(t *testing.T) {
	for _, output := range []string{"", " \n\t"} {
		s, id := dispatchFixture(t)
		d, err := s.ClaimAgentRun()
		if err != nil || d == nil {
			t.Fatal("claim", err)
		}
		if err := s.CompleteAgentRun(id, d.AttemptID, d.Generation, output, 42, nil); err != nil {
			t.Fatal(err)
		}
		if err := s.Store.Read(func(tx *Tx) error {
			i, err := sharedGet(tx, id)
			if err != nil {
				return err
			}
			if data := runPayload(i); data.State != "failed" || data.Error == "" || data.CostMicros != 42 || len(data.Operations) != 0 {
				t.Fatal("blank result should fail without losing cost or creating a proposal")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if next, err := s.ClaimAgentRun(); err != nil || next != nil {
			t.Fatal("unexpected automatic retry", err)
		}
	}
}

func TestDispatchRecoveryFencesCompletion(t *testing.T) {
	s, id := dispatchFixture(t)
	d, e := s.ClaimAgentRun()
	if e != nil || d == nil {
		t.Fatal(e)
	}
	if e = s.RecoverAgentRuns(); e != nil {
		t.Fatal(e)
	}
	if e = s.CompleteAgentRun(id, d.AttemptID, d.Generation, "late", 0, nil); e == nil {
		t.Fatal("recovery fence failed")
	}
	next, e := s.ClaimAgentRun()
	if e != nil || next != nil {
		t.Fatalf("redispatch: %v %v", next, e)
	}
}
func TestRunPrincipalProofRoundTrip(t *testing.T) {
	p := Principal{UserVersion: 9, TokenScope: "reader", TokenID: "token", SessionID: "session", IdentityRole: "admin", LinkedSession: true}
	d := runData{Initiator: p, Proof: proofOf(p)}
	got := restoreRunPrincipal(runPayload(&SharedItem{Payload: mustRunJSON(d)}))
	if got.UserVersion != 9 || got.TokenScope != "reader" || got.TokenID != "token" || !got.LinkedSession {
		t.Fatal(got)
	}
}

func TestDispatchRevokedIdentityDoesNotLeaveStore(t *testing.T) {
	s, id := dispatchFixture(t)
	if e := s.Store.Write(admin, func(tx *Tx) error {
		i, e := sharedGet(tx, id)
		if e != nil {
			return e
		}
		d := runPayload(i)
		d.Proof.UserVersion = 999
		return runPut(tx, i, d)
	}); e != nil {
		t.Fatal(e)
	}
	d, e := s.ClaimAgentRun()
	if e != nil || d != nil {
		t.Fatalf("revoked identity dispatched: %v %v", d, e)
	}
}
func TestDispatchCancellationFencesCompletion(t *testing.T) {
	s, id := dispatchFixture(t)
	d, e := s.ClaimAgentRun()
	if e != nil || d == nil {
		t.Fatal(e)
	}
	if e = s.Store.Write(admin, func(tx *Tx) error {
		i, e := sharedGet(tx, id)
		if e != nil {
			return e
		}
		r := runPayload(i)
		r.State = "cancelled"
		r.Generation++
		return runPut(tx, i, r)
	}); e != nil {
		t.Fatal(e)
	}
	if e = s.CompleteAgentRun(id, d.AttemptID, d.Generation, "late", 0, nil); e == nil {
		t.Fatal("cancelled completion accepted")
	}
}

func TestEnqueueAgentRunAtomicRollback(t *testing.T) {
	s, id := dispatchFixture(t)
	var queued string
	e := s.Store.Write(admin, func(tx *Tx) error {
		original, e := sharedGet(tx, id)
		if e != nil {
			return e
		}
		d := runPayload(original)
		i, e := s.EnqueueAgentRun(tx, admin, AgentRunInput{BaseID: original.BaseID, RoleID: d.RoleID, ConnectionID: d.ConnectionID, Input: "scheduled", DeadlineSeconds: 300})
		if e != nil {
			return e
		}
		queued = i.ID
		return Conflict()
	})
	if e == nil {
		t.Fatal("expected rollback")
	}
	if e = s.Store.Read(func(tx *Tx) error {
		_, e := sharedGet(tx, queued)
		if e == nil {
			t.Fatal("enqueue escaped transaction rollback")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}
func TestDispatchFailurePersistsActionableAttempt(t *testing.T) {
	s, id := dispatchFixture(t)
	if e := s.Store.Write(admin, func(tx *Tx) error {
		i, e := sharedGet(tx, id)
		if e != nil {
			return e
		}
		d := runPayload(i)
		d.Deadline = time.Now().Add(-time.Second).Format(time.RFC3339Nano)
		return runPut(tx, i, d)
	}); e != nil {
		t.Fatal(e)
	}
	d, e := s.ClaimAgentRun()
	if e != nil || d != nil {
		t.Fatalf("expired dispatch %v %v", d, e)
	}
	s.Store.Read(func(tx *Tx) error {
		i, _ := sharedGet(tx, id)
		data := runPayload(i)
		if data.State != "failed" || data.Error == "" {
			t.Fatal(data)
		}
		a, e := sharedGet(tx, data.AttemptID)
		if e != nil || len(a.Payload) == 0 {
			t.Fatalf("missing attempt %v", e)
		}
		return nil
	})
}

func TestRunAttemptsReadAndOperationsEvidence(t *testing.T) {
	s, id := dispatchFixture(t)
	d, e := s.ClaimAgentRun()
	if e != nil || d == nil {
		t.Fatal(e)
	}
	if e = s.CompleteAgentRun(id, d.AttemptID, d.Generation, `{"operations":[]}`, 12, nil); e != nil {
		t.Fatal(e)
	}
	result, e := s.AgentRunCommand(admin, "agentRuns.attempts", mustRunJSON(SharedGetInput{ID: id}))
	if e != nil {
		t.Fatal(e)
	}
	items := result.(map[string]any)["items"].([]SharedView)
	if len(items) != 1 {
		t.Fatal(items)
	}
	s.Store.Read(func(tx *Tx) error {
		i, _ := sharedGet(tx, id)
		payload := runPayload(i)
		if payload.CostMicros != 12 || payload.ResultDigest != runDigest(`{"operations":[]}`) {
			t.Fatal(payload)
		}
		return nil
	})
}

func TestAgentProposalProtocol(t *testing.T) {
	valid := []string{`plain evidence`, `{"operations":[]}`, "```json\n{\"operations\":[{\"op\":\"documents.save\",\"input\":{\"baseId\":\"b\",\"title\":\"Draft\",\"body\":\"text\"}}]}\n```"}
	for _, v := range valid {
		if _, e := parseAgentOperations(v); e != nil {
			t.Fatalf("valid %q: %v", v, e)
		}
	}
	invalid := []string{`{"operations":`, `{"operations":null}`, `{"operations":[],"operations":[]}`, `{"operations":[{"op":"shell","input":{}}]}`, `{"operations":[{"op":"documents.save","input":{"baseId":"b","title":"Draft","unknown":true}}]}`, `{"operations":[]} {"operations":[]}`, "```json\n{\"operations\":[]}\n```\n```json\n{}\n```"}
	for _, v := range invalid {
		if _, e := parseAgentOperations(v); e == nil {
			t.Fatalf("accepted %q", v)
		}
	}
}
func TestProgressEncryptedAndFenced(t *testing.T) {
	s, id := dispatchFixture(t)
	d, e := s.ClaimAgentRun()
	if e != nil || d == nil {
		t.Fatal(e)
	}
	if e = s.ReportAgentProgress(id, d.AttemptID, d.Generation, "private-progress"); e != nil {
		t.Fatal(e)
	}
	s.Store.Read(func(tx *Tx) error {
		a, _ := sharedGet(tx, d.AttemptID)
		if bytes.Contains(a.Payload, []byte("private-progress")) {
			t.Fatal("plaintext progress")
		}
		v, e := s.sharedContent(a)
		if e != nil || v != "private-progress" {
			t.Fatalf("progress %q %v", v, e)
		}
		return nil
	})
	if e = s.RecoverAgentRuns(); e != nil {
		t.Fatal(e)
	}
	if e = s.ReportAgentProgress(id, d.AttemptID, d.Generation, "late"); e == nil {
		t.Fatal("late progress accepted")
	}
}

func TestSharedSourceVersionsAcrossRunBoundaries(t *testing.T) {
	for _, kind := range []string{"message", "brand", "assetRevision"} {
		t.Run(kind, func(t *testing.T) {
			s, id := dispatchFixture(t)
			var a AgentRunInput
			var source *SharedItem
			if e := s.Store.Write(admin, func(tx *Tx) error {
				r, _ := sharedGet(tx, id)
				d := runPayload(r)
				source = &SharedItem{Meta: Meta{ID: ID()}, BaseID: r.BaseID, Kind: kind, OwnerID: admin.ID, Payload: mustRunJSON(map[string]any{})}
				if e := tx.put(SharedEntityKind, source); e != nil {
					return e
				}
				d.Sources = []SharedSource{{Kind: SharedEntityKind, ID: source.ID, BaseID: source.BaseID, Version: source.Version}}
				a = AgentRunInput{BaseID: r.BaseID, RoleID: d.RoleID, ConnectionID: d.ConnectionID, Sources: d.Sources, Input: "pinned", DeadlineSeconds: 300}
				return runPut(tx, r, d)
			}); e != nil {
				t.Fatal(e)
			}
			if _, e := s.AgentRunCommand(admin, "agentRuns.preview", mustRunJSON(a)); e != nil {
				t.Fatal(e)
			}
			dispatch, e := s.ClaimAgentRun()
			if e != nil || dispatch == nil {
				t.Fatal(e)
			}
			if e = s.CompleteAgentRun(id, dispatch.AttemptID, dispatch.Generation, "evidence", -1, nil); e != nil {
				t.Fatal(e)
			}
			if e = s.Store.Write(admin, func(tx *Tx) error {
				source.Payload = mustRunJSON(map[string]any{"changed": true})
				return tx.put(SharedEntityKind, source)
			}); e != nil {
				t.Fatal(e)
			}
			if _, e = s.AgentRunCommand(admin, "agentRuns.preview", mustRunJSON(a)); e == nil {
				t.Fatal("stale source preview accepted")
			}
			var approval agentReviewInput
			s.Store.Read(func(tx *Tx) error {
				r, _ := sharedGet(tx, id)
				d := runPayload(r)
				approval = agentReviewInput{ID: id, Version: r.Version, AttemptID: d.AttemptID, InputDigest: d.InputDigest, ResultDigest: d.ResultDigest}
				return nil
			})
			if _, e = s.AgentRunCommand(admin, "agentRuns.approve", mustRunJSON(approval)); e == nil {
				t.Fatal("stale source approval accepted")
			}
			if e = s.Store.Read(func(tx *Tx) error {
				r, _ := sharedGet(tx, id)
				if e := runAccess(tx, admin, r, runPayload(r)); e == nil {
					t.Fatal("approval source check accepted changed version")
				}
				return nil
			}); e != nil {
				t.Fatal(e)
			}
		})
	}
}
func TestSharedSourceRevocationStopsDispatchAndRead(t *testing.T) {
	s, id := dispatchFixture(t)
	var baseID string
	var p Principal
	other, e := s.CreateBase(admin, "project", "Context", "CTX", "")
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Store.Write(admin, func(tx *Tx) error {
		u := &User{Meta: Meta{ID: "source-user"}, Name: "Source user", Email: "source@example.test", Role: "member"}
		if e := tx.put("user", u); e != nil {
			return e
		}
		p = principal(u)
		r, _ := sharedGet(tx, id)
		baseID = r.BaseID
		src := &SharedItem{Meta: Meta{ID: ID()}, BaseID: other.ID, Kind: "brand", Payload: mustRunJSON(map[string]any{}), OwnerID: p.ID}
		if e := tx.put(SharedEntityKind, src); e != nil {
			return e
		}
		d := runPayload(r)
		d.Initiator = p
		d.Proof = proofOf(p)
		d.Sources = []SharedSource{{Kind: SharedEntityKind, ID: src.ID, BaseID: other.ID, Version: src.Version}}
		return runPut(tx, r, d)
	}); e != nil {
		t.Fatal(e)
	}
	policy := defaultAccess()
	policy.LegacyRoles = false
	policy.Grants = []AccessGrant{{ID: "target", UserID: p.ID, RoleID: "contributor", BaseID: baseID}, {ID: "context", UserID: p.ID, RoleID: "contributor", BaseID: other.ID}}
	policy = savePolicy(t, s, policy)
	if _, e = s.AgentRunCommand(p, "agentRuns.get", mustRunJSON(SharedGetInput{ID: id})); e != nil {
		t.Fatal(e)
	}
	policy.Grants = policy.Grants[:1]
	savePolicy(t, s, policy)
	if _, e = s.AgentRunCommand(p, "agentRuns.get", mustRunJSON(SharedGetInput{ID: id})); e == nil {
		t.Fatal("revoked snapshot visible")
	}
	dispatch, e := s.ClaimAgentRun()
	if e != nil || dispatch != nil {
		t.Fatalf("revoked dispatch %v %v", dispatch, e)
	}
}
