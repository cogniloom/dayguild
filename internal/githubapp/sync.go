package githubapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"net/url"
	"strings"
	"time"
)

type dataset struct{ path, wrapper, permission string }

var datasets = map[string]dataset{
	"issues":        {"/issues?state=all&sort=updated&direction=desc", "", "issues"},
	"pulls":         {"/pulls?state=all&sort=updated&direction=desc", "", "pull_requests"},
	"commits":       {"/commits", "", "contents"},
	"branches":      {"/branches", "", "contents"},
	"workflows":     {"/actions/workflows", "workflows", "actions"},
	"runs":          {"/actions/runs", "workflow_runs", "actions"},
	"releases":      {"/releases", "", "contents"},
	"deployments":   {"/deployments", "", "deployments"},
	"dependabot":    {"/dependabot/alerts", "", "vulnerability_alerts"},
	"code-scanning": {"/code-scanning/alerts", "", "security_events"},
}

func validKind(k string) bool {
	_, ok := datasets[k]
	return ok || contains([]string{"jobs", "checks", "statuses", "deployment-statuses"}, k)
}
func sensitiveKind(k string) bool { return k == "dependabot" || k == "code-scanning" }
func securityEvent(k string) bool { return k == "dependabot_alert" || k == "code_scanning_alert" }
func permissionFor(k string) string {
	if d, ok := datasets[k]; ok {
		return d.permission
	}
	switch k {
	case "jobs":
		return "actions"
	case "checks":
		return "checks"
	case "statuses":
		return "statuses"
	case "deployment-statuses":
		return "deployments"
	}
	return "metadata"
}
func pagePath(path string, page int) string {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return fmt.Sprintf("%s%sper_page=100&page=%d", path, sep, page)
}
func (s *Service) enqueueAll(c *sqlite.Conn, r Repository) error {
	appSecret, e := load[string](s.store, c, "secret", "app")
	if e != nil {
		return e
	}
	b, e := s.store.open("secret", "app", appSecret)
	if e != nil {
		return e
	}
	var app App
	if e = json.Unmarshal(b, &app); e != nil {
		return e
	}
	for kind, d := range datasets {
		if sensitiveKind(kind) && !app.Security {
			continue
		}
		if e := s.store.queue(c, Task{RepoID: r.ID, Kind: kind, Path: repoPath(r) + d.path, Page: 1, Due: s.now().Unix()}); e != nil {
			return e
		}
	}
	return nil
}
func (s *Service) enqueueSync(p core.Principal, r Repository) error {
	e := s.store.db.Transaction(func(c *sqlite.Conn) error {
		if e := s.enqueueAll(c, r); e != nil {
			return e
		}
		return s.audit(c, p, r.ID, "sync.requested", "Requested repository reconciliation")
	})
	s.notify()
	return e
}
func (s *Service) Run(ctx context.Context) {
	// One sync worker per tenant; network requests never hold the database lock.
	_ = s.VerifyAccess(ctx)
	verify := time.NewTicker(5 * time.Minute)
	defer verify.Stop()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	poll := time.NewTicker(15 * time.Minute)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-verify.C:
			_ = s.VerifyAccess(ctx)
		case <-s.verifyWake:
			_ = s.VerifyAccess(ctx)
		case <-s.wake:
		case <-ticker.C:
		case <-poll.C:
			_ = s.reconcile()
		}
		for count := 0; count < 30; count++ {
			did, _ := s.ProcessOne(ctx)
			if !did || ctx.Err() != nil {
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
}
func (s *Service) reconcile() error {
	return s.store.db.Transaction(func(c *sqlite.Conn) error {
		repos, e := list[Repository](s.store, c, "repo")
		if e != nil {
			return e
		}
		for _, r := range repos {
			if !r.Active {
				continue
			}
			i, e := load[Installation](s.store, c, "installation", fmt.Sprint(r.InstallationID))
			if e != nil || !i.Active {
				continue
			}
			for kind, d := range datasets {
				if sensitiveKind(kind) {
					secret, er := load[string](s.store, c, "secret", "app")
					if er != nil {
						return er
					}
					raw, er := s.store.open("secret", "app", secret)
					if er != nil {
						return er
					}
					var app App
					if er = json.Unmarshal(raw, &app); er != nil {
						return er
					}
					if !app.Security {
						continue
					}
				}
				rows, er := c.Query(`SELECT id FROM gh_queue WHERE tenant=? AND repo=? AND state IN ('pending','failed') AND json_extract(json,'$.kind')=? LIMIT 1`, s.store.tenant, r.ID, kind)
				if er != nil {
					return er
				}
				if len(rows) > 0 {
					continue
				}
				if er = s.store.queue(c, Task{RepoID: r.ID, Kind: kind, Path: repoPath(r) + d.path, Page: 1, Due: s.now().Unix()}); er != nil {
					return er
				}
			}
		}
		if e = c.Exec(`DELETE FROM gh_queue WHERE tenant=? AND state='done' AND due<?`, s.store.tenant, s.now().Add(-24*time.Hour).Unix()); e != nil {
			return e
		}
		// Delivery IDs are retained for 90 days; older replays can only cause a safe refetch.
		if e = c.Exec(`DELETE FROM gh_deliveries WHERE tenant=? AND at<?`, s.store.tenant, s.now().AddDate(0, 0, -90).Format("2006-01-02T15:04:05.000000000Z")); e != nil {
			return e
		}
		// Short-lived OAuth proofs are encrypted at rest and physically removed on expiry.
		for _, kind := range []string{"flow", "consent"} {
			rows, e := c.Query(`SELECT id,json FROM gh_documents WHERE tenant=? AND kind=?`, s.store.tenant, kind)
			if e != nil {
				return e
			}
			for _, r := range rows {
				var secret string
				if e = json.Unmarshal([]byte(r["json"].(string)), &secret); e != nil {
					return e
				}
				raw, e := s.store.open(kind, r["id"].(string), secret)
				if e != nil {
					return e
				}
				expires := num(obj(raw)["Expires"])
				if expires < s.now().Unix() {
					if e = c.Exec(`DELETE FROM gh_documents WHERE tenant=? AND kind=? AND id=?`, s.store.tenant, kind, r["id"]); e != nil {
						return e
					}
				}
			}
		}
		return nil
	})
}
func (s *Service) ProcessOne(ctx context.Context) (bool, error) {
	s.workerMu.Lock()
	defer s.workerMu.Unlock()
	var t Task
	var r Repository
	e := s.store.db.With(func(c *sqlite.Conn) error {
		rows, e := c.Query(`SELECT json FROM gh_queue WHERE tenant=? AND state='pending' AND due<=? ORDER BY due,id LIMIT 1`, s.store.tenant, s.now().Unix())
		if e != nil {
			return e
		}
		if len(rows) == 0 {
			return nil
		}
		if e = json.Unmarshal([]byte(rows[0]["json"].(string)), &t); e != nil {
			return e
		}
		r, e = s.store.repo(c, t.RepoID)
		return e
	})
	if e != nil {
		return false, e
	}
	if t.ID == "" {
		return false, nil
	}
	original := jsonText(t)
	path := t.Path
	if t.NextPath != "" {
		path = t.NextPath
	} else if t.Page > 0 {
		path = pagePath(path, t.Page)
	}
	// Check revocation immediately before requesting new data.
	if !r.Active {
		e = s.store.db.With(func(c *sqlite.Conn) error {
			return c.Exec(`DELETE FROM gh_queue WHERE tenant=? AND id=?`, s.store.tenant, t.ID)
		})
		return true, e
	}
	var inst Installation
	e = s.store.db.With(func(c *sqlite.Conn) error {
		var e error
		inst, e = load[Installation](s.store, c, "installation", fmt.Sprint(r.InstallationID))
		return e
	})
	if e != nil || !inst.Active {
		return true, s.finishTask(t, original, core.Forbidden())
	}
	b, h, callErr := s.client.request(ctx, r, "GET", path, permissionFor(t.Kind), "read", nil)
	if callErr != nil {
		return true, s.finishTask(t, original, callErr)
	}
	values, parseErr := extractObjects(b, t.Kind)
	if parseErr != nil {
		return true, s.finishTask(t, original, parseErr)
	}
	nextPath, hasNext, pageErr := paginationNext(h, path, t.Path)
	if pageErr != nil {
		return true, s.finishTask(t, original, pageErr)
	}
	e = s.store.db.Transaction(func(c *sqlite.Conn) error {
		current, e := s.store.repo(c, r.ID)
		if e != nil || !current.Active {
			return nil
		}
		installation, e := load[Installation](s.store, c, "installation", fmt.Sprint(current.InstallationID))
		if e != nil || !installation.Active {
			return nil
		}
		for _, value := range values {
			if t.Kind == "issues" && value["pull_request"] != nil {
				continue
			}
			o := s.normalize(r.ID, t.Kind, value)
			if e = s.store.putObject(c, o); e != nil {
				return e
			}
		}
		// Reconstruct pagination on our endpoint; never follow a supplied URL.

		if t.Page > 0 && hasNext {
			next := t
			next.ID = ""
			next.Page++
			next.Path = t.Path
			next.NextPath = nextPath
			next.Attempts = 0
			next.Error = ""
			next.Due = s.now().Unix()
			next.ID = fmt.Sprintf("%d:%s:%s:%d", r.ID, t.Kind, core.HashToken(t.Path)[:24], next.Page)
			if e = s.store.queue(c, next); e != nil {
				return e
			}
		}
		done := t
		done.State = "done"
		done.Error = ""
		done.Due = s.now().Unix()
		if e = c.Exec(`UPDATE gh_queue SET state='done',due=?,json=? WHERE tenant=? AND id=? AND json=?`, done.Due, jsonText(done), s.store.tenant, t.ID, original); e != nil {
			return e
		}
		current.LastSync = s.timestamp()
		return s.store.put(c, "repo", fmt.Sprint(current.ID), current)
	})
	return true, e
}
func (s *Service) finishTask(t Task, original string, err error) error {
	t.Attempts++
	t.Error = "GitHub request failed; retry or check App permissions."
	t.State = "pending"
	var api *APIError
	if errors.As(err, &api) {
		t.Error = api.Error()
		if !api.RetryAt.IsZero() {
			t.Due = api.RetryAt.Add(2 * time.Second).Unix()
		} else if api.Status == 403 || api.Status == 404 || api.Status == 410 || api.Status == 422 {
			t.State = "failed"
		}
	}
	if t.Due <= s.now().Unix() {
		delay := time.Second * time.Duration(1<<min(t.Attempts, 10))
		t.Due = s.now().Add(delay).Unix()
	}
	if t.Attempts >= 8 {
		t.State = "failed"
	}
	return s.store.db.With(func(c *sqlite.Conn) error {
		return c.Exec(`UPDATE gh_queue SET state=?,due=?,json=? WHERE tenant=? AND id=? AND json=?`, t.State, t.Due, jsonText(t), s.store.tenant, t.ID, original)
	})
}
func extractObjects(b []byte, kind string) ([]map[string]any, error) {
	var decoded any
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.UseNumber()
	if e := d.Decode(&decoded); e != nil {
		return nil, fmt.Errorf("invalid GitHub JSON")
	}
	if value, ok := decoded.(map[string]any); ok {
		wrapper := datasets[kind].wrapper
		if kind == "checks" {
			wrapper = "check_runs"
		}
		if kind == "jobs" {
			wrapper = "jobs"
		}
		if wrapper != "" && value[wrapper] != nil {
			decoded = value[wrapper]
		} else if value["id"] != nil || value["sha"] != nil || value["name"] != nil {
			return []map[string]any{value}, nil
		} else {
			return nil, fmt.Errorf("unexpected GitHub response shape")
		}
	}
	a, ok := decoded.([]any)
	if !ok {
		return nil, fmt.Errorf("expected a GitHub object list")
	}
	out := []map[string]any{}
	for _, v := range a {
		value, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("invalid GitHub list member")
		}
		out = append(out, value)
	}
	return out, nil
}
func (s *Service) normalize(repo int64, kind string, v map[string]any) Object {
	o := Object{RepoID: repo, Kind: kind, ID: externalID(v), Number: num(v["number"]), Title: str(v["title"]), State: str(v["state"]), URL: str(v["html_url"]), Author: str(m(v["user"])["login"]), UpdatedAt: str(v["updated_at"])}
	if o.ID == "" && num(v["number"]) > 0 {
		o.ID = fmt.Sprint(num(v["number"]))
	}
	if o.Title == "" {
		o.Title = str(v["name"])
	}
	if o.Title == "" {
		o.Title = str(v["description"])
	}
	if o.UpdatedAt == "" {
		o.UpdatedAt = str(v["created_at"])
	}
	if o.Author == "" {
		o.Author = str(m(v["actor"])["login"])
	}
	switch kind {
	case "pulls":
		if v["merged_at"] != nil || boolean(v["merged"]) {
			o.State = "merged"
		} else if boolean(v["draft"]) {
			o.State = "draft"
		}
	case "commits":
		o.Title = str(m(v["commit"])["message"])
		o.Title = strings.SplitN(o.Title, "\n", 2)[0]
		o.Author = str(m(v["author"])["login"])
		o.UpdatedAt = str(m(m(v["commit"])["committer"])["date"])
		o.State = "committed"
	case "branches":
		o.State = "active"
		if boolean(v["protected"]) {
			o.State = "protected"
		}
	case "runs", "jobs", "checks":
		o.State = str(v["status"])
		if outcome := str(v["conclusion"]); outcome != "" {
			o.State = outcome
		}
		if o.Title == "" {
			o.Title = str(v["display_title"])
		}
		if o.Number == 0 {
			o.Number = num(v["run_number"])
		}
		if o.UpdatedAt == "" {
			o.UpdatedAt = str(v["completed_at"])
		}
		if o.UpdatedAt == "" {
			o.UpdatedAt = str(v["started_at"])
		}
	case "releases":
		o.State = "published"
		if boolean(v["draft"]) {
			o.State = "draft"
		} else if boolean(v["prerelease"]) {
			o.State = "prerelease"
		}
		if o.Title == "" {
			o.Title = str(v["tag_name"])
		}
	case "deployments":
		o.Title = str(v["environment"]) + " · " + str(v["ref"])
		o.State = "created"
	case "dependabot":
		o.Title = str(m(v["security_advisory"])["summary"])
	case "code-scanning":
		o.Title = str(m(v["rule"])["description"])
	}
	if o.Title == "" {
		o.Title = kind + " " + o.ID
	}
	o.Title = bounded(o.Title, 1000)
	if o.UpdatedAt == "" {
		o.UpdatedAt = s.timestamp()
	} else if t, e := time.Parse(time.RFC3339, o.UpdatedAt); e == nil {
		o.UpdatedAt = t.UTC().Format("2006-01-02T15:04:05.000000000Z")
	}
	// Secret scanning is deliberately not subscribed: raw credentials are never ingested.
	o.Payload = json.RawMessage(jsonText(v))
	return o
}
func detailPath(r Repository, kind, id string, number int64) (string, error) {
	root := repoPath(r)
	if root == "" {
		return "", core.Bad("Invalid repository.")
	}
	if number < 0 {
		return "", core.Bad("Invalid GitHub number.")
	}
	switch kind {
	case "issues", "pulls":
		if number == 0 {
			return "", core.Bad("Issue/PR number required.")
		}
		return fmt.Sprintf("%s/%s/%d", root, kind, number), nil
	case "checks":
		if !positiveID(id) {
			return "", core.Bad("Invalid check ID.")
		}
		return root + "/check-runs/" + id, nil
	case "runs":
		if !positiveID(id) {
			return "", core.Bad("Invalid workflow run ID.")
		}
		return root + "/actions/runs/" + id, nil
	case "jobs":
		if !positiveID(id) {
			return "", core.Bad("Invalid job ID.")
		}
		return root + "/actions/jobs/" + id, nil
	case "commits":
		if len(id) < 7 || len(id) > 64 || !isHex(id) {
			return "", core.Bad("Invalid commit SHA.")
		}
		return root + "/commits/" + id, nil
	case "branches":
		if id == "" || len(id) > 255 {
			return "", core.Bad("Invalid branch.")
		}
		return root + "/branches/" + url.PathEscape(id), nil
	case "workflows":
		if !positiveID(id) {
			return "", core.Bad("Invalid workflow ID.")
		}
		return root + "/actions/workflows/" + id, nil
	case "releases", "deployments":
		if !positiveID(id) {
			return "", core.Bad("Invalid GitHub ID.")
		}
		return root + "/" + kind + "/" + id, nil
	case "dependabot", "code-scanning":
		if number == 0 {
			return "", core.Bad("Alert number required.")
		}
		return fmt.Sprintf("%s/%s/alerts/%d", root, kind, number), nil
	}
	return "", core.Bad("This object type does not have a detail endpoint.")
}
func positiveID(id string) bool {
	if id == "" || len(id) > 19 || id[0] == '0' {
		return false
	}
	for _, c := range id {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
func isHex(s string) bool {
	for _, c := range strings.ToLower(s) {
		if c < '0' || c > '9' && c < 'a' || c > 'f' {
			return false
		}
	}
	return true
}
