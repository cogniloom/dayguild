package githubapp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const TestPassword = "Strata-test-only-password-2026!"
const TestSHA = "0123456789abcdef0123456789abcdef01234567"

var testKeyOnce sync.Once
var testPEM string
var admin = core.Principal{ID: "admin", Name: "Test administrator", Email: "admin@example.test", Role: "admin"}
var editor = core.Principal{ID: "editor", Name: "Engineer", Role: "editor"}
var viewer = core.Principal{ID: "reader", Name: "Reader", Role: "viewer"}

func testKey() string {
	testKeyOnce.Do(func() {
		k, e := rsa.GenerateKey(rand.Reader, 2048)
		if e != nil {
			panic(e)
		}
		testPEM = string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))
	})
	return testPEM
}
func testPermissions() map[string]string {
	return map[string]string{"metadata": "read", "contents": "write", "issues": "write", "pull_requests": "write", "actions": "write", "checks": "read", "statuses": "read", "deployments": "read", "security_events": "read", "vulnerability_alerts": "read"}
}

type captured struct {
	Method, Path, Auth string
	Body               map[string]any
}
type TestTransport struct {
	mu       sync.Mutex
	Calls    []captured
	Override func(*http.Request, []byte) (*http.Response, error, bool)
	Objects  map[int64]map[string][]map[string]any
}

