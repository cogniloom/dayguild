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

// AgentReadTools returns only names unless the caller asks for a particular
// tool. The catalog contains no tenant data and is never part of a claim.
func AgentReadTools(query string) any {
	query = strings.ToLower(strings.TrimSpace(query))
	names := []string{}
	for _, op := range operations {
		if !agentRead(op) {
			continue
		}
		name := mcpName(op)
		if strings.EqualFold(name, query) || strings.EqualFold(op.Name, query) {
			return map[string]any{"name": name, "description": op.Description, "inputSchema": operationSchema(op)}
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

// CallAgentRead never treats a tool argument as an operation or actor.
// Resolve a registered read first, then use the tenant's normal service,
// including its identity, row, field, pause and ownership checks.
func CallAgentRead(ctx context.Context, svc *core.Service, p core.Principal, name string, raw json.RawMessage) (any, error) {
	if p.ID == "" || p.UserVersion == 0 || p.TenantID == "" || svc.TenantID != p.TenantID || p.Role != "viewer" || p.TokenScope != "read" {
		return nil, core.Forbidden()
	}
	for _, op := range operations {
		if !agentRead(op) || name != mcpName(op) && name != op.Name {
			continue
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
		if check.Decode(reflect.New(reflect.TypeOf(op.Input)).Interface()) != nil {
			return nil, core.Bad("Check argument names and types with dayguild_tools.")
		}
		// Shared Todoist reads use the same local mapping projection as
		// ordinary MCP. No integration secrets or external clients are loaded.
		if op.Name == "todoist.get" || op.Name == "todoist.list" {
			return svc.SharedCommand(p, op.Name, raw)
		}
		value, err := svc.ExecuteContext(ctx, p, op.Name, raw)
		if err == nil {
			orderReadLists(value)
		}
		return value, err
	}
	return nil, core.Bad("Unknown Dayguild read tool.")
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
			for _, field := range []string{"id", "name", "prefix", "key", "title", "status", "kind"} {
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
