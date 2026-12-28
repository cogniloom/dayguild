package core

import (
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

func mcpProfileDetail(t *testing.T, s *Service, actor Principal, id string) guildMCPProfile {
	t.Helper()
	value, err := s.GuildMCPProfile(actor, id)
	if err != nil {
		t.Fatal(err)
	}
	row := value.(guildMCPProfile)
	if row.ResourceID != id || row.Version == "" || row.Instructions == nil {
		t.Fatal("incomplete profile")
	}
	return row
}

func TestGuildMCPProfilesLiveChat(t *testing.T) {
	for _, mode := range []string{"byos", "byok"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := hiringFixture(t, false)
			s.TenantID = "alpha"
			if err := s.Store.Write(admin, func(tx *Tx) error {
				a := tx.personal(admin.ID)
				a.Config.Mode = mode
				a.Config.Models = []GuildModel{{ID: "demo", IsDefault: true, DefaultEffort: "medium", Efforts: []string{"medium", "high"}}}
				return tx.put(guildPrivate, a)
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.GuildAction(admin, "profile", GuildAction{ResourceID: "writer", Model: "demo", Effort: "high", Instructions: "Original"}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.GuildChat(admin, GuildAction{Text: "Change these instructions"}); err != nil {
				t.Fatal(err)
			}
			job, token, actor := agentClaim(t, s, mode)
			list, err := s.GuildMCPProfiles(actor)
			if err != nil || strings.Contains(string(mustJSON(list)), "Original") || strings.Contains(string(mustJSON(list)), "instructions") {
				t.Fatal("profile summaries leaked prompts or were unavailable", err)
			}
			rows := list.([]guildMCPProfile)
			if len(rows) != 3 || rows[0].ResourceID != "dawn" || rows[0].Configured || rows[2].ResourceID != "writer" || !rows[2].Configured {
				t.Fatal("expected default and configured agent profiles")
			}
			event := codex.Event{Type: "heartbeat", ID: job["id"].(string), Lease: job["lease"].(string)}
			if err := s.GuildEvent(admin.ID, "worker", event); err != nil {
				t.Fatal(err)
			}
			dawn, writer := "New coordinator prompt", "New author prompt"
			value, err := s.SaveGuildMCPProfiles(actor, []GuildMCPProfileUpdate{
				{"dawn", rows[0].Version, &dawn}, {"writer", rows[2].Version, &writer},
			})
			if err != nil || strings.Contains(string(mustJSON(value)), "prompt") {
				t.Fatal("failed after a heartbeat or leaked a prompt in a receipt", err)
			}
			receipts := value.([]guildMCPProfileReceipt)
			actor, err = s.GuildMCPActor(token)
			if err != nil {
				t.Fatal("updating Dawn revoked her current lease", err)
			}
			for i, want := range []string{dawn, writer} {
				profile := mcpProfileDetail(t, s, actor, receipts[i].ResourceID)
				if *profile.Instructions != want || receipts[i].Version != profile.Version || !profile.Configured {
					t.Fatal("saved profile did not match receipt")
				}
			}
			event.Type, event.Text, event.ThreadID = "result", "Saved both profiles", "original"
			if err := s.GuildEvent(admin.ID, "worker", event); err != nil {
				t.Fatal(err)
			}
			if _, err := s.SaveGuildMCPProfile(actor, "writer", receipts[1].Version, "Too late"); StatusOf(err) != 403 {
				t.Fatal("finished chat could overwrite the private profile", err)
			}
			view, err := s.GuildView(admin)
			if err != nil || !strings.Contains(string(mustJSON(view["jobs"])), event.Text) {
				t.Fatal("lost the chat result", err)
			}
			if _, err := s.GuildChat(admin, GuildAction{Text: "Follow up"}); err != nil {
				t.Fatal(err)
			}
			next, _, _ := agentClaim(t, s, mode)
			if next["threadId"] != "" || strings.Contains(next["prompt"].(string), event.Text) || !strings.Contains(next["instructions"].(string), dawn) {
				t.Fatal("next chat resumed a superseded context")
			}
			if err := s.GuildEvent(admin.ID, "worker", codex.Event{Type: "result", ID: next["id"].(string), Lease: next["lease"].(string), Text: "Followed up"}); err != nil {
				t.Fatal(err)
			}
			task, _, taskActor := agentClaim(t, s, mode)
			if task["model"] != "demo" || task["effort"] != "high" || !strings.Contains(task["instructions"].(string), writer) {
				t.Fatal("assignment lost profile preferences")
			}
			if _, err := s.GuildMCPProfiles(taskActor); StatusOf(err) != 403 {
				t.Fatal("assignment acquired private profile access", err)
			}
		})
	}
}

func TestGuildMCPProfilesAtomic(t *testing.T) {
	s, _ := hiringFixture(t, false)
	s.TenantID = "alpha"
	if _, err := s.GuildChat(admin, GuildAction{Text: "Update profiles"}); err != nil {
		t.Fatal(err)
	}
	_, _, actor := agentClaim(t, s, "byos")
	writer := mcpProfileDetail(t, s, actor, "writer")
	reviewer := mcpProfileDetail(t, s, actor, "reviewer")
	if _, err := s.GuildAction(admin, "profile", GuildAction{ResourceID: "writer", Instructions: "Concurrent edit"}); err != nil {
		t.Fatal(err)
	}
	instructions := "Updated"
	first := GuildMCPProfileUpdate{"reviewer", reviewer.Version, &instructions}
	stale := GuildMCPProfileUpdate{"writer", writer.Version, &instructions}
	if value, err := s.SaveGuildMCPProfiles(actor, []GuildMCPProfileUpdate{first, stale}); StatusOf(err) != 409 || value != nil {
		t.Fatal("expected a batch conflict", err)
	}
	tooLong := strings.Repeat("ü", 6001)
	for _, updates := range [][]GuildMCPProfileUpdate{
		nil, make([]GuildMCPProfileUpdate, 33), {first, first}, {{"reviewer", reviewer.Version, nil}},
		{{"reviewer", "", &instructions}}, {{"reviewer", reviewer.Version, &tooLong}},
		{{resource(t, s).ID, reviewer.Version, &instructions}},
	} {
		if value, err := s.SaveGuildMCPProfiles(actor, updates); StatusOf(err) != 400 || value != nil {
			t.Fatal("invalid update accepted", err)
		}
	}
	if mcpProfileDetail(t, s, actor, "reviewer").Configured || *mcpProfileDetail(t, s, actor, "writer").Instructions != "Concurrent edit" {
		t.Fatal("partial save or overwrote a concurrent edit")
	}
	if _, err := s.SaveGuildMCPProfile(actor, "reviewer", reviewer.Version, instructions); err != nil {
		t.Fatal("unrelated edits invalidated the profile", err)
	}
	current := mcpProfileDetail(t, s, actor, "reviewer")
	if _, err := s.SaveGuildMCPProfile(actor, "reviewer", current.Version, ""); err != nil || *mcpProfileDetail(t, s, actor, "reviewer").Instructions != "" {
		t.Fatal("explicitly clearing instructions failed", err)
	}
}

func TestGuildMCPProfilesDelegated(t *testing.T) {
	s, _ := queueFixture(t, false)
	s.TenantID = "alpha"
	v, err := s.AuthCommand(admin, "tokens.create", mustJSON(map[string]any{"name": "Delegation", "scope": "write", "days": 1}))
	if err != nil {
		t.Fatal(err)
	}
	delegate, err := s.Bearer(v.(map[string]any)["secret"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.GuildChat(delegate, GuildAction{Text: "List profiles"}); err != nil {
		t.Fatal(err)
	}
	_, _, actor := agentClaim(t, s, "byos")
	if _, err := s.GuildMCPProfiles(actor); StatusOf(err) != 403 {
		t.Fatal("delegated chat acquired private profiles", err)
	}
	if _, err := s.SaveGuildMCPProfile(actor, "writer", "version", "invalid"); StatusOf(err) != 403 {
		t.Fatal("delegated chat reached profile mutation", err)
	}
}

func TestGuildMCPProfilesMemberScope(t *testing.T) {
	s, _, _, member, policy := accessFixture(t)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		if err := newTeammate(tx, "writer", "Writer", "Writer"); err != nil {
			return err
		}
		a := tx.personal(member.ID)
		a.Config = GuildConfig{Paired: true, Connected: true, Mode: "byos"}
		a.WorkerHash = HashToken("worker")
		return tx.put(guildPrivate, a)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GuildAction(admin, "profile", GuildAction{ResourceID: "writer", Instructions: "Private to admin"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GuildChat(member, GuildAction{Text: "Configure my agent"}); err != nil {
		t.Fatal(err)
	}
	job, err := s.GuildClaimWithOptions(member.ID, "worker", "byos", GuildClaimOptions{AgentMCP: true})
	if err != nil || job["kind"] != "chat" {
		t.Fatal("missing chat", err)
	}
	actor, err := s.GuildMCPActor(job["chatMcpToken"].(string))
	if err != nil {
		t.Fatal(err)
	}
	row := mcpProfileDetail(t, s, actor, "writer")
	if row.Configured || *row.Instructions != "" {
		t.Fatal("another member's instructions were visible")
	}
	wrongTenant := actor
	wrongTenant.TenantID = "another"
	for _, denied := range []Principal{wrongTenant, admin} {
		if _, err := s.SaveGuildMCPProfile(denied, row.ResourceID, row.Version, "invalid"); StatusOf(err) != 403 {
			t.Fatal("cross-tenant or unleased save accepted", err)
		}
	}
	policy.Grants = nil
	savePolicy(t, s, policy)
	if list, err := s.GuildMCPProfiles(actor); err != nil || string(mustJSON(list)) != "[]" {
		t.Fatal("revoked resource permission did not filter the list", err)
	}
	if _, err := s.SaveGuildMCPProfile(actor, row.ResourceID, row.Version, "invalid"); err == nil {
		t.Fatal("revoked resource permissions did not prevent profile updates")
	}
}
