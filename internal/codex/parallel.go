package codex

import (
	"context"
	"time"
)

const MaxParallelism = 4

// CanOverlap applies the same exclusion rules at claim time and locally
// while a previous lease might still be winding down. Account and thread
// management are exclusive. Chat shares one active conversation.
func (j Job) CanOverlap(other Job) bool {
	if j.ID == other.ID || j.ThreadID != "" && j.ThreadID == other.ThreadID {
		return false
	}
	switch {
	case j.Kind == "task" && other.Kind == "task":
		if j.ProjectID == "" || other.ProjectID == "" || j.RecordID != "" && j.RecordID == other.RecordID {
			return false
		}
		if j.ProjectID != other.ProjectID {
			return j.WorkspaceSourceID == "" || j.WorkspaceSourceID != other.WorkspaceSourceID
		}
		// Only separate issue checkouts on the same verified source can
		// run side by side. A QA or handoff run reuses its issue checkout.
		return j.Isolated && other.Isolated && j.RecordID != "" && other.RecordID != "" &&
			j.WorkspaceSourceID != "" && j.WorkspaceSourceID == other.WorkspaceSourceID
	case j.Kind == "chat" && other.Kind == "task", j.Kind == "task" && other.Kind == "chat":
		return true
	default:
		return false
	}
}

func (w *Worker) waitForWorkspace(ctx context.Context, j Job, running map[string]Job, done <-chan string) bool {
	if len(running) == 0 {
		return ctx.Err() == nil
	}
	if _, duplicate := running[j.Lease]; duplicate {
		return false
	}
	free := func() bool {
		for _, other := range running {
			if !j.CanOverlap(other) {
				return false
			}
		}
		return true
	}
	if free() {
		return ctx.Err() == nil
	}
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for !free() {
		select {
		case <-ctx.Done():
			return false
		case lease := <-done:
			delete(running, lease)
		case <-ticker.C:
			if w.event(ctx, j, Event{Type: "heartbeat"}) != nil {
				return false
			}
		}
	}
	// The pending job may have been cancelled while we waited.
	return ctx.Err() == nil && w.event(ctx, j, Event{Type: "heartbeat"}) == nil
}
