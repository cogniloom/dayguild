package core

import (
	"fmt"
	"math"
	"sort"
	"time"
)

type ScheduleEntry struct {
	ID    string  `json:"id"`
	Start string  `json:"start"`
	Due   string  `json:"due"`
	Hours float64 `json:"hours"`
}
type Allocation struct {
	RecordID   string  `json:"recordId"`
	ResourceID string  `json:"resourceId"`
	Date       string  `json:"date"`
	Hours      float64 `json:"hours"`
}
type ScheduleResult struct {
	Revision    int64                    `json:"revision"`
	Start       string                   `json:"start"`
	Finish      string                   `json:"finish"`
	Entries     map[string]ScheduleEntry `json:"entries"`
	Allocations []Allocation             `json:"allocations"`
	Warnings    []string                 `json:"warnings"`
	Unscheduled []string                 `json:"unscheduled"`
	Algorithm   string                   `json:"algorithm"`
}
type ScheduleInput struct {
	Start    string `json:"start"`
	Revision int64  `json:"revision"`
}

func date(s string) (time.Time, error) {
	t, e := time.Parse("2006-01-02", s)
	if e != nil {
		return t, Bad("Dates must use YYYY-MM-DD.")
	}
	return t, nil
}
func day(t time.Time) string { return t.Format("2006-01-02") }
func maxDate(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
func capacity(r *Resource, d time.Time) float64 {
	if r.Archived {
		return 0
	}
	works := false
	for _, w := range r.Weekdays {
		if w == int(d.Weekday()) {
			works = true
			break
		}
	}
	if !works {
		return 0
	}
	key := day(d)
	for _, v := range r.Leave {
		if key >= v.Start && key <= v.End {
			return 0
		}
	}
	return r.HoursPerDay
}

// Graph expands finish-to-start dependencies on summaries to their leaf work.
// This prevents double counting and supports phase/milestone dependencies.
func Graph(records []*Record, deps []*Dependency) (map[string]map[string]int, map[string][]string, error) {
	nodes := map[string]*Record{}
	children := map[string][]string{}
	for _, r := range records {
		if !r.Archived {
			nodes[r.ID] = r
			if r.ParentID != "" {
				children[r.ParentID] = append(children[r.ParentID], r.ID)
			}
		}
	}
	for _, r := range nodes {
		seen := map[string]bool{r.ID: true}
		parent := r.ParentID
		depth := 0
		for parent != "" {
			p := nodes[parent]
			if p == nil {
				return nil, nil, Bad("Hierarchy references a missing or archived parent.")
			}
			if seen[parent] {
				return nil, nil, Bad("Hierarchy contains a cycle.")
			}
			seen[parent] = true
			depth++
			if depth > 100 {
				return nil, nil, Bad("Hierarchy depth is limited to 100 levels.")
			}
			parent = p.ParentID
		}
	}
	leaves := map[string][]string{}
	visiting := map[string]bool{}
	var expand func(string) ([]string, error)
	expand = func(id string) ([]string, error) {
		if v, ok := leaves[id]; ok {
			return v, nil
		}
		if visiting[id] {
			return nil, Bad("Hierarchy contains a cycle.")
		}
		if nodes[id] == nil {
			return nil, Bad("Hierarchy references a missing or archived parent.")
		}
		visiting[id] = true
		out := []string{}
		for _, cid := range children[id] {
			v, e := expand(cid)
			if e != nil {
				return nil, e
			}
			out = append(out, v...)
		}
		if len(out) == 0 {
			out = []string{id}
		}
		visiting[id] = false
		leaves[id] = out
		return out, nil
	}
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if _, e := expand(id); e != nil {
			return nil, nil, e
		}
	}
	graph := map[string]map[string]int{}
	for _, id := range ids {
		if len(children[id]) == 0 {
			graph[id] = map[string]int{}
		}
	}
	edges := 0
	for _, d := range deps {
		if nodes[d.From] == nil || nodes[d.To] == nil {
			continue
		}
		for _, to := range leaves[d.To] {
			for _, from := range leaves[d.From] {
				if from == to {
					return nil, nil, Bad("A dependency cannot connect a task to itself or its own summary.")
				}
				if graph[to][from] < d.Lag || graph[to][from] == 0 {
					graph[to][from] = d.Lag
				}
				edges++
				if edges > 250000 {
					return nil, nil, Bad("Summary dependencies expand to too many edges. Link milestones instead.")
				}
			}
		}
	}
	marks := map[string]int{}
	var visit func(string) error
	visit = func(id string) error {
		if marks[id] == 1 {
			return Bad("Dependency cycle detected. This link would make scheduling impossible.")
		}
		if marks[id] == 2 {
			return nil
		}
		marks[id] = 1
		for from := range graph[id] {
			if e := visit(from); e != nil {
				return e
			}
		}
		marks[id] = 2
		return nil
	}
	for _, id := range ids {
		if e := visit(id); e != nil {
			return nil, nil, e
		}
	}
	return graph, children, nil
}

