package core

import (
	"strings"

	"github.com/cogniloom/dayguild/internal/codex"
)

// Server times for one lease. Neither a persisted thread nor a heartbeat
// proves that the worker received a new assignment or started a new turn.
type guildPickup struct {
	ClaimedAt     string `json:"claimedAt,omitempty"`
	ReceivedAt    string `json:"receivedAt,omitempty"`
	ReadyAt       string `json:"readyAt,omitempty"`
	TurnStartedAt string `json:"turnStartedAt,omitempty"`
}

// Called only after checking owner, lease, thread, turn and assignment.
// Connect emits thread-only progress before turn/start and both IDs after
// Codex accepts the turn. Keep the first evidence of each stage. A legacy
// worker can omit either report without losing its lease or terminal result.
func (j *GuildJob) recordPickup(v codex.Event) {
	if j.Pickup == nil || v.Type != "progress" || strings.TrimSpace(v.ThreadID) == "" || j.Pickup.TurnStartedAt != "" {
		return
	}
	if strings.TrimSpace(v.TurnID) != "" {
		j.Pickup.TurnStartedAt = Now()
	} else if j.Pickup.ReadyAt == "" && j.TurnID == "" {
		j.Pickup.ReadyAt = Now()
	}
}

func (j *GuildJob) visiblePickup() *guildPickup {
	if j.State == "queued" || j.Turns == 0 {
		return nil
	}
	return j.Pickup
}

// Keep execution and lease authorization independent of progress reporting.
func (j *GuildJob) confirmedWorking(now int64) bool {
	return j.activelyWorking(now) && j.Pickup != nil && j.Pickup.TurnStartedAt != ""
}
