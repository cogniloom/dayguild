package core

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func memberNotices(t *testing.T, s *Service, p Principal) []GuildNotice {
	t.Helper()
	v, err := s.GuildView(p)
	if err != nil {
		t.Fatal(err)
	}
	return v["notifications"].([]GuildNotice)
}

func TestGuildNoticeTaskReceipt(t *testing.T) {
	s, r := hiringFixture(t, false)
	claim := claimQueueTask(t, s)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		j, err := get[GuildJob](tx, guildRun, claim["id"].(string))
		if err != nil {
			return err
		}
		return j.apply(tx, admin, "complete", "", "Updated festival dates. CI receipt private\nMore technical details", true)
	}); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		notices := memberNotices(t, s, admin)
		if len(notices) != 1 {
			t.Fatalf("expected one receipt, got %v", notices)
		}
		n := notices[0]
		if !n.Read || n.State != "done" || n.TaskTitle != r.Title || n.RecordID != r.ID || n.Key != r.Key || n.ProjectID != r.BaseID ||
			n.ProjectName == "" || n.AgentName != "writer" || n.Body != "Updated festival dates." || n.ActionJobID != "" {
			t.Fatalf("invalid task receipt: %+v", n)
		}
		if delivery, err := s.NextNotice(); err != nil || delivery != nil {
			t.Fatal("sent a routine receipt", delivery, err)
		}
	}
	check()
	if err := s.Store.Write(admin, func(tx *Tx) error {
		for _, raw := range all[guildInbox](tx, guildNotification) {
			if !raw.Read || raw.Delivery >= 0 || strings.Contains(string(mustJSON(raw)), "festival") {
				t.Fatal("stored the report or scheduled external delivery")
			}
			// A historical unread receipt with an intact job binding remains
			// a quiet in-app result. Unlinked messages cannot be attributed.
			raw.Read, raw.Delivery = false, 0
			if err := tx.put(guildNotification, raw); err != nil {
				return err
			}
		}
		chat := newGuildJob(admin.ID, "chat")
		if err := chat.finish(tx, "done", "Private chat response"); err != nil {
			return err
		}
		if len(all[guildInbox](tx, guildNotification)) != 1 {
			t.Fatal("generated another alert for a normal chat reply")
		}
		if err := tx.put(guildNotification, &guildInbox{Recipient: admin.ID, JobID: chat.ID, JobVersion: chat.Version, GuildNotice: GuildNotice{Title: doneNotice}}); err != nil {
			return err
		}
		return tx.notice(admin.ID, r.BaseID, doneNotice, "Open Dayguild to view the result.")
	}); err != nil {
		t.Fatal(err)
	}
	check()
	token := admin
	token.TokenScope = "admin"
	if len(memberNotices(t, s, token)) != 0 || len(memberNotices(t, s, Principal{ID: "other", Role: "admin"})) != 0 {
		t.Fatal("leaked a private receipt")
	}
	setGuildPause(t, s, r.BaseID, true)
	if len(memberNotices(t, s, admin)) != 0 {
		t.Fatal("paused project surfaced")
	}
	setGuildPause(t, s, r.BaseID, false)
	check()
	if err := s.Store.Write(admin, func(tx *Tx) error {
		edited, err := get[Record](tx, "record", r.ID)
		if err != nil {
			return err
		}
		edited.Title = "Different task"
		return tx.put("record", edited)
	}); err != nil {
		t.Fatal(err)
	}
	if len(memberNotices(t, s, admin)) != 0 {
		t.Fatal("reattributed an old report to an edited issue")
	}
}

