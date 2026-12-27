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
	case "chat":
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
func (j *GuildJob) mcpReader(t *Tx) (Principal, error) {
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
	if !a.Config.Paired || !a.Config.Connected || a.MemoryGeneration != j.MemoryGeneration ||
		j.Kind == "chat" && a.activeConversationID() != j.ConversationID ||
		j.Kind == "task" && (!a.Config.Background || j.AutonomyRole != "" && !a.runnerAutonomy(j.Runner)) {
		return Principal{}, Forbidden()
	}
	p.Role, p.TokenScope = "viewer", "read"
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
		p, err := j.mcpReader(t)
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
		out, err = t.dawnLookup(p, j, query, focus)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GuildMCPActor is limited to the negotiated agent catalog. The normal read
// path checks the lease again under its own store lock to close cancellation,
// reassignment and credential revocation races between dispatch and execution.
func (s *Service) GuildMCPActor(token string) (Principal, error) {
	var actor Principal
	err := s.withGuildMCP(token, func(_ *Tx, j *GuildJob, p Principal) error {
		if !j.AgentMCP {
			return Forbidden()
		}
		p.guildMCP = &guildMCPLease{j.ID, HashToken(token)}
		actor = p
		return nil
	})
	return actor, err
}

type guildMCPLease struct{ id, proof string }

func (t *Tx) validateGuildMCP(p Principal) error {
	t = t.unrestricted()
	j, err := get[GuildJob](t, guildRun, p.guildMCP.id)
	if err != nil || !j.AgentMCP || subtle.ConstantTimeCompare([]byte(j.ChatMCPHash), []byte(j.agentMCPVerifier(p.guildMCP.proof))) != 1 {
		return Forbidden()
	}
	current, err := j.mcpReader(t)
	if err != nil || p.ID != current.ID || p.UserVersion != current.UserVersion || p.IdentityRole != current.IdentityRole ||
		p.Role != current.Role || p.TokenScope != current.TokenScope || p.TokenID != current.TokenID {
		return Forbidden()
	}
	return nil
}
