package core

import (
	"context"
	"encoding/json"
)

// Both discovery and execution use this list. New public MCP operations do
// not automatically become worker capabilities. Never delegate a dispatcher,
// credentials, human approvals, administrative commands or external effects.
func (p Principal) AllowsGuildMCPWrite(op string) bool {
	if !p.GuildMCPWritable() {
		return false
	}
	switch op {
	case "records.save", "records.batch", "records.archive", "comments.create",
		"views.save", "views.delete", "dependencies.save", "dependencies.delete",
		"times.save", "documents.save", "brands.save", "assets.save", "assets.archive",
		"assets.revise", "assets.comment", "assets.review", "conversations.save",
		"conversations.message", "inbox.convert", "inbox.resolve", "skills.save":
		return true
	case "automations.save", "roles.save", "bases.create", "bases.save":
		return p.guildMCP.chat
	}
	return false
}

// GuildMCPWrite binds a local mutation to this assignment or chat. Retries
// of the same operation and arguments reuse the normal durable receipt, even
// after a lost response. A new user request gets a different job ID.
func (s *Service) GuildMCPWrite(ctx context.Context, p Principal, op string, data json.RawMessage) (any, error) {
	if p.TenantID == "" || p.TenantID != s.TenantID || !p.AllowsGuildMCPWrite(op) {
		return nil, Forbidden()
	}
	args, err := canonicalArguments(data)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key := HashToken("dayguild-mcp/" + p.guildMCP.id + "/" + op + "/" + string(args))
	req := RequestInput{RequestID: key, Operation: op, Arguments: args}
	value, err := s.RequestCommand(p.guildMCPWriter(), "requests.execute", mustJSON(req))
	if err != nil {
		return nil, err
	}
	// A full document, attachment or batch may exceed the MCP result budget.
	// Reply with a receipt and identifiers. Paging must never repeat a write.
	result := value.(RequestResult)
	out := map[string]any{"receipt": result.Receipt, "replayed": result.Replayed}
	switch v := result.Result.(type) {
	case json.RawMessage:
		var meta Meta
		if json.Unmarshal(v, &meta) == nil {
			out["id"], out["version"] = meta.ID, meta.Version
		}
	case []json.RawMessage:
		out["count"] = len(v)
	case map[string]any, map[string]bool:
		out["result"] = v
	}
	return out, nil
}
