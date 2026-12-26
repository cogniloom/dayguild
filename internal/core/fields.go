package core

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
)

// Field rules restrict existing entity access; they can never grant row access.
// A scoped allow rule makes that field/action an allowlist. Explicit deny wins.
// Identifiers, versions and structural membership are intentionally not secrets.
type FieldRule struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Kind       string            `json:"kind"`
	Field      string            `json:"field"`
	Effect     string            `json:"effect"`
	Actions    []string          `json:"actions"`
	UserID     string            `json:"userId"`
	GroupID    string            `json:"groupId"`
	BaseID     string            `json:"baseId"`
	RecordID   string            `json:"recordId"`
	Conditions []AccessCondition `json:"conditions"`
}

type FieldAccess struct {
	Hidden   []string `json:"hidden"`
	Writable []string `json:"writable"`
}

var recordBusinessFields = []string{"title", "description", "kind", "status", "priority", "assignees", "estimate", "start", "notBefore", "due", "deadline", "progress", "tags"}
var recordDerivedFields = []string{"rollupEstimate", "actualHours", "cost", "forecastCost", "completion", "blocked", "overdue"}
var summaryInputs = map[string][]string{
	"done": {"completion"}, "overdue": {"overdue"}, "blocked": {"blocked"},
	"estimate": {"estimate"}, "actualHours": {"actualHours"}, "cost": {"cost"},
	"forecastCost": {"forecastCost"}, "completion": {"completion"},
}

func canonicalField(field string) string {
	if field == "actual_hours" {
		return "actualHours"
	}
	if has(recordBusinessFields, field) || has(recordDerivedFields, field) || has([]string{"rate", "budget", "id", "key", "baseId", "parentId", "position", "archived"}, field) {
		return field
	}
	return "fields." + strings.TrimPrefix(field, "fields.")
}
func appendUnique(xs []string, x string) []string {
	if !has(xs, x) {
		return append(xs, x)
	}
	return xs
}
func fieldHidden(a *FieldAccess, field string) bool {
	return a != nil && has(a.Hidden, canonicalField(field))
}
func fieldKind(kind string) string {
	if kind == "" {
		return "record"
	}
	return kind
}
func fieldActions(kind string) string {
	switch kind {
	case "record":
		return "records"
	case "base":
		return "bases"
	case "resource":
		return "resources"
	}
	return ""
}

