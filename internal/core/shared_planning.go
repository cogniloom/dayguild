package core

import (
	"encoding/json"
	"strings"
	"time"
)

// ApplySharedOperations applies the supported schedule edits inside the caller's
// transaction. Unsupported commands fail before any durable changes commit.
func ApplySharedOperations(t *Tx, p Principal, operations []SharedOperation) error {
	for _, op := range operations {
		if op.Op == "records.save" {
			r, e := input[Record](op.Input)
			if e != nil {
				return e
			}
			raw, _ := json.Marshal(r)
			if !t.canEntity(p, "record", raw, true) {
				return Forbidden()
			}
			if r.ID != "" && !t.canRecord(p, r.ID, true) {
				return Forbidden()
			}
			if e = t.restoreProjectedRecord(r); e != nil {
				return e
			}
			if _, e = saveRecord(t, r); e != nil {
				return e
			}
			continue
		}
		if op.Op == "documents.save" {
			d, e := input[Document](op.Input)
			if e != nil {
				return e
			}
			raw, _ := json.Marshal(d)
			if !t.canEntity(p, "document", raw, true) {
				return Forbidden()
			}
			if d.ID != "" {
				old, e := get[Document](t, "document", d.ID)
				if e != nil {
					return e
				}
				raw, _ = json.Marshal(old)
				if !t.canEntity(p, "document", raw, true) || old.BaseID != d.BaseID {
					return Forbidden()
				}
			}
			if !text(d.Title, 240) || len(d.Body) > 200000 {
				return Bad("A document title is required; documents support up to 200 KB of text.")
			}
			if _, e = get[Base](t, "base", d.BaseID); e != nil {
				return e
			}
			if e = t.put("document", d); e != nil {
				return e
			}
			continue
		}
		if op.Op != "records.schedule" {
			return Bad("Unsupported planning operation: " + op.Op)
		}
		a, e := input[struct {
			ID      string `json:"id"`
			Version int64  `json:"version"`
			Start   string `json:"start"`
			Due     string `json:"due"`
		}](op.Input)
		if e != nil {
			return e
		}
		if !t.canRecord(p, a.ID, true) {
			return Bad("Record access denied.")
		}
		r, e := get[Record](t, "record", a.ID)
		if e != nil {
			return e
		}
		if r.Version != a.Version {
			return Conflict()
		}
		if _, e = date(a.Start); e != nil {
			return e
		}
		if _, e = date(a.Due); e != nil {
			return e
		}
		if a.Due < a.Start {
			return Bad("Due date precedes start.")
		}
		r.Start = a.Start
		r.Due = a.Due
		if e = t.put("record", r); e != nil {
			return e
		}
	}
	return nil
}

func (s *Service) PlanningCommand(p Principal, op string, data json.RawMessage) (any, error) {
	return s.planningCommand(p, op, data, nil)
}
func (s *Service) planningCommand(p Principal, op string, data json.RawMessage, call *mutationCall) (any, error) {
	if strings.HasPrefix(op, "conversations.") || strings.HasPrefix(op, "skills.") || op == "planning.list" || op == "planning.get" {
		return s.planningCRUD(p, op, data, call)
	}
	if op == "planning.preview" {
		a, e := input[struct {
			BaseID     string            `json:"baseId"`
			Revision   int64             `json:"revision"`
			Operations []SharedOperation `json:"operations"`
		}](data)
		if e != nil {
			return nil, e
		}
		var out any
		e = s.writeRequest(p, call, &out, func(t *Tx) error {
			if !t.allowed(p, "documents.write", a.BaseID, "") || !t.allowed(p, "documents.read", a.BaseID, "") || !t.allowed(p, "bases.read", a.BaseID, "") {
				return Bad("Planning access denied.")
			}
			if a.Revision != t.store.revision {
				return Conflict()
			}
			if e := planningTargetsInBase(t, a.BaseID, a.Operations); e != nil {
				return e
			}
			preview := *t
			preview.changes = map[string]json.RawMessage{}
			if e := ApplySharedOperations(&preview, p, a.Operations); e != nil {
				return e
			}

			payload, _ := json.Marshal(map[string]any{"revision": a.Revision + 1, "operations": a.Operations})
			item := &SharedItem{Meta: Meta{ID: ID()}, BaseID: a.BaseID, Kind: "proposal", OwnerID: p.ID, CreatedBy: p.ID, UpdatedBy: p.ID, Payload: payload}
			if e := s.sealPlanningOperations(item, a.Operations, ""); e != nil {
				return e
			}
			if e := t.put(SharedEntityKind, item); e != nil {
				return e
			}
			out = SharedView{Meta: item.Meta, BaseID: item.BaseID, Kind: item.Kind, Payload: payload}
			return nil
		})
		return out, e
	}
	if op == "planning.apply" {
		a, e := input[struct {
			ID       string `json:"id"`
			Version  int64  `json:"version"`
			Revision int64  `json:"revision"`
		}](data)
		if e != nil {
			return nil, e
		}
		var out any
		e = s.writeRequest(p, call, &out, func(t *Tx) error {
			item, e := sharedGet(t, a.ID)
			if e != nil {
				return e
			}
			if item.Kind != "proposal" || item.Archived {
				return Bad("Active proposal required.")
			}
			if item.Version != a.Version || a.Revision != t.store.revision {
				return Conflict()
			}
			if !t.allowed(p, "bases.read", item.BaseID, "") || !t.allowed(p, "documents.read", item.BaseID, "") || !t.allowed(p, "documents.write", item.BaseID, "") {
				return Bad("Planning access denied.")
			}
			var v struct {
				Revision   int64             `json:"revision"`
				Operations []SharedOperation `json:"operations"`
			}
			if e = json.Unmarshal(item.Payload, &v); e != nil {
				return e
			}
			if item.Private != "" {
				_, ops, e := s.openPlanningOperations(item)
				if e != nil {
					return e
				}
				v.Operations = ops
			}
			if v.Revision != a.Revision {
				return Conflict()
			}
			if e = planningTargetsInBase(t, item.BaseID, v.Operations); e != nil {
				return e
			}
			if e = ApplySharedOperations(t, p, v.Operations); e != nil {
				return e
			}
			item.Archived = true
			out = map[string]any{"applied": true}
			return t.put(SharedEntityKind, item)
		})
		return out, e
	}
	return nil, Bad("Unknown planning command.")
}

