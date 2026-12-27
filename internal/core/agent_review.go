package core

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"
)

type agentReviewInput struct {
	ID           string            `json:"id"`
	Version      int64             `json:"version"`
	AttemptID    string            `json:"attemptId"`
	InputDigest  string            `json:"inputDigest"`
	ResultDigest string            `json:"resultDigest"`
	Operations   []SharedOperation `json:"operations"`
}

type agentReconcileInput struct {
	ID        string `json:"id"`
	Version   int64  `json:"version"`
	AttemptID string `json:"attemptId"`
	Outcome   string `json:"outcome"`
	Evidence  string `json:"evidence"`
}

func validateRunReconciliation(a agentReconcileInput, d runData) error {
	if d.State != "uncertain" || a.AttemptID == "" || a.AttemptID != d.AttemptID {
		return Conflict()
	}
	if strings.TrimSpace(a.Evidence) == "" || len(a.Evidence) > 65536 {
		return Bad("Documented provider evidence is required.")
	}
	if a.Outcome != "confirmed_failure" && a.Outcome != "confirmed_completion" {
		return Bad("Explicit verified outcome required.")
	}
	if a.Outcome == "confirmed_completion" && d.ResultDigest == "" {
		return Bad("Stored completion evidence is unavailable.")
	}
	return nil
}

func sameRunOperations(a, b []SharedOperation) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

func (s *Service) reviewAgentRun(p Principal, op string, data json.RawMessage, call *mutationCall) (any, error) {
	var a agentReviewInput
	var reconciliation agentReconcileInput
	if op == "agentRuns.approve" {
		v, e := input[agentReviewInput](data)
		if e != nil {
			return nil, e
		}
		a = *v
	} else if op == "agentRuns.reconcile" {
		v, e := input[agentReconcileInput](data)
		if e != nil {
			return nil, e
		}
		reconciliation = *v
		a.ID = v.ID
		a.Version = v.Version
	} else {
		v, e := input[SharedVersionInput](data)
		if e != nil {
			return nil, e
		}
		a.ID = v.ID
		a.Version = v.Version
	}
	var out any
	err := s.writeRequest(p, call, &out, func(t *Tx) error {
		if p.TokenID != "" || p.SessionID == "" {
			return Forbidden()
		}
		i, e := sharedGet(t, a.ID)
		if e != nil {
			return e
		}
		if i.Kind != "run" {
			return Missing()
		}
		d := runPayload(i)
		if e = runAccess(t, p, i, d); e != nil {
			return e
		}
		if i.Version != a.Version {
			return Conflict()
		}
		switch op {
		case "agentRuns.reconcile":
			if e = validateRunReconciliation(reconciliation, d); e != nil {
				return e
			}
			decision := &SharedItem{Meta: Meta{ID: ID()}, BaseID: i.BaseID, Kind: "approval", ParentID: i.ID, OwnerID: p.ID, CreatedBy: p.ID, UpdatedBy: p.ID, Payload: mustRunJSON(map[string]any{"attemptId": d.AttemptID, "outcome": reconciliation.Outcome})}
			if e = s.sharedSeal(decision, reconciliation.Evidence); e != nil {
				return e
			}
			if e = t.put(SharedEntityKind, decision); e != nil {
				return e
			}
			d.Generation++
			d.State = "failed"
			if reconciliation.Outcome == "confirmed_completion" {
				d.State = "awaiting_review"
			}
		case "agentRuns.reject":
			if d.State != "awaiting_review" {
				return Bad("Run is not awaiting review.")
			}
			d.State = "rejected"
		case "agentRuns.retry":
			if d.State != "failed" && d.State != "rejected" && d.State != "cancelled" {
				return Bad("Retry requires a confirmed terminal outcome.")
			}
			content, e := s.sharedContent(i)
			if e != nil {
				return e
			}
			var snapshot struct {
				Input  string `json:"input"`
				Output string `json:"output"`
			}
			if runDigest(content) == d.InputDigest {
				snapshot.Input = content
			} else if json.Unmarshal([]byte(content), &snapshot) != nil || runDigest(snapshot.Input) != d.InputDigest {
				return Bad("Original input snapshot unavailable.")
			}
			// Consume this source version in the same transaction as the retry.
			// Two submits from one review must not start two paid attempts.
			i.UpdatedBy = p.ID
			if e = t.put(SharedEntityKind, i); e != nil {
				return e
			}
			next := *i
			next.Meta = Meta{ID: ID()}
			next.ParentID = i.ID
			next.OwnerID = p.ID
			next.CreatedBy = p.ID
			next.UpdatedBy = p.ID
			d.Deadline = time.Now().UTC().Add(time.Hour).Format(time.RFC3339Nano)
			d.State = "queued"
			d.AttemptID = ID()
			d.Error = ""
			d.Operations = nil
			d.ResultDigest = ""
			d.Generation = 0
			d.Initiator = p
			d.Proof = proofOf(p)
			d.CostMicros = -1
			if e = s.sharedSeal(&next, snapshot.Input); e != nil {
				return e
			}
			if e = runPut(t, &next, d); e != nil {
				return e
			}
			if e = putRunAttempt(t, &next, d); e != nil {
				return e
			}
			out = sharedView(&next, "")
			return nil
		case "agentRuns.approve":
			if d.State != "awaiting_review" || a.AttemptID != d.AttemptID || a.InputDigest != d.InputDigest || a.ResultDigest == "" || a.ResultDigest != d.ResultDigest {
				return Conflict()
			}
			var evidence struct {
				Operations []SharedOperation `json:"operations"`
			}
			if e = json.Unmarshal(i.Payload, &evidence); e != nil {
				return e
			}
			if !sameRunOperations(a.Operations, evidence.Operations) {
				return Conflict()
			}
			user, e := get[User](t, "user", d.Initiator.ID)
			if e != nil || !activeUser(user) {
				return Forbidden()
			}
			initiator := principal(user)
			if e = runAccess(t, initiator, i, d); e != nil {
				return e
			}
			role, e := sharedGet(t, d.RoleID)
			if e != nil {
				return e
			}
			if role.Version != d.RoleVersion {
				return Conflict()
			}
			var rules struct {
				AllowedCommands []string `json:"allowedCommands"`
			}
			if e = json.Unmarshal(role.Payload, &rules); e != nil {
				return e
			}
			for _, operation := range a.Operations {
				allowed := false
				for _, command := range rules.AllowedCommands {
					if command == operation.Op {
						allowed = true
					}
				}
				if !allowed {
					return Forbidden()
				}

			}
			if e = planningTargetsInBase(t, i.BaseID, a.Operations); e != nil {
				return e
			}
			// Validate the complete proposal under each principal without staging
			// any of its writes in the application transaction.
			for _, actor := range []Principal{initiator, p} {
				preview := *t
				preview.changes = map[string]json.RawMessage{}
				if e = ApplySharedOperations(&preview, actor, a.Operations); e != nil {
					return e
				}
			}
			if e = ApplySharedOperations(t, p, a.Operations); e != nil {
				return e
			}
			approval := &SharedItem{BaseID: i.BaseID, Kind: "approval", ParentID: i.ID, OwnerID: p.ID, CreatedBy: p.ID, UpdatedBy: p.ID, Payload: mustRunJSON(a)}
			if e = t.put(SharedEntityKind, approval); e != nil {
				return e
			}
			d.State = "succeeded"
		default:
			return Bad("Unknown review operation.")
		}
		if e = runPut(t, i, d); e != nil {
			return e
		}
		if e = putRunAttempt(t, i, d); e != nil {
			return e
		}
		out = sharedView(i, "")
		return nil
	})
	return out, err
}
