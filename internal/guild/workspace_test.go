package guild

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGatewayWorkspaceCatalog(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	a := memberFixture(t, s, "a", "")
	b := memberFixture(t, s, "b", "")
	token := a.link()
	i, release, e := s.acquire(a.p.TenantID)
	if e != nil {
		t.Fatal(e)
	}
	project, e := i.svc.CreateBase(a.p, "project", "Example", "EXP", "")
	release()
	if e != nil {
		t.Fatal(e)
	}
	installation, source := strings.Repeat("a", 32), strings.Repeat("b", 64)
	report := func(parallelism string, want int) string {
		t.Helper()
		body := fmt.Sprintf(`{"installationId":%q,"sources":[{"id":%q,"label":"private/checkout"}],"bound":[]}`, installation, source)
		r := httptest.NewRequest("POST", s.c.Origin+"/guild/worker/workspaces", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Dayguild-Installation", installation)
		r.Header.Set("X-Dayguild-Platform", "linux-amd64")
		r.Header.Set("X-Dayguild-Workspaces", "1")
		r.Header.Set("X-Dayguild-Parallelism", parallelism)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	report("", 403)
	if !strings.Contains(report("1", 200), `"links":[]`) {
		t.Fatal("missing empty list")
	}
	for _, path := range []string{"/guild/hosts", "/guild/me"} {
		if strings.Contains(a.req(path, "", "", false).Body.String(), "private/checkout") {
			t.Fatal("leaked catalog", path)
		}
	}
	if !strings.Contains(a.req("/guild/workspaces", "", "", false).Body.String(), "private/checkout") {
		t.Fatal("no catalog")
	}
	if strings.Contains(b.req("/guild/workspaces", "", "", false).Body.String(), "private/checkout") {
		t.Fatal("foreign catalog")
	}
	change := fmt.Sprintf(`{"installationId":%q,"projectId":%q,"sourceId":%q}`, installation, project.ID, source)
	old := a.csrf
	a.csrf = "invalid"
	a.call("/guild/workspaces", change, "", 403)
	a.csrf = old
	b.call("/guild/workspaces", change, "", 403)
	a.call("/guild/workspaces", change, "", 200)
	if !strings.Contains(report("1", 200), project.ID) {
		t.Fatal("missing link")
	}
	unlink := fmt.Sprintf(`{"installationId":%q,"projectId":%q,"sourceId":"","expectedSourceId":"invalid"}`, installation, project.ID)
	a.call("/guild/workspaces", unlink, "", 409)
	a.call("/guild/workspaces", strings.Replace(unlink, "invalid", source, 1), "", 200)
	if strings.Contains(report("1", 200), project.ID) {
		t.Fatal("link survived unlink")
	}
}
