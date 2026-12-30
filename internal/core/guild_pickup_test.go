package core

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
)

func checkPickup(t *testing.T, s *Service, r *Record, id, needs string, working bool) guildPickup {
	t.Helper()
	view, err := s.GuildView(admin)
	if err != nil {
		t.Fatal(err)
	}
	var jobs []struct {
		ID      string
		Working bool
		Pickup  *guildPickup
	}
	if err := json.Unmarshal(mustJSON(view["jobs"]), &jobs); err != nil {
		t.Fatal(err)
	}
	var receipt *guildPickup
	for _, row := range jobs {
		if row.ID == id {
			receipt = row.Pickup
			if row.Working != working {
				t.Fatal("lease, readiness and actual worker progress were conflated")
			}
		}
	}
	if receipt == nil || receipt.ClaimedAt == "" {
		t.Fatal("missing lease time")
	}
	chat := newGuildJob(admin.ID, "chat")
	chat.AgentMCP = true
	if err := s.Store.Read(func(tx *Tx) error {
		v, err := tx.dawnLookup(admin, chat, "TST", r.Key)
		if err != nil {
			return err
		}
		row := v.(dawnLookupResult).Projects[0].Sample[0]
		if row.MemberPickup == nil || *row.MemberPickup != *receipt || row.MemberRunNeeds != needs ||
			strings.Contains(string(mustJSON(row)), "private-") {
			t.Fatal("unsafe or inaccurate project_status pickup evidence")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, at := range []string{receipt.ClaimedAt, receipt.ReadyAt, receipt.TurnStartedAt} {
		if at != "" {
			if _, err := time.Parse(time.RFC3339Nano, at); err != nil {
				t.Fatal(err)
			}
		}
	}
	return *receipt
}

func TestGuildPickupProgress(t *testing.T) {
	s, r := hiringFixture(t, false)
	c := claimQueueTask(t, s)
	id := c["id"].(string)
	claimed := checkPickup(t, s, r, id, "worker confirmation", false)
	if claimed.ReadyAt != "" || claimed.TurnStartedAt != "" {
		t.Fatal("inferred progress from a claim")
	}
	recoveryEvent(t, s, c, codex.Event{Type: "heartbeat"})
	recoveryEvent(t, s, c, codex.Event{Type: "progress", Text: "Codex is working"})
	if got := checkPickup(t, s, r, id, "worker confirmation", false); got != claimed {
		t.Fatal("unconfirmed event advanced the receipt")
	}
	checkTaskMetrics(t, s, admin, 5, 1, 0, 0)
	readyEvent := codex.Event{Type: "progress", ThreadID: "private-thread"}
	recoveryEvent(t, s, c, readyEvent)
	ready := checkPickup(t, s, r, id, "turn start", false)
	if ready.ClaimedAt != claimed.ClaimedAt || ready.ReadyAt == "" || ready.TurnStartedAt != "" {
		t.Fatal("readiness incorrectly counted as a turn")
	}
	recoveryEvent(t, s, c, readyEvent)
	recoveryEvent(t, s, c, codex.Event{Type: "heartbeat"})
	if got := checkPickup(t, s, r, id, "turn start", false); got != ready {
		t.Fatal("duplicate readiness changed its timestamp")
	}
	checkTaskMetrics(t, s, admin, 5, 1, 0, 0)
	turn := codex.Event{Type: "progress", ThreadID: "private-thread", TurnID: "private-turn"}
	wrong := turn
	wrong.ID, wrong.Lease, wrong.ThreadID = id, c["lease"].(string), "other"
	if err := s.GuildEvent(admin.ID, "worker", wrong); StatusOf(err) != 409 {
		t.Fatal("wrong thread confirmed a turn", err)
	}
	if got := checkPickup(t, s, r, id, "turn start", false); got != ready {
		t.Fatal("rejected event advanced pickup")
	}
	recoveryEvent(t, s, c, turn)
	started := checkPickup(t, s, r, id, "", true)
	if started.ClaimedAt != claimed.ClaimedAt || started.ReadyAt != ready.ReadyAt || started.TurnStartedAt == "" {
		t.Fatal("missing turn confirmation")
	}
	checkTaskMetrics(t, s, admin, 5, 1, 1, 0)
	recoveryEvent(t, s, c, turn)
	recoveryEvent(t, s, c, codex.Event{Type: "heartbeat"})
	if got := checkPickup(t, s, r, id, "", true); got != started {
		t.Fatal("duplicate progress advanced pickup")
	}
	feed, err := s.GuildActivity(admin)
	if err != nil || feed.LastProgress != "" || !strings.Contains(string(mustJSON(feed)), "started a Codex turn") {
		t.Fatal("turn receipt lost or counted as a completed tool check", err)
	}
	recoveryEvent(t, s, c, codex.Event{Type: "error", Error: "private-error"})
	if got := checkPickup(t, s, r, id, "check outcome", false); got != started {
		t.Fatal("failed run lost its receipt")
	}
}

func TestGuildPickupLeaseIsolation(t *testing.T) {
	s, r := hiringFixture(t, false)
	first := claimQueueTask(t, s)
	id := first["id"].(string)
	progress := codex.Event{Type: "progress", ThreadID: "private-thread", TurnID: "private-turn"}
	recoveryEvent(t, s, first, progress)
	old := checkPickup(t, s, r, id, "", true)
	if old.ReadyAt != "" {
		t.Fatal("inferred a missing ready event")
	}
	completeAutonomous(t, s, first, "continue", "Confirm the remaining dates.")
	if j := readAutonomous(t, s, id); j.visiblePickup() != nil {
		t.Fatal("checkpoint showed pickup for an unclaimed turn")
	}
	next := claimQueueTask(t, s)
	if next["id"] != id || next["lease"] == first["lease"] {
		t.Fatal("expected a fresh lease")
	}
	progress.ID, progress.Lease = id, first["lease"].(string)
	if err := s.GuildEvent(admin.ID, "worker", progress); StatusOf(err) != 409 {
		t.Fatal("superseded lease changed progress", err)
	}
	fresh := checkPickup(t, s, r, id, "worker confirmation", false)
	if fresh.ClaimedAt == old.ClaimedAt || fresh.TurnStartedAt != "" || fresh.ReadyAt != "" {
		t.Fatal("old receipt carried into a fresh lease")
	}
	// Older workers can still deliver a normal terminal result, without
	// inventing a start timestamp when no progress event arrived.
	completeAutonomous(t, s, next, "block", "The source file is missing.")
	if got := checkPickup(t, s, r, id, "", false); got != fresh {
		t.Fatal("legacy result fabricated a pickup")
	}
	if _, err := s.GuildAction(admin, "job", GuildAction{Action: "retry", ID: id}); err != nil {
		t.Fatal(err)
	}
	if j := readAutonomous(t, s, id); j.visiblePickup() != nil {
		t.Fatal("old receipt visible after retry")
	}
}

func TestGuildPickupRequiresWinningPairing(t *testing.T) {
	s, r := hiringFixture(t, false)
	workers := failureRunners(t, s)
	winner, claim := raceForTask(t, s, workers)
	owner, other := workers[winner], workers[1-winner]
	if _, err := s.GuildChat(admin, GuildAction{Text: "Check " + r.Key}); err != nil {
		t.Fatal(err)
	}
	chat := runnerClaim(t, s, other.key, other.options, "chat")
	token := chat["chatMcpToken"].(string)
	progress := codex.Event{Type: "progress", ID: claim["id"].(string), Lease: claim["lease"].(string), ThreadID: "private-thread", TurnID: "private-turn"}
	check := func(started bool) {
		t.Helper()
		result, err := s.GuildChatMCP(token, true, "TST", r.Key)
		if err != nil {
			t.Fatal(err)
		}
		row := result.(dawnLookupResult).Projects[0].Sample[0]
		if row.Key != r.Key || row.MemberPickup == nil || (row.MemberPickup.TurnStartedAt != "") != started ||
			strings.Contains(string(mustJSON(row)), "private-") || strings.Contains(string(mustJSON(row)), progress.Lease) {
			t.Fatal("incorrect or unsafe pickup in the active conversation")
		}
	}
	if err := s.GuildEvent(admin.ID, other.key, progress); StatusOf(err) != 409 {
		t.Fatal("another pairing acknowledged the assignment", err)
	}
	check(false)
	if err := s.GuildEvent(admin.ID, owner.key, progress); err != nil {
		t.Fatal(err)
	}
	check(true)
}
