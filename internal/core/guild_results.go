package core

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
)

// The Guild owns the index and human review history. Object bytes and bucket
// credentials never pass through the Guild. These are private entity kinds,
// deliberately outside the record, asset, export and agent command schemas.
const (
	resultStoreKind      = "dg-result-store"
	resultKind           = "dg-result"
	resultPreferenceKind = "dg-result-preference"
)

var resultOrigin = regexp.MustCompile(`^https://[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.workers\.dev$`)
var resultHex = regexp.MustCompile(`^[a-f0-9]{64}$`)

type resultStore struct {
	Meta
	Endpoint   string
	Ciphertext string
}

type resultPreference struct {
	Meta
	Preference string
}

type resultFeedback struct {
	Author    string   `json:"author"`
	Actor     string   `json:"actor,omitempty"`
	Decision  string   `json:"decision"`
	Body      string   `json:"body"`
	CreatedAt string   `json:"createdAt"`
	FileID    string   `json:"fileId,omitempty"`
	Seconds   *float64 `json:"seconds,omitempty"`
}

type resultRevision struct {
	Meta
	Project, Record, Job, Publisher, Pair, Installation, Source, Endpoint string
	SourceVersion, StorageVersion, Expires                                int64
	Turn                                                                  int
	Manifest                                                              codex.ResultManifest
	Objects                                                               []string
	Versions                                                              []string
	State                                                                 string
	Published, AcceptedAt, ExpiredAt                                      string
	Feedback                                                              []resultFeedback
}

type resultFileView struct {
	ID string `json:"id"`
	codex.ResultFile
}

type ResultAction struct {
	ID, ProjectID, RecordID, Endpoint, Secret, Decision, Body, FileID, Preference string
	Version                                                                       int64
	Seconds                                                                       *float64
	Download                                                                      bool
}

func (t *Tx) resultStore(project string) *resultStore {
	st, e := get[resultStore](t, resultStoreKind, project)
	if e != nil {
		return &resultStore{Meta: Meta{ID: project}}
	}
	return st
}

func (s *Service) resultKey(st *resultStore) (string, error) {
	if st.Endpoint == "" || st.Ciphertext == "" {
		return "", Missing()
	}
	key, e := s.sharedContent(&SharedItem{Meta: Meta{ID: "result-key-" + st.ID}, Private: st.Ciphertext})
	if e != nil || !resultHex.MatchString(key) {
		return "", Forbidden()
	}
	return key, nil
}

func (t *Tx) resultProject(p Principal, id string) bool {
	b, e := get[Base](t, "base", id)
	return e == nil && b.Kind == "project" && !b.Paused && !b.Archived && !projectPaused(t, id) &&
		(p.ReviewerProjectID == "" || p.ReviewerProjectID == id) && t.allowed(p, "bases.read", id, "")
}

func (t *Tx) resultRecord(p Principal, project, id string) *Record {
	r, e := get[Record](t, "record", id)
	if e != nil || r.Archived || r.BaseID != project || !t.canRecord(p, id, false) || !t.allowed(p, "comments.read", project, id) || !t.fieldAllowed(p, "record", "read", project, id, "title") || !t.fieldAllowed(p, "record", "read", project, id, "description") {
		return nil
	}
	return r
}

func sourceVisible(p Principal) bool {
	return p.IsAdmin() || (p.ReviewerProjectID != "" && p.SourceAccess)
}

func (r *resultRevision) file(p Principal, id string) int {
	for n, key := range r.Objects {
		f := r.Manifest.Files[n]
		if key == id && (sourceVisible(p) || f.Kind != "source" && f.Kind != "diff") {
			return n
		}
	}
	return -1
}

func (r *resultRevision) visible(p Principal) bool {
	if r.Published == "" || r.State == "revoked" && !p.IsAdmin() {
		return false
	}
	for _, id := range r.Objects {
		if r.file(p, id) >= 0 {
			return true
		}
	}
	return false
}

func (r *resultRevision) view(p Principal, issue *Record, latest bool) map[string]any {
	m := r.Manifest
	files := []resultFileView{}
	for n, id := range r.Objects {
		if r.file(p, id) >= 0 {
			files = append(files, resultFileView{id, m.Files[n]})
		}
	}
	feedback := []resultFeedback{}
	for _, f := range r.Feedback {
		if f.FileID == "" || r.file(p, f.FileID) >= 0 {
			if p.ReviewerProjectID != "" {
				f.Author = "Project member"
				if f.Actor == p.ID {
					f.Author = "You"
				}
			}
			f.Actor = ""
			feedback = append(feedback, f)
		}
	}
	changes := m.Changes
	if changes == nil {
		changes = []codex.ResultChange{}
	}
	return map[string]any{
		"id": r.ID, "version": r.Version, "recordId": issue.ID, "key": issue.Key, "issueTitle": issue.Title,
		"title": m.Title, "summary": m.Summary, "platform": m.Platform, "engine": m.Engine, "snapshot": m.Snapshot,
		"tests": m.Tests, "createdAt": r.Published, "acceptedAt": r.AcceptedAt, "expiredAt": r.ExpiredAt, "state": r.State, "files": files, "changes": changes, "feedback": feedback, "latest": latest,
	}
}

