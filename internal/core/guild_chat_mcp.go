package core

import (
	"crypto/subtle"
	"strings"
	"time"
)

// The bearer never enters a prompt, browser view or stored job. The routing
// prefix stays compatible with clients that only support project_status.
func (j *GuildJob) newChatMCPToken(tenant string) string {
	token := "chat." + tenant + "." + j.ID + "." + Secret()
	j.ChatMCPHash = j.chatMCPVerifier(token)
	return token
}

func (j *GuildJob) mcpEnabled() bool {
	switch j.Kind {
	case "chat", "brief":
		if j.Kind == "brief" && len(j.BlockerInputs) != 0 {
			return j.AgentMCP && j.NoReplay && j.TokenID == "" && j.TokenScope == ""
		}
		return j.AgentID == "dawn" && (j.AgentMCP || j.ChatMCP && j.TokenID == "" && j.TokenScope == "")
	case "task":
		return j.AgentMCP
	}
	return false
}

func (j *GuildJob) chatMCPVerifier(token string) string {
	if j.AgentMCP {
		return j.agentMCPVerifier(HashToken(token))
	}
	// Chat leases issued before the wider tool catalog remain chat-only.
	return HashToken("dayguild-chat-mcp/" + j.Owner + "/" + j.Lease + "/" + token)
}

func (j *GuildJob) agentMCPVerifier(proof string) string {
	return HashToken(string(mustJSON([]any{"dayguild-agent-mcp", j.ID, j.Owner, j.Lease, j.Kind, j.AgentID, j.RecordID,
		j.SourceVersion, j.AutonomyRole, j.AutonomyFrom, j.ConversationID, j.TokenID, j.TokenScope, proof})))
}

// Reuse the exact checks for applying a result, including assignment version,
// live permissions, paused work, field restrictions and the QA source receipt.
func (j *GuildJob) mcpPrincipal(t *Tx) (Principal, error) {
	now := time.Now().Unix()
	if !j.mcpEnabled() || j.State != "running" || j.Lease == "" || j.Until <= now || j.Deadline <= now {
		return Principal{}, Forbidden()
	}
	p, err := j.actor(t)
	if err != nil || p.ID != j.Owner {
		return Principal{}, Forbidden()
	}
	if p.TokenID != "" {
		tok, err := get[Token](t, "token", p.TokenID)
		if err != nil || tok.Scope != p.TokenScope {
			return Principal{}, Forbidden()
		}
	}
	a := t.personal(p.ID)
	if j.Kind == "brief" && t.currentBrief(p, j, decisionCandidates(all[GuildJob](t, guildRun))) == "" {
		return Principal{}, Forbidden()
	}
	if j.releaseStage() && !j.delegated(a) {
		return Principal{}, Forbidden()
	}
	if !a.Config.Paired || !a.Config.Connected || a.MemoryGeneration != j.MemoryGeneration ||
		j.Kind == "chat" && a.activeConversationID() != j.ConversationID ||
		j.Kind == "task" && (!a.Config.Background || j.AutonomyRole != "" && !a.runnerAutonomy(j.Runner)) {
		return Principal{}, Forbidden()
	}
	return p, nil
}

func (s *Service) withGuildMCP(token string, read func(*Tx, *GuildJob, Principal) error) error {
	parts := strings.SplitN(token, ".", 4)
	if len(parts) != 4 || parts[0] != "chat" || parts[1] != s.TenantID || !entityIDPattern.MatchString(parts[2]) || len(parts[3]) != 64 {
		return Forbidden()
	}
	return s.Store.Read(func(t *Tx) error {
		j, err := get[GuildJob](t, guildRun, parts[2])
		if err != nil || subtle.ConstantTimeCompare([]byte(j.ChatMCPHash), []byte(j.chatMCPVerifier(token))) != 1 {
			return Forbidden()
		}
		p, err := j.mcpPrincipal(t)
		if err != nil {
			return err
		}
		p.TenantID = s.TenantID
		return read(t, j, p)
	})
}

