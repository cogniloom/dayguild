package core

import (
	"testing"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
)

func TestGuildDeliveryAcknowledgement(t *testing.T) {
	s, r := hiringFixture(t, false)
	c := runnerClaim(t, s, "worker", idleOptions(), "task")
	if c["acknowledgePickup"] != true {
		t.Fatal("missing delivery request")
	}
	id := c["id"].(string)
	j := readAutonomous(t, s, id)
	for _, event := range []codex.Event{
		{ID: id, Lease: "previous", Type: "received"},
		{ID: id, Lease: j.Lease, Type: "received", TurnID: "private-turn"},
		{ID: id, Lease: j.Lease, Type: "received", Ack: "reply"},
	} {
		if err := s.GuildEvent(admin.ID, "worker", event); StatusOf(err) != 409 {
			t.Fatal("invalid acknowledgement", err)
		}
	}
	if row := readAutonomous(t, s, id); row.Pickup.ReceivedAt != "" {
		t.Fatal("invalid receipt persisted")
	}
	recoveryEvent(t, s, c, codex.Event{Type: "received"})
	got := checkPickup(t, s, r, id, "Codex readiness", false)
	if _, err := time.Parse(time.RFC3339Nano, got.ReceivedAt); err != nil || got.ReadyAt != "" || got.TurnStartedAt != "" {
		t.Fatal("incorrect receipt", err)
	}
	recoveryEvent(t, s, c, codex.Event{Type: "received"})
	after := readAutonomous(t, s, id)
	if *after.Pickup != got || after.StartPending != j.StartPending || j.LastWorkedAt != after.LastWorkedAt || after.Turns != j.Turns || after.NoReplay != j.NoReplay {
		t.Fatal("delivery acknowledgement changed the recovery fence or execution")
	}
	checkTaskMetrics(t, s, admin, 5, 1, 0, 0)
	recoveryEvent(t, s, c, codex.Event{Type: "progress", ThreadID: "th"})
	if ready := checkPickup(t, s, r, id, "turn start", false); ready.ReadyAt == "" || ready.ReceivedAt != got.ReceivedAt {
		t.Fatal("readiness lost delivery receipt")
	}
}
