package core

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Computed struct {
	Record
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
}
type Query struct {
	BaseID          string   `json:"baseId"`
	ViewID          string   `json:"viewId"`
	Search          string   `json:"search"`
	Filters         []Filter `json:"filters"`
	SortBy          string   `json:"sortBy"`
	SortDir         string   `json:"sortDir"`
	IncludeChildren bool     `json:"includeChildren"`
	ShowArchived    bool     `json:"showArchived"`
	Offset          int      `json:"offset"`
	Limit           int      `json:"limit"`
}
type QueryResult struct {
	Diagnostics *QueryDiagnostics `json:"diagnostics,omitempty"`
	Records     []*Computed       `json:"records"`
	Total       int               `json:"total"`
	Offset      int               `json:"offset"`
	Limit       int               `json:"limit"`
	Revision    int64             `json:"revision"`
	Summary     Summary           `json:"summary"`
}
type Summary struct {
	Hidden       []string `json:"hidden,omitempty"`
	Count        int      `json:"count"`
	Leaves       int      `json:"leaves"`
	Done         int      `json:"done"`
	Overdue      int      `json:"overdue"`
	Blocked      int      `json:"blocked"`
	Estimate     float64  `json:"estimate"`
	ActualHours  float64  `json:"actualHours"`
	Cost         float64  `json:"cost"`
	ForecastCost float64  `json:"forecastCost"`
	Completion   float64  `json:"completion"`
}

