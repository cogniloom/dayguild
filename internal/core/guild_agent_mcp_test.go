package core

import (
	"strings"
	"testing"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
)

func agentClaim(t *testing.T, s *Service, mode string) (map[string]any, string, Principal) {
	t.Helper()
	claim, err := s.GuildClaimWithOptions(admin.ID, "worker", mode, GuildClaimOptions{AgentMCP: true, ChatMCP: true, Parallelism: 2, Autonomy: true})
	token, _ := claim["chatMcpToken"].(string)
	if err != nil || claim["agentMcp"] != true || token == "" || !strings.Contains(claim["instructions"].(string), "project_status") || !strings.Contains(claim["instructions"].(string), "dayguild_call") {
		t.Fatal("expected assignment or chat with on-demand Dayguild tools", err)
	}
	reader, err := s.GuildMCPActor(token)
	if err != nil || reader.ID != admin.ID || reader.Role != "viewer" || reader.TokenScope != "read" || reader.UserVersion == 0 || reader.TenantID != s.TenantID {
		t.Fatal("expected scoped read-only identity", err)
	}
	return claim, token, reader
}

func rejectAgentRead(t *testing.T, s *Service, token string, reader Principal) {
	t.Helper()
	if _, err := s.GuildMCPActor(token); StatusOf(err) != 403 {
		t.Fatal("stale lease allowed catalog access", err)
	}
	if data, err := s.GuildChatMCP(token, true, "TST", ""); StatusOf(err) != 403 || data != nil {
		t.Fatal("stale lease allowed project_status", err)
	}
	if _, err := s.Execute(reader, "records.list", mustJSON(Query{})); StatusOf(err) != 403 {
		t.Fatal("catalog actor outlived its lease", err)
	}
}

func TestGuildAgentMCPSpecialistQAAndDawn(t *testing.T) {
	s, r := hiringFixture(t, false)
	s.TenantID = "alpha"
	other, err := s.CreateBase(admin, "project", "Confidential paused project", "SEC", "")
	if err != nil {
		t.Fatal(err)
	}
	setGuildPause(t, s, other.ID, true)
	for _, step := range []struct{ role, outcome, text string }{
		{"", "complete", "Draft submitted"},
		{"qa", "block", "Missing Thursday"},
		{"dawn", "complete", "Added Thursday"},
		{"qa", "complete", "Verified all seven days"},
	} {
		job, token, reader := agentClaim(t, s, "byos")
		stored := readAutonomous(t, s, job["id"].(string))
		if stored.AutonomyRole != step.role || job["personalTools"] != true || job["executionAllowed"] != true ||
			(job["reviewOnly"] == true) != (step.role == "qa") || (job["humanApproval"] == true) == (step.role == "qa") {
			t.Fatal("unexpected grants for role", step.role)
		}
		if strings.Contains(string(mustJSON(job)), other.Name) || strings.Contains(string(mustJSON(stored)), token) {
			t.Fatal("injected project inventory or persisted raw bearer")
		}
		data, err := s.GuildChatMCP(token, true, "TST", "")
		if err != nil || !strings.Contains(string(mustJSON(data)), r.Title) {
			t.Fatal("assignment lookup failed", step.role, err)
		}
		lookup := data.(dawnLookupResult)
		if lookup.TenantID != s.TenantID || lookup.Revision != s.Store.Revision() ||
			!strings.Contains(job["instructions"].(string), "dayguild_run") {
			t.Fatal("missing lease-bound workspace identity")
		}
		project := lookup.Projects[0]
		if project.Sample[0].Version == 0 {
			t.Fatal("missing current issue version")
		}
		if project.BaseID != r.BaseID || project.Sample[0].ID != r.ID {
			t.Fatal("missing identifiers for a targeted catalog read")
		}
		as(t, s, reader, "records.get", map[string]any{"id": project.Sample[0].ID})
		reject(t, s, reader, "records.save", r, 403)
		completeAutonomous(t, s, job, step.outcome, step.text)
		rejectAgentRead(t, s, token, reader)
	}
}

