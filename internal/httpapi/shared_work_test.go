package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/integrations"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSharedCommandSchemas(t *testing.T) {
	names := map[string]bool{}
	for _, tool := range Tools(core.Principal{Role: "admin"}) {
		names[tool["name"].(string)] = true
	}
	for _, name := range []string{"brands_list", "assets_get", "agentRuns_get", "inbox_list", "inbox_convert", "inbox_resolve", "agentRuns_reconcile", "agentRuns_attempts", "planning_list", "planning_get"} {
		if !names[name] {
			t.Errorf("missing tool %s", name)
		}
	}
}

func TestSharedReadDiscoveryOmitsMutations(t *testing.T) {
	for _, tool := range Tools(core.Principal{Role: "reader", TokenScope: "read"}) {
		name := tool["name"].(string)
		if name == "inbox_resolve" || name == "agentRuns_reconcile" {
			t.Fatal("read principal discovered mutation", name)
		}
	}
}

func TestSharedIntakeRejectsUnsigned(t *testing.T) {
	s := &Server{sharedConfig: &SharedIntegrationConfig{Intake: map[string]SharedIntakeConfig{"c": {Keys: []string{strings.Repeat("k", 32)}}}}}
	r := httptest.NewRequest("POST", "/api/v1/intake/c", strings.NewReader(`{"kind":"webhook","external_id":"one"}`))
	w := httptest.NewRecorder()
	if !s.sharedIntake(w, r) || w.Code != 401 {
		t.Fatalf("unsigned intake status %d", w.Code)
	}
}

func TestSharedIntakeReplayAndCurrentIdentity(t *testing.T) {
	s, token := fixture(t)
	s.Service.SecurityKey = make([]byte, 32)
	auth := map[string]string{"Authorization": "Bearer " + token}
	w := request(s, "POST", "/api/v1/commands/bases.create", map[string]string{"name": "Intake", "kind": "project", "prefix": "IN"}, auth)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	baseID := object(t, w)["id"].(string)
	key := strings.Repeat("k", 32)
	s.sharedConfig = &SharedIntegrationConfig{Intake: map[string]SharedIntakeConfig{"c": {BaseID: baseID, UserID: "admin", Keys: []string{key}}}}
	send := func(external, nonce string) *httptest.ResponseRecorder {
		raw := []byte(`{"kind":"webhook","external_id":"` + external + `","title":"Incoming","body":"source"}`)
		ts := strconv.FormatInt(time.Now().Unix(), 10)
		r := httptest.NewRequest("POST", "/api/v1/intake/c", bytes.NewReader(raw))
		r.Header.Set("X-Strata-Timestamp", ts)
		r.Header.Set("X-Strata-Nonce", nonce)
		r.Header.Set("X-Strata-Signature", integrations.IntakeSignature(raw, ts, nonce, []byte(key)))
		out := httptest.NewRecorder()
		s.Handler().ServeHTTP(out, r)
		return out
	}
	first := send("one", "n1")
	if first.Code != 200 {
		t.Fatal(first.Code, first.Body.String())
	}
	if replay := send("one", "n1"); replay.Code == 200 {
		t.Fatal("accepted replay")
	}
	duplicate := send("one", "n2")
	if duplicate.Code != 200 || object(t, duplicate)["id"] != object(t, first)["id"] {
		t.Fatal("dedupe", duplicate.Code, duplicate.Body.String())
	}
	if reused := send("two", "n2"); reused.Code == 200 {
		t.Fatal("accepted duplicate-event nonce for another event")
	}
	intake := object(t, first)
	converted := request(s, "POST", "/api/v1/commands/inbox.convert", map[string]any{"id": intake["id"], "version": intake["version"], "payload": map[string]any{"title": "Investigate intake"}}, auth)
	if converted.Code != 200 {
		t.Fatal(converted.Code, converted.Body.String())
	}
	linked := object(t, converted)
	resolve := map[string]any{"id": linked["id"], "version": linked["version"], "recordId": linked["recordId"], "payload": map[string]string{"evidence": "Fix verified", "recoveryCheck": "Service healthy"}}
	result := sharedMCP(t, s, token, "inbox.resolve", resolve)
	if result["isError"] == true {
		t.Fatal(result)
	}
	if stale := request(s, "POST", "/api/v1/commands/inbox.resolve", resolve, auth); stale.Code != 409 {
		t.Fatal("stale resolve", stale.Code, stale.Body.String())
	}
	s.sharedConfig.Intake["c"] = SharedIntakeConfig{BaseID: baseID, UserID: "missing-user", Keys: []string{key}}
	if denied := send("three", "n3"); denied.Code != 403 {
		t.Fatal("inactive identity", denied.Code, denied.Body.String())
	}
}

type sharedRoundTripper func(*http.Request) (*http.Response, error)