func summarize(records []*Computed) Summary {
	s := Summary{Count: len(records)}
	for _, r := range records {
		if r.ChildCount != 0 {
			continue
		}
		s.Leaves++
		for key, sources := range summaryInputs {
			for _, source := range sources {
				if fieldHidden(r.FieldAccess, source) {
					s.Hidden = appendUnique(s.Hidden, key)
				}
			}
		}
		if r.Completion == 100 {
			s.Done++
		}
		if r.Overdue {
			s.Overdue++
		}
		if r.Blocked {
			s.Blocked++
		}
		s.Estimate += r.Estimate
		s.ActualHours += r.ActualHours
		s.Cost += r.Cost
		s.ForecastCost += r.ForecastCost
		s.Completion += r.Completion
	}
	if s.Leaves > 0 {
		s.Completion = round(s.Completion / float64(s.Leaves))
	}
	s.Estimate = round(s.Estimate)
	s.ActualHours = round(s.ActualHours)
	s.Cost = round(s.Cost)
	s.ForecastCost = round(s.ForecastCost)
	sort.Strings(s.Hidden) // Canonical wire order must not depend on map iteration.
	return s
}
func compute(t *Tx) map[string]*Computed {
	return computeRows(t, all[Record](t, "record"), all[TimeEntry](t, "time"), all[Dependency](t, "dependency"))
}
func computeRows(t *Tx, records []*Record, times []*TimeEntry, deps []*Dependency) map[string]*Computed {
	bases := all[Base](t, "base")
	resources := all[Resource](t, "resource")
	out := map[string]*Computed{}
	bs := map[string]*Base{}
	res := map[string]*Resource{}
	children := map[string][]string{}
	today := time.Now().UTC().Format("2006-01-02")
	for _, b := range bases {
		bs[b.ID] = b
	}
	for _, r := range resources {
		res[r.ID] = r
	}
	for _, r := range records {
		if t.queryErr() != nil {
			return nil
		}
		c := &Computed{Record: *r, RollupEstimate: r.Estimate, Completion: r.Progress, ComputedFields: map[string]any{}, FieldErrors: []string{}}
		c.Actions = []string{}
		if t.reader != nil {
			for _, action := range []string{"records.write", "comments.write", "time.write"} {
				if t.allowed(*t.reader, action, r.BaseID, r.ID) {
					c.Actions = append(c.Actions, action)
				}
			}
		}
		if r.Fields == nil {
			c.Fields = map[string]any{}
		}
		if b := bs[r.BaseID]; b != nil {
			for _, s := range b.Statuses {
				if s.ID == r.Status && s.Category == "done" {
					c.Completion = 100
				}
			}
		}
		c.Overdue = !r.Archived && r.Due != "" && r.Due < today && c.Completion < 100
		out[r.ID] = c
		if r.ParentID != "" && !r.Archived {
			children[r.ParentID] = append(children[r.ParentID], r.ID)
		}
	}
	for _, v := range times {
		if t.queryErr() != nil {
			return nil
		}
		if r := out[v.RecordID]; r != nil {
			r.ActualHours += v.Hours
			if p := res[v.ResourceID]; p != nil {
				r.Cost += v.Hours * p.Rate
			}
		}
	}
	for _, r := range out {
		if t.queryErr() != nil {
			return nil
		}
		for _, id := range r.Assignees {
			if p := res[id]; p != nil {
				r.ForecastCost += p.Rate * r.Estimate / float64(len(r.Assignees))
			}
		}
		depth := 0
		seen := map[string]bool{r.ID: true}
		p := r.ParentID
		for p != "" && out[p] != nil && !seen[p] && depth < 100 {
			seen[p] = true
			depth++
			p = out[p].ParentID
		}
		r.Depth = depth
	}
	rolled := map[string]bool{}
	var roll func(string)
	roll = func(id string) {
		r := out[id]
		if r == nil || rolled[id] {
			return
		}
		rolled[id] = true
		r.ChildCount = len(children[id])
		if r.ChildCount == 0 {
			return
		}
		r.RollupEstimate = 0
		r.ActualHours = 0
		r.Cost = 0
		r.ForecastCost = 0
		r.Completion = 0
		weight := 0.0
		for _, cid := range children[id] {
			roll(cid)
			c := out[cid]
			r.RollupEstimate += c.RollupEstimate
			r.ActualHours += c.ActualHours
			r.Cost += c.Cost
			r.ForecastCost += c.ForecastCost
			w := c.RollupEstimate
			if w == 0 {
				w = 1
			}
			r.Completion += c.Completion * w
			weight += w
		}
		r.Completion = round(r.Completion / weight)
		r.RollupEstimate = round(r.RollupEstimate)
		r.Overdue = !r.Archived && r.Due != "" && r.Due < today && r.Completion < 100
	}
	for id := range out {
		if t.queryErr() != nil {
			return nil
		}
		roll(id)
	}
	for _, d := range deps {
		if t.queryErr() != nil {
			return nil
		}
		a, b := out[d.From], out[d.To]
		if a != nil && b != nil && !a.Archived && !b.Archived && a.Completion < 100 {
			b.Blocked = true
		}
	}
	active := map[string]bool{}
	calculationErrors := map[string]error{}
	var val func(string, string, int) (float64, error)
	val = func(rid, fid string, depth int) (float64, error) {
		if depth > 40 {
			return 0, Bad("Calculated relation depth exceeded.")
		}
		r := out[rid]
		if r == nil {
			return 0, nil
		}
		switch fid {
		case "estimate":
			return r.RollupEstimate, nil
		case "progress":
			return r.Completion, nil
		case "actual_hours":
			return r.ActualHours, nil
		case "cost":
			return r.Cost, nil
		}
		key := rid + "/" + fid
		if active[key] {
			return 0, Bad("Circular calculated relation.")
		}
		if err := calculationErrors[key]; err != nil {
			return 0, err
		}
		if v, ok := r.ComputedFields[fid]; ok {
			if v == nil {
				return 0, Bad("Referenced field could not be calculated: " + fid)
			}
			return number(v), nil
		}
		base := bs[r.BaseID]
		if base == nil {
			return 0, nil
		}
		var f *Field
		for i := range base.Fields {
			if base.Fields[i].ID == fid {
				f = &base.Fields[i]
				break
			}
		}
		if f == nil {
			return 0, Bad("Unknown field: " + fid)
		}
		if f.Type != "formula" && f.Type != "rollup" {
			return number(r.Fields[fid]), nil
		}
		active[key] = true
		defer delete(active, key)
		var v float64
		var err error
		if f.Type == "formula" {
			v, err = Formula(f.Formula, func(s string) (float64, error) { return val(rid, s, depth+1) })
		} else {
			related := children[rid]
			if f.RelationField != "children" {
				related = stringsFrom(r.Fields[f.RelationField])
			}
			count := 0
			for _, id := range related {
				if out[id] == nil || out[id].Archived {
					continue
				}
				x := 0.0
				if f.Aggregate != "count" {
					x, err = val(id, f.TargetField, depth+1)
					if err != nil {
						break
					}
				}
				if count == 0 && (f.Aggregate == "min" || f.Aggregate == "max") {
					v = x
				} else {
					switch f.Aggregate {
					case "min":
						if x < v {
							v = x
						}
					case "max":
						if x > v {
							v = x
						}
					default:
						v += x
					}
				}
				count++
			}
			if f.Aggregate == "count" {
				v = float64(count)
			}
			if f.Aggregate == "avg" && count > 0 {
				v /= float64(count)
			}
		}
		if err != nil {
			calculationErrors[key] = err
			return 0, err
		}
		r.ComputedFields[fid] = round(v)
		return round(v), nil
	}
	for _, r := range out {
		if t.queryErr() != nil {
			return nil
		}
		if b := bs[r.BaseID]; b != nil {
			for _, f := range b.Fields {
				if f.Type == "formula" || f.Type == "rollup" {
					if _, e := val(r.ID, f.ID, 0); e != nil {
						r.ComputedFields[f.ID] = nil
						r.FieldErrors = append(r.FieldErrors, fieldError(f.ID, e))
					}
				}
			}
		}
		r.ActualHours = round(r.ActualHours)
		r.Cost = round(r.Cost)
		r.ForecastCost = round(r.ForecastCost)
	}
	t.protectComputed(out, bs, children, deps, res)
	return out
}
func rawValue(r *Record, f string) any {
	switch f {
	case "id":
		return r.ID
	case "key":
		return r.Key
	case "title":
		return r.Title
	case "kind":
		return r.Kind
	case "status":
		return r.Status
	case "priority":
		return r.Priority
	case "parentId":
		return r.ParentID
	case "assignees":
		return r.Assignees
	case "estimate":
		return r.Estimate
	case "start":
		return r.Start
	case "due":
		return r.Due
	case "deadline":
		return r.Deadline
	case "notBefore":
		return r.NotBefore
	case "progress":
		return r.Progress
	case "tags":
		return r.Tags
	case "position":
		return r.Position
	case "baseId":
		return r.BaseID
	default:
		return r.Fields[strings.TrimPrefix(f, "fields.")]
	}
}
func computedValue(r *Computed, f string) any {
	switch f {
	case "estimate", "rollupEstimate":
		return r.RollupEstimate
	case "forecastCost":
		return r.ForecastCost
	case "completion":
		return r.Completion
	case "actualHours":
		return r.ActualHours
	case "cost":
		return r.Cost
	case "blocked":
		return r.Blocked
	case "overdue":
		return r.Overdue
	}
	if v, ok := r.ComputedFields[strings.TrimPrefix(f, "fields.")]; ok {
		return v
	}
	return rawValue(&r.Record, f)
}

