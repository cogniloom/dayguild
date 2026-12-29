package guild

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/httpapi"
)

// A worker lease is separate from a Guild API token. The catalog is
// negotiated at claim time and never authorizes general command dispatch.
func (s *Server) chatMCP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	parts := strings.SplitN(token, ".", 4)
	if !ok || len(parts) != 4 || parts[0] != "chat" || !idPattern.MatchString(parts[1]) || !idPattern.MatchString(parts[2]) || len(parts[3]) != 64 {
		fail(w, unauthorized())
		return
	}
	i, release, err := s.acquire(parts[1])
	if err != nil {
		fail(w, unauthorized())
		return
	}
	defer release()
	// Discovery authenticates the same live job but never reads projects.
	_, err = i.svc.GuildChatMCP(token, false, "", "")
	if err != nil {
		fail(w, unauthorized())
		return
	}
	// Allow discovery, edits and readback of a full team within one turn.
	if !s.limit("chat-mcp/"+parts[2], 96) {
		fail(w, busy())
		return
	}
	var msg struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	// decodeBody bounds all requests at 512 KiB, including profile batches.
	if err = decodeBody(w, r, &msg); err != nil || msg.JSONRPC != "2.0" {
		fail(w, core.Bad("Expected a JSON-RPC 2.0 request."))
		return
	}
	var id any
	if len(msg.ID) != 0 {
		if json.Unmarshal(msg.ID, &id) != nil {
			fail(w, core.Bad("Invalid request ID."))
			return
		}
		switch id.(type) {
		case string, float64:
		default:
			fail(w, core.Bad("Invalid request ID."))
			return
		}
	}
	reply := map[string]any{"jsonrpc": "2.0", "id": msg.ID}
	rpcError := func(code int, message string) {
		reply["error"] = map[string]any{"code": code, "message": message}
		output(w, 200, reply)
	}
	if id == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	switch msg.Method {
	case "initialize":
		var init struct{ ProtocolVersion string }
		_ = json.Unmarshal(msg.Params, &init)
		switch init.ProtocolVersion {
		case "2025-03-26", "2025-06-18", "2025-11-25":
		default:
			init.ProtocolVersion = "2025-11-25"
		}
		reply["result"] = map[string]any{
			"protocolVersion": init.ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]bool{"listChanged": false}},
			"serverInfo":      map[string]string{"name": "dayguild", "version": core.Version},
		}
	case "ping":
		reply["result"] = struct{}{}
	case "tools/list":
		actor, actorErr := i.svc.GuildMCPActor(token)
		reply["result"] = map[string]any{"tools": workerTools(actorErr == nil, actor.GuildMCPWritable())}
	case "tools/call":
		var call struct {
			Name      string
			Arguments json.RawMessage
		}
		if json.Unmarshal(msg.Params, &call) != nil {
			rpcError(-32602, "Invalid tool call.")
			return
		}
		if len(call.Arguments) == 0 {
			call.Arguments = json.RawMessage("{}")
		}
		if call.Arguments[0] != '{' {
			rpcError(-32602, "Tool arguments must be an object.")
			return
		}
		d := json.NewDecoder(bytes.NewReader(call.Arguments))
		d.DisallowUnknownFields()
		var data any
		switch call.Name {
		case "project_status":
			var args struct{ Query, Focus string }
			if d.Decode(&args) != nil || len(args.Query) > 120 || len(args.Focus) > 256 || strings.ContainsRune(args.Query+args.Focus, 0) {
				rpcError(-32602, "Use a short project name or prefix and optional focus.")
				return
			}
			data, err = i.svc.GuildChatMCP(token, true, args.Query, args.Focus)
			if err != nil {
				fail(w, unauthorized())
				return
			}
		case "dayguild_tools", "dayguild_call":
			actor, actorErr := i.svc.GuildMCPActor(token)
			if actorErr != nil {
				rpcError(-32602, "Unknown tool.")
				return
			}
			if call.Name == "dayguild_tools" {
				var args struct{ Query string }
				if d.Decode(&args) != nil || len(args.Query) > 120 || strings.ContainsRune(args.Query, 0) {
					rpcError(-32602, "Search by keyword or tool name.")
					return
				}
				data = httpapi.AgentTools(actor, args.Query)
			} else {
				var args struct {
					Name, Path string
					Arguments  json.RawMessage
					Offset     int
				}
				if d.Decode(&args) != nil || args.Name == "" || len(args.Name) > 128 || len(args.Path) > 512 || args.Offset < 0 {
					rpcError(-32602, "Provide a tool name and optional arguments, path and offset.")
					return
				}
				data, err = httpapi.CallAgentTool(r.Context(), i.svc, actor, args.Name, args.Arguments, args.Path, args.Offset)
				if err != nil {
					message := "Dayguild could not confirm this operation. Check the current state before retrying."
					if core.StatusOf(err) < 500 {
						message = err.Error()
					}
					reply["result"] = map[string]any{"isError": true, "content": []any{map[string]string{"type": "text", "text": message}}}
					output(w, 200, reply)
					return
				}
			}
		default:
			rpcError(-32602, "Unknown tool.")
			return
		}
		body, err := json.Marshal(data)
		if err != nil || len(body) > 24<<10 {
			rpcError(-32603, "Unable to provide a compact result.")
			return
		}
		reply["result"] = map[string]any{"content": []any{map[string]string{"type": "text", "text": string(body)}}}
	default:
		rpcError(-32601, "Method not found.")
		return
	}
	output(w, 200, reply)
}

// Keep the provider tool list small. Neither project evidence nor individual
// operation schemas are returned until the model asks for them.
func workerTools(catalog, writable bool) []any {
	tool := func(name, description string, properties map[string]any, required ...string) any {
		schema := map[string]any{"type": "object", "additionalProperties": false, "properties": properties}
		if len(required) > 0 {
			schema["required"] = required
		}
		return map[string]any{
			"name": name, "description": description, "inputSchema": schema,
			"annotations": map[string]bool{"readOnlyHint": name != "dayguild_call" || !writable, "openWorldHint": false},
		}
	}
	query := map[string]any{"type": "string", "maxLength": 120}
	tools := []any{tool("project_status", "Read one Dayguild project by name or prefix. Omit query to list visible projects. For a portfolio use its exact prefix or name. A single active match can include memberAssignmentCounts by latest state, plus a bounded sample. Use focus for a specific issue key. Missing counts mean unavailable. Task evidence cannot verify external outcomes.", map[string]any{
		"query": query,
		"focus": map[string]any{"type": "string", "maxLength": 256, "description": "Optional keywords or issue key"},
	})}
	if catalog {
		tools = append(tools,
			tool("dayguild_tools", "Find available Dayguild tools by keyword. An exact tool name returns access and input schema. Omit query for names only.", map[string]any{"query": query}),
			tool("dayguild_call", "Run an available Dayguild tool by name. Check access with dayguild_tools. Only reads support path and nextOffset. Use current versions for changes and verify with a read.", map[string]any{
				"name":      map[string]any{"type": "string", "maxLength": 128},
				"arguments": map[string]any{"type": "object", "additionalProperties": true},
				"path":      map[string]any{"type": "string", "maxLength": 512, "description": "JSON pointer in the result"},
				"offset":    map[string]any{"type": "integer", "minimum": 0},
			}, "name"),
		)
	}
	return tools
}
