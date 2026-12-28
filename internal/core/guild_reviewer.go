package core

import (
	"regexp"
	"sort"
	"strings"
	"time"
)

// Project reviewers get these projections instead of a workspace bootstrap.
// In particular, never attach the roster, assignment metadata, related record
// IDs, custom fields, private jobs, or the actor behind someone else's comment.
type ReviewerIssue struct {
	ID              string            `json:"id"`
	Key             string            `json:"key"`
	Title           string            `json:"title"`
	Description     string            `json:"description"`
	Status          string            `json:"status"`
	UpdatedAt       string            `json:"updatedAt"`
	LatestMentionAt string            `json:"latestMentionAt,omitempty"`
	Comments        []ReviewerComment `json:"comments"`
}

type ReviewerComment struct {
	Author    string `json:"author"`
	Body      string `json:"body"`
	CreatedAt string `json:"createdAt"`
}

func (t *Tx) reviewProject(id string) (*Base, error) {
	b, err := get[Base](t, "base", id)
	if err != nil || b.Kind != "project" || b.Archived {
		return nil, Missing()
	}
	if b.Paused {
		return nil, projectPausedError()
	}
	return b, nil
}

func (s *Service) CheckReviewerProject(id string) error {
	return s.Store.Read(func(t *Tx) error {
		_, err := t.reviewProject(id)
		return err
	})
}

func (t *Tx) reviewerView(p Principal, tenant, name string) map[string]any {
	project := ""
	paused := true
	if b, err := get[Base](t, "base", p.ReviewerProjectID); err == nil && b.Kind == "project" && !b.Archived && t.allowed(p, "bases.read", b.ID, "") {
		project, paused = b.Name, b.Paused
	}
	return map[string]any{
		"id": tenant, "name": name, "userId": p.ID, "owner": false,
		"reviewerProjectId": p.ReviewerProjectID, "reviewerProjectName": project,
		"reviewerPaused": paused, "sourceAccess": p.SourceAccess,
	}
}

func (t *Tx) reviewerScope(p Principal) (*Base, error) {
	if t.store.guild == nil || p.Role != "reviewer" || p.ReviewerProjectID == "" || p.UserVersion == 0 || p.SessionID == "" {
		return nil, Forbidden()
	}
	policy := t.accessPolicy()
	t.policy = &policy
	if !t.allowed(p, "bases.read", p.ReviewerProjectID, "") {
		return nil, Forbidden()
	}
	return t.reviewProject(p.ReviewerProjectID)
}