// Compare dates as ISO calendar dates, numbers numerically, and list membership exactly.
// In particular, an assignee ID must never match merely as a substring of another ID.
func matches(value any, f Filter) bool {
	str := strings.ToLower(fmt.Sprint(value))
	target := strings.ToLower(fmt.Sprint(f.Value))
	empty := value == nil || str == "" || str == "[]"
	comparison := func() (int, bool) {
		if a, ok := value.(string); ok {
			if b, ok := f.Value.(string); ok {
				if _, e := date(a); e == nil {
					if _, e := date(b); e == nil {
						return strings.Compare(a, b), true
					}
				}
			}
		}
		a, aok := numeric(value)
		b, bok := numeric(f.Value)
		if !aok || !bok {
			return 0, false
		}
		if a < b {
			return -1, true
		}
		if a > b {
			return 1, true
		}
		return 0, true
	}
	switch f.Op {
	case "eq":
		return str == target
	case "ne":
		return str != target
	case "contains":
		switch value.(type) {
		case []string, []any:
			for _, v := range stringsFrom(value) {
				if strings.EqualFold(v, fmt.Sprint(f.Value)) {
					return true
				}
			}
			return false
		}
		return strings.Contains(str, target)
	case "gt", "gte", "lt", "lte":
		c, ok := comparison()
		if !ok {
			return false
		}
		switch f.Op {
		case "gt":
			return c > 0
		case "gte":
			return c >= 0
		case "lt":
			return c < 0
		default:
			return c <= 0
		}
	case "empty":
		return empty
	case "not_empty":
		return !empty
	case "in":
		for _, v := range stringsFrom(f.Value) {
			if strings.EqualFold(v, fmt.Sprint(value)) {
				return true
			}
		}
		return false
	case "intersects":
		for _, v := range stringsFrom(value) {
			for _, w := range stringsFrom(f.Value) {
				if strings.EqualFold(v, w) {
					return true
				}
			}
		}
		return false
	default:
		return false
	}
}
func numeric(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, finite(x)
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case string:
		n, e := strconv.ParseFloat(x, 64)
		return n, e == nil && finite(n)
	}
	return 0, false
}

func query(t *Tx, q Query) (QueryResult, error) { return queryMode(t, q, true) }