func response(code int, v any, headers ...string) *http.Response {
	h := http.Header{"Content-Type": []string{"application/json"}}
	for i := 0; i+1 < len(headers); i += 2 {
		h.Set(headers[i], headers[i+1])
	}
	body := jsonText(v)
	if raw, ok := v.([]byte); ok {
		body = string(raw)
	}
	return &http.Response{StatusCode: code, Header: h, Body: io.NopCloser(strings.NewReader(body))}
}
func cloneMap(v map[string]any) map[string]any { return obj([]byte(jsonText(v))) }
func FixtureRepository(id int64) Repository {
	name := "platform"
	if id == 202 {
		name = "website"
	}
	return Repository{ID: id, InstallationID: 77, FullName: "acme/" + name, URL: "https://github.com/acme/" + name, Description: "Fixture repository for integration tests", DefaultBranch: "main", Private: id == 101, Active: true, CheckedAt: time.Now().Unix(), Topics: []string{"strata", "delivery"}, BaseIDs: []string{}, Attributes: map[string]string{"team": "platform", "environment": "production"}}
}
func githubRepo(id int64) map[string]any {
	r := FixtureRepository(id)
	return map[string]any{"id": r.ID, "full_name": r.FullName, "name": strings.Split(r.FullName, "/")[1], "description": r.Description, "html_url": r.URL, "default_branch": "main", "private": r.Private, "permissions": map[string]bool{"admin": true}, "topics": r.Topics}
}
func newTransport() *TestTransport {
	f := &TestTransport{Objects: map[int64]map[string][]map[string]any{}}
	at := "2026-09-05T10:00:00Z"
	for _, rid := range []int64{101, 202} {
		name := FixtureRepository(rid).FullName
		items := map[string][]map[string]any{}
		for _, kind := range []string{"issues", "pulls", "commits", "branches", "workflows", "runs", "releases", "deployments", "dependabot", "code-scanning", "jobs", "checks", "statuses", "deployment-statuses"} {
			items[kind] = []map[string]any{}
		}
		for n := 1; n <= 7; n++ {
			title := []string{"Resource allocation across programmes", "Preserve filters when switching views", "GitHub webhook retry dashboard", "Track delivery confidence per release", "Improve keyboard navigation", "Surface dependency conflicts", "API pagination contract"}[n-1]
			if rid == 202 {
				title = "Website · " + title
			}
			state := "open"
			if n == 6 {
				state = "closed"
			}
			items["issues"] = append(items["issues"], map[string]any{"id": rid*1000 + int64(n), "number": n, "title": title, "state": state, "body": "Acceptance criteria:\n- Changes persist across views\n- Permission checks apply on every request", "html_url": fmt.Sprintf("https://github.com/%s/issues/%d", name, n), "user": map[string]any{"login": "alex"}, "assignees": []map[string]string{{"login": "morgan"}}, "labels": []map[string]string{{"name": "enhancement"}}, "comments": 2, "updated_at": at})
		}
		for n := 11; n <= 13; n++ {
			state := "open"
			var merged any
			if n == 13 {
				state = "closed"
				merged = at
			}
			items["pulls"] = append(items["pulls"], map[string]any{"id": rid*1000 + int64(n), "number": n, "title": []string{"Add deterministic capacity scheduling", "Harden repository permission checks", "Reduce timeline render work"}[n-11], "state": state, "draft": n == 12, "merged_at": merged, "body": "Adds cross-project scheduling with explicit capacity limits.\n\nIncludes regression coverage and migration notes.", "html_url": fmt.Sprintf("https://github.com/%s/pull/%d", name, n), "user": map[string]string{"login": "morgan"}, "head": map[string]string{"sha": TestSHA, "ref": "feature/scheduling"}, "base": map[string]string{"ref": "main"}, "mergeable": true, "mergeable_state": "clean", "updated_at": at})
		}
		items["commits"] = []map[string]any{{"sha": TestSHA, "commit": map[string]any{"message": "feat: preserve planning context across projects", "committer": map[string]string{"date": at}}, "author": map[string]string{"login": "alex"}, "html_url": "https://github.com/" + name + "/commit/" + TestSHA, "files": []map[string]any{{"filename": "scheduler.go", "status": "modified", "additions": 18, "deletions": 4, "patch": "@@ -1 +1 @@\n-old schedule\n+resource-aware schedule"}}}}
		items["branches"] = []map[string]any{{"name": "main", "protected": true, "commit": map[string]string{"sha": TestSHA}}, {"name": "feature/scheduling", "protected": false, "commit": map[string]string{"sha": TestSHA}}}
		items["workflows"] = []map[string]any{{"id": 301, "name": "Build, test & security", "path": ".github/workflows/ci.yml", "state": "active", "html_url": "https://github.com/" + name + "/actions/workflows/ci.yml", "updated_at": at}}
		for n := 401; n <= 405; n++ {
			conclusion := "success"
			status := "completed"
			if n == 402 {
				conclusion = "failure"
			}
			if n == 405 {
				conclusion = ""
				status = "in_progress"
			}
			items["runs"] = append(items["runs"], map[string]any{"id": n, "name": "Build, test & security", "display_title": "Verify capacity scheduling", "status": status, "conclusion": conclusion, "run_number": n - 350, "run_attempt": 1, "head_sha": TestSHA, "head_branch": "feature/scheduling", "event": "pull_request", "actor": map[string]string{"login": "alex"}, "html_url": fmt.Sprintf("https://github.com/%s/actions/runs/%d", name, n), "updated_at": at, "run_started_at": at})
		}
		steps := []map[string]any{{"number": 1, "name": "Checkout source", "status": "completed", "conclusion": "success", "started_at": at, "completed_at": "2026-09-05T10:00:04Z"}, {"number": 2, "name": "Go race tests", "status": "completed", "conclusion": "success", "started_at": "2026-09-05T10:00:04Z", "completed_at": "2026-09-05T10:00:18Z"}, {"number": 3, "name": "Security scan", "status": "completed", "conclusion": "success", "started_at": "2026-09-05T10:00:18Z", "completed_at": "2026-09-05T10:00:22Z"}}
		items["jobs"] = []map[string]any{{"id": 501, "run_id": 401, "name": "linux / Go / Chromium", "status": "completed", "conclusion": "success", "runner_name": "strata-runner-01", "runner_group_name": "Trusted builds", "html_url": fmt.Sprintf("https://github.com/%s/actions/runs/401/job/501", name), "started_at": at, "completed_at": "2026-09-05T10:00:22Z", "steps": steps}}
		items["checks"] = []map[string]any{{"id": 601, "name": "Security / dependency audit", "status": "completed", "conclusion": "success", "head_sha": TestSHA, "html_url": "https://github.com/" + name + "/runs/601", "started_at": at, "completed_at": at}}
		items["statuses"] = []map[string]any{{"id": 701, "context": "preview/deployment", "description": "Preview deployed", "state": "success", "created_at": at, "target_url": "https://github.com/" + name + "/deployments"}}
		items["releases"] = []map[string]any{{"id": 801, "name": "September delivery", "tag_name": "v0.2.0", "body": "Capacity planning and repository visibility.", "target_commitish": "main", "draft": false, "prerelease": false, "html_url": "https://github.com/" + name + "/releases/tag/v0.2.0", "created_at": at, "published_at": at}}
		items["deployments"] = []map[string]any{{"id": 901, "environment": "staging", "ref": "main", "sha": TestSHA, "task": "deploy", "description": "Staging environment update", "created_at": at}}
		items["deployment-statuses"] = []map[string]any{{"id": 902, "state": "success", "description": "Deployment healthy", "created_at": at, "environment_url": "https://staging.example.test"}}
		items["dependabot"] = []map[string]any{{"number": 1, "state": "open", "security_advisory": map[string]string{"summary": "Test advisory: dependency update required", "severity": "moderate"}, "dependency": map[string]any{"package": map[string]string{"name": "fixture-package"}}, "html_url": "https://github.com/" + name + "/security/dependabot/1", "updated_at": at}}
		items["code-scanning"] = []map[string]any{{"number": 2, "state": "fixed", "rule": map[string]string{"id": "go/example-test", "description": "Test-only unsafe data handling fixture", "severity": "warning"}, "html_url": "https://github.com/" + name + "/security/code-scanning/2", "updated_at": at}}
		for kind, vs := range items {
			for i, v := range vs {
				items[kind][i] = cloneMap(v)
			}
		}
		f.Objects[rid] = items
	}
	return f
}
func (f *TestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var b []byte
	if req.Body != nil {
		b, _ = io.ReadAll(req.Body)
	}
	req.Body = io.NopCloser(bytes.NewReader(b))
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, captured{req.Method, req.URL.RequestURI(), req.Header.Get("Authorization"), obj(b)})
	if f.Override != nil {
		if r, e, ok := f.Override(req, b); ok {
			return r, e
		}
	}
	path := req.URL.Path
	if req.URL.Host == "fixture.blob.core.windows.net" {
		return response(200, []byte("PASS: Go race tests\nPASS: static analysis\nNo installation tokens in logs.\n")), nil
	}
	if path == "/login/oauth/access_token" {
		return response(200, map[string]any{"access_token": "test-user-access-token"}), nil
	}
	if path == "/user" {
		return response(200, map[string]any{"login": "fixture-owner", "id": 88}), nil
	}
	if path == "/user/installations" {
		return response(200, map[string]any{"installations": []map[string]any{{"id": 77, "app_id": 55, "account": map[string]string{"login": "acme"}, "permissions": testPermissions(), "suspended_at": nil}}}), nil
	}
	if path == "/user/installations/77/repositories" {
		return response(200, map[string]any{"repositories": []map[string]any{githubRepo(101), githubRepo(202)}}), nil
	}
	if path == "/app/installations/77" {
		return response(200, map[string]any{"id": 77, "app_id": 55, "account": map[string]string{"login": "acme"}, "permissions": testPermissions(), "suspended_at": nil}), nil
	}
	if path == "/app/installations/77/access_tokens" {
		return response(201, map[string]any{"token": fmt.Sprintf("test-installation-token-%d", num(arr(obj(b)["repository_ids"])[0])), "expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}), nil
	}
	if path == "/installation/repositories" {
		id, _ := strconv.ParseInt(strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer test-installation-token-"), 10, 64)
		return response(200, map[string]any{"repositories": []map[string]any{githubRepo(id)}}), nil
	}
	if strings.HasPrefix(path, "/app-manifests/") {
		return response(201, map[string]any{"id": 55, "slug": "strata-fixture", "client_id": "Iv1.fixture", "client_secret": "test-client-secret", "webhook_secret": "test-webhook-secret", "pem": testKey()}), nil
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 3 || parts[0] != "repos" || parts[1] != "acme" {
		return response(404, map[string]string{"message": "not found"}), nil
	}
	rid := int64(101)
	if parts[2] == "website" {
		rid = 202
	} else if parts[2] != "platform" {
		return response(404, map[string]string{}), nil
	}
	if len(parts) == 3 {
		return response(200, githubRepo(rid)), nil
	}
	tail := strings.Join(parts[3:], "/")
	kind := parts[3]
	id := ""
	section := ""
	wrapper := ""
	isList := len(parts) == 4
	switch kind {
	case "actions":
		if len(parts) < 5 {
			return response(404, map[string]string{}), nil
		}
		kind = parts[4]
		switch kind {
		case "runs":
			wrapper = "workflow_runs"
		case "workflows":
			wrapper = "workflows"
		case "jobs":
			wrapper = "jobs"
		}
		isList = len(parts) == 5
		if len(parts) > 5 {
			id = parts[5]
		}
		if len(parts) > 6 {
			section = strings.Join(parts[6:], "/")
		}
		if kind == "artifacts" {
			return response(302, nil, "Location", "https://fixture.blob.core.windows.net/artifact.zip?sig=test"), nil
		}
	case "dependabot", "code-scanning":
		isList = len(parts) == 5
		if len(parts) > 5 {
			id = parts[5]
		}
	case "check-runs":
		kind = "checks"
		if len(parts) > 4 {
			id = parts[4]
		}
		isList = false
	default:
		if len(parts) > 4 {
			id = strings.Join(parts[4:], "/")
		}
		if kind != "branches" && len(parts) > 5 {
			id = parts[4]
			section = strings.Join(parts[5:], "/")
		}
	}
	if kind == "commits" && (section == "check-runs" || section == "statuses") {
		k := "checks"
		wrap := "check_runs"
		if section == "statuses" {
			k = "statuses"
			wrap = ""
		}
		if wrap != "" {
			return response(200, map[string]any{wrap: f.Objects[rid][k]}), nil
		}
		return response(200, f.Objects[rid][k]), nil
	}
	if section == "logs" {
		return response(302, nil, "Location", "https://fixture.blob.core.windows.net/job.log?sig=test"), nil
	}
	if req.Method != "GET" {
		data := obj(b)
		if (kind == "issues" || kind == "pulls") && id == "" {
			n := 100 + len(f.Objects[rid][kind])
			v := cloneMap(data)
			v["id"] = json.Number(fmt.Sprint(rid*1000 + int64(n)))
			v["number"] = json.Number(fmt.Sprint(n))
			v["state"] = "open"
			v["updated_at"] = time.Now().UTC().Format(time.RFC3339)
			v["user"] = map[string]any{"login": "strata[bot]"}
			v["html_url"] = fmt.Sprintf("https://github.com/%s/%s/%d", FixtureRepository(rid).FullName, kind, n)
			f.Objects[rid][kind] = append(f.Objects[rid][kind], v)
			return response(201, v), nil
		}
		if section == "merge" {
			return response(200, map[string]any{"merged": true, "sha": TestSHA, "message": "Merged"}), nil
		}
		if section == "comments" || section == "reviews" {
			v := cloneMap(data)
			v["id"] = json.Number("999")
			v["user"] = map[string]any{"login": "strata[bot]"}
			v["created_at"] = time.Now().UTC().Format(time.RFC3339)
			return response(201, v), nil
		}
		if section == "requested_reviewers" {
			return response(201, map[string]any{"requested_reviewers": arr(data["reviewers"])}), nil
		}
		if kind == "runs" && (section == "cancel" || section == "rerun" || section == "rerun-failed-jobs") {
			return response(202, map[string]any{}), nil
		}
		if section == "dispatches" {
			return response(204, []byte{}), nil
		}
		for _, v := range f.Objects[rid][kind] {
			key := externalID(v)
			if kind == "issues" || kind == "pulls" {
				key = fmt.Sprint(num(v["number"]))
			}
			if key == id {
				for k, x := range data {
					v[k] = x
				}
				v["updated_at"] = time.Now().UTC().Format(time.RFC3339)
				return response(200, v), nil
			}
		}
	}
	switch section {
	case "jobs":
		return response(200, map[string]any{"jobs": f.Objects[rid]["jobs"]}), nil
	case "artifacts":
		return response(200, map[string]any{"artifacts": []map[string]any{{"id": 1001, "name": "linux-amd64 + test report", "size_in_bytes": 1820000, "expired": false, "expires_at": "2026-12-01T00:00:00Z"}}}), nil
	case "pending_deployments":
		return response(200, []map[string]any{{"environment": map[string]any{"id": 1, "name": "production", "html_url": "https://github.com/acme/platform/deployments"}, "wait_timer": 0, "current_user_can_approve": false, "reviewers": []map[string]any{{"type": "User", "reviewer": map[string]string{"login": "release-owner"}}}}}), nil
	case "files":
		return response(200, []map[string]any{{"filename": "internal/planning/schedule.go", "status": "modified", "additions": 42, "deletions": 8, "patch": "@@ -12,2 +12,3 @@\n-allocate(task)\n+checkPermissions(actor, task)\n+allocateAcrossProjects(task)"}}), nil
	case "reviews":
		return response(200, []map[string]any{{"id": 1, "state": "APPROVED", "body": "Capacity conflict handling is covered.", "user": map[string]string{"login": "morgan"}, "submitted_at": "2026-09-05T11:00:00Z"}}), nil
	case "comments", "timeline":
		return response(200, []map[string]any{{"id": 1, "body": "Regression tests now cover both project scopes.", "user": map[string]string{"login": "alex"}, "created_at": "2026-09-05T11:00:00Z", "event": "commented"}}), nil
	case "commits":
		return response(200, f.Objects[rid]["commits"]), nil
	case "statuses":
		return response(200, f.Objects[rid]["deployment-statuses"]), nil
	}
	if isList {
		vs := f.Objects[rid][kind]
		page, _ := strconv.Atoi(req.URL.Query().Get("page"))
		if page <= 0 {
			page = 1
		}
		start := (page - 1) * 100
		if start > len(vs) {
			start = len(vs)
		}
		end := min(start+100, len(vs))
		h := []string{}
		if end < len(vs) {
			q := req.URL.Query()
			q.Set("page", fmt.Sprint(page+1))
			h = []string{"Link", "<https://api.github.com" + path + "?" + q.Encode() + ">; rel=\"next\""}
		}
		if wrapper != "" {
			return response(200, map[string]any{wrapper: vs[start:end]}, h...), nil
		}
		return response(200, vs[start:end], h...), nil
	}
	for _, v := range f.Objects[rid][kind] {
		key := externalID(v)
		if contains([]string{"issues", "pulls", "dependabot", "code-scanning"}, kind) {
			key = fmt.Sprint(num(v["number"]))
		}
		if key == id {
			return response(200, v), nil
		}
	}
	return response(404, map[string]string{"message": "fixture missing " + tail}), nil
}
func (f *TestTransport) count(method, path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.Calls {
		if c.Method == method && strings.HasPrefix(c.Path, path) {
			n++
		}
	}
	return n
}

// NewTestService exists only in Go's test package build. There is no production
// switch to load fixture data or redirect GitHub API credentials to another host.
func NewTestService(t testing.TB, base *core.Service, dir string) (*Service, *TestTransport) {
	t.Helper()
	if base == nil {
		st, e := core.NewStore(filepath.Join(dir, "core.db"))
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { st.Close() })
		base = &core.Service{Store: st}
		if e = base.EnsureAdmin("admin@example.test", "Test administrator", TestPassword); e != nil {
			t.Fatal(e)
		}
	}
	f := newTransport()
	s, e := New(filepath.Join(dir, "github.db"), base, Config{TenantID: "tenant-one", PublicURL: "https://strata.example.test", EncryptionKey: bytes.Repeat([]byte{23}, 32), Transport: f})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	if e = s.store.SaveApp(App{ID: 55, Slug: "strata-fixture", ClientID: "Iv1.fixture", PrivateKey: testKey(), ClientSecret: "test-client-secret", WebhookSecret: "test-webhook-secret", Mode: "delivery", Security: true}); e != nil {
		t.Fatal(e)
	}
	e = s.store.db.Transaction(func(c *sqlite.Conn) error {
		inst := Installation{ID: 77, Account: "acme", Active: true, CheckedAt: time.Now().Unix(), Permissions: testPermissions()}
		if e := s.store.put(c, "installation", "77", inst); e != nil {
			return e
		}
		iam := defaultIAM()
		iam.Grants = []Grant{{UserID: "editor", RepoID: 101, Role: "developer"}, {UserID: "reader", RepoID: 101, Role: "viewer"}}
		if e := s.store.put(c, "iam", "current", iam); e != nil {
			return e
		}
		for _, rid := range []int64{101, 202} {
			r := FixtureRepository(rid)
			if e := s.store.put(c, "repo", fmt.Sprint(rid), r); e != nil {
				return e
			}
			for kind, values := range f.Objects[rid] {
				for _, v := range values {
					if e := s.store.putObject(c, s.normalize(rid, kind, v)); e != nil {
						return e
					}
				}
			}
			for i, kind := range []string{"push", "pull_request", "workflow_run", "issues", "deployment_status"} {
				if e := s.store.event(c, Event{ID: fmt.Sprintf("event-%d-%d", rid, i), RepoID: rid, Type: kind, Action: "updated", Actor: "alex", Title: []string{"Pushed scheduling changes to feature/scheduling", "Opened pull request #11", "Build, test & security completed", "Updated resource allocation issue #1", "Staging deployment is healthy"}[i], At: s.timestamp()}); e != nil {
					return e
				}
			}
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	return s, f
}
func setup(t testing.TB) (*Service, *TestTransport) { return NewTestService(t, nil, t.TempDir()) }
func command(t testing.TB, s *Service, p core.Principal, op string, a any) any {
	t.Helper()
	v, e := s.Execute(context.Background(), p, op, []byte(jsonText(a)))
	if e != nil {
		t.Fatalf("%s: %v", op, e)
	}
	return v
}
