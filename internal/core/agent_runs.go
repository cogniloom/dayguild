package core

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type runData struct {
	Operations        []SharedOperation `json:"operations,omitempty"`
	Error             string            `json:"error,omitempty"`
	State             string            `json:"state"`
	RoleID            string            `json:"roleId"`
	ConnectionID      string            `json:"connectionId"`
	RoleVersion       int64             `json:"roleVersion"`
	ConnectionVersion int64             `json:"connectionVersion"`
	Sources           []SharedSource    `json:"sources"`
	AttemptID         string            `json:"attemptId"`
	InputDigest       string            `json:"inputDigest"`
	ResultDigest      string            `json:"resultDigest"`
	Deadline          string            `json:"deadline"`
	Generation        int64             `json:"leaseGeneration"`
	CostMicros        int64             `json:"costMicros"`
	Proof             runPrincipalProof `json:"principalProof"`
	Initiator         Principal         `json:"initiator"`
}
type runPrincipalProof struct {
	UserVersion                                  int64
	TokenID, SessionID, TokenScope, IdentityRole string
	LinkedSession                                bool
}

func proofOf(p Principal) runPrincipalProof {
	return runPrincipalProof{p.UserVersion, p.TokenID, p.SessionID, p.TokenScope, p.IdentityRole, p.LinkedSession}
}
func restoreRunPrincipal(d runData) Principal {
	p := d.Initiator
	p.UserVersion = d.Proof.UserVersion
	p.TokenID = d.Proof.TokenID
	p.SessionID = d.Proof.SessionID
	p.TokenScope = d.Proof.TokenScope
	p.IdentityRole = d.Proof.IdentityRole
	p.LinkedSession = d.Proof.LinkedSession
	return p
}

type AgentRunDispatch struct {
	RunID, AttemptID                                  string
	Generation                                        int64
	Instructions, Input, Kind, Endpoint, Model, Token string
	Deadline                                          time.Time
}