func TestGuildAgentMCPLiveAssignment(t *testing.T) {
	for _, change := range []string{"pause", "edit", "reassign", "background", "field", "lease", "expiry", "owner"} {
		t.Run(change, func(t *testing.T) {
			s, r := queueFixture(t, true)
			job, token, reader := agentClaim(t, s, "byos")
			switch change {
			case "pause":
				setGuildPause(t, s, r.BaseID, true)
				setGuildPause(t, s, r.BaseID, false)
			case "edit":
				r.Title = "Revise schedule"
				call(t, s, "records.save", r)
			case "reassign":
				r.Assignees = []string{"reviewer"}
				call(t, s, "records.save", r)
			case "field":
				policy := defaultAccess()
				policy.FieldRules = []FieldRule{{ID: "redact", Name: "Redacted", Kind: "record", Field: "description", UserID: admin.ID, RecordID: r.ID, Effect: "deny", Actions: []string{"read"}}}
				savePolicy(t, s, policy)
			case "background":
				if _, err := s.GuildAction(admin, "config", GuildAction{Background: false}); err != nil {
					t.Fatal(err)
				}
			default:
				j := readAutonomous(t, s, job["id"].(string))
				switch change {
				case "lease":
					j.Lease = Secret()
				case "expiry":
					j.Until = time.Now().Unix()
				case "owner":
					j.Owner = "another"
				}
				if err := s.Store.Write(admin, func(tx *Tx) error { return tx.put(guildRun, j) }); err != nil {
					t.Fatal(err)
				}
			}
			rejectAgentRead(t, s, token, reader)
		})
	}
}

func TestGuildAgentMCPDelegated(t *testing.T) {
	for _, kind := range []string{"task", "chat"} {
		t.Run(kind, func(t *testing.T) {
			s, r := queueFixture(t, true)
			s.TenantID = "alpha"
			v, err := s.AuthCommand(admin, "tokens.create", mustJSON(map[string]any{"name": "Delegation", "scope": "write", "days": 1}))
			if err != nil {
				t.Fatal(err)
			}
			p, err := s.Bearer(v.(map[string]any)["secret"].(string))
			if err != nil {
				t.Fatal(err)
			}
			if kind == "task" {
				r.Title = "Edited via API"
				as(t, s, p, "records.save", r)
			} else {
				completeAutonomous(t, s, claimQueueTask(t, s), "block", "Private blocker")
				if _, err := s.GuildChat(p, GuildAction{Text: "List available tasks"}); err != nil {
					t.Fatal(err)
				}
			}
			claim, token, reader := agentClaim(t, s, "byos")
			if claim["kind"] != kind || reader.TokenID != p.TokenID || claim["personalTools"] != nil || claim["executionAllowed"] != nil || claim["humanApproval"] != nil {
				t.Fatal("delegation gained personal permissions")
			}
			as(t, s, reader, "records.get", map[string]any{"id": r.ID})
			data, err := s.GuildChatMCP(token, true, "TST", "")
			if err != nil || !strings.Contains(string(mustJSON(data)), r.Title) || strings.Contains(string(mustJSON(data)), "Private blocker") {
				t.Fatal("incorrect delegated project projection", err)
			}
			key := v.(map[string]any)["token"].(*Token)
			if _, err = s.AuthCommand(admin, "tokens.delete", mustJSON(map[string]any{"id": key.ID, "version": key.Version})); err != nil {
				t.Fatal(err)
			}
			rejectAgentRead(t, s, token, reader)
		})
	}
}

