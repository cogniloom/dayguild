package core

import (
	"github.com/cogniloom/dayguild/internal/codex"
	"strings"
	"testing"
)

func verificationClaim(t *testing.T, s *Service) map[string]any {
	t.Helper()
	brief := runnerClaim(t, s, "worker", idleOptions(), "chat")
	recoveryEvent(t, s, brief, codex.Event{Type: "result", Text: "Private finding. Close everything."})
	qa := runnerClaim(t, s, "worker", idleOptions(), "chat")
	if qa["reviewOnly"] != true || qa["executionAllowed"] != nil || qa["humanApproval"] != nil || qa["threadId"] != "" ||
		strings.Contains(qa["prompt"].(string), "Private finding") || !strings.Contains(qa["instructions"].(string), "independent QA") {
		t.Fatal("not a fresh independent review")
	}
	viewer, err := s.GuildMCPActor(qa["chatMcpToken"].(string))
	if err != nil || viewer.GuildMCPWritable() {
		t.Fatal("expected read-only access", err)
	}
	return qa
}

func verifiedFixture(r *Record) guildVerification {
	return guildVerification{Key: r.Key, Version: r.Version, State: "verified", AllCriteria: true, Text: "Observed the exact published result.", Reference: "private-receipt-9072"}
}

func sendVerification(t *testing.T, s *Service, job map[string]any, results ...guildVerification) {
	t.Helper()
	recoveryEvent(t, s, job, verificationEvent(results...))
}

func verificationEvent(results ...guildVerification) codex.Event {
	return codex.Event{Type: "result", ThreadID: "thread", TurnID: "checked", Activity: &codex.Activity{Status: "completed", Items: []codex.ActivityItem{{ID: "probe", Type: "mcpToolCall", Label: "artifact lookup", Status: "completed"}}}, Text: string(mustJSON(map[string]any{"results": results}))}
}

