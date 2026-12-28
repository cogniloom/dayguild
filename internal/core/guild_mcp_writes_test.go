package core

import (
	"context"
	"strings"
	"testing"
)

func rejectGuildMCPWrite(t *testing.T, s *Service, actor Principal, op string, input any, status int) {
	t.Helper()
	before := s.Store.Revision()
	value, err := s.GuildMCPWrite(context.Background(), actor, op, mustJSON(input))
	if err == nil || StatusOf(err) != status || value != nil || s.Store.Revision() != before {
		t.Fatalf("%s: expected rejection (%d) without a commit, got %v (%v)", op, status, value, err)
	}
}

func TestGuildMCPWriteAssignmentAndReview(t *testing.T) {
	s, task := hiringFixture(t, false)
	s.TenantID = "alpha"
	other, err := s.CreateBase(admin, "project", "Another visible project", "ALT", "")
	if err != nil {
		t.Fatal(err)
	}
	parent := rec(t, s, &Base{Meta: Meta{ID: task.BaseID}}, "Schedule", 0)
	task.ParentID = parent.ID
	task = call(t, s, "records.save", task).(*Record)
	job, token, actor := agentClaim(t, s, "byos")
	if !actor.GuildMCPWritable() || actor.CanWrite() || actor.GuildMCPProfilesAllowed() || actor.AllowsGuildMCPWrite("bases.create") {
		t.Fatal("incorrect assignment permissions")
	}
	// Archiving a parent also archives the live assignment, even though its
	// ID is absent from the request. The entire transaction must roll back.
	rejectGuildMCPWrite(t, s, actor, "records.archive", map[string]any{"id": parent.ID, "version": parent.Version, "archived": true}, 409)
	task.Title = "Changed assignment"
	rejectGuildMCPWrite(t, s, actor, "records.save", task, 409)
	if detail(t, s, parent.ID).Archived || detail(t, s, task.ID).Version != task.Version {
		t.Fatal("a rejected edit changed the assignment")
	}
	if _, err := s.GuildMCPActor(token); err != nil {
		t.Fatal("rejected edit cancelled the lease", err)
	}
	doc := Document{Title: "Draft", Body: strings.Repeat("Private draft", 1024)}
	for _, baseID := range []string{"", other.ID} {
		doc.BaseID = baseID
		rejectGuildMCPWrite(t, s, actor, "documents.save", doc, 403)
	}
	doc.BaseID = task.BaseID
	ctx := context.Background()
	value, err := s.GuildMCPWrite(ctx, actor, "documents.save", mustJSON(doc))
	if err != nil {
		t.Fatal(err)
	}
	receipt := value.(map[string]any)
	saved := call(t, s, "documents.list", nil).([]*Document)
	if len(saved) != 1 || saved[0].Body != doc.Body || receipt["id"] != saved[0].ID || receipt["version"] != saved[0].Version ||
		receipt["replayed"] != false || strings.Contains(string(mustJSON(value)), "Private draft") {
		t.Fatal("missing document or unexpected receipt")
	}
	before := s.Store.Revision()
	value, err = s.GuildMCPWrite(ctx, actor, "documents.save", mustJSON(doc))
	replay, _ := value.(map[string]any)
	if err != nil || replay["replayed"] != true || replay["id"] != saved[0].ID || s.Store.Revision() != before {
		t.Fatal("retry repeated a document save", err)
	}
	completeAutonomous(t, s, job, "complete", "Draft submitted")
	rejectGuildMCPWrite(t, s, actor, "documents.save", doc, 403)
	review, _, qa := agentClaim(t, s, "byos")
	if review["reviewOnly"] != true || qa.GuildMCPWritable() {
		t.Fatal("QA acquired a write grant")
	}
	as(t, s, qa, "documents.list", nil)
	rejectGuildMCPWrite(t, s, qa, "documents.save", doc, 403)
}