func TestGuildNoticePrioritizesQuestionsAndReadState(t *testing.T) {
	s, r, answer := blockedDecisionFixture(t)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		for i := range 110 {
			rec := &Record{BaseID: r.BaseID, Key: fmt.Sprintf("T-%03d", i), Title: "Completed item", Kind: "task", Status: "backlog", Assignees: []string{"writer"}}
			if err := tx.put("record", rec); err != nil {
				return err
			}
			j := assignmentJob(admin.ID, rec, "writer")
			rec.Status = "done"
			if err := tx.put("record", rec); err != nil {
				return err
			}
			if err := j.finish(tx, "done", "Updated dates"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, read := range []bool{false, true} {
		notices := memberNotices(t, s, admin)
		if len(notices) != 100 || notices[0].State != "question" || notices[0].Read != read || notices[0].ActionJobID != answer.ID ||
			notices[0].RecordID != r.ID || notices[0].Body != "Which day?" || !notices[1].Read {
			t.Fatalf("question missing or stale, count %d", len(notices))
		}
		if err := s.GuildPreference(admin, "read", notices[0].ID, false, GuildPush{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.GuildAnswerDecision(admin, answer); err != nil {
		t.Fatal(err)
	}
	if got := memberNotices(t, s, admin); len(got) != 100 || got[0].State != "done" {
		t.Fatal("answered question still visible")
	}
}

func TestGuildNoticeAssignmentAccess(t *testing.T) {
	s, b, _, member, policy := accessFixture(t)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		if err := tx.put(guildDraft, &GuildDraft{Meta: Meta{ID: "first"}, Done: true}); err != nil {
			return err
		}
		return tx.put("resource", &Resource{Meta: Meta{ID: "person"}, Kind: "person", Name: "Member", UserID: member.ID})
	}); err != nil {
		t.Fatal(err)
	}
	s.Store.guild = &GuildLimits{Projects: 5, Portfolios: 1, Guests: 3}
	r := call(t, s, "records.save", Record{BaseID: b.ID, Title: "Prepare report", Kind: "task", Status: "backlog", Priority: "normal", Assignees: []string{"person"}}).(*Record)
	n := memberNotices(t, s, member)
	if len(n) != 1 || n[0].State != "assigned" || n[0].Read || n[0].RecordID != r.ID || n[0].TaskTitle != r.Title || len(memberNotices(t, s, admin)) != 0 {
		t.Fatalf("missing private assignment: %v", n)
	}
	if err := s.GuildPreference(member, "preferences", "", true, GuildPush{}); err != nil {
		t.Fatal(err)
	}
	policy.Rules = []AccessRule{{ID: "restricted", Name: "Restricted", UserID: member.ID, RecordID: r.ID, Effect: "deny", Actions: []string{"records.read"}}}
	policy = savePolicy(t, s, policy)
	if next, err := s.NextNotice(); err != nil || next != nil || len(memberNotices(t, s, member)) != 0 {
		t.Fatal("assignment exposed after losing access", err)
	}
	policy.Rules = nil
	savePolicy(t, s, policy)
	r.Assignees = nil
	call(t, s, "records.save", r)
	if next, err := s.NextNotice(); err != nil || next != nil || len(memberNotices(t, s, member)) != 0 {
		t.Fatal("assignment exposed after reassignment", err)
	}
}

func TestGuildNoticeInterrupted(t *testing.T) {
	for _, kind := range []string{"task", "chat"} {
		s, _ := hiringFixture(t, false)
		j := newGuildJob(admin.ID, "chat")
		if kind == "task" {
			claimQueueTask(t, s)
			j = queueJob(t, s, "writer")
		}
		if err := s.Store.Write(admin, func(tx *Tx) error {
			return j.finish(tx, "failed", "internal technical trace")
		}); err != nil {
			t.Fatal(err)
		}
		items := memberNotices(t, s, admin)
		if len(items) != 1 || items[0].Read || items[0].ActionJobID != j.ID || (items[0].State == "chat") != (kind == "chat") || strings.Contains(items[0].Body, "technical") {
			t.Fatalf("interrupted %s did not lead to the right job: %v", kind, items)
		}
		if err := s.Store.Write(admin, func(tx *Tx) error {
			j.State = "queued"
			return tx.put(guildRun, j)
		}); err != nil {
			t.Fatal(err)
		}
		if delivery, err := s.NextNotice(); err != nil || delivery != nil || len(memberNotices(t, s, admin)) != 0 {
			t.Fatal("stale failure survived a retry", err)
		}
	}
}

func TestGuildNoticePreview(t *testing.T) {
	for _, input := range []string{"Done.", "API key: private", "Checked /home/USER/report", "CI receipt and image digest", "https://example.test/result"} {
		if noticePreview(input, "fallback") != "fallback" {
			t.Fatal("expected a safe fallback")
		}
	}
	got := noticePreview("Updated "+strings.Repeat("日", 200), "")
	if !utf8.ValidString(got) || utf8.RuneCountInString(got) != 160 || !strings.HasSuffix(got, "…") {
		t.Fatal("incorrect bounded preview")
	}
}
