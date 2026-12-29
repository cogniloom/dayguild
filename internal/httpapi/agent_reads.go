package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/cogniloom/dayguild/internal/core"
)

// Derive discovery and execution from the same MCP operation registry.
// Hosted Guilds do not configure a GitHub integration. Account management,
// connection settings and workspace schedule management require other grants.
func agentRead(op operation) bool {
	return op.Access == "read" && !strings.HasPrefix(op.Name, "github.") &&
		!strings.HasPrefix(op.Name, "agentConnections.") && op.Name != "identity.list" && op.Name != "schedule.preview"
}

func mcpName(op operation) string { return strings.ReplaceAll(op.Name, ".", "_") }

func operationSchema(op operation) map[string]any {
	sc := schema(reflect.TypeOf(op.Input))
	if len(op.Required) > 0 {
		sc["required"] = op.Required
	}
	return sc
}

type profileRef struct {
	ResourceID string `json:"resourceId"`
}

type profileBatch struct {
	Updates []core.GuildMCPProfileUpdate `json:"updates"`
}

// These settings are personal, distinct from shared resources and roles.
// Keep them out of the public token catalog and delegated work.
var profileOperations = []operation{
	{"agent_profiles.list", "List visible Dayguild agents with this member's profile versions, without instructions.", "read", struct{}{}, nil},
	{"agent_profiles.get", "Read one agent's private instructions (system prompt), model, effort and profile version.", "read", profileRef{}, []string{"resourceId"}},
	{"agent_profiles.save", "Set this member's instructions for one agent using its current profile version. Preserves model and effort. Limit 12000 UTF-8 bytes. An empty string clears instructions.", "write", core.GuildMCPProfileUpdate{}, []string{"resourceId", "version", "instructions"}},
	{"agent_profiles.batch", "Save instructions for 1 to 32 agents atomically. Each update requires resourceId, version from agent_profiles_list and instructions (up to 12000 UTF-8 bytes). Preserves model and effort. An empty string clears instructions.", "write", profileBatch{}, []string{"updates"}},
}

const sharedRunScope = "Shared provider runs only. Use project_status with a project prefix and issue key for personal Guild assignments. An empty list does not mean no work ran."

func agentOperations(p core.Principal) []operation {
	ops := make([]operation, 0, len(operations))
	for _, op := range operations {
		if op.Name == "agentRuns.list" {
			op.Description = sharedRunScope
		}
		if agentRead(op) || op.Access == "write" && p.AllowsGuildMCPWrite(op.Name) {
			ops = append(ops, op)
		}
	}
	if p.GuildMCPProfilesAllowed() {
		ops = append(ops, profileOperations...)
	}
	return ops
}

// AgentTools returns only names unless the caller asks for a particular
// tool. The catalog contains no tenant data and is never part of a claim.
func AgentTools(p core.Principal, query string) any {
	query = strings.ToLower(strings.TrimSpace(query))
	names := []string{}
	for _, op := range agentOperations(p) {
		name := mcpName(op)
		if strings.EqualFold(name, query) || strings.EqualFold(op.Name, query) {
			input := operationSchema(op)
			if op.Name == "agent_profiles.batch" {
				updates := input["properties"].(map[string]any)["updates"].(map[string]any)
				updates["minItems"], updates["maxItems"] = 1, 32
				updates["items"].(map[string]any)["required"] = []string{"resourceId", "version", "instructions"}
			}
			return map[string]any{"name": name, "description": op.Description, "access": op.Access, "inputSchema": input}
		}
		haystack := strings.ToLower(name + " " + op.Name + " " + op.Description)
		found := true
		for _, word := range strings.Fields(query) {
			if !strings.Contains(haystack, word) {
				found = false
				break
			}
		}
		if found {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return map[string]any{"tools": names}
}

// Resolve the registered operation before parsing arguments. A caller cannot
// supply a principal, select another tenant or dispatch an arbitrary command.
func CallAgentTool(ctx context.Context, svc *core.Service, p core.Principal, name string, raw json.RawMessage, path string, offset int) (any, error) {
	if p.ID == "" || p.UserVersion == 0 || p.TenantID == "" || svc.TenantID != p.TenantID || p.Role != "viewer" || p.TokenScope != "read" {
		return nil, core.Forbidden()
	}
	for _, op := range agentOperations(p) {
		if name != mcpName(op) && name != op.Name {
			continue
		}
		if op.Access == "write" && (path != "" || offset != 0) {
			return nil, core.Bad("Paging is for reads only. Verify a change with a separate read.")
		}
		if len(raw) == 0 {
			raw = json.RawMessage("{}")
		}
		var args map[string]json.RawMessage
		if err := json.Unmarshal(raw, &args); err != nil || args == nil {
			return nil, core.Bad("Provide tool arguments as an object.")
		}
		for _, key := range op.Required {
			if value, ok := args[key]; !ok || bytes.Equal(value, []byte("null")) {
				return nil, core.Bad("Missing required argument " + key)
			}
		}
		check := json.NewDecoder(bytes.NewReader(raw))
		check.DisallowUnknownFields()
		input := reflect.New(reflect.TypeOf(op.Input)).Interface()
		if check.Decode(input) != nil {
			return nil, core.Bad("Check argument names and types with dayguild_tools.")
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var value any
		var err error
		switch op.Name {
		case "agent_profiles.list":
			value, err = svc.GuildMCPProfiles(p)
		case "agent_profiles.get":
			value, err = svc.GuildMCPProfile(p, input.(*profileRef).ResourceID)
		case "agent_profiles.save":
			v := input.(*core.GuildMCPProfileUpdate)
			if v.Instructions == nil {
				return nil, core.Bad("Supply instructions.")
			}
			return svc.SaveGuildMCPProfile(p, v.ResourceID, v.Version, *v.Instructions)
		case "agent_profiles.batch":
			return svc.SaveGuildMCPProfiles(p, input.(*profileBatch).Updates)
		case "todoist.get", "todoist.list":
			// Local mapping projection only, no integration credentials.
			value, err = svc.SharedCommand(p, op.Name, raw)
		default:
			if op.Access == "write" {
				return svc.GuildMCPWrite(ctx, p, op.Name, raw)
			}
			value, err = svc.ExecuteContext(ctx, p, op.Name, raw)
		}
		if err != nil {
			return nil, err
		}
		if op.Name == "agentRuns.list" {
			if result, ok := value.(map[string]any); ok {
				result["scope"] = sharedRunScope
			}
		}
		orderReadLists(value)
		return AgentReadPage(value, path, offset)
	}
	return nil, core.Bad("Unknown or unavailable Dayguild tool.")
}

// Some list operations iterate over maps. Keep positions stable across
// requests for the next page or for a specific document's body. Preserve
// query sorts, activity history and the newest-first order of runs.
func orderReadLists(value any) {
	switch rows := value.(type) {
	case map[string]any:
		for _, v := range rows {
			orderReadLists(v)
		}
	case []*core.Base:
		orderEntities(rows)
	case []*core.View:
		orderEntities(rows)
	case []*core.User:
		orderEntities(rows)
	case []*core.Resource:
		orderEntities(rows)
	case []*core.Rule:
		orderEntities(rows)
	case []*core.Document:
		orderEntities(rows)
	case []*core.Dependency:
		orderEntities(rows)
	case []*core.TimeEntry:
		orderEntities(rows)
	case []*core.Baseline:
		orderEntities(rows)
	case []*core.Pipeline:
		orderEntities(rows)
	}
}

func orderEntities[T core.Entity](rows []T) {
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i].Metadata(), rows[j].Metadata()
		if a.CreatedAt == b.CreatedAt {
			return a.ID < b.ID
		}
		return a.CreatedAt < b.CreatedAt
	})
}

