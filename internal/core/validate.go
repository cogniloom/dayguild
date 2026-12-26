package core

import (
	"fmt"
	"math"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
)

var entityIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)
var currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)
var identifier = regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)
var colorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
var prefixPattern = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,7}$`)
var priorities = map[string]bool{"urgent": true, "high": true, "normal": true, "low": true, "none": true}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
func text(s string, max int) bool {
	return strings.TrimSpace(s) != "" && len(s) <= max && !strings.ContainsRune(s, 0)
}
func validURL(s string) bool {
	u, e := url.Parse(s)
	return e == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil
}
func validateBase(t *Tx, b *Base) error {
	if b.Paused && b.Kind != "project" {
		return Bad("Only projects can be paused.")
	}
	if !text(b.Name, 120) || !prefixPattern.MatchString(b.Prefix) || !colorPattern.MatchString(b.Color) {
		return Bad("Provide a base name, a 2–8 character uppercase prefix, and a valid colour.")
	}
	if len(b.Description) > 10000 || !finite(b.Budget) || b.Budget < 0 || !currencyPattern.MatchString(b.Currency) {
		return Bad("Invalid description, budget or currency.")
	}
	if b.Kind != "portfolio" && b.Kind != "project" && b.Kind != "product" && b.Kind != "custom" {
		return Bad("Unknown base type.")
	}
	for _, other := range all[Base](t, "base") {
		if other.ID != b.ID && other.Currency != b.Currency {
			return Bad("All bases use one workspace currency. Currency conversion is not applied to resource rates or budgets.")
		}
		if other.ID != b.ID && other.Prefix == b.Prefix {
			return Bad("A base with this key prefix already exists.")
		}
	}
	if b.ParentID != "" {
		seen := map[string]bool{b.ID: true}
		id := b.ParentID
		for id != "" {
			if seen[id] {
				return Bad("Base hierarchy cannot contain a cycle.")
			}
			seen[id] = true
			p, e := get[Base](t, "base", id)
			if e != nil {
				return e
			}
			id = p.ParentID
		}
	}
	if len(b.Statuses) == 0 || len(b.Statuses) > 30 || len(b.Types) == 0 || len(b.Types) > 30 || len(b.Fields) > 100 {
		return Bad("A base needs 1–30 statuses and item types, and supports up to 100 custom fields.")
	}
	statuses := map[string]bool{}
	for _, s := range b.Statuses {
		if !identifier.MatchString(s.ID) || statuses[s.ID] || !text(s.Name, 60) || !colorPattern.MatchString(s.Color) || (s.Category != "todo" && s.Category != "active" && s.Category != "done") || s.WIP < 0 || s.WIP > 100000 {
			return Bad("Invalid or duplicated workflow status.")
		}
		statuses[s.ID] = true
	}
	types := map[string]bool{}
	for _, v := range b.Types {
		if !identifier.MatchString(v) || types[v] {
			return Bad("Item types must have unique lowercase identifiers.")
		}
		types[v] = true
	}
	fields := map[string]Field{}
	for _, f := range b.Fields {
		if !identifier.MatchString(f.ID) || !text(f.Name, 80) {
			return Bad("Custom field names and identifiers are required.")
		}
		if _, ok := fields[f.ID]; ok {
			return Bad("Duplicate custom field identifier.")
		}
		switch f.Type {
		case "text", "number", "date", "select", "multiselect", "checkbox", "url", "relation", "formula", "rollup":
		default:
			return Bad("Unsupported custom field type.")
		}
		if f.Type == "select" || f.Type == "multiselect" {
			if len(f.Options) == 0 || len(f.Options) > 100 {
				return Bad("Select fields need 1–100 options.")
			}
			seen := map[string]bool{}
			for _, opt := range f.Options {
				if !text(opt, 100) || seen[opt] {
					return Bad("Select options must be non-empty and unique.")
				}
				seen[opt] = true
			}
		}
		fields[f.ID] = f
	}
	allowed := map[string]bool{"estimate": true, "progress": true, "actual_hours": true}
	for id := range fields {
		allowed[id] = true
	}
	refs := map[string][]string{}
	for _, f := range b.Fields {
		if f.Type == "formula" {
			vars, e := FormulaVariables(f.Formula)
			if e != nil {
				return e
			}
			for _, v := range vars {
				if !allowed[v] {
					return Bad("Formula references unknown field: " + v)
				}
			}
			refs[f.ID] = vars
		}
		if f.Type == "rollup" {
			if f.RelationField != "children" {
				ref, ok := fields[f.RelationField]
				if !ok || ref.Type != "relation" {
					return Bad("Rollup must reference a relation field or children.")
				}
			}
			if f.Aggregate != "sum" && f.Aggregate != "count" && f.Aggregate != "avg" && f.Aggregate != "min" && f.Aggregate != "max" {
				return Bad("Unknown rollup aggregation.")
			}
		}
	}
	seen, active := map[string]bool{}, map[string]bool{}
	var visit func(string) error
	visit = func(id string) error {
		if active[id] {
			return Bad("Custom formulas cannot contain circular references.")
		}
		if seen[id] {
			return nil
		}
		active[id] = true
		for _, v := range refs[id] {
			if e := visit(v); e != nil {
				return e
			}
		}
		active[id] = false
		seen[id] = true
		return nil
	}
	for id := range refs {
		if e := visit(id); e != nil {
			return e
		}
	}
	for from, tos := range b.Transitions {
		if !statuses[from] {
			return Bad("Workflow transition references an unknown status.")
		}
		for _, to := range tos {
			if !statuses[to] {
				return Bad("Workflow transition references an unknown status.")
			}
		}
	}
	for _, r := range all[Record](t, "record") {
		if r.BaseID != b.ID {
			continue
		}
		if !statuses[r.Status] || !types[r.Kind] {
			return Bad("A status or item type is still used by existing records.")
		}
		for _, f := range b.Fields {
			if f.Required {
				if e := validateValue(t, f, r.Fields[f.ID]); e != nil {
					return Bad(r.Key + ": " + e.Error())
				}
			}
		}
		for id, v := range r.Fields {
			f, ok := fields[id]
			if !ok && v != nil && v != "" {
				return Bad("Field " + id + " still contains data; clear it before removing the field.")
			}
			if ok {
				if e := validateValue(t, f, v); e != nil {
					return Bad(r.Key + ": " + e.Error())
				}
			}
		}
	}
	return nil
}
func validateValue(t *Tx, f Field, v any) error {
	if v == nil || v == "" {
		if f.Required && f.Type != "formula" && f.Type != "rollup" {
			return Bad(f.Name + " is required.")
		}
		return nil
	}
	fail := func() error { return Bad("Invalid value for " + f.Name + " (" + f.Type + ").") }
	switch f.Type {
	case "text":
		s, ok := v.(string)
		if !ok || len(s) > 10000 {
			return fail()
		}
	case "url":
		s, ok := v.(string)
		if !ok || !validURL(s) {
			return fail()
		}
	case "date":
		s, ok := v.(string)
		if !ok {
			return fail()
		}
		if _, e := date(s); e != nil {
			return fail()
		}
	case "number":
		x, ok := v.(float64)
		if !ok || !finite(x) {
			return fail()
		}
	case "checkbox":
		if _, ok := v.(bool); !ok {
			return fail()
		}
	case "select":
		s, ok := v.(string)
		if !ok {
			return fail()
		}
		valid := false
		for _, o := range f.Options {
			if o == s {
				valid = true
			}
		}
		if !valid {
			return fail()
		}
	case "multiselect", "relation":
		vals, ok := v.([]any)
		if !ok {
			if s, yes := v.([]string); yes {
				vals = make([]any, len(s))
				for i, v := range s {
					vals[i] = v
				}
			} else {
				return fail()
			}
		}
		if len(vals) > 100 {
			return fail()
		}
		if f.Required && len(vals) == 0 {
			return fail()
		}
		seen := map[string]bool{}
		for _, v := range vals {
			s, ok := v.(string)
			if !ok || seen[s] {
				return fail()
			}
			seen[s] = true
			if f.Type == "relation" {
				if _, e := get[Record](t, "record", s); e != nil {
					return fail()
				}
			} else {
				valid := false
				for _, o := range f.Options {
					if o == s {
						valid = true
					}
				}
				if !valid {
					return fail()
				}
			}
		}
	case "formula", "rollup":
		return Bad("Calculated fields are read-only.")
	}
	return nil
}
func validateRecord(t *Tx, r, old *Record) error {
	b, e := get[Base](t, "base", r.BaseID)
	if e != nil {
		return e
	}
	if b.Archived {
		return Bad("This base is archived.")
	}
	if !text(r.Title, 240) || len(r.Description) > 100000 {
		return Bad("A title of at most 240 characters is required.")
	}
	if !priorities[r.Priority] {
		return Bad("Unknown priority.")
	}
	if !finite(r.Estimate) || r.Estimate < 0 || r.Estimate > 1000000 || !finite(r.Progress) || r.Progress < 0 || r.Progress > 100 || !finite(r.Position) {
		return Bad("Estimates and progress must be within their allowed ranges.")
	}
	valid := false
	for _, v := range b.Types {
		if v == r.Kind {
			valid = true
		}
	}
	if !valid {
		return Bad("Choose an item type from this base's schema.")
	}
	var status *Status
	for i := range b.Statuses {
		if b.Statuses[i].ID == r.Status {
			status = &b.Statuses[i]
		}
	}
	if status == nil {
		return Bad("Choose a workflow status from this base.")
	}
	if old != nil {
		if old.BaseID != r.BaseID {
			return Bad("Moving existing records between schemas is not supported in this release. Export the record and map fields explicitly when recreating it.")
		}
		if old.Status != r.Status {
			if allowed, ok := b.Transitions[old.Status]; ok {
				valid = false
				for _, v := range allowed {
					if v == r.Status {
						valid = true
					}
				}
				if !valid {
					return Bad("This transition is not allowed by the workflow.")
				}
			}
		}
	}
	if status.WIP > 0 && !r.Archived {
		count := 0
		for _, v := range all[Record](t, "record") {
			if v.ID != r.ID && !v.Archived && v.BaseID == r.BaseID && v.Status == r.Status {
				count++
			}
		}
		if count >= status.WIP {
			return Bad("This status has reached its work-in-progress limit.")
		}
	}
	if r.Start != "" {
		if _, e := date(r.Start); e != nil {
			return e
		}
	}
	if r.Due != "" {
		if _, e := date(r.Due); e != nil {
			return e
		}
	}
	if r.NotBefore != "" {
		if _, e := date(r.NotBefore); e != nil {
			return e
		}
	}
	if r.Deadline != "" {
		if _, e := date(r.Deadline); e != nil {
			return e
		}
	}
	if r.Start != "" && r.Due != "" && r.Start > r.Due {
		return Bad("The end date cannot be earlier than the start date.")
	}
	if r.ParentID != "" {
		p, e := get[Record](t, "record", r.ParentID)
		if e != nil {
			return e
		}
		if p.BaseID != r.BaseID || p.Archived {
			return Bad("Parent must be an active record in this base.")
		}
	}
	if len(r.Assignees) > 20 || len(r.Tags) > 30 {
		return Bad("Too many assignees or tags.")
	}
	seen := map[string]bool{}
	for _, id := range r.Assignees {
		if seen[id] {
			return Bad("A resource may be assigned only once.")
		}
		seen[id] = true
		p, e := get[Resource](t, "resource", id)
		if e != nil || p.Archived {
			return Bad("Choose an active resource.")
		}
	}
	for _, tag := range r.Tags {
		if !text(tag, 80) {
			return Bad("Tags must contain 1–80 characters.")
		}
	}
	if r.Fields == nil {
		r.Fields = map[string]any{}
	}
	defs := map[string]Field{}
	for _, f := range b.Fields {
		defs[f.ID] = f
		if e := validateValue(t, f, r.Fields[f.ID]); e != nil {
			return e
		}
	}
	for id := range r.Fields {
		if _, ok := defs[id]; !ok {
			return Bad("Unknown custom field: " + id)
		}
	}
	for _, child := range all[Record](t, "record") {
		if child.ParentID == r.ID && !child.Archived && r.Estimate != 0 {
			return Bad("Estimate only leaf work. Summary estimates are calculated from children.")
		}
	}
	return nil
}
func validateResource(r *Resource) error {
	if !text(r.Name, 120) || !finite(r.HoursPerDay) || r.HoursPerDay < 0 || r.HoursPerDay > 24 || !finite(r.Rate) || r.Rate < 0 || !colorPattern.MatchString(r.Color) {
		return Bad("Provide a name, valid colour, 0–24 hours per day and a non-negative hourly rate.")
	}
	if r.Kind != "person" && r.Kind != "agent" && r.Kind != "equipment" {
		return Bad("Resource must be a person, agent or equipment.")
	}
	seen := map[int]bool{}
	for _, d := range r.Weekdays {
		if d < 0 || d > 6 || seen[d] {
			return Bad("Choose unique working weekdays.")
		}
		seen[d] = true
	}
	if len(r.Leave) > 366 {
		return Bad("Too many leave periods.")
	}
	for _, l := range r.Leave {
		if _, e := date(l.Start); e != nil {
			return e
		}
		if _, e := date(l.End); e != nil {
			return e
		}
		if l.Start > l.End {
			return Bad("Leave cannot end before it starts.")
		}
	}
	return nil
}
func validateEmail(s string) bool {
	a, e := mail.ParseAddress(s)
	return e == nil && a.Address == s && len(s) < 255
}
func stringsFrom(v any) []string {
	out := []string{}
	switch vv := v.(type) {
	case []string:
		return vv
	case []any:
		for _, x := range vv {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}
func requireWrite(p Principal) error {
	if !p.CanWrite() {
		return Forbidden()
	}
	return nil
}
func requireAdmin(p Principal) error {
	if !p.IsAdmin() {
		return Forbidden()
	}
	return nil
}
func checkedName(s string) error {
	if !text(s, 120) {
		return Bad(fmt.Sprintf("A name with 1–120 characters is required."))
	}
	return nil
}
