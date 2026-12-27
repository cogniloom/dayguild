package core

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestDawnSelectedChatWindow(t *testing.T) {
	s, _ := setup(t)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		if err := tx.put(guildDraft, &GuildDraft{Meta: Meta{ID: "first"}, Done: true}); err != nil {
			return err
		}
		a := tx.personal(admin.ID)
		a.Config = GuildConfig{Paired: true, Connected: true, Mode: "byos"}
		// Pre-upgrade personal chats only had a ChatThread pointer.
		a.ChatThread = "runner-old"
		a.Conversations = []guildConversation{{ID: "old", RunnerID: "runner-old"}, {ID: "new", RunnerID: "runner-new"}}
		if err := tx.put(guildPrivate, a); err != nil {
			return err
		}
		for _, id := range []string{"old", "new"} {
			for i := range 60 {
				j := newGuildJob(admin.ID, "chat")
				j.ConversationID, j.State, j.Input = id, "done", fmt.Sprint(i)
				if err := tx.put(guildRun, j); err != nil {
					return err
				}
			}
		}
		// Unthreaded API chat history from older releases remains readable.
		legacy := newGuildJob(admin.ID, "chat")
		legacy.Input, legacy.State = "legacy", "done"
		return tx.put(guildRun, legacy)
	}); err != nil {
		t.Fatal(err)
	}
	view, err := s.GuildView(admin)
	if err != nil {
		t.Fatal(err)
	}
	var jobs []struct{ ConversationID, Input string }
	if err = json.Unmarshal(mustJSON(view["jobs"]), &jobs); err != nil {
		t.Fatal(err)
	}
	old, legacy := 0, false
	for _, job := range jobs {
		if job.Input == "legacy" {
			legacy = true
		}
		if job.ConversationID == "old" {
			if job.Input != fmt.Sprint(59-old) {
				t.Fatal("unexpected message order")
			}
			old++
		}
	}
	if old != 50 || !legacy {
		t.Fatalf("missing selected or legacy messages: %d %v", old, legacy)
	}
}

func TestDawnChatChangedBeforeClaim(t *testing.T) {
	s, _ := queueFixture(t, false)
	accepted, err := s.GuildChat(admin, GuildAction{Text: "Conversation A"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetGuildMemory(admin, &GuildMemory{Body: "New context"}); err != nil {
		t.Fatal(err)
	}
	expectEmptyClaim(t, s)
	if err = s.Store.Read(func(tx *Tx) error {
		job, e := get[GuildJob](tx, guildRun, accepted.JobID)
		if e != nil {
			return e
		}
		if job.State != "blocked" || job.Turns != 0 || job.ConversationID == "" {
			t.Fatal("stale send crossed into a new conversation")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.GuildAction(admin, "job", GuildAction{Action: "retry", ID: accepted.JobID}); StatusOf(err) != 409 {
		t.Fatal("retry crossed into a new conversation")
	}
}

func TestDawnReceiptWithoutRunner(t *testing.T) {
	s, _ := setup(t)
	first, err := s.GuildChat(admin, GuildAction{Text: "Create project called Atlas"})
	if err != nil {
		t.Fatal(err)
	}
	expected := ""
	if _, err = s.GuildChat(admin, GuildAction{Text: "Create project called Stale", ConversationID: &expected}); StatusOf(err) != 409 {
		t.Fatal("stale draft accepted")
	}
	if err = s.Store.Read(func(tx *Tx) error {
		a := tx.personal(admin.ID)
		receipt, e := get[GuildJob](tx, guildRun, first.JobID)
		if e != nil {
			return e
		}
		if receipt.ConversationID == "" || receipt.ConversationID != a.activeConversationID() || a.Config.Paired {
			t.Fatal("receipt missing without a runner")
		}
		if strings.Contains(string(mustJSON(a.publicThreads())), "Atlas") {
			t.Fatal("receipt-only title contains project data")
		}
		for _, b := range all[Base](tx, "base") {
			if b.Name == "Stale" {
				t.Fatal("stale draft created a project")
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