// AgentReadPage selects from the JSON representation only *after* normal
// authorization and field projection. Never reflect on the underlying Go
// value, which may have unexported or json:"-" fields.
func AgentReadPage(value any, path string, offset int) (any, error) {
	const budget = 8 << 10
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if len(raw) <= budget && path == "" && offset == 0 {
		return json.RawMessage(raw), nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var part any
	if err = d.Decode(&part); err != nil {
		return nil, err
	}
	if path != "" {
		if !strings.HasPrefix(path, "/") {
			return nil, core.Bad("Use a JSON pointer starting with /.")
		}
		for _, rawKey := range strings.Split(path[1:], "/") {
			key := strings.ReplaceAll(strings.ReplaceAll(rawKey, "~1", "/"), "~0", "~")
			switch node := part.(type) {
			case map[string]any:
				var found bool
				part, found = node[key]
				if !found {
					return nil, core.Missing()
				}
			case []any:
				index, e := strconv.Atoi(key)
				if e != nil || index < 0 || index >= len(node) {
					return nil, core.Missing()
				}
				part = node[index]
			default:
				return nil, core.Missing()
			}
		}
		raw, err = json.Marshal(part)
		if err != nil {
			return nil, err
		}
		if len(raw) <= budget && offset == 0 {
			return json.RawMessage(raw), nil
		}
	}
	// A page of previews preserves IDs and titles so callers can request
	// details by path without receiving entire documents or run logs.
	page := map[string]any{"path": path, "offset": offset}
	var keys []string
	size := 0
	switch v := part.(type) {
	case map[string]any:
		for key := range v {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		size = len(keys)
	case []any:
		size = len(v)
	case string:
		runes := []rune(v)
		if offset < 0 || offset >= len(runes) {
			return nil, core.Bad("Invalid text offset.")
		}
		end := offset + min(2048, len(runes)-offset)
		page["text"] = string(runes[offset:end])
		if end < len(runes) {
			page["nextOffset"] = end
		}
		return page, nil
	default:
		return nil, core.Bad("Cannot page this value.")
	}
	if offset < 0 || offset >= size {
		return nil, core.Bad("Invalid result offset.")
	}
	items := []any{}
	used := 0
	for k := offset; k < size && len(items) < 32; k++ {
		key := strconv.Itoa(k)
		var item any
		if obj, ok := part.(map[string]any); ok {
			key = keys[k]
			item = obj[key]
		} else {
			item = part.([]any)[k]
		}
		row := map[string]any{"path": path + "/" + strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")}
		if data, _ := json.Marshal(item); len(data) <= 1024 {
			row["value"] = json.RawMessage(data)
		} else if object, ok := item.(map[string]any); ok {
			for _, field := range []string{"id", "resourceId", "version", "name", "prefix", "key", "title", "status", "kind"} {
				if s, ok := object[field].(string); ok && len(s) <= 240 {
					row[field] = s
				}
			}
		}
		preview, _ := json.Marshal(row)
		if len(preview)+used > budget && k > offset {
			break
		}
		items = append(items, json.RawMessage(preview))
		used += len(preview)
	}
	page["items"], page["count"] = items, size
	if end := offset + len(items); end < size {
		page["nextOffset"] = end
	}
	return page, nil
}
