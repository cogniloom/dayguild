package githubapp

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"sync"
	"time"
)

type Service struct {
	store      *Store
	client     *Client
	core       *core.Service
	config     Config
	workerMu   sync.Mutex
	wake       chan struct{}
	verifyWake chan struct{}
}

func New(path string, base *core.Service, c Config) (*Service, error) {
	if c.TenantID == "" {
		c.TenantID = "default"
	}
	if c.Clock == nil {
		c.Clock = time.Now
	}
	store, e := openStore(path, c.TenantID, c.EncryptionKey, c.DatabaseKey)
	if e != nil {
		return nil, e
	}
	s := &Service{store: store, core: base, config: c, wake: make(chan struct{}, 1), verifyWake: make(chan struct{}, 1)}
	s.client = NewClient(store, c)
	return s, nil
}
func (s *Service) Close() error             { return s.store.Close() }
func (s *Service) Backup(path string) error { return s.store.Backup(path) }
func (s *Service) now() time.Time           { return s.config.Clock().UTC() }
func (s *Service) timestamp() string        { return s.now().Format("2006-01-02T15:04:05.000000000Z") }
func (s *Service) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}
func (s *Service) audit(c *sqlite.Conn, p core.Principal, repo int64, action, title string) error {
	return s.store.event(c, Event{RepoID: repo, Type: "strata", Action: action, Actor: p.Name, Title: title, At: s.timestamp()})
}
func (s *Service) repos(p core.Principal) ([]Repository, error) {
	out := []Repository{}
	e := s.store.db.With(func(c *sqlite.Conn) error {
		repos, e := list[Repository](s.store, c, "repo")
		if e != nil {
			return e
		}
		iam, e := s.iam(c)
		if e != nil {
			return e
		}
		for _, r := range repos {
			inst, e := load[Installation](s.store, c, "installation", fmt.Sprint(r.InstallationID))
			if e != nil || !s.accessCurrent(r, inst) || !allowed(p, r, iam, "repository.read") {
				continue
			}
			r.Actions = []string{}
			for _, a := range allActions {
				if allowed(p, r, iam, a) && installationAllows(inst, a) {
					r.Actions = append(r.Actions, a)
				}
			}
			visibleBases := []string{}
			for _, base := range r.BaseIDs {
				if s.core.Permission(p, "bases.read", base, "") {
					visibleBases = append(visibleBases, base)
				}
			}
			r.BaseIDs = visibleBases
			out = append(out, r)
		}
		return nil
	})
	return out, e
}
func (s *Service) Execute(ctx context.Context, p core.Principal, op string, data json.RawMessage) (any, error) {
	a, e := decode[Args](data)
	if e != nil {
		return nil, e
	}
	if a.Limit == 0 {
		a.Limit = 50
	}
	if a.Limit < 1 || a.Limit > 200 || a.Offset < 0 || a.Offset > 10000000 || len(a.Search) > 200 {
		return nil, core.Bad("Invalid pagination or search.")
	}
	switch op {
	case "github.status":
		repos, e := s.repos(p)
		if e != nil {
			return nil, e
		}
		out := map[string]any{"tenantId": s.config.TenantID, "repositories": repos, "configured": false, "admin": p.Role == "admin", "apiVersion": APIVersion}
		app, e := s.store.App()
		if e != nil && core.StatusOf(e) != 404 {
			return nil, e
		}
		if e == nil {
			out["configured"] = true
			out["app"] = map[string]any{"id": app.ID, "slug": app.Slug, "mode": app.Mode, "security": app.Security}
			if p.Role == "admin" {
				out["installationURL"] = "https://github.com/apps/" + app.Slug + "/installations/new"
			}
		}
		if p.Role == "admin" {
			e = s.store.db.With(func(c *sqlite.Conn) error {
				clause, values := permissionSQL(repos, `CASE json_extract(json,'$.kind') WHEN 'issues' THEN 'issues.read' WHEN 'pulls' THEN 'pulls.read' WHEN 'runs' THEN 'actions.read' WHEN 'jobs' THEN 'actions.read' WHEN 'checks' THEN 'actions.read' WHEN 'statuses' THEN 'actions.read' WHEN 'workflows' THEN 'actions.read' WHEN 'commits' THEN 'code.read' WHEN 'branches' THEN 'code.read' WHEN 'releases' THEN 'code.read' WHEN 'deployments' THEN 'deployments.read' WHEN 'deployment-statuses' THEN 'deployments.read' WHEN 'dependabot' THEN 'security.read' WHEN 'code-scanning' THEN 'security.read' ELSE 'repository.read' END`)
				values = append([]any{s.store.tenant}, values...)
				tasks, e := c.Query(`SELECT json FROM gh_queue WHERE tenant=? AND `+clause+` AND state<>'done' ORDER BY due LIMIT 200`, values...)
				if e != nil {
					return e
				}
				items := []Task{}
				for _, r := range tasks {
					var t Task
					if e = json.Unmarshal([]byte(r["json"].(string)), &t); e != nil {
						return e
					}
					for _, r := range repos {
						if r.ID == t.RepoID && contains(r.Actions, readAction(t.Kind)) {
							items = append(items, t)
							break
						}
					}
				}
				out["queue"] = items
				return nil
			})
			if e != nil {
				return nil, e
			}
		}
		return out, nil
	case "github.repositories":
		return s.repos(p)
	case "github.objects":
		if !validKind(a.Kind) {
			return nil, core.Bad("Unknown GitHub object type.")
		}
		repos, e := s.repos(p)
		if e != nil {
			return nil, e
		}
		ids := []int64{}
		for _, r := range repos {
			if a.RepoID != 0 && r.ID != a.RepoID {
				continue
			}
			if a.BaseID != "" && !contains(r.BaseIDs, a.BaseID) {
				continue
			}
			if !contains(r.Actions, readAction(a.Kind)) {
				continue
			}
			ids = append(ids, r.ID)
		}
		var out Page
		e = s.store.db.With(func(c *sqlite.Conn) error { var e error; out, e = s.store.query(c, a, ids); return e })
		return out, e
	case "github.detail":
		return s.detail(ctx, p, a)
	case "github.sync":
		r, e := s.authorize(p, a.RepoID, "repository.sync")
		if e != nil {
			return nil, e
		}
		e = s.enqueueSync(p, r)
		return map[string]any{"queued": e == nil}, e
	case "github.action":
		return s.action(ctx, p, a)
	case "github.permissions.get":
		if p.Role != "admin" {
			return nil, core.Forbidden()
		}
		var out IAM
		e = s.store.db.With(func(c *sqlite.Conn) error { var e error; out, e = s.iam(c); return e })
		return out, e
	case "github.permissions.save":
		v, e := decode[IAM](a.Data)
		if e != nil {
			return nil, e
		}
		return s.saveIAM(p, v)
	case "github.repository.configure":
		return s.configureRepo(p, a)
	case "github.links.list":
		return s.links(p, a)
	case "github.links.save", "github.links.delete":
		return s.saveLink(p, a, op == "github.links.delete")
	case "github.activity":
		return s.activity(p, a)
	case "github.candidates":
		return s.candidates(ctx, p, a)
	case "github.connect":
		return s.connect(ctx, p, a)
	case "github.disconnect":
		return s.disconnect(p, a)
	default:
		return nil, core.Bad("Unknown GitHub command.")
	}
}
func (s *Service) configureRepo(p core.Principal, a Args) (any, error) {
	if p.Role != "admin" {
		return nil, core.Forbidden()
	}
	v, e := decode[struct {
		BaseIDs    []string          `json:"baseIds"`
		Attributes map[string]string `json:"attributes"`
	}](a.Data)
	if e != nil {
		return nil, e
	}
	if len(v.BaseIDs) > 100 || len(v.Attributes) > 50 {
		return nil, core.Bad("Too many repository mappings.")
	}
	boot, e := s.core.Bootstrap(p)
	if e != nil {
		return nil, e
	}
	bases := boot["bases"].([]*core.Base)
	for _, id := range v.BaseIDs {
		found := false
		for _, b := range bases {
			if b.ID == id && !b.Archived {
				found = true
			}
		}
		if !found {
			return nil, core.Bad("Map only to existing bases in this tenant.")
		}
	}
	for k, val := range v.Attributes {
		if !ident.MatchString(k) || contains([]string{"id", "owner", "private", "archived"}, k) || len(val) > 200 {
			return nil, core.Bad("Invalid or reserved repository attribute.")
		}
	}
	var r Repository
	e = s.store.db.Transaction(func(c *sqlite.Conn) error {
		var e error
		r, e = s.store.repo(c, a.RepoID)
		if e != nil {
			return e
		}
		r.BaseIDs = v.BaseIDs
		r.Attributes = v.Attributes
		if e = s.store.put(c, "repo", fmt.Sprint(r.ID), r); e != nil {
			return e
		}
		return s.audit(c, p, r.ID, "repository.configured", "Updated project mappings and repository attributes")
	})
	return r, e
}
func (s *Service) links(p core.Principal, a Args) (any, error) {
	if a.RecordID != "" {
		if _, e := s.core.Execute(p, "records.get", []byte(jsonText(map[string]string{"id": a.RecordID}))); e != nil {
			return nil, e
		}
	}
	repos, e := s.repos(p)
	if e != nil {
		return nil, e
	}
	allowedRepos := map[int64]Repository{}
	for _, r := range repos {
		allowedRepos[r.ID] = r
	}
	out := []map[string]any{}
	e = s.store.db.With(func(c *sqlite.Conn) error {
		links, e := list[Link](s.store, c, "link")
		if e != nil {
			return e
		}
		iam, e := s.iam(c)
		if e != nil {
			return e
		}
		for _, l := range links {
			if _, err := s.core.Execute(p, "records.get", []byte(jsonText(map[string]string{"id": l.RecordID}))); err != nil {
				continue
			}
			if !contains(allowedRepos[l.RepoID].Actions, readAction(l.Kind)) || a.RecordID != "" && l.RecordID != a.RecordID || a.RepoID != 0 && l.RepoID != a.RepoID || a.ID != "" && l.ExternalID != a.ID || a.Kind != "" && l.Kind != a.Kind {
				continue
			}
			if sensitiveKind(l.Kind) {
				r, e := s.store.repo(c, l.RepoID)
				if e != nil || !allowed(p, r, iam, "security.read") {
					continue
				}
			}
			rows, e := c.Query(`SELECT json FROM gh_objects WHERE tenant=? AND repo=? AND kind=? AND id=?`, s.store.tenant, l.RepoID, l.Kind, l.ExternalID)
			if e != nil {
				return e
			}
			if len(rows) == 0 {
				continue
			}
			var o Object
			if e = json.Unmarshal([]byte(rows[0]["json"].(string)), &o); e != nil {
				return e
			}
			o.Payload = nil
			out = append(out, map[string]any{"link": l, "object": o})
		}
		return nil
	})
	return out, e
}
func (s *Service) saveLink(p core.Principal, a Args, remove bool) (any, error) {
	if _, e := s.authorizeRead(p, a.RepoID, a.Kind); e != nil {
		return nil, e
	}
	if _, e := s.authorize(p, a.RepoID, "links.write"); e != nil {
		return nil, e
	}
	if !validKind(a.Kind) || a.ID == "" || a.RecordID == "" {
		return nil, core.Bad("Specify a record and GitHub object.")
	}
	if sensitiveKind(a.Kind) {
		if _, e := s.authorize(p, a.RepoID, "security.read"); e != nil {
			return nil, e
		}
	}
	if _, e := s.core.Execute(p, "records.get", []byte(jsonText(map[string]string{"id": a.RecordID}))); e != nil {
		return nil, e
	}
	link := Link{a.RecordID, a.RepoID, a.Kind, a.ID}
	id := core.HashToken(jsonText(link))
	e := s.store.db.Transaction(func(c *sqlite.Conn) error {
		rows, e := c.Query(`SELECT id FROM gh_objects WHERE tenant=? AND repo=? AND kind=? AND id=?`, s.store.tenant, a.RepoID, a.Kind, a.ID)
		if e != nil {
			return e
		}
		if len(rows) == 0 && !remove {
			return core.Missing()
		}
		if remove {
			e = c.Exec(`DELETE FROM gh_documents WHERE tenant=? AND kind='link' AND id=?`, s.store.tenant, id)
		} else {
			e = s.store.put(c, "link", id, link)
		}
		if e != nil {
			return e
		}
		return s.audit(c, p, a.RepoID, "link.changed", "Changed a Strata work-item link")
	})
	return link, e
}
func (s *Service) activity(p core.Principal, a Args) (any, error) {
	repos, e := s.repos(p)
	if e != nil {
		return nil, e
	}
	selected := []Repository{}
	for _, r := range repos {
		if (a.RepoID == 0 || r.ID == a.RepoID) && (a.BaseID == "" || contains(r.BaseIDs, a.BaseID)) {
			selected = append(selected, r)
		}
	}
	out := []Event{}
	e = s.store.db.With(func(c *sqlite.Conn) error {
		clause, values := permissionSQL(selected, "COALESCE(json_extract(json,'$.readAction'),'repository.read')")
		if p.Role == "admin" && a.RepoID == 0 && a.BaseID == "" {
			clause = "(" + clause + " OR repo=0)"
		}
		args := append([]any{s.store.tenant}, values...)
		args = append(args, a.Limit, a.Offset)
		rows, e := c.Query(`SELECT json FROM gh_events WHERE tenant=? AND `+clause+` ORDER BY at DESC,id DESC LIMIT ? OFFSET ?`, args...)
		if e != nil {
			return e
		}
		for _, row := range rows {
			var v Event
			if e = json.Unmarshal([]byte(row["json"].(string)), &v); e != nil {
				return e
			}
			out = append(out, v)
		}
		return nil
	})
	return out, e
}
func (s *Service) disconnect(p core.Principal, a Args) (any, error) {
	if p.Role != "admin" {
		return nil, core.Forbidden()
	}
	e := s.store.db.Transaction(func(c *sqlite.Conn) error {
		r, e := s.store.repo(c, a.RepoID)
		if e != nil {
			return e
		}
		r.Active = false
		if e = s.store.put(c, "repo", fmt.Sprint(r.ID), r); e != nil {
			return e
		}
		if e = s.store.deleteRepoData(c, r.ID); e != nil {
			return e
		}
		return s.audit(c, p, 0, "repository.disconnected", "Repository access and cached data removed")
	})
	s.client.invalidate()
	return map[string]bool{"disconnected": e == nil}, e
}