func (t *Tx) fieldDecision(p Principal, kind, action, base, record, field string) AccessDecision {
	kind, field = fieldKind(kind), canonicalField(field)
	d := AccessDecision{Reason: "Entity access is required", Matched: []string{}}
	entity := fieldActions(kind)
	if !has([]string{"read", "write"}, action) || entity == "" {
		return d
	}
	if !t.allowed(p, entity+".read", base, record) || !t.allowed(p, entity+"."+action, base, record) {
		return d
	}
	if kind == "record" && !t.allowed(p, "bases.read", base, "") {
		return d
	}
	if action == "write" && !t.fieldDecision(p, kind, "read", base, record, field).Allowed {
		d.Reason = "Hidden fields cannot be written"
		return d
	}
	policy := t.accessPolicy()
	attrs := map[string]string{"subject.id": p.ID, "subject.role": p.IdentityRole, "resource.id": base, "resource.recordId": record, "context.action": action}
	if attrs["subject.role"] == "" {
		attrs["subject.role"] = p.Role
	}
	for k, v := range policy.SubjectAttributes[p.ID] {
		attrs["subject."+k] = v
	}
	for k, v := range policy.BaseAttributes[base] {
		attrs["resource."+k] = v
	}
	allowlist, allowed, denied := false, false, false
	for _, r := range policy.FieldRules {
		if fieldKind(r.Kind) != kind || canonicalField(r.Field) != field || !has(r.Actions, action) || !t.inBase(r.BaseID, base) || r.RecordID != "" && r.RecordID != record {
			continue
		}
		if r.Effect == "allow" {
			allowlist = true
		}
		if !accessSubject(policy, p, r.UserID, r.GroupID) {
			continue
		}
		matched := true
		for _, c := range r.Conditions {
			if !attributeMatch(c, attrs) {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}
		d.Matched = append(d.Matched, "field-rule:"+r.ID)
		if r.Effect == "deny" {
			denied = true
		} else if r.Effect == "allow" {
			allowed = true
		}
	}
	if denied {
		d.Reason = "An explicit field deny overrides grants"
		return d
	}
	d.Allowed = !allowlist || allowed
	if d.Allowed {
		d.Reason = "Allowed within the entity's access ceiling"
	} else {
		d.Reason = "No matching field allowlist entry"
	}
	return d
}
func (t *Tx) fieldAllowed(p Principal, kind, action, base, record, field string) bool {
	return t.fieldDecision(p, kind, action, base, record, field).Allowed
}

func (t *Tx) fieldCatalog(kind, base string) []string {
	switch kind {
	case "base":
		return []string{"budget"}
	case "resource":
		return []string{"rate"}
	case "record":
		fields := append([]string{}, recordBusinessFields...)
		if b, e := get[Base](t.unrestricted(), "base", base); e == nil {
			for _, f := range b.Fields {
				fields = append(fields, "fields."+f.ID)
			}
		}
		return fields
	}
	return nil
}
func entityScope(kind string, raw json.RawMessage) (base, record string) {
	var x struct {
		ID     string `json:"id"`
		BaseID string `json:"baseId"`
	}
	_ = json.Unmarshal(raw, &x)
	switch kind {
	case "record":
		return x.BaseID, x.ID
	case "base":
		return x.ID, ""
	case "resource":
		return "", x.ID
	}
	return "", ""
}
func readField(m map[string]json.RawMessage, key string) json.RawMessage {
	if strings.HasPrefix(key, "fields.") {
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(m["fields"], &fields)
		return fields[strings.TrimPrefix(key, "fields.")]
	}
	return m[key]
}
func setField(m map[string]json.RawMessage, key string, value json.RawMessage) {
	if strings.HasPrefix(key, "fields.") {
		fields := map[string]json.RawMessage{}
		_ = json.Unmarshal(m["fields"], &fields)
		if fields == nil {
			fields = map[string]json.RawMessage{}
		}
		if len(value) == 0 {
			delete(fields, strings.TrimPrefix(key, "fields."))
		} else {
			fields[strings.TrimPrefix(key, "fields.")] = value
		}
		m["fields"], _ = json.Marshal(fields)
		return
	}
	if len(value) == 0 {
		delete(m, key)
	} else {
		m[key] = value
	}
}
func emptyProjection(v json.RawMessage) bool {
	// The accepted placeholder is independent of the real value. In particular,
	// matching a guessed secret must not turn a forbidden write into a success.
	for _, empty := range []string{"", "null", "0", "false", "\"\"", "[]"} {
		if string(bytes.TrimSpace(v)) == empty {
			return true
		}
	}
	return false
}
func equalField(a, b json.RawMessage) bool {
	if len(a) == 0 && (len(b) == 0 || string(b) == "null") || len(b) == 0 && string(a) == "null" {
		return true
	}
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return bytes.Equal(a, b)
	}
	return bytes.Equal(mustJSON(x), mustJSON(y))
}
func clearFieldProjection(obj Entity) {
	switch v := obj.(type) {
	case *Record:
		v.FieldAccess = nil
	case *Base:
		v.CanPause = nil
		v.FieldAccess = nil
	case *Resource:
		v.FieldAccess = nil
	}
}
func (t *Tx) projectFields(kind string, raw json.RawMessage) json.RawMessage {
	if t.reader == nil || raw == nil || fieldActions(kind) == "" {
		return raw
	}
	p := *t.reader
	base, id := entityScope(kind, raw)
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	a := FieldAccess{Hidden: []string{}, Writable: []string{}}
	for _, field := range t.fieldCatalog(kind, base) {
		if !t.fieldAllowed(p, kind, "read", base, id, field) {
			a.Hidden = append(a.Hidden, field)
			setField(m, field, json.RawMessage("null"))
		}
		if t.fieldAllowed(p, kind, "write", base, id, field) {
			a.Writable = append(a.Writable, field)
		}
	}
	// Formula/rollup fields are never writable, including by the administrator.
	if kind == "record" {
		if b, e := get[Base](t.unrestricted(), "base", base); e == nil {
			for _, f := range b.Fields {
				if f.Type == "formula" || f.Type == "rollup" {
					filtered := []string{}
					for _, key := range a.Writable {
						if key != "fields."+f.ID {
							filtered = append(filtered, key)
						}
					}
					a.Writable = filtered
				}
			}
		}
	}
	m["fieldAccess"] = mustJSON(a)
	return mustJSON(m)
}