func (f sharedRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestSharedTodoistUncertainReconcile(t *testing.T) {
	s, token := fixture(t)
	auth := map[string]string{"Authorization": "Bearer " + token}
	api := func(op string, input any) *httptest.ResponseRecorder {
		return request(s, "POST", "/api/v1/commands/"+op, input, auth)
	}
	b := api("bases.create", map[string]string{"name": "Actions", "kind": "project", "prefix": "ACT"})
	if b.Code != 200 {
		t.Fatal(b.Code, b.Body.String())
	}
	base := object(t, b)["id"].(string)
	r := api("records.save", map[string]string{"baseId": base, "title": "Chosen action", "kind": "task", "status": "backlog", "priority": "normal"})
	if r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	record := object(t, r)["id"].(string)
	s.sharedConfig = &SharedIntegrationConfig{Todoist: map[string]SharedTodoistConfig{"c": {UserID: "admin", Token: "test-secret"}}}
	calls := 0
	s.todoistHTTPClient = &http.Client{Transport: sharedRoundTripper(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != "https://api.todoist.com/api/v1/tasks" {
			t.Error(r.URL)
		}
		return nil, fmt.Errorf("timeout")
	})}
	input := map[string]string{"baseId": base, "recordId": record, "connectionId": "c"}
	s.sharedConfig.Todoist["c"] = SharedTodoistConfig{UserID: "another-user", Token: "test-secret"}
	if denied := api("todoist.export", input); denied.Code != 403 || calls != 0 {
		t.Fatal("credential owner isolation", denied.Code, calls)
	}
	s.sharedConfig.Todoist["c"] = SharedTodoistConfig{UserID: "admin", Token: "test-secret"}

	w := api("todoist.export", input)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	result := object(t, w)
	if result["state"] != "uncertain" {
		t.Fatal(result)
	}
	mapping := result["mapping"].(map[string]any)
	if retry := api("todoist.export", input); retry.Code != 409 || calls != 1 {
		t.Fatal("repeated uncertain export", retry.Code, calls)
	}
	reconcile := map[string]any{"id": mapping["id"], "version": mapping["version"], "remoteTaskId": "remote-1", "outcome": "confirmed"}
	if w = api("todoist.reconcile", reconcile); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = api("todoist.reconcile", reconcile); w.Code != 409 {
		t.Fatal("stale reconciliation", w.Code, w.Body.String())
	}
	r = api("records.save", map[string]string{"baseId": base, "title": "Export this title", "kind": "task", "status": "backlog", "priority": "normal"})
	if r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	record = object(t, r)["id"].(string)
	s.todoistHTTPClient = &http.Client{Transport: sharedRoundTripper(func(r *http.Request) (*http.Response, error) {
		var body struct {
			Content string `json:"content"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Content != "Export this title" {
			t.Error("export title", body.Content)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":"remote-success"}`)), Header: make(http.Header)}, nil
	})}
	input["recordId"] = record
	if w = api("todoist.export", input); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	result = object(t, w)
	if result["payload"].(map[string]any)["remoteTaskId"] != "remote-success" {
		t.Fatal(result)
	}

}

func TestSharedConfigTenantAndPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared.json")
	if err := os.WriteFile(path, []byte(`{"tenantId":"tenant-a","intake":{},"todoist":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSharedConfig(path, "tenant-b"); err == nil {
		t.Fatal("accepted another tenant config")
	}
	if _, err := loadSharedConfig(path, "tenant-a"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSharedConfig(path, "tenant-a"); err == nil {
		t.Fatal("accepted world-readable credentials")
	}
}

func sharedMCP(t *testing.T, s *Server, token, op string, input any) map[string]any {
	t.Helper()
	w := request(s, "POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": strings.ReplaceAll(op, ".", "_"), "arguments": input}}, map[string]string{"Authorization": "Bearer " + token, "MCP-Protocol-Version": "2025-11-25", "Accept": "application/json, text/event-stream"})
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	envelope := object(t, w)
	if envelope["error"] != nil {
		t.Fatal(envelope)
	}
	return envelope["result"].(map[string]any)
}
func TestSharedPlanningHTTPAndMCP(t *testing.T) {
	s, token := fixture(t)
	s.Service.SecurityKey = make([]byte, 32)
	auth := map[string]string{"Authorization": "Bearer " + token}
	b := request(s, "POST", "/api/v1/commands/bases.create", map[string]string{"name": "Plan", "kind": "project", "prefix": "PLN"}, auth)
	if b.Code != 200 {
		t.Fatal(b.Code, b.Body.String())
	}
	base := object(t, b)["id"].(string)
	preview := request(s, "POST", "/api/v1/commands/planning.preview", map[string]any{"baseId": base, "revision": s.Service.Store.Revision(), "operations": []any{}}, auth)
	if preview.Code != 200 {
		t.Fatal(preview.Code, preview.Body.String())
	}
	proposal := object(t, preview)
	list := request(s, "POST", "/api/v1/commands/planning.list", map[string]string{"baseId": base}, auth)
	if list.Code != 200 {
		t.Fatal(list.Code, list.Body.String())
	}
	listed := object(t, list)["items"].([]any)
	if len(listed) != 1 || listed[0].(map[string]any)["id"] != proposal["id"] {
		t.Fatal(list.Body.String())
	}
	for _, op := range []string{"planning.list", "planning.get"} {
		input := map[string]string{"baseId": base}
		if op == "planning.get" {
			input = map[string]string{"id": proposal["id"].(string)}
		}
		result := sharedMCP(t, s, token, op, input)
		if result["isError"] == true {
			t.Fatal(op, result)
		}
	}
	reconcile := map[string]any{"id": "missing", "version": 1, "attemptId": "attempt", "outcome": "confirmed_failure", "evidence": "Provider verified failure"}
	denied := request(s, "POST", "/api/v1/commands/agentRuns.reconcile", reconcile, auth)
	if denied.Code != 403 {
		t.Fatal("human reconciliation token boundary", denied.Code, denied.Body.String())
	}
	result := sharedMCP(t, s, token, "agentRuns.reconcile", reconcile)
	if result["isError"] != true || result["structuredContent"].(map[string]any)["status"] != float64(403) {
		t.Fatal(result)
	}
}
