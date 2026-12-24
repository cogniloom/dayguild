package githubapp

import (
	"bytes"
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func require(t testing.TB, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func denied(t testing.TB, e error, status int) {
	t.Helper()
	if e == nil || core.StatusOf(e) != status {
		t.Fatalf("expected %d, got %v (%d)", status, e, core.StatusOf(e))
	}
}
func applyIAM(t testing.TB, s *Service, fn func(*IAM)) {
	t.Helper()
	require(t, s.store.db.Transaction(func(c *sqlite.Conn) error {
		v, e := s.iam(c)
		if e != nil {
			return e
		}
		fn(&v)
		return s.store.put(c, "iam", "current", v)
	}))
}
func signed(secret string, b []byte) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write(b)
	return "sha256=" + hex.EncodeToString(h.Sum(nil))
}
func deliver(t testing.TB, s *Service, event, action string, extra map[string]any) bool {
	t.Helper()
	v := map[string]any{"installation": map[string]int64{"id": 77, "app_id": 55}, "repository": githubRepo(101), "sender": map[string]string{"login": "fixture-owner"}, "action": action}
	for k, x := range extra {
		v[k] = x
	}
	b := []byte(jsonText(v))
	d, e := s.Webhook(core.ID(), event, signed("test-webhook-secret", b), b)
	require(t, e)
	return d
}
func queue(t testing.TB, s *Service, task Task) {
	t.Helper()
	task.Due = s.now().Unix()
	require(t, s.store.db.Transaction(func(c *sqlite.Conn) error { return s.store.queue(c, task) }))
}
func tasks(t testing.TB, s *Service) []Task {
	t.Helper()
	out := []Task{}
	require(t, s.store.db.With(func(c *sqlite.Conn) error {
		rows, e := c.Query(`SELECT json FROM gh_queue WHERE tenant=?`, s.store.tenant)
		if e != nil {
			return e
		}
		for _, r := range rows {
			var v Task
			if e = json.Unmarshal([]byte(r["json"].(string)), &v); e != nil {
				return e
			}
			out = append(out, v)
		}
		return nil
	}))
	return out
}
func drain(t testing.TB, s *Service) {
	t.Helper()
	for n := 0; n < 200; n++ {
		did, e := s.ProcessOne(context.Background())
		require(t, e)
		if !did {
			return
		}
	}
	t.Fatal("queue did not drain")
}
func page(t testing.TB, s *Service, p core.Principal, kind string, repo int64) Page {
	t.Helper()
	return command(t, s, p, "github.objects", Args{Kind: kind, RepoID: repo, Limit: 200}).(Page)
}

func TestEncryptedCredentialsTenantIsolationAndBackup(t *testing.T) {
	s, _ := setup(t)
	app, e := s.store.App()
	require(t, e)
	if app.ClientSecret != "test-client-secret" {
		t.Fatal(app)
	}
	var ciphertext string
	require(t, s.store.db.With(func(c *sqlite.Conn) error {
		var e error
		ciphertext, e = load[string](s.store, c, "secret", "app")
		return e
	}))
	if strings.Contains(ciphertext, "test-client-secret") {
		t.Fatal("plaintext secret")
	}
	_, e = s.store.open("secret", "other", ciphertext)
	if e == nil {
		t.Fatal("AAD substitution accepted")
	}
	copy := filepath.Join(t.TempDir(), "backup.db")
	require(t, s.Backup(copy))
	other, e := New(copy, s.core, Config{TenantID: "other", EncryptionKey: bytes.Repeat([]byte{23}, 32)})
	require(t, e)
	defer other.Close()
	repos, e := other.repos(admin)
	require(t, e)
	if len(repos) != 0 {
		t.Fatal("tenant leak")
	}
	_, e = other.store.App()
	denied(t, e, 404)
	wrong, e := NewStore(copy, "tenant-one", bytes.Repeat([]byte{24}, 32))
	require(t, e)
	defer wrong.Close()
	_, e = wrong.App()
	if e == nil {
		t.Fatal("wrong key accepted")
	}
	fresh, e := NewStore(copy, "tenant-one", bytes.Repeat([]byte{23}, 32))
	require(t, e)
	defer fresh.Close()
	got, e := fresh.App()
	require(t, e)
	if got.ID != 55 {
		t.Fatal(got)
	}
}
func TestKeyFileStableAndMissingExistingKeyFailsClosed(t *testing.T) {
	dir := t.TempDir()
	key, e := LoadKey(dir, "")
	require(t, e)
	key2, e := LoadKey(dir, "")
	require(t, e)
	if !bytes.Equal(key, key2) || len(key) != 32 {
		t.Fatal("unstable key")
	}
	info, e := os.Stat(filepath.Join(dir, "github.key"))
	require(t, e)
	if info.Mode().Perm() != 0600 {
		t.Fatal(info.Mode())
	}
	require(t, os.WriteFile(filepath.Join(dir, "github.db"), []byte("exists"), 0600))
	require(t, os.Remove(filepath.Join(dir, "github.key")))
	_, e = LoadKey(dir, "")
	if e == nil {
		t.Fatal("silently regenerated key")
	}
	_, e = LoadKey(dir, "bad")
	if e == nil {
		t.Fatal("invalid environment key accepted")
	}
}
func TestJWTSignatureLifetimeAndRestrictedTokenCache(t *testing.T) {
	s, f := setup(t)
	app, e := s.store.App()
	require(t, e)
	jwt, e := s.client.jwt(app)
	require(t, e)
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		t.Fatal(jwt)
	}
	key, e := privateKey(app.PrivateKey)
	require(t, e)
	sig, e := base64.RawURLEncoding.DecodeString(parts[2])
	require(t, e)
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	require(t, rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, sum[:], sig))
	claims, e := base64.RawURLEncoding.DecodeString(parts[1])
	require(t, e)
	v := obj(claims)
	if num(v["exp"])-num(v["iat"]) > 600 || str(v["iss"]) != "55" {
		t.Fatal(v)
	}
	r := FixtureRepository(101)
	for i := 0; i < 2; i++ {
		_, _, e = s.client.request(context.Background(), r, "GET", repoPath(r)+"/issues?state=all", "issues", "read", nil)
		require(t, e)
	}
	if f.count("POST", "/app/installations/77/access_tokens") != 1 {
		t.Fatal("token not cached")
	}
	f.mu.Lock()
	first := f.Calls[0]
	f.mu.Unlock()
	if jsonText(first.Body["repository_ids"]) != "[101]" || jsonText(first.Body["permissions"]) != `{"issues":"read","metadata":"read"}` {
		t.Fatal(first)
	}
	_, _, e = s.client.request(context.Background(), FixtureRepository(202), "GET", "/repos/acme/website", "metadata", "read", nil)
	require(t, e)
	if f.count("POST", "/app/installations/77/access_tokens") != 2 {
		t.Fatal("repo token was reused")
	}
	_, _, e = s.client.do(context.Background(), "GET", "https://evil.example", "/token", "secret", nil, nil)
	if e == nil {
		t.Fatal("untrusted host accepted")
	}
}
func TestRBACDefaultDenyTokenCeilingAndPermissionProfiles(t *testing.T) {
	s, _ := setup(t)
	for _, tc := range []struct {
		name   string
		p      core.Principal
		repo   int64
		action string
		yes    bool
	}{{"unknown", core.Principal{ID: "outsider", Role: "editor"}, 101, "repository.read", false}, {"viewer allowed", viewer, 101, "issues.read", true}, {"viewer other repo", viewer, 202, "issues.read", false}, {"viewer mutation", viewer, 101, "issues.write", false}, {"developer merge", editor, 101, "pulls.merge", false}, {"admin", admin, 202, "pulls.merge", true}} {
		t.Run(tc.name, func(t *testing.T) {
			_, e := s.authorize(tc.p, tc.repo, tc.action)
			if (e == nil) != tc.yes {
				t.Fatal(e)
			}
		})
	}
	applyIAM(t, s, func(i *IAM) { i.Grants = append(i.Grants, Grant{UserID: viewer.ID, RepoID: 101, Role: "maintainer"}) })
	_, e := s.authorize(viewer, 101, "actions.cancel")
	denied(t, e, 403)
}
func TestABACDenyOverridesAdminAndMissingAttributes(t *testing.T) {
	s, _ := setup(t)
	applyIAM(t, s, func(i *IAM) {
		i.Attributes[admin.ID] = map[string]string{"team": "untrusted"}
		i.Policies = []Policy{{ID: "boundary", Effect: "deny", Actions: []string{"pulls.merge"}, Conditions: []Condition{{Left: "resource.environment", Op: "eq", Value: "production"}, {Left: "subject.team", Op: "neq", Right: "resource.team"}}}}
	})
	_, e := s.authorize(admin, 101, "pulls.merge")
	denied(t, e, 403)
	for _, op := range []string{"eq", "neq", "in", "exists"} {
		if matches(Condition{Left: "subject.unknown", Op: op, Value: ""}, map[string]string{}) {
			t.Fatal("missing attribute matched", op)
		}
	}
	if !matches(Condition{Left: "subject.unknown", Op: "not_exists"}, map[string]string{}) {
		t.Fatal("not_exists failed")
	}
	applyIAM(t, s, func(i *IAM) { i.Attributes[admin.ID]["team"] = "platform" })
	_, e = s.authorize(admin, 101, "pulls.merge")
	require(t, e)
}
func TestDatasetPermissionsFilterCountsActivityQueueAndLinks(t *testing.T) {
	s, _ := setup(t)
	applyIAM(t, s, func(i *IAM) {
		i.Policies = []Policy{{ID: "no-code", Effect: "deny", Actions: []string{"code.read", "security.read", "issues.read"}}}
	})
	if page(t, s, admin, "commits", 0).Total != 0 || page(t, s, admin, "dependabot", 0).Total != 0 || page(t, s, admin, "issues", 0).Total != 0 {
		t.Fatal("count leak")
	}
	if page(t, s, admin, "pulls", 0).Total != 6 {
		t.Fatal("wrong visible count")
	}
	events := command(t, s, admin, "github.activity", Args{Limit: 200}).([]Event)
	for _, e := range events {
		if contains([]string{"push", "issues"}, e.Type) {
			t.Fatal("event leak", e)
		}
	}
	for i := 0; i < 210; i++ {
		queue(t, s, Task{ID: fmt.Sprintf("hidden-%d", i), RepoID: 101, Kind: "issues", Path: "/repos/acme/platform/issues", Page: 1})
	}
	queue(t, s, Task{ID: "visible", RepoID: 101, Kind: "pulls", Path: "/repos/acme/platform/pulls", Page: 1})
	status := command(t, s, admin, "github.status", Args{}).(map[string]any)
	q := status["queue"].([]Task)
	if len(q) != 1 || q[0].ID != "visible" {
		t.Fatal("filter after limit", len(q))
	}
	_, e := s.detail(context.Background(), admin, Args{RepoID: 101, Kind: "issues", Number: 1})
	denied(t, e, 403)
}
func TestSchemaValidationAndIAMOptimisticConcurrency(t *testing.T) {
	s, _ := setup(t)
	for _, raw := range []string{`{"bogus":1}`, `{"kind":"issues"} {}`, `{"limit":201}`, `{"offset":-1}`, `{"kind":"made-up"}`} {
		_, e := s.Execute(context.Background(), admin, "github.objects", []byte(raw))
		denied(t, e, 400)
	}
	iam := defaultIAM()
	_, e := s.saveIAM(admin, iam)
	require(t, e)
	_, e = s.saveIAM(admin, iam)
	denied(t, e, 409)
	iam.Version = 2
	iam.Policies = []Policy{{ID: "dup", Name: "Deny", Effect: "deny", Actions: []string{"issues.read"}}, {ID: "dup", Name: "Deny", Effect: "deny", Actions: []string{"issues.read"}}}
	_, e = s.saveIAM(admin, iam)
	denied(t, e, 400)
	_, e = s.saveIAM(editor, defaultIAM())
	denied(t, e, 403)
}
func TestWebhookRawSignatureReplayAndInstallationBoundary(t *testing.T) {
	s, _ := setup(t)
	v := map[string]any{"installation": map[string]int64{"id": 77}, "repository": githubRepo(101), "action": "edited", "issue": map[string]int{"number": 1}}
	b := []byte(jsonText(v))
	sig := signed("test-webhook-secret", b)
	dupe, e := s.Webhook("delivery-one", "issues", sig, b)
	require(t, e)
	if dupe {
		t.Fatal("first duplicate")
	}
	dupe, e = s.Webhook("delivery-one", "issues", sig, b)
	require(t, e)
	if !dupe || len(tasks(t, s)) != 1 {
		t.Fatal("not deduplicated")
	}
	_, e = s.Webhook("delivery-two", "issues", sig, append(b, ' '))
	denied(t, e, 403)
	v["action"] = "closed"
	other := []byte(jsonText(v))
	_, e = s.Webhook("delivery-one", "issues", signed("test-webhook-secret", other), other)
	denied(t, e, 400)
	v["installation"] = map[string]int64{"id": 999}
	other = []byte(jsonText(v))
	_, e = s.Webhook("delivery-three", "issues", signed("test-webhook-secret", other), other)
	require(t, e)
	if len(tasks(t, s)) != 1 {
		t.Fatal("wrong installation queued")
	}
}
func TestWebhookDeletionRevocationAndNoAutomaticNewRepoGrant(t *testing.T) {
	s, _ := setup(t)
	deliver(t, s, "delete", "", map[string]any{"ref_type": "branch", "ref": "feature/scheduling"})
	if page(t, s, admin, "branches", 101).Total != 1 {
		t.Fatal("branch not deleted")
	}
	deliver(t, s, "release", "deleted", map[string]any{"release": map[string]int{"id": 801}})
	if page(t, s, admin, "releases", 101).Total != 0 {
		t.Fatal("release not deleted")
	}
	deliver(t, s, "installation_repositories", "added", map[string]any{"repositories_added": []any{map[string]int{"id": 303}}})
	repos, e := s.repos(admin)
	require(t, e)
	if len(repos) != 2 {
		t.Fatal("auto-connected repo")
	}
	deliver(t, s, "installation_repositories", "removed", map[string]any{"repositories_removed": []any{map[string]int{"id": 101}}})
	_, e = s.authorize(admin, 101, "repository.read")
	if e == nil {
		t.Fatal("revocation failed")
	}
	if page(t, s, admin, "issues", 101).Total != 0 {
		t.Fatal("cache leaked")
	}
	deliver(t, s, "installation", "suspend", nil)
	repos, e = s.repos(admin)
	require(t, e)
	if len(repos) != 0 {
		t.Fatal("installation suspension failed")
	}
	deliver(t, s, "installation", "unsuspend", nil)
	repos, e = s.repos(admin)
	require(t, e)
	if len(repos) != 0 {
		t.Fatal("unsafe implicit restore")
	}
}
func TestAuthoritativeWebhookFetchAndRestartedQueue(t *testing.T) {
	s, f := setup(t)
	deliver(t, s, "issues", "closed", map[string]any{"issue": map[string]any{"number": 1, "title": "Untrusted stale title", "state": "closed"}})
	f.Objects[101]["issues"][0]["title"] = "Authoritative current title"
	f.Objects[101]["issues"][0]["updated_at"] = time.Now().UTC().Format(time.RFC3339)
	backup := filepath.Join(t.TempDir(), "resume.db")
	require(t, s.Backup(backup))
	other, e := New(backup, s.core, s.config)
	require(t, e)
	defer other.Close()
	drain(t, other)
	p := page(t, other, admin, "issues", 101)
	found := false
	for _, o := range p.Items {
		if o.Number == 1 {
			found = o.Title == "Authoritative current title" && o.State == "open"
		}
	}
	if !found {
		t.Fatal("used stale payload or lost durable job")
	}
}
func TestQueueConcurrentReenqueueNotLost(t *testing.T) {
	s, f := setup(t)
	task := Task{RepoID: 101, Kind: "issues", Path: "/repos/acme/platform/issues/1"}
	queue(t, s, task)
	f.Override = func(req *http.Request, b []byte) (*http.Response, error, bool) {
		if req.URL.Path == task.Path {
			queue(t, s, task)
		}
		return nil, nil, false
	}
	did, e := s.ProcessOne(context.Background())
	require(t, e)
	if !did {
		t.Fatal("no task")
	}
	qs := tasks(t, s)
	if len(qs) != 1 || qs[0].State != "pending" {
		t.Fatal("inflight task erased webhook", qs)
	}
}
func TestPaginatedBackfillAndCursorSafety(t *testing.T) {
	s, f := setup(t)
	vs := []map[string]any{}
	for n := 0; n < 205; n++ {
		vs = append(vs, cloneMap(map[string]any{"id": 5000 + n, "number": 5000 + n, "title": fmt.Sprintf("Issue %d", n), "state": "open", "updated_at": time.Now().UTC().Format(time.RFC3339)}))
	}
	f.Objects[101]["issues"] = vs
	queue(t, s, Task{RepoID: 101, Kind: "issues", Path: "/repos/acme/platform/issues?state=all", Page: 1})
	drain(t, s)
	if f.count("GET", "/repos/acme/platform/issues?") != 3 || page(t, s, admin, "issues", 101).Total != 212 {
		t.Fatal("pagination incomplete")
	}
	cases := []struct {
		link string
		ok   bool
	}{{`<https://api.github.com/repos/acme/platform/dependabot/alerts?after=Y3Vyc29y&page=2>; rel="next"`, true}, {`<https://evil.test/repos/acme/platform/dependabot/alerts?after=x>; rel="next"`, false}, {`<https://api.github.com/user?after=x>; rel="next"`, false}, {`<https://api.github.com/repos/acme/platform/dependabot/alerts?page=1>; rel="next"`, false}}
	for _, tc := range cases {
		_, _, e := paginationNext(http.Header{"Link": []string{tc.link}}, "/repos/acme/platform/dependabot/alerts?page=1&per_page=100", "/repos/acme/platform/dependabot/alerts")
		if (e == nil) != tc.ok {
			t.Fatal(tc.link, e)
		}
	}
}
func TestInvalidPaginationGetsBackoffNotHotLoop(t *testing.T) {
	s, f := setup(t)
	f.Override = func(r *http.Request, b []byte) (*http.Response, error, bool) {
		if r.URL.Path == "/repos/acme/platform/issues" {
			return response(200, []any{}, "Link", `<https://evil.test/?page=2>; rel="next"`), nil, true
		}
		return nil, nil, false
	}
	queue(t, s, Task{RepoID: 101, Kind: "issues", Path: "/repos/acme/platform/issues", Page: 1})
	did, e := s.ProcessOne(context.Background())
	require(t, e)
	if !did {
		t.Fatal("not processed")
	}
	q := tasks(t, s)[0]
	if q.Attempts != 1 || q.Due <= s.now().Unix() {
		t.Fatal("no backoff", q)
	}
}
func TestRateLimitsAndPermissionFailureDoNotBlockOtherDatasets(t *testing.T) {
	s, f := setup(t)
	f.Override = func(r *http.Request, b []byte) (*http.Response, error, bool) {
		if strings.Contains(r.URL.Path, "/dependabot/") {
			return response(403, map[string]string{"message": "forbidden"}), nil, true
		}
		return nil, nil, false
	}
	queue(t, s, Task{ID: "a", RepoID: 101, Kind: "dependabot", Path: "/repos/acme/platform/dependabot/alerts", Page: 1})
	queue(t, s, Task{ID: "b", RepoID: 101, Kind: "issues", Path: "/repos/acme/platform/issues", Page: 1})
	drain(t, s)
	q := tasks(t, s)
	states := map[string]string{}
	for _, v := range q {
		states[v.ID] = v.State
	}
	if states["a"] != "failed" || states["b"] != "done" {
		t.Fatal(states)
	}
	f.Override = func(r *http.Request, b []byte) (*http.Response, error, bool) {
		if strings.Contains(r.URL.Path, "/issues") {
			return response(429, map[string]string{"message": "rate limited"}, "Retry-After", "90"), nil, true
		}
		return nil, nil, false
	}
	queue(t, s, Task{ID: "c", RepoID: 101, Kind: "issues", Path: "/repos/acme/platform/issues", Page: 1})
	did, e := s.ProcessOne(context.Background())
	require(t, e)
	if !did {
		t.Fatal("not run")
	}
	for _, v := range tasks(t, s) {
		if v.ID == "c" && v.Due < s.now().Add(90*time.Second).Unix() {
			t.Fatal(v)
		}
	}
}
func TestAccessLeaseExpiryAndMissedRevocation(t *testing.T) {
	s, f := setup(t)
	require(t, s.store.db.With(func(c *sqlite.Conn) error {
		r, e := s.store.repo(c, 101)
		if e != nil {
			return e
		}
		r.CheckedAt = s.now().Add(-31 * time.Minute).Unix()
		return s.store.put(c, "repo", "101", r)
	}))
	repos, e := s.repos(admin)
	require(t, e)
	if len(repos) != 1 {
		t.Fatal("expired cache visible")
	}
	require(t, s.VerifyAccess(context.Background()))
	repos, e = s.repos(admin)
	require(t, e)
	if len(repos) != 2 {
		t.Fatal("verification failed")
	}
	f.Override = func(r *http.Request, b []byte) (*http.Response, error, bool) {
		if r.URL.Path == "/installation/repositories" && strings.HasSuffix(r.Header.Get("Authorization"), "-101") {
			return response(200, map[string]any{"repositories": []any{}}), nil, true
		}
		return nil, nil, false
	}
	require(t, ignoreUpstream(s.VerifyAccess(context.Background())))
	if page(t, s, admin, "issues", 101).Total != 0 {
		t.Fatal("missed revocation leak")
	}
}
func ignoreUpstream(e error) error {
	if _, ok := e.(*APIError); ok {
		return nil
	}
	return e
}
func TestInstallationPermissionRemovalHidesPreviouslyCachedData(t *testing.T) {
	s, f := setup(t)
	f.Override = func(r *http.Request, b []byte) (*http.Response, error, bool) {
		if r.URL.Path == "/app/installations/77" {
			perms := testPermissions()
			delete(perms, "issues")
			return response(200, map[string]any{"id": 77, "app_id": 55, "permissions": perms}), nil, true
		}
		return nil, nil, false
	}
	require(t, s.VerifyAccess(context.Background()))
	if page(t, s, admin, "issues", 0).Total != 0 {
		t.Fatal("removed permission cache leaked")
	}
	if page(t, s, admin, "pulls", 0).Total != 6 {
		t.Fatal("other datasets lost")
	}
}
func TestDetailSectionsAndSafeLogsAndArtifacts(t *testing.T) {
	s, f := setup(t)
	for _, a := range []Args{{RepoID: 101, Kind: "issues", Number: 1}, {RepoID: 101, Kind: "issues", Number: 1, Action: "comments"}, {RepoID: 101, Kind: "pulls", Number: 11, Action: "files"}, {RepoID: 101, Kind: "pulls", Number: 11, Action: "checks"}, {RepoID: 101, Kind: "runs", ID: "401", Action: "jobs"}, {RepoID: 101, Kind: "runs", ID: "401", Action: "pending-deployments"}, {RepoID: 101, Kind: "deployments", ID: "901", Action: "statuses"}, {RepoID: 101, Kind: "checks", ID: "601"}} {
		t.Run(a.Kind+"/"+a.Action, func(t *testing.T) { _, e := s.detail(context.Background(), admin, a); require(t, e) })
	}
	out, e := s.detail(context.Background(), admin, Args{RepoID: 101, Kind: "jobs", ID: "501", Action: "logs"})
	require(t, e)
	if !strings.Contains(out.(map[string]any)["text"].(string), "PASS") {
		t.Fatal(out)
	}
	for _, c := range f.Calls {
		if strings.Contains(c.Path, "sig=test") && c.Auth != "" {
			t.Fatal("credential forwarded")
		}
	}
	target, e := s.ArtifactURL(context.Background(), admin, 101, "1001")
	require(t, e)
	if !strings.HasPrefix(target, "https://fixture.blob.core.windows.net/") {
		t.Fatal(target)
	}
	for _, u := range []string{"http://evil.example", "https://evil.example", "https://foo.blob.core.windows.net.evil.test", "https://user@foo.blob.core.windows.net/x", "https://foo.blob.core.windows.net:444/x"} {
		if safeLogURL(u) {
			t.Fatal("unsafe URL", u)
		}
	}
	_, e = s.detail(context.Background(), admin, Args{RepoID: 101, Kind: "runs", ID: "401", Action: "jobs", Offset: 1})
	denied(t, e, 400)
}
func TestRevocationDuringDetailOrArtifactRequest(t *testing.T) {
	for _, artifact := range []bool{false, true} {
		t.Run(fmt.Sprint(artifact), func(t *testing.T) {
			s, f := setup(t)
			f.Override = func(r *http.Request, b []byte) (*http.Response, error, bool) {
				if r.URL.Path == "/repos/acme/platform/issues/1" || strings.Contains(r.URL.Path, "/artifacts/") {
					require(t, s.revokeRepo(101))
				}
				return nil, nil, false
			}
			var e error
			if artifact {
				_, e = s.ArtifactURL(context.Background(), admin, 101, "1001")
			} else {
				_, e = s.detail(context.Background(), admin, Args{RepoID: 101, Kind: "issues", Number: 1})
			}
			if e == nil {
				t.Fatal("revoked data returned")
			}
		})
	}
}
func TestMutationsIdempotentAndAudited(t *testing.T) {
	s, f := setup(t)
	a := Args{RepoID: 101, Action: "issue.create", RequestID: core.Secret(), Data: json.RawMessage(`{"title":"Create once","body":"From Strata"}`)}
	first, e := s.action(context.Background(), admin, a)
	require(t, e)
	again, e := s.action(context.Background(), admin, a)
	require(t, e)
	if jsonText(first) != jsonText(again) || f.count("POST", "/repos/acme/platform/issues") != 1 {
		t.Fatal("duplicate mutation")
	}
	a.Data = json.RawMessage(`{"title":"Changed"}`)
	_, e = s.action(context.Background(), admin, a)
	denied(t, e, 400)
	events := command(t, s, admin, "github.activity", Args{RepoID: 101, Limit: 100}).([]Event)
	found := false
	for _, ev := range events {
		if ev.Action == "issue.create" {
			found = ev.Actor == admin.Name && strings.Contains(ev.Title, "succeeded")
		}
	}
	if !found {
		t.Fatal("missing attribution")
	}
}
func TestUncertainMutationNeverAutomaticallyRetried(t *testing.T) {
	s, f := setup(t)
	f.Override = func(r *http.Request, b []byte) (*http.Response, error, bool) {
		if r.Method == "POST" && r.URL.Path == "/repos/acme/platform/issues" {
			return nil, errors.New("connection closed after possible acceptance"), true
		}
		return nil, nil, false
	}
	a := Args{RepoID: 101, Action: "issue.create", RequestID: core.Secret(), Data: json.RawMessage(`{"title":"Ambiguous outcome"}`)}
	_, e := s.action(context.Background(), admin, a)
	denied(t, e, 409)
	_, e = s.action(context.Background(), admin, a)
	denied(t, e, 409)
	if f.count("POST", "/repos/acme/platform/issues") != 1 {
		t.Fatal("retried")
	}
}
func TestParallelMutationRequestIDsAreSingleExecution(t *testing.T) {
	s, f := setup(t)
	a := Args{RepoID: 101, Action: "issue.create", RequestID: core.Secret(), Data: json.RawMessage(`{"title":"Concurrent click"}`)}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = s.action(context.Background(), admin, a) }()
	}
	wg.Wait()
	if f.count("POST", "/repos/acme/platform/issues") != 1 {
		t.Fatal("duplicate execution")
	}
}
func TestMutationValidationProfilesAndExpectedHead(t *testing.T) {
	s, _ := setup(t)
	for _, tc := range []struct {
		name, action string
		number       int64
		id, body     string
	}{{"missing sha", "pull.merge", 11, "", `{"merge_method":"squash"}`}, {"unknown field", "issue.create", 0, "", `{"title":"X","admin":true}`}, {"arbitrary endpoint", "shell", 0, "", `{}`}, {"path traversal", "actions.dispatch", 0, "../1", `{"ref":"main"}`}, {"invalid input", "actions.dispatch", 0, "301", `{"ref":"main","inputs":{"bad":{"object":true}}}`}, {"bad state", "issue.update", 1, "", `{"state":"merged"}`}} {
		t.Run(tc.name, func(t *testing.T) {
			_, e := s.action(context.Background(), admin, Args{RepoID: 101, Action: tc.action, Number: tc.number, ID: tc.id, Data: json.RawMessage(tc.body), RequestID: core.Secret()})
			denied(t, e, 400)
		})
	}
	_, e := s.action(context.Background(), admin, Args{RepoID: 101, Action: "pull.merge", Number: 11, Data: json.RawMessage(`{"sha":"` + TestSHA + `","merge_method":"squash"}`), RequestID: core.Secret()})
	require(t, e)
	app, e := s.store.App()
	require(t, e)
	app.Mode = "observe"
	require(t, s.store.SaveApp(app))
	_, e = s.action(context.Background(), admin, Args{RepoID: 101, Action: "issue.create", Data: json.RawMessage(`{"title":"Forbidden"}`), RequestID: core.Secret()})
	denied(t, e, 403)
}
func TestOAuthPKCEStateSingleUseAndVerifiedRepositorySelection(t *testing.T) {
	s, f := setup(t)
	target, cookie, e := s.StartConnect(admin)
	require(t, e)
	u, e := url.Parse(target)
	require(t, e)
	q := u.Query()
	if q.Get("code_challenge_method") != "S256" || len(q.Get("code_challenge")) < 40 {
		t.Fatal("PKCE missing")
	}
	e = s.FinishConnect(context.Background(), "oauth-code", q.Get("state"), "wrong-cookie")
	denied(t, e, 403)
	require(t, s.FinishConnect(context.Background(), "oauth-code", q.Get("state"), cookie))
	e = s.FinishConnect(context.Background(), "oauth-code", q.Get("state"), cookie)
	denied(t, e, 403)
	for _, c := range f.Calls {
		if c.Path == "/login/oauth/access_token" && str(c.Body["code_verifier"]) == "" {
			t.Fatal("no verifier")
		}
	}
	candidates, e := s.candidates(context.Background(), admin, Args{ID: "77"})
	require(t, e)
	if candidates == nil {
		t.Fatal("no candidates")
	}
	_, e = s.connect(context.Background(), admin, Args{ID: "999", Data: json.RawMessage(`{"repoIds":[101]}`)})
	denied(t, e, 403)
	_, e = s.connect(context.Background(), admin, Args{ID: "77", Data: json.RawMessage(`{"repoIds":[101,202]}`)})
	require(t, e)
	f.Override = func(r *http.Request, b []byte) (*http.Response, error, bool) {
		if r.URL.Path == "/user/installations/77/repositories" {
			v := githubRepo(101)
			v["permissions"] = map[string]bool{"admin": false}
			return response(200, map[string]any{"repositories": []any{v}}), nil, true
		}
		return nil, nil, false
	}
	_, e = s.connect(context.Background(), admin, Args{ID: "77", Data: json.RawMessage(`{"repoIds":[101]}`)})
	denied(t, e, 403)
}
func TestManifestSetupHMACKeyExchangeAndSecretNonDisclosure(t *testing.T) {
	s, _ := setup(t)
	require(t, s.store.db.With(func(c *sqlite.Conn) error {
		return c.Exec(`DELETE FROM gh_documents WHERE tenant=? AND kind='secret'`, s.store.tenant)
	}))
	out, cookie, e := s.StartSetup(admin, "acme", "delivery", true)
	require(t, e)
	b := obj([]byte(jsonText(out)))
	manifest := m(b["manifest"])
	if str(m(manifest["default_permissions"])["administration"]) != "" {
		t.Fatal("unnecessary administration permission")
	}
	if strings.Contains(jsonText(out), "test-client-secret") {
		t.Fatal("secret leaked")
	}
	u, e := url.Parse(str(b["action"]))
	require(t, e)
	state := u.Query().Get("state")
	if state == "" {
		state = str(b["state"])
	}
	require(t, s.FinishSetup(context.Background(), "manifest-code", state, cookie))
	status := command(t, s, admin, "github.status", Args{})
	if strings.Contains(jsonText(status), "test-client-secret") || strings.Contains(jsonText(status), "PRIVATE KEY") {
		t.Fatal("secret leaked to client")
	}
}
func TestLinksRequireBothSourceVisibilityAndLocalRecord(t *testing.T) {
	s, _ := setup(t)
	b, e := s.core.CreateBase(admin, "project", "Delivery", "DEL", "")
	require(t, e)
	record, e := s.core.Execute(admin, "records.save", []byte(jsonText(core.Record{BaseID: b.ID, Title: "Release gate", Kind: "task", Status: "backlog", Priority: "normal"})))
	require(t, e)
	id := record.(*core.Record).ID
	a := Args{RepoID: 101, Kind: "issues", ID: "101001", RecordID: id}
	_, e = s.saveLink(editor, a, false)
	require(t, e)
	links, e := s.links(viewer, Args{RecordID: id})
	require(t, e)
	if len(links.([]map[string]any)) != 1 {
		t.Fatal("missing link")
	}
	_, e = s.saveLink(viewer, a, false)
	denied(t, e, 403)
	applyIAM(t, s, func(i *IAM) {
		i.Policies = []Policy{{ID: "no-issues", Effect: "deny", Actions: []string{"issues.read"}, UserID: viewer.ID}}
	})
	links, e = s.links(viewer, Args{RecordID: id})
	require(t, e)
	if len(links.([]map[string]any)) != 0 {
		t.Fatal("private source leaked through local work")
	}
	a.RecordID = "does-not-exist"
	_, e = s.saveLink(admin, a, false)
	denied(t, e, 404)
}