func (t *Tx) restoreProjectedRecord(r *Record) error {
	r.FieldAccess = nil
	if t.writer == nil {
		return nil
	}
	var old *Record
	if r.ID != "" {
		var e error
		old, e = get[Record](t.unrestricted(), "record", r.ID)
		if e != nil {
			return e
		}
	}
	var next, previous map[string]json.RawMessage
	_ = json.Unmarshal(mustJSON(r), &next)
	_ = json.Unmarshal(mustJSON(old), &previous)
	for _, field := range t.fieldCatalog("record", r.BaseID) {
		if t.fieldAllowed(*t.writer, "record", "read", r.BaseID, r.ID, field) {
			continue
		}
		if !emptyProjection(readField(next, field)) {
			return Forbidden()
		}
		if old == nil {
			return Forbidden()
		} // Creation must not manufacture hidden mandatory defaults.
		setField(next, field, readField(previous, field))
	}
	return json.Unmarshal(mustJSON(next), r)
}
func (t *Tx) restoreFinancialField(kind string, obj Entity) error {
	clearFieldProjection(obj)
	if t.writer == nil {
		return nil
	}
	raw := mustJSON(obj)
	base, id := entityScope(kind, raw)
	var next, old map[string]json.RawMessage
	_ = json.Unmarshal(raw, &next)
	_ = json.Unmarshal(t.unrestricted().raw(kind, obj.Metadata().ID), &old)
	for _, field := range t.fieldCatalog(kind, base) {
		if t.fieldAllowed(*t.writer, kind, "read", base, id, field) {
			continue
		}
		if !emptyProjection(readField(next, field)) || old == nil {
			return Forbidden()
		}
		setField(next, field, readField(old, field))
	}
	return json.Unmarshal(mustJSON(next), obj)
}
func (t *Tx) authorizeFieldChanges(p Principal, after *Tx, kind string, old, raw json.RawMessage) error {
	if fieldActions(kind) == "" {
		return nil
	}
	source := raw
	if len(source) == 0 || string(source) == "null" {
		source = old
	}
	base, id := entityScope(kind, source)
	oldBase, oldID := entityScope(kind, old)
	var a, b map[string]json.RawMessage
	_ = json.Unmarshal(old, &a)
	_ = json.Unmarshal(raw, &b)
	for _, field := range after.fieldCatalog(kind, base) {
		if a != nil && b != nil && equalField(readField(a, field), readField(b, field)) {
			continue
		}
		if a == nil && emptyProjection(readField(b, field)) {
			continue
		}
		if a != nil && !t.fieldAllowed(p, kind, "write", oldBase, oldID, field) || b != nil && !after.fieldAllowed(p, kind, "write", base, id, field) {
			return Forbidden()
		}
	}
	// Editing a base schema could otherwise change a protected field's meaning,
	// drop its data, or turn a secret field into a publicly visible formula.
	if kind == "base" && !equalField(a["fields"], b["fields"]) {
		for _, r := range all[Record](t.unrestricted(), "record") {
			if r.BaseID == base {
				for _, f := range t.fieldCatalog("record", base) {
					if !t.fieldAllowed(p, "record", "write", base, r.ID, f) {
						return Forbidden()
					}
				}
			}
		}
	}
	return nil
}