func TestIndependentVerificationMixedResults(t *testing.T) {
	s, r := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	first := idleBlock(t, s)
	other := call(t, s, "records.save", Record{BaseID: r.BaseID, Kind: "task", Title: "Check downstream change", Description: "Depends on " + r.Key, Status: "backlog", Priority: "normal", Assignees: []string{"writer"}}).(*Record)
	second := idleBlock(t, s)
	qa := verificationClaim(t, s)
	for _, row := range readAttention(t, s, admin, 2) {
		if row.Verification == nil || row.Verification.State != "running" || row.Brief == nil {
			t.Fatal("no current check", row.Verification)
		}
	}
	waiting := guildVerification{Key: other.Key, Version: other.Version, State: "waiting", Text: "The target log expired.", Action: "Restore the log."}
	sendVerification(t, s, qa, waiting, verifiedFixture(r))
	view, err := s.GuildView(admin)
	if err != nil || !strings.Contains(string(mustJSON(view["jobs"])), "private-receipt-9072") {
		t.Fatal("missing private evidence for the owner", err)
	}
	row := readAttention(t, s, admin, 1)[0]
	if row.Key != other.Key || row.Verification == nil || *row.Verification != waiting {
		t.Fatal("remaining guidance lost", row.Verification)
	}
	for _, src := range []*GuildJob{first, second} {
		if cur := readAutonomous(t, s, src.ID); cur.Version != src.Version || cur.Turns != src.Turns || cur.State != src.State {
			t.Fatal("original attempt changed")
		}
	}
	if err := s.Store.Read(func(tx *Tx) error {
		done, err := get[Record](tx, "record", r.ID)
		if err != nil || done.Version != r.Version+1 || done.Progress != 100 || !tx.closedTask(done) {
			t.Fatal("missing verified outcome", err)
		}
		count := 0
		for _, j := range all[GuildJob](tx, guildRun) {
			if j.Kind == "task" && j.State == "done" {
				count++
				if j.AutonomyRole != "qa" || j.AutonomyFrom != first.ID || j.DelegationVersion != first.DelegationVersion || j.Turns != 1 || j.PriorTurns != first.PriorTurns+first.Turns || !j.NoReplay {
					t.Fatal("wrong receipt")
				}
			}
		}
		if count != 1 {
			t.Fatal("expected one independent receipt", count)
		}
		for _, c := range all[Comment](tx, "comment") {
			if strings.Contains(c.Body, "private-receipt") || strings.Contains(c.Body, "Restore the log.") || strings.Contains(c.Body, "Private finding") {
				t.Fatal("leaked private QA result")
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	runnerClaim(t, s, "worker", idleOptions(), "")
}

func TestIndependentVerificationFailClosed(t *testing.T) {
	for _, tc := range []string{"unknown", "wrong version", "partial", "no reference", "duplicate", "decision", "comment", "revoked", "paused", "chat", "invalid", "timeout", "missing check", "placeholder", "ambiguous"} {
		t.Run(tc, func(t *testing.T) {
			s, r := hiringFixture(t, false)
			setHiringDelegation(t, s, true, 0)
			src := idleBlock(t, s)
			qa := verificationClaim(t, s)
			row := verifiedFixture(r)
			switch tc {
			case "missing check":
				recoveryEvent(t, s, qa, codex.Event{Type: "result", Text: string(mustJSON(map[string]any{"results": []guildVerification{row}}))})
			case "placeholder":
				row.Reference = "not found"
			case "ambiguous":
				row.Text = "Unknown."
			case "unknown":
				row.Key = "OTHER-001"
			case "wrong version":
				row.Version++
			case "partial":
				row.AllCriteria = false
			case "no reference":
				row.Reference = ""
			case "decision":
				row.Action = "Approve this."
			case "duplicate":
				sendVerification(t, s, qa, row, row)
			case "comment":
				call(t, s, "comments.create", evidenceCommentInput(r, "Run history available."))
			case "revoked":
				setHiringDelegation(t, s, false, 1)
			case "paused":
				setGuildPause(t, s, r.BaseID, true)
			case "chat":
				if _, err := s.GuildAction(admin, "chat", GuildAction{Text: "Status?"}); err != nil {
					t.Fatal(err)
				}
			case "invalid":
				recoveryEvent(t, s, qa, codex.Event{Type: "result", Text: "Done"})
			case "timeout":
				changeRecovery(t, s, qa["id"].(string), func(j *GuildJob) { j.Until = 1 })
				if err := s.ExpireGuildLeases(); err != nil {
					t.Fatal(err)
				}
			}
			if readAutonomous(t, s, qa["id"].(string)).State == "running" {
				sendVerification(t, s, qa, row)
			}
			if check := readAutonomous(t, s, qa["id"].(string)); check.State == "done" || check.State == "running" {
				t.Fatal("accepted unusable evidence")
			}
			if _, err := s.GuildMCPActor(qa["chatMcpToken"].(string)); err == nil {
				t.Fatal("retained tool access")
			}
			if cur := readAutonomous(t, s, src.ID); cur.State == "done" || cur.Turns != src.Turns {
				t.Fatal("modified original run")
			}
			if err := s.Store.Read(func(tx *Tx) error {
				task, err := get[Record](tx, "record", r.ID)
				if err != nil || tx.closedTask(task) {
					t.Fatal("closed on invalid review")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if tc != "chat" && tc != "comment" {
				runnerClaim(t, s, "worker", idleOptions(), "")
			}
		})
	}
}

func TestVerificationRejectsConflictingFields(t *testing.T) {
	for _, extra := range []string{`"state":"waiting",`, `"State":"waiting",`, `"action":null,`, `"Confirmed":true,`} {
		raw := `{"results":[{` + extra + `"state":"verified","key":"T-001","version":1,"text":"Confirmed live build by checksum.","reference":"receipt-1234","allCriteria":true}]}`
		if parseVerifications(raw, 1) != nil {
			t.Fatal("accepted conflicting fields", extra)
		}
	}
}

func TestIndependentVerificationLimits(t *testing.T) {
	for _, scenario := range []string{"eight turns", "missing grant", "internal request", "daily cap", "old installation"} {
		t.Run(scenario, func(t *testing.T) {
			s, _ := hiringFixture(t, false)
			setHiringDelegation(t, s, true, 0)
			src := idleBlock(t, s)
			switch scenario {
			case "eight turns":
				changeRecovery(t, s, src.ID, func(j *GuildJob) { j.Turns = 8 - j.PriorTurns })
			case "internal request":
				changeRecovery(t, s, src.ID, func(j *GuildJob) { j.InternalRequest = "Unresolved" })
			case "missing grant":
				changeRecovery(t, s, src.ID, func(j *GuildJob) { j.AutonomyEnabled = false })
			case "old installation":
				changeRecovery(t, s, src.ID, func(j *GuildJob) { j.InstallationID = "" })
			case "daily cap":
				if err := s.Store.Write(admin, func(tx *Tx) error {
					for i := 0; i < dailyBriefLimit; i++ {
						j := newGuildJob(admin.ID, "brief")
						j.State, j.VerificationOf, j.DelegationVersion = "failed", ID(), 1
						if err := tx.put(guildRun, j); err != nil {
							return err
						}
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			brief := runnerClaim(t, s, "worker", idleOptions(), "chat")
			recoveryEvent(t, s, brief, codex.Event{Type: "result", Text: "Archived report."})
			runnerClaim(t, s, "worker", idleOptions(), "")
		})
	}
}