func (s *Service) ReviewerIssues(p Principal, recordID string) ([]ReviewerIssue, error) {
	out := []ReviewerIssue{}
	err := s.Store.Read(func(t *Tx) error {
		if err := t.validatePrincipal(p); err != nil {
			return err
		}
		b, err := t.reviewerScope(p)
		if err != nil {
			return err
		}
		status := map[string]string{}
		for _, v := range b.Statuses {
			status[v.ID] = v.Name
		}
		commentTargets := map[string]int{}
		for id := range t.store.docs["record"] {
			if recordID != "" && id != recordID {
				continue
			}
			r, err := get[Record](t, "record", id)
			if err != nil || r.BaseID != b.ID || r.Archived || !t.recordAllowed(p, r, false) {
				continue
			}
			read := func(field string) bool { return t.fieldAllowed(p, "record", "read", b.ID, id, field) }
			item := ReviewerIssue{ID: id, Key: r.Key, UpdatedAt: r.UpdatedAt, Comments: []ReviewerComment{}}
			if read("title") {
				item.Title = r.Title
			}
			if read("status") {
				item.Status = status[r.Status]
			}
			if recordID != "" && read("description") {
				item.Description = r.Description
			}
			if t.allowed(p, "comments.read", b.ID, id) {
				commentTargets[id] = len(out)
			}
			out = append(out, item)
		}
		if recordID != "" && len(out) == 0 {
			return Missing()
		}
		if len(commentTargets) == 0 {
			return nil
		}
		// No membership directory is sent to the browser. Restrict mention
		// timestamps to currently visible comments from this membership.
		u, err := get[User](t, "user", p.ID)
		if err != nil {
			return Forbidden()
		}
		joined, err := time.Parse(time.RFC3339Nano, u.UpdatedAt)
		if err != nil {
			return err
		}
		mention := regexp.MustCompile(`(?i)(?:^|[[:space:]\p{Z}])@(?:reviewers|` + regexp.QuoteMeta(strings.TrimSpace(u.Name)) + `)(?:$|[[:space:]\p{Z}\p{P}])`)
		latest := map[string]time.Time{}
		for _, raw := range t.store.docs["comment"] {
			c, err := decode[Comment](raw)
			if err != nil {
				continue
			}
			index, ok := commentTargets[c.RecordID]
			if !ok {
				continue
			}
			item := &out[index]
			author := "Project member"
			if c.AuthorID == p.ID {
				author = "You"
			} else if strings.Contains(c.Body, "@") && mention.MatchString(c.Body) {
				at, err := time.Parse(time.RFC3339Nano, c.CreatedAt)
				if err == nil && at.After(joined) && at.After(latest[c.RecordID]) {
					latest[c.RecordID] = at
					item.LatestMentionAt = c.CreatedAt
				}
			}
			if recordID != "" {
				item.Comments = append(item.Comments, ReviewerComment{Author: author, Body: c.Body, CreatedAt: c.CreatedAt})
			}
		}
		if recordID != "" {
			comments := out[0].Comments
			sort.Slice(comments, func(i, j int) bool { return comments[i].CreatedAt < comments[j].CreatedAt })
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].UpdatedAt == out[j].UpdatedAt {
			return out[i].ID < out[j].ID
		}
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	return out, err
}

// Whitelist two append-only operations. The internal marker is applied only
// to the permission check, so normal IAM write and field denies are honored
// without giving this principal the general record editor's capabilities.
func (s *Service) ReviewerCreate(p Principal, title, description string) (string, error) {
	title = strings.TrimSpace(title)
	if !text(title, 240) || len(description) > 20000 || strings.ContainsRune(description, 0) {
		return "", Bad("Enter a title up to 240 bytes and a description up to 20,000 bytes.")
	}
	var id string
	err := s.Store.Write(p, func(t *Tx) error {
		b, err := t.reviewerScope(p)
		if err != nil {
			return err
		}
		check := p
		check.reviewerSubmission = true
		for _, field := range []string{"title", "description", "kind", "status", "priority"} {
			if !t.fieldAllowed(check, "record", "write", b.ID, "", field) {
				return Forbidden()
			}
		}
		r := &Record{BaseID: b.ID, Title: title, Description: description, Priority: "normal"}
		for _, kind := range []string{"task", "issue", "bug"} {
			if has(b.Types, kind) {
				r.Kind = kind
				break
			}
		}
		for _, status := range b.Statuses {
			if status.Category == "todo" {
				r.Status = status.ID
				break
			}
		}
		if r.Kind == "" || r.Status == "" {
			return Bad("This project needs an issue type and an open intake status.")
		}
		if _, err := saveRecord(t, r); err != nil {
			return Bad("This project's workflow cannot accept this issue. Ask the maintainer to check the required fields and work limits.")
		}
		if len(r.Assignees) > 0 || !t.recordAllowed(check, r, true) {
			return Forbidden()
		}
		id = r.ID
		return nil
	})
	return id, err
}

func (s *Service) ReviewerComment(p Principal, id, body string) error {
	body = strings.TrimSpace(body)
	if !text(body, 10000) {
		return Bad("Enter a comment up to 10,000 bytes.")
	}
	return s.Store.Write(p, func(t *Tx) error {
		b, err := t.reviewerScope(p)
		if err != nil {
			return err
		}
		r, err := get[Record](t, "record", id)
		if err != nil || r.BaseID != b.ID || r.Archived || !t.recordAllowed(p, r, false) {
			return Missing()
		}
		check := p
		check.reviewerSubmission = true
		if !t.allowed(check, "comments.read", b.ID, id) || !t.allowed(check, "comments.write", b.ID, id) {
			return Forbidden()
		}
		if err := t.put("comment", &Comment{RecordID: id, AuthorID: p.ID, Body: body}); err != nil {
			return err
		}
		t.event("comment.added", r.ID, r.Title, nil)
		return nil
	})
}