func validateFieldRules(t *Tx, p *AccessPolicy) error {
	if len(p.FieldRules) > 1000 {
		return Bad("At most 1,000 field rules are supported.")
	}
	ids := map[string]bool{}
	groups := map[string]bool{}
	for _, g := range p.Groups {
		groups[g.ID] = true
	}
	for i := range p.FieldRules {
		r := &p.FieldRules[i]
		r.Kind = fieldKind(r.Kind)
		r.Field = canonicalField(r.Field)
		if ids[r.ID] || !entityIDPattern.MatchString(r.ID) || !text(r.Name, 120) || !has([]string{"deny", "allow"}, r.Effect) || len(r.Actions) == 0 || len(r.Actions) > 2 || len(r.Conditions) > 20 {
			return Bad("Invalid field rule.")
		}
		ids[r.ID] = true
		seen := map[string]bool{}
		for _, a := range r.Actions {
			if seen[a] || !has([]string{"read", "write"}, a) {
				return Bad("Field actions must be read and/or write.")
			}
			seen[a] = true
		}
		if r.UserID != "" {
			if _, e := get[User](t, "user", r.UserID); e != nil {
				return Bad("Unknown field-rule user.")
			}
		}
		if r.GroupID != "" && !groups[r.GroupID] || r.UserID != "" && r.GroupID != "" {
			return Bad("Choose at most one user or group.")
		}
		if r.BaseID != "" {
			if _, e := get[Base](t, "base", r.BaseID); e != nil {
				return Bad("Unknown field-rule base.")
			}
		}
		if r.Kind == "record" {
			if r.RecordID != "" {
				v, e := get[Record](t, "record", r.RecordID)
				if e != nil || !t.inBase(r.BaseID, v.BaseID) {
					return Bad("Invalid field-rule record scope.")
				}
			}
			if !has(recordBusinessFields, r.Field) && !has(recordDerivedFields, r.Field) {
				found := false
				for _, b := range all[Base](t, "base") {
					if t.inBase(r.BaseID, b.ID) {
						for _, f := range b.Fields {
							if "fields."+f.ID == r.Field {
								found = true
							}
						}
					}
				}
				if !found {
					return Bad("Choose an existing custom field or a supported work field.")
				}
			}
		} else if r.Kind == "base" {
			if r.Field != "budget" || r.RecordID != "" {
				return Bad("Base field rules protect budget.")
			}
		} else if r.Kind == "resource" {
			if r.Field != "rate" || r.BaseID != "" {
				return Bad("Resource field rules protect hourly rate at tenant scope.")
			}
			if r.RecordID != "" {
				if _, e := get[Resource](t, "resource", r.RecordID); e != nil {
					return Bad("Unknown resource.")
				}
			}
		} else {
			return Bad("Unknown field-rule entity kind.")
		}
		for _, c := range r.Conditions {
			valid := func(s string) bool {
				return strings.HasPrefix(s, "subject.") || strings.HasPrefix(s, "resource.") || s == "context.action"
			}
			if !valid(c.Left) || c.Right != "" && !valid(c.Right) || !has([]string{"eq", "neq", "in", "exists", "not_exists"}, c.Op) || len(c.Value) > 500 || len(c.Values) > 100 {
				return Bad("Invalid field-rule condition.")
			}
			for _, v := range c.Values {
				if len(v) > 500 {
					return Bad("Field-rule condition value is too long.")
				}
			}
		}
	}
	return nil
}
func (t *Tx) hasFieldRestrictions(p Principal) bool {
	if len(t.accessPolicy().FieldRules) == 0 {
		return false
	}
	for _, kind := range []string{"record", "base", "resource"} {
		for _, raw := range t.store.docs[kind] {
			base, id := entityScope(kind, raw)
			for _, f := range append(t.fieldCatalog(kind, base), recordDerivedFields...) {
				if !t.fieldAllowed(p, kind, "read", base, id, f) {
					return true
				}
			}
		}
	}
	return false
}
func (t *Tx) hasPlanningRestrictions(p Principal) bool {
	for _, r := range all[Record](t.unrestricted(), "record") {
		for _, f := range []string{"title", "status", "assignees", "estimate", "start", "due", "notBefore", "deadline", "progress", "rollupEstimate", "actualHours", "cost", "forecastCost", "completion", "blocked", "overdue"} {
			if !t.fieldAllowed(p, "record", "read", r.BaseID, r.ID, f) {
				return true
			}
		}
	}
	for _, r := range all[Resource](t.unrestricted(), "resource") {
		if !t.fieldAllowed(p, "resource", "read", "", r.ID, "rate") {
			return true
		}
	}
	return false
}
func (t *Tx) authorizeAutomationFields(rule *Rule, r *Record) error {
	if t.writer == nil {
		return nil
	}
	p := *t.writer
	for _, f := range rule.Conditions {
		if !t.fieldAllowed(p, "record", "read", r.BaseID, r.ID, f.Field) {
			return Forbidden()
		}
	}
	if !t.fieldAllowed(p, "record", "write", r.BaseID, r.ID, rule.ActionField) {
		return Forbidden()
	}
	return nil
}
func (t *Tx) authorizePotentialAutomations(r *Record) error {
	if t.writer == nil {
		return nil
	}
	for _, rule := range all[Rule](t.unrestricted(), "rule") {
		if !rule.Enabled || rule.BaseID != r.BaseID {
			continue
		}
		if !t.fieldAllowed(*t.writer, "record", "read", r.BaseID, r.ID, "status") || t.authorizeAutomationFields(rule, r) != nil {
			return Forbidden()
		}
	}
	return nil
}

