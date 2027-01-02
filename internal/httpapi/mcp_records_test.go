package httpapi

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/core"
)

func TestMCPRecordSourceAndVisibility(t *testing.T) {
	original, token := fixture(t)
	original.Service.TenantID = "default"
	api := func(s *Server, op string, args any) map[string]any {
		t.Helper()
		w := request(s, "POST", "/api/v1/commands/"+op, args, map[string]string{"Authorization": "Bearer " + token})
		if w.Code != 200 {
			t.Fatalf("%s returned %d: %s", op, w.Code, w.Body)
		}
		return object(t, w)
	}
	base := api(original, "bases.create", map[string]string{"kind": "project", "prefix": "MIR", "name": "Mirrored"})
	file := core.TaskUpload{Token: "abcdef0123456789", Name: "private.txt", Data: "aGVsbG8="}
	record := api(original, "records.save", map[string]any{
		"baseId": base["id"], "kind": "task", "title": "Shared title", "status": "backlog", "priority": "normal",
		"description": "[[asset:" + file.Token + "]]", "uploads": []core.TaskUpload{file},
	})
	// A one-time copy can preserve every identifier, including the key and
	// record ID. The two workspaces then receive independent edits.
	path := filepath.Join(t.TempDir(), "copy.db")
	if err := original.Service.Store.Backup(path); err != nil {
		t.Fatal(err)
	}
	store, err := core.NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	other, err := New(&core.Service{Store: store, TenantID: "guild-copy"}, original.config)
	if err != nil {
		t.Fatal(err)
	}
	record["title"] = "Changed in copy"
	changed := api(other, "records.save", record)
	if changed["version"] == record["version"] {
		t.Fatal("missing independent edit")
	}

	call := func(s *Server, name string, args any, denied bool) map[string]any {
		t.Helper()
		h := map[string]string{"Authorization": "Bearer " + token, "MCP-Protocol-Version": "2025-11-25", "Accept": "application/json, text/event-stream"}
		params := map[string]any{"name": name, "arguments": args}
		if s == other {
			h["MCP-Protocol-Version"] = "2026-07-28"
			h["Mcp-Method"], h["Mcp-Name"] = "tools/call", name
			params["_meta"] = map[string]any{"io.modelcontextprotocol/protocolVersion": "2026-07-28", "io.modelcontextprotocol/clientCapabilities": map[string]any{}}
		}
		w := request(s, "POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": params}, h)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
		result := object(t, w)["result"].(map[string]any)
		if result["isError"] != denied {
			t.Fatal(name, result)
		}
		structured := result["structuredContent"].(map[string]any)
		if denied {
			if structured["status"] != float64(404) || structured["data"] != nil || strings.Contains(w.Body.String(), s.Service.TenantID) || strings.Contains(w.Body.String(), file.Token) {
				t.Fatal("data or workspace metadata leaked on failed read", result)
			}
			return nil
		}
		data := structured["data"].(map[string]any)
		text := result["content"].([]any)[0].(map[string]any)["text"].(string)
		var plain map[string]any
		if err := json.Unmarshal([]byte(text), &plain); err != nil || !reflect.DeepEqual(data, plain) {
			t.Fatal("MCP text and structured data diverged", err)
		}
		if data["tenantId"] != s.Service.TenantID || data["revision"] != float64(s.Service.Store.Revision()) {
			t.Fatal("lookup returned the wrong workspace or revision", name, data["tenantId"], data["revision"])
		}
		return data
	}
	get := map[string]any{"id": record["id"]}
	withFile := map[string]any{"id": record["id"], "file": file.Token}
	list := map[string]any{"search": record["key"], "limit": 1}
	for _, s := range []*Server{original, other} {
		version := record["version"]
		if s == other {
			version = changed["version"]
		}
		call(s, "workspace_get", map[string]any{}, false)
		page := call(s, "records_list", list, false)
		item := page["records"].([]any)[0].(map[string]any)
		if item["id"] != record["id"] || item["key"] != record["key"] || item["version"] != version || page["summary"] == nil {
			t.Fatal("wrong record or missing page metadata")
		}
		for _, args := range []map[string]any{get, withFile} {
			data := call(s, "records_get", args, false)
			if data["recordVersion"] != version || !reflect.DeepEqual(data["record"], item) || data["comments"] == nil {
				t.Fatal("wrong detail or entity version")
			}
			if args["file"] != nil && data["data"] != file.Data || args["file"] == nil && data["data"] != nil {
				t.Fatal("attachment read changed")
			}
		}
	}

	policy := api(other, "iam.get", map[string]any{})["policy"].(map[string]any)
	policy["fieldRules"] = []core.FieldRule{{ID: "hide-description", Name: "Hidden description", Kind: "record", Field: "description", BaseID: base["id"].(string), Effect: "deny", Actions: []string{"read"}}}
	api(other, "iam.save", policy)
	data := call(other, "records_get", get, false)
	if data["files"] != nil || data["record"].(map[string]any)["description"] != nil {
		t.Fatal("field denial bypassed")
	}
	call(other, "records_get", withFile, true)
	policy = api(other, "iam.get", map[string]any{})["policy"].(map[string]any)
	policy["rules"] = []map[string]any{{"id": "deny-base", "name": "Hidden base", "effect": "deny", "actions": []string{"records.read"}, "baseId": base["id"]}}
	api(other, "iam.save", policy)
	call(other, "records_get", get, true)
	if call(other, "records_list", list, false)["total"] != float64(0) {
		t.Fatal("denied row in search")
	}

	// A token issued after the copy belongs to the original workspace only.
	token = api(original, "tokens.create", map[string]any{"name": "Read only", "scope": "read", "days": 1})["secret"].(string)
	call(original, "records_get", get, false)
	h := map[string]string{"Authorization": "Bearer " + token, "MCP-Protocol-Version": "2025-11-25", "Accept": "application/json, text/event-stream"}
	w := request(other, "POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": "records_get", "arguments": get}}, h)
	if w.Code != 401 || strings.Contains(w.Body.String(), other.Service.TenantID) || strings.Contains(w.Body.String(), file.Token) {
		t.Fatal("foreign credential received workspace data")
	}
}
