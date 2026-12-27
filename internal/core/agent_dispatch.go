package core

import (
	"encoding/json"
	"io"
	"strings"
	"time"
)

// A run can be in an active project but depend on snapshots from a paused
// one. Check both the run's explicit inputs and its role's configured sources.
func pausedRunProject(t *Tx, baseID, roleID string, sources []SharedSource) string {
	if projectPaused(t, baseID) {
		return baseID
	}
	for _, src := range sources {
		if projectPaused(t, src.BaseID) {
			return src.BaseID
		}
	}
	role, err := sharedGet(t.unrestricted(), roleID)
	var cfg agentRoleConfig
	if err != nil || role.Kind != "role" || role.BaseID != baseID || json.Unmarshal(role.Payload, &cfg) != nil {
		return ""
	}
	for _, src := range cfg.Sources {
		if projectPaused(t, src.BaseID) {
			return src.BaseID
		}
	}
	return ""
}

// Fence work that has already left the store in the same commit as Pause.
// A fast resume must not let late provider results through or repeat an
// external effect. Unclaimed runs keep their original deadlines.
func (t *Tx) pauseAutomation(baseID string) error {
	for _, i := range all[SharedItem](t, SharedEntityKind) {
		if i.Kind != "run" {
			continue
		}
		d := runPayload(i)
		if (d.State != "dispatching" && d.State != "running") || pausedRunProject(t, i.BaseID, d.RoleID, d.Sources) == "" {
			continue
		}
		d.State = "uncertain"
		d.Generation++
		d.Error = "Project paused during dispatch. Verify the provider's outcome before retrying."
		if err := runPut(t, i, d); err != nil {
			return err
		}
		if err := putRunAttempt(t, i, d); err != nil {
			return err
		}
	}
	for _, r := range all[Run](t, "run") {
		if (r.Status != "running" && r.Status != "approval") || r.CancelRequested {
			continue
		}
		if r.Pipeline.BaseID != baseID && !recordPaused(t, r.RecordID) {
			continue
		}
		r.CancelRequested = true
		r.Message = "Project paused. Cancellation requested from runner."
		if err := t.put("run", r); err != nil {
			return err
		}
	}
	if t.store.guild != nil {
		return t.pauseGuildJobs()
	}
	return nil
}

// ClaimAgentRun commits the fence before handing any credentials to the worker.
func (s *Service) ClaimAgentRun() (out *AgentRunDispatch, err error) {
	err = s.Store.Write(Principal{}, func(t *Tx) error {
		for _, i := range all[SharedItem](t, SharedEntityKind) {
			if i.Kind != "run" {
				continue
			}
			d := runPayload(i)
			if d.State != "queued" || pausedRunProject(t, i.BaseID, d.RoleID, d.Sources) != "" {
				continue
			}
			deadline, e := time.Parse(time.RFC3339Nano, d.Deadline)
			if e != nil || !time.Now().Before(deadline) || runAccess(t, restoreRunPrincipal(d), i, d) != nil {
				d.State = "failed"
				d.Error = "Dispatch blocked: deadline expired or initiating identity/source access changed."
				d.Generation++
				if e = runPut(t, i, d); e != nil {
					return e
				}
				if e = putRunAttempt(t, i, d); e != nil {
					return e
				}
				continue
			}
			role, e := sharedGet(t, d.RoleID)
			if e != nil {
				return e
			}
			conn, e := sharedGet(t, d.ConnectionID)
			if e != nil {
				return e
			}
			var roleConfig struct {
				Enabled *bool `json:"enabled"`
			}
			_ = json.Unmarshal(role.Payload, &roleConfig)
			var cfg struct {
				Adapter, Endpoint, Model string
				Enabled                  bool
			}
			if !t.canEntity(restoreRunPrincipal(d), SharedEntityKind, mustRunJSON(role), false) || (roleConfig.Enabled != nil && !*roleConfig.Enabled) || json.Unmarshal(conn.Payload, &cfg) != nil || !cfg.Enabled || role.Version != d.RoleVersion || conn.Version != d.ConnectionVersion || role.BaseID != i.BaseID || conn.BaseID != i.BaseID || role.Kind != "role" || conn.Kind != "agentConnection" {
				d.State = "failed"
				d.Error = "Dispatch blocked: role or connection changed or connection disabled."
				if e = runPut(t, i, d); e != nil {
					return e
				}
				if e = putRunAttempt(t, i, d); e != nil {
					return e
				}
				continue
			}
			instructions, e := s.sharedContent(role)
			if e != nil {
				return e
			}
			// A third-party provider needs the constraint, never the names or
			// contents of any other projects in the member's workspace.
			if i.RecordID != "" && t.pausedAgentContext(restoreRunPrincipal(d), i.RecordID)["pausedPrerequisite"] == true {
				instructions += "\nA prerequisite belongs to a paused project. " + pausedAgentInstructions
			}
			token, e := s.sharedContent(conn)
			if e != nil {
				return e
			}
			input, e := s.sharedContent(i)
			if e != nil {
				return e
			}
			d.State = "dispatching"
			d.Generation++
			if e = runPut(t, i, d); e != nil {
				return e
			}
			if e = putRunAttempt(t, i, d); e != nil {
				return e
			}
			out = &AgentRunDispatch{RunID: i.ID, AttemptID: d.AttemptID, Generation: d.Generation, Instructions: instructions, Input: input, Kind: cfg.Adapter, Endpoint: cfg.Endpoint, Model: cfg.Model, Token: token, Deadline: deadline}
			return nil
		}
		return nil
	})
	return
}