// Marshal projections explicitly so a hidden numeric value is null, not a
// misleading zero. The stored entity has no FieldAccess and remains unchanged.
func marshalProjection(value any, a *FieldAccess) ([]byte, error) {
	raw, e := json.Marshal(value)
	if e != nil || a == nil || len(a.Hidden) == 0 {
		return raw, e
	}
	var m map[string]json.RawMessage
	if e = json.Unmarshal(raw, &m); e != nil {
		return nil, e
	}
	for _, field := range a.Hidden {
		if _, exists := m[field]; exists || strings.HasPrefix(field, "fields.") {
			setField(m, field, json.RawMessage("null"))
		}
		if strings.HasPrefix(field, "fields.") {
			var computed map[string]json.RawMessage
			if json.Unmarshal(m["computed"], &computed) == nil && computed != nil {
				computed[strings.TrimPrefix(field, "fields.")] = json.RawMessage("null")
				m["computed"] = mustJSON(computed)
			}
		}
	}
	return json.Marshal(m)
}
func (r Record) MarshalJSON() ([]byte, error) {
	type plain Record
	return marshalProjection(plain(r), r.FieldAccess)
}
func (r Base) MarshalJSON() ([]byte, error) {
	type plain Base
	return marshalProjection(plain(r), r.FieldAccess)
}
func (r Resource) MarshalJSON() ([]byte, error) {
	type plain Resource
	return marshalProjection(plain(r), r.FieldAccess)
}
func (r Computed) MarshalJSON() ([]byte, error) {
	// A promoted embedded Record.MarshalJSON would otherwise swallow all of the
	// computed fields. The explicit alias preserves the entire response shape.
	type plainRecord Record
	wire := struct {
		plainRecord
		Actions            []string       `json:"actions"`
		RollupEstimate     float64        `json:"rollupEstimate"`
		ActualHours        float64        `json:"actualHours"`
		Cost               float64        `json:"cost"`
		ForecastCost       float64        `json:"forecastCost"`
		Completion         float64        `json:"completion"`
		ChildCount         int            `json:"childCount"`
		Depth              int            `json:"depth"`
		Blocked            bool           `json:"blocked"`
		PausedPrerequisite bool           `json:"pausedPrerequisite,omitempty"`
		Overdue            bool           `json:"overdue"`
		ComputedFields     map[string]any `json:"computed"`
		FieldErrors        []string       `json:"fieldErrors"`
	}{plainRecord(r.Record), r.Actions, r.RollupEstimate, r.ActualHours, r.Cost, r.ForecastCost, r.Completion, r.ChildCount, r.Depth, r.Blocked, r.PausedPrerequisite, r.Overdue, r.ComputedFields, r.FieldErrors}
	return marshalProjection(wire, r.FieldAccess)
}
func (s Summary) MarshalJSON() ([]byte, error) {
	type plain Summary
	return marshalProjection(plain(s), &FieldAccess{Hidden: s.Hidden})
}

