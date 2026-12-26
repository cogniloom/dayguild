package core

// Indexed graph reads reduce a project query to its visible calculation closure.
// SQL finds candidates only. It never grants access or paginates an unfiltered
// authorization result. All objects still pass the canonical projection before
// contributing to calculations, counts, sorting or response diagnostics.
import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

type readLimits struct {
	records int
	related int
	timeout time.Duration
}

func loadReadLimits() (readLimits, error) {
	l := readLimits{records: 25000, related: 100000, timeout: 10 * time.Second}
	for _, setting := range []struct {
		name     string
		min, max int
		set      func(int)
	}{
		{"STRATA_QUERY_MAX_RECORDS", 1000, 1000000, func(v int) { l.records = v }},
		{"STRATA_QUERY_MAX_RELATED", 1000, 1000000, func(v int) { l.related = v }},
		{"STRATA_QUERY_TIMEOUT_SECONDS", 1, 120, func(v int) { l.timeout = time.Duration(v) * time.Second }},
	} {
		if raw := os.Getenv(setting.name); raw != "" {
			v, e := strconv.Atoi(raw)
			if e != nil || v < setting.min || v > setting.max {
				return l, fmt.Errorf("%s must be an integer between %d and %d", setting.name, setting.min, setting.max)
			}
			setting.set(v)
		}
	}
	return l, nil
}

// Every expression is a fixed internal constant, never a caller-supplied field.
// Expression indexes remain correct for all existing write paths and restores.
var readIndexFields = map[string]string{
	"baseId":   "json_extract(json,'$.baseId')",
	"parentId": "json_extract(json,'$.parentId')",
	"recordId": "json_extract(json,'$.recordId')",
	"from":     "json_extract(json,'$.from')",
	"to":       "json_extract(json,'$.to')",
}

var readIndexDDL = []string{
	`CREATE INDEX IF NOT EXISTS entities_base_lookup ON entities(kind,json_extract(json,'$.baseId'),id)`,
	`CREATE INDEX IF NOT EXISTS entities_parent_lookup ON entities(kind,json_extract(json,'$.parentId'),id)`,
	`CREATE INDEX IF NOT EXISTS entities_record_lookup ON entities(kind,json_extract(json,'$.recordId'),id)`,
	`CREATE INDEX IF NOT EXISTS entities_from_lookup ON entities(kind,json_extract(json,'$.from'),id)`,
	`CREATE INDEX IF NOT EXISTS entities_to_lookup ON entities(kind,json_extract(json,'$.to'),id)`,
}

type QueryDiagnostics struct {
	Engine            string  `json:"engine"`
	VisibleCandidates int     `json:"visibleCandidates"`
	EvaluatedRecords  int     `json:"evaluatedRecords"`
	RelatedRows       int     `json:"relatedRows"`
	MaxRecords        int     `json:"maxRecords"`
	ElapsedMS         float64 `json:"elapsedMs"`
}

func (t *Tx) beginQuery() func() {
	ctx := t.readContext
	if ctx == nil {
		ctx = context.Background()
	}
	queryContext, ctxCancel := context.WithTimeout(ctx, t.store.readLimits.timeout)
	t.readContext = queryContext
	return ctxCancel
}
func (t *Tx) queryErr() error {
	if t.readContext != nil && t.readContext.Err() != nil {
		return &Problem{408, "This query was cancelled or exceeded its time budget. Choose a smaller project scope and retry."}
	}
	return nil
}
func (t *Tx) queryBudget() error {
	return &Problem{422, "The calculation graph exceeds this installation's query budget. Choose a smaller project scope or ask your administrator to review the query limits. No partial totals were returned."}
}

// indexedEach visits stable primary keys in bounded SQL pages while Store.Read
// holds the store's read lock. A write transaction may contain staged changes;
// that uncommon internal path overlays them rather than returning stale keys.
func (t *Tx) indexedEach(kind, field string, values []string, visit func(string) error) error {
	expression, ok := readIndexFields[field]
	if !ok {
		return fmt.Errorf("unsupported internal indexed field")
	}
	unique := map[string]bool{}
	for _, v := range values {
		if v != "" {
			unique[v] = true
		}
	}
	values = make([]string, 0, len(unique))
	for v := range unique {
		values = append(values, v)
	}
	sort.Strings(values)
	if len(values) == 0 {
		return nil
	}
	// Overlay modified entities once, excluding their old canonical index keys.
	staged := map[string]bool{}
	for key, raw := range t.changes {
		k, id := splitKey(key)
		if k != kind {
			continue
		}
		staged[id] = true
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) != nil {
			continue
		}
		var value string
		if json.Unmarshal(fields[field], &value) == nil && unique[value] {
			if e := visit(id); e != nil {
				return e
			}
		}
	}
	for start := 0; start < len(values); start += 128 {
		end := start + 128
		if end > len(values) {
			end = len(values)
		}
		group := values[start:end]
		cursor := ""
		for {
			if e := t.queryErr(); e != nil {
				return e
			}
			args := []any{kind}
			for _, value := range group {
				args = append(args, value)
			}
			args = append(args, cursor)
			q := `SELECT id FROM entities WHERE kind=? AND ` + expression + ` IN (` + strings.TrimSuffix(strings.Repeat("?,", len(group)), ",") + `) AND id>? ORDER BY id LIMIT 512`
			var rows []sqlite.Row
			e := t.store.db.With(func(c *sqlite.Conn) error { var err error; rows, err = c.Query(q, args...); return err })
			if e != nil {
				return e
			}
			for _, row := range rows {
				if e = t.queryErr(); e != nil {
					return e
				}
				id := row["id"].(string)
				if !staged[id] {
					if e = visit(id); e != nil {
						return e
					}
				}
				cursor = id
			}
			if len(rows) < 512 {
				break
			}
		}
	}
	return nil
}

