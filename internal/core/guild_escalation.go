package core

import (
	"regexp"
	"strings"

	"github.com/cogniloom/dayguild/internal/codex"
)

// The same three lines work with existing Connect binaries for both native
// questions and terminal blocks. These are reasons to ask, never authority.
var escalationLines = regexp.MustCompile(`(?i)^tried:[ \t]*([^\n]+)\nonly you:[ \t]*([^\n]+)\nquestion:[ \t]*([^\n]+)`)
var routingApproval = regexp.MustCompile(`(?i)^(?:(?:(?:do|can|will|would|could) you |please )?(?:approve|confirm|authorize|allow|reject|decline) )?(?:(?:the|this|a) )?(?:proposed )?(?:internal |agent )?(?:hand[ -]?off|reassignment)(?: to (?:dawn(?: \(@\d+\))?|@\d+))?$`)
var routingAction = regexp.MustCompile(`(?i)^(?:(?:should|can|may) (?:i|we) )?(?:hand off|hand (?:this|it) off|reassign|route|send|escalate)(?: (?:this|it|(?:this|the) (?:task|issue)|[a-z0-9]+-\d+))? to (?:dawn(?: \(@\d+\))?|@\d+)$`)
var chooseAgent = regexp.MustCompile(`(?i)^(?:which (?:agent|specialist|teammate) should |who should (?:i |we )?(?:assign|reassign|hand off|route|delegate) |should dawn (?:coordinate|take over|verify|review) )`)

// A virtual hire requires the dedicated proposal, even when named in a
// well-formed live question. Preserve separate requests for external consent.
var virtualHireQuestion = regexp.MustCompile(`(?i)\b(?:virtual hire|(?:agent|specialist) hire|(?:hir(?:e|ing)|creat(?:e|ing)|add(?:ing)?) (?:(?:a|an|one|another|the|this) )?(?:(?:new|additional|dedicated|shared|specialist) )?(?:(?:virtual|AI|Dayguild) (?:agent|specialist|teammate)|agent))s?\b`)
var separateApproval = regexp.MustCompile(`(?i)\b(?:publish|deploy|spend|pay|purchase|grant|access|delete|release|external(?:ly)?|customer|client|email|disclose|sign|charge|contract|budget)\b`)

// Inspect the request itself, not a mention of a handoff in the context.
// In particular an approval to publish, spend, or grant access is distinct.
func routingQuestion(question string) bool {
	q := strings.Join(strings.Fields(strings.ReplaceAll(question, "**", "")), " ")
	q = strings.TrimRight(q, " ?？.")
	if !separateApproval.MatchString(q) {
		if chooseAgent.MatchString(q) || virtualHireQuestion.MatchString(q) {
			return true
		}
		// A reason for sending work to an agent can follow the recipient.
		q, _, _ = strings.Cut(strings.ToLower(q), " for ")
	}
	return routingApproval.MatchString(q) || routingAction.MatchString(q)
}

// Older prompts sometimes combined a routing request with a separate
// approval. Keep those accessible. No rule here can select an option.
func legacyRoutingOnly(p *GuildDecisionPrompt) bool {
	if !routingQuestion(p.Question) || decisionEnd.MatchString(p.Context) {
		return false
	}
	for _, choice := range p.Choices {
		if separateApproval.MatchString(choice) {
			return false
		}
	}
	return true
}

func asksForDecision(msg string) bool {
	msg = decisionLines(msg)
	return decisionEnd.MatchString(msg) || decisionQuestion.MatchString(msg) || decisionAsk.MatchString(msg) || decisionInline.MatchString(msg)
}

func concreteReason(reason string) bool {
	switch strings.ToLower(strings.Trim(reason, " .…-")) {
	case "", "n/a", "none", "nothing", "unknown", "not tried", "not applicable",
		"what you checked and why it failed", "why no agent or safe alternative can resolve it":
		return false
	}
	return text(reason, 1024)
}