func (s *Service) CompleteAgentRun(runID, attemptID string, generation int64, output string, cost int64, executionErr error) error {
	return s.Store.Write(Principal{}, func(t *Tx) error {
		i, e := sharedGet(t, runID)
		if e != nil {
			return e
		}
		d := runPayload(i)
		if i.Kind != "run" || d.AttemptID != attemptID || d.Generation != generation || d.State != "dispatching" {
			return Conflict()
		}
		d.State = "awaiting_review"
		d.CostMicros = cost
		deadline, e := time.Parse(time.RFC3339Nano, d.Deadline)
		if executionErr != nil || e != nil || !time.Now().Before(deadline) {
			d.State = "uncertain"
			d.Error = "Provider execution did not finish within a confirmed successful response; reconcile provider evidence before retry."
			d.CostMicros = -1
		}
		if runAccess(t, restoreRunPrincipal(d), i, d) != nil {
			d.State = "failed"
			d.Error = "Completion withheld because initiating identity or source access changed."
			output = ""
		}
		if len(output) > 5<<20 {
			d.State = "failed"
			d.Error = "Provider result exceeded the 5 MiB limit."
			output = ""
		}
		originalInput, e := s.sharedContent(i)
		if e != nil {
			return e
		}
		envelope, e := json.Marshal(map[string]string{"input": originalInput, "output": output})
		if e != nil {
			return e
		}
		if e = s.sharedSeal(i, string(envelope)); e != nil {
			return e
		}
		d.ResultDigest = runDigest(output)
		d.Operations = nil
		if d.State == "awaiting_review" && strings.TrimSpace(output) == "" {
			d.State = "failed"
			d.Error = "Provider returned no reviewable output. Check the provider before retrying."
		}
		if d.State == "awaiting_review" {
			ops, parseErr := parseAgentOperations(output)
			if parseErr != nil {
				d.State = "failed"
				d.Error = "Invalid proposed operations: return one JSON object with supported operations and valid inputs."
			} else {
				d.Operations = ops
			}
		}
		if e = runPut(t, i, d); e != nil {
			return e
		}
		return putRunAttempt(t, i, d)
	})
}
func (s *Service) RecoverAgentRuns() error {
	return s.Store.Write(Principal{}, func(t *Tx) error {
		for _, i := range all[SharedItem](t, SharedEntityKind) {
			if i.Kind != "run" {
				continue
			}
			d := runPayload(i)
			if d.State != "dispatching" && d.State != "running" {
				continue
			}
			d.State = "uncertain"
			d.Generation++
			d.Error = "Server restarted during dispatch; remote outcome is unknown. Reconcile provider evidence before retry."
			if e := putRunAttempt(t, i, d); e != nil {
				return e
			}
			if e := runPut(t, i, d); e != nil {
				return e
			}
		}
		return nil
	})
}

func putRunAttempt(t *Tx, i *SharedItem, d runData) error {
	a, e := sharedGet(t, d.AttemptID)
	if e != nil {
		a = &SharedItem{Meta: Meta{ID: d.AttemptID}, BaseID: i.BaseID, RecordID: i.RecordID, Kind: "attempt", ParentID: i.ID, OwnerID: i.OwnerID, CreatedBy: i.CreatedBy, UpdatedBy: i.UpdatedBy}
	}
	a.Payload = mustRunJSON(map[string]any{"runId": i.ID, "state": d.State, "dispatchKey": d.AttemptID, "generation": d.Generation, "costMicros": d.CostMicros, "error": d.Error})
	return t.put(SharedEntityKind, a)
}

