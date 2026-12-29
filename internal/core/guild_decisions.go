package core

import (
	"sort"
	"strings"
)

// The original private run is the receipt. Saving an answer does not change
// the shared record or reassign work to another member's runner.
type guildDecisionReply struct {
	GuildDecisionPrompt
	ID            string
	RecordVersion int64
	Version       int64
	Answer        string
	AskedAt       string
	AnsweredAt    string
	FollowupID    string
	Unconfirmed   bool
	LiveTurn      string `json:"liveTurn,omitempty"`
	LiveRequest   string `json:"liveRequest,omitempty"`
}

type GuildDecision struct {
	guildRecommendation
	GuildDecisionPrompt
	Hire          *GuildHireProposal `json:"hire,omitempty"`
	ID            string             `json:"id"`
	Version       int64              `json:"version"`
	RecordID      string             `json:"recordId"`
	RecordVersion int64              `json:"recordVersion"`
	Key           string             `json:"key"`
	Title         string             `json:"title"`
	ProjectID     string             `json:"projectId"`
	ProjectName   string             `json:"projectName"`
	AgentID       string             `json:"agentId"`
	AgentName     string             `json:"agentName"`
	At            string             `json:"at"`
	Detail        string             `json:"detail,omitempty"`
	Answer        string             `json:"answer,omitempty"`
	AnsweredAt    string             `json:"answeredAt,omitempty"`
	FollowupID    string             `json:"followupId,omitempty"`
	FollowupState string             `json:"followupState,omitempty"`
	Followup      bool               `json:"followup,omitempty"`
}

type GuildDecisionAnswer struct {
	ID            string `json:"id"`
	Version       int64  `json:"version"`
	RecordVersion int64  `json:"recordVersion"`
	Answer        string `json:"answer"`
}

type decisionAssignment struct{ record, agent string }

// Check the full task history, including jobs outside Dawn's display window.
// A newer assignment or any live run for the pair supersedes an old blocker,
// even when the new assignment belongs to someone else.
func decisionCandidates(jobs []*GuildJob) map[decisionAssignment]*GuildJob {
	latest := make(map[decisionAssignment]*GuildJob)
	for _, j := range jobs {
		if j.Kind != "task" {
			continue
		}
		key := decisionAssignment{j.RecordID, j.AgentID}
		prev := latest[key]
		if prev == nil || (!prev.live() && (j.live() || j.At > prev.At || (j.At == prev.At && j.ID > prev.ID))) {
			latest[key] = j
		}
	}
	return latest
}

func (t *Tx) pendingDecision(p Principal, j *GuildJob) *GuildDecisionPrompt {
	if j.Owner != p.ID || j.Kind != "task" || j.State != "blocked" || j.Decision != nil || j.Turns == 0 || !p.CanWrite() || !t.canRecord(p, j.RecordID, true) {
		return nil
	}
	if _, e := j.actor(t); e != nil {
		return nil
	}
	if j.Hire != nil {
		if !j.canProposeHire(p, t.personal(p.ID)) {
			return nil
		}
		if _, exists := t.existingSpecialist(j, j.Hire); exists {
			return nil
		}
		return &GuildDecisionPrompt{Question: "Hire " + j.Hire.Name + " as " + j.Hire.Role + "?", Context: j.Hire.Reason}
	}
	r, e := get[Record](t, "record", j.RecordID)
	if e != nil {
		return nil
	}
	prompt := decisionForRecord(j, r)
	if prompt == nil || t.alreadyAnswered(j, prompt) {
		return nil
	}
	a := t.personal(p.ID)
	if t.investigateDecision(j, a, prompt) {
		if task, actor := t.autonomyEligible(j, a); task != nil && t.canCoordinate(actor) {
			return nil
		}
	}
	return prompt
}

