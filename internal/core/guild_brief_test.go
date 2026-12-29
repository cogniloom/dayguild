package core

import (
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

func briefAction(items ...attentionSnapshot) GuildAction {
	action := GuildAction{Action: "prepare"}
	for _, j := range items {
		action.Targets = append(action.Targets, attentionComment{j.ID, j.Version, j.RecordVersion})
	}
	return action
}

func TestGuildBriefPrivateSingleTurn(t *testing.T) {
	s, r := pauseGuildFixture(t)
	call(t, s, "comments.create", evidenceCommentInput(r, "Latest evidence for the schedule"))
	j := claimQueueTask(t, s)
	if !strings.Contains(j["instructions"].(string), "Next step:") || !strings.Contains(j["instructions"].(string), "Suggestion:") {
		t.Fatal("missing prepared blocker instructions")
	}
	if err := s.GuildEvent(admin.ID, "worker", codex.Event{ID: j["id"].(string), Lease: j["lease"].(string), Type: "result", Outcome: "block", Text: "Missing schedule."}); err != nil {
		t.Fatal(err)
	}
	second := parallelTask(t, s, r.BaseID)
	submitQueueResult(t, s, "complete", "")
	if err := s.Store.Write(admin, func(tx *Tx) error {
		a := tx.personal(admin.ID)
		a.MemoryNote = &GuildMemory{Body: "private memory"}
		a.ChatThread = "prior"
		a.Conversations = []guildConversation{{ID: "old", RunnerID: "prior", Goal: "private goal"}}
		a.Profiles = []GuildProfile{{ResourceID: "dawn", Instructions: "private profile"}}
		return tx.put(guildPrivate, a)
	}); err != nil {
		t.Fatal(err)
	}
	rows := readAttention(t, s, admin, 2)
	rev := s.Store.Revision()
	action := briefAction(rows...)
	id, err := s.GuildAction(admin, "job", action)
	if err != nil || id == "" {
		t.Fatal(id, err)
	}
	if _, err := s.GuildAction(admin, "job", briefAction(rows[0])); StatusOf(err) != 409 {
		t.Fatal("duplicate brief", err)
	}
	check := func(state, text string) {
		t.Helper()
		for i, row := range readAttention(t, s, admin, 2) {
			if row.Brief == nil || *row.Brief != (guildBrief{id, state, text}) || row.Version != rows[i].Version || row.State != rows[i].State || row.RecordVersion != rows[i].RecordVersion {
				t.Fatalf("unexpected attention state %+v (%+v)", row, row.Brief)
			}
		}
		if s.Store.Revision() != rev {
			t.Fatal("private brief changed workspace revision")
		}
	}
	check("queued", "")
	c, err := s.GuildClaimWithOptions(admin.ID, "worker", "byos", GuildClaimOptions{AgentMCP: true, ChatMCP: true, Parallelism: 4, Workspaces: true})
	if err != nil || c["kind"] != "chat" || c["id"] != id || c["threadId"] != "" || c["projectId"] != r.BaseID {
		t.Fatal("bad claim", c, err)
	}
	if c["agentMcp"] != true || c["personalTools"] != true || c["reviewOnly"] != true || !strings.Contains(c["instructions"].(string), "dayguild_call") {
		t.Fatal("missing toolchain")
	}
	token := c["chatMcpToken"].(string)
	reader, err := s.GuildMCPActor(token)
	if err != nil || reader.GuildMCPWritable() {
		t.Fatal("brief must have a read-only lease", err)
	}
	if _, err := s.GuildChatMCP(token, true, "TST", ""); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"executionAllowed", "humanApproval", "interactive", "workspaceSourceId", "recordId"} {
		if _, ok := c[key]; ok {
			t.Fatal("unexpected grant", key)
		}
	}
	prompt := c["prompt"].(string)
	for _, want := range []string{"Latest evidence", r.Key, second.Key, "Missing schedule.", queueResult} {
		if !strings.Contains(prompt, want) {
			t.Fatal("missing context", want)
		}
	}
	if strings.Contains(string(mustJSON(c)), "private memory") || strings.Contains(string(mustJSON(c)), "private goal") || strings.Contains(string(mustJSON(c)), "private profile") {
		t.Fatal("context leak")
	}
	e := codex.Event{ID: id, Lease: c["lease"].(string), Type: "progress", ThreadID: "fresh", TurnID: "turn", Activity: &codex.Activity{Message: "private progress"}}
	if err := s.GuildEvent(admin.ID, "worker", e); err != nil {
		t.Fatal(err)
	}
	check("running", "")
	e.Interactive = true
	if err := s.GuildEvent(admin.ID, "worker", e); StatusOf(err) != 409 {
		t.Fatal("accepted interactive event")
	}
	e.Interactive, e.Type, e.Text = false, "result", "Member-only suggestion"
	if err := s.GuildEvent(admin.ID, "worker", e); err != nil {
		t.Fatal(err)
	}
	check("done", e.Text)
	rejectAgentRead(t, s, token, reader)
	view, err := s.GuildView(admin)
	if err != nil {
		t.Fatal(err)
	}
	delete(view, "attention")
	if strings.Contains(string(mustJSON(view)), id) || strings.Contains(string(mustJSON(view)), e.Text) {
		t.Fatal("brief appeared outside Needs you")
	}
	if err := s.Store.Read(func(tx *Tx) error {
		a := tx.personal(admin.ID)
		if a.ChatThread != "prior" || len(a.Conversations) != 1 || len(all[Comment](tx, "comment")) != 1 {
			t.Fatal("changed conversation or comments")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// A paused, superseded or edited member of a group invalidates the
	// entire response, even on an unchanged issue still in the inbox.
	setGuildPause(t, s, r.BaseID, true)
	readAttention(t, s, admin, 0)
	setGuildPause(t, s, r.BaseID, false)
	second.Title = "Review changed"
	call(t, s, "records.save", second)
	if readAttention(t, s, admin, 1)[0].Brief != nil {
		t.Fatal("stale multi-assignment advice still visible")
	}
}

func TestGuildBriefGuards(t *testing.T) {
	s, r := pauseGuildFixture(t)
	blockForEvidence(t, s)
	parallelProject(t, s, "NEW")
	blockForEvidence(t, s)
	rows := readAttention(t, s, admin, 2)
	one := briefAction(rows[0])
	stale := briefAction(rows[0])
	stale.Targets[0].RecordVersion++
	big := GuildAction{Action: "prepare", Targets: make([]attentionComment, 13)}
	for _, action := range []GuildAction{briefAction(), big, stale, briefAction(rows...), briefAction(rows[0], rows[0])} {
		if _, err := s.GuildAction(admin, "job", action); err == nil {
			t.Fatal("accepted invalid request", action)
		}
	}
	scoped := admin
	scoped.TokenScope = "write"
	if _, err := s.GuildAction(scoped, "job", one); StatusOf(err) != 403 {
		t.Fatal("accepted scoped request", err)
	}
	setGuildPause(t, s, r.BaseID, true)
	if _, err := s.GuildAction(admin, "job", briefAction(rows...)); err == nil {
		t.Fatal("accepted paused request")
	}
	idleEvidenceWorker(t, s)
}

func TestGuildBriefRevalidatesEvidence(t *testing.T) {
	for _, stage := range []string{"queued", "running", "done"} {
		t.Run(stage, func(t *testing.T) {
			s, r := pauseGuildFixture(t)
			submitQueueResult(t, s, "complete", "")
			id, err := s.GuildAction(admin, "job", briefAction(readAttention(t, s, admin, 1)...))
			if err != nil {
				t.Fatal(err)
			}
			var event codex.Event
			if stage != "queued" {
				c, err := s.GuildClaim(admin.ID, "worker", "byos")
				if err != nil || c["id"] != id {
					t.Fatal(err, c)
				}
				event = codex.Event{ID: id, Lease: c["lease"].(string), Type: "result", Text: "old suggestion"}
			}
			if stage == "done" {
				if err := s.GuildEvent(admin.ID, "worker", event); err != nil {
					t.Fatal(err)
				}
			}
			call(t, s, "comments.create", evidenceCommentInput(r, "New information"))
			if stage == "running" {
				if err := s.GuildEvent(admin.ID, "worker", event); err != nil {
					t.Fatal(err)
				}
			}
			idleEvidenceWorker(t, s)
			if readAttention(t, s, admin, 1)[0].Brief != nil {
				t.Fatal("showed stale brief")
			}
		})
	}
}

func TestGuildBriefReplacesStaleQueueBeforeClaim(t *testing.T) {
	s, r := pauseGuildFixture(t)
	submitQueueResult(t, s, "complete", "")
	action := briefAction(readAttention(t, s, admin, 1)...)
	first, err := s.GuildAction(admin, "job", action)
	if err != nil {
		t.Fatal(err)
	}
	call(t, s, "comments.create", evidenceCommentInput(r, "Additional review context"))
	if readAttention(t, s, admin, 1)[0].Brief != nil {
		t.Fatal("stale suggestion still pending")
	}
	next, err := s.GuildAction(admin, "job", action)
	if err != nil || next == first {
		t.Fatal("stale request blocked new evidence", err)
	}
	if _, err := s.GuildAction(admin, "job", action); StatusOf(err) != 409 {
		t.Fatal("accepted duplicate of current request", err)
	}
	if b := readAttention(t, s, admin, 1)[0].Brief; b == nil || b.ID != next || b.State != "queued" {
		t.Fatalf("newest suggestion missing: %+v", b)
	}
	if err := s.Store.Read(func(tx *Tx) error {
		j, err := get[GuildJob](tx, guildRun, first)
		if err != nil || j.State != "cancelled" || j.Turns != 0 {
			t.Fatal("stale brief still queued", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	c, err := s.GuildClaim(admin.ID, "worker", "byos")
	if err != nil || c["id"] != next || !strings.Contains(c["prompt"].(string), "Additional review context") {
		t.Fatal("replacement claim failed", err)
	}
}