// ScheduleSkills reserves UTC occurrences and creates reviewable proposals.
func (s *Service) ScheduleSkills(now time.Time) error {
	var skills []*SharedItem
	if e := s.Store.Read(func(t *Tx) error { skills = all[SharedItem](t, SharedEntityKind); return nil }); e != nil {
		return e
	}
	for _, skill := range skills {
		if skill.Kind != "skill" || skill.Archived {
			continue
		}
		var v struct {
			Enabled  bool `json:"enabled"`
			Schedule struct {
				Frequency string `json:"frequency"`
				Timezone  string `json:"timezone"`
				NextAt    string `json:"nextAt"`
			} `json:"schedule"`
			Operations []SharedOperation `json:"operations"`
			Sources    []SharedSource    `json:"sources"`
			Execution  struct {
				Enabled      bool   `json:"enabled"`
				RoleID       string `json:"roleId"`
				ConnectionID string `json:"connectionId"`
				RecordID     string `json:"recordId"`
			} `json:"execution"`
		}
		if json.Unmarshal(skill.Payload, &v) != nil || !v.Enabled {
			continue
		}
		due, e := time.Parse(time.RFC3339, v.Schedule.NextAt)
		if e != nil || due.After(now) {
			continue
		}
		loc, e := time.LoadLocation(v.Schedule.Timezone)
		if e != nil {
			continue
		}
		days := 1
		if v.Schedule.Frequency == "weekly" {
			days = 7
		} else if v.Schedule.Frequency != "daily" {
			continue
		}
		p, _, e := s.LocalIdentity(skill.OwnerID)
		if e != nil {
			continue
		}
		e = s.Store.Write(p, func(t *Tx) error {
			current, e := sharedGet(t, skill.ID)
			if e != nil {
				return e
			}
			if current.Version != skill.Version {
				return nil
			}
			raw, _ := json.Marshal(current)
			if !t.canEntity(p, SharedEntityKind, raw, true) || !planningSourcesAllowed(t, p, current) {
				return nil
			}
			// A paused source configured on the role should defer only this
			// skill, without consuming its occurrence or blocking other skills.
			if v.Execution.Enabled && pausedRunProject(t, skill.BaseID, v.Execution.RoleID, v.Sources) != "" {
				return nil
			}
			key := skill.ID + "/" + due.UTC().Format(time.RFC3339)
			for _, i := range sharedList(t, skill.BaseID, "occurrence", skill.ID) {
				if i.Key == key {
					return nil
				}
			}
			next := due.In(loc).AddDate(0, 0, days)
			for !next.After(now) {
				next = next.AddDate(0, 0, days)
			}
			var payload map[string]any
			if e = json.Unmarshal(current.Payload, &payload); e != nil {
				return e
			}
			schedule := payload["schedule"].(map[string]any)
			schedule["nextAt"] = next.Format(time.RFC3339)
			current.Payload, _ = json.Marshal(payload)
			content, privateOps, e := s.openPlanningOperations(current)
			if e != nil {
				return e
			}
			if privateOps != nil {
				v.Operations = privateOps
			}
			if now.Sub(due) < 24*time.Hour && v.Execution.Enabled {
				if _, e = s.EnqueueAgentRun(t, p, AgentRunInput{BaseID: skill.BaseID, RecordID: v.Execution.RecordID, RoleID: v.Execution.RoleID, ConnectionID: v.Execution.ConnectionID, Sources: v.Sources, Input: content, DeadlineSeconds: 300}); e != nil {
					return e
				}
			}
			if now.Sub(due) < 24*time.Hour && !v.Execution.Enabled {
				proposalPayload, _ := json.Marshal(map[string]any{"revision": t.store.revision + 1, "operations": v.Operations})
				proposal := &SharedItem{Meta: Meta{ID: ID()}, BaseID: skill.BaseID, Kind: "proposal", ParentID: skill.ID, OwnerID: p.ID, CreatedBy: p.ID, UpdatedBy: p.ID, Payload: proposalPayload}
				if e = s.sealPlanningOperations(proposal, v.Operations, ""); e != nil {
					return e
				}
				if e = t.put(SharedEntityKind, proposal); e != nil {
					return e
				}
			}
			occurrence := &SharedItem{BaseID: skill.BaseID, Kind: "occurrence", ParentID: skill.ID, OwnerID: p.ID, CreatedBy: p.ID, UpdatedBy: p.ID, Key: key, Payload: json.RawMessage(`{}`)}
			if e = t.put(SharedEntityKind, occurrence); e != nil {
				return e
			}
			return t.put(SharedEntityKind, current)
		})
		if e != nil {
			return e
		}
	}
	return nil
}

