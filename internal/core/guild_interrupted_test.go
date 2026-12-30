package core

import (
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

func interruptedFixture(t *testing.T, mode string) (*Service, *Record, *GuildJob, GuildClaimOptions) {
	t.Helper()
	s, r := hiringFixture(t, false)
	o := idleOptions()
	o.Workspaces = true
	if mode != "no link" {
		_, report := workspaceFixture()
		if _, err := s.ReportWorkspaces(admin.ID, "worker", o, report); err != nil {
			t.Fatal(err)
		}
		link := WorkspaceLink{ProjectID: r.BaseID, SourceID: report.Sources[0].ID}
		if err := s.LinkWorkspace(admin, o.Installation.ID, link, ""); err != nil {
			t.Fatal(err)
		}
		report.Bound = []WorkspaceBinding{{r.BaseID, "managed", link.SourceID}}
		if _, err := s.ReportWorkspaces(admin.ID, "worker", o, report); err != nil {
			t.Fatal(err)
		}
	}
	interrupt := func() *GuildJob {
		job := runnerClaim(t, s, "worker", o, "task")
		completeAutonomous(t, s, job, "block", "Missing run history.")
		job = runnerClaim(t, s, "worker", o, "task")
		recoveryEvent(t, s, job, codex.Event{Type: "progress", ThreadID: "previous", TurnID: "z", Activity: &codex.Activity{Diff: "private activity"}})
		recoveryEvent(t, s, job, codex.Event{Type: "error", Uncertain: true, Error: "private old failure"})
		src := readAutonomous(t, s, job["id"].(string))
		if src.State != "uncertain" || src.DelegationVersion != 0 || !src.AutonomyEnabled || src.AutonomyRole != "dawn" {
			t.Fatal("expected a pre-grant interruption")
		}
		return src
	}
	src := interrupt()
	switch mode {
	case "group":
		parallelTask(t, s, r.BaseID)
		interrupt()
	case "internal", "missing identity", "spent", "reply", "not autonomous", "changed pairing", "changed owner", "release parent":
		if mode == "release parent" {
			changeRecovery(t, s, src.AutonomyFrom, func(j *GuildJob) { j.AutonomyRole = "release" })
			break
		}
		changeRecovery(t, s, src.ID, func(j *GuildJob) {
			switch mode {
			case "internal":
				j.InternalRequest = "Pending internal request"
			case "missing identity":
				j.InstallationID = ""
			case "spent":
				j.PriorTurns = 8 - j.Turns
			case "reply":
				j.LiveReplies = []guildDecisionReply{{}}
			case "not autonomous":
				j.AutonomyEnabled = false
			case "changed pairing":
				j.RecoveryPair = "previous"
			}
		})
	}
	setHiringDelegation(t, s, true, 0)
	if mode == "mixed" {
		parallelTask(t, s, r.BaseID)
		interrupt := runnerClaim(t, s, "worker", o, "task")
		recoveryEvent(t, s, interrupt, codex.Event{Type: "error", Uncertain: true, Error: "worker lost"})
	}
	completeProjectBrief(t, s, "worker", o)
	return s, r, readAutonomous(t, s, src.ID), o
}

func TestInterruptedAdvicePrivateOnly(t *testing.T) {
	for _, mode := range []string{"group", "close", "failed", "internal tools only", "revoked", "wrong key", "changed installation", "stale", "expired"} {
		t.Run(mode, func(t *testing.T) {
			s, r, src, o := interruptedFixture(t, mode)
			before := s.Store.Revision()
			claim := runnerClaim(t, s, "worker", o, "chat")
			j := readAutonomous(t, s, claim["id"].(string))
			if !j.InterruptedAdvice || !j.NoReplay || j.DelegationVersion != 1 || claim["reviewOnly"] != true ||
				claim["executionAllowed"] != nil || claim["workspaceSourceId"] != nil || claim["humanApproval"] != nil ||
				claim["recordId"] != nil || claim["personalTools"] != true || claim["threadId"] != "" || claim["interactive"] != nil ||
				!strings.Contains(claim["instructions"].(string), "No task can close") ||
				strings.Contains(claim["prompt"].(string), "private") || strings.Contains(claim["prompt"].(string), "Private finding") ||
				!strings.Contains(claim["prompt"].(string), "test/project") {
				t.Fatal("wrong context or worker grants")
			}
			token := claim["chatMcpToken"].(string)
			if p, err := s.GuildMCPActor(token); err != nil || p.GuildMCPWritable() {
				t.Fatal("expected a read-only actor", err)
			}
			runnerClaim(t, s, "worker", o, "")
			n := 1
			if mode == "group" {
				n = 2
			}
			var items []guildVerification
			for _, row := range readAttention(t, s, admin, n) {
				if row.Verification == nil || row.Verification.State != "running" {
					t.Fatal("assessment missing from private attention")
				}
				items = append(items, guildVerification{Key: row.Key, Version: row.RecordVersion, State: "waiting", Text: "Private report of observed changes.", Reference: "receipt-12345"})
			}
			switch mode {
			case "close":
				sendVerification(t, s, claim, verifiedFixture(r))
			case "failed":
				recoveryEvent(t, s, claim, codex.Event{Type: "error", Error: "provider unavailable"})
			case "internal tools only":
				recoveryEvent(t, s, claim, codex.Event{Type: "result", Text: string(mustJSON(map[string]any{"results": items})), ThreadID: "new", TurnID: "fresh", Activity: &codex.Activity{Status: "completed", Items: []codex.ActivityItem{{ID: "probe", Type: "mcpToolCall", Label: "Dayguild project_status", Status: "completed"}}}})
			case "revoked":
				setHiringDelegation(t, s, false, 1)
				setHiringDelegation(t, s, true, 2)
			case "changed installation":
				o.Installation.ID = strings.Repeat("c", 32)
				runnerClaim(t, s, "worker", o, "")
				sendVerification(t, s, claim, items...)
			case "stale":
				call(t, s, "comments.create", evidenceCommentInput(r, "Changed evidence"))
				sendVerification(t, s, claim, items...)
			case "expired":
				changeRecovery(t, s, j.ID, func(j *GuildJob) { j.Until = 0 })
				if err := s.ExpireGuildLeases(); err != nil {
					t.Fatal(err)
				}
			default:
				if mode == "wrong key" {
					items[0].Key = "WRONG-003"
				}
				sendVerification(t, s, claim, items...)
			}
			if _, err := s.GuildMCPActor(token); err == nil {
				t.Fatal("assessment retained read access")
			}
			check := readAutonomous(t, s, j.ID)
			if mode == "group" {
				if check.State != "done" || len(check.Verifications) != 2 || s.Store.Revision() != before {
					t.Fatal("private assessment lost or changed workspace")
				}
				for _, row := range readAttention(t, s, admin, 2) {
					if row.Verification == nil || row.Verification.State != "waiting" || row.Verification.Reference != "receipt-12345" {
						t.Fatal("missing private waiting finding")
					}
				}
			} else if check.State == "done" || len(check.Verifications) != 0 {
				t.Fatal("unconfirmed result accepted")
			}
			if original := readAutonomous(t, s, src.ID); original.Version != src.Version || original.State != "uncertain" || original.DelegationVersion != 0 || original.Turns != src.Turns {
				t.Fatal("old work or grant changed")
			}
			if err := s.Store.Read(func(tx *Tx) error {
				rec, err := get[Record](tx, "record", r.ID)
				if err != nil || tx.closedTask(rec) || rec.Version != r.Version {
					t.Fatal("advisory assessment changed a task", err)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			runnerClaim(t, s, "worker", o, "")
		})
	}
}

func TestInterruptedAdviceExclusions(t *testing.T) {
	for _, mode := range []string{"no link", "internal", "spent", "missing identity", "not autonomous", "reply", "different installation", "budget", "no agent tools", "no catalog", "revoked", "usage", "paused", "changed pairing", "changed owner", "release parent", "changed memory", "scope"} {
		t.Run(mode, func(t *testing.T) {
			s, r, src, o := interruptedFixture(t, mode)
			switch mode {
			case "changed owner":
				changeRecovery(t, s, src.ID, func(j *GuildJob) { j.Owner = "other" })
			case "changed memory":
				if err := s.SetGuildMemory(admin, nil); err != nil {
					t.Fatal(err)
				}
			case "scope":
				changeRecovery(t, s, src.ID, func(j *GuildJob) { j.TokenScope = "read" })
			case "different installation":
				o.Installation.ID = strings.Repeat("c", 32)
			case "budget":
				seedVerificationAttempts(t, s, dailyVerificationLimit)
			case "no agent tools":
				o.AgentMCP = false
			case "no catalog":
				o.Workspaces = false
			case "revoked":
				setHiringDelegation(t, s, false, 1)
				setHiringDelegation(t, s, true, 2)
			case "usage":
				setGuildUsage(t, s, codex.Limits{Primary: &codex.Window{UsedPercent: 100}})
			case "paused":
				setGuildPause(t, s, r.BaseID, true)
			}
			runnerClaim(t, s, "worker", o, "")
		})
	}
}

func TestInterruptedAdviceDoesNotReplaceQA(t *testing.T) {
	s, r, src, o := interruptedFixture(t, "mixed")
	qa := runnerClaim(t, s, "worker", o, "chat")
	first := readAutonomous(t, s, qa["id"].(string))
	if first.InterruptedAdvice || len(first.BriefTargets) != 1 || first.BriefTargets[0].ID == src.ID {
		t.Fatal("private advice displaced normal verification")
	}
	recoveryEvent(t, s, qa, codex.Event{Type: "error", Error: "unavailable"})
	claim := runnerClaim(t, s, "worker", o, "chat")
	j := readAutonomous(t, s, claim["id"].(string))
	if !j.InterruptedAdvice || j.VerificationOf != first.VerificationOf || len(j.BriefTargets) != 1 || j.BriefTargets[0].ID != src.ID {
		t.Fatal("expected only the skipped pre-grant interruption")
	}
	waiting := guildVerification{Key: r.Key, Version: r.Version, State: "waiting", Text: "No further receipts."}
	sendVerification(t, s, claim, waiting)
	runnerClaim(t, s, "worker", o, "")

	// The separate QA assignment moves on. Its old project brief must
	// disappear, but the completed advice never used that sibling's inputs.
	changeRecovery(t, s, first.BriefTargets[0].ID, func(j *GuildJob) { j.Text = "New information for a different assignment." })
	var finding *guildVerification
	for _, row := range readAttention(t, s, admin, 2) {
		if row.Brief != nil {
			t.Fatal("stale project brief still visible")
		}
		if row.ID == src.ID {
			finding = row.Verification
		}
	}
	if finding == nil || *finding != waiting {
		t.Fatal("unrelated assignment invalidated the settled private finding")
	}
}

func TestInterruptedAdviceRunningNeedsCurrentParent(t *testing.T) {
	s, r, _, o := interruptedFixture(t, "mixed")
	qa := runnerClaim(t, s, "worker", o, "chat")
	first := readAutonomous(t, s, qa["id"].(string))
	recoveryEvent(t, s, qa, codex.Event{Type: "error", Error: "unavailable"})
	claim := runnerClaim(t, s, "worker", o, "chat")
	changeRecovery(t, s, first.BriefTargets[0].ID, func(j *GuildJob) { j.Text = "New information for a different assignment." })
	if _, err := s.GuildMCPActor(claim["chatMcpToken"].(string)); err == nil {
		t.Fatal("stale parent retained tool access")
	}
	sendVerification(t, s, claim, guildVerification{Key: r.Key, Version: r.Version, State: "waiting", Text: "No further receipts."})
	if j := readAutonomous(t, s, claim["id"].(string)); !j.InterruptedAdvice || j.State != "cancelled" || len(j.Verifications) != 0 {
		t.Fatal("accepted advice after the parent changed during the investigation")
	}
}

func TestInterruptedAdviceSettledGuards(t *testing.T) {
	for _, mode := range []string{"evidence", "unlinked", "renamed source", "revoked", "report grant", "report owner", "report installation", "target removed"} {
		t.Run(mode, func(t *testing.T) {
			s, r, _, o := interruptedFixture(t, "")
			claim := runnerClaim(t, s, "worker", o, "chat")
			sendVerification(t, s, claim, guildVerification{Key: r.Key, Version: r.Version, State: "waiting", Text: "No further receipts."})
			check := readAutonomous(t, s, claim["id"].(string))
			if v := readAttention(t, s, admin, 1)[0].Verification; !check.InterruptedAdvice || v == nil || v.State != "waiting" {
				t.Fatal("expected current private advice")
			}
			switch mode {
			case "evidence":
				call(t, s, "comments.create", evidenceCommentInput(r, "Changed evidence"))
			case "unlinked":
				_, report := workspaceFixture()
				if err := s.LinkWorkspace(admin, o.Installation.ID, WorkspaceLink{ProjectID: r.BaseID}, report.Sources[0].ID); err != nil {
					t.Fatal(err)
				}
			case "renamed source":
				_, report := workspaceFixture()
				report.Sources[0].Label = "alternate/project"
				report.Bound = []WorkspaceBinding{{r.BaseID, "managed", report.Sources[0].ID}}
				if _, err := s.ReportWorkspaces(admin.ID, "worker", o, report); err != nil {
					t.Fatal(err)
				}
			case "revoked":
				setHiringDelegation(t, s, false, 1)
				setHiringDelegation(t, s, true, 2)
			case "report grant":
				changeRecovery(t, s, check.VerificationOf, func(j *GuildJob) { j.DelegationVersion++ })
			case "report owner":
				changeRecovery(t, s, check.VerificationOf, func(j *GuildJob) { j.Owner = "other" })
			case "report installation":
				changeRecovery(t, s, check.VerificationOf, func(j *GuildJob) { j.InstallationID = strings.Repeat("c", 32) })
			case "target removed":
				changeRecovery(t, s, check.VerificationOf, func(j *GuildJob) { j.BriefTargets = nil })
			}
			if readAttention(t, s, admin, 1)[0].Verification != nil {
				t.Fatal("stale private finding still visible")
			}
		})
	}
}

func TestInterruptedReverificationRequiresRelatedReceipt(t *testing.T) {
	s, first := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	idleBlock(t, s)
	r := call(t, s, "records.save", Record{BaseID: first.BaseID, Kind: "task", Title: "Check downstream work", Description: "Inspect the result of " + first.Key, Status: "backlog", Priority: "normal", Assignees: []string{"writer"}}).(*Record)
	job := runnerClaim(t, s, "worker", idleOptions(), "task")
	recoveryEvent(t, s, job, codex.Event{Type: "error", Uncertain: true, Error: "interrupted"})
	src := readAutonomous(t, s, job["id"].(string))
	qa := verificationClaim(t, s)
	waiting := guildVerification{Key: r.Key, Version: r.Version, State: "waiting", Text: "No existing receipt yet."}
	sendVerification(t, s, qa, waiting, guildVerification{Key: first.Key, Version: first.Version, State: "waiting", Text: "Missing evidence.", Action: "A human decision is needed."})
	runnerClaim(t, s, "worker", idleOptions(), "")
	digest := strings.Repeat("b2", 32)
	queueLocalReview(t, s, first, digest)
	parent := runnerClaim(t, s, "worker", idleOptions(), "task")
	recoveryEvent(t, s, parent, localReviewEvent(digest))
	claim := runnerClaim(t, s, "worker", idleOptions(), "chat")
	check := readAutonomous(t, s, claim["id"].(string))
	if check.InterruptedAdvice || !check.NoReplay || check.EvidenceFrom != src.ID || claim["reviewOnly"] != true || claim["executionAllowed"] != nil {
		t.Fatal("missing independent delegated recheck")
	}
	sendVerification(t, s, claim, waiting)
	if after := readAutonomous(t, s, src.ID); after.Version != src.Version || after.State != "uncertain" {
		t.Fatal("interrupted task was repeated")
	}
	runnerClaim(t, s, "worker", idleOptions(), "")
}
