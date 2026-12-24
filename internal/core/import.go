package core

import (
	"encoding/json"
	"strings"
)

// Only flat, unassigned work can cross the file boundary. Entity IDs, grants,
// links to resources and workflow configuration are never accepted from files.
type importRow struct {
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Status      string   `json:"status"`
	Priority    string   `json:"priority"`
	Kind        string   `json:"kind"`
	Start       string   `json:"start"`
	Due         string   `json:"due"`
	Tags        []string `json:"tags"`
}
type recordImport struct {
	BaseID      string      `json:"baseId"`
	BaseVersion int64       `json:"baseVersion"`
	Rows        []importRow `json:"rows"`
}

func importRecords(t *Tx, p Principal, data json.RawMessage) ([]*Record, error) {
	if len(data) > 1<<20 {
		return nil, Bad("Import at most 1 MiB per batch.")
	}
	a, e := input[recordImport](data)
	if e != nil {
		return nil, e
	}
	if len(a.Rows) == 0 || len(a.Rows) > 50 {
		return nil, Bad("Choose between 1 and 50 tasks per batch.")
	}
	if !t.allowed(p, "bases.read", a.BaseID, "") || !t.allowed(p, "records.write", a.BaseID, "") {
		return nil, Forbidden()
	}
	b, e := get[Base](t, "base", a.BaseID)
	if e != nil {
		return nil, e
	}
	if b.Version != a.BaseVersion {
		return nil, Conflict()
	}
	if b.Kind == "portfolio" || b.Archived {
		return nil, Bad("Choose an active project for this import.")
	}
	records := make([]*Record, 0, len(a.Rows))
	for _, row := range a.Rows {
		if strings.ContainsRune(row.Description, 0) {
			return nil, Bad("Descriptions cannot contain null characters.")
		}
		saved, e := saveRecord(t, &Record{
			BaseID: b.ID, Title: row.Title, Description: row.Description, Kind: row.Kind,
			Priority: row.Priority, Status: row.Status, Start: row.Start, Due: row.Due, Tags: row.Tags,
		})
		if e != nil {
			return nil, e
		}
		// A creation rule must never turn a file upload into an agent job.
		if len(saved.Assignees) > 0 {
			return nil, Bad("A creation rule assigned work. Use a project without automatic assignment.")
		}
		records = append(records, saved)
	}
	return records, nil
}
