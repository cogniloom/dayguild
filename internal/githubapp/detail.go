package githubapp

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"io"
	"net/http"
	"net/url"
	"strings"
)

func (s *Service) detail(ctx context.Context, p core.Principal, a Args) (any, error) {
	r, e := s.authorizeRead(p, a.RepoID, a.Kind)
	if e != nil {
		return nil, e
	}
	sectionPermission := detailSectionPermission(a)
	if sectionPermission != "" {
		if _, e = s.authorize(p, a.RepoID, sectionPermission); e != nil {
			return nil, e
		}
	}
	if a.Kind == "statuses" || a.Kind == "deployment-statuses" {
		return s.indexedDetail(p, a)
	}
	// GitHub's Issues API also accepts PR numbers. Never use it to cross the
	// locally separate issue/PR permission boundaries.
	if a.Kind == "issues" && a.Action != "" {
		if e = s.requireIssue(ctx, p, r, numberID(a)); e != nil {
			return nil, e
		}
	}
	path, e := detailPath(r, a.Kind, a.ID, numberID(a))
	if e != nil {
		return nil, e
	}
	permission := permissionFor(a.Kind)
	wrapper := ""
	isList := a.Action != ""
	if a.Action != "" {
		switch {
		case a.Kind == "issues" && a.Action == "comments", a.Kind == "pulls" && a.Action == "comments":
			path = fmt.Sprintf("%s/issues/%d/comments", repoPath(r), numberID(a))
			permission = permissionFor(a.Kind)
			if a.Kind == "pulls" {
				if e = s.requirePull(ctx, p, r, numberID(a)); e != nil {
					return nil, e
				}
			}
		case a.Kind == "issues" && a.Action == "timeline":
			path += "/timeline"
		case a.Kind == "pulls" && contains([]string{"reviews", "files", "commits"}, a.Action):
			path += "/" + a.Action
		case a.Kind == "pulls" && a.Action == "review-comments":
			path += "/comments"
		case a.Kind == "pulls" && a.Action == "checks":
			b, _, err := s.client.request(ctx, r, "GET", path, permission, "read", nil)
			if err != nil {
				return nil, upstreamProblem(err)
			}
			sha := str(m(obj(b)["head"])["sha"])
			if !isHex(sha) || len(sha) < 40 {
				return nil, core.Bad("No PR head commit is available.")
			}
			path = repoPath(r) + "/commits/" + sha + "/check-runs"
			wrapper = "check_runs"
			permission = "checks"
		case a.Kind == "runs" && a.Action == "jobs":
			path += "/jobs"
			wrapper = "jobs"
		case a.Kind == "runs" && a.Action == "artifacts":
			path += "/artifacts"
			wrapper = "artifacts"
		case a.Kind == "runs" && a.Action == "pending-deployments":
			path += "/pending_deployments"
		case a.Kind == "deployments" && a.Action == "statuses":
			path += "/statuses"
		case a.Kind == "jobs" && a.Action == "logs":
			return s.jobLog(ctx, p, r, path+"/logs")
		default:
			return nil, core.Bad("Unsupported GitHub detail section.")
		}
		if a.Offset%100 != 0 {
			return nil, core.Bad("GitHub detail pages use offsets in steps of 100.")
		}
		path = pagePath(path, a.Offset/100+1)
	}
	b, h, e := s.client.request(ctx, r, "GET", path, permission, "read", nil)
	if e != nil {
		return nil, upstreamProblem(e)
	}
	// Recheck immediately after the network wait: revocation must not release data.
	if _, e = s.authorizeRead(p, r.ID, a.Kind); e != nil {
		return nil, e
	}
	if sectionPermission != "" {
		if _, e = s.authorize(p, r.ID, sectionPermission); e != nil {
			return nil, e
		}
	}
	if isList {
		var data any
		d := json.NewDecoder(strings.NewReader(string(b)))
		d.UseNumber()
		if e = d.Decode(&data); e != nil {
			return nil, e
		}
		if wrapper != "" {
			data = m(data)[wrapper]
		}
		return map[string]any{"items": data, "hasMore": nextPage(h), "offset": a.Offset, "limit": 100}, nil
	}
	v := obj(b)
	if a.Kind == "issues" && v["pull_request"] != nil {
		return nil, core.Missing()
	}
	o := s.normalize(r.ID, a.Kind, v)
	e = s.store.db.Transaction(func(c *sqlite.Conn) error {
		r, e := s.store.repo(c, r.ID)
		if e != nil || !r.Active {
			return core.Forbidden()
		}
		return s.store.putObject(c, o)
	})
	if e != nil {
		return nil, e
	}
	return map[string]any{"object": o, "data": json.RawMessage(b), "actions": r.Actions}, nil
}
func upstreamProblem(e error) error {
	if a, ok := e.(*APIError); ok {
		status := a.Status
		if status >= 500 || status < 400 {
			status = 502
		}
		message := a.Error() + " Check the repository's App permissions and feature availability."
		if !a.RetryAt.IsZero() {
			status = 429
			message = "GitHub rate limit reached. Retry after " + a.RetryAt.UTC().Format("2006-01-02 15:04:05 UTC") + "."
		}
		return &core.Problem{Status: status, Message: message}
	}
	return &core.Problem{Status: 502, Message: "GitHub is unavailable. No new repository data was returned."}
}
func safeLogURL(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return strings.HasSuffix(host, ".blob.core.windows.net") || strings.HasSuffix(host, ".actions.githubusercontent.com") || host == "results-receiver.actions.githubusercontent.com"
}
func (s *Service) jobLog(ctx context.Context, p core.Principal, r Repository, path string) (any, error) {
	token, e := s.client.token(ctx, r, map[string]string{"metadata": "read", "actions": "read"})
	if e != nil {
		return nil, upstreamProblem(e)
	}
	b, h, e := s.client.do(ctx, "GET", "https://api.github.com", path, token, nil, nil)
	if a, ok := e.(*APIError); ok && (a.Status == 302 || a.Status == 307) {
		location := h.Get("Location")
		if !safeLogURL(location) {
			return nil, core.Bad("GitHub returned a log destination outside the approved hosts.")
		}
		req, err := http.NewRequestWithContext(ctx, "GET", location, nil)
		if err != nil {
			return nil, err
		}
		response, err := s.client.http.Do(req)
		if err != nil {
			return nil, upstreamProblem(err)
		}
		defer response.Body.Close()
		if response.StatusCode != 200 {
			return nil, core.Bad("The log download expired or is not available yet.")
		}
		b, err = io.ReadAll(io.LimitReader(response.Body, (4<<20)+1))
		if err != nil {
			return nil, err
		}
		e = nil
	}
	if e != nil {
		return nil, upstreamProblem(e)
	}
	if _, e = s.authorizeRead(p, r.ID, "jobs"); e != nil {
		return nil, e
	}
	truncated := len(b) > 4<<20
	if truncated {
		b = b[:4<<20]
	}
	return map[string]any{"text": string(b), "truncated": truncated, "limitBytes": 4 << 20}, nil
}

