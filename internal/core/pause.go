package core

import "encoding/json"

// Project state is independent of archive state, record status and access
// policy. Only the project shell remains visible, including the resume action.
// Keep this lookup unprojected so workers and scoped readers agree.
func projectPaused(t *Tx, baseID string) bool {
	if baseID == "" {
		return false
	}
	if paused, ok := t.paused[baseID]; ok {
		return paused
	}
	b, _ := get[Base](t.unrestricted(), "base", baseID)
	if t.paused == nil {
		t.paused = make(map[string]bool)
	}
	paused := b != nil && b.Paused
	t.paused[baseID] = paused
	return paused
}

func recordPaused(t *Tx, recordID string) bool {
	if recordID == "" {
		return false
	}
	r, _ := get[Record](t.unrestricted(), "record", recordID)
	return r != nil && projectPaused(t, r.BaseID)
}

var errProjectPaused = &Problem{409, "Project paused. Use active work for dependencies or defer the affected work until the project resumes."}

func projectPausedError() error { return errProjectPaused }

// Audit rows are not ordinary projected entities. Keep active history usable
// without exposing hidden titles, dependency endpoints or relation snapshots.
func (t *Tx) activeAudit(p Principal, events []Audit) []Audit {
	reader := &Tx{store: t.store, changes: t.changes, policy: t.policy, reader: &p, paused: t.paused}
	visible := events[:0]
	for _, a := range events {
		if recordPaused(t, a.EntityID) {
			continue
		}
		hidden := false
		for _, kind := range []string{"view", "document", "rule", "pipeline", "run", "baseline"} {
			raw := t.raw(kind, a.EntityID)
			if raw == nil {
				continue
			}
			var scope struct {
				BaseID   string   `json:"baseId"`
				RecordID string   `json:"recordId"`
				Pipeline Pipeline `json:"pipeline"`
			}
			if json.Unmarshal(raw, &scope) != nil || projectPaused(t, scope.BaseID) || projectPaused(t, scope.Pipeline.BaseID) || recordPaused(t, scope.RecordID) {
				hidden = true
				break
			}
		}
		if hidden {
			continue
		}
		details, _ := a.Details.(map[string]any)
		if a.Action == "view.deleted" || a.Action == "view.saved" {
			// Earlier versions did not store the project on deleted views.
			base, _ := details["baseId"].(string)
			if projectPaused(t, base) || (base == "" && t.raw("view", a.EntityID) == nil) {
				continue
			}
		}
		if a.Action == "dependency.saved" {
			from, _ := details["from"].(string)
			if recordPaused(t, from) {
				continue
			}
		}
		if a.Action == "record.updated" {
			// Historical snapshots can mention records in other projects.
			// Apply the same relation and parent filtering as records.get.
			for _, key := range []string{"before", "after"} {
				if snapshot := details[key]; snapshot != nil {
					details[key] = reader.project("record", mustJSON(snapshot))
				}
			}
		}
		visible = append(visible, a)
	}
	return visible
}

func (t *Tx) pausedPredecessor(p Principal, id string) bool {
	r, err := get[Record](t.unrestricted(), "record", id)
	return err == nil && !r.Archived && projectPaused(t, r.BaseID) && t.recordAllowed(p, r, false)
}
