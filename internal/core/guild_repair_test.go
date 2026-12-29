package core

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

func repairGap(r *Record, text string) guildVerification {
	return guildVerification{Key: r.Key, Version: r.Version, State: "waiting", Text: text}
}

func completeRepairTurn(t *testing.T, s *Service, claim map[string]any, tool, result string) {
	t.Helper()
	recoveryEvent(t, s, claim, codex.Event{
		Type: "result", Outcome: "complete", Text: result, ThreadID: "fresh-" + claim["id"].(string), TurnID: "completed-turn",
		Activity: &codex.Activity{Status: "completed", Items: []codex.ActivityItem{
			{ID: "check", Type: tool, Label: "schedule check", Status: "completed"},
		}},
	})
}

// A leased task updates the live activity feed. Only final QA may change
// the assigned records or post a shared result.
func assertRepairPrivate(t *testing.T, s *Service, tasks ...*Record) {
	t.Helper()
	if err := s.Store.Read(func(tx *Tx) error {
		if len(all[Record](tx, "record")) != len(tasks) || len(all[Comment](tx, "comment")) != 0 {
			t.Fatal("repair created shared work or comments")
		}
		for _, r := range tasks {
			cur, err := get[Record](tx, "record", r.ID)
			if err != nil || cur.Version != r.Version || cur.Status != r.Status || len(cur.Assignees) != 1 || cur.Assignees[0] != "writer" {
				t.Fatal("repair changed the original assignment", err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestGuildRepairSpecialistAndIndependentQA(t *testing.T) {
	s, r := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		w, err := get[Resource](tx, "resource", "writer")
		if err != nil {
			return err
		}
		w.Skills = []string{"Calendar layout"}
		return tx.put("resource", w)
	}); err != nil {
		t.Fatal(err)
	}
	for id, profile := range map[string]string{"writer": "Writer profile", "dawn": "Coordinator profile"} {
		if _, err := s.GuildAction(admin, "profile", GuildAction{ResourceID: id, Instructions: profile}); err != nil {
			t.Fatal(err)
		}
	}
	src := idleBlock(t, s)
	gap := repairGap(r, "The local schedule is missing Thursday. Add the missing row and run the date checks.")
	sendVerification(t, s, verificationClaim(t, s), gap)
	claim := runnerClaim(t, s, "worker", idleOptions(), "task")
	job := readAutonomous(t, s, claim["id"].(string))
	if job.ID == src.ID || job.RepairFrom != src.ID || job.RepairAgent != "writer" || job.workerRole() != "writer" ||
		job.RecordID != r.ID || job.AgentID != src.AgentID || job.SourceVersion != r.Version ||
		job.DelegationVersion != src.DelegationVersion || job.PriorTurns != src.PriorTurns+src.Turns || job.Turns != 1 {
		t.Fatal("repair lost the original assignment, specialist, grant or turn count")
	}
	prompt, instructions := claim["prompt"].(string), claim["instructions"].(string)
	if claim["threadId"] != "" || !strings.Contains(prompt, gap.Text) || strings.Contains(prompt, "Private finding") ||
		!strings.Contains(prompt, "Calendar layout") || !strings.Contains(instructions, "Writer profile") || strings.Contains(instructions, "Coordinator profile") {
		t.Fatal("repair must start fresh with one finding and the writer's own skills and profile")
	}
	if claim["executionAllowed"] != true || claim["interactive"] == true || claim["humanApproval"] == true ||
		claim["publishResults"] == true || claim["agentMcp"] != true || claim["personalTools"] != true {
		t.Fatal("unexpected repair permissions")
	}
	token := claim["chatMcpToken"].(string)
	reader, err := s.GuildMCPActor(token)
	if err != nil || reader.GuildMCPWritable() {
		t.Fatal("expected read-only Dayguild access", err)
	}
	completeRepairTurn(t, s, claim, "commandExecution", "Added Thursday and checked the schedule.")
	rejectAgentRead(t, s, token, reader)
	assertRepairPrivate(t, s, r)
	if readAutonomous(t, s, job.ID).State != "submitted" {
		t.Fatal("repair did not submit its work to independent QA")
	}
	qa := runnerClaim(t, s, "worker", idleOptions(), "task")
	check := readAutonomous(t, s, qa["id"].(string))
	if check.AutonomyRole != "qa" || check.AutonomyFrom != job.ID || check.PriorTurns != job.PriorTurns+job.Turns ||
		qa["reviewOnly"] != true || qa["threadId"] != "" || !strings.Contains(qa["prompt"].(string), "Added Thursday") ||
		strings.Contains(qa["instructions"].(string), "Writer profile") {
		t.Fatal("missing independent review of the specialist's work")
	}
	completeRepairTurn(t, s, qa, "mcpToolCall", "Independently checked every day in the schedule.")
	if err := s.Store.Read(func(tx *Tx) error {
		done, err := get[Record](tx, "record", r.ID)
		if err != nil || done.Version != r.Version+1 || !tx.closedTask(done) || done.Progress != 100 {
			t.Fatal("QA did not close the verified assignment", err)
		}
		for _, comment := range all[Comment](tx, "comment") {
			if strings.Contains(comment.Body, gap.Text) || strings.Contains(comment.Body, "Private finding") {
				t.Fatal("private investigation leaked to a shared comment")
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	runnerClaim(t, s, "worker", idleOptions(), "")
}

func TestGuildRepairOneAttemptPerWaitingSibling(t *testing.T) {
	s, r := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	first := idleBlock(t, s)
	other := parallelTask(t, s, r.BaseID)
	second := idleBlock(t, s)
	manual := parallelTask(t, s, r.BaseID)
	third := idleBlock(t, s)
	gaps := map[string]guildVerification{
		first.ID:  repairGap(r, "The local draft is missing Monday. Fill in the first row."),
		second.ID: repairGap(other, "The local draft is missing Friday. Fill in the last row."),
		third.ID:  repairGap(manual, "The source calendar is private."),
	}
	action := gaps[third.ID]
	action.Action = "Grant access to the source calendar."
	gaps[third.ID] = action
	sendVerification(t, s, verificationClaim(t, s), action, gaps[second.ID], gaps[first.ID])
	seen := map[string]bool{}
	for range 2 {
		claim := runnerClaim(t, s, "worker", idleOptions(), "task")
		job := readAutonomous(t, s, claim["id"].(string))
		if job.RepairFrom != first.ID && job.RepairFrom != second.ID || seen[job.RepairFrom] {
			t.Fatal("repeated a repair or acted on a member-only request")
		}
		seen[job.RepairFrom] = true
		for id, gap := range gaps {
			if strings.Contains(claim["prompt"].(string), gap.Text) != (id == job.RepairFrom) {
				t.Fatal("specialist received another issue's finding or lost its own")
			}
		}
		completeAutonomous(t, s, claim, "block", "The missing local rows cannot be recovered from this copy.")
	}
	for range 2 {
		runnerClaim(t, s, "worker", idleOptions(), "")
	}
	assertRepairPrivate(t, s, r, other, manual)
	for _, src := range []*GuildJob{first, second, third} {
		if cur := readAutonomous(t, s, src.ID); cur.Version != src.Version || cur.State != src.State || cur.Text != src.Text || cur.Turns != src.Turns {
			t.Fatal("an existing receipt changed")
		}
	}
	view, err := s.GuildView(admin)
	var rows []attentionSnapshot
	if err != nil || json.Unmarshal(mustJSON(view["attention"]), &rows) != nil {
		t.Fatal("could not load current waiting tasks", err)
	}
	for _, row := range rows {
		if row.ID == third.ID && row.Verification != nil && *row.Verification == action {
			return
		}
	}
	t.Fatal("the untouched sibling lost its member action")
}

func TestGuildRepairExclusions(t *testing.T) {
	for _, reason := range []string{"member action", "clarification", "revoked grant", "replacement grant", "one turn left", "uncertain"} {
		t.Run(reason, func(t *testing.T) {
			s, r := hiringFixture(t, false)
			setHiringDelegation(t, s, true, 0)
			if reason == "clarification" {
				r.Title = "Await clarification"
				r = call(t, s, "records.save", r).(*Record)
			}
			src := idleBlock(t, s)
			gap := repairGap(r, "The schedule is missing Friday. Restore this row and rerun the local checks.")
			switch reason {
			case "member action":
				gap.Action = "Confirm which calendar to use."
			case "one turn left":
				changeRecovery(t, s, src.ID, func(j *GuildJob) { j.Turns = 7 - j.PriorTurns })
			case "uncertain":
				changeRecovery(t, s, src.ID, func(j *GuildJob) { j.State, j.NoReplay = "uncertain", true })
			}
			sendVerification(t, s, verificationClaim(t, s), gap)
			if reason == "revoked grant" || reason == "replacement grant" {
				setHiringDelegation(t, s, false, 1)
				if reason == "replacement grant" {
					setHiringDelegation(t, s, true, 2)
				}
			}
			runnerClaim(t, s, "worker", idleOptions(), "")
			if detail(t, s, r.ID).Version != r.Version {
				t.Fatal("ineligible task changed")
			}
		})
	}
}

func TestGuildRepairRequiresCompletedToolEvidence(t *testing.T) {
	for _, missing := range []string{"activity", "thread", "turn", "final status", "completed tool", "external evidence"} {
		t.Run(missing, func(t *testing.T) {
			s, r := hiringFixture(t, false)
			setHiringDelegation(t, s, true, 0)
			idleBlock(t, s)
			sendVerification(t, s, verificationClaim(t, s), repairGap(r, "The draft is missing Sunday. Fix the local schedule and check all dates."))
			job := runnerClaim(t, s, "worker", idleOptions(), "task")
			event := codex.Event{Type: "result", Outcome: "complete", Text: "Everything is fixed.", ThreadID: "repair", TurnID: "turn",
				Activity: &codex.Activity{Status: "completed", Items: []codex.ActivityItem{
					{ID: "test", Type: "mcpToolCall", Label: "calendar lookup", Status: "completed"},
				}}}
			switch missing {
			case "activity":
				event.Activity = nil
			case "thread":
				event.ThreadID = ""
			case "turn":
				event.TurnID = ""
			case "final status":
				event.Activity.Status = "running"
			case "completed tool":
				event.Activity.Items[0].Status = "failed"
			case "external evidence":
				event.Activity.Items[0].Label = "Dayguild project_status"
			}
			recoveryEvent(t, s, job, event)
			if cur := readAutonomous(t, s, job["id"].(string)); cur.State != "blocked" {
				t.Fatal("an unsupported claim of completion advanced the assignment")
			}
			assertRepairPrivate(t, s, r)
			runnerClaim(t, s, "worker", idleOptions(), "")
		})
	}
}