// A question after an answer belongs to its original work. Trace only
// same-member handoffs, including ones predating the inbox. Never reuse
// the previous agent's answer as authority for the recipient.
func (t *Tx) isDecisionFollowup(j *GuildJob) bool {
	if j.Question != nil && j.Question.Approval != nil {
		return false
	}
	if len(j.LiveReplies) > 0 || j.DecisionFrom != "" {
		return true
	}
	if j.Kind != "task" {
		return false
	}
	r, err := get[Record](t, "record", j.RecordID)
	if err == nil && r.Kind == "decision" && strings.HasPrefix(strings.TrimSpace(r.Description), "Decision recorded\n") {
		return true
	}
	for depth := 0; j.HandoffFrom != "" && depth < 6; depth++ {
		prev, e := get[GuildJob](t, guildRun, j.HandoffFrom)
		if e != nil || prev.Owner != j.Owner || prev.RecordID != j.RecordID || prev.HandoffID != j.AgentID || prev.State != "handed_off" {
			break
		}
		if prev.DecisionFrom != "" || len(prev.LiveReplies) > 0 {
			return true
		}
		j = prev
	}
	return false
}

func (t *Tx) priorDecision(j *GuildJob) *GuildJob {
	if j.DecisionFrom == "" {
		return nil
	}
	// An evidence check may carry the same earlier answer. Trace its
	// original receipt without changing it or copying a different job's reply.
	for depth := 0; j.EvidenceFrom != "" || j.RecoveryFrom != ""; depth++ {
		if depth >= 8 {
			return nil
		}
		from := j.EvidenceFrom
		if j.RecoveryFrom != "" {
			from = j.RecoveryFrom
		}
		source, e := get[GuildJob](t, guildRun, from)
		if e != nil || (j.RecoveryFrom != "" && !source.safeFailure()) || (j.RecoveryFrom == "" && source.State != "blocked") || source.Owner != j.Owner || source.AgentID != j.AgentID || source.AutonomyRole != j.AutonomyRole ||
			source.RecordID != j.RecordID || source.SourceVersion != j.SourceVersion || source.DecisionFrom != j.DecisionFrom ||
			source.MemoryGeneration != j.MemoryGeneration || source.PriorTurns+source.Turns != j.PriorTurns {
			return nil
		}
		j = source
	}
	prev, e := get[GuildJob](t, guildRun, j.DecisionFrom)
	if e != nil || prev.Owner != j.Owner || prev.AgentID != j.AgentID || prev.AutonomyRole != j.AutonomyRole || prev.RecordID != j.RecordID || prev.SourceVersion != j.SourceVersion || prev.Decision == nil || prev.Decision.FollowupID != j.ID {
		return nil
	}
	return prev
}

// Suppress duplicate requests on the same assignment, without answering
// for the member or treating a changed set of choices as approval.
func (t *Tx) alreadyAnswered(j *GuildJob, prompt *GuildDecisionPrompt) bool {
	normalize := func(v string) string {
		return strings.ToLower(strings.Join(strings.Fields(strings.TrimRight(v, " ?？.!")), " "))
	}
	same := func(reply *guildDecisionReply) bool {
		if reply.Unconfirmed || reply.RecordVersion != j.SourceVersion || normalize(prompt.Question) != normalize(reply.Question) || len(prompt.Choices) != len(reply.Choices) {
			return false
		}
		for i, v := range prompt.Choices {
			if normalize(v) != normalize(reply.Choices[i]) {
				return false
			}
		}
		return len(prompt.Choices) > 0 || normalize(prompt.Context) == normalize(reply.Context)
	}
	for i := range j.LiveReplies {
		if same(&j.LiveReplies[i]) {
			return true
		}
	}
	for prev := t.priorDecision(j); prev != nil; prev = t.priorDecision(prev) {
		if same(prev.Decision) {
			return true
		}
	}
	return false
}

// Acknowledged live answers can be followed by more questions on the
// very same run. Assign them separate IDs so history never conflates them.
func (j *GuildJob) recordLiveReply(prompt *GuildDecisionPrompt, answer, followupID string) {
	if prompt == nil || answer == "" {
		return
	}
	j.LiveReplies = append(j.LiveReplies, guildDecisionReply{
		GuildDecisionPrompt: *prompt, ID: ID(), Version: j.Version, RecordVersion: j.SourceVersion,
		AskedAt: j.UpdatedAt, Answer: answer, AnsweredAt: Now(), FollowupID: followupID,
	})
}

