package core

import "sort"

const claimBatchLimit = 8

// Keep the previous message recognizable for assignments blocked before the
// worker was first enabled. Never use free-form model output as a retry signal.
const legacyBackgroundBlock = "Connect your own worker and enable background work, then retry."
const waitingForBackground = "Waiting for a connected worker with background work enabled. This assignment will start automatically."
const usageWindowBlock = "Your Codex usage window is full. Refresh your connection and retry after the reset."

func assignmentJob(owner string, r *Record, agent string) *GuildJob {
	j := newGuildJob(owner, "task")
	j.AgentID, j.RecordID = agent, r.ID
	j.refreshAssignment(r)
	j.Trail = []string{agent}
	return j
}

func (j *GuildJob) refreshAssignment(r *Record) {
	j.Input = r.Key + " · " + r.Title
	j.SourceVersion = r.Version
}
func (j *GuildJob) waitingForConnection() bool {
	return j.Kind == "task" && j.State == "blocked" && j.Turns == 0 &&
		(j.WaitingForBackground || j.Text == legacyBackgroundBlock || j.Text == "An authorized connection is required.")
}

// Older releases blocked even the first claim on quota. Recover only the
// unchanged assignment that never obtained a lease.
func (j *GuildJob) unstartedUsageBlock(r *Record) bool {
	return j.Kind == "task" && j.State == "blocked" && j.Text == usageWindowBlock &&
		j.Turns == 0 && j.Deadline == 0 && j.LastWorkedAt == "" && j.SourceVersion == r.Version
}

// Called inside the same serialized write as the worker claim. A small batch
// leaves room for interactive requests and bounds catch-up after an import.
func (t *Tx) recoverAssignments(owner string, jobs []*GuildJob, autonomy bool) ([]*GuildJob, error) {
	u, err := get[User](t, "user", owner)
	if err != nil || !activeUser(u) {
		return nil, Forbidden()
	}
	type assignment struct{ record, agent string }
	latest := make(map[assignment]*GuildJob)
	live := make(map[assignment]bool)
	for _, j := range jobs {
		if j.Kind != "task" {
			continue
		}
		key := assignment{j.RecordID, j.AgentID}
		if j.live() {
			live[key] = true
		}
		if prev := latest[key]; prev == nil || prev.CreatedAt < j.CreatedAt {
			latest[key] = j
		}
	}
	records := all[Record](t, "record")
	sort.Slice(records, func(i, j int) bool {
		if records[i].CreatedAt == records[j].CreatedAt {
			return records[i].ID < records[j].ID
		}
		return records[i].CreatedAt < records[j].CreatedAt
	})
	var queue []*GuildJob
	for _, r := range records {
		if len(r.Assignees) == 0 || t.closedTask(r) || projectPaused(t, r.BaseID) {
			continue
		}
		for _, agent := range r.Assignees {
			key := assignment{r.ID, agent}
			if live[key] {
				continue
			}
			j := latest[key]
			if agent == "dawn" && r.Kind != "decision" && (j == nil || j.workerRole() == "dawn") && t.dawnCoordinates() {
				continue
			}
			if j == nil {
				// Imported assignments have no initiating session. Only the
				// Guild owner may adopt these, never another member's worker.
				if !principal(u).IsAdmin() {
					continue
				}
				j = assignmentJob(owner, r, agent)
			} else {
				if j.Owner != owner || j.AutonomyRole != "" && !autonomy {
					continue
				}
				if j.Text != usageWindowBlock && j.waitingForConnection() {
					j.refreshAssignment(r)
				} else if !j.unstartedUsageBlock(r) {
					continue
				}
				// Keep the initiating member, token scope and handoff trail.
				j.WaitingForBackground = false
				j.State, j.Text, j.At = "queued", "", Now()
			}
			if _, err := j.actor(t); err != nil {
				continue
			}
			if err := t.put(guildRun, j); err != nil {
				return nil, err
			}
			live[key] = true
			queue = append(queue, j)
			if len(queue) == claimBatchLimit {
				return queue, nil
			}
		}
	}
	return queue, nil
}
