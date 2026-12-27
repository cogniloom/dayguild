package core

import (
	"encoding/json"
	"fmt"
	"time"
)

func DefaultBase(kind, name, prefix string) *Base {
	b := &Base{Name: name, Kind: kind, Prefix: prefix, Color: "#13795b", Currency: "CHF", Statuses: []Status{{"backlog", "Backlog", "#89949f", "todo", 0}, {"planned", "Planned", "#527de8", "todo", 0}, {"active", "In progress", "#c38b21", "active", 0}, {"review", "In review", "#8b65cc", "active", 0}, {"done", "Done", "#168665", "done", 0}}, Types: []string{"task", "epic", "milestone", "bug", "risk", "decision", "release", "sprint", "objective"}, Fields: []Field{}, Transitions: map[string][]string{}}
	if kind == "product" {
		b.Types = []string{"idea", "feature", "experiment", "objective", "release", "task", "bug"}
		b.Fields = []Field{{ID: "horizon", Name: "Horizon", Type: "select", Options: []string{"Now", "Next", "Later"}}, {ID: "reach", Name: "Reach", Type: "number"}, {ID: "impact", Name: "Impact", Type: "number"}, {ID: "confidence", Name: "Confidence", Type: "number"}, {ID: "rice", Name: "RICE score", Type: "formula", Formula: "round(reach * impact * confidence / max(1, estimate))"}, {ID: "customer", Name: "Customer evidence", Type: "text"}}
	} else {
		b.Fields = []Field{{ID: "area", Name: "Area", Type: "select", Options: []string{"Platform", "Experience", "Infrastructure", "Operations"}}, {ID: "risk", Name: "Risk", Type: "select", Options: []string{"Low", "Medium", "High"}}, {ID: "sprint", Name: "Sprint", Type: "select", Options: []string{"Backlog", "Sprint 12", "Sprint 13"}}}
	}
	return b
}
func defaultViews(t *Tx, b *Base) error {
	names := []struct{ Type, Name string }{{"table", "All work"}, {"board", "Board"}, {"gantt", "Gantt"}, {"calendar", "Calendar"}, {"workload", "Workload"}, {"dashboard", "Dashboard"}}
	if b.Kind == "product" {
		names = append(names, struct{ Type, Name string }{"roadmap", "Roadmap"})
	}
	if b.Kind == "portfolio" {
		names = []struct{ Type, Name string }{{"dashboard", "Overview"}, {"table", "All work"}, {"timeline", "Timeline"}, {"workload", "Capacity"}}
	}
	for _, spec := range names {
		v := &View{BaseID: b.ID, Name: spec.Name, Type: spec.Type, Density: "comfortable", Columns: []string{"key", "title", "status", "priority", "assignees", "estimate", "due", "completion"}, Filters: []Filter{}, SortBy: "position", SortDir: "asc", IncludeChildren: b.Kind == "portfolio"}
		if e := t.put("view", v); e != nil {
			return e
		}
	}
	return nil
}
func (s *Service) CreateBase(p Principal, kind, name, prefix, parent string) (*Base, error) {
	result, e := s.createBase(p, kind, name, prefix, parent, nil)
	if e != nil {
		return nil, e
	}
	return decode[Base](mustJSON(result))
}
func (s *Service) createBase(p Principal, kind, name, prefix, parent string, call *mutationCall) (any, error) {
	if e := requireWrite(p); e != nil {
		return nil, e
	}
	b := DefaultBase(kind, name, prefix)
	b.ParentID = parent
	var result any = b
	err := s.writeRequest(p, call, &result, func(t *Tx) error {
		return insertBase(t, b)
	})
	return result, err
}

// insertBase is shared by the normal template command and Dawn. The
// caller supplies the authorized write transaction, including plan checks.
func insertBase(t *Tx, b *Base) error {
	for _, existing := range all[Base](t, "base") {
		b.Currency = existing.Currency
		break
	}
	if e := validateBase(t, b); e != nil {
		return e
	}
	if e := t.put("base", b); e != nil {
		return e
	}
	if e := defaultViews(t, b); e != nil {
		return e
	}
	t.event("base.created", b.ID, b.Name, map[string]string{"template": b.Kind})
	return nil
}

