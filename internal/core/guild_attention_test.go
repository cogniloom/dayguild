package core

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

type attentionSnapshot struct {
	guildAttentionDetail
	ID, RecordID, ProjectID, ProjectName, State, Text string
}

func readAttention(t *testing.T, s *Service, p Principal, n int) []attentionSnapshot {
	t.Helper()
	view, err := s.GuildView(p)
	if err != nil {
		t.Fatal(err)
	}
	var items []attentionSnapshot
	raw := mustJSON(view["attention"])
	if err := json.Unmarshal(raw, &items); err != nil || items == nil || len(items) != n {
		t.Fatalf("want %d attention items; got %s (%v)", n, raw, err)
	}
	return items
}

func TestGuildAttentionCurrentBeyondHistory(t *testing.T) {
	s, r := pauseGuildFixture(t)
	id := blockForEvidence(t, s)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		for range 101 {
			j := assignmentJob(admin.ID, r, "reviewer")
			j.State = "cancelled"
			if err := tx.put(guildRun, j); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	view, err := s.GuildView(admin)
	if err != nil || strings.Contains(string(mustJSON(view["jobs"])), id) {
		t.Fatal("wrong history window", err)
	}
	item := readAttention(t, s, admin, 1)[0]
	if item.ID != id || item.ProjectID != r.BaseID || item.ProjectName == "" || item.Title != r.Title || item.RecordVersion != r.Version || item.Key != r.Key || item.AgentName == "" || item.State != "blocked" || !item.AwaitEvidence {
		t.Fatalf("missing evidence action: %+v", item)
	}
	readOnly := admin
	readOnly.TokenScope = "read"
	readAttention(t, s, readOnly, 0)
	setGuildPause(t, s, r.BaseID, true)
	readAttention(t, s, admin, 0)
	setGuildPause(t, s, r.BaseID, false)
	readAttention(t, s, admin, 1)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		return tx.put(guildRun, assignmentJob("another", r, "writer"))
	}); err != nil {
		t.Fatal(err)
	}
	readAttention(t, s, admin, 0)
	if _, err := s.GuildAction(admin, "job", GuildAction{Action: "retry", ID: id, Version: item.Version, RecordVersion: r.Version}); StatusOf(err) != 409 {
		t.Fatal("retried superseded work", err)
	}
}

func TestGuildAttentionOnlyMemberActions(t *testing.T) {
	s, _, answer := blockedDecisionFixture(t)
	readAttention(t, s, admin, 0)
	if _, err := s.GuildAnswerDecision(admin, answer); err != nil {
		t.Fatal(err)
	}
	readAttention(t, s, admin, 0)
	s, _ = hiringFixture(t, true)
	pendingHire(t, s)
	readAttention(t, s, admin, 0)
	s, r := hiringFixture(t, false)
	author := claimAutonomous(t, s)
	completeAutonomous(t, s, author, "block", "Missing schedule.")
	readAttention(t, s, admin, 0) // Dawn can still intervene
	dawn := claimAutonomous(t, s)
	readAttention(t, s, admin, 0)
	completeAutonomous(t, s, dawn, "block", "Please supply the schedule.")
	readAttention(t, s, admin, 1)
	r.Title = "Changed"
	call(t, s, "records.save", r)
	readAttention(t, s, admin, 0)
}

func TestGuildAttentionActions(t *testing.T) {
	for _, state := range []string{"blocked", "review", "failed", "uncertain"} {
		t.Run(state, func(t *testing.T) {
			s, r := pauseGuildFixture(t)
			id := blockForEvidence(t, s)
			if err := s.Store.Write(admin, func(tx *Tx) error {
				j, e := get[GuildJob](tx, guildRun, id)
				if e != nil {
					return e
				}
				j.State, j.Turns = state, 8
				return tx.put(guildRun, j)
			}); err != nil {
				t.Fatal(err)
			}
			item := readAttention(t, s, admin, 1)[0]
			if item.AwaitEvidence || item.Version <= 0 || item.State != state {
				t.Fatal("turn budget not respected", item)
			}
			action := GuildAction{Action: "retry", ID: id, Version: item.Version + 1, RecordVersion: r.Version}
			if state == "review" {
				action.Action = "approve"
			}
			if _, err := s.GuildAction(admin, "job", action); StatusOf(err) != 409 {
				t.Fatal("wrong version", err)
			}
			action.Version = item.Version
			action.RecordVersion++
			if _, err := s.GuildAction(admin, "job", action); StatusOf(err) != 409 {
				t.Fatal("wrong task", err)
			}
			action.RecordVersion = r.Version
			if _, err := s.GuildAction(admin, "job", action); err != nil {
				t.Fatal(err)
			}
			readAttention(t, s, admin, 0)
			if _, err := s.GuildAction(admin, "job", action); StatusOf(err) != 409 {
				t.Fatal("duplicate action", err)
			}
		})
	}
}

func TestGuildAttentionExcludedDuringRecovery(t *testing.T) {
	s, _ := pauseGuildFixture(t)
	id := legacyTimeout(t, s)
	check := receipt(t, s, codex.ReceiptAborted)
	readAttention(t, s, admin, 0) // receipt check in progress
	applyReceipt(t, s, check)
	readAttention(t, s, admin, 0) // safe automatic retry pending
	changeRecovery(t, s, id, func(j *GuildJob) { j.Recovery = recoveryLimit })
	item := readAttention(t, s, admin, 1)[0]
	if item.State != "uncertain" || item.ID != id || item.AwaitEvidence {
		t.Fatal("exhausted recovery hidden or treated as a comment request")
	}
}

func TestGuildAttentionApprovalRequiresDoneStatus(t *testing.T) {
	s, r := pauseGuildFixture(t)
	submitQueueResult(t, s, "complete", "")
	item := readAttention(t, s, admin, 1)[0]
	if err := s.Store.Write(admin, func(tx *Tx) error {
		b, e := get[Base](tx, "base", r.BaseID)
		if e != nil {
			return e
		}
		for i := range b.Statuses {
			if b.Statuses[i].Category == "done" {
				b.Statuses[i].Category = "active"
			}
		}
		return tx.put("base", b)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GuildAction(admin, "job", GuildAction{Action: "approve", ID: item.ID, Version: item.Version, RecordVersion: r.Version}); err == nil {
		t.Fatal("reported success even though issue could not be closed")
	}
	if current := readAttention(t, s, admin, 1)[0]; current.Version != item.Version || current.State != "review" {
		t.Fatal("failed approval removed the result")
	}
}

func TestWorkspaceAttentionWhenLinkedComputerCannotClaim(t *testing.T) {
	s, r := pauseGuildFixture(t)
	o, v := isolatedWorkspace(t, s, r.BaseID)
	readAttention(t, s, admin, 0)
	o.Isolation = false
	if _, e := s.ReportWorkspaces(admin.ID, "worker", o, v); e != nil {
		t.Fatal(e)
	}
	if entry := readAttention(t, s, admin, 1)[0]; !strings.Contains(entry.WorkspaceWait, "mode") || entry.AwaitEvidence {
		t.Fatal(entry)
	}
	o.Isolation = true
	v.Sources = nil
	v.Bound = nil
	if _, e := s.ReportWorkspaces(admin.ID, "worker", o, v); e != nil {
		t.Fatal(e)
	}
	if entry := readAttention(t, s, admin, 1)[0]; !strings.Contains(entry.WorkspaceWait, "unavailable") {
		t.Fatal(entry)
	}
}
