package githubapp

import (
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"strings"
)

var allActions = []string{"issues.read", "pulls.read", "actions.read", "code.read", "deployments.read", "repository.read", "repository.sync", "issues.write", "pulls.write", "pulls.merge", "actions.run", "actions.cancel", "security.read", "links.write"}
var roleActions = map[string][]string{
	"viewer":     {"repository.read", "issues.read", "pulls.read", "actions.read", "code.read", "deployments.read"},
	"triager":    {"repository.read", "issues.read", "pulls.read", "actions.read", "code.read", "deployments.read", "issues.write", "links.write"},
	"developer":  {"repository.read", "issues.read", "pulls.read", "actions.read", "code.read", "deployments.read", "repository.sync", "issues.write", "pulls.write", "actions.run", "links.write"},
	"maintainer": allActions,
}

func defaultIAM() IAM {
	return IAM{Version: 1, Grants: []Grant{}, Policies: []Policy{}, Attributes: map[string]map[string]string{}}
}
func (s *Service) iam(c *sqlite.Conn) (IAM, error) {
	v, e := load[IAM](s.store, c, "iam", "current")
	if core.StatusOf(e) == 404 {
		return defaultIAM(), nil
	}
	return v, e
}
func isReadAction(a string) bool { return strings.HasSuffix(a, ".read") }
func identityRole(p core.Principal) string {
	if p.IdentityRole != "" {
		return p.IdentityRole
	}
	return p.Role
}
func trustedAttributes(p core.Principal, r Repository, iam IAM, action string) map[string]string {
	out := map[string]string{"subject.id": p.ID, "subject.role": identityRole(p), "resource.id": fmt.Sprint(r.ID), "resource.owner": strings.Split(r.FullName, "/")[0], "resource.private": fmt.Sprint(r.Private), "resource.archived": fmt.Sprint(r.Archived), "context.action": action}
	for k, v := range iam.Attributes[p.ID] {
		out["subject."+k] = v
	}
	for k, v := range r.Attributes {
		out["resource."+k] = v
	}
	return out
}
func matches(c Condition, attrs map[string]string) bool {
	left, exists := attrs[c.Left]
	if c.Op == "not_exists" {
		return !exists || left == ""
	}
	if c.Op == "exists" {
		return exists && left != ""
	}
	if !exists {
		return false
	}
	right := c.Value
	if c.Right != "" {
		var ok bool
		right, ok = attrs[c.Right]
		if !ok {
			return false
		}
	}
	switch c.Op {
	case "eq":
		return left == right
	case "neq":
		return left != right
	case "in":
		return contains(c.Values, left)
	}
	return false
}
func allowed(p core.Principal, r Repository, iam IAM, action string) bool {
	if p.ID == "" || !r.Active || !contains(allActions, action) {
		return false
	}
	// A read-only Strata token is always an upper permission bound.
	if p.Role == "viewer" && !isReadAction(action) {
		return false
	}
	if r.Archived && !isReadAction(action) && action != "links.write" {
		return false
	}
	permit := identityRole(p) == "admin"
	for _, g := range iam.Grants {
		if g.UserID == p.ID && (g.RepoID == 0 || g.RepoID == r.ID) && contains(roleActions[g.Role], action) {
			permit = true
		}
	}
	attrs := trustedAttributes(p, r, iam, action)
	for _, rule := range iam.Policies {
		if rule.RepoID != 0 && rule.RepoID != r.ID || rule.UserID != "" && rule.UserID != p.ID || !contains(rule.Actions, action) {
			continue
		}
		match := true
		for _, c := range rule.Conditions {
			if !matches(c, attrs) {
				match = false
				break
			}
		}
		if match {
			if rule.Effect == "deny" {
				return false
			}
			if rule.Effect == "allow" {
				permit = true
			}
		}
	}
	return permit
}
func (s *Service) authorize(p core.Principal, id int64, action string) (Repository, error) {
	var r Repository
	e := s.store.db.With(func(c *sqlite.Conn) error {
		var e error
		r, e = s.store.repo(c, id)
		if e != nil {
			return e
		}
		i, e := load[Installation](s.store, c, "installation", fmt.Sprint(r.InstallationID))
		if e != nil || !s.accessCurrent(r, i) {
			return core.Missing()
		}
		iam, e := s.iam(c)
		if e != nil {
			return e
		}
		if !allowed(p, r, iam, action) || !installationAllows(i, action) {
			return core.Forbidden()
		}
		return nil
	})
	return r, e
}
func (s *Service) saveIAM(p core.Principal, v IAM) (any, error) {
	if p.Role != "admin" {
		return nil, core.Forbidden()
	}
	if len(v.Grants) > 10000 || len(v.Policies) > 1000 {
		return nil, core.Bad("Too many permission rules.")
	}
	for _, g := range v.Grants {
		if _, ok := roleActions[g.Role]; !ok || g.UserID == "" || g.RepoID < 0 {
			return nil, core.Bad("Invalid repository role grant.")
		}
		if _, _, e := s.core.LocalIdentity(g.UserID); e != nil {
			return nil, core.Bad("Grant refers to an unknown or disabled local user.")
		}
	}
	for user, attrs := range v.Attributes {
		if _, _, e := s.core.LocalIdentity(user); e != nil {
			return nil, core.Bad("Unknown attribute subject.")
		}
		if len(attrs) > 50 {
			return nil, core.Bad("Too many subject attributes.")
		}
		for k, value := range attrs {
			if !ident.MatchString(k) || k == "id" || k == "role" || len(value) > 200 {
				return nil, core.Bad("Invalid or reserved subject attribute.")
			}
		}
	}
	seen := map[string]bool{}
	for _, rule := range v.Policies {
		if seen[rule.ID] {
			return nil, core.Bad("Duplicate policy ID.")
		}
		seen[rule.ID] = true
		if rule.Effect != "allow" && rule.Effect != "deny" || !ident.MatchString(rule.ID) || strings.TrimSpace(rule.Name) == "" || len(rule.Actions) == 0 || len(rule.Conditions) > 20 || rule.RepoID < 0 {
			return nil, core.Bad("Invalid ABAC policy.")
		}
		for _, a := range rule.Actions {
			if !contains(allActions, a) {
				return nil, core.Bad("Unknown ABAC action: " + a)
			}
		}
		for _, c := range rule.Conditions {
			if c.Right != "" && c.Op != "eq" && c.Op != "neq" {
				return nil, core.Bad("Attribute comparisons support eq/neq only.")
			}
			for _, v := range c.Values {
				if len(v) > 200 {
					return nil, core.Bad("Attribute value too long.")
				}
			}
			if !validAttribute(c.Left) || c.Right != "" && !validAttribute(c.Right) || !contains([]string{"eq", "neq", "in", "exists", "not_exists"}, c.Op) || len(c.Value) > 200 || len(c.Values) > 100 {
				return nil, core.Bad("Invalid ABAC condition.")
			}
		}
	}
	e := s.store.db.Transaction(func(c *sqlite.Conn) error {
		old, e := s.iam(c)
		if e != nil {
			return e
		}
		if old.Version != v.Version {
			return core.Conflict()
		}
		v.Version++
		if e = s.store.put(c, "iam", "current", v); e != nil {
			return e
		}
		return s.audit(c, p, 0, "permissions.updated", "Repository permission policy updated")
	})
	return v, e
}
func validAttribute(v string) bool {
	parts := strings.SplitN(v, ".", 2)
	return len(parts) == 2 && contains([]string{"subject", "resource", "context"}, parts[0]) && ident.MatchString(parts[1])
}

