package githubapp

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"net/url"
	"strings"
	"time"
)

type Flow struct {
	UserID     string
	Version    int64
	Kind       string
	CookieHash string
	Expires    int64
	Mode       string
	Security   bool
	Verifier   string
}
type Consent struct {
	UserID        string
	Version       int64
	Expires       int64
	Token         string
	Login         string
	Installations []Installation
}

func (s *Service) startFlow(p core.Principal, kind, mode string, security bool) (string, string, Flow, error) {
	if p.Role != "admin" {
		return "", "", Flow{}, core.Forbidden()
	}
	_, version, e := s.core.LocalIdentity(p.ID)
	if e != nil {
		return "", "", Flow{}, e
	}
	state, cookie := core.Secret(), core.Secret()
	f := Flow{p.ID, version, kind, core.HashToken(cookie), s.now().Add(10 * time.Minute).Unix(), mode, security, core.Secret()}
	e = s.store.db.Transaction(func(c *sqlite.Conn) error {
		return s.store.put(c, "flow", core.HashToken(state), s.store.seal("flow", core.HashToken(state), []byte(jsonText(f))))
	})
	return state, cookie, f, e
}
func (s *Service) consumeFlow(state, cookie, kind string) (Flow, error) {
	var f Flow
	if len(state) != 64 || len(cookie) != 64 {
		return f, core.Forbidden()
	}
	e := s.store.db.Transaction(func(c *sqlite.Conn) error {
		secret, e := load[string](s.store, c, "flow", core.HashToken(state))
		if e != nil {
			return core.Forbidden()
		}
		raw, e := s.store.open("flow", core.HashToken(state), secret)
		if e != nil {
			return e
		}
		if e = json.Unmarshal(raw, &f); e != nil {
			return e
		}
		if f.Kind != kind || s.now().Unix() >= f.Expires || subtle.ConstantTimeCompare([]byte(f.CookieHash), []byte(core.HashToken(cookie))) != 1 {
			return core.Forbidden()
		}
		return c.Exec(`DELETE FROM gh_documents WHERE tenant=? AND kind='flow' AND id=?`, s.store.tenant, core.HashToken(state))
	})
	if e != nil {
		return f, e
	}
	p, v, e := s.core.LocalIdentity(f.UserID)
	if e != nil || v != f.Version || p.Role != "admin" {
		return f, core.Forbidden()
	}
	return f, nil
}
func (s *Service) StartSetup(p core.Principal, owner, mode string, security bool) (map[string]any, string, error) {
	if !strings.HasPrefix(s.config.PublicURL, "https://") {
		return nil, "", core.Bad("GitHub App registration requires a public HTTPS Strata origin.")
	}
	if owner != "" && !slugPattern.MatchString(owner) {
		return nil, "", core.Bad("Invalid GitHub organization name.")
	}
	if !contains([]string{"observe", "collaborate", "delivery"}, mode) {
		return nil, "", core.Bad("Choose observe, collaborate, or delivery permissions.")
	}
	if _, e := s.store.App(); e == nil {
		return nil, "", core.Bad("An app is already registered for this tenant.")
	} else if core.StatusOf(e) != 404 {
		return nil, "", e
	}
	state, cookie, _, e := s.startFlow(p, "manifest", mode, security)
	if e != nil {
		return nil, "", e
	}
	permissions := map[string]string{"metadata": "read", "contents": "read", "issues": "read", "pull_requests": "read", "actions": "read", "checks": "read", "statuses": "read", "deployments": "read"}
	if mode != "observe" {
		permissions["issues"] = "write"
		permissions["pull_requests"] = "write"
		permissions["actions"] = "write"
	}
	if mode == "delivery" {
		permissions["contents"] = "write"
	}
	events := []string{"issues", "issue_comment", "pull_request", "pull_request_review", "pull_request_review_comment", "push", "create", "delete", "workflow_run", "workflow_job", "check_run", "check_suite", "status", "release", "deployment", "deployment_status", "repository"}
	if security {
		permissions["security_events"] = "read"
		permissions["vulnerability_alerts"] = "read"
		events = append(events, "code_scanning_alert", "dependabot_alert")
	}
	manifest := map[string]any{"name": "Strata " + s.config.TenantID, "url": s.config.PublicURL, "description": "Repository delivery and project management inside Strata", "public": false, "hook_attributes": map[string]any{"url": s.config.PublicURL + "/api/github/webhook", "active": true}, "redirect_url": s.config.PublicURL + "/api/github/setup/callback", "callback_urls": []string{s.config.PublicURL + "/api/github/oauth/callback"}, "setup_url": s.config.PublicURL + "/api/github/installed", "setup_on_update": true, "default_permissions": permissions, "default_events": events}
	target := "https://github.com/settings/apps/new"
	if owner != "" {
		target = "https://github.com/organizations/" + owner + "/settings/apps/new"
	}
	target += "?state=" + url.QueryEscape(state)
	return map[string]any{"action": target, "manifest": manifest}, cookie, nil
}
func (s *Service) FinishSetup(ctx context.Context, code, state, cookie string) error {
	f, e := s.consumeFlow(state, cookie, "manifest")
	if e != nil {
		return e
	}
	if len(code) < 10 || len(code) > 256 || !ident.MatchString(code) {
		return core.Bad("Invalid GitHub manifest code.")
	}
	b, _, e := s.client.do(ctx, "POST", "https://api.github.com", "/app-manifests/"+url.PathEscape(code)+"/conversions", "", nil, nil)
	if e != nil {
		return e
	}
	v := obj(b)
	a := App{ID: num(v["id"]), Slug: str(v["slug"]), ClientID: str(v["client_id"]), PrivateKey: str(v["pem"]), ClientSecret: str(v["client_secret"]), WebhookSecret: str(v["webhook_secret"]), Mode: f.Mode, Security: f.Security}
	if a.ID <= 0 || !slugPattern.MatchString(a.Slug) || a.ClientID == "" || a.ClientSecret == "" || len(a.WebhookSecret) < 16 {
		return fmt.Errorf("GitHub returned incomplete App credentials")
	}
	if _, e = privateKey(a.PrivateKey); e != nil {
		return e
	}
	// Prevent a second, concurrent registration flow from replacing credentials.
	return s.store.db.Transaction(func(c *sqlite.Conn) error {
		if _, e := s.store.raw(c, "secret", "app"); e == nil {
			return core.Conflict()
		} else if core.StatusOf(e) != 404 {
			return e
		}
		return s.store.put(c, "secret", "app", s.store.seal("secret", "app", []byte(jsonText(a))))
	})
}
func (s *Service) StartConnect(p core.Principal) (string, string, error) {
	a, e := s.store.App()
	if e != nil {
		return "", "", e
	}
	state, cookie, f, e := s.startFlow(p, "oauth", "", false)
	if e != nil {
		return "", "", e
	}
	digest := sha256.Sum256([]byte(f.Verifier))
	q := url.Values{"client_id": {a.ClientID}, "redirect_uri": {s.config.PublicURL + "/api/github/oauth/callback"}, "state": {state}, "code_challenge": {base64.RawURLEncoding.EncodeToString(digest[:])}, "code_challenge_method": {"S256"}, "allow_signup": {"false"}}
	return "https://github.com/login/oauth/authorize?" + q.Encode(), cookie, nil
}
func (s *Service) FinishConnect(ctx context.Context, code, state, cookie string) error {
	f, e := s.consumeFlow(state, cookie, "oauth")
	if e != nil {
		return e
	}
	if len(code) < 5 || len(code) > 300 {
		return core.Bad("Invalid GitHub authorization code.")
	}
	app, e := s.store.App()
	if e != nil {
		return e
	}
	b, _, e := s.client.do(ctx, "POST", "https://github.com", "/login/oauth/access_token", "", map[string]string{"client_id": app.ClientID, "client_secret": app.ClientSecret, "code": code, "redirect_uri": s.config.PublicURL + "/api/github/oauth/callback", "code_verifier": f.Verifier}, nil)
	if e != nil {
		return e
	}
	v := obj(b)
	token := str(v["access_token"])
	if token == "" || str(v["error"]) != "" {
		return core.Bad("GitHub authorization failed. Start the connection again.")
	}
	user, _, e := s.client.do(ctx, "GET", "https://api.github.com", "/user", token, nil, nil)
	if e != nil {
		return e
	}
	consent := Consent{UserID: f.UserID, Version: f.Version, Expires: s.now().Add(10 * time.Minute).Unix(), Token: token, Login: str(obj(user)["login"]), Installations: []Installation{}}
	for page := 1; page <= 100; page++ {
		b, h, e := s.client.do(ctx, "GET", "https://api.github.com", fmt.Sprintf("/user/installations?per_page=100&page=%d", page), token, nil, nil)
		if e != nil {
			return e
		}
		for _, value := range arr(obj(b)["installations"]) {
			i := m(value)
			if num(i["app_id"]) != app.ID {
				continue
			}
			if i["suspended_at"] != nil {
				continue
			}
			consent.Installations = append(consent.Installations, Installation{ID: num(i["id"]), Account: str(m(i["account"])["login"]), Active: true})
		}
		if !nextPage(h) {
			break
		}
		if page == 100 {
			return core.Bad("Too many installations to verify in one connection.")
		}
	}
	return s.store.db.Transaction(func(c *sqlite.Conn) error {
		return s.store.put(c, "consent", f.UserID, s.store.seal("consent", f.UserID, []byte(jsonText(consent))))
	})
}
func (s *Service) consent(p core.Principal) (Consent, error) {
	var out Consent
	if p.Role != "admin" {
		return out, core.Forbidden()
	}
	e := s.store.db.With(func(c *sqlite.Conn) error {
		v, e := load[string](s.store, c, "consent", p.ID)
		if e != nil {
			return e
		}
		b, e := s.store.open("consent", p.ID, v)
		if e != nil {
			return e
		}
		return json.Unmarshal(b, &out)
	})
	if e != nil {
		return out, e
	}
	_, version, e := s.core.LocalIdentity(p.ID)
	if e != nil || out.Version != version || out.Expires <= s.now().Unix() {
		return out, core.Bad("Connection verification expired. Authorize with GitHub again.")
	}
	return out, nil
}
func (s *Service) candidates(ctx context.Context, p core.Principal, a Args) (any, error) {
	consent, e := s.consent(p)
	if e != nil {
		return nil, e
	}
	if a.ID == "" {
		return map[string]any{"login": consent.Login, "installations": consent.Installations}, nil
	}
	var inst Installation
	for _, i := range consent.Installations {
		if fmt.Sprint(i.ID) == a.ID {
			inst = i
		}
	}
	if inst.ID == 0 {
		return nil, core.Forbidden()
	}
	page := a.Offset/100 + 1
	b, h, e := s.client.do(ctx, "GET", "https://api.github.com", fmt.Sprintf("/user/installations/%d/repositories?per_page=100&page=%d", inst.ID, page), consent.Token, nil, nil)
	if e != nil {
		return nil, e
	}
	repos := []map[string]any{}
	for _, value := range arr(obj(b)["repositories"]) {
		v := m(value)
		r, e := repositoryFrom(v, inst.ID)
		if e != nil {
			return nil, e
		}
		repos = append(repos, map[string]any{"repository": r, "canConnect": boolean(m(v["permissions"])["admin"])})
	}
	return map[string]any{"repositories": repos, "hasMore": nextPage(h), "offset": a.Offset, "installation": inst}, nil
}
func (s *Service) connect(ctx context.Context, p core.Principal, a Args) (any, error) {
	consent, e := s.consent(p)
	if e != nil {
		return nil, e
	}
	input, e := decode[struct {
		RepoIDs []int64 `json:"repoIds"`
	}](a.Data)
	if e != nil {
		return nil, e
	}
	if len(input.RepoIDs) == 0 || len(input.RepoIDs) > 100 {
		return nil, core.Bad("Select 1–100 repositories per connection.")
	}
	wanted := map[int64]bool{}
	for _, id := range input.RepoIDs {
		if id <= 0 {
			return nil, core.Bad("Invalid repository ID.")
		}
		wanted[id] = true
	}
	var inst Installation
	for _, i := range consent.Installations {
		if fmt.Sprint(i.ID) == a.ID {
			inst = i
		}
	}
	if inst.ID == 0 {
		return nil, core.Forbidden()
	}
	// Re-read the user-installation intersection; a callback ID or app-wide token
	// alone never authorizes importing a private repository into a tenant.
	selected := []Repository{}
	for page := 1; page <= 10000; page++ {
		b, h, e := s.client.do(ctx, "GET", "https://api.github.com", fmt.Sprintf("/user/installations/%d/repositories?per_page=100&page=%d", inst.ID, page), consent.Token, nil, nil)
		if e != nil {
			return nil, e
		}
		for _, value := range arr(obj(b)["repositories"]) {
			v := m(value)
			id := num(v["id"])
			if !wanted[id] {
				continue
			}
			if !boolean(m(v["permissions"])["admin"]) {
				return nil, core.Forbidden()
			}
			r, e := repositoryFrom(v, inst.ID)
			if e != nil {
				return nil, e
			}
			selected = append(selected, r)
			delete(wanted, id)
		}
		if len(wanted) == 0 || !nextPage(h) {
			break
		}
	}
	if len(wanted) != 0 {
		return nil, core.Forbidden()
	}
	b, _, e := s.client.appRequest(ctx, "GET", "/app/installations/"+fmt.Sprint(inst.ID), nil)
	if e != nil {
		return nil, e
	}
	v := obj(b)
	app, e := s.store.App()
	if e != nil {
		return nil, e
	}
	if num(v["app_id"]) != app.ID || v["suspended_at"] != nil {
		return nil, core.Forbidden()
	}
	inst.CheckedAt = s.now().Unix()
	inst.Permissions = map[string]string{}
	for k, val := range m(v["permissions"]) {
		inst.Permissions[k] = str(val)
	}
	e = s.store.db.Transaction(func(c *sqlite.Conn) error {
		if e := s.store.put(c, "installation", fmt.Sprint(inst.ID), inst); e != nil {
			return e
		}
		for _, r := range selected {
			r.CheckedAt = s.now().Unix()
			if old, e := s.store.repo(c, r.ID); e == nil {
				r.BaseIDs = old.BaseIDs
				r.Attributes = old.Attributes
			}
			if e := s.store.put(c, "repo", fmt.Sprint(r.ID), r); e != nil {
				return e
			}
			if e := s.enqueueAll(c, r); e != nil {
				return e
			}
			if e := s.audit(c, p, r.ID, "repository.connected", "Repository verified and connected by "+consent.Login); e != nil {
				return e
			}
		}
		return nil
	})
	s.notify()
	return map[string]any{"connected": len(selected)}, e
}
func repositoryFrom(v map[string]any, installation int64) (Repository, error) {
	r := Repository{ID: num(v["id"]), InstallationID: installation, FullName: str(v["full_name"]), Description: str(v["description"]), URL: str(v["html_url"]), DefaultBranch: str(v["default_branch"]), Private: boolean(v["private"]), Archived: boolean(v["archived"]), Active: !boolean(v["disabled"]), Topics: stringsOf(v["topics"]), BaseIDs: []string{}, Attributes: map[string]string{}}
	parts := strings.Split(r.FullName, "/")
	if r.ID <= 0 || installation <= 0 || len(parts) != 2 || !ident.MatchString(parts[0]) || !ident.MatchString(parts[1]) {
		return r, fmt.Errorf("GitHub returned an invalid repository identity")
	}
	r.URL = "https://github.com/" + r.FullName
	return r, nil
}
