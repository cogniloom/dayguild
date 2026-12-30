package core

import "slices"

const dawnAssignmentMessage = "Dawn coordinates this Guild. Choose an active specialist to own the work."

// Check the final assignment after rules have run, including records created
// without records.save. An ordinary edit may leave a legacy assignment alone.
// Reopening, converting a decision, or reassigning it requires a new owner.
func (t *Tx) checkDawnAssignment(r, old *Record) error {
	if r.Kind == "decision" || !hasString(r.Assignees, "dawn") || !t.dawnCoordinates() {
		return nil
	}
	if old != nil && old.Kind != "decision" && !t.closedTask(old) && slices.Equal(old.Assignees, r.Assignees) {
		return nil
	}
	return Bad(dawnAssignmentMessage)
}

// Leave old receipts and active leases intact. Only suppress a fresh turn
// executing as the original Dawn assignee. A specialist repair, coordinator
// consultation, or independent check has its own role and authorization.
func (j *GuildJob) heldDawnAssignment(t *Tx) bool {
	if j.Kind != "task" || j.AgentID != "dawn" || j.workerRole() != "dawn" || !t.dawnCoordinates() {
		return false
	}
	r, err := get[Record](t, "record", j.RecordID)
	return err == nil && r.Kind != "decision"
}

// Only a specialist-owned task can initiate a coordination pass in this
// mode. Keep the same check in the inbox and the dispatcher so a dormant
// assignment cannot hide a question by promising to consult itself.
func (t *Tx) canCoordinateTask(j *GuildJob, p Principal) bool {
	return (j.AgentID != "dawn" || !t.dawnCoordinates()) && t.canCoordinate(p)
}

// A specialist can request a private consultation, never transfer ownership
// to Dawn. Check the same constraints at prompt time and again on return.
func (t *Tx) canConsultDawn(j *GuildJob, a *GuildPrivate) bool {
	if j.Turns+j.PriorTurns >= 8 || !j.AutonomyEnabled || !a.runnerAutonomy(j.Runner) || j.workerRole() == "dawn" ||
		j.AutonomyRole != "" || j.RepairFrom != "" || j.Coordinated || len(j.Trail) >= 6 || hasString(j.Trail, "dawn") {
		return false
	}
	r, p := t.autonomyAssignment(j, a)
	return r != nil && r.Kind != "decision" && t.canCoordinate(p)
}
