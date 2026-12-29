package core

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

func correctionMember(t *testing.T, s *Service, id string) Principal {
	t.Helper()
	var u *User
	if err := s.Store.Read(func(tx *Tx) error {
		var err error
		u, err = get[User](tx, "user", id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	token, _, err := s.NewBrowserSession(u, "corrections test")
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := s.BrowserIdentity(token)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func correctionFixture(t *testing.T) (*Service, Principal, *Record, GuildAction) {
	t.Helper()
	s, r := hiringFixture(t, false)
	p := correctionMember(t, s, admin.ID)
	author := claimAutonomous(t, s)
	completeAutonomous(t, s, author, "complete", "Published schedule")
	qa := claimAutonomous(t, s)
	completeAutonomous(t, s, qa, "complete", "Checked all dates")
	view, err := s.GuildView(p)
	if err != nil {
		t.Fatal(err)
	}
	var jobs []struct {
		ID                     string
		CanCorrect             bool
		Version, RecordVersion int64
	}
	if err = json.Unmarshal(mustJSON(view["jobs"]), &jobs); err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 2 || !jobs[0].CanCorrect || jobs[1].CanCorrect || jobs[0].ID != qa["id"] || jobs[0].RecordVersion != r.Version+1 {
		t.Fatalf("incorrect versioned correction controls: %+v", jobs)
	}
	return s, p, r, GuildAction{Action: "correct", ID: jobs[0].ID, Version: jobs[0].Version, RecordVersion: jobs[0].RecordVersion, Text: "Missing Thursday. Check every weekday after reload."}
}

func TestGuildCorrectionReopensAndLearns(t *testing.T) {
	s, p, r, request := correctionFixture(t)
	if _, err := s.GuildAction(p, "job", request); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GuildAction(p, "job", request); StatusOf(err) != 409 {
		t.Fatal("duplicate correction accepted", err)
	}
	row := detail(t, s, r.ID)
	if row.Status != "active" || row.Progress != 0 || row.Version != request.RecordVersion+1 || strings.Contains(string(mustJSON(row)), request.Text) {
		t.Fatal("expected a reopened task without private text")
	}
	if err := s.Store.Read(func(tx *Tx) error {
		if strings.Contains(string(mustJSON(all[Comment](tx, "comment"))), request.Text) || len(all[GuildJob](tx, guildRun)) != 3 {
			t.Fatal("private feedback published or incorrect run count")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	author := claimAutonomous(t, s)
	if author["threadId"] != "" || author["id"] == request.ID || author["reviewOnly"] != nil ||
		!strings.Contains(author["prompt"].(string), "Published schedule") ||
		!strings.Contains(author["prompt"].(string), request.Text) || !strings.Contains(author["instructions"].(string), "regression check") {
		t.Fatal("missing fresh correction", author)
	}
	completeAutonomous(t, s, author, "complete", "Restored Thursday")
	qa := claimAutonomous(t, s)
	if qa["reviewOnly"] != true || !strings.Contains(qa["prompt"].(string), request.Text) {
		t.Fatal("reviewer missing correction", qa)
	}
	completeAutonomous(t, s, qa, "complete", "Verified all days after reload")
	if detail(t, s, r.ID).Status != "done" || claimAutonomous(t, s) != nil {
		t.Fatal("correction did not complete exactly once")
	}
	parallelProject(t, s, "NEW")
	other := claimAutonomous(t, s)
	if strings.Contains(other["prompt"].(string), request.Text) {
		t.Fatal("lesson leaked to other project")
	}
	parallelTask(t, s, r.BaseID)
	next := claimAutonomous(t, s)
	if !strings.Contains(next["prompt"].(string), request.Text) || strings.Contains(next["prompt"].(string), request.ID) || strings.Contains(next["prompt"].(string), "Published schedule") {
		t.Fatal("missing future guidance or leaked receipt identifier")
	}
	view, err := s.GuildView(p)
	if err != nil {
		t.Fatal(err)
	}
	lessons := view["lessons"].([]visibleLesson)
	if len(lessons) != 1 || lessons[0].ID != request.ID || lessons[0].Text != request.Text || lessons[0].ProjectID != r.BaseID || lessons[0].Key != r.Key {
		t.Fatal("wrong lesson", lessons)
	}
	if err := s.GuildEvent(admin.ID, "worker", codex.Event{Type: "result", ID: next["id"].(string), Lease: next["lease"].(string), ThreadID: "old-context", Outcome: "continue", Text: "Verifying the week"}); err != nil {
		t.Fatal(err)
	}
	forget := GuildAction{Action: "forget", ID: lessons[0].ID, Version: lessons[0].Version + 1}
	if _, err := s.GuildAction(p, "job", forget); StatusOf(err) != 409 {
		t.Fatal("stale forget accepted", err)
	}
	forget.Version--
	if _, err := s.GuildAction(p, "job", forget); err != nil {
		t.Fatal(err)
	}
	after := claimAutonomous(t, s)
	if after["id"] != next["id"] || after["threadId"] != "" || strings.Contains(after["prompt"].(string), request.Text) {
		t.Fatal("resumed a thread with forgotten guidance", after)
	}
}

func TestGuildCorrectionBoundaries(t *testing.T) {
	s, p, r, request := correctionFixture(t)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		return tx.put("user", &User{Meta: Meta{ID: "other"}, Role: "editor"})
	}); err != nil {
		t.Fatal(err)
	}
	other := correctionMember(t, s, "other")
	for _, reason := range []string{"foreign", "no session", "token", "stale job", "stale record", "empty", "large", "paused", "edited"} {
		t.Run(reason, func(t *testing.T) {
			actor, action := p, request
			switch reason {
			case "foreign":
				actor = other
			case "no session":
				actor.SessionID = ""
			case "token":
				actor.TokenScope = "write"
			case "stale job":
				action.Version++
			case "stale record":
				action.RecordVersion++
			case "empty":
				action.Text = " "
			case "large":
				action.Text = strings.Repeat("ü", 1001)
			case "paused":
				setGuildPause(t, s, r.BaseID, true)
				defer setGuildPause(t, s, r.BaseID, false)
			case "edited":
				current := detail(t, s, r.ID).Record
				current.Title = "Changed task"
				action.RecordVersion = call(t, s, "records.save", current).(*Record).Version
			}
			if _, err := s.GuildAction(actor, "job", action); err == nil {
				t.Fatal("accepted invalid correction")
			}
			if err := s.Store.Read(func(tx *Tx) error {
				if len(tx.personal(p.ID).Lessons) != 0 || len(all[GuildJob](tx, guildRun)) != 2 {
					t.Fatal("created lesson or follow-up despite error")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestGuildCorrectionPrivateProjection(t *testing.T) {
	s, p, r, request := correctionFixture(t)
	if _, err := s.GuildAction(p, "job", request); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Write(admin, func(tx *Tx) error {
		return tx.put("user", &User{Meta: Meta{ID: "other"}, Role: "editor"})
	}); err != nil {
		t.Fatal(err)
	}
	other := correctionMember(t, s, "other")
	if _, err := s.GuildAction(other, "job", GuildAction{Action: "forget", ID: request.ID, Version: request.Version}); err == nil {
		t.Fatal("foreign member deleted lesson")
	}
	noLesson := func(actor Principal) {
		t.Helper()
		view, err := s.GuildView(actor)
		if err != nil || strings.Contains(string(mustJSON(view)), request.Text) {
			t.Fatal("private lesson leaked", err)
		}
	}
	noLesson(other)
	scoped := p
	scoped.TokenScope = "read"
	noLesson(scoped)
	setGuildPause(t, s, r.BaseID, true)
	noLesson(p)
	setGuildPause(t, s, r.BaseID, false)
	if err := s.Store.Read(func(tx *Tx) error {
		a := tx.personal(p.ID)
		if len(tx.projectLessons(scoped, a, r)) > 0 || len(tx.projectLessons(other, a, r)) > 0 || len(tx.projectLessons(p, a, r)) != 1 {
			t.Fatal("insufficient prompt isolation")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestGuildCorrectionWithdrawnBeforeClaim(t *testing.T) {
	s, p, _, request := correctionFixture(t)
	if _, err := s.GuildAction(p, "job", request); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GuildAction(p, "job", GuildAction{Action: "forget", ID: request.ID, Version: request.Version}); err != nil {
		t.Fatal(err)
	}
	if claimAutonomous(t, s) != nil || claimAutonomous(t, s) != nil {
		t.Fatal("replayed the original job after feedback was withdrawn")
	}
}
