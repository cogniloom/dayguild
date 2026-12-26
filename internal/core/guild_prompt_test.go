package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestGuildReasoningUsesModelDefaultUnlessOverridden(t *testing.T) {
	a := GuildPrivate{Config: GuildConfig{Models: []GuildModel{
		{ID: "first", IsDefault: true, DefaultEffort: "high", Efforts: []string{"high", "low", "minimal"}},
		{ID: "second", DefaultEffort: "high", Efforts: []string{"high", "medium"}},
		{ID: "third", DefaultEffort: "low", Efforts: []string{"none", "low"}},
	}}}
	check := func(model, effort, want string) {
		t.Helper()
		_, v, _, e := a.resolve("writer", model, effort)
		if e != nil || v != want {
			t.Fatalf("resolved %q want %q: %v", v, want, e)
		}
	}
	check("", "", "high")
	check("second", "", "high")
	check("third", "", "low")
	check("third", "none", "none")
	a.Config.Effort = "minimal"
	check("", "", "minimal")
	a.Profiles = []GuildProfile{{ResourceID: "writer", Effort: "low"}}
	check("", "", "low")
	check("", "high", "high")
	if _, _, _, e := a.resolve("writer", "second", "minimal"); e == nil {
		t.Fatal("unavailable choice silently replaced")
	}
}

func TestGuildReasoningClaimKeepsAccountInheritance(t *testing.T) {
	s, _ := queueFixture(t, true)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		a := tx.personal(admin.ID)
		a.Config.Models = []GuildModel{{ID: "demo", IsDefault: true, DefaultEffort: "high", Efforts: []string{"none", "low", "high"}}}
		return tx.put(guildPrivate, a)
	}); err != nil {
		t.Fatal(err)
	}
	claim := claimQueueTask(t, s)
	if claim["model"] != "demo" || claim["effort"] != "high" {
		t.Fatal("automatic assignment changed the runner's default reasoning")
	}
	if err := s.Store.Read(func(tx *Tx) error {
		a := tx.personal(admin.ID)
		if a.Config.Effort != "" || len(a.Profiles) != 0 {
			t.Fatal("claim persisted resolved reasoning as an explicit preference")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestGuildShortHandoff(t *testing.T) {
	s, _ := queueFixture(t, true)
	submitQueueResult(t, s, "handoff", "@1")
	next := claimQueueTask(t, s)
	if queueJob(t, s, "writer").HandoffID != "reviewer" || queueJob(t, s, "reviewer").ID != next["id"] {
		t.Fatal("wrong handoff")
	}
	if strings.Contains(next["prompt"].(string), "authorizedRecipients") {
		t.Fatal("offered a handoff cycle")
	}
}

func TestGuildHandoffRechecksRecipient(t *testing.T) {
	s, _ := queueFixture(t, true)
	claim := claimQueueTask(t, s)
	err := s.Store.Write(admin, func(tx *Tx) error {
		r, e := get[Resource](tx, "resource", "reviewer")
		if e != nil {
			return e
		}
		r.Archived = true
		if e = tx.put("resource", r); e != nil {
			return e
		}
		j, e := get[GuildJob](tx, guildRun, claim["id"].(string))
		if e != nil {
			return e
		}
		return j.apply(tx, admin, "handoff", "@1", "Draft ready", false)
	})
	if err != nil {
		t.Fatal(err)
	}
	if j := queueJob(t, s, "writer"); j.State != "blocked" || j.HandoffID != "" {
		t.Fatal("archived recipient must be rejected")
	}
}

func TestGuildTaskResumeAndCheckpoint(t *testing.T) {
	s, r := queueFixture(t, true)
	r.Description = strings.Repeat("Important context. ", 120)
	call(t, s, "records.save", r)
	if err := s.SetGuildMemory(admin, &GuildMemory{Topic: "dates", Body: "Private schedule"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		job := claimQueueTask(t, s)
		prompt := job["prompt"].(string)
		if i == 0 {
			var data struct {
				Task                 Record
				AuthorizedRecipients map[string]string
			}
			if json.Unmarshal([]byte(prompt), &data) != nil || data.Task.Description != r.Description || data.AuthorizedRecipients["@1"] != "reviewer" || strings.Count(prompt, "Private schedule") != 1 || strings.Contains(prompt, "createdAt") {
				t.Fatal("missing or redundant context")
			}
		} else if job["threadId"] != "example" || len(prompt) > 200 || !strings.Contains(prompt, queueResult) {
			t.Fatal("replayed full task on resume")
		}
		if err := s.Store.Write(admin, func(tx *Tx) error {
			j, e := get[GuildJob](tx, guildRun, job["id"].(string))
			if e != nil {
				return e
			}
			j.ThreadID = "example"
			return j.apply(tx, admin, "continue", "", queueResult, false)
		}); err != nil {
			t.Fatal(err)
		}
	}
	if j := queueJob(t, s, "writer"); j.State != "blocked" || j.Turns != 2 || !strings.Contains(j.Text, queueResult) {
		t.Fatal("repeated checkpoint was not stopped")
	}
}

func TestGuildStatelessContext(t *testing.T) {
	s, r := queueFixture(t, true)
	if e := s.Store.Read(func(tx *Tx) error {
		a := tx.personal(admin.ID)
		a.Config.Mode = "byok"
		a.MemoryNote = &GuildMemory{Body: "Selected context"}
		j := assignmentJob(admin.ID, r, "writer")
		j.Turns, j.ThreadID, j.LastCheckpoint, j.Text = 1, "old", "prior", "checkpoint"
		prompt, _, _ := tx.guildPrompt(admin, a, j, nil)
		for _, want := range []string{r.Title, "Selected context", "checkpoint"} {
			if !strings.Contains(prompt, want) {
				t.Errorf("missing %s", want)
			}
		}
		old := &GuildJob{Kind: "chat", Owner: admin.ID, State: "done", Input: "too old", Text: strings.Repeat("Z", 18000), At: "1"}
		recent := &GuildJob{Kind: "chat", Owner: admin.ID, State: "done", Input: "newest", Text: "Yes", At: "2"}
		other := &GuildJob{Kind: "chat", Owner: "another", State: "done", Input: "private", At: "3"}
		msg := &GuildJob{Kind: "chat", Owner: admin.ID, Input: strings.Repeat("X", 16000)}
		prompt, _, _ = tx.guildPrompt(admin, a, msg, []*GuildJob{recent, old, other})
		if !strings.Contains(prompt, msg.Input) || !strings.Contains(prompt, "newest") || strings.Contains(prompt, "too old") || strings.Contains(prompt, "private") || !strings.Contains(prompt, "earlierMessagesOmitted") {
			t.Fatal("incorrect history selection")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}