func taskDecision(msg, key string) *GuildDecisionPrompt {
	msg = strings.TrimSpace(decisionLines(msg))
	m := escalationLines.FindStringSubmatch(msg)
	if m == nil {
		return nil
	}
	tried, why, question := strings.TrimSpace(m[1]), strings.TrimSpace(m[2]), strings.TrimSpace(m[3])
	end := decisionEnd.FindStringIndex(question)
	if !concreteReason(tried) || !concreteReason(why) || strings.EqualFold(tried, why) ||
		end == nil || end[0] == 0 || !text(question, 1024) || routingQuestion(question[:end[1]]) {
		return nil
	}
	// Parse the actual question separately so punctuation in the explanation
	// cannot displace it or turn evidence into extra one-click choices.
	p := parseDecisionPrompt("Question: "+question+msg[len(m[0]):], "", key)
	p.Question = question[:end[1]]
	p.Context = strings.TrimSpace("Tried: " + tried + " Only you: " + why + " " + p.Context)
	return p
}

// Preserve the native IDs and options verbatim. Reject a mixed request as a
// unit so the runner is never given a partial or invented answer.
func memberQuestions(q *codex.Question) *codex.Question {
	result := &codex.Question{RequestID: q.RequestID}
	for _, item := range q.Questions {
		p := taskDecision(item.Question, "")
		if p == nil {
			return nil
		}
		item.Header, item.Question = strings.TrimSpace(item.Header+" "+p.Context), p.Question
		result.Questions = append(result.Questions, item)
	}
	return result
}

// Give the same assignment one private correction within its existing turn
// budget. Never decode a recipient from free text or convert a question into a
// shared comment, assignment change, or member reply. A fresh claim checks
// the task, scope, connection and recipient list again.
func (j *GuildJob) reconsider(t *Tx, msg string) error {
	if j.AutonomyRole == "release" {
		return j.finish(t, "uncertain", "Release interrupted. Verify the target and prior effects before continuing.")
	}
	a := t.personal(j.Owner)
	if j.InternalRequest != "" || j.PriorTurns+j.Turns >= 8 || !a.Config.Background || !a.Config.Connected ||
		a.MemoryGeneration != j.MemoryGeneration || len(j.LiveReplies) != 0 {
		if !j.reconsidering() {
			return j.finish(t, "blocked", "No internal resolution was confirmed.\n"+msg)
		}
		return j.finish(t, "blocked", "The runner stopped without resolving the internal request.")
	}
	j.clearLive()
	j.InternalRequest = msg
	j.State, j.At, j.Text = "queued", Now(), "Checking available alternatives."
	j.Activity, j.HandoffTargets = nil, nil
	j.Lease, j.ThreadID, j.TurnID, j.LastCheckpoint = "", "", "", ""
	j.Until, j.Deadline = 0, 0
	return t.put(guildRun, j)
}

func (j *GuildJob) reconsidering() bool {
	return j.Pending != nil && j.Pending.Kind == "reconsider"
}

// The runner cannot be steered while waiting for input. Its interruption
// requires both acknowledgements, even if a waiting snapshot is repeated.
func (j *GuildJob) updateReconsideration(t *Tx, v codex.Event) error {
	if v.Type == "error" || v.Type == "result" {
		if !v.ConfirmedInterrupt() || j.LastAck != j.Pending.ID {
			return j.finish(t, "uncertain", "The runner did not confirm stopping. Check the original run before retrying.")
		}
		if j.delegateQuestion(t) {
			r, _ := get[Record](t, "record", j.RecordID)
			return j.askDawn(t, r, j.Pending.Text)
		}
		return j.reconsider(t, j.Pending.Text)
	}
	if v.Ack != "" {
		if v.Ack != j.Pending.ID {
			return Conflict()
		}
		j.LastAck = v.Ack
	}
	return nil
}

// Only a confirmed interrupt can transfer an ordinary live question.
// Commands retain the worker's native mandatory approval protocol.
func (j *GuildJob) delegateQuestion(t *Tx) bool {
	if j.DelegationVersion == 0 || j.workerRole() == "dawn" || j.AutonomyRole == "release" || len(j.LiveReplies) > 0 {
		return false
	}
	a := t.personal(j.Owner)
	if !j.delegated(a) {
		return false
	}
	candidate := *j
	if j.reconsidering() {
		candidate.Pending = nil
	}
	r, p := t.autonomyEligible(&candidate, a)
	return r != nil && t.canCoordinateTask(j, p)
}
