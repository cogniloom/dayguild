package core

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
)

func idleOptions() GuildClaimOptions {
	o := recoveryOptions()
	o.AgentMCP = true
	o.Installation = GuildInstallation{strings.Repeat("a", 32), "linux-amd64", "2.4.1"}
	return o
}

func idleBlock(t *testing.T, s *Service) *GuildJob {
	t.Helper()
	task := runnerClaim(t, s, "worker", idleOptions(), "task")
	completeAutonomous(t, s, task, "block", "Missing run history.")
	dawn := runnerClaim(t, s, "worker", idleOptions(), "task")
	completeAutonomous(t, s, dawn, "block", "Next step: Restore the test log.\nContext: A test needs verification.\nTried: The archived log expired.\nOnly you: Only the administrator can restore it.\nRecommendation: Restore this log.")
	return readAutonomous(t, s, dawn["id"].(string))
}

func TestIdleBriefChecksOneProjectWithoutRetrying(t *testing.T) {
	s, r := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	stopped := idleBlock(t, s)
	if !stopped.AwaitEvidence {
		t.Fatal(stopped.State)
	}
	second := parallelTask(t, s, r.BaseID)
	job := runnerClaim(t, s, "worker", idleOptions(), "task")
	recoveryEvent(t, s, job, codex.Event{Type: "progress", ThreadID: "t", TurnID: "z", Activity: &codex.Activity{Diff: "private activity"}})
	changeRecovery(t, s, job["id"].(string), func(j *GuildJob) { j.Until = 1 })
	if err := s.ExpireGuildLeases(); err != nil {
		t.Fatal(err)
	}
	interrupted := readAutonomous(t, s, job["id"].(string))
	if interrupted.State != "uncertain" || !interrupted.NoReplay {
		t.Fatal("expected interrupted work")
	}
	other := parallelProject(t, s, "BBB")
	idleBlock(t, s)
	rev := s.Store.Revision()
	brief := runnerClaim(t, s, "worker", idleOptions(), "chat")
	if brief["reviewTargets"] != nil {
		t.Fatal("ordinary investigation requested a verdict")
	}
	prompt := brief["prompt"].(string)
	if brief["projectId"] != r.BaseID || !strings.Contains(prompt, second.Key) || !strings.Contains(prompt, r.Key) ||
		strings.Contains(prompt, other.Key) || strings.Contains(prompt, "private activity") ||
		brief["reviewOnly"] != true || brief["executionAllowed"] != nil || brief["humanApproval"] != nil ||
		brief["recordId"] != nil || brief["threadId"] != "" || !strings.Contains(brief["instructions"].(string), "Never restart") {
		t.Fatal("wrong project, context or grant")
	}
	token := brief["chatMcpToken"].(string)
	viewer, err := s.GuildMCPActor(token)
	if err != nil || viewer.GuildMCPWritable() {
		t.Fatal("investigation must be read-only", err)
	}
	runnerClaim(t, s, "worker", idleOptions(), "")
	recoveryEvent(t, s, brief, codex.Event{Type: "result", Text: "One archive covers both checks."})
	rejectAgentRead(t, s, token, viewer)
	seen := 0
	for _, row := range readAttention(t, s, admin, 3) {
		if row.Brief != nil && row.Brief.ID == brief["id"] && row.Brief.State == "done" {
			seen++
		}
	}
	if seen != 2 || rev != s.Store.Revision() {
		t.Fatal("lost grouped report or changed shared work", seen)
	}
	for _, src := range []*GuildJob{stopped, interrupted} {
		if cur := readAutonomous(t, s, src.ID); cur.Version != src.Version || cur.State != src.State || cur.Turns != src.Turns {
			t.Fatal("modified original result")
		}
	}
	next := runnerClaim(t, s, "worker", idleOptions(), "chat")
	if next["projectId"] != other.BaseID {
		t.Fatal("repeated earlier group")
	}
	recoveryEvent(t, s, next, codex.Event{Type: "error", Error: "unavailable"})
	qa := runnerClaim(t, s, "worker", idleOptions(), "chat")
	if check := readAutonomous(t, s, qa["id"].(string)); check.VerificationOf != brief["id"] || len(check.BriefTargets) != 2 {
		t.Fatal("expected a single independent check of the first group")
	}
	recoveryEvent(t, s, qa, codex.Event{Type: "error", Error: "unavailable"})
	runnerClaim(t, s, "worker", idleOptions(), "")
}