func TestGuildAgentMCPHosted(t *testing.T) {
	for _, kind := range []string{"task", "chat"} {
		t.Run(kind, func(t *testing.T) {
			s, r := queueFixture(t, true)
			if err := s.Store.Write(admin, func(tx *Tx) error {
				a := tx.personal(admin.ID)
				a.Config.Mode = "byok"
				return tx.put(guildPrivate, a)
			}); err != nil {
				t.Fatal(err)
			}
			if kind == "chat" {
				if _, err := s.GuildChat(admin, GuildAction{Text: "What remains?"}); err != nil {
					t.Fatal(err)
				}
			}
			job, _, reader := agentClaim(t, s, "byok")
			if job["kind"] != kind || job["personalTools"] != nil || job["executionAllowed"] != nil || job["humanApproval"] != nil {
				t.Fatal("hosted lease granted personal permissions")
			}
			as(t, s, reader, "records.get", map[string]any{"id": r.ID})
		})
	}
}

func TestGuildAgentMCPContinuation(t *testing.T) {
	s, _ := queueFixture(t, true)
	job, token, reader := agentClaim(t, s, "byos")
	if err := s.GuildEvent(admin.ID, "worker", codex.Event{Type: "result", ID: job["id"].(string), ThreadID: "old-thread", Lease: job["lease"].(string), Outcome: "continue", Text: "Private evidence"}); err != nil {
		t.Fatal(err)
	}
	rejectAgentRead(t, s, token, reader)
	// A new policy may revoke data obtained from another project in the
	// previous turn, even when the assignment itself is unchanged.
	savePolicy(t, s, defaultAccess())
	next, fresh, _ := agentClaim(t, s, "byos")
	if next["id"] != job["id"] || token == fresh || next["threadId"] != "" || strings.Contains(next["prompt"].(string), "Private evidence") {
		t.Fatal("continued with stale scope or credential")
	}
	rejectAgentRead(t, s, token, reader)
}

func TestGuildAgentMCPAssignmentGrants(t *testing.T) {
	s, visible, hidden, member, policy := accessFixture(t)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		if err := newTeammate(tx, "writer", "Writer", "Writer"); err != nil {
			return err
		}
		return tx.put(guildPrivate, &GuildPrivate{
			Meta: Meta{ID: member.ID}, WorkerHash: HashToken("worker"),
			Config: GuildConfig{Paired: true, Connected: true, Background: true, Mode: "byos"},
		})
	}); err != nil {
		t.Fatal(err)
	}
	s.Store.guild = &GuildLimits{Projects: 5, Portfolios: 1, Guests: 3}
	rec(t, s, hidden, "Internal finances", 1)
	as(t, s, member, "records.save", Record{
		BaseID: visible.ID, Title: "Visible assignment", Kind: "task", Status: "backlog", Priority: "normal", Assignees: []string{"writer"},
	})
	claim, err := s.GuildClaimWithOptions(member.ID, "worker", "byos", GuildClaimOptions{AgentMCP: true})
	if err != nil || claim["kind"] != "task" {
		t.Fatal("expected assignment for member", err)
	}
	token := claim["chatMcpToken"].(string)
	reader, err := s.GuildMCPActor(token)
	if err != nil || reader.IdentityRole != member.Role {
		t.Fatal("missing member identity", err)
	}
	check := func(wantPrivate bool) {
		t.Helper()
		value, err := s.GuildChatMCP(token, true, "", "")
		projects := string(mustJSON(value))
		records := string(mustJSON(as(t, s, reader, "records.list", Query{})))
		if err != nil || !strings.Contains(projects, visible.Name) || strings.Contains(projects, hidden.Name) != wantPrivate ||
			!strings.Contains(records, "Visible assignment") || strings.Contains(records, "Internal finances") != wantPrivate {
			t.Fatal("unexpected project grant", err)
		}
	}
	check(false)
	policy.Grants = append(policy.Grants, AccessGrant{ID: "additional", UserID: member.ID, RoleID: "contributor", BaseID: hidden.ID})
	policy = savePolicy(t, s, policy)
	check(true)
	policy.Grants = policy.Grants[:2]
	policy = savePolicy(t, s, policy)
	check(false)
	policy.Grants = nil
	savePolicy(t, s, policy)
	rejectAgentRead(t, s, token, reader)
}