func authorizeQueryFields(rows map[string]*Computed, bases map[string]bool, q Query) error {
	for _, r := range rows {
		if !bases[r.BaseID] || r.Archived != q.ShowArchived {
			continue
		}
		fields := []string{q.SortBy}
		for _, f := range q.Filters {
			fields = append(fields, f.Field)
		}
		for _, f := range fields {
			if f == "" {
				continue
			}
			if f == "estimate" {
				f = "rollupEstimate"
			}
			if fieldHidden(r.FieldAccess, f) {
				return Forbidden()
			}
		}
	}
	return nil
}

// Propagate unavailable inputs through every derived value using policy and
// visible graph structure, never the hidden values or a formula's branch result.
func (t *Tx) protectComputed(out map[string]*Computed, bs map[string]*Base, children map[string][]string, deps []*Dependency, res map[string]*Resource) {
	if t.reader == nil {
		return
	}
	p := *t.reader
	state := map[string]int{}
	missing := map[string]bool{}
	var unavailable func(string, string, int) bool
	unavailable = func(id, field string, depth int) bool {
		r := out[id]
		if r == nil {
			return false
		}
		field = canonicalField(field)
		key := id + "/" + field
		if state[key] == 2 {
			return missing[key]
		}
		if state[key] == 1 || depth > 80 {
			return true
		}
		state[key] = 1
		bad := fieldHidden(r.FieldAccess, field) || !t.fieldAllowed(p, "record", "read", r.BaseID, id, field)
		require := func(fid string) {
			if unavailable(id, fid, depth+1) {
				bad = true
			}
		}
		requireChildren := func(fid string) {
			for _, cid := range children[id] {
				if unavailable(cid, fid, depth+1) {
					bad = true
				}
			}
		}
		switch field {
		case "rollupEstimate":
			if len(children[id]) == 0 {
				require("estimate")
			} else {
				requireChildren(field)
			}
		case "completion":
			if len(children[id]) == 0 {
				require("status")
				require("progress")
			} else {
				requireChildren("completion")
				requireChildren("rollupEstimate")
			}
		case "overdue":
			require("due")
			require("completion")
		case "blocked":
			for _, d := range deps {
				if d.To == id && unavailable(d.From, "completion", depth+1) {
					bad = true
				}
			}
		case "actualHours":
			if len(children[id]) > 0 {
				requireChildren(field)
			} else if !t.allowed(p, "time.read", r.BaseID, id) {
				bad = true
			}
		case "cost", "forecastCost":
			if len(children[id]) > 0 {
				requireChildren(field)
			} else {
				if field == "cost" {
					require("actualHours")
				} else {
					require("estimate")
					require("assignees")
				}
				// Conservative across the tenant directory: the presence/absence
				// of a hidden rate or time entry cannot select a visible result.
				if !t.allowed(p, "resources.read", "", "") {
					bad = true
				}
				for _, resource := range res {
					if fieldHidden(resource.FieldAccess, "rate") {
						bad = true
					}
				}
			}
		default:
			if strings.HasPrefix(field, "fields.") {
				if b := bs[r.BaseID]; b != nil {
					for _, f := range b.Fields {
						if field != "fields."+f.ID {
							continue
						}
						if f.Type == "formula" {
							vars, e := FormulaVariables(f.Formula)
							if e != nil {
								continue
							}
							for _, v := range vars {
								switch v {
								case "estimate":
									v = "rollupEstimate"
								case "progress":
									v = "completion"
								}
								require(v)
							}
						}
						if f.Type == "rollup" {
							related := children[id]
							if f.RelationField != "children" {
								require("fields." + f.RelationField)
								related = stringsFrom(r.Fields[f.RelationField])
							}
							if f.Aggregate != "count" {
								for _, cid := range related {
									if out[cid] == nil || out[cid].Archived {
										continue
									}
									target := f.TargetField
									if target == "estimate" {
										target = "rollupEstimate"
									}
									if target == "progress" {
										target = "completion"
									}
									if unavailable(cid, target, depth+1) {
										bad = true
									}
								}
							}
						}
					}
				}
			}
		}
		state[key] = 2
		missing[key] = bad
		return bad
	}
	for _, r := range out {
		if r.FieldAccess == nil {
			r.FieldAccess = &FieldAccess{Hidden: []string{}, Writable: []string{}}
		}
		fields := append([]string{}, recordDerivedFields...)
		if b := bs[r.BaseID]; b != nil {
			for _, f := range b.Fields {
				fields = append(fields, "fields."+f.ID)
			}
		}
		for _, field := range fields {
			if unavailable(r.ID, field, 0) {
				r.FieldAccess.Hidden = appendUnique(r.FieldAccess.Hidden, field)
				if strings.HasPrefix(field, "fields.") {
					r.ComputedFields[strings.TrimPrefix(field, "fields.")] = nil
				}
			}
		}
		if len(r.FieldAccess.Hidden) > 0 {
			r.FieldErrors = []string{}
		} // Do not leak validation details from a hidden dependency.
		sort.Strings(r.FieldAccess.Hidden)
	}
}