func (s *Service) SeedDemo() error {
	return s.Store.Write(Principal{ID: "system", Name: "Example workspace", Role: "admin"}, func(t *Tx) error {
		if len(all[Base](t, "base")) > 0 {
			return nil
		}
		today := time.Now().UTC()
		monday := today
		for monday.Weekday() != time.Monday {
			monday = monday.AddDate(0, 0, 1)
		}
		d := func(n int) string { return day(monday.AddDate(0, 0, n)) }
		people := []*Resource{{Meta: Meta{ID: "res_alex"}, Name: "Alex Morgan", Role: "Product engineering", Kind: "person", UserID: "admin", Color: "#168665", HoursPerDay: 6, Weekdays: []int{1, 2, 3, 4, 5}, Rate: 145, Skills: []string{"Go", "Architecture"}, Leave: []Leave{}}, {Meta: Meta{ID: "res_sam"}, Name: "Sam Rivera", Role: "Product design", Kind: "person", Color: "#9b6aab", HoursPerDay: 6, Weekdays: []int{1, 2, 3, 4}, Rate: 125, Skills: []string{"Design", "Research"}, Leave: []Leave{{Start: d(10), End: d(11), Note: "Annual leave"}}}, {Meta: Meta{ID: "res_jules"}, Name: "Jules Chen", Role: "Platform engineering", Kind: "person", Color: "#537abd", HoursPerDay: 7, Weekdays: []int{1, 2, 3, 4, 5}, Rate: 140, Skills: []string{"Infrastructure", "Security"}, Leave: []Leave{}}, {Meta: Meta{ID: "res_agent"}, Name: "Build agent", Role: "Agent-assisted implementation", Kind: "agent", Color: "#ba8535", HoursPerDay: 12, Weekdays: []int{1, 2, 3, 4, 5}, Rate: 12, Skills: []string{"Tests", "Implementation"}, Leave: []Leave{}}}
		for _, r := range people {
			if e := t.put("resource", r); e != nil {
				return e
			}
		}
		portfolio := DefaultBase("portfolio", "Company portfolio", "POR")
		portfolio.ID = "base_portfolio"
		portfolio.Description = "A single view of strategy, delivery and capacity. Sample workspace — all examples are editable."
		portfolio.Budget = 180000
		platform := DefaultBase("project", "Platform evolution", "PLT")
		platform.ID = "base_platform"
		platform.ParentID = portfolio.ID
		platform.Description = "Build a faster, more connected product experience."
		platform.Budget = 72000
		product := DefaultBase("product", "Product discovery", "PRD")
		product.ID = "base_product"
		product.ParentID = portfolio.ID
		product.Color = "#8b65cc"
		product.Description = "Turn evidence into a focused roadmap."
		product.Budget = 42000
		for _, b := range []*Base{portfolio, platform, product} {
			if e := t.put("base", b); e != nil {
				return e
			}
			if e := defaultViews(t, b); e != nil {
				return e
			}
		}
		titles := []string{"Foundation & architecture", "Workspace permissions", "Design tokens and interface primitives", "Shared data model", "API contract and error handling", "Session security review", "Connected work experience", "Configurable table and saved views", "Keyboard-first navigation", "Cross-project dependency graph", "Resource capacity engine", "Portfolio health dashboard", "Mobile navigation and task editing", "Accessible calendar and timeline", "Reliable delivery", "Pipeline execution and live logs", "Dependency and secret scanning", "Deployment approval gates", "Backup and restore verification", "Release readiness review", "Publish the first release"}
		parent := ""
		for i, title := range titles {
			kind := "task"
			estimate := float64([]int{4, 6, 8, 10, 12}[i%5])
			status := []string{"done", "done", "done", "done", "review", "active", "planned", "active", "review", "active", "active", "planned", "backlog", "planned", "planned", "active", "planned", "planned", "backlog", "backlog", "planned"}[i]
			if i == 0 || i == 6 || i == 14 {
				kind = "epic"
				estimate = 0
				parent = ""
			}
			if i == 20 {
				kind = "milestone"
				estimate = 0
			}
			rid := fmt.Sprintf("item_%02d", i+1)
			owner := []string{"res_alex", "res_sam", "res_jules", "res_agent"}[i%4]
			r := &Record{Meta: Meta{ID: rid}, BaseID: platform.ID, Key: fmt.Sprintf("PLT-%03d", i+1), Title: title, Description: "Define the acceptance criteria, implement the smallest coherent change, and verify the complete user flow.\n\nAcceptance criteria\n- The behaviour is documented and testable.\n- Errors are visible and recoverable.\n- Keyboard and mobile workflows remain usable.", Kind: kind, Status: status, Priority: []string{"high", "normal", "normal", "high", "urgent"}[i%5], ParentID: parent, Assignees: []string{owner}, Estimate: estimate, Start: d(i / 2), Due: d(i/2 + 2), Deadline: d(25), Fields: map[string]any{"area": []string{"Platform", "Experience", "Infrastructure"}[i%3], "risk": []string{"Low", "Low", "Medium", "High"}[i%4], "sprint": "Sprint 12"}, Tags: []string{}, Position: float64(i+1) * 1024}
			if status == "done" {
				r.Progress = 100
				r.Start = d(-5)
				r.Due = d(-3)
			}
			if kind == "epic" {
				if r.Status == "done" {
					r.Status = "active"
					r.Progress = 0
				}
				r.Assignees = []string{}
				parent = rid
			}
			if kind == "milestone" {
				r.Assignees = []string{}
			}
			if e := t.put("record", r); e != nil {
				return e
			}
		}
		for _, pair := range [][2]string{{"item_04", "item_08"}, {"item_10", "item_11"}, {"item_11", "item_12"}, {"item_16", "item_18"}, {"item_17", "item_18"}, {"item_18", "item_20"}, {"item_20", "item_21"}} {
			dep := &Dependency{From: pair[0], To: pair[1]}
			if e := t.put("dependency", dep); e != nil {
				return e
			}
		}
		ideas := []string{"Evidence-linked product decisions", "A portfolio view stakeholders actually use", "Capacity-aware sprint planning", "Reusable project templates", "A command centre for AI agents", "Customer feedback intake", "Release confidence score", "Connected knowledge and decisions"}
		for i, title := range ideas {
			r := &Record{Meta: Meta{ID: fmt.Sprintf("idea_%02d", i+1)}, BaseID: product.ID, Key: fmt.Sprintf("PRD-%03d", i+1), Title: title, Description: "Problem\nTeams lose context when work, decisions and evidence live in different systems.\n\nOutcome\nKeep the evidence next to the work and make the next action obvious.", Kind: "idea", Status: []string{"active", "planned", "review", "backlog"}[i%4], Priority: "normal", Assignees: []string{[]string{"res_sam", "res_alex"}[i%2]}, Estimate: float64(4 + i*2), Start: d(7 + i), Due: d(10 + i), Fields: map[string]any{"horizon": []string{"Now", "Next", "Later"}[i%3], "reach": float64(50 + i*35), "impact": float64(1 + i%3), "confidence": float64(60+i*5) / 100, "customer": "Example research note — replace with your own evidence."}, Tags: []string{"discovery"}, Position: float64(i+1) * 1024}
			if e := t.put("record", r); e != nil {
				return e
			}
		}
		for _, v := range []TimeEntry{{RecordID: "item_02", ResourceID: "res_sam", Date: d(-4), Hours: 4, Note: "Permission model walkthrough"}, {RecordID: "item_04", ResourceID: "res_agent", Date: d(-4), Hours: 6, Note: "Schema and contract verification"}, {RecordID: "item_11", ResourceID: "res_jules", Date: d(-2), Hours: 2, Note: "Capacity model implementation"}} {
			if e := t.put("time", &v); e != nil {
				return e
			}
		}
		doc := &Document{BaseID: platform.ID, Title: "How this workspace fits together", Body: "# One base. Every perspective.\n\nAll work, Board, Gantt, Calendar and Workload read the same underlying records. Update a task in one view and every other view sees the change.\n\n## Planning\nEstimate leaf tasks only. Summary effort is calculated from children. Use dependencies to express the sequence, then preview a resource-levelled schedule before applying it.\n\n## Delivery\nPipelines run in the separate trusted-code runner. CI and security gates must precede deployment; a deployment run requires an explicit approval.\n\n## Example data\nThis workspace contains fictional, editable examples. No production integrations are connected."}
		if e := t.put("document", doc); e != nil {
			return e
		}
		pipeline := &Pipeline{Name: "Runner health check", BaseID: platform.ID, Ref: "main", Environment: "verification", Enabled: true, Steps: []Step{{"runtime", "Verify runner runtime", "ci", "printf 'Runner connected.\\n'; test -d \"$PWD\"; git --version", 30}, {"permissions", "Verify non-root execution", "security", "test \"$(id -u)\" -ne 0; printf 'Non-root execution verified.\\n'", 30}}}
		if e := t.put("pipeline", pipeline); e != nil {
			return e
		}
		t.event("workspace.seeded", "workspace", "Example workspace created", map[string]any{"exampleData": true})
		return nil
	})
}
func (s *Service) TemplateCommand(p Principal, data json.RawMessage) (any, error) {
	return s.templateCommand(p, data, nil)
}
func (s *Service) templateCommand(p Principal, data json.RawMessage, call *mutationCall) (any, error) {
	a, e := input[struct {
		Kind     string `json:"kind"`
		Name     string `json:"name"`
		Prefix   string `json:"prefix"`
		ParentID string `json:"parentId"`
	}](data)
	if e != nil {
		return nil, e
	}
	return s.createBase(p, a.Kind, a.Name, a.Prefix, a.ParentID, call)
}