func preferenceID(p Principal, project string) string { return HashToken(p.ID + "\n" + project) }

func (t *Tx) resultList(p Principal, a ResultAction) (any, error) {
	if !t.resultProject(p, a.ProjectID) || a.RecordID != "" && t.resultRecord(p, a.ProjectID, a.RecordID) == nil {
		return nil, Missing()
	}
	st := t.resultStore(a.ProjectID)
	pref := "all"
	if v, e := get[resultPreference](t, resultPreferenceKind, preferenceID(p, a.ProjectID)); e == nil {
		pref = v.Preference
	}
	rows := []map[string]any{}
	revisions := all[resultRevision](t, resultKind)
	// A slow upload for an older run must not supersede a newer result.
	sort.Slice(revisions, func(i, j int) bool { return newerRevision(revisions[i], revisions[j]) })
	seen := map[string]bool{}
	for _, r := range revisions {
		if r.Project != a.ProjectID || a.RecordID != "" && a.RecordID != r.Record || st.Endpoint == "" || r.Endpoint != st.Endpoint || r.Published == "" {
			continue
		}
		latest := !seen[r.Record] && r.State != "revoked"
		if latest {
			seen[r.Record] = true
		}
		if !r.visible(p) {
			continue
		}
		record := t.resultRecord(p, a.ProjectID, r.Record)
		if record == nil {
			continue
		}
		row := r.view(p, record, latest)
		row["canReview"] = t.canReviewResult(p, r)
		rows = append(rows, row)
	}
	// Reservation order determines the current revision per issue. Across
	// issues the feed is ordered by publication, regardless of record version.
	sort.SliceStable(rows, func(i, j int) bool {
		x, _ := time.Parse(time.RFC3339Nano, rows[i]["createdAt"].(string))
		y, _ := time.Parse(time.RFC3339Nano, rows[j]["createdAt"].(string))
		return x.After(y)
	})
	out := map[string]any{"owner": p.IsAdmin(), "configured": st.Endpoint != "", "sourceAccess": sourceVisible(p), "version": st.Version, "preference": pref, "results": rows}
	if p.IsAdmin() {
		out["endpoint"] = st.Endpoint
	}
	return out, nil
}

func newerRevision(r, old *resultRevision) bool {
	if r.SourceVersion != old.SourceVersion {
		return r.SourceVersion > old.SourceVersion
	}
	x, _ := time.Parse(time.RFC3339Nano, r.CreatedAt)
	y, _ := time.Parse(time.RFC3339Nano, old.CreatedAt)
	return x.After(y) || x.Equal(y) && r.ID > old.ID
}

func (s *Service) configureResults(t *Tx, p Principal, a ResultAction) error {
	if !p.IsAdmin() || !t.resultProject(p, a.ProjectID) {
		return Forbidden()
	}
	st := t.resultStore(a.ProjectID)
	if st.Version != a.Version {
		return Conflict()
	}
	if a.Endpoint == "" && a.Secret == "" {
		st.Endpoint, st.Ciphertext = "", ""
	} else {
		if !resultOrigin.MatchString(a.Endpoint) || !resultHex.MatchString(a.Secret) {
			return Bad("Enter the HTTPS workers.dev origin and a 64-digit lowercase hexadecimal signing key.")
		}
		sealed := &SharedItem{Meta: Meta{ID: "result-key-" + a.ProjectID}}
		if e := s.sharedSeal(sealed, a.Secret); e != nil {
			return e
		}
		st.Endpoint, st.Ciphertext = a.Endpoint, sealed.Private
	}
	t.event("results.storage", a.ProjectID, "Project storage updated", nil)
	return t.put(resultStoreKind, st)
}

func (t *Tx) canReviewResult(p Principal, r *resultRevision) bool {
	if p.ReviewerProjectID != "" {
		p.reviewerSubmission = true
	}
	return t.allowed(p, "comments.read", r.Project, r.Record) && t.allowed(p, "comments.write", r.Project, r.Record)
}

