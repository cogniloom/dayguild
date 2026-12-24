package core

import (
	"testing"
	"time"
)

func task(id string, h float64, owners ...string) *Record {
	return &Record{Meta: Meta{ID: id}, BaseID: "base", Title: id, Kind: "task", Status: "active", Priority: "normal", Estimate: h, Assignees: owners}
}
func planner(t *testing.T, rs []*Record, res []*Resource, deps []*Dependency) *ScheduleResult {
	t.Helper()
	b := DefaultBase("project", "Plan", "PLN")
	b.ID = "base"
	p, e := Plan("2026-09-07", 1, rs, res, deps, []*Base{b}, nil)
	if e != nil {
		t.Fatal(e)
	}
	return &p
}
func calendarResource(id string) *Resource {
	return &Resource{Meta: Meta{ID: id}, HoursPerDay: 8, Weekdays: []int{1, 2, 3, 4, 5}}
}
func TestCalendarCapacity(t *testing.T) {
	r := calendarResource("person")
	r.Leave = []Leave{{Start: "2026-09-08", End: "2026-09-09"}}
	for _, tc := range []struct {
		date string
		want float64
	}{{"2026-09-07", 8}, {"2026-09-08", 0}, {"2026-09-12", 0}} {
		t.Run(tc.date, func(t *testing.T) {
			d, _ := time.Parse("2006-01-02", tc.date)
			if capacity(r, d) != tc.want {
				t.Fatal(capacity(r, d))
			}
		})
	}
}
func TestScheduleSharedResourceAndFS(t *testing.T) {
	a, c := task("a", 12, "r"), task("b", 8, "r")
	p := planner(t, []*Record{a, c}, []*Resource{calendarResource("r")}, []*Dependency{{From: "a", To: "b"}})
	if p.Entries["a"].Due != "2026-09-08" || p.Entries["b"].Start != "2026-09-09" {
		t.Fatal(p.Entries)
	}
	dayHours := map[string]float64{}
	for _, x := range p.Allocations {
		dayHours[x.Date] += x.Hours
		if dayHours[x.Date] > 8.00001 {
			t.Fatal("overallocated")
		}
	}
}
func TestScheduleLeaveAndEqualShares(t *testing.T) {
	a := task("a", 16, "r", "s")
	r, s := calendarResource("r"), calendarResource("s")
	s.HoursPerDay = 4
	s.Leave = []Leave{{Start: "2026-09-07", End: "2026-09-07"}}
	p := planner(t, []*Record{a}, []*Resource{r, s}, nil)
	if p.Entries["a"].Due != "2026-09-09" {
		t.Fatal(p.Entries)
	}
	hours := map[string]float64{}
	for _, x := range p.Allocations {
		hours[x.ResourceID] += x.Hours
	}
	if hours["r"] != 8 || hours["s"] != 8 {
		t.Fatal(hours)
	}
}
func TestScheduleSummaryDependencyAndConstraint(t *testing.T) {
	parent := task("phase", 0)
	parent.NotBefore = "2026-09-09"
	a := task("a", 8, "r")
	a.ParentID = "phase"
	a.Start = "2026-12-01"
	c := task("b", 8, "r")
	p := planner(t, []*Record{parent, a, c}, []*Resource{calendarResource("r")}, []*Dependency{{From: "phase", To: "b"}})
	if p.Entries["a"].Start != "2026-09-09" || p.Entries["b"].Start != "2026-09-10" || p.Entries["phase"].Due != "2026-09-09" {
		t.Fatal(p.Entries)
	}
}
func TestGraphRejectsInvalidStructures(t *testing.T) {
	t.Run("dependency_cycle", func(t *testing.T) {
		_, _, e := Graph([]*Record{task("a", 1), task("b", 1)}, []*Dependency{{From: "a", To: "b"}, {From: "b", To: "a"}})
		if e == nil {
			t.Fatal("cycle accepted")
		}
	})
	t.Run("parent_missing", func(t *testing.T) {
		a := task("a", 1)
		a.ParentID = "missing"
		if _, _, e := Graph([]*Record{a}, nil); e == nil {
			t.Fatal("orphan accepted")
		}
	})
	t.Run("summary_cycle", func(t *testing.T) {
		a, c := task("a", 1), task("b", 1)
		a.ParentID = "b"
		c.ParentID = "a"
		if _, _, e := Graph([]*Record{a, c}, nil); e == nil {
			t.Fatal("cycle accepted")
		}
	})
}
func TestScheduleUnassignedAndZeroEstimate(t *testing.T) {
	p := planner(t, []*Record{task("a", 8), task("b", 0, "r")}, []*Resource{calendarResource("r")}, nil)
	if len(p.Unscheduled) != 2 {
		t.Fatal(p)
	}
}
func TestScheduleLoggedTimeAndArchivedBases(t *testing.T) {
	a := task("a", 8, "r")
	r := calendarResource("r")
	b := DefaultBase("project", "Plan", "PLN")
	b.ID = "base"
	p, e := Plan("2026-09-07", 1, []*Record{a}, []*Resource{r}, nil, []*Base{b}, []*TimeEntry{{RecordID: "a", ResourceID: "r", Date: "2026-09-07", Hours: 4}})
	if e != nil {
		t.Fatal(e)
	}
	var total float64
	for _, x := range p.Allocations {
		total += x.Hours
	}
	if total != 4 {
		t.Fatal(total)
	}
	b.Archived = true
	p, e = Plan("2026-09-07", 1, []*Record{a}, []*Resource{r}, nil, []*Base{b}, nil)
	if e != nil || len(p.Entries) != 0 {
		t.Fatal(p, e)
	}
}
func TestScheduleCommitStaleAndComplete(t *testing.T) {
	s, b := setup(t)
	r := resource(t, s)
	a := rec(t, s, b, "Work", 8)
	a.Assignees = []string{r.ID}
	call(t, s, "records.save", a)
	p := call(t, s, "schedule.preview", ScheduleInput{Start: "2026-09-07"}).(ScheduleResult)
	rec(t, s, b, "Unplanned", 1)
	fail(t, s, "schedule.commit", ScheduleInput{Start: p.Start, Revision: p.Revision}, 409)
	fail(t, s, "schedule.commit", ScheduleInput{Start: p.Start, Revision: s.Store.Revision()}, 400)
	if detail(t, s, a.ID).Start != "" {
		t.Fatal("partial plan committed")
	}
}
