package core

import (
	"fmt"
	"testing"
)

// Seed before enabling the Guild commit hook, as a bulk transfer does.
func TestGuildRecovery(t *testing.T) {
	s, b := setup(t)
	const token = "test-worker"
	err := s.Store.Write(admin, func(tx *Tx) error {
		if err := newTeammate(tx, "writer", "Writer", "Writer"); err != nil {
			return err
		}
		if err := tx.put("resource", &Resource{Meta: Meta{ID: "person"}, Kind: "person"}); err != nil {
			return err
		}
		if err := tx.put("user", &User{Meta: Meta{ID: "member"}, Role: "editor"}); err != nil {
			return err
		}
		for _, id := range []string{"member", "admin"} {
			if err := tx.put(guildPrivate, &GuildPrivate{Meta: Meta{ID: id}, WorkerHash: HashToken(token), Config: GuildConfig{Paired: true, Connected: true, Background: true, Mode: "byos"}}); err != nil {
				return err
			}
		}
		for i := 0; i < 21; i++ {
			r := &Record{BaseID: b.ID, Key: fmt.Sprintf("T-%02d", i), Kind: "task", Status: "backlog", Assignees: []string{"writer"}}
			switch i {
			case 0:
				r.Assignees = nil
			case 1:
				r.Assignees = []string{"person"}
			case 2:
				r.Archived = true
			case 3:
				r.Status = "done"
			}
			if err := tx.put("record", r); err != nil {
				return err
			}
			if i >= 4 && i <= 10 {
				j := assignmentJob(admin.ID, r, "writer")
				j.State = []string{"uncertain", "cancelled", "failed", "review", "done", "blocked", "blocked"}[i-4]
				j.Text = legacyBackgroundBlock
				if i == 9 {
					j.Turns = 1
				}
				if i == 10 {
					j.TokenID = "revoked"
				}
				if err := tx.put(guildRun, j); err != nil {
					return err
				}
			}
			if i == 11 {
				j := assignmentJob(admin.ID, r, "writer")
				j.State, j.Text = "blocked", legacyBackgroundBlock
				if err := tx.put(guildRun, j); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	s.Store.guild = &GuildLimits{Portfolios: 1, Projects: 5, Guests: 3}
	claim := func(id string) map[string]any {
		t.Helper()
		job, err := s.GuildClaim(id, token, "byos")
		if err != nil {
			t.Fatal(err)
		}
		return job
	}
	if claim("member") != nil {
		t.Fatal("member adopted imported work")
	}
	seen := map[string]bool{}
	for i := 0; i < 10; i++ {
		item := claim("admin")
		if item == nil || claim("admin") != nil {
			t.Fatal("missing or duplicate lease", i)
		}
		if err = s.Store.Write(admin, func(tx *Tx) error {
			j, e := get[GuildJob](tx, guildRun, item["id"].(string))
			if e != nil {
				return e
			}
			r, e := get[Record](tx, "record", j.RecordID)
			if e != nil {
				return e
			}
			if r.Key < "T-11" || seen[r.ID] || j.AgentID != "writer" {
				return fmt.Errorf("unexpected run %s", r.Key)
			}
			seen[r.ID] = true
			return j.finish(tx, "review", "result")
		}); err != nil {
			t.Fatal(err)
		}
	}
	if claim("admin") != nil {
		t.Fatal("replayed work")
	}
}