func TestDetailSectionPermissionsAndIssuePROverlap(t *testing.T) {
	s, f := setup(t)
	applyIAM(t, s, func(i *IAM) {
		i.Policies = []Policy{{ID: "data-boundary", Name: "deny code and checks", Effect: "deny", Actions: []string{"code.read", "actions.read", "deployments.read"}}}
	})
	for _, a := range []Args{{RepoID: 101, Kind: "pulls", Number: 11, Action: "files"}, {RepoID: 101, Kind: "pulls", Number: 11, Action: "commits"}, {RepoID: 101, Kind: "pulls", Number: 11, Action: "checks"}, {RepoID: 101, Kind: "runs", ID: "1001", Action: "pending-deployments"}} {
		_, e := s.detail(context.Background(), admin, a)
		denied(t, e, 403)
	}
	f.Override = func(r *http.Request, b []byte) (*http.Response, error, bool) {
		if r.Method == "GET" && r.URL.Path == "/repos/acme/platform/issues/11" {
			return response(200, map[string]any{"id": 101011, "number": 11, "title": "Private PR", "pull_request": map[string]string{"url": "private"}}), nil, true
		}
		return nil, nil, false
	}
	for _, section := range []string{"", "comments", "timeline"} {
		_, e := s.detail(context.Background(), admin, Args{RepoID: 101, Kind: "issues", Number: 11, Action: section})
		denied(t, e, 404)
	}
	for _, op := range []string{"issue.comment", "issue.update"} {
		_, e := s.action(context.Background(), admin, Args{RepoID: 101, Action: op, Number: 11, RequestID: core.ID(), Data: json.RawMessage(`{"body":"must not be written"}`)})
		denied(t, e, 404)
	}
	for _, c := range f.Calls {
		if c.Method != "GET" && strings.Contains(c.Path, "/issues/11") {
			t.Fatal("PR mutation escaped issue boundary")
		}
	}
}
func TestMutationReadPermissionRevocationAndMinimalReceipt(t *testing.T) {
	s, f := setup(t)
	args := Args{RepoID: 101, Action: "issue.create", RequestID: core.ID(), Data: json.RawMessage(`{"title":"Receipt test","body":"sensitive-body-must-not-persist"}`)}
	result, e := s.action(context.Background(), admin, args)
	require(t, e)
	if strings.Contains(jsonText(result), "sensitive-body") {
		t.Fatal("body in receipt")
	}
	applyIAM(t, s, func(i *IAM) {
		i.Policies = []Policy{{ID: "deny-read", Name: "No issues", Effect: "deny", Actions: []string{"issues.read"}}}
	})
	_, e = s.action(context.Background(), admin, args)
	denied(t, e, 403)
	applyIAM(t, s, func(i *IAM) { i.Policies = nil })
	f.Override = func(r *http.Request, b []byte) (*http.Response, error, bool) {
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/issues") {
			applyIAM(t, s, func(i *IAM) {
				i.Policies = []Policy{{ID: "deny-read", Name: "Revoked while awaiting write", Effect: "deny", Actions: []string{"issues.read"}}}
			})
			return response(201, map[string]any{"number": 42, "body": "not exposed"}), nil, true
		}
		return nil, nil, false
	}
	args.RequestID = core.ID()
	_, e = s.action(context.Background(), admin, args)
	denied(t, e, 409)
}
func TestImmutableStatusSnapshots(t *testing.T) {
	s, _ := setup(t)
	for _, kind := range []string{"statuses", "deployment-statuses"} {
		items := page(t, s, admin, kind, 101).Items
		if len(items) == 0 {
			t.Fatal("missing fixture")
		}
		v, e := s.detail(context.Background(), admin, Args{RepoID: 101, Kind: kind, ID: items[0].ID})
		require(t, e)
		if v.(map[string]any)["source"] != "indexed" {
			t.Fatal(v)
		}
	}
}
func TestCommentDeletionDoesNotDeleteIssueAndPushBackfillsBranch(t *testing.T) {
	s, _ := setup(t)
	before := page(t, s, admin, "issues", 101).Total
	deliver(t, s, "issue_comment", "deleted", map[string]any{"issue": map[string]any{"number": 1}})
	if page(t, s, admin, "issues", 101).Total != before {
		t.Fatal("deleting a comment removed its issue")
	}
	deliver(t, s, "push", "", map[string]any{"after": TestSHA, "ref": "refs/heads/feature/test"})
	found := false
	for _, q := range tasks(t, s) {
		if q.Kind == "commits" && strings.Contains(q.Path, "sha="+TestSHA) {
			found = true
		}
	}
	if !found {
		t.Fatal("feature branch head was not reconciled")
	}
}

