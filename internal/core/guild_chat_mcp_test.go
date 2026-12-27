package core

import (
	"strings"
	"testing"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
)

func TestDawnChatMCPLiveReads(t *testing.T) {
	for _, mode := range []string{"byos", "byok"} {
		t.Run(mode, func(t *testing.T) {
			s, visible, hidden, member, policy := accessFixture(t)
			if err := s.Store.Write(admin, func(tx *Tx) error {
				if err := tx.put(guildDraft, &GuildDraft{Meta: Meta{ID: "first"}, Done: true}); err != nil {
					return err
				}
				a := tx.personal(member.ID)
				a.Config = GuildConfig{Paired: true, Connected: true, Mode: mode}
				a.WorkerHash = HashToken("worker")
				return tx.put(guildPrivate, a)
			}); err != nil {
				t.Fatal(err)
			}
			const input = "How are we doing?"
			sent, err := s.GuildChat(member, GuildAction{Text: input})
			if err != nil {
				t.Fatal(err)
			}
			claim, err := s.GuildClaimWithOptions(member.ID, "worker", mode, GuildClaimOptions{ChatMCP: true})
			token, _ := claim["chatMcpToken"].(string)
			if err != nil || claim["id"] != sent.JobID || claim["prompt"] != input || token == "" || claim["executionAllowed"] != nil ||
				strings.Contains(claim["instructions"].(string), token) {
				t.Fatal("incorrect chat claim", err)
			}
			if result, err := s.GuildChatMCP(token, false, "", ""); err != nil || result != nil {
				t.Fatal("protocol metadata read the workspace", err)
			}
			view, err := s.GuildView(member)
			if err != nil || strings.Contains(string(mustJSON(view)), token) || strings.Contains(string(mustJSON(view)), "ChatMCPHash") {
				t.Fatal("credential in browser view", err)
			}
			if err = s.Store.Read(func(tx *Tx) error {
				if strings.Contains(string(tx.raw(guildRun, sent.JobID)), token) {
					t.Fatal("raw chat token persisted")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			lookup := func(query string) string {
				t.Helper()
				result, err := s.GuildChatMCP(token, true, query, "")
				if err != nil {
					t.Fatal(err)
				}
				return string(mustJSON(result))
			}
			if list := lookup(""); !strings.Contains(list, visible.Name) || strings.Contains(list, hidden.Name) {
				t.Fatal("incorrect project visibility")
			}
			// The new item didn't exist at claim. The call must see it, then
			// stop returning it when the administrator changes this member's grant.
			issue := rec(t, s, visible, "Created after claim", 1)
			if !strings.Contains(lookup(visible.Name), issue.Title) {
				t.Fatal("missing fresh evidence")
			}
			policy.Grants = nil
			savePolicy(t, s, policy)
			if strings.Contains(lookup(visible.Name), issue.Title) || strings.Contains(lookup(""), visible.Name) {
				t.Fatal("stale authorization")
			}
			if err = s.GuildEvent(member.ID, "worker", codex.Event{Type: "result", ID: sent.JobID, Lease: claim["lease"].(string), Text: "Done"}); err != nil {
				t.Fatal(err)
			}
			if _, err = s.GuildChatMCP(token, false, "", ""); StatusOf(err) != 403 {
				t.Fatal("token usable after completion")
			}
		})
	}
}

func TestDawnChatMCPLeaseIsolation(t *testing.T) {
	s, _ := queueFixture(t, false)
	s.TenantID = "alpha"
	sent, err := s.GuildChat(admin, GuildAction{Text: "Help"})
	if err != nil {
		t.Fatal(err)
	}
	next := func() string {
		t.Helper()
		job, err := s.GuildClaimWithOptions(admin.ID, "worker", "byos", GuildClaimOptions{ChatMCP: true, Parallelism: 2})
		token, _ := job["chatMcpToken"].(string)
		if err != nil || job["id"] != sent.JobID || token == "" {
			t.Fatal("missing chat claim", err)
		}
		return token
	}
	rejected := func(token string) {
		t.Helper()
		if result, e := s.GuildChatMCP(token, true, "", ""); StatusOf(e) != 403 || result != nil {
			t.Fatal("invalid capability accepted")
		}
	}
	token := next()
	rejected("worker")
	rejected(strings.Replace(token, ".alpha.", ".beta.", 1))
	rejected(strings.Replace(token, sent.JobID, ID(), 1))
	rejected(token[:len(token)-64] + Secret())
	for _, action := range []string{"cancel", "retry"} {
		if _, err = s.GuildAction(admin, "job", GuildAction{Action: action, ID: sent.JobID}); err != nil {
			t.Fatal(err)
		}
		rejected(token)
	}
	fresh := next()
	rejected(token)
	if _, err = s.GuildChatMCP(fresh, false, "", ""); err != nil {
		t.Fatal("new lease not usable", err)
	}
	for _, field := range []string{"until", "deadline", "lease"} {
		if err = s.Store.Write(admin, func(tx *Tx) error {
			j, e := get[GuildJob](tx, guildRun, sent.JobID)
			if e != nil {
				return e
			}
			now := time.Now().Unix()
			j.Until, j.Deadline = now+45, now+920
			switch field {
			case "until":
				j.Until = now
			case "deadline":
				j.Deadline = now
			case "lease":
				j.Lease = Secret()
			}
			return tx.put(guildRun, j)
		}); err != nil {
			t.Fatal(err)
		}
		rejected(fresh)
	}
}

func TestDawnChatMCPNegotiation(t *testing.T) {
	for _, scenario := range []string{"legacy", "scoped", "task"} {
		t.Run(scenario, func(t *testing.T) {
			s, _ := queueFixture(t, true)
			if scenario != "task" {
				p := admin
				if scenario == "scoped" {
					p.TokenScope = "read"
				}
				if _, err := s.GuildChat(p, GuildAction{Text: "Hello"}); err != nil {
					t.Fatal(err)
				}
			}
			job, err := s.GuildClaimWithOptions(admin.ID, "worker", "byos", GuildClaimOptions{ChatMCP: scenario != "legacy"})
			if err != nil || job == nil || job["chatMcpToken"] != nil {
				t.Fatal("unexpected chat capability", err)
			}
		})
	}
}