func numberID(a Args) int64 {
	if a.Number > 0 {
		return a.Number
	}
	var n int64
	_, _ = fmt.Sscan(a.ID, &n)
	return n
}

// Detail sections may expose a different dataset than their parent object.
func detailSectionPermission(a Args) string {
	if a.Kind == "pulls" {
		switch a.Action {
		case "files", "commits", "review-comments":
			return "code.read"
		case "checks":
			return "actions.read"
		}
	}
	if a.Kind == "runs" && a.Action == "pending-deployments" {
		return "deployments.read"
	}
	return ""
}
func (s *Service) requireIssue(ctx context.Context, p core.Principal, r Repository, n int64) error {
	if n <= 0 {
		return core.Bad("Issue number required.")
	}
	b, _, e := s.client.request(ctx, r, "GET", fmt.Sprintf("%s/issues/%d", repoPath(r), n), "issues", "read", nil)
	if e != nil {
		return upstreamProblem(e)
	}
	if _, e = s.authorizeRead(p, r.ID, "issues"); e != nil {
		return e
	}
	if obj(b)["pull_request"] != nil {
		return core.Missing()
	}
	return nil
}
func (s *Service) requirePull(ctx context.Context, p core.Principal, r Repository, n int64) error {
	if n <= 0 {
		return core.Bad("PR number required.")
	}
	_, _, e := s.client.request(ctx, r, "GET", fmt.Sprintf("%s/pulls/%d", repoPath(r), n), "pull_requests", "read", nil)
	if e != nil {
		return upstreamProblem(e)
	}
	_, e = s.authorizeRead(p, r.ID, "pulls")
	return e
}

// Commit/deployment status events are immutable snapshots. GitHub offers no
// repository-wide GET-by-status-ID endpoint; show their indexed source explicitly.
func (s *Service) indexedDetail(p core.Principal, a Args) (any, error) {
	if !positiveID(a.ID) || a.Action != "" {
		return nil, core.Bad("Invalid status detail request.")
	}
	var o Object
	e := s.store.db.With(func(c *sqlite.Conn) error {
		rows, e := c.Query(`SELECT json FROM gh_objects WHERE tenant=? AND repo=? AND kind=? AND id=?`, s.store.tenant, a.RepoID, a.Kind, a.ID)
		if e != nil {
			return e
		}
		if len(rows) == 0 {
			return core.Missing()
		}
		return json.Unmarshal([]byte(rows[0]["json"].(string)), &o)
	})
	if e != nil {
		return nil, e
	}
	if _, e = s.authorizeRead(p, a.RepoID, a.Kind); e != nil {
		return nil, e
	}
	payload := o.Payload
	o.Payload = nil
	return map[string]any{"object": o, "data": payload, "source": "indexed", "notice": "Status snapshot from the last successful sync; not a live GitHub fetch."}, nil
}