func (s *Service) planningCRUD(p Principal, op string, data json.RawMessage, call *mutationCall) (any, error) {
	kind := "conversation"
	if strings.HasPrefix(op, "planning.") {
		kind = "proposal"
	}
	if strings.HasPrefix(op, "skills.") {
		kind = "skill"
	}
	authorize := func(t *Tx, i *SharedItem, write bool) bool {
		raw, _ := json.Marshal(i)
		return t.canEntity(p, SharedEntityKind, raw, write)
	}
	if strings.HasSuffix(op, ".get") {
		a, e := input[SharedGetInput](data)
		if e != nil {
			return nil, e
		}
		var out SharedView
		e = s.Store.ReadAs(p, func(t *Tx) error {
			i, e := sharedGet(t, a.ID)
			if e != nil {
				return e
			}
			if (i.Kind != kind && !(kind == "conversation" && i.Kind == "message")) || !authorize(t, i, false) || !planningSourcesAllowed(t, p, i) {
				return Missing()
			}
			body, e := s.sharedContent(i)
			if e != nil {
				return e
			}
			out = sharedView(i, body)
			if i.Kind == "skill" || i.Kind == "proposal" {
				content, ops, e := s.openPlanningOperations(i)
				if e != nil {
					return e
				}
				out.Content = content
				if ops != nil {
					var payload map[string]any
					json.Unmarshal(out.Payload, &payload)
					payload["operations"] = ops
					out.Payload, _ = json.Marshal(payload)
				}
			}
			return nil
		})
		return out, e
	}
	if strings.HasSuffix(op, ".list") {
		a, e := input[SharedListInput](data)
		if e != nil {
			return nil, e
		}
		if kind == "conversation" && a.Kind == "message" {
			kind = "message"
		}
		out := []SharedView{}
		e = s.Store.ReadAs(p, func(t *Tx) error {
			for _, i := range sharedList(t, a.BaseID, kind, a.ParentID) {
				if authorize(t, i, false) && planningSourcesAllowed(t, p, i) && i.Archived == a.Archived {
					out = append(out, sharedView(i, ""))
				}
			}
			return nil
		})
		return map[string]any{"items": out}, e
	}
	if !strings.HasSuffix(op, ".save") && !strings.HasSuffix(op, ".message") {
		return nil, Bad("Unknown planning command.")
	}
	a, e := input[SharedWriteInput](data)
	if e != nil {
		return nil, e
	}
	if strings.HasSuffix(op, ".message") {
		kind = "message"
		if a.ID != "" || a.Version != 0 {
			return nil, Bad("Messages are append-only.")
		}
	}
	var out any
	e = s.writeRequest(p, call, &out, func(t *Tx) error {
		i := &SharedItem{Meta: Meta{ID: ID()}, BaseID: a.BaseID, Kind: kind, ParentID: a.ParentID, RecordID: a.RecordID, OwnerID: p.ID, CreatedBy: p.ID, UpdatedBy: p.ID, Payload: a.Payload}
		if a.ID != "" {
			old, e := sharedGet(t, a.ID)
			if e != nil {
				return e
			}
			if old.Kind != kind || old.BaseID != a.BaseID || old.Version != a.Version {
				return Conflict()
			}
			i = old
			i.Payload = a.Payload
			i.UpdatedBy = p.ID
		} else if a.Version != 0 {
			return Conflict()
		}
		if _, e := get[Base](t, "base", a.BaseID); e != nil {
			return e
		}
		if !authorize(t, i, true) {
			return Bad("Planning access denied.")
		}
		if kind == "message" {
			parent, e := sharedGet(t, a.ParentID)
			if e != nil {
				return e
			}
			if parent.Kind != "conversation" || parent.BaseID != a.BaseID || !authorize(t, parent, true) {
				return Bad("Invalid conversation.")
			}
		}
		if !planningSourcesAllowed(t, p, i) {
			return Forbidden()
		}
		if !json.Valid(a.Payload) {
			return Bad("Invalid metadata.")
		}
		if kind == "skill" {
			var v struct {
				Operations []SharedOperation `json:"operations"`
			}
			if e := json.Unmarshal(i.Payload, &v); e != nil {
				return e
			}
			if e := s.sealPlanningOperations(i, v.Operations, a.Content); e != nil {
				return e
			}
		} else if e := s.sharedSeal(i, a.Content); e != nil {
			return e
		}
		if e := t.put(SharedEntityKind, i); e != nil {
			return e
		}
		out = sharedView(i, a.Content)
		return nil
	})
	return out, e
}