func TestRepositoryMetadataEventsCannotGrantAccess(t *testing.T) {
	t.Run("stale public event cannot override private metadata and rename uses stable ID", func(t *testing.T) {
		s, f := setup(t)
		applyIAM(t, s, func(v *IAM) {
			v.Policies = append(v.Policies, Policy{ID: "private-deny", Name: "Restrict private repositories", Effect: "deny", RepoID: 101, UserID: viewer.ID, Actions: []string{"repository.read"}, Conditions: []Condition{{Left: "resource.private", Op: "eq", Value: "true"}}})
		})
		stale := githubRepo(101)
		stale["private"] = false
		deliver(t, s, "repository", "publicized", map[string]any{"repository": stale})
		r, e := s.authorize(admin, 101, "repository.read")
		denied(t, e, 404)
		require(t, s.store.db.With(func(c *sqlite.Conn) error {
			r, e := s.store.repo(c, 101)
			if e == nil && (!r.Private || r.CheckedAt != 0 || r.AccessVersion != 1) {
				t.Fatalf("untrusted metadata applied: %+v", r)
			}
			return e
		}))
		f.Override = func(r *http.Request, b []byte) (*http.Response, error, bool) {
			if r.URL.Path == "/installation/repositories" && strings.HasSuffix(r.Header.Get("Authorization"), "-101") {
				fresh := githubRepo(101)
				fresh["full_name"] = "acme/renamed-platform"
				fresh["html_url"] = "https://github.com/acme/renamed-platform"
				return response(200, map[string]any{"repositories": []any{fresh}}), nil, true
			}
			return nil, nil, false
		}
		require(t, s.VerifyAccess(context.Background()))
		r, e = s.authorize(admin, 101, "repository.read")
		require(t, e)
		if !r.Private || r.FullName != "acme/renamed-platform" || r.AccessVersion != 1 {
			t.Fatal("fresh metadata or invalidation generation lost", r)
		}
		_, e = s.authorize(viewer, 101, "repository.read")
		denied(t, e, 403)
		for _, task := range tasks(t, s) {
			if task.RepoID == 101 && !strings.HasPrefix(task.Path, "/repos/acme/renamed-platform/") {
				t.Fatal("reconciliation queued obsolete repository name", task)
			}
		}
	})
	t.Run("metadata invalidation wins against a response already in flight", func(t *testing.T) {
		s, f := setup(t)
		fired := false
		f.Override = func(r *http.Request, b []byte) (*http.Response, error, bool) {
			if !fired && r.URL.Path == "/installation/repositories" && strings.HasSuffix(r.Header.Get("Authorization"), "-101") {
				fired = true
				deliver(t, s, "repository", "privatized", nil)
				stale := githubRepo(101)
				stale["private"] = false
				return response(200, map[string]any{"repositories": []any{stale}}), nil, true
			}
			return nil, nil, false
		}
		require(t, s.VerifyAccess(context.Background()))
		_, e := s.authorize(admin, 101, "repository.read")
		denied(t, e, 404)
		require(t, s.VerifyAccess(context.Background()))
		r, e := s.authorize(admin, 101, "repository.read")
		require(t, e)
		if !r.Private {
			t.Fatal("stale response changed private metadata")
		}
	})
	t.Run("installation permission event also invalidates in-flight verification", func(t *testing.T) {
		s, f := setup(t)
		fired := false
		f.Override = func(r *http.Request, b []byte) (*http.Response, error, bool) {
			if !fired && r.URL.Path == "/app/installations/77" {
				fired = true
				deliver(t, s, "installation", "new_permissions_accepted", nil)
			}
			return nil, nil, false
		}
		require(t, s.VerifyAccess(context.Background()))
		repos, e := s.repos(admin)
		require(t, e)
		if len(repos) != 0 {
			t.Fatal("in-flight installation response extended invalidated lease")
		}
		require(t, s.VerifyAccess(context.Background()))
		repos, e = s.repos(admin)
		require(t, e)
		if len(repos) != 2 {
			t.Fatal("fresh installation verification did not restore access")
		}
	})
}
