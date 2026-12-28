package guild

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/core"
)

const workerMCPPath = "/guild/worker/mcp"

func TestGatewayAgentCatalog(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	a := memberFixture(t, s, "a", "")
	worker := a.link()
	i, release, err := s.acquire(a.p.TenantID)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	base, err := i.svc.CreateBase(a.p, "project", "Visible project", "VIS", "")
	if err != nil {
		t.Fatal(err)
	}
	save := func(op string, value any) any {
		t.Helper()
		raw, e := json.Marshal(value)
		if e != nil {
			t.Fatal(e)
		}
		out, e := i.svc.Execute(a.p, op, raw)
		if e != nil {
			t.Fatal(e)
		}
		return out
	}
	record := save("records.save", core.Record{BaseID: base.ID, Title: "Visible record", Description: "Recheck field access", Kind: "task", Status: "active", Priority: "normal"}).(*core.Record)
	save("documents.save", core.Document{BaseID: base.ID, Title: "Progress report", Body: strings.Repeat("ü", 10000)})
	a.call("/guild/chat", `{"text":"Read the report"}`, "", 200)
	r := httptest.NewRequest("POST", s.c.Origin+"/guild/worker/claim", strings.NewReader(`{"mode":"byos"}`))
	r.Header.Set("Authorization", "Bearer "+worker)
	r.Header.Set("X-Dayguild-Agent-MCP", "1")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var turn map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &turn) != nil || turn["agentMcp"] != true || turn["prompt"] != "Read the report" {
		t.Fatal("missing lean worker claim", w.Code)
	}
	token := turn["chatMcpToken"].(string)
	list := `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`
	discovery := fmt.Sprint(a.call(workerMCPPath, list, token, 200))
	for _, name := range []string{"dayguild_tools", "dayguild_call", "project_status"} {
		if !strings.Contains(discovery, name) {
			t.Fatal("missing tool", name)
		}
	}
	if strings.Contains(discovery, "records_list") || strings.Contains(discovery, base.Name) || strings.Contains(discovery, token) {
		t.Fatal("preloaded catalog, credential or workspace")
	}
	invoke := func(tool, args string, wantError bool) string {
		t.Helper()
		req := fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, tool, args)
		reply := a.call(workerMCPPath, req, token, 200)
		result, ok := reply["result"].(map[string]any)
		if !ok || (result["isError"] == true) != wantError {
			t.Fatalf("unexpected tool response %.180s", fmt.Sprint(reply))
		}
		text := result["content"].([]any)[0].(map[string]any)["text"].(string)
		if strings.Contains(text, token) {
			t.Fatal("worker credential in response")
		}
		return text
	}
	revision := i.svc.Store.Revision()
	catalog := invoke("dayguild_tools", "{}", false)
	for _, name := range []string{"workspace_get", "records_list", "records_get", "documents_list", "assets_get", "planning_get", "dependencies_list"} {
		if !strings.Contains(catalog, name) {
			t.Fatal("missing registered read", name)
		}
	}
	if strings.Contains(catalog, "inputSchema") || !strings.Contains(catalog, "records_save") || strings.Contains(catalog, "tokens") {
		t.Fatal("unexpected catalog", catalog)
	}
	if res := invoke("dayguild_tools", `{"query":"records_get"}`, false); !strings.Contains(res, "inputSchema") || !strings.Contains(res, `"required":["id"]`) {
		t.Fatal(res)
	}
	if res := invoke("dayguild_tools", `{"query":"documents"}`, false); !strings.Contains(res, "documents_list") || strings.Contains(res, "workspace_get") {
		t.Fatal(res)
	}
	if res := invoke("dayguild_tools", `{"query":"records_save"}`, false); !strings.Contains(res, `"access":"write"`) {
		t.Fatal(res)
	}
	if res := invoke("dayguild_call", `{"name":"workspace_get","path":"/access/workspaceActions"}`, false); !strings.Contains(res, "records.write") || strings.Contains(res, "delivery.write") {
		t.Fatal("incorrect worker access", res)
	}
	if res := invoke("project_status", `{"query":"VIS"}`, false); !strings.Contains(res, base.Name) {
		t.Fatal(res)
	}
	if res := invoke("dayguild_call", `{"name":"records_list","arguments":{"search":"Visible","limit":1}}`, false); !strings.Contains(res, record.Title) {
		t.Fatal(res)
	}
	detail := fmt.Sprintf(`{"name":"records_get","arguments":{"id":%q}}`, record.ID)
	if res := invoke("dayguild_call", detail, false); !strings.Contains(res, record.Description) {
		t.Fatal(res)
	}
	if res := invoke("dayguild_call", `{"name":"documents_list"}`, false); !strings.Contains(res, "Progress report") || !strings.Contains(res, `"path":"/0"`) || len(res) > 8192 {
		t.Fatal("unexpected page", len(res))
	}
	if res := invoke("dayguild_call", `{"name":"documents_list","path":"/0/body","offset":2048}`, false); !strings.Contains(res, `"nextOffset":4096`) || strings.Count(res, "ü") != 2048 {
		t.Fatal("unexpected text page", len(res))
	}
	for _, name := range []string{"records_save", "records.save", "runs_approve", "requests_execute", "jobs_enqueue", "tokens_create", "iam_get", "agentConnections_get", "github_detail", "dayguild_call"} {
		invoke("dayguild_call", fmt.Sprintf(`{"name":%q,"arguments":{}}`, name), true)
	}
	for _, args := range []string{`{"name":"records_get"}`, `{"name":"records_list","arguments":{"actor":"admin"}}`, `{"name":"records_list","arguments":[]}`, `{"name":"records_list","path":"/not_a_field"}`} {
		invoke("dayguild_call", args, true)
	}
	if i.svc.Store.Revision() != revision {
		t.Fatal("read operation changed workspace")
	}
	args := fmt.Sprintf(`{"name":"comments_create","arguments":{"recordId":%q,"body":"Ready for inspection."}}`, record.ID)
	invoke("dayguild_call", strings.Replace(args, "{", `{"path":"/id",`, 1), true)
	invoke("dayguild_call", strings.Replace(args, "{", `{"offset":2,`, 1), true)
	if i.svc.Store.Revision() != revision {
		t.Fatal("paged a mutation")
	}
	if reply := invoke("dayguild_call", args, false); !strings.Contains(reply, `"replayed":false`) || !strings.Contains(reply, `"version":1`) {
		t.Fatal("missing write receipt", reply)
	}
	if reply := invoke("dayguild_call", args, false); !strings.Contains(reply, `"replayed":true`) {
		t.Fatal("retry did not reuse receipt", reply)
	}
	if detail := invoke("dayguild_call", detail, false); strings.Count(detail, "Ready for inspection.") != 1 {
		t.Fatal("comment was missing or duplicated")
	}
	policy, err := i.svc.AccessCommand(a.p, "iam.get", nil)
	if err != nil {
		t.Fatal(err)
	}
	iam := policy.(map[string]any)["policy"].(core.AccessPolicy)
	iam.FieldRules = []core.FieldRule{{ID: "hide-desc", Name: "Hidden description", Kind: "record", Effect: "deny", UserID: a.p.ID, Field: "description", Actions: []string{"read"}}}
	body, _ := json.Marshal(iam)
	if _, err = i.svc.AccessCommand(a.p, "iam.save", body); err != nil {
		t.Fatal(err)
	}
	if res := invoke("dayguild_call", detail, false); !strings.Contains(res, record.Title) || strings.Contains(res, record.Description) {
		t.Fatal("stale field access", res)
	}
	base.Paused = true
	save("bases.save", base)
	invoke("dayguild_call", detail, true)
	invoke("dayguild_call", strings.Replace(args, "inspection", "another inspection", 1), true)
	a.event(turn, worker, `"type":"result","threadId":"fixture-private","text":"Done."`, 200)
	a.call(workerMCPPath, list, token, 401)
}

