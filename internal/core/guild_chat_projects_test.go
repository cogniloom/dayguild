package core

import (
	"fmt"
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

func TestDawnProjectStatusOnDemand(t *testing.T) {
	s, unrelated := queueFixture(t, true)
	river, err := s.CreateBase(admin, "project", "RiverWalk — Mobile App", "RIV", "")
	if err != nil {
		t.Fatal(err)
	}
	shop, err := s.CreateBase(admin, "product", "MapleCart Store", "MAP", "")
	if err != nil {
		t.Fatal(err)
	}
	release := rec(t, s, river, "Review launch checklist", 1)
	checkout := rec(t, s, shop, "Collect checkout evidence", 1)
	for i := 0; i < 10; i++ {
		rec(t, s, shop, fmt.Sprintf("Update fonts %d", i), 1)
	}
	if err := s.Store.Write(admin, func(tx *Tx) error {
		return tx.put(guildDraft, &GuildDraft{Meta: Meta{ID: "first"}, Answers: []string{"Private setup answer"}})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GuildChat(admin, GuildAction{Text: "Create a project called orchard"}); err != nil {
		t.Fatal(err)
	}
	ask := func(input string, mcp bool) map[string]any {
		t.Helper()
		receipt, err := s.GuildChat(admin, GuildAction{Text: input})
		if err != nil {
			t.Fatal(err)
		}
		job, err := s.GuildClaimWithOptions(admin.ID, "worker", "byos", GuildClaimOptions{ChatMCP: mcp})
		if err != nil || job["id"] != receipt.JobID || job["projectId"] != "" || job["executionAllowed"] != nil {
			t.Fatal("expected a chat-only claim", err)
		}
		if job["prompt"] != input || strings.Contains(job["instructions"].(string), "project_status") != mcp {
			t.Fatal("chat injected context or advertised unavailable tools", job["prompt"])
		}
		return job
	}
	initial := ask("Status of RiverWalk and MapleCart?", true)
	token := initial["chatMcpToken"].(string)
	lookup := func(query, focus string) dawnProject {
		t.Helper()
		value, err := s.GuildChatMCP(token, true, query, focus)
		if err != nil {
			t.Fatal(err)
		}
		projects := value.(dawnLookupResult).Projects
		if len(projects) != 1 || strings.Contains(string(mustJSON(value)), unrelated.Title) || strings.Contains(string(mustJSON(value)), release.ID) {
			t.Fatal("wrong project scope", value)
		}
		return projects[0]
	}
	first, second := lookup("River Walk", "release"), lookup("MAPLECART", "sales")
	if first.Name != river.Name || len(first.Sample) != 1 || first.Sample[0].Key != release.Key ||
		second.Name != shop.Name || len(second.Sample) != 6 || second.Sample[0].Key != checkout.Key || second.StatusCounts["Backlog"] != 11 {
		t.Fatal("missing or unbounded project evidence", first, second)
	}
	release.Status = "review"
	call(t, s, "records.save", release)
	if current := lookup("RIV", release.Key); current.StatusCounts["In review"] != 1 {
		t.Fatal("stale lookup", current)
	}
	if err := s.GuildEvent(admin.ID, "worker", codex.Event{ID: initial["id"].(string), Lease: initial["lease"].(string),
		Type: "result", Text: "Previous response.", ThreadID: "original"}); err != nil {
		t.Fatal(err)
	}
	if ask("What changed since then?", false)["threadId"] != "original" {
		t.Fatal("lost the conversation")
	}
}

func TestDawnProjectEvidenceAccess(t *testing.T) {
	s, base, private, member, policy := accessFixture(t)
	open := rec(t, s, base, "Public title", 1)
	secret := rec(t, s, base, "Secret title", 1)
	rec(t, s, private, "Confidential record", 1)
	open.Description = "Hidden field"
	call(t, s, "records.save", open)
	a := &GuildPrivate{Config: GuildConfig{Mode: "byos"}, ChatThread: "runner",
		Conversations: []guildConversation{{ID: "local", RunnerID: "runner"}}}
	prev := newGuildJob(member.ID, "chat")
	prev.Input, prev.ChatMCP = "Summarize TST", true
	if err := s.Store.Read(func(tx *Tx) error {
		tx.guildPrompt(member, a, prev, nil)
		hidden, err := tx.dawnLookup(member, prev, private.Name, "")
		if err != nil || len(hidden.(dawnLookupResult).Projects) != 0 {
			t.Fatal("private project exposed", err)
		}
		res, err := tx.dawnLookup(member, prev, "TST", "")
		if err != nil || !strings.Contains(string(mustJSON(res)), secret.Title) {
			t.Fatal("incorrect initial permissions", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.rememberThread(prev, "")
	prev.State, prev.Text = "done", "Secret title"
	policy.Rules = []AccessRule{{ID: "restricted", Name: "Restricted", UserID: member.ID, RecordID: secret.ID, Effect: "deny", Actions: []string{"records.read"}}}
	policy.FieldRules = []FieldRule{{ID: "redact", Name: "Redacted", Kind: "record", Field: "description", UserID: member.ID, RecordID: open.ID, Effect: "deny", Actions: []string{"read"}}}
	savePolicy(t, s, policy)
	if err := s.Store.Read(func(tx *Tx) error {
		for _, mode := range []string{"byos", "byok"} {
			a.Config.Mode = mode
			j := newGuildJob(member.ID, "chat")
			j.Input, j.ChatMCP = "What is left?", true
			prompt, _, _ := tx.guildPrompt(member, a, j, []*GuildJob{prev})
			if j.ThreadID != "" || j.ConversationID != "local" || strings.Contains(prompt, open.Title) ||
				!strings.Contains(prompt, "earlierMessagesOmitted") || strings.Contains(prompt, secret.Title) {
				t.Fatalf("scope change leaked stale evidence in %s: %s", mode, prompt)
			}
			value, err := tx.dawnLookup(member, j, "TST", "")
			raw := string(mustJSON(value))
			if err != nil || !strings.Contains(raw, open.Title) || !strings.Contains(raw, `"Backlog":1`) || strings.Contains(raw, secret.Title) || strings.Contains(raw, open.Description) {
				t.Fatal("inaccessible record or field", raw, err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDawnProjectLookupBounds(t *testing.T) {
	s, _ := setup(t)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		for i := 0; i < 40; i++ {
			b := DefaultBase("project", fmt.Sprintf("Garden %d", i), fmt.Sprintf("G%02d", i))
			if err := tx.put("base", b); err != nil {
				return err
			}
			if err := tx.put("record", &Record{BaseID: b.ID, Title: fmt.Sprintf("Issue %d", i), Key: b.Prefix + "-001", Status: "active"}); err != nil {
				return err
			}
		}
		j := newGuildJob(admin.ID, "chat")
		j.ChatMCP = true
		for _, query := range []string{"", "Garden"} {
			v, err := tx.dawnLookup(admin, j, query, "")
			if err != nil {
				return err
			}
			visible := v.(dawnLookupResult)
			if !visible.More || len(visible.Projects) != 32 || strings.Contains(string(mustJSON(v)), "Issue ") {
				t.Fatal("unbounded inventory or ambiguous lookup")
			}
		}
		result, err := tx.dawnLookup(admin, j, "Garden 39", "")
		if err != nil || !strings.Contains(string(mustJSON(result)), "Issue 39") {
			t.Fatal("requested project must win over inventory limit")
		}
		for _, arg := range [][2]string{{strings.Repeat("x", 121), ""}, {"TST", strings.Repeat("x", 257)}, {"\x00", ""}} {
			if _, err := tx.dawnLookup(admin, j, arg[0], arg[1]); StatusOf(err) != 400 {
				t.Fatal("invalid lookup accepted")
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDawnProjectCurrentBlockerOnly(t *testing.T) {
	s, r := queueFixture(t, true)
	j := newGuildJob(admin.ID, "chat")
	j.ChatMCP = true
	claim := queueJob(t, s, "writer")
	claim.State, claim.Text = "blocked", "Needs a release receipt"
	check := func(want bool) {
		t.Helper()
		if err := s.Store.Write(admin, func(tx *Tx) error {
			if err := tx.put(guildRun, claim); err != nil {
				return err
			}
			result, err := tx.dawnLookup(admin, j, "TST", "")
			if err != nil {
				return err
			}
			raw := string(mustJSON(result))
			if strings.Contains(raw, claim.Text) != want || strings.Contains(raw, `"paused":true`) && strings.Contains(raw, r.Title) {
				t.Fatal("wrong run selected", raw)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	check(true)
	claim.Owner = "other"
	check(false)
	claim.Owner = admin.ID
	claim.SourceVersion++
	check(false)
	claim.SourceVersion = r.Version
	setGuildPause(t, s, r.BaseID, true)
	check(false)
}

func TestDawnProjectAssignmentCountsBeyondSample(t *testing.T) {
	s, r := queueFixture(t, true)
	run := queueJob(t, s, "writer")
	for i := 0; i < 8; i++ {
		parallelTask(t, s, r.BaseID)
	}
	if err := s.Store.Write(admin, func(tx *Tx) error {
		run.State, run.Turns, run.PriorTurns = "blocked", 2, 3
		run.Text = "Needs a separate receipt"
		return tx.put(guildRun, run)
	}); err != nil {
		t.Fatal(err)
	}
	chat := newGuildJob(admin.ID, "chat")
	chat.AgentMCP = true
	check := func(want bool) {
		t.Helper()
		if err := s.Store.Read(func(tx *Tx) error {
			val, err := tx.dawnLookup(admin, chat, "TST", r.Key)
			if err != nil {
				return err
			}
			project := val.(dawnLookupResult).Projects[0]
			if !want {
				if project.MemberAssignmentCounts != nil || project.Sample[0].MemberRun != "" {
					t.Fatal("private feed escaped read scope")
				}
				return nil
			}
			if len(project.Sample) != 6 || project.MemberAssignmentCounts == nil || (*project.MemberAssignmentCounts)["queued"] != 8 || (*project.MemberAssignmentCounts)["blocked"] != 1 {
				t.Fatal("counts limited to sample", project.MemberAssignmentCounts)
			}
			var found bool
			for _, item := range project.Sample {
				if item.MemberRun == "blocked" && item.MemberRunTurns == 5 && item.MemberRunUpdated != "" {
					found = true
				}
			}
			if !found {
				t.Fatal("missing attempt context")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	check(true)
	chat.TokenScope = "read"
	check(false)
}

func TestDawnProjectVerifiedClosureOnlyOnExactVersion(t *testing.T) {
	s, r := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	idleBlock(t, s)
	qa := verificationClaim(t, s)
	sendVerification(t, s, qa, verifiedFixture(r))
	chat := newGuildJob(admin.ID, "chat")
	chat.AgentMCP = true
	check := func(want bool) {
		t.Helper()
		if err := s.Store.Read(func(tx *Tx) error {
			data, err := tx.dawnLookup(admin, chat, "TST", r.Key)
			if err != nil {
				return err
			}
			project := data.(dawnLookupResult).Projects[0]
			if project.Sample[0].MemberQAReceipt != want || project.MemberAssignmentCounts == nil || ((*project.MemberAssignmentCounts)["done"] == 1) != want || (project.Sample[0].MemberRunRole == "Independent QA") != want {
				t.Fatal("incorrect completion receipt", project)
			}
			if strings.Contains(string(mustJSON(data)), "private-receipt") {
				t.Fatal("private QA evidence exposed")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	check(true)
	row := detail(t, s, r.ID)
	row.Title = "Updated after closure"
	call(t, s, "records.save", row.Record)
	check(false)
}

func TestDawnPortfolioAssignmentsRequireExactLookup(t *testing.T) {
	s, _ := queueFixture(t, true)
	base, err := s.CreateBase(admin, "portfolio", "Western Operations", "WOP", "")
	if err != nil {
		t.Fatal(err)
	}
	issue := parallelTask(t, s, base.ID)
	chat := newGuildJob(admin.ID, "chat")
	chat.AgentMCP = true
	if err := s.Store.Read(func(tx *Tx) error {
		for _, q := range []string{"", "wes", "wop", "Western Operations"} {
			val, err := tx.dawnLookup(admin, chat, q, issue.Key)
			if err != nil {
				return err
			}
			raw := string(mustJSON(val))
			if q == "" || q == "wes" {
				if strings.Contains(raw, "Western Operations") {
					t.Fatal("portfolio appeared in project search")
				}
				continue
			}
			if !strings.Contains(raw, issue.Key) || !strings.Contains(raw, `"memberAssignmentCounts":{"queued":1}`) {
				t.Fatal("missing portfolio task", raw)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