func (t *Tx) changeResult(p Principal, op string, a ResultAction) error {
	r, e := get[resultRevision](t, resultKind, a.ID)
	if e != nil || !r.visible(p) || !t.resultProject(p, r.Project) || t.resultRecord(p, r.Project, r.Record) == nil || r.Endpoint != t.resultStore(r.Project).Endpoint {
		return Missing()
	}
	if r.State == "revoked" || a.Version != r.Version {
		return Conflict()
	}
	if op == "revoke" {
		if !p.IsAdmin() {
			return Forbidden()
		}
		r.State = "revoked"
	} else {
		if op == "accept" || a.Decision != "comment" {
			for _, other := range all[resultRevision](t, resultKind) {
				if other.Record == r.Record && other.Project == r.Project && other.Endpoint == r.Endpoint && other.Published != "" && other.State != "revoked" && newerRevision(other, r) {
					return Conflict()
				}
			}
		}
		switch op {
		case "accept":
			if !p.IsAdmin() {
				return Forbidden()
			}
			if r.State != "approved" {
				return Conflict()
			}
			build := false
			for _, f := range r.Manifest.Files {
				if f.Kind == "build" && f.Verified {
					build = true
				}
			}
			if !build {
				return Bad("A launch-tested build is required.")
			}
			r.State = "accepted"
			r.AcceptedAt = Now()
		case "review":
			if !t.canReviewResult(p, r) {
				return Forbidden()
			}
			if len(r.Feedback) >= 200 {
				return Bad("This review is full. Publish a new revision.")
			}
			if len(a.Body) > 2000 || strings.ContainsRune(a.Body, 0) || a.Decision != "approve" && !text(a.Body, 2000) {
				return Bad("Enter feedback up to 2,000 bytes.")
			}
			if a.FileID != "" && r.file(p, a.FileID) < 0 {
				return Missing()
			}
			if a.Seconds != nil {
				n := r.file(p, a.FileID)
				if n < 0 || !finite(*a.Seconds) || *a.Seconds < 0 || *a.Seconds > 86400 || (r.Manifest.Files[n].Kind != "audio" && r.Manifest.Files[n].Kind != "video") {
					return Bad("Select a valid audio or video time.")
				}
			}
			if r.State == "accepted" && a.Decision != "comment" {
				return Conflict()
			}
			switch a.Decision {
			case "approve":
				r.State = "approved"
			case "changes_requested":
				r.State = "changes_requested"
			case "comment":
			default:
				return Bad("Unknown review decision.")
			}
			r.Feedback = append(r.Feedback, resultFeedback{p.Name, p.ID, a.Decision, strings.TrimSpace(a.Body), Now(), a.FileID, a.Seconds})
			if p.ID != r.Publisher && a.Decision != "comment" {
				if err := t.notice(r.Publisher, r.Project, "Project review", "A reviewer responded to a published result."); err != nil {
					return err
				}
			}
		default:
			return Missing()
		}
	}
	t.event("results."+op, r.Record, "Project result updated", map[string]string{"revision": r.ID, "state": r.State})
	return t.put(resultKind, r)
}

// GuildResults is deliberately session-only. An agent's MCP permissions,
// even as the owner, are never evidence of a human review or promotion.
func (s *Service) GuildResults(p Principal, op string, a ResultAction) (any, error) {
	if p.SessionID == "" || p.TokenID != "" || p.TokenScope != "" || p.guildMCP != nil || p.TenantID != s.TenantID {
		return nil, Forbidden()
	}
	var out any = map[string]bool{"ok": true}
	if op == "list" || op == "open" {
		e := s.Store.Read(func(t *Tx) error {
			if e := t.validatePrincipal(p); e != nil {
				return e
			}
			var err error
			if op == "list" {
				out, err = t.resultList(p, a)
			} else {
				out, err = s.openResult(t, p, a)
			}
			return err
		})
		return out, e
	}
	e := s.Store.Write(p, func(t *Tx) error {
		switch op {
		case "configure":
			return s.configureResults(t, p, a)
		case "preferences":
			if !t.resultProject(p, a.ProjectID) {
				return Missing()
			}
			if a.Preference != "all" && a.Preference != "mute" && a.Preference != "digest" {
				return Bad("Invalid preference.")
			}
			id := preferenceID(p, a.ProjectID)
			v, err := get[resultPreference](t, resultPreferenceKind, id)
			if err != nil {
				v = &resultPreference{Meta: Meta{ID: id}}
			}
			v.Preference = a.Preference
			t.silent = true
			return t.put(resultPreferenceKind, v)
		case "review", "accept", "revoke":
			return t.changeResult(p, op, a)
		default:
			return Missing()
		}
	})
	return out, e
}

func resultJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