func TestGuildMCPWriteChatBoundaries(t *testing.T) {
	s, task := queueFixture(t, true)
	s.TenantID = "alpha"
	if _, err := s.GuildChat(admin, GuildAction{Text: "Save a note"}); err != nil {
		t.Fatal(err)
	}
	_, _, actor := agentClaim(t, s, "byos")
	doc := Document{BaseID: task.BaseID, Title: "Note", Body: "A draft"}
	rejectGuildMCPWrite(t, s, admin, "documents.save", doc, 403)
	foreign := actor
	foreign.TenantID = "other"
	rejectGuildMCPWrite(t, s, foreign, "documents.save", doc, 403)
	nested := RequestInput{RequestID: "forbidden-request", Operation: "documents.save", Arguments: mustJSON(doc)}
	for _, op := range []string{"requests.execute", "jobs.enqueue", "iam.save", "resources.save", "tokens.create", "runs.approve", "github.action"} {
		rejectGuildMCPWrite(t, s, actor, op, nested, 403)
	}
	setGuildPause(t, s, task.BaseID, true)
	rejectGuildMCPWrite(t, s, actor, "documents.save", doc, 409)
	setGuildPause(t, s, task.BaseID, false)
	policy := defaultAccess()
	policy.Rules = []AccessRule{{ID: "no-drafts", Name: "Deny document edits", UserID: admin.ID,
		BaseID: task.BaseID, Effect: "deny", Actions: []string{"documents.write"}}}
	savePolicy(t, s, policy)
	rejectGuildMCPWrite(t, s, actor, "documents.save", doc, 403)
}

func TestGuildMCPWriteDelegation(t *testing.T) {
	for _, scope := range []string{"read", "write", "admin"} {
		t.Run(scope, func(t *testing.T) {
			s, task := queueFixture(t, true)
			s.TenantID = "alpha"
			value, err := s.AuthCommand(admin, "tokens.create", mustJSON(map[string]any{"name": "Delegation", "scope": scope, "days": 1}))
			if err != nil {
				t.Fatal(err)
			}
			delegate, err := s.Bearer(value.(map[string]any)["secret"].(string))
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.GuildChat(delegate, GuildAction{Text: "Write a project note"}); err != nil {
				t.Fatal(err)
			}
			_, _, actor := agentClaim(t, s, "byos")
			if actor.GuildMCPWritable() != (scope != "read") || actor.GuildMCPProfilesAllowed() || actor.TokenID != delegate.TokenID {
				t.Fatal("incorrect delegated permissions")
			}
			doc := Document{BaseID: task.BaseID, Title: "Delegated note", Body: "Draft"}
			if scope == "read" {
				rejectGuildMCPWrite(t, s, actor, "documents.save", doc, 403)
				return
			}
			if _, err = s.GuildMCPWrite(context.Background(), actor, "documents.save", mustJSON(doc)); err != nil {
				t.Fatal(err)
			}
			key := value.(map[string]any)["token"].(*Token)
			if _, err = s.AuthCommand(admin, "tokens.delete", mustJSON(map[string]any{"id": key.ID, "version": key.Version})); err != nil {
				t.Fatal(err)
			}
			doc.Title = "After revocation"
			rejectGuildMCPWrite(t, s, actor, "documents.save", doc, 403)
		})
	}
}

func TestGuildMCPWriteCommentDoesNotWakeEvidence(t *testing.T) {
	s, task := queueFixture(t, true)
	s.TenantID = "alpha"
	orig := blockForEvidence(t, s)
	if _, err := s.GuildChat(admin, GuildAction{Text: "Comment on the missing dates"}); err != nil {
		t.Fatal(err)
	}
	chat, _, actor := agentClaim(t, s, "byos")
	comment := evidenceCommentInput(task, "Dates still pending.")
	if _, err := s.GuildMCPWrite(context.Background(), actor, "comments.create", mustJSON(comment)); err != nil {
		t.Fatal(err)
	}
	completeAutonomous(t, s, chat, "", "Comment saved")
	idleEvidenceWorker(t, s)
	call(t, s, "comments.create", evidenceCommentInput(task, "Confirmed for Tuesday."))
	followup := claimQueueTask(t, s)
	if readAutonomous(t, s, followup["id"].(string)).EvidenceFrom != orig {
		t.Fatal("member comment did not wake the original assignment")
	}
}