// Validation must not become a yes/no oracle for a value a writer cannot read.
// Coupled constraints require access to every input before evaluating the rule.
func (t *Tx) authorizeValidationInputs(r, old *Record) error {
	if t.writer == nil {
		return nil
	}
	p := *t.writer
	readable := func(f string) bool { return t.fieldAllowed(p, "record", "read", r.BaseID, r.ID, f) }
	if old != nil {
		if (old.Start != r.Start || old.Due != r.Due) && (!readable("start") || !readable("due")) {
			return Forbidden()
		}
		if old.ParentID != r.ParentID && (!readable("estimate") || !t.fieldAllowed(p, "record", "write", r.BaseID, r.ID, "estimate")) {
			return Forbidden()
		}
	}
	if b, e := get[Base](t.unrestricted(), "base", r.BaseID); e == nil {
		for _, status := range b.Statuses {
			if status.WIP > 0 {
				for _, peer := range all[Record](t.unrestricted(), "record") {
					if peer.BaseID == b.ID && !t.fieldAllowed(p, "record", "read", b.ID, peer.ID, "status") {
						return Forbidden()
					}
				}
			}
		}
	}
	return nil
}

// effectiveFieldDecision powers the administrator simulator with the same
// derived projection used by data reads, rather than reporting a static grant
// for a formula whose input is unavailable.
func (t *Tx) effectiveFieldDecision(p Principal, kind, action, base, record, field string) AccessDecision {
	kind, field = fieldKind(kind), canonicalField(field)
	if kind == "record" && record != "" {
		r, e := get[Record](t.unrestricted(), "record", record)
		if e != nil || !t.inBase(base, r.BaseID) {
			return AccessDecision{Reason: "Unknown or mismatched record scope", Matched: []string{}}
		}
		base = r.BaseID
	}
	d := t.fieldDecision(p, kind, action, base, record, field)
	catalog := t.fieldCatalog(kind, base)
	if kind == "record" {
		catalog = append(catalog, recordDerivedFields...)
	}
	if !has(catalog, field) {
		d.Allowed = false
		d.Reason = "Unknown field for this scope"
		return d
	}
	calculated := kind == "record" && has(recordDerivedFields, field)
	if kind == "record" {
		if b, e := get[Base](t.unrestricted(), "base", base); e == nil {
			for _, f := range b.Fields {
				if "fields."+f.ID == field && (f.Type == "formula" || f.Type == "rollup") {
					calculated = true
				}
			}
		}
	}
	if action == "write" && calculated {
		d.Allowed = false
		d.Reason = "Calculated fields are read-only"
		return d
	}
	if !d.Allowed || kind != "record" {
		return d
	}
	if record == "" && calculated {
		d.Allowed = false
		d.Reason = "Choose a work item to evaluate its calculated inputs"
		return d
	}
	if record != "" {
		view := &Tx{store: t.store, changes: t.changes, reader: &p, policy: t.policy}
		rows := compute(view)
		r := rows[record]
		if r == nil || fieldHidden(r.FieldAccess, field) {
			d.Allowed = false
			d.Reason = "Unavailable because the work item or a source value is restricted"
		}
	}
	return d
}
