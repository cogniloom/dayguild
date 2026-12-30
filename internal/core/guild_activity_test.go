package core

import (
	"github.com/cogniloom/dayguild/internal/codex"
	"strings"
	"testing"
)

func TestGuildActivityRespectsScopeAndRevocation(t *testing.T) {
	s, b, other, p, iam := accessFixture(t)
	r := rec(t, s, b, "Visible item", 1)
	rec(t, s, other, "Secret item", 3)
	call(t, s, "comments.create", map[string]string{"recordId": r.ID, "body": "Do not include comment contents."})
	before, err := s.GuildActivity(p)
	if err != nil || len(before.Events) != 0 || before.At == "" {
		t.Fatal("missing audit grant", err)
	}
	iam.Roles = append(iam.Roles, AccessRole{ID: "read-events", Name: "Read events", Actions: []string{"audit.read"}})
	iam.Grants = append(iam.Grants, AccessGrant{ID: "events", UserID: p.ID, RoleID: "read-events", BaseID: b.ID})
	iam = savePolicy(t, s, iam)
	feed, err := s.GuildActivity(p)
	if err != nil || len(feed.Events) != 2 || feed.LastProgress != "" {
		t.Fatal("wrong events", err, feed)
	}
	for _, e := range feed.Events {
		if e.BaseID != b.ID || e.RecordID != r.ID || e.Actor == "" || e.At == "" || e.Title != r.Title {
			t.Fatal("wrong event", e)
		}
	}
	if strings.Contains(string(mustJSON(feed)), "comment contents") {
		t.Fatal("comment leaked")
	}
	iam.Grants = iam.Grants[1:]
	savePolicy(t, s, iam)
	after, err := s.GuildActivity(p)
	if err != nil || len(after.Events) != 0 {
		t.Fatal("access did not expire")
	}
}

func TestGuildActivityWorkerEvidence(t *testing.T) {
	s, _ := hiringFixture(t, false)
	j := runnerClaim(t, s, "worker", idleOptions(), "task")
	feed, err := s.GuildActivity(admin)
	if err != nil || feed.LastProgress != "" {
		t.Fatal("a lease is not work", err)
	}
	recoveryEvent(t, s, j, codex.Event{Type: "result", Outcome: "block", Text: "This private observation must not appear.", ThreadID: "example", TurnID: "checked", Activity: &codex.Activity{Status: "completed", Items: []codex.ActivityItem{{ID: "probe", Type: "commandExecution", Label: "private label", Status: "completed"}}}})
	feed, err = s.GuildActivity(admin)
	if err != nil || feed.LastProgress == "" || strings.Contains(string(mustJSON(feed)), "private") {
		t.Fatal("missing or private activity", err, feed)
	}
	seen := map[string]bool{}
	kinds := map[string]int{}
	for _, event := range feed.Events {
		if seen[event.ID] {
			t.Fatal("duplicate event")
		}
		seen[event.ID] = true
		kinds[event.Kind]++
	}
	if kinds["work"] != 1 || kinds["assignment"] != 1 {
		t.Fatal(kinds)
	}
}

func TestDawnProjectDecisionOfflineAndEvidence(t *testing.T) {
	s, r := queueFixture(t, true)
	run := queueJob(t, s, "writer")
	chat := newGuildJob(admin.ID, "chat")
	chat.AgentMCP = true
	check := func(want string, tools int) {
		t.Helper()
		if err := s.Store.Write(admin, func(tx *Tx) error { return tx.put(guildRun, run) }); err != nil {
			t.Fatal(err)
		}
		if err := s.Store.Read(func(tx *Tx) error {
			val, err := tx.dawnLookup(admin, chat, "TST", r.Key)
			if err != nil {
				return err
			}
			row := val.(dawnLookupResult).Projects[0].Sample[0]
			if row.MemberRunNeeds != want || row.MemberToolsCompleted != tools || strings.Contains(string(mustJSON(row)), "private log") {
				t.Fatal("wrong evidence", row)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	run.Workspace = &workspaceAffinity{ProjectID: r.BaseID}
	run.InstallationID = "paired"
	run.State = "queued"
	if err := s.Store.Write(admin, func(tx *Tx) error {
		a := tx.personal(admin.ID)
		a.Seen = 0
		for i := range a.Runners {
			a.Runners[i].Seen = 0
		}
		return tx.put(guildPrivate, a)
	}); err != nil {
		t.Fatal(err)
	}
	check("offline", 0)
	run.State = "running"
	run.Question = &codex.Question{RequestID: "request"}
	check("decision", 0)
	run.State, run.Question = "failed", nil
	run.Activity = &codex.Activity{Status: "completed", Items: []codex.ActivityItem{{ID: "one", Type: "commandExecution", Label: "private log", Status: "completed"}, {ID: "two", Type: "commandExecution", Status: "failed"}}}
	check("check outcome", 1)
}
