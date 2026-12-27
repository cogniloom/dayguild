package core

import (
	"github.com/cogniloom/dayguild/internal/codex"
	"sort"
	"time"
)

// A fresh lease costs a turn even when Codex failed before tool execution.
// Cap retries independently of the assignment's total eight-turn limit.
var recoveryDelay = [...]int64{30, 120, 600}

const (
	recoveryStartup = "before_start"
	recoveryCheck   = "inspect"
	recoveryLimit   = "limit"
)

func (j *GuildJob) safeFailure() bool {
	switch j.Recovery {
	case recoveryStartup, codex.ReceiptMissingHost, codex.ReceiptAborted:
		return true
	}
	return false
}

func (j *GuildJob) scheduleRecovery(reason string, failedAt int64) {
	if j.RecoveryCount >= len(recoveryDelay) || j.PriorTurns+j.Turns >= 8 {
		j.Recovery, j.RecoverAt = recoveryLimit, 0
		return
	}
	j.Recovery, j.RecoverAt = reason, failedAt+recoveryDelay[j.RecoveryCount]
}

// The worker waits for the server to acknowledge its first progress event
// before turn/start. Until then an expired lease cannot have run a command.
// Once acknowledged, a missing heartbeat alone proves nothing.
func (j *GuildJob) expireLease(t *Tx, msg string) error {
	if j.RecoveryPair != "" && !j.NoReplay && j.Question == nil && j.Pending == nil && j.Turns == 1 {
		if j.StartPending && j.ThreadID == "" && j.TurnID == "" {
			j.scheduleRecovery(recoveryStartup, time.Now().Unix())
		} else if j.ThreadID != "" && j.TurnID != "" && j.noToolActivity() {
			j.Recovery = recoveryCheck
		}
	}
	return j.finish(t, "uncertain", msg)
}

func (j *GuildJob) noToolActivity() bool {
	return j.Activity == nil || len(j.Activity.Items) == 0 && j.Activity.Diff == ""
}

func (j *GuildJob) needsReceipt(now int64) bool {
	if j.NoReplay || !j.noToolActivity() || j.ThreadID == "" || j.TurnID == "" || j.RecoverAt > now || j.RecoveryChecks >= 3 {
		return false
	}
	if j.Recovery != recoveryCheck && j.Recovery != "" && j.Recovery != codex.ReceiptUnknown {
		return false
	}
	// Legacy timeouts have no structured worker signal. Only inspect the
	// exact transport status. Text never authorizes a retry.
	return j.State == "blocked" && j.AwaitEvidence || j.State == "uncertain" && (j.Recovery == recoveryCheck || j.Recovery == codex.ReceiptUnknown || j.RecoveryPair == "" && j.Text == "Codex did not respond in time")
}

func (t *Tx) recoveryRecord(j *GuildJob, a *GuildPrivate) *Record {
	if j == nil || j.Owner != a.ID || j.Kind != "task" || j.Turns != 1 || j.NoReplay || j.Lease != "" ||
		len(j.LiveReplies) > 0 || j.InternalRequest != "" || j.LastCheckpoint != "" ||
		j.RecoveryPair != "" && j.RecoveryPair != a.recoveryPairFor(j.Runner) ||
		!j.noToolActivity() ||
		!(j.State == "failed" || j.State == "uncertain" || j.State == "blocked") {
		return nil
	}
	r, _ := t.autonomyEligible(j, a)
	if r == nil || j.State == "blocked" && decisionForRecord(j, r) != nil {
		return nil
	}
	return r
}

func (j *GuildJob) receiptCheck() codex.ReceiptCheck {
	return codex.ReceiptCheck{ID: j.ID, Version: j.Version, ThreadID: j.ThreadID, TurnID: j.TurnID}
}