func (t *Tx) answeredCard(card GuildDecision, reply *guildDecisionReply, owner string) GuildDecision {
	card.ID, card.Version, card.RecordVersion = reply.ID, reply.Version, reply.RecordVersion
	card.GuildDecisionPrompt = reply.GuildDecisionPrompt
	if card.Choices == nil {
		card.Choices = []string{}
	}
	card.At, card.Answer, card.AnsweredAt, card.FollowupID = reply.AskedAt, reply.Answer, reply.AnsweredAt, reply.FollowupID
	if next, e := get[GuildJob](t, guildRun, reply.FollowupID); e == nil && next.Owner == owner && next.RecordID == card.RecordID && next.AgentID == card.AgentID {
		card.FollowupState = next.State
		if next.waitingForConnection() {
			card.FollowupState = "waiting_for_background"
		}
		if reply.Unconfirmed {
			card.FollowupState = "unconfirmed"
		}
	}
	return card
}

// Only pass jobs already filtered by the same visibility rules as the private feed.
func (t *Tx) decisionInbox(p Principal, jobs, visible []*GuildJob) ([]GuildDecision, []GuildDecision) {
	pending, answered := []GuildDecision{}, []GuildDecision{}
	latest := decisionCandidates(jobs)
	for _, j := range visible {
		var prompt *GuildDecisionPrompt
		if latest[decisionAssignment{j.RecordID, j.AgentID}] == j {
			prompt = t.pendingDecision(p, j)
		}
		// Keep the receipt visible on reload between submission and runner acknowledgement.
		awaiting := j.Pending != nil && (j.Pending.Kind == "answer" || j.Pending.Kind == "approval" || j.Pending.Kind == "decision")
		if prompt == nil && j.Decision == nil && len(j.LiveReplies) == 0 && !awaiting {
			continue
		}
		card := GuildDecision{
			ID: j.ID, Version: j.Version, RecordID: j.RecordID, RecordVersion: j.SourceVersion, AgentID: j.AgentID, At: j.UpdatedAt,
		}
		if j.Kind == "chat" {
			card.Title, card.AgentName = "Chat with Dawn", "Dawn"
		} else {
			if !t.canEntity(p, "resource", t.raw("resource", j.AgentID), false) {
				continue
			}
			r, e := get[Record](t, "record", j.RecordID)
			if e != nil {
				continue
			}
			base, e := get[Base](t, "base", r.BaseID)
			if e != nil {
				continue
			}
			agent, e := get[Resource](t, "resource", j.AgentID)
			if e != nil {
				continue
			}
			card.Key, card.Title, card.ProjectID, card.ProjectName, card.AgentName = r.Key, r.Title, base.ID, base.Name, agent.Name
			if label := j.runLabel(); label != "" {
				card.AgentName = label
			}
		}
		for i := range j.LiveReplies {
			answered = append(answered, t.answeredCard(card, &j.LiveReplies[i], p.ID))
		}
		if awaiting {
			if q, a := j.liveResponse(); q != nil {
				waiting := card
				waiting.ID, waiting.GuildDecisionPrompt, waiting.Answer, waiting.AnsweredAt = j.Pending.ID, *q, a, j.UpdatedAt
				waiting.FollowupID, waiting.FollowupState = j.ID, "awaiting_runner"
				answered = append(answered, waiting)
			}
		}
		card.Detail, card.Hire = j.Text, j.Hire
		if j.Decision != nil {
			answered = append(answered, t.answeredCard(card, j.Decision, p.ID))
		} else if prompt != nil {
			card.Followup = t.isDecisionFollowup(j)
			card.GuildDecisionPrompt = *prompt
			if j.RequireReason && j.Hire == nil {
				advice, rest := recommendation(j.Text)
				if advice.Recommendation != "" {
					if clean := taskDecision(rest, card.Key); clean != nil && clean.Question == prompt.Question {
						card.Context = clean.Context
						card.guildRecommendation = advice
					}
				}
			}
			if card.Choices == nil {
				card.Choices = []string{}
			}
			pending = append(pending, card)
		}
	}
	sort.SliceStable(pending, func(i, k int) bool { return pending[i].At > pending[k].At })
	sort.SliceStable(answered, func(i, k int) bool { return answered[i].AnsweredAt > answered[k].AnsweredAt })
	return pending, answered[:min(50, len(answered))]
}