func TestGatewayAgentMCPProfileTeam(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	a := memberFixture(t, s, "a", "")
	worker := a.link()
	i, release, err := s.acquire(a.p.TenantID)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for n := 1; n < 24; n++ {
		r := core.Resource{Name: fmt.Sprintf("Agent %d", n), Kind: "agent", Color: "#13795b", HoursPerDay: 8, Weekdays: []int{1, 2, 3, 4, 5}}
		body, _ := json.Marshal(r)
		if _, err := i.svc.Execute(a.p, "resources.save", body); err != nil {
			t.Fatal(err)
		}
	}
	a.call("/guild/profile", `{"resourceId":"dawn","instructions":"Original","model":"test-model","effort":"high"}`, "", 200)
	a.call("/guild/chat", `{"text":"Save my team instructions."}`, "", 200)
	turn, err := i.svc.GuildClaimWithOptions(a.p.ID, worker, "byos", core.GuildClaimOptions{AgentMCP: true})
	if err != nil || !strings.Contains(fmt.Sprint(turn["instructions"]), "agent_profiles_batch") {
		t.Fatal("missing profile guidance", err)
	}
	token := turn["chatMcpToken"].(string)
	list := a.call(workerMCPPath, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, token, 200)
	for _, entry := range list["result"].(map[string]any)["tools"].([]any) {
		tool := entry.(map[string]any)
		if tool["annotations"].(map[string]any)["readOnlyHint"] != (tool["name"] != "dayguild_call") {
			t.Fatal("incorrect MCP approval hint", tool["name"])
		}
	}
	invoke := func(tool string, args any, wantError bool) string {
		t.Helper()
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		msg := fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, tool, raw)
		reply := a.call(workerMCPPath, msg, token, 200)
		result, ok := reply["result"].(map[string]any)
		if !ok || (result["isError"] == true) != wantError {
			t.Fatalf("unexpected profile reply %.160s", fmt.Sprint(reply))
		}
		return result["content"].([]any)[0].(map[string]any)["text"].(string)
	}
	schema := invoke("dayguild_tools", map[string]string{"query": "agent_profiles_batch"}, false)
	if !strings.Contains(schema, `"required":["resourceId","version","instructions"]`) {
		t.Fatal(schema)
	}
	call := func(name string, args any, fail bool) string {
		t.Helper()
		return invoke("dayguild_call", map[string]any{"name": name, "arguments": args}, fail)
	}
	type profile struct{ ResourceID, Version, Instructions, Model, Effort string }
	var rows []profile
	raw := call("agent_profiles_list", struct{}{}, false)
	if json.Unmarshal([]byte(raw), &rows) != nil || len(rows) != 24 || strings.Contains(raw, "Original") {
		t.Fatal("wanted 24 private profile summaries", len(rows))
	}
	var updates []map[string]string
	for _, row := range rows {
		updates = append(updates, map[string]string{"resourceId": row.ResourceID, "version": row.Version, "instructions": row.ResourceID + " " + strings.Repeat("Verify work. ", 100)})
	}
	batch := map[string]any{"updates": updates}
	reply := call("agent_profiles_batch", batch, false)
	var saved []profile
	if json.Unmarshal([]byte(reply), &saved) != nil || len(saved) != 24 || strings.Contains(reply, "Verify work.") {
		t.Fatal("expected compact batch receipts")
	}
	call("agent_profiles_batch", batch, true)
	for n, row := range rows {
		raw := call("agent_profiles_get", map[string]string{"resourceId": row.ResourceID}, false)
		var got profile
		if json.Unmarshal([]byte(raw), &got) != nil || got.Version != saved[n].Version || got.Version == row.Version || got.Instructions != updates[n]["instructions"] {
			t.Fatal("profile readback mismatch", n)
		}
		if row.ResourceID == "dawn" && (got.Model != "test-model" || got.Effort != "high") {
			t.Fatal("overwrote model preferences")
		}
	}
	call("agent_profiles_save", map[string]string{"resourceId": saved[0].ResourceID, "version": saved[0].Version, "instructions": "Edited"}, false)
	a.event(turn, worker, `"type":"result","threadId":"profile-edit","text":"Saved."`, 200)
	a.call(workerMCPPath, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, token, 401)
}
