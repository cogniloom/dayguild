package guild

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
	"github.com/cogniloom/dayguild/internal/core"
)

func resultBody(value any) string { b, _ := json.Marshal(value); return string(b) }

// Exercise the actual hosted lease and gateway. The test substitutes only
// the local agent's output and the storage Worker's signed receipts.
func seedReviewResults(t *testing.T, s *Server, owner *testMember, projectID, recordID string) string {
	t.Helper()
	token := owner.link()
	owner.call("/guild/config", `{"background":true,"model":"test-model","effort":"high","autoClose":false}`, "", 200)
	secret := core.Secret()
	const endpoint = "https://project.fixture.workers.dev"
	configure := resultBody(map[string]any{"projectId": projectID, "version": 0, "endpoint": endpoint, "secret": secret})
	owner.call("/guild/results/configure", configure, "", 200)
	owner.call("/guild/results/configure", configure, "", 409)
	i, release, e := s.acquire(owner.p.TenantID)
	if e != nil {
		t.Fatal(e)
	}
	defer release()
	svc := i.svc
	installation := strings.Repeat("a", 32)
	source := strings.Repeat("b", 64)
	opts := core.GuildClaimOptions{Installation: core.GuildInstallation{ID: installation, Platform: "linux-amd64"}, Workspaces: true, Parallelism: 2}
	report := core.WorkspaceReport{InstallationID: installation, Sources: []core.WorkspaceSource{{ID: source, Label: "fixture"}}}
	if _, e = svc.ReportWorkspaces(owner.p.ID, token, opts, report); e != nil {
		t.Fatal(e)
	}
	if e = svc.LinkWorkspace(owner.p, installation, core.WorkspaceLink{ProjectID: projectID, SourceID: source}, ""); e != nil {
		t.Fatal(e)
	}
	report.Bound = []core.WorkspaceBinding{{ProjectID: projectID, Kind: "managed", SourceID: source}}
	if _, e = svc.ReportWorkspaces(owner.p.ID, token, opts, report); e != nil {
		t.Fatal(e)
	}
	r := reviewerCmd(t, svc, owner, "records.get", map[string]string{"id": recordID}).(map[string]any)["record"].(*core.Computed).Record
	r.Assignees = []string{"dawn"}
	reviewerCmd(t, svc, owner, "records.save", r)
	job, e := svc.GuildClaimWithOptions(owner.p.ID, token, "byos", opts)
	if e != nil || job["publishResults"] != true || job["recordId"] != recordID {
		t.Fatalf("missing project grant: %v", e)
	}
	call := func(body any, want int) map[string]any {
		t.Helper()
		req := httptest.NewRequest("POST", s.c.Origin+"/guild/worker/results", strings.NewReader(resultBody(body)))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Dayguild-Installation", installation)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("publish step expected %d got %d: %.90s", want, w.Code, w.Body.String())
		}
		var v map[string]any
		if e := json.Unmarshal(w.Body.Bytes(), &v); e != nil {
			t.Fatal(e)
		}
		return v
	}
	reserve := map[string]any{"op": "reserve", "id": job["id"], "lease": job["lease"]}
	call(map[string]any{"op": "reserve", "id": job["id"], "lease": "other"}, 403)
	ticket := call(reserve, 200)["ticket"]
	if call(reserve, 200)["ticket"] != ticket {
		t.Fatal("reservation was not stable")
	}
	owner.event(job, token, `"type":"result","outcome":"complete","text":"Local checks completed."`, 200)
	call(reserve, 403)
	call(map[string]any{"op": "check", "ticket": ticket}, 200)
	manifest := codex.ResultManifest{Title: "Review lighting and sound", Summary: "Compare the corridor before and after the lighting change.", Snapshot: strings.Repeat("e", 40), Engine: "Unreal 5.9", Platform: "Linux", Tests: "Launch passed", Changes: []codex.ResultChange{{Path: "Content/Station.umap", Status: "modified"}}}
	for _, f := range []struct{ name, kind string }{{"before.png", "image"}, {"after.png", "image"}, {"walk.mp4", "video"}, {"door.wav", "audio"}, {"private-source.zip", "source"}, {"build.zip", "build"}} {
		manifest.Files = append(manifest.Files, codex.ResultFile{Name: f.name, Kind: f.kind, SHA256: core.HashToken(f.name), Size: 21, Verified: f.kind == "build"})
	}
	start := map[string]any{"op": "start", "ticket": ticket, "manifest": manifest}
	urls := call(start, 200)["urls"].([]any)
	if len(urls) != len(manifest.Files) {
		t.Fatal("upload URL count")
	}
	manifest.Title = "A changed manifest"
	call(map[string]any{"op": "start", "ticket": ticket, "manifest": manifest}, 409)
	list := resultBody(map[string]any{"projectId": projectID, "recordId": recordID})
	if len(owner.call("/guild/results/list", list, "", 200)["results"].([]any)) != 0 {
		t.Fatal("partial result visible")
	}
	sign := func(input string) string {
		b, _ := hex.DecodeString(secret)
		h := hmac.New(sha256.New, b)
		h.Write([]byte(input))
		return hex.EncodeToString(h.Sum(nil))
	}
	var receipts []string
	for _, str := range urls {
		u, err := url.Parse(str.(string))
		if err != nil || u.Scheme+"://"+u.Host != endpoint || u.Path != "/v1/file" {
			t.Fatal("wrong upload origin")
		}
		payload, mac, _ := strings.Cut(u.Query().Get("t"), ".")
		if sign("link\n"+payload) != mac {
			t.Fatal("invalid upload signature")
		}
		raw, _ := base64.RawURLEncoding.DecodeString(payload)
		var grant struct {
			Mode, Key, SHA256 string
			Size              int64
		}
		if json.Unmarshal(raw, &grant) != nil || grant.Mode != "write" || !strings.Contains(grant.Key, "/"+projectID+"/") {
			t.Fatal("invalid upload scope")
		}
		receipts = append(receipts, "version1."+sign(fmt.Sprintf("receipt\n%s\n%d\n%s\nversion1", grant.Key, grant.Size, grant.SHA256)))
	}
	finish := map[string]any{"op": "finish", "ticket": ticket, "receipts": receipts}
	receipts[0], receipts[1] = receipts[1], receipts[0]
	call(finish, 400)
	receipts[0], receipts[1] = receipts[1], receipts[0]
	call(finish, 200)
	call(finish, 200)
	out := owner.call("/guild/results/list", list, "", 200)
	if strings.Contains(resultBody(out), secret) || len(out["results"].([]any)) != 1 {
		t.Fatal("bad owner projection")
	}
	return out["results"].([]any)[0].(map[string]any)["id"].(string)
}