type readGraph struct {
	suspended    map[string]bool
	records      []*Record
	times        []*TimeEntry
	dependencies []*Dependency
	profile      QueryDiagnostics
}

func (t *Tx) graph(seeds []string, bases map[string]bool, archived bool) (*readGraph, error) {
	g := &readGraph{suspended: map[string]bool{}, records: []*Record{}, times: []*TimeEntry{}, dependencies: []*Dependency{}, profile: QueryDiagnostics{Engine: "indexed-graph", MaxRecords: t.store.readLimits.records}}
	seen := map[string]bool{}
	records := map[string]*Record{}
	queue := []string{}
	add := func(id string) error {
		if id == "" || seen[id] {
			return nil
		}
		if e := t.queryErr(); e != nil {
			return e
		}
		seen[id] = true
		r, e := get[Record](t, "record", id)
		if StatusOf(e) == 404 {
			return nil
		}
		if e != nil {
			return e
		}
		if len(records) >= t.store.readLimits.records {
			return t.queryBudget()
		}
		records[id] = r
		queue = append(queue, id)
		g.records = append(g.records, r)
		return nil
	}
	if bases != nil {
		ids := []string{}
		for id, allowed := range bases {
			if allowed {
				ids = append(ids, id)
			}
		}
		e := t.indexedEach("record", "baseId", ids, func(id string) error {
			// Archive state is not an authorization grant. Project first, then
			// seed exactly the same active/archive set as the original query.
			r, e := get[Record](t, "record", id)
			if StatusOf(e) == 404 {
				return nil
			}
			if e != nil {
				return e
			}
			if r.Archived != archived {
				return nil
			}
			return add(id)
		})
		if e != nil {
			return nil, e
		}
	} else {
		for _, id := range seeds {
			if e := add(id); e != nil {
				return nil, e
			}
		}
	}
	g.profile.VisibleCandidates = len(records)
	dependencies := map[string]bool{}
	times := map[string]bool{}
	for cursor := 0; cursor < len(queue); {
		end := cursor + 128
		if end > len(queue) {
			end = len(queue)
		}
		batch := append([]string{}, queue[cursor:end]...)
		cursor = end
		for _, id := range batch {
			r := records[id]
			if e := add(r.ParentID); e != nil {
				return nil, e
			}
			b, e := get[Base](t, "base", r.BaseID)
			if e != nil {
				return nil, e
			}
			for _, f := range b.Fields {
				if f.Type != "relation" {
					continue
				}
				for _, related := range stringsFrom(r.Fields[f.ID]) {
					if e := add(related); e != nil {
						return nil, e
					}
				}
			}
		}
		if e := t.indexedEach("record", "parentId", batch, add); e != nil {
			return nil, e
		}
		e := t.indexedEach("dependency", "to", batch, func(id string) error {
			if dependencies[id] {
				return nil
			}
			dependencies[id] = true
			d, e := get[Dependency](t, "dependency", id)
			if StatusOf(e) == 404 {
				// Expose only a scoped signal for the active endpoint. No
				// paused item identifiers or contents enter the read graph.
				link, err := get[Dependency](t.unrestricted(), "dependency", id)
				if err == nil && t.reader != nil && t.pausedPredecessor(*t.reader, link.From) {
					g.suspended[link.To] = true
				}
				return nil
			}
			if e != nil {
				return e
			}
			if g.profile.RelatedRows >= t.store.readLimits.related {
				return t.queryBudget()
			}
			g.profile.RelatedRows++
			g.dependencies = append(g.dependencies, d)
			return add(d.From)
		})
		if e != nil {
			return nil, e
		}
		e = t.indexedEach("time", "recordId", batch, func(id string) error {
			if times[id] {
				return nil
			}
			times[id] = true
			v, e := get[TimeEntry](t, "time", id)
			if StatusOf(e) == 404 {
				return nil
			}
			if e != nil {
				return e
			}
			if g.profile.RelatedRows >= t.store.readLimits.related {
				return t.queryBudget()
			}
			g.profile.RelatedRows++
			g.times = append(g.times, v)
			return nil
		})
		if e != nil {
			return nil, e
		}
	}
	g.profile.EvaluatedRecords = len(records)
	return g, nil
}

func (t *Tx) computeGraph(g *readGraph) (map[string]*Computed, error) {
	if e := t.queryErr(); e != nil {
		return nil, e
	}
	result := computeRows(t, g.records, g.times, g.dependencies)
	if len(g.suspended) != 0 {
		for _, row := range result {
			// A dependency on a summary also applies to its descendants.
			for parent := row; parent != nil; parent = result[parent.ParentID] {
				if g.suspended[parent.ID] {
					row.PausedPrerequisite = true
					break
				}
			}
		}
	}
	if e := t.queryErr(); e != nil {
		return nil, e
	}
	return result, nil
}

// ExecuteContext connects HTTP/MCP cancellation to expensive read operations.
// It does not turn uncertain external mutations into automatically retryable work.
func (s *Service) ExecuteContext(ctx context.Context, p Principal, op string, data json.RawMessage) (any, error) {
	p.readContext = ctx
	return s.Execute(p, op, data)
}