// Plan is a deterministic, day-bucket, resource-levelled serial schedule.
// Dependencies finish on the preceding calendar day; resource calendars then
// select the next available work day. This is intentionally not an optimal RCPSP
// solver and does not claim critical-path accuracy under resource constraints.
func Plan(start string, revision int64, records []*Record, resources []*Resource, deps []*Dependency, bases []*Base, entries []*TimeEntry) (ScheduleResult, error) {
	result := ScheduleResult{Revision: revision, Start: start, Entries: map[string]ScheduleEntry{}, Allocations: []Allocation{}, Warnings: []string{}, Unscheduled: []string{}, Algorithm: "serial-resource-leveling/daily-finish-to-start-v1"}
	first, e := date(start)
	if e != nil {
		return result, e
	}
	// Suspend links to paused work in the schedule only. The stored graph
	// remains intact for cycle checks and is restored on resume.
	activeBases := map[string]bool{}
	for _, b := range bases {
		activeBases[b.ID] = !b.Archived && !b.Paused
	}
	activeRecords := make([]*Record, 0, len(records))
	for _, r := range records {
		if activeBases[r.BaseID] {
			activeRecords = append(activeRecords, r)
		}
	}
	records = activeRecords
	graph, children, e := Graph(records, deps)
	if e != nil {
		return result, e
	}
	rs := map[string]*Record{}
	people := map[string]*Resource{}
	doneStatus := map[string]map[string]bool{}
	spent := map[string]float64{}
	for _, r := range records {
		if !r.Archived {
			rs[r.ID] = r
		}
	}
	for _, r := range resources {
		people[r.ID] = r
	}
	for _, b := range bases {
		doneStatus[b.ID] = map[string]bool{}
		for _, s := range b.Statuses {
			doneStatus[b.ID][s.ID] = s.Category == "done"
		}
	}
	for _, v := range entries {
		spent[v.RecordID] += v.Hours
	}
	usage := map[string]float64{}
	processed := map[string]bool{}
	finishes := map[string]time.Time{}
	failed := map[string]bool{}
	priority := map[string]int{"urgent": 0, "high": 1, "normal": 2, "low": 3, "none": 4}
	warn := func(r *Record, s string) {
		result.Warnings = append(result.Warnings, r.Key+": "+s)
		result.Unscheduled = append(result.Unscheduled, r.ID)
		failed[r.ID] = true
	}
	for len(processed) < len(graph) {
		ready := []*Record{}
		for id, preds := range graph {
			if processed[id] {
				continue
			}
			available := true
			for p := range preds {
				if !processed[p] {
					available = false
					break
				}
			}
			if available {
				ready = append(ready, rs[id])
			}
		}
		if len(ready) == 0 {
			return result, Bad("Dependency graph cannot be scheduled.")
		}
		sort.Slice(ready, func(i, j int) bool {
			a, b := ready[i], ready[j]
			if priority[a.Priority] != priority[b.Priority] {
				return priority[a.Priority] < priority[b.Priority]
			}
			if a.Position != b.Position {
				return a.Position < b.Position
			}
			return a.Key < b.Key
		})
		for _, r := range ready {
			processed[r.ID] = true
			earliest := first
			broken := false
			for p, lag := range graph[r.ID] {
				if failed[p] {
					broken = true
					break
				}
				earliest = maxDate(earliest, finishes[p].AddDate(0, 0, 1+lag))
			}
			if broken {
				warn(r, "blocked by an unscheduled predecessor")
				continue
			}
			// A phase's not-before constraint also applies to all leaf work below it.
			for item := r; item != nil; item = rs[item.ParentID] {
				if item.NotBefore != "" {
					notBefore, _ := date(item.NotBefore)
					earliest = maxDate(earliest, notBefore)
				}
			}
			if doneStatus[r.BaseID][r.Status] {
				end := first.AddDate(0, 0, -1)
				if r.Due != "" {
					end, _ = date(r.Due)
				}
				finishes[r.ID] = end
				result.Entries[r.ID] = ScheduleEntry{r.ID, r.Start, r.Due, 0}
				continue
			}
			hours := math.Max(0, r.Estimate-spent[r.ID])
			if hours <= 0.0001 {
				if r.Kind != "milestone" && r.Estimate == 0 {
					warn(r, "add an estimate or use a milestone for zero-duration work")
					continue
				}
				for earliest.Weekday() == time.Saturday || earliest.Weekday() == time.Sunday {
					earliest = earliest.AddDate(0, 0, 1)
				}
				finishes[r.ID] = earliest
				result.Entries[r.ID] = ScheduleEntry{r.ID, day(earliest), day(earliest), 0}
				continue
			}
			if len(r.Assignees) == 0 {
				warn(r, "assign a resource before scheduling")
				continue
			}
			valid := true
			for _, id := range r.Assignees {
				p := people[id]
				if p == nil || p.Archived || p.HoursPerDay <= 0 || len(p.Weekdays) == 0 {
					valid = false
				}
			}
			if !valid {
				warn(r, "one or more assigned resources have no usable calendar")
				continue
			}
			local := []Allocation{}
			localUsage := map[string]float64{}
			begin := time.Time{}
			finish := earliest
			for _, id := range r.Assignees {
				remaining := hours / float64(len(r.Assignees))
				d := earliest
				for n := 0; n < 3660 && remaining > 0.000001; n++ {
					k := id + "/" + day(d)
					available := math.Max(0, capacity(people[id], d)-usage[k]-localUsage[k])
					take := math.Min(available, remaining)
					if take > 0.000001 {
						remaining -= take
						localUsage[k] += take
						local = append(local, Allocation{r.ID, id, day(d), take})
						if begin.IsZero() || d.Before(begin) {
							begin = d
						}
						finish = maxDate(finish, d)
					}
					d = d.AddDate(0, 0, 1)
				}
				if remaining > 0.000001 {
					valid = false
					break
				}
			}
			if !valid {
				warn(r, "no complete allocation within the 10-year planning horizon")
				continue
			}
			for k, v := range localUsage {
				usage[k] += v
			}
			result.Allocations = append(result.Allocations, local...)
			finishes[r.ID] = finish
			result.Entries[r.ID] = ScheduleEntry{r.ID, day(begin), day(finish), round(hours)}
			if r.Deadline != "" && day(finish) > r.Deadline {
				result.Warnings = append(result.Warnings, fmt.Sprintf("%s: forecast %s exceeds deadline %s", r.Key, day(finish), r.Deadline))
			}
		}
	}
	var roll func(string) (ScheduleEntry, bool)
	roll = func(id string) (ScheduleEntry, bool) {
		if len(children[id]) == 0 {
			v, ok := result.Entries[id]
			return v, ok
		}
		v := ScheduleEntry{ID: id}
		valid := true
		for _, cid := range children[id] {
			c, ok := roll(cid)
			if !ok {
				valid = false
				continue
			}
			if c.Start != "" && (v.Start == "" || c.Start < v.Start) {
				v.Start = c.Start
			}
			if c.Due > v.Due {
				v.Due = c.Due
			}
			v.Hours += c.Hours
		}
		if valid {
			result.Entries[id] = v
		}
		return v, valid
	}
	for id := range children {
		if _, ok := rs[id]; ok {
			roll(id)
		}
	}
	for _, v := range result.Entries {
		if v.Due > result.Finish {
			result.Finish = v.Due
		}
	}
	sort.Strings(result.Warnings)
	sort.Strings(result.Unscheduled)
	return result, nil
}