// planningSourcesAllowed withholds the whole object when any citation is revoked.
func planningSourcesAllowed(t *Tx, p Principal, i *SharedItem) bool {
	var v struct {
		Sources   []SharedSource `json:"sources"`
		Citations []SharedSource `json:"citations"`
	}
	if json.Unmarshal(i.Payload, &v) != nil {
		return false
	}

	check := func(src SharedSource, citation bool) bool {
		raw := t.unrestricted().raw(src.Kind, src.ID)
		var m struct {
			Meta
			BaseID string `json:"baseId"`
			Kind   string `json:"kind"`
		}
		if json.Unmarshal(raw, &m) != nil || m.BaseID != src.BaseID || !t.canEntity(p, src.Kind, raw, false) {
			return false
		}
		// A run citation links durable evidence, whose lifecycle changes its version.
		// Source snapshots and all other citations retain exact version semantics.
		if citation && src.Kind == SharedEntityKind && m.Kind == "run" {
			var run SharedItem
			if json.Unmarshal(raw, &run) != nil {
				return false
			}
			for _, source := range runPayload(&run).Sources {
				sourceRaw := t.unrestricted().raw(source.Kind, source.ID)
				var metadata struct {
					Meta
					BaseID string `json:"baseId"`
				}
				if json.Unmarshal(sourceRaw, &metadata) != nil || metadata.BaseID != source.BaseID || metadata.Version != source.Version || !t.canEntity(p, source.Kind, sourceRaw, false) {
					return false
				}
			}
			return true
		}
		return m.Version == src.Version
	}
	for _, src := range v.Sources {
		if !check(src, false) {
			return false
		}
	}
	for _, src := range v.Citations {
		if !check(src, true) {
			return false
		}
	}

	return true
}

func planningTargetsInBase(t *Tx, base string, ops []SharedOperation) error {
	for _, op := range ops {
		var v struct {
			ID     string `json:"id"`
			BaseID string `json:"baseId"`
		}
		if e := json.Unmarshal(op.Input, &v); e != nil {
			return e
		}
		if op.Op == "records.schedule" {
			r, e := get[Record](t, "record", v.ID)
			if e != nil {
				return e
			}
			v.BaseID = r.BaseID
		}
		if v.BaseID != base {
			return Bad("Proposal targets must belong to its base.")
		}
	}
	return nil
}

type planningPrivate struct {
	Content    string            `json:"content"`
	Operations []SharedOperation `json:"operations"`
}

func (s *Service) sealPlanningOperations(i *SharedItem, ops []SharedOperation, content string) error {
	var payload map[string]json.RawMessage
	if e := json.Unmarshal(i.Payload, &payload); e != nil {
		return e
	}
	delete(payload, "operations")
	i.Payload, _ = json.Marshal(payload)
	body, _ := json.Marshal(planningPrivate{content, ops})
	return s.sharedSeal(i, string(body))
}
func (s *Service) openPlanningOperations(i *SharedItem) (string, []SharedOperation, error) {
	body, e := s.sharedContent(i)
	if e != nil {
		return "", nil, e
	}
	var v planningPrivate
	if json.Unmarshal([]byte(body), &v) != nil {
		return body, nil, nil
	}
	return v.Content, v.Operations, nil
}