// GuildChatMCP validates discovery without reading project data. Only an
// explicit project_status call performs a lookup, in the same transaction.
func (s *Service) GuildChatMCP(token string, lookup bool, query, focus string) (any, error) {
	var out any
	err := s.withGuildMCP(token, func(t *Tx, j *GuildJob, p Principal) error {
		if !lookup {
			return nil
		}
		var err error
		p.Role, p.TokenScope = "viewer", "read"
		out, err = t.dawnLookup(p, j, query, focus)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GuildMCPActor always returns a reader. Only the worker catalog can dispatch
// a supported mutation. Never pass the underlying member to general MCP.
func (s *Service) GuildMCPActor(token string) (Principal, error) {
	var actor Principal
	err := s.withGuildMCP(token, func(t *Tx, j *GuildJob, p Principal) error {
		if !j.AgentMCP {
			return Forbidden()
		}
		lease := j.mcpLease(t, p, HashToken(token))
		p.guildMCP = &lease
		p.Role, p.TokenScope = "viewer", "read"
		actor = p
		return nil
	})
	return actor, err
}

type guildMCPLease struct {
	id, proof, base, scope  string
	chat, writable, writing bool
}

func (j *GuildJob) mcpCanWrite(p Principal) bool {
	return j.RepairFrom == "" && j.AgentMCP && (j.Kind == "chat" || j.Kind == "task") && p.CanWrite() && !j.readOnlyReview() &&
		(j.TokenID == "" && j.TokenScope == "" || j.TokenID != "" && (j.TokenScope == "write" || j.TokenScope == "admin"))
}

func (j *GuildJob) mcpLease(t *Tx, p Principal, proof string) guildMCPLease {
	l := guildMCPLease{id: j.ID, proof: proof, scope: j.TokenScope, chat: j.Kind == "chat", writable: j.mcpCanWrite(p)}
	if !l.chat {
		l.base = j.projectID(t)
		l.writable = l.writable && l.base != ""
	}
	return l
}

func (p Principal) GuildMCPWritable() bool {
	return p.guildMCP != nil && p.guildMCP.writable
}

func (p Principal) GuildMCPProfilesAllowed() bool {
	return p.GuildMCPWritable() && p.guildMCP.chat && p.TokenID == "" && p.guildMCP.scope == ""
}

// Even an owner's worker never needs an administrator principal. Keep
// IdentityRole for the policy engine and the originating scope for new jobs.
func (p Principal) guildMCPWriter() Principal {
	l := *p.guildMCP
	l.writing = true
	p.guildMCP = &l
	p.Role, p.TokenScope = p.IdentityRole, l.scope
	if p.Role == "admin" {
		p.Role = "editor"
	}
	return p
}

func (t *Tx) validateGuildMCP(p Principal) error {
	t = t.unrestricted()
	j, err := get[GuildJob](t, guildRun, p.guildMCP.id)
	if err != nil || !j.AgentMCP || subtle.ConstantTimeCompare([]byte(j.ChatMCPHash), []byte(j.agentMCPVerifier(p.guildMCP.proof))) != 1 {
		return Forbidden()
	}
	current, err := j.mcpPrincipal(t)
	if err != nil {
		return Forbidden()
	}
	lease := j.mcpLease(t, current, p.guildMCP.proof)
	current.guildMCP = &lease
	if p.guildMCP.writing {
		if !lease.writable {
			return Forbidden()
		}
		current = current.guildMCPWriter()
	} else {
		current.Role, current.TokenScope = "viewer", "read"
	}
	if *p.guildMCP != *current.guildMCP || p.ID != current.ID || p.UserVersion != current.UserVersion ||
		p.IdentityRole != current.IdentityRole || p.Role != current.Role || p.TokenScope != current.TokenScope || p.TokenID != current.TokenID {
		return Forbidden()
	}
	return nil
}