// A receipt scan does not lease a task. Always recheck the newest attempt,
// source version, pairing and permissions when the report arrives and again
// when a replacement is actually claimed. No transcript reaches the server.
func (s *Service) GuildRecovery(id, token string, results []codex.ReceiptResult) error {
	if len(results) == 0 || len(results) > codex.ReceiptBatch {
		return Bad("Invalid receipt batch.")
	}
	return s.Store.Write(Principal{}, func(t *Tx) error {
		a, e := t.worker(id, token)
		if e != nil || !a.runnerAutonomy(a.runner) || a.runnerRecovery(a.runner) != "ready" || !a.Config.Background || !a.Config.Connected || a.Config.Mode != "byos" {
			return Forbidden()
		}
		latest := decisionCandidates(all[GuildJob](t, guildRun))
		now := time.Now().Unix()
		t.silent = true
		for _, result := range results {
			j, e := get[GuildJob](t, guildRun, result.ID)
			if e != nil || j.Owner != id || j.Runner != a.runner || j.receiptCheck() != result.ReceiptCheck || !j.needsReceipt(now) {
				continue
			}
			current := latest[decisionAssignment{j.RecordID, j.AgentID}]
			if current == nil || current.ID != j.ID || t.recoveryRecord(j, a) == nil {
				continue
			}
			j.RecoveryPair = a.recoveryPair()
			j.RecoveryChecks++
			j.RecoverAt = 0
			switch result.Verdict {
			case codex.ReceiptAborted, codex.ReceiptMissingHost:
				if result.Verdict == codex.ReceiptAborted && j.State != "uncertain" {
					j.Recovery = codex.ReceiptOther
					break
				}
				stamp, err := time.Parse(time.RFC3339Nano, j.UpdatedAt)
				failed := now
				if err == nil && stamp.Unix() < now {
					failed = stamp.Unix()
				}
				j.scheduleRecovery(result.Verdict, failed)
			case codex.ReceiptOther:
				j.Recovery = codex.ReceiptOther
			case codex.ReceiptUnknown:
				j.Recovery = codex.ReceiptUnknown
				if j.RecoveryChecks < 3 {
					j.RecoverAt = now + recoveryDelay[j.RecoveryChecks-1]
				}
			default:
				return Bad("Unknown receipt result.")
			}
			if err := t.put(guildRun, j); err != nil {
				return err
			}
			if j.State == "uncertain" && (j.Recovery == codex.ReceiptOther || j.Recovery == codex.ReceiptUnknown && j.RecoveryChecks >= 3) {
				if err := t.notice(j.Owner, j.projectID(t), "Check interrupted run", "The worker could not rule out prior action. Review the result in Dawn before retrying."); err != nil {
					return err
				}
			}
			if j.Recovery == recoveryLimit {
				if err := t.notice(j.Owner, j.projectID(t), "Recovery paused", "Automatic retries reached their limit. Check the latest attempt in Dawn."); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// Select at most one replacement per available slot, in the same serialized
// transaction as its claim. Keep the previous terminal result and its native IDs.
// A Dawn pass or a handoff never counts as proof that a tool started.
func (t *Tx) recoverRuntime(a *GuildPrivate, jobs []*GuildJob, now int64) (*GuildJob, []codex.ReceiptCheck) {
	var candidates []*GuildJob
	busy := map[string]bool{}
	for _, j := range jobs {
		if j.Owner == a.ID && j.State == "running" {
			busy[j.projectID(t)] = true
		}
	}
	for _, j := range decisionCandidates(jobs) {
		if j.Owner == a.ID && j.Runner == a.runner && (j.safeFailure() && j.RecoverAt <= now || j.needsReceipt(now)) {
			candidates = append(candidates, j)
		}
	}
	sort.Slice(candidates, func(i, k int) bool { return guildQueueLess(candidates[i], candidates[k]) })
	var checks []codex.ReceiptCheck
	for _, j := range candidates {
		r := t.recoveryRecord(j, a)
		if r == nil {
			continue
		}
		if !j.safeFailure() {
			if len(checks) < codex.ReceiptBatch {
				checks = append(checks, j.receiptCheck())
			}
			continue
		}
		if busy[r.BaseID] || j.RecoveryCount >= len(recoveryDelay) {
			continue
		}
		next := assignmentJob(j.Owner, r, j.AgentID)
		next.ID = ID()
		// Sort by when the retry became due, so a busy queue cannot push
		// it behind every newer assignment. Set the actual time on claim.
		next.At = time.Unix(j.RecoverAt, 0).UTC().Format(time.RFC3339Nano)
		next.continueRole(j)
		next.PriorTurns = j.PriorTurns + j.Turns
		next.MemoryGeneration = j.MemoryGeneration
		next.HandoffFrom, next.Trail = j.HandoffFrom, j.Trail
		next.DecisionFrom = j.DecisionFrom
		next.Coordinated = j.Coordinated
		next.Model, next.Effort = j.Model, j.Effort
		next.RecoveryCount, next.RecoveryFrom = j.RecoveryCount+1, j.ID
		return next, nil
	}
	return nil, checks
}

func (a *GuildPrivate) recoveryPair() string {
	return a.recoveryPairFor(a.runner)
}
func (a *GuildPrivate) recoveryPairFor(slot int) string {
	hash := a.WorkerHash
	if len(a.Runners) > 0 {
		if slot < 0 || slot >= len(a.Runners) {
			return ""
		}
		hash = a.Runners[slot].Hash
	}
	return HashToken("dayguild-recovery/" + hash)
}

// Keep private runner identifiers and local evidence out of the web feed.
// A waiting retry is not counted as executing.
func (t *Tx) recoveryStatus(j *GuildJob, a *GuildPrivate, now int64) string {
	if j.Recovery == recoveryLimit || j.Recovery == "stopped" {
		return j.Recovery
	}
	if j.safeFailure() {
		if a.runnerRecovery(j.Runner) != "ready" || !a.Config.Online || !a.runnerAutonomy(j.Runner) || t.recoveryRecord(j, a) == nil || a.usageWindowFull(now) {
			return "held"
		}
		return "waiting"
	}
	if j.Recovery == codex.ReceiptUnknown && j.RecoveryChecks >= 3 {
		return "unverified"
	}
	if (a.runnerRecovery(j.Runner) == "ready" && j.needsReceipt(now) || j.Recovery == recoveryCheck || j.Recovery == codex.ReceiptUnknown) && t.recoveryRecord(j, a) != nil {
		if a.runnerRecovery(j.Runner) != "ready" || !a.Config.Online || !a.runnerAutonomy(j.Runner) || a.usageWindowFull(now) {
			return "held"
		}
		return "checking"
	}
	if j.State == "uncertain" {
		return "unverified"
	}
	return ""
}
