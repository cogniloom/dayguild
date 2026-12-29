package httpapi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/core"
)

func TestAgentReadGuardAndCatalog(t *testing.T) {
	s := &core.Service{TenantID: "one"}
	viewer := core.Principal{ID: "member", TenantID: s.TenantID, Role: "viewer", UserVersion: 1, TokenScope: "read"}
	foreign, unscoped, admin := viewer, viewer, viewer
	foreign.TenantID, unscoped.TokenScope, admin.Role = "two", "", "admin"
	for _, p := range []core.Principal{{}, foreign, unscoped, admin} {
		if _, err := CallAgentTool(context.Background(), s, p, "workspace_get", nil, "", 0); core.StatusOf(err) != 403 {
			t.Fatal("expected scoped viewer in this tenant")
		}
	}
	catalog := AgentTools(viewer, "").(map[string]any)["tools"].([]string)
	for _, name := range catalog {
		tool := AgentTools(viewer, name).(map[string]any)
		body, err := json.Marshal(tool)
		if err != nil || len(body) > 8192 || tool["name"] != name || tool["inputSchema"] == nil {
			t.Fatal("invalid schema", name)
		}
	}
	for _, op := range operations {
		if op.Access == "read" {
			continue
		}
		if _, err := CallAgentTool(context.Background(), s, viewer, mcpName(op), json.RawMessage("{}"), "", 0); err == nil || err.Error() != "Unknown or unavailable Dayguild tool." {
			t.Fatal("exposed a restricted operation", op.Name)
		}
	}
}

func TestAgentReadPagesOnlyVisibleJSON(t *testing.T) {
	docs := []*core.Document{
		{Meta: core.Meta{ID: "b"}, Body: strings.Repeat("b", 10000)},
		{Meta: core.Meta{ID: "a"}, Body: strings.Repeat("a", 10000)},
	}
	data := map[string]any{"docs/~": docs, "viewer": core.Principal{TokenID: "hidden", TokenScope: "read", ID: "member"}}
	orderReadLists(data)
	page, err := AgentReadPage(data, "/docs~1~0/0/body", 0)
	if err != nil || page.(map[string]any)["text"] != strings.Repeat("a", 2048) {
		t.Fatal("unstable document path", err)
	}
	for _, path := range []string{"viewer", "/viewer/tokenId", "/viewer/TokenID", "/viewer/TokenScope", "/docs~1~0/-1", "/docs~1~0/2"} {
		if _, err := AgentReadPage(data, path, 0); err == nil {
			t.Fatal("accepted invalid pointer", path)
		}
	}
	large := make([]string, 100)
	for i := range large {
		large[i] = strings.Repeat("x", 300)
	}
	for offset := 0; offset < len(large); {
		next, err := AgentReadPage(large, "", offset)
		if err != nil {
			t.Fatal(err)
		}
		p := next.(map[string]any)
		count := len(p["items"].([]any))
		if count == 0 || count > 32 || p["offset"] != offset {
			t.Fatal("invalid page")
		}
		offset += count
		if offset < len(large) && p["nextOffset"] != offset {
			t.Fatal("invalid next offset")
		}
	}
}

func TestAgentRunCatalogDistinguishesProviderRuns(t *testing.T) {
	result := AgentTools(core.Principal{}, "agentRuns_list").(map[string]any)
	if result["description"] != sharedRunScope || !strings.Contains(sharedRunScope, "project_status") {
		t.Fatal("misleading worker run source")
	}
}