func readAction(kind string) string {
	switch kind {
	case "issues":
		return "issues.read"
	case "pulls":
		return "pulls.read"
	case "runs", "jobs", "workflows", "checks", "statuses":
		return "actions.read"
	case "commits", "branches", "releases":
		return "code.read"
	case "deployments", "deployment-statuses":
		return "deployments.read"
	case "dependabot", "code-scanning":
		return "security.read"
	}
	return "repository.read"
}
func (s *Service) authorizeRead(p core.Principal, id int64, kind string) (Repository, error) {
	if _, e := s.authorize(p, id, "repository.read"); e != nil {
		return Repository{}, e
	}
	return s.authorize(p, id, readAction(kind))
}

// permissionSQL applies dataset and repository permissions before counting or paging.
// The expression is a constant chosen by server code, never user input.
func permissionSQL(repos []Repository, expression string) (string, []any) {
	clauses := []string{}
	args := []any{}
	for _, r := range repos {
		actions := []string{}
		for _, a := range r.Actions {
			if isReadAction(a) {
				actions = append(actions, a)
			}
		}
		if len(actions) == 0 {
			continue
		}
		clauses = append(clauses, "(repo=? AND "+expression+" IN ("+strings.TrimSuffix(strings.Repeat("?,", len(actions)), ",")+"))")
		args = append(args, r.ID)
		for _, a := range actions {
			args = append(args, a)
		}
	}
	if len(clauses) == 0 {
		return "0=1", args
	}
	return "(" + strings.Join(clauses, " OR ") + ")", args
}
func eventReadAction(event, action string) string {
	if event == "strata" {
		switch {
		case strings.HasPrefix(action, "issue."):
			return "issues.read"
		case strings.HasPrefix(action, "pull."):
			return "pulls.read"
		case strings.HasPrefix(action, "actions."):
			return "actions.read"
		}
		return "repository.read"
	}
	switch event {
	case "issues", "issue_comment":
		return "issues.read"
	case "pull_request", "pull_request_review", "pull_request_review_comment":
		return "pulls.read"
	case "workflow_run", "workflow_job", "check_run", "check_suite", "status":
		return "actions.read"
	case "push", "create", "delete", "release":
		return "code.read"
	case "deployment", "deployment_status":
		return "deployments.read"
	case "dependabot_alert", "code_scanning_alert":
		return "security.read"
	}
	return "repository.read"
}