// parseAgentOperations accepts evidence text or one explicit, strictly typed proposal.
func parseAgentOperations(output string) ([]SharedOperation, error) {
	body := strings.TrimSpace(output)
	if strings.Contains(body, "```") {
		parts := strings.Split(body, "```")
		if len(parts) != 3 {
			return nil, Bad("Ambiguous JSON fences.")
		}
		if strings.ContainsAny(parts[0]+parts[2], "{}[]") {
			return nil, Bad("Multiple proposal candidates.")
		}
		body = strings.TrimSpace(parts[1])
		if strings.HasPrefix(body, "json\n") {
			body = strings.TrimSpace(strings.TrimPrefix(body, "json\n"))
		} else if !strings.HasPrefix(body, "{") {
			return nil, Bad("Expected JSON fence.")
		}
	} else if !strings.HasPrefix(body, "{") && !strings.HasPrefix(body, "[") {
		return nil, nil
	}
	if e := uniqueJSONFields(json.NewDecoder(strings.NewReader(body))); e != nil {
		return nil, e
	}
	proposal, e := input[struct {
		Operations *[]SharedOperation `json:"operations"`
		Summary    string             `json:"summary,omitempty"`
	}](json.RawMessage(body))
	if e != nil {
		return nil, e
	}
	if proposal.Operations == nil {
		return nil, Bad("Operations array required.")
	}
	ops := *proposal.Operations
	if len(ops) > 100 {
		return nil, Bad("Too many operations.")
	}
	for _, op := range ops {
		switch op.Op {
		case "records.save":
			v, e := input[Record](op.Input)
			if e != nil {
				return nil, e
			}
			if v.BaseID == "" || !text(v.Title, 240) {
				return nil, Bad("Record base and title required.")
			}
		case "documents.save":
			v, e := input[Document](op.Input)
			if e != nil {
				return nil, e
			}
			if v.BaseID == "" || !text(v.Title, 240) || len(v.Body) > 200000 {
				return nil, Bad("Invalid document.")
			}
		case "records.schedule":
			v, e := input[struct {
				ID      string `json:"id"`
				Version int64  `json:"version"`
				Start   string `json:"start"`
				Due     string `json:"due"`
			}](op.Input)
			if e != nil {
				return nil, e
			}
			if v.ID == "" || v.Version <= 0 {
				return nil, Bad("Schedule target and version required.")
			}
		default:
			return nil, Bad("Unsupported proposed operation.")
		}
	}
	return ops, nil
}
func uniqueJSONFields(d *json.Decoder) error {
	var value func() error
	value = func() error {
		tok, e := d.Token()
		if e != nil {
			return e
		}
		if delim, ok := tok.(json.Delim); ok {
			switch delim {
			case '{':
				seen := map[string]bool{}
				for d.More() {
					key, e := d.Token()
					if e != nil {
						return e
					}
					k, ok := key.(string)
					if !ok || seen[k] {
						return Bad("Duplicate JSON field.")
					}
					seen[k] = true
					if e = value(); e != nil {
						return e
					}
				}
				_, e = d.Token()
				return e
			case '[':
				for d.More() {
					if e = value(); e != nil {
						return e
					}
				}
				_, e = d.Token()
				return e
			default:
				return Bad("Invalid JSON.")
			}
		}
		return nil
	}
	if e := value(); e != nil {
		return e
	}
	if _, e := d.Token(); e != io.EOF {
		return Bad("Multiple JSON values.")
	}
	return nil
}

// ReportAgentProgress updates only encrypted current progress under the active fence.
func (s *Service) ReportAgentProgress(runID, attemptID string, generation int64, message string) error {
	if len(message) > 4096 {
		return Bad("Progress exceeds limit.")
	}
	return s.Store.Write(Principal{}, func(t *Tx) error {
		i, e := sharedGet(t, runID)
		if e != nil {
			return e
		}
		d := runPayload(i)
		if i.Kind != "run" || d.AttemptID != attemptID || d.Generation != generation || d.State != "dispatching" {
			return Conflict()
		}
		deadline, e := time.Parse(time.RFC3339Nano, d.Deadline)
		if e != nil || !time.Now().Before(deadline) || runAccess(t, restoreRunPrincipal(d), i, d) != nil {
			return Forbidden()
		}
		a, e := sharedGet(t, attemptID)
		if e != nil {
			return e
		}
		if e = s.sharedSeal(a, message); e != nil {
			return e
		}
		return t.put(SharedEntityKind, a)
	})
}
