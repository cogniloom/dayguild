package core

// Keep the previous message recognizable for assignments blocked before the
// worker was first enabled. Never use free-form model output as a retry signal.
const legacyBackgroundBlock = "Connect your own worker and enable background work, then retry."
const waitingForBackground = "Waiting for a connected worker with background work enabled. This assignment will start automatically."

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
	return j.Kind == "task" && j.State == "blocked" && j.Turns == 0 && j.WaitingForBackground
}

// Resume only explicitly waiting, unstarted jobs under their original owner.
// Never infer permission to run from an imported task or old worker message.
func (t *Tx) recoverAssignments(owner string, jobs []*GuildJob) ([]*GuildJob, error) {
	var queue []*GuildJob
	latest := decisionCandidates(jobs)
	for _, j := range jobs {
		if j.Owner != owner || !j.waitingForConnection() || latest[decisionAssignment{j.RecordID, j.AgentID}] != j {
			continue
		}
		if _, err := j.actor(t); err != nil {
			continue
		}
		j.State, j.Text, j.WaitingForBackground = "queued", "", false
		if err := t.put(guildRun, j); err != nil {
			return nil, err
		}
		queue = append(queue, j)
		if len(queue) == 8 {
			break
		}
	}
	return queue, nil
}
