package githubapp

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"net/url"
	"strings"
)

type actionSpec struct {
	action, permission, method, path string
	data                             any
}

func prepareAction(r Repository, a Args) (actionSpec, error) {
	v := obj(a.Data)
	root := repoPath(r)
	spec := actionSpec{method: "POST", data: v}
	allowedFields := []string{}
	requireNumber := func() error {
		if a.Number <= 0 {
			return core.Bad("A positive issue or pull request number is required.")
		}
		return nil
	}
	switch a.Action {
	case "issue.create":
		spec.action = "issues.write"
		spec.permission = "issues"
		spec.path = root + "/issues"
		allowedFields = []string{"title", "body", "labels", "assignees"}
		if strings.TrimSpace(str(v["title"])) == "" {
			return spec, core.Bad("Issue title is required.")
		}
	case "issue.update":
		if e := requireNumber(); e != nil {
			return spec, e
		}
		spec.action = "issues.write"
		spec.permission = "issues"
		spec.method = "PATCH"
		spec.path = fmt.Sprintf("%s/issues/%d", root, a.Number)
		allowedFields = []string{"title", "body", "state", "labels", "assignees", "state_reason"}
		if len(v) == 0 {
			return spec, core.Bad("Supply at least one change.")
		}
	case "issue.comment", "pull.comment":
		if e := requireNumber(); e != nil {
			return spec, e
		}
		spec.action = "issues.write"
		spec.permission = "issues"
		spec.path = fmt.Sprintf("%s/issues/%d/comments", root, a.Number)
		if a.Action == "pull.comment" {
			spec.action = "pulls.write"
			spec.permission = "pull_requests"
		}
		allowedFields = []string{"body"}
		if strings.TrimSpace(str(v["body"])) == "" {
			return spec, core.Bad("Comment text is required.")
		}
	case "pull.create":
		spec.action = "pulls.write"
		spec.permission = "pull_requests"
		spec.path = root + "/pulls"
		allowedFields = []string{"title", "body", "head", "base", "draft"}
		if str(v["title"]) == "" || str(v["head"]) == "" || str(v["base"]) == "" {
			return spec, core.Bad("Title, head branch and base branch are required.")
		}
	case "pull.update":
		if e := requireNumber(); e != nil {
			return spec, e
		}
		spec.action = "pulls.write"
		spec.permission = "pull_requests"
		spec.method = "PATCH"
		spec.path = fmt.Sprintf("%s/pulls/%d", root, a.Number)
		allowedFields = []string{"title", "body", "state", "base"}
		if len(v) == 0 {
			return spec, core.Bad("Supply at least one change.")
		}
	case "pull.review":
		if e := requireNumber(); e != nil {
			return spec, e
		}
		spec.action = "pulls.write"
		spec.permission = "pull_requests"
		spec.path = fmt.Sprintf("%s/pulls/%d/reviews", root, a.Number)
		allowedFields = []string{"body", "event", "commit_id"}
		if !contains([]string{"COMMENT", "APPROVE", "REQUEST_CHANGES"}, str(v["event"])) {
			return spec, core.Bad("Invalid review event.")
		}
	case "pull.request-review":
		if e := requireNumber(); e != nil {
			return spec, e
		}
		spec.action = "pulls.write"
		spec.permission = "pull_requests"
		spec.path = fmt.Sprintf("%s/pulls/%d/requested_reviewers", root, a.Number)
		allowedFields = []string{"reviewers", "team_reviewers"}
	case "pull.merge":
		if e := requireNumber(); e != nil {
			return spec, e
		}
		spec.action = "pulls.merge"
		spec.permission = "contents"
		spec.method = "PUT"
		spec.path = fmt.Sprintf("%s/pulls/%d/merge", root, a.Number)
		allowedFields = []string{"sha", "merge_method"}
		sha := str(v["sha"])
		if (len(sha) != 40 && len(sha) != 64) || !isHex(sha) {
			return spec, core.Bad("The expected PR head SHA is required; stale heads must not be merged.")
		}
		if !contains([]string{"merge", "squash", "rebase"}, str(v["merge_method"])) {
			return spec, core.Bad("Invalid merge method.")
		}
	case "actions.dispatch":
		spec.action = "actions.run"
		spec.permission = "actions"
		id := a.ID
		if !positiveID(id) {
			return spec, core.Bad("Workflow ID is required.")
		}
		spec.path = root + "/actions/workflows/" + id + "/dispatches"
		allowedFields = []string{"ref", "inputs"}
		if strings.TrimSpace(str(v["ref"])) == "" || len(str(v["ref"])) > 255 {
			return spec, core.Bad("Select the branch or tag to execute.")
		}
		if len(m(v["inputs"])) > 25 {
			return spec, core.Bad("Too many workflow inputs.")
		}
	case "actions.rerun", "actions.rerun-failed", "actions.cancel":
		if !positiveID(a.ID) {
			return spec, core.Bad("Workflow run ID is required.")
		}
		spec.action = "actions.run"
		if a.Action == "actions.cancel" {
			spec.action = "actions.cancel"
		}
		spec.permission = "actions"
		suffix := strings.TrimPrefix(a.Action, "actions.")
		if suffix == "rerun-failed" {
			suffix = "rerun-failed-jobs"
		}
		spec.path = root + "/actions/runs/" + a.ID + "/" + url.PathEscape(suffix)
		spec.data = nil
	default:
		return spec, core.Bad("Unknown or unsupported GitHub action.")
	}
	for k, val := range v {
		if !contains(allowedFields, k) {
			return spec, core.Bad("Unsupported action field: " + k)
		}
		switch k {
		case "labels", "assignees", "reviewers", "team_reviewers":
			if _, ok := val.([]any); !ok || len(arr(val)) > 100 {
				return spec, core.Bad("Expected an array of at most 100 strings.")
			}
			for _, x := range arr(val) {
				if str(x) == "" || len(str(x)) > 100 {
					return spec, core.Bad("Invalid name in action array.")
				}
			}
		case "draft":
			if _, ok := val.(bool); !ok {
				return spec, core.Bad("draft must be boolean.")
			}
		case "inputs":
			if _, ok := val.(map[string]any); !ok {
				return spec, core.Bad("Workflow inputs must be an object.")
			}
			for key, x := range m(val) {
				if !ident.MatchString(key) || len(str(x)) > 10000 {
					return spec, core.Bad("Invalid workflow input.")
				}
				switch x.(type) {
				case string, bool, json.Number:
				default:
					return spec, core.Bad("Workflow inputs must be scalar values.")
				}
			}
		default:
			if _, ok := val.(string); !ok || len(str(val)) > 65000 {
				return spec, core.Bad("Invalid action text field.")
			}
		}
	}
	if state := str(v["state"]); state != "" && !contains([]string{"open", "closed"}, state) {
		return spec, core.Bad("Invalid issue or PR state.")
	}
	if len(str(v["title"])) > 256 {
		return spec, core.Bad("Title is too long.")
	}
	return spec, nil
}
func (s *Service) action(ctx context.Context, p core.Principal, a Args) (any, error) {
	if !ident.MatchString(a.RequestID) || len(a.RequestID) < 16 {
		return nil, core.Bad("A unique requestId of 16–120 characters is required.")
	}
	a.Data = json.RawMessage(strings.TrimSpace(string(a.Data)))
	if !json.Valid(a.Data) || a.Data[0] != '{' {
		return nil, core.Bad("Action data must be a JSON object.")
	}
	r, e := s.authorize(p, a.RepoID, "repository.read")
	if e != nil {
		return nil, e
	}
	spec, e := prepareAction(r, a)
	if e != nil {
		return nil, e
	}
	if _, e = s.authorize(p, r.ID, spec.action); e != nil {
		return nil, e
	}
	read := "actions.read"
	if strings.HasPrefix(a.Action, "issue.") {
		read = "issues.read"
	}
	if strings.HasPrefix(a.Action, "pull.") {
		read = "pulls.read"
	}
	if _, e = s.authorize(p, r.ID, read); e != nil {
		return nil, e
	}
	if a.Action == "issue.update" || a.Action == "issue.comment" {
		if e = s.requireIssue(ctx, p, r, a.Number); e != nil {
			return nil, e
		}
	}
	if a.Action == "pull.comment" {
		if e = s.requirePull(ctx, p, r, a.Number); e != nil {
			return nil, e
		}
	}
	app, e := s.store.App()
	if e != nil {
		return nil, e
	}
	if app.Mode == "observe" || spec.action == "pulls.merge" && app.Mode != "delivery" {
		return nil, core.Forbidden()
	}
	digest := core.HashToken(p.ID + "\n" + jsonText(a))
	var previous string
	e = s.store.db.Transaction(func(c *sqlite.Conn) error {
		rows, e := c.Query(`SELECT digest,state,result FROM gh_requests WHERE tenant=? AND id=?`, s.store.tenant, a.RequestID)
		if e != nil {
			return e
		}
		if len(rows) > 0 {
			if rows[0]["digest"] != digest {
				return core.Bad("requestId was already used for a different action.")
			}
			if rows[0]["state"] != "succeeded" {
				return &core.Problem{Status: 409, Message: "This request was already attempted. Check GitHub and the activity log before creating a new request."}
			}
			previous = rows[0]["result"].(string)
			return nil
		}
		return c.Exec(`INSERT INTO gh_requests VALUES(?,?,?,?,?)`, s.store.tenant, a.RequestID, digest, "started", "")
	})
	if e != nil {
		return nil, e
	}
	if previous != "" {
		if _, e = s.authorize(p, r.ID, spec.action); e != nil {
			return nil, e
		}
		if _, e = s.authorize(p, r.ID, read); e != nil {
			return nil, e
		}
		return json.RawMessage(previous), nil
	}
	// Deliberately no automatic mutation retry: a network timeout may follow a
	// successful external change. GitHub does not provide universal idempotency keys.
	b, _, callErr := s.client.request(ctx, r, spec.method, spec.path, spec.permission, "write", spec.data)
	state := "succeeded"
	result := map[string]any{"requestId": a.RequestID, "status": state, "executedAs": "GitHub App"}
	if len(b) > 0 {
		// The durable idempotency ledger retains a receipt, not private issue
		// bodies, workflow logs, diffs or upstream error messages.
		receipt := map[string]any{}
		v := obj(b)
		for _, k := range []string{"id", "number", "html_url", "sha", "merged"} {
			if value, ok := v[k]; ok {
				receipt[k] = value
			}
		}
		result["github"] = receipt
	}
	if callErr != nil {
		state = "uncertain"
		if api, ok := callErr.(*APIError); ok && api.Status >= 400 && api.Status < 500 {
			state = "rejected"
		}
		result = map[string]any{"requestId": a.RequestID, "status": state}
	}
	if callErr == nil && a.Action == "pull.merge" && !boolean(obj(b)["merged"]) {
		state = "rejected"
		result["status"] = state
	}
	e = s.store.db.Transaction(func(c *sqlite.Conn) error {
		if e := c.Exec(`UPDATE gh_requests SET state=?,result=? WHERE tenant=? AND id=?`, state, jsonText(result), s.store.tenant, a.RequestID); e != nil {
			return e
		}
		if e := s.audit(c, p, r.ID, a.Action, fmt.Sprintf("%s · %s · request %s", a.Action, state, a.RequestID)); e != nil {
			return e
		}
		if state == "succeeded" {
			return s.enqueueAll(c, r)
		}
		return nil
	})
	s.notify()
	if e != nil || state == "uncertain" {
		return nil, &core.Problem{Status: 409, Message: "GitHub may have accepted this action. Do not retry blindly. Check GitHub; request " + a.RequestID + " has an uncertain outcome."}
	}
	if callErr != nil {
		return nil, upstreamProblem(callErr)
	}
	if state == "rejected" {
		return nil, core.Bad("GitHub refused the merge. Check branch protections, required checks and the current head SHA.")
	}
	// Record the external outcome even if access changed during the request,
	// but do not return private receipt data under a revoked permission.
	withheld := func() error {
		return &core.Problem{Status: 409, Message: "GitHub was contacted, but permissions changed before its receipt could be returned. Keep request ID " + a.RequestID + "; verify the outcome before creating a new request."}
	}
	if _, e = s.authorize(p, r.ID, spec.action); e != nil {
		return nil, withheld()
	}
	if _, e = s.authorize(p, r.ID, read); e != nil {
		return nil, withheld()
	}
	return result, nil
}
