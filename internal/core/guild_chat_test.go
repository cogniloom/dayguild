package core

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
)

func TestDawnProjectCommand(t *testing.T) {
	for _, c := range []struct{ input, name, description string }{
		{"New project. Festival timetable. Offline support. Name: Orbit", "Orbit", "Festival timetable. Offline support."},
		{"New project\nName: Canyon", "Canyon", ""},
		{"Create a project called Atlas", "Atlas", ""},
		{"Could you please create a new project named “Blue Sky”?", "Blue Sky", ""},
		{"Dawn, create project Foobar.", "Foobar", ""},
		{"Please set up a project: Blue Sky", "Blue Sky", ""},
		{"Create a project plan for Q1", "", ""},
		{"New project ideas for the launch", "", ""},
		{"Do not create a project called X", "", ""},
		{"How do I create a project named X?", "", ""},
		{"Summarize this:\nCreate a project called X", "", ""},
	} {
		name, desc, err := projectCommand(c.input)
		if err != nil || name != c.name || desc != c.description {
			t.Errorf("%q => %q, %q, %v", c.input, name, desc, err)
		}
	}
	for _, input := range []string{"Create a project", "Create a project called", "Create a project called X and delete Y", "New project: " + strings.Repeat("X", 121)} {
		if name, _, err := projectCommand(input); err == nil || name != "" {
			t.Errorf("accepted %q", input)
		}
	}
}

func TestDawnProjectCommitAndRetry(t *testing.T) {
	s, base := setup(t)
	portfolio, err := s.CreateBase(admin, "portfolio", "Portfolio", "PORT", "")
	if err != nil {
		t.Fatal(err)
	}
	s.Store.guild = &GuildLimits{Projects: 2, Portfolios: 1, Guests: 1}
	input := GuildAction{Text: "New project. Mobile only. Name: Portable"}
	var wg sync.WaitGroup
	ids := make(chan string, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, e := s.GuildChat(admin, input)
			if e != nil || r.JobID == "" || r.ProjectID == "" {
				t.Errorf("no receipt: %v", e)
				return
			}
			ids <- r.ProjectID
		}()
	}
	wg.Wait()
	close(ids)
	var id string
	for x := range ids {
		if id != "" && id != x {
			t.Fatal("duplicate project")
		}
		id = x
	}
	again, e := s.GuildChat(admin, GuildAction{Text: "Create project named PORTABLE"})
	if e != nil || again.ProjectID != id {
		t.Fatal("case insensitive retry failed", e)
	}
	if _, e = s.GuildChat(admin, GuildAction{Text: "New project: Extra"}); StatusOf(e) != 409 {
		t.Fatal("limit was not enforced", e)
	}
	if e = s.Store.Read(func(tx *Tx) error {
		b, e := get[Base](tx, "base", id)
		if e != nil {
			return e
		}
		if b.ParentID != portfolio.ID || b.Prefix != "PORT2" || b.Description != "Mobile only." || b.Currency != base.Currency {
			return fmt.Errorf("incorrect project: %+v", b)
		}
		if len(all[Base](tx, "base")) != 3 || len(all[GuildJob](tx, guildRun)) != 9 {
			return fmt.Errorf("unexpected project or receipt count")
		}
		n := 0
		for _, v := range all[View](tx, "view") {
			if v.BaseID == id {
				n++
			}
		}
		if n != 6 {
			return fmt.Errorf("views: %d", n)
		}
		for _, j := range all[GuildJob](tx, guildRun) {
			if j.ProjectID != id || j.State != "done" || j.Turns != 0 || j.Owner != admin.ID {
				return fmt.Errorf("incorrect receipt")
			}
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}

func TestDawnProjectPermissionsAreAtomic(t *testing.T) {
	s, _ := setup(t)
	p := admin
	p.TokenScope = "read"
	if _, e := s.GuildChat(p, GuildAction{Text: "New project: Blocked"}); StatusOf(e) != 403 {
		t.Fatalf("read-only token: %v", e)
	}
	iam := defaultAccess()
	iam.Rules = []AccessRule{{ID: "deny-views", Name: "No views", Effect: "deny", UserID: admin.ID, Actions: []string{"views.write"}}}
	savePolicy(t, s, iam)
	if _, e := s.GuildChat(admin, GuildAction{Text: "Create a project called Blocked"}); StatusOf(e) != 403 {
		t.Fatalf("denied views: %v", e)
	}
	if e := s.Store.Read(func(tx *Tx) error {
		if len(all[Base](tx, "base")) != 1 || len(all[GuildJob](tx, guildRun)) != 0 || len(all[View](tx, "view")) != 6 {
			return fmt.Errorf("partial write")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}

func TestDawnBusyHistory(t *testing.T) {
	s, b := setup(t)
	r := rec(t, s, b, "Real issue", 1)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		if err := tx.put(guildDraft, &GuildDraft{Meta: Meta{ID: "first"}, Done: true}); err != nil {
			return err
		}
		if err := tx.put(guildPrivate, &GuildPrivate{Meta: Meta{ID: admin.ID}, Config: GuildConfig{Paired: true, Connected: true, Mode: "byos"}, WorkerHash: HashToken("worker")}); err != nil {
			return err
		}
		old := newGuildJob(admin.ID, "chat")
		old.Input = "original chat"
		old.State = "done"
		if err := tx.put(guildRun, old); err != nil {
			return err
		}
		for i := 0; i < 150; i++ {
			j := assignmentJob(admin.ID, r, "agent")
			if i >= 35 {
				j.State = "blocked"
			}
			if err := tx.put(guildRun, j); err != nil {
				return err
			}
		}
		hidden := newGuildJob("other", "chat")
		hidden.Input = "private chat"
		return tx.put(guildRun, hidden)
	}); err != nil {
		t.Fatal(err)
	}
	res, err := s.GuildChat(admin, GuildAction{Text: "What is next?"})
	if err != nil {
		t.Fatal(err)
	}
	view, err := s.GuildView(admin)
	if err != nil {
		t.Fatal(err)
	}
	var jobs []struct {
		ID, Input, State, Kind string
		QueuePosition          int
	}
	if err = json.Unmarshal(mustJSON(view["jobs"]), &jobs); err != nil {
		t.Fatal(err)
	}
	found, first, queued := false, false, 0
	for _, j := range jobs {
		if j.Input == "private chat" {
			t.Fatal("other member's request exposed")
		}
		if j.Input == "original chat" {
			found = true
		}
		if j.ID == res.JobID && j.QueuePosition == 1 {
			first = true
		}
		if j.Kind == "task" && j.State == "queued" {
			queued++
		}
	}
	counts := view["jobCounts"].(map[string]map[string]int)
	if !found || !first || queued != 35 || counts["task"]["blocked"] != 115 || counts["chat"]["queued"] != 1 {
		t.Fatalf("missing work: %v %v %d %v", found, first, queued, counts)
	}
	job, err := s.GuildClaim(admin.ID, "worker", "byos")
	if err != nil || job["id"] != res.JobID {
		t.Fatalf("claim order disagrees with display: %v", err)
	}
}