// queryMode retains the exhaustive calculator as a parity oracle in tests.
func queryMode(t *Tx, q Query, indexed bool) (QueryResult, error) {
	started := time.Now()
	cancel := t.beginQuery()
	defer cancel()
	if e := t.queryErr(); e != nil {
		return QueryResult{}, e
	}
	if q.Limit <= 0 {
		q.Limit = 100
	}
	if q.Limit > 2000 {
		q.Limit = 2000
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	if len(q.Search) > 500 || len(q.Filters) > 30 {
		return QueryResult{}, Bad("Search or filter limit exceeded.")
	}
	if q.ViewID != "" {
		v, e := get[View](t, "view", q.ViewID)
		if e != nil {
			return QueryResult{}, e
		}
		q.BaseID = v.BaseID
		q.Filters = append(v.Filters, q.Filters...)
		if q.SortBy == "" {
			q.SortBy = v.SortBy
			q.SortDir = v.SortDir
		}
		q.IncludeChildren = q.IncludeChildren || v.IncludeChildren
		q.ShowArchived = q.ShowArchived || v.ShowArchived
	}
	if len(q.Filters) > 30 {
		return QueryResult{}, Bad("Combined saved-view and request filter limit exceeded.")
	}
	allowed := map[string]bool{}
	for _, b := range all[Base](t, "base") {
		if q.BaseID == "" {
			if !b.Archived || q.ShowArchived {
				allowed[b.ID] = true
			}
		} else if b.ID == q.BaseID {
			allowed[b.ID] = true
		}
	}
	if q.BaseID != "" && !allowed[q.BaseID] {
		return QueryResult{}, Missing()
	}
	if q.IncludeChildren {
		changed := true
		bases := all[Base](t, "base")
		for changed {
			changed = false
			for _, b := range bases {
				if allowed[b.ParentID] && !allowed[b.ID] && (!b.Archived || q.ShowArchived) {
					allowed[b.ID] = true
					changed = true
				}
			}
		}
	}
	// Skip paused projects before seeding the indexed graph. Even a direct
	// request with showArchived must not retrieve their records.
	for id := range allowed {
		if projectPaused(t, id) {
			delete(allowed, id)
		}
	}
	var allRecords map[string]*Computed
	var diagnostics *QueryDiagnostics
	if indexed {
		g, e := t.graph(nil, allowed, q.ShowArchived)
		if e != nil {
			return QueryResult{}, e
		}
		allRecords, e = t.computeGraph(g)
		if e != nil {
			return QueryResult{}, e
		}
		diagnostics = &g.profile
	} else {
		allRecords = compute(t)
	}
	if e := t.queryErr(); e != nil {
		return QueryResult{}, e
	}
	if e := authorizeQueryFields(allRecords, allowed, q); e != nil {
		return QueryResult{}, e
	}
	filtered := []*Computed{}
	search := strings.ToLower(strings.TrimSpace(q.Search))
	for _, r := range allRecords {
		if !allowed[r.BaseID] || r.Archived != q.ShowArchived {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(r.Title+" "+r.Key+" "+r.Description+" "+strings.Join(r.Tags, " ")), search) {
			continue
		}
		accept := true
		for _, f := range q.Filters {
			if !matches(computedValue(r, f.Field), f) {
				accept = false
				break
			}
		}
		if accept {
			filtered = append(filtered, r)
		}
	}
	sortBy := q.SortBy
	if sortBy == "" {
		sortBy = "position"
	}
	keys := make(map[string]sortValue, len(filtered))
	for _, r := range filtered {
		keys[r.ID] = makeSortValue(computedValue(r, sortBy))
	}
	sort.Slice(filtered, func(i, j int) bool {
		a, b := filtered[i], filtered[j]
		cmp := keys[a.ID].compare(keys[b.ID])
		if cmp == 0 {
			if a.Key == b.Key {
				return a.ID < b.ID
			}
			return a.Key < b.Key
		}
		if q.SortDir == "desc" {
			return cmp > 0
		}
		return cmp < 0
	})
	result := QueryResult{Diagnostics: diagnostics, Total: len(filtered), Offset: q.Offset, Limit: q.Limit, Revision: t.store.revision, Summary: summarize(filtered), Records: []*Computed{}}
	if q.Offset < len(filtered) {
		end := len(filtered)
		if q.Limit < len(filtered)-q.Offset {
			end = q.Offset + q.Limit
		}
		result.Records = filtered[q.Offset:end]
	}
	if e := t.queryErr(); e != nil {
		return QueryResult{}, e
	}
	if diagnostics != nil {
		diagnostics.ElapsedMS = float64(time.Since(started).Microseconds()) / 1000
	}
	return result, nil
}

// Fields with the same identifier can have different types in different bases.
// Missing, numeric, boolean and textual values have a stable total order; the
// comparator must never interpret only one side of a mixed pair as numeric.
type sortValue struct {
	kind   int
	number float64
	text   string
}

func makeSortValue(value any) sortValue {
	if value == nil {
		return sortValue{}
	}
	switch value.(type) {
	case float64, int, int64:
		if n, ok := numeric(value); ok {
			return sortValue{kind: 1, number: n}
		}
	case bool:
		return sortValue{kind: 2, text: fmt.Sprint(value)}
	}
	return sortValue{kind: 3, text: strings.ToLower(fmt.Sprint(value))}
}
func (a sortValue) compare(b sortValue) int {
	if a.kind < b.kind {
		return -1
	}
	if a.kind > b.kind {
		return 1
	}
	if a.kind == 1 {
		if a.number < b.number {
			return -1
		}
		if a.number > b.number {
			return 1
		}
		return 0
	}
	return strings.Compare(a.text, b.text)
}