func TestGatewayPublishedResults(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	a := memberFixture(t, s, "a", "")
	svc, b := reviewerBase(t, s, a, "", "TEST")
	issue := reviewerCmd(t, svc, a, "records.save", core.Record{BaseID: b.ID, Kind: "task", Priority: "normal", Title: "Check sound", Status: "backlog"}).(*core.Record)
	id := seedReviewResults(t, s, a, b.ID, issue.ID)
	invite := func(name string, source bool) *testMember {
		a.call("/guild/invite", fmt.Sprintf(`{"email":"%s@example.test","projectId":%q,"sourceAccess":%t}`, name, b.ID, source), "", 200)
		invites := s.c.Mail.(*messageSink).invites
		return memberFixture(t, s, name, invites[len(invites)-1])
	}
	g, dev := invite("g", false), invite("d", true)
	list := func(m *testMember) map[string]any {
		data := m.call("/guild/results/list", resultBody(map[string]string{"projectId": b.ID}), "", 200)
		return data["results"].([]any)[0].(map[string]any)
	}
	row := list(g)
	if len(row["files"].([]any)) != 5 || row["canReview"] != true || strings.Contains(resultBody(row), "private-source") {
		t.Fatal("invalid access")
	}
	source := list(dev)["files"].([]any)[4].(map[string]any)["id"]
	open := func(m *testMember, file any, want int) string {
		data := m.call("/guild/results/open", resultBody(map[string]any{"id": id, "fileId": file}), "", want)
		if want != 200 {
			return ""
		}
		u, e := url.Parse(data["url"].(string))
		if e != nil {
			t.Fatal(e)
		}
		return resultBody(map[string]string{"guildId": a.p.TenantID, "token": u.Query().Get("t")})
	}
	open(g, source, 404)
	src := open(dev, source, 200)
	verify := func(proof string, want int) {
		t.Helper()
		w := a.req("/guild/results/verify", proof, "", false)
		if w.Code != want {
			t.Fatalf("verification: %d", w.Code)
		}
	}
	verify(src, 204)
	media := row["files"].([]any)[2].(map[string]any)["id"]
	link := open(g, media, 200)
	verify(link, 204)
	b.Paused = true
	b = reviewerCmd(t, svc, a, "bases.save", b).(*core.Base)
	verify(link, 403)
	open(g, media, 404)
	b.Paused = false
	reviewerCmd(t, svc, a, "bases.save", b)
	verify(link, 204)
	a.call("/guild/results/accept", resultBody(map[string]any{"id": id, "version": row["version"]}), "", 409)
	feedback := resultBody(map[string]any{"id": id, "version": row["version"], "decision": "changes_requested", "body": "Increase volume", "fileId": media, "seconds": 12.5})
	g.call("/guild/results/review", feedback, "", 200)
	g.call("/guild/results/review", feedback, "", 409)
	if r := list(dev); r["state"] != "changes_requested" || strings.Contains(resultBody(r), g.p.Name) {
		t.Fatal("feedback leaked identity")
	}
	dev.call("/guild/results/review", resultBody(map[string]any{"id": id, "version": list(dev)["version"], "decision": "approve"}), "", 200)
	accept := resultBody(map[string]any{"id": id, "version": list(a)["version"]})
	g.call("/guild/results/accept", accept, "", 403)
	a.call("/guild/results/accept", accept, "", 200)
	if current := list(g); current["state"] != "accepted" || current["acceptedAt"] == "" {
		t.Fatal("not promoted")
	}
	a.call("/guild/remove", resultBody(map[string]string{"id": g.p.ID}), "", 200)
	verify(link, 403)
	verify(src, 204)
	a.call("/guild/results/revoke", resultBody(map[string]any{"id": id, "version": list(a)["version"]}), "", 200)
	verify(src, 403)
	open(dev, source, 404)
}
