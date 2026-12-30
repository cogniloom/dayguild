package core

import (
	"github.com/cogniloom/dayguild/internal/sqlite"
	"strings"
	"time"
)

type GuildTaskMetrics struct {
	Created   int    `json:"created"`
	Worked    int    `json:"worked"`
	Completed int    `json:"completed"`
	AsOf      string `json:"asOf"`
}

// Project types are customizable. Keep issue types such as bugs and features,
// but exclude decisions, reference material and planning containers.
func guildTaskKind(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", "decision", "document", "doc", "note", "sprint", "objective", "milestone":
		return false
	}
	return true
}

func (j *GuildJob) workedDuring(start, end time.Time) bool {
	if j.confirmedWorking(end.Unix()) {
		return true
	}
	stamp := j.LastWorkedAt
	if stamp == "" {
		// New claims have explicit pickup evidence. Do not fall back to
		// inferring work from the lease deadline for these assignments.
		if j.Pickup != nil {
			return false
		}
		// Before LastWorkedAt, the 920-second deadline was set only on
		// claim. A cancellation, retry or approval could update UpdatedAt
		// without a worker ever touching the task again.
		claim := time.Unix(j.Deadline-920, 0)
		if !claim.Before(start) && !claim.After(end) {
			return true
		}
		if j.Turns == 0 {
			return false
		}
		switch j.State {
		case "review", "handed_off", "failed":
			stamp = j.UpdatedAt
		case "answered":
			if j.Decision != nil {
				stamp = j.Decision.AskedAt
			}
		case "queued":
			stamp = j.At // checkpoint after a worker turn
		}
	}
	at, err := time.Parse(time.RFC3339Nano, stamp)
	return err == nil && !at.Before(start) && !at.After(end)
}

// GuildTaskMetrics counts visible work items, never the number of job rows.
// Created and completed cover shared records. Work is private to the member
// whose Codex runs are visible in GuildView.
func (s *Service) GuildTaskMetrics(p Principal, minutes int) (GuildTaskMetrics, error) {
	var out GuildTaskMetrics
	if minutes < 1 || minutes > 1440 {
		return out, Bad("Choose a time window between 1 and 1440 minutes.")
	}
	if p.ID == "" || p.TenantID != "" && s.TenantID != "" && p.TenantID != s.TenantID {
		return out, Forbidden()
	}
	err := s.Store.Read(func(t *Tx) error {
		if err := t.validatePrincipal(p); err != nil {
			return err
		}
		policy := t.accessPolicy()
		t.policy = &policy
		end := time.Now().UTC()
		start := end.Add(-time.Duration(minutes) * time.Minute)
		out.AsOf = end.Format(time.RFC3339Nano)
		// The store writes UTC RFC3339Nano with variable precision. Select
		// candidates from the entire boundary second, then check exact times.
		// A live lease lasts 45s, less than the shortest supported window.
		floor := start.Format("2006-01-02T15:04:05")
		var records, jobs, changes []sqlite.Row
		err := t.store.db.With(func(c *sqlite.Conn) error {
			var err error
			records, err = c.Query(`SELECT id FROM entities WHERE kind='record' AND json_extract(json,'$.createdAt')>=?`, floor)
			if err != nil {
				return err
			}
			jobs, err = c.Query(`SELECT id FROM entities WHERE kind=? AND json_extract(json,'$.updatedAt')>=?
				AND json_extract(json,'$.kind')='task' AND json_extract(json,'$.Owner')=?`, guildRun, floor, p.ID)
			if err != nil {
				return err
			}
			// Use the indexed audit time, without the activity feed's row cap.
			// Do not return or decode audit bodies containing private fields.
			changes, err = c.Query(`SELECT entity_id AS id, at,
				json_extract(json,'$.details.before.status') AS prior,
				json_extract(json,'$.details.after.status') AS next
				FROM audit WHERE at>=? AND json_extract(json,'$.action')='record.updated'
				AND prior<>next`, floor)
			return err
		})
		if err != nil {
			return err
		}

		type task struct{ BaseID, Kind, CreatedAt string }
		tasks := map[string]*task{}
		visible := func(id string) *task {
			if r, ok := tasks[id]; ok {
				return r
			}
			r, e := get[task](t, "record", id)
			if e != nil || !guildTaskKind(r.Kind) || !t.canEntity(p, "record", t.raw("record", id), false) ||
				len(policy.FieldRules) > 0 && !t.fieldAllowed(p, "record", "read", r.BaseID, id, "kind") {
				r = nil
			}
			tasks[id] = r
			return r
		}
		inWindow := func(text string) bool {
			at, e := time.Parse(time.RFC3339Nano, text)
			return e == nil && !at.Before(start) && !at.After(end)
		}
		for _, row := range records {
			if r := visible(row["id"].(string)); r != nil && inWindow(r.CreatedAt) {
				out.Created++
			}
		}
		if len(jobs) > 0 && !t.hasFieldRestrictions(p) {
			worked := map[string]bool{}
			for _, row := range jobs {
				j, e := get[GuildJob](t, guildRun, row["id"].(string))
				if e != nil || j.Owner != p.ID || j.Kind != "task" || worked[j.RecordID] || !j.workedDuring(start, end) || visible(j.RecordID) == nil {
					continue
				}
				if j.ProjectID != "" && !t.canEntity(p, "base", t.raw("base", j.ProjectID), false) {
					continue
				}
				worked[j.RecordID] = true
			}
			out.Worked = len(worked)
		}
		completed := map[string]bool{}
		statuses := map[string]map[string]string{}
		for _, row := range changes {
			id := row["id"].(string)
			if completed[id] || !inWindow(row["at"].(string)) {
				continue
			}
			r := visible(id)
			if r == nil || len(policy.FieldRules) > 0 && !t.fieldAllowed(p, "record", "read", r.BaseID, id, "status") {
				continue
			}
			if statuses[r.BaseID] == nil {
				b, e := get[Base](t, "base", r.BaseID)
				if e != nil {
					continue
				}
				statuses[r.BaseID] = map[string]string{}
				for _, status := range b.Statuses {
					statuses[r.BaseID][status.ID] = status.Category
				}
			}
			prior, _ := row["prior"].(string)
			next, _ := row["next"].(string)
			categories := statuses[r.BaseID]
			if categories[prior] != "" && categories[prior] != "done" && categories[next] == "done" {
				completed[id] = true
			}
		}
		out.Completed = len(completed)
		return nil
	})
	return out, err
}
