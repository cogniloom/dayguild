package core

import (
	"regexp"
	"sort"
	"strings"
)

// Shared evidence is untrusted context. It never supplies permissions,
// authorizes an action or replaces the member's answer on a private job.
type guildTaskEvidence struct {
	Comments      []string             `json:"comments,omitempty"`
	Prerequisites []*guildRelatedIssue `json:"prerequisites,omitempty"`
	References    []*guildRelatedIssue `json:"references,omitempty"`
}

type guildRelatedIssue struct {
	id            string // Private identity for matching receipts, never sent to the worker.
	Key           string `json:"key"`
	Title         string `json:"title,omitempty"`
	Status        string `json:"status,omitempty"`
	Description   string `json:"description,omitempty"`
	LatestComment string `json:"latestComment,omitempty"`
}

var guildIssueKey = regexp.MustCompile(`(?i)\b[A-Z][A-Z0-9]{1,7}-[0-9]+\b`)

func (t *Tx) taskEvidence(p Principal, r *Record) *guildTaskEvidence {
	if r == nil || t.validatePrincipal(p) != nil {
		return nil
	}
	view := *t
	policy := t.accessPolicy()
	view.reader, view.policy = &p, &policy
	// Re-read even the assigned record through the member's projections.
	// A hidden description must not trigger lookups on the member's behalf.
	visible := func(id string) *Record {
		row, err := get[Record](&view, "record", id)
		if err != nil || row.Archived {
			return nil
		}
		base, err := get[Base](&view, "base", row.BaseID)
		if err != nil || base.Archived || base.Paused {
			return nil
		}
		return row
	}
	r = visible(r.ID)
	if r == nil {
		return nil
	}

	// Resolve one hop only. Header keys select candidates, never prompt data.
	type candidate struct{ ID, Key string }
	var candidates []candidate
	prereq := map[string]bool{}
	raw := t.unrestricted()
	if err := view.indexedEach("dependency", "to", []string{r.ID}, func(id string) error {
		d, err := get[Dependency](&view, "dependency", id)
		if err == nil && d.From != r.ID && !prereq[d.From] {
			if row, err := get[candidate](raw, "record", d.From); err == nil {
				candidates = append(candidates, *row)
				prereq[d.From] = true
			}
		}
		return nil
	}); err != nil {
		return nil
	}
	keys := map[string]bool{}
	for _, key := range guildIssueKey.FindAllString(r.Description, 128) {
		keys[strings.ToUpper(key)] = true
	}
	if len(keys) != 0 {
		if err := view.indexedEach("record", "baseId", []string{r.BaseID}, func(id string) error {
			if id != r.ID && !prereq[id] {
				if row, err := get[candidate](raw, "record", id); err == nil && keys[strings.ToUpper(row.Key)] {
					candidates = append(candidates, *row)
				}
			}
			return nil
		}); err != nil {
			return nil
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Key == candidates[j].Key {
			return candidates[i].ID < candidates[j].ID
		}
		return candidates[i].Key < candidates[j].Key
	})
	var evidence guildTaskEvidence
	ids := []string{r.ID}
	related := map[string]*guildRelatedIssue{}
	for _, c := range candidates {
		group := &evidence.References
		if prereq[c.ID] {
			group = &evidence.Prerequisites
		}
		if len(*group) >= 5 {
			continue
		}
		if row := visible(c.ID); row != nil {
			related[c.ID] = &guildRelatedIssue{id: row.ID, Key: row.Key, Title: decisionPreview(row.Title, 160),
				Status: row.Status, Description: decisionPreview(strings.TrimSpace(row.Description), 480)}
			*group = append(*group, related[c.ID])
			ids = append(ids, c.ID)
		}
	}

	// Fetch comments for the selected records together. Ignore receipts that
	// merely mirror a job result, including handoffs created by this flow.
	latest := map[string][]*Comment{}
	if err := view.indexedEach("comment", "recordId", ids, func(id string) error {
		c, err := get[Comment](&view, "comment", id)
		if err != nil {
			return nil
		}
		body := strings.TrimSpace(c.Body)
		first, _, _ := strings.Cut(body, "\n")
		if body == "" || first == "Dayguild · handed_off" || first == "Dayguild · handoff" || first == "Dayguild · done" {
			return nil
		}
		list := append(latest[c.RecordID], c)
		sort.Slice(list, func(i, j int) bool {
			if list[i].CreatedAt == list[j].CreatedAt {
				return list[i].ID > list[j].ID
			}
			return list[i].CreatedAt > list[j].CreatedAt
		})
		latest[c.RecordID] = list[:min(len(list), 3)]
		return nil
	}); err != nil {
		return nil
	}
	for _, c := range latest[r.ID] {
		evidence.Comments = append(evidence.Comments, decisionPreview(strings.TrimSpace(c.Body), 480))
	}
	if len(evidence.Comments) == 0 && len(ids) == 1 {
		return nil
	}
	for id, row := range related {
		if list := latest[id]; len(list) > 0 {
			row.LatestComment = decisionPreview(strings.TrimSpace(list[0].Body), 320)
		}
	}
	return &evidence
}