func runDigest(v string) string        { return fmt.Sprintf("%x", sha256.Sum256([]byte(v))) }
func runPayload(i *SharedItem) runData { var d runData; _ = json.Unmarshal(i.Payload, &d); return d }
func runPut(t *Tx, i *SharedItem, d runData) error {
	i.Payload, _ = json.Marshal(d)
	return t.put(SharedEntityKind, i)
}
func runAccess(t *Tx, p Principal, i *SharedItem, d runData) error {
	if t.validatePrincipal(p) != nil || !t.canEntity(p, SharedEntityKind, mustRunJSON(i), true) {
		return Forbidden()
	}
	if id := pausedRunProject(t, i.BaseID, d.RoleID, d.Sources); id != "" {
		if !t.allowed(p, "bases.read", id, "") {
			return Forbidden()
		}
		return projectPausedError()
	}
	for _, src := range d.Sources {
		raw := t.unrestricted().raw(src.Kind, src.ID)
		if src.Kind == "sharedItem" {
			raw = t.unrestricted().raw(SharedEntityKind, src.ID)
		}
		var m struct {
			Meta
			BaseID string `json:"baseId"`
		}
		if json.Unmarshal(raw, &m) != nil || m.BaseID != src.BaseID || m.Version != src.Version || !t.canEntity(p, src.Kind, raw, false) {
			return Forbidden()
		}
	}
	return nil
}
func mustRunJSON(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
func (s *Service) AgentRunCommand(p Principal, op string, data json.RawMessage) (any, error) {
	return s.agentRunCommand(p, op, data, nil)
}
func (s *Service) agentRunCommand(p Principal, op string, data json.RawMessage, call *mutationCall) (any, error) {
	if s.Store.guild != nil && (op == "agentRuns.start" || strings.HasPrefix(op, "agentConnections.") && op != "agentConnections.list") {
		return nil, Forbidden()
	}
	if strings.HasPrefix(op, "roles.") || strings.HasPrefix(op, "agentConnections.") {
		return s.agentConfigCommand(p, op, data, call)
	}
	var out any
	if op == "agentRuns.list" {
		a, e := input[SharedListInput](data)
		if e != nil {
			return nil, e
		}
		e = s.Store.ReadAs(p, func(t *Tx) error {
			v := []SharedView{}
			for _, i := range sharedList(t, a.BaseID, "run", "") {
				if runAccess(t, p, i, runPayload(i)) == nil {
					v = append(v, sharedView(i, ""))
				}
			}
			out = map[string]any{"items": v}
			return nil
		})
		return out, e
	}
	if op == "agentRuns.attempts" {
		a, e := input[SharedGetInput](data)
		if e != nil {
			return nil, e
		}
		e = s.Store.ReadAs(p, func(t *Tx) error {
			i, e := sharedGet(t, a.ID)
			if e != nil {
				return e
			}
			if i.Kind != "run" {
				return Missing()
			}
			if e = runAccess(t, p, i, runPayload(i)); e != nil {
				return e
			}
			items := []SharedView{}
			for _, attempt := range sharedList(t, i.BaseID, "attempt", i.ID) {
				progress := ""
				if attempt.Private != "" {
					var e error
					progress, e = s.sharedContent(attempt)
					if e != nil {
						return e
					}
				}
				items = append(items, sharedView(attempt, progress))
			}
			out = map[string]any{"items": items}
			return nil
		})
		return out, e
	}
	if op == "agentRuns.get" {
		a, e := input[SharedGetInput](data)
		if e != nil {
			return nil, e
		}
		e = s.Store.ReadAs(p, func(t *Tx) error {
			i, e := sharedGet(t, a.ID)
			if e != nil {
				return e
			}
			if i.Kind != "run" {
				return Missing()
			}
			if e = runAccess(t, p, i, runPayload(i)); e != nil {
				return e
			}
			c, e := s.sharedContent(i)
			out = sharedView(i, c)
			return e
		})
		return out, e
	}
	if op == "agentRuns.start" || op == "agentRuns.preview" {
		a, e := input[AgentRunInput](data)
		if e != nil {
			return nil, e
		}
		e = s.writeRequest(p, call, &out, func(t *Tx) error {
			i, e := s.prepareAgentRun(t, p, *a)
			if e != nil {
				return e
			}
			if op == "agentRuns.start" {
				if e = t.put(SharedEntityKind, i); e != nil {
					return e
				}
			}

			out = sharedView(i, "")
			return nil
		})
		return out, e
	}
	if op == "agentRuns.cancel" {
		a, e := input[SharedVersionInput](data)
		if e != nil {
			return nil, e
		}
		e = s.writeRequest(p, call, &out, func(t *Tx) error {
			i, e := sharedGet(t, a.ID)
			if e != nil {
				return e
			}
			d := runPayload(i)
			if i.Kind != "run" {
				return Missing()
			}
			if e = runAccess(t, p, i, d); e != nil {
				return e
			}
			if i.Version != a.Version {
				return Conflict()
			}
			if d.State == "succeeded" {
				return Bad("Completed run cannot be cancelled.")
			}
			d.Error = "Cancelled locally; remote execution may continue. Late completion is fenced."
			d.State = "cancelled"
			d.Generation++
			if e = runPut(t, i, d); e != nil {
				return e
			}
			if e = putRunAttempt(t, i, d); e != nil {
				return e
			}
			out = sharedView(i, "")
			return nil
		})
		return out, e
	}
	return s.reviewAgentRun(p, op, data, call)
}

// AgentRunInput is shared by interactive starts and atomic scheduled occurrences.
type AgentRunInput struct {
	BaseID          string         `json:"baseId"`
	RecordID        string         `json:"recordId"`
	RoleID          string         `json:"roleId"`
	ConnectionID    string         `json:"connectionId"`
	Sources         []SharedSource `json:"sources"`
	Input           string         `json:"input"`
	DeadlineSeconds int            `json:"deadlineSeconds"`
}

// EnqueueAgentRun stages a run in the caller's transaction; it never opens one.
func (s *Service) EnqueueAgentRun(t *Tx, p Principal, a AgentRunInput) (*SharedItem, error) {
	i, e := s.prepareAgentRun(t, p, a)
	if e != nil {
		return nil, e
	}
	if e = t.put(SharedEntityKind, i); e != nil {
		return nil, e
	}
	return i, nil
}
func (s *Service) prepareAgentRun(t *Tx, p Principal, a AgentRunInput) (*SharedItem, error) {
	if projectPaused(t, a.BaseID) && t.allowed(p, "bases.read", a.BaseID, "") {
		return nil, projectPausedError()
	}
	role, e := sharedGet(t, a.RoleID)
	if e != nil {
		return nil, e
	}
	conn, e := sharedGet(t, a.ConnectionID)
	if e != nil {
		return nil, e
	}
	if role.Kind != "role" || conn.Kind != "agentConnection" || role.BaseID != a.BaseID || conn.BaseID != a.BaseID {
		return nil, Bad("Invalid role or connection.")
	}
	if !t.canEntity(p, SharedEntityKind, mustRunJSON(role), false) {
		return nil, Forbidden()
	}
	var cfg struct {
		Enabled bool `json:"enabled"`
	}
	if json.Unmarshal(conn.Payload, &cfg) != nil || !cfg.Enabled {
		return nil, Bad("Connection is disabled.")
	}
	var roleConfig struct {
		Enabled *bool `json:"enabled"`
	}
	if json.Unmarshal(role.Payload, &roleConfig) != nil || (roleConfig.Enabled != nil && !*roleConfig.Enabled) {
		return nil, Bad("Role is disabled.")
	}

	if a.DeadlineSeconds <= 0 || a.DeadlineSeconds > 3600 {
		return nil, Bad("Deadline must be 1 to 3600 seconds.")
	}
	if len(a.Input) > 5<<20 {
		return nil, Bad("Run input exceeds limit.")
	}
	i := &SharedItem{Meta: Meta{ID: ID()}, BaseID: a.BaseID, RecordID: a.RecordID, Kind: "run", OwnerID: p.ID, CreatedBy: p.ID, UpdatedBy: p.ID}
	d := runData{State: "queued", RoleID: role.ID, ConnectionID: conn.ID, RoleVersion: role.Version, ConnectionVersion: conn.Version, Sources: a.Sources, AttemptID: ID(), InputDigest: runDigest(a.Input), Deadline: time.Now().UTC().Add(time.Duration(a.DeadlineSeconds) * time.Second).Format(time.RFC3339Nano), CostMicros: -1, Initiator: p, Proof: proofOf(p)}
	if e = runAccess(t, p, i, d); e != nil {
		return nil, e
	}
	if e = s.sharedSeal(i, a.Input); e != nil {
		return nil, e
	}
	i.Payload = mustRunJSON(d)
	return i, nil
}