func (s *Service) GuildAnswerDecision(p Principal, x GuildDecisionAnswer) (*GuildJob, error) {
	if e := requireWrite(p); e != nil {
		return nil, e
	}
	x.Answer = strings.TrimSpace(x.Answer)
	if x.ID == "" || x.Version <= 0 || x.RecordVersion <= 0 || !text(x.Answer, 4096) {
		return nil, Bad("Choose an option or write an answer of up to 4,096 bytes.")
	}
	var next *GuildJob
	err := s.Store.Write(p, func(t *Tx) error {
		j, e := get[GuildJob](t, guildRun, x.ID)
		if e != nil || j.Owner != p.ID || j.Kind != "task" {
			return Missing()
		}
		if !t.canRecord(p, j.RecordID, true) || t.hasFieldRestrictions(p) || !t.canEntity(p, "resource", t.raw("resource", j.AgentID), false) {
			return Forbidden()
		}
		if j.Hire != nil || j.SourceVersion != x.RecordVersion {
			return Conflict()
		}
		// The same reply can be retried after a lost response. A competing choice
		// cannot replace it or trigger another paid turn.
		if reply := j.Decision; reply != nil {
			if reply.Version != x.Version || reply.Answer != x.Answer {
				return Conflict()
			}
			next, e = get[GuildJob](t, guildRun, reply.FollowupID)
			if e != nil || next.Owner != p.ID || next.DecisionFrom != j.ID {
				return Conflict()
			}
			return nil
		}
		if j.Version != x.Version {
			return Conflict()
		}
		prompt := t.pendingDecision(p, j)
		if prompt == nil {
			return Conflict()
		}
		latest := decisionCandidates(all[GuildJob](t, guildRun))[decisionAssignment{j.RecordID, j.AgentID}]
		if latest == nil || latest.ID != j.ID {
			return Conflict()
		}
		next, e = t.answerDecision(j, prompt, x.Answer)
		return e
	})
	if err != nil {
		return nil, err
	}
	return next, nil
}

// The caller has bound the answer to either a versioned block or a current
// live question. A fresh job avoids reusing a stale turn, lease or thread.
func (t *Tx) answerDecision(j *GuildJob, prompt *GuildDecisionPrompt, answer string) (*GuildJob, error) {
	if j.Kind != "task" || (j.State != "blocked" && j.State != "running") || j.Decision != nil || prompt == nil || !text(answer, 8208) {
		return nil, Conflict()
	}
	if _, e := j.actor(t); e != nil {
		return nil, e
	}
	r, e := get[Record](t, "record", j.RecordID)
	if e != nil {
		return nil, e
	}
	next := assignmentJob(j.Owner, r, j.AgentID)
	next.DecisionFrom = j.ID
	next.continueRole(j)
	next.TokenID, next.TokenScope = j.TokenID, j.TokenScope
	next.Trail, next.HandoffFrom = j.Trail, j.HandoffFrom
	a := t.personal(j.Owner)
	if !a.Config.Paired || !a.Config.Connected || !a.Config.Background {
		next.State, next.WaitingForBackground, next.Text = "blocked", true, waitingForBackground
	}
	t.silent = true
	if e = t.put(guildRun, next); e != nil {
		return nil, e
	}
	j.Decision = &guildDecisionReply{GuildDecisionPrompt: *prompt, ID: j.ID, RecordVersion: j.SourceVersion, Version: j.Version, AskedAt: j.UpdatedAt, Answer: answer, AnsweredAt: Now(), FollowupID: next.ID}
	j.State = "answered"
	j.clearLive()
	j.Lease, j.Until, j.Deadline = "", 0, 0
	j.HandoffTargets, j.LastCheckpoint = nil, ""
	if e = t.put(guildRun, j); e != nil {
		return nil, e
	}
	return next, nil
}

// Prior replies are data for the exact same agent and issue version. Retain
// enough context to avoid asking the previous question on every follow-up.
func (t *Tx) decisionContext(j *GuildJob) []map[string]string {
	var answers []map[string]string
	for prev := t.priorDecision(j); prev != nil && len(answers) < 3; prev = t.priorDecision(prev) {
		reply := prev.Decision
		pair := map[string]string{"question": reply.Question, "answer": reply.Answer}
		if reply.Context != "" {
			pair["context"] = reply.Context
		}
		answers = append(answers, pair)
	}
	return answers
}