func TestIdleBriefRespectsDelegationAndCurrentInput(t *testing.T) {
	for _, scenario := range []string{"revoked", "comment", "paused", "manual", "budget", "stopped", "changed owner", "decision", "token", "grant generation"} {
		t.Run(scenario, func(t *testing.T) {
			s, r := hiringFixture(t, false)
			setHiringDelegation(t, s, true, 0)
			j := idleBlock(t, s)
			o := idleOptions()
			switch scenario {
			case "manual":
				if _, err := s.GuildAction(admin, "job", briefAction(readAttention(t, s, admin, 1)...)); err != nil {
					t.Fatal(err)
				}
				manual := runnerClaim(t, s, "worker", o, "chat")
				if readAutonomous(t, s, manual["id"].(string)).automaticBrief() {
					t.Fatal("displaced manual brief")
				}
				recoveryEvent(t, s, manual, codex.Event{Type: "result", Text: "Existing report."})
			case "budget":
				if err := s.Store.Write(admin, func(tx *Tx) error {
					for i := 0; i < dailyBriefLimit; i++ {
						prior := newGuildJob(admin.ID, "brief")
						prior.State, prior.DelegationVersion, prior.Text = "done", 1, fmt.Sprint(i)
						if err := tx.put(guildRun, prior); err != nil {
							return err
						}
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			case "stopped":
				changeRecovery(t, s, j.ID, func(j *GuildJob) { j.Recovery = "stopped" })
			case "changed owner":
				changeRecovery(t, s, j.ID, func(j *GuildJob) { j.Owner = "other" })
			case "decision":
				changeRecovery(t, s, j.ID, func(j *GuildJob) { j.Decision = &guildDecisionReply{} })
			case "token":
				changeRecovery(t, s, j.ID, func(j *GuildJob) { j.TokenScope = "write" })
			case "grant generation":
				setHiringDelegation(t, s, false, 1)
				setHiringDelegation(t, s, true, 2)
			default:
				c := runnerClaim(t, s, "worker", o, "chat")
				token := c["chatMcpToken"].(string)
				switch scenario {
				case "revoked":
					setHiringDelegation(t, s, false, 1)
					if _, err := s.GuildPoll(admin.ID, "worker", c["id"].(string), c["lease"].(string)); err == nil {
						t.Fatal("retained lease")
					}
					setHiringDelegation(t, s, true, 2)
				case "paused":
					setGuildPause(t, s, r.BaseID, true)
				case "comment":
					call(t, s, "comments.create", evidenceCommentInput(r, "Access restored."))
					recoveryEvent(t, s, c, codex.Event{Type: "result", Text: "stale"})
					if readAutonomous(t, s, c["id"].(string)).State != "cancelled" {
						t.Fatal("accepted stale report")
					}
				}
				if _, err := s.GuildMCPActor(token); err == nil {
					t.Fatal("retained read permission")
				}
				if scenario == "comment" {
					runnerClaim(t, s, "worker", o, "task")
					return
				}
			}
			runnerClaim(t, s, "worker", o, "")
		})
	}
}

func TestIdleBriefRequiresAvailableAutonomousRunner(t *testing.T) {
	s, _ := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	idleBlock(t, s)
	for _, mutate := range []func(*GuildClaimOptions){
		func(o *GuildClaimOptions) { o.Recovery = "unavailable" },
		func(o *GuildClaimOptions) { o.Autonomy = false },
		func(o *GuildClaimOptions) { o.AgentMCP = false },
		func(o *GuildClaimOptions) { o.Installation.ID = strings.Repeat("b", 32) },
	} {
		o := idleOptions()
		mutate(&o)
		runnerClaim(t, s, "worker", o, "")
	}
	reset := time.Now().Unix() + 3600
	setGuildUsage(t, s, codex.Limits{Primary: &codex.Window{UsedPercent: 100, ResetsAt: &reset}})
	runnerClaim(t, s, "worker", idleOptions(), "")
	setGuildUsage(t, s, codex.Limits{})
	runnerClaim(t, s, "worker", idleOptions(), "chat")
}

func TestIdleBriefRevalidatesSourceWithoutExecution(t *testing.T) {
	s, r := hiringFixture(t, false)
	o, v := isolatedWorkspace(t, s, r.BaseID)
	o.Autonomy, o.AgentMCP, o.Recovery = true, true, "ready"
	setHiringDelegation(t, s, true, 0)
	job := runnerClaim(t, s, "worker", o, "task")
	recoveryEvent(t, s, job, codex.Event{Type: "error", Uncertain: true, Error: "Connection lost."})
	brief := runnerClaim(t, s, "worker", o, "chat")
	context := brief["prompt"].(string)
	if !strings.Contains(context, v.Sources[0].Label) || strings.Contains(context, v.Sources[0].ID) ||
		strings.Contains(context, v.InstallationID) || brief["executionAllowed"] != nil || brief["workspaceSourceId"] != nil {
		t.Fatal("missing source hint or excessive access")
	}
	if err := s.LinkWorkspace(admin, v.InstallationID, WorkspaceLink{ProjectID: r.BaseID}, v.Sources[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GuildMCPActor(brief["chatMcpToken"].(string)); err == nil {
		t.Fatal("retained access after unlink")
	}
	recoveryEvent(t, s, brief, codex.Event{Type: "result", Text: "stale"})
	if readAutonomous(t, s, brief["id"].(string)).State != "cancelled" {
		t.Fatal("stale report accepted")
	}
}

func TestIdleBriefYieldsToMemberChat(t *testing.T) {
	s, _ := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	original := idleBlock(t, s)
	brief := runnerClaim(t, s, "worker", idleOptions(), "chat")
	if _, err := s.GuildAction(admin, "chat", GuildAction{Text: "Show current status"}); err != nil {
		t.Fatal(err)
	}
	if state := readAutonomous(t, s, brief["id"].(string)).State; state != "cancelled" {
		t.Fatal("member waiting on background check", state)
	}
	if _, err := s.GuildMCPActor(brief["chatMcpToken"].(string)); err == nil {
		t.Fatal("old brief kept its lease")
	}
	chat := runnerClaim(t, s, "worker", idleOptions(), "chat")
	if !strings.Contains(chat["prompt"].(string), "Show current status") || chat["reviewOnly"] == true {
		t.Fatal("lost direct member question")
	}
	recoveryEvent(t, s, chat, codex.Event{Type: "result", Text: "Status confirmed."})
	runnerClaim(t, s, "worker", idleOptions(), "")
	if readAutonomous(t, s, original.ID).Version != original.Version {
		t.Fatal("interruption changed the assignment")
	}
}

func TestIdleBriefSkipsQueuedHelpInPausedProject(t *testing.T) {
	s, r := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	idleBlock(t, s)
	id, err := s.GuildAction(admin, "job", briefAction(readAttention(t, s, admin, 1)...))
	if err != nil {
		t.Fatal(err)
	}
	setGuildPause(t, s, r.BaseID, true)
	active := parallelProject(t, s, "NEW")
	idleBlock(t, s)
	check := runnerClaim(t, s, "worker", idleOptions(), "chat")
	if check["projectId"] != active.BaseID || readAutonomous(t, s, id).State != "queued" {
		t.Fatal("displaced paused help or starved active work")
	}
}
