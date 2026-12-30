package core

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// GuildDecisionPrompt is a display projection. A choice is the agent's text,
// never an action or a permission. Keep the original result intact on the job.
type GuildDecisionPrompt struct {
	Question string   `json:"question"`
	Context  string   `json:"context"`
	Choices  []string `json:"choices"`
}

var (
	decisionBold      = regexp.MustCompile(`(^|[ \t])\*\*([\pL\pN][^*\r\n]*)\*\*`)
	decisionAsk       = regexp.MustCompile(`(?im)^\s*(?:decision (?:needed|required)\s*:|(?:please )?(?:choose|select|pick|decide|confirm|provide|specify)\s+)`)
	decisionQuestion  = regexp.MustCompile(`(?im)^[ \t#>]*\*{0,2}question[ \t]*:`)
	decisionLead      = regexp.MustCompile(`(?i)^(?:context|question|decision(?: needed|required)?|blocked|options|choices)\s*:\s*`)
	decisionOption    = regexp.MustCompile(`(?i)^(?:[-*+]\s+)?(?:option\s+)?\(?([a-z]|[0-9]+)(?:[.):]|\s+[—–-])\s+(.+)$`)
	decisionChoiceCue = regexp.MustCompile(`(?i)\b(?:choose|pick|which|prefer|options?|choices?|select|decide|alternatives?|one of)\b`)
	decisionInline    = regexp.MustCompile(`(?im)\b(?:reply(?: with)?|choose|select|pick)[ \t]+(?:([a-z0-9]+-\d+) (?:and )?)?A to (.+?) or (?:([a-z0-9]+-\d+) (?:and )?)?B to (.+?)(?:[.!?](?:[ \t]|$)|$)`)
	decisionReply     = regexp.MustCompile(`(?i)^reply (?:with )?(?:[a-z0-9]+-\d+ (?:and )?)?A or B(?: in (?:this )?chat)?(?:, or write your own answer here)?(?:\.(?:\s|$)|$)`)
	decisionEnd       = regexp.MustCompile(`[?？](?:\s|$)`)
)

func decisionForBlock(j *GuildJob) *GuildDecisionPrompt {
	return decisionForRecord(j, nil)
}

// Normalize only the parsing view. Imported records and worker reports retain
// their original text, including the line breaks in the member's answer.
func decisionLines(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
}

func recordedDecision(description string) bool {
	body, ok := strings.CutPrefix(decisionLines(description), "Decision recorded\n")
	first, _, _ := strings.Cut(body, "\n")
	return ok && strings.TrimSpace(first) != ""
}

func decisionForRecord(j *GuildJob, r *Record) *GuildDecisionPrompt {
	if j.Kind != "task" || j.State != "blocked" || j.Turns == 0 || j.WaitingForBackground {
		return nil
	}
	text := strings.TrimSpace(decisionLines(j.Text))
	if j.RequireReason {
		key := ""
		if r != nil {
			key = r.Key
		}
		return taskDecision(text, key)
	}
	// Blocked is a run state, not a request for a member decision.
	// In particular, handoff failures can quote a previous question.
	switch text {
	case "", "The task or access changed. No result was applied.",
		"Assignment, permissions or task version changed. Review before retrying.",
		"Model or effort no longer available. Review your settings.",
		"Your Codex usage window is full. Refresh your connection and retry after the reset.",
		"An authorized connection is required.", waitingForBackground, legacyBackgroundBlock:
		return nil
	}
	for _, status := range []string{"Dawn needs a decision on the proposed handoff.", "Dawn needs a decision on a handoff cycle.", "The agent handoff was unavailable.", "This task changed after your answer.", "Task changed since this result.", "The agent repeated its checkpoint.", "Turn limit reached.", "The proposed recipient was not offered."} {
		if strings.HasPrefix(text, status) {
			return nil
		}
	}
	var title, key string
	if r != nil {
		title, key = r.Title, r.Key
	}
	p := parseDecisionPrompt(text, title, key)
	if legacyRoutingOnly(p) {
		return nil
	}
	// An imported card is a fallback for older agents that only referred
	// to the choices. Do not revive it after a reply or override a fresh menu.
	if r != nil && r.Kind == "decision" && j.DecisionFrom == "" && j.HandoffFrom == "" && len(j.LiveReplies) == 0 &&
		!strings.HasPrefix(strings.TrimSpace(r.Description), "Decision recorded") &&
		!(len(p.Choices) > 0 && decisionQuestion.MatchString(text)) {
		if original := parseDecisionPrompt(r.Description, title, key); len(original.Choices) > 0 {
			if legacyRoutingOnly(original) {
				return nil
			}
			return original
		}
	}
	if len(p.Choices) == 0 && !decisionQuestion.MatchString(text) && !decisionEnd.MatchString(text) && !decisionAsk.MatchString(text) {
		return nil
	}
	return p
}

func parseDecisionPrompt(text, title, key string) *GuildDecisionPrompt {
	text = decisionLines(text)
	var question string
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(decisionBold.ReplaceAllString(line, "$1$2"), "#> \t"))
		lead := decisionLead.FindString(line)
		line = line[len(lead):]
		if question == "" && strings.HasPrefix(strings.ToLower(lead), "question") {
			end := decisionEnd.FindStringIndex(line)
			if end == nil {
				question = line
				continue
			}
			question = strings.TrimSpace(line[:end[1]])
			line = strings.TrimSpace(line[end[1]:])
		}
		if line != "" {
			lines = append(lines, line)
		}
	}
	choices := decisionChoices(lines, text)
	listed := len(choices) > 0
	var inline string
	if !listed {
		inline, choices = inlineDecisionChoices(lines, key)
	}
	var prose []string
	for _, line := range lines {
		if listed {
			if decisionOption.MatchString(line) {
				continue
			}
			// Remove stale chat directions, keeping any following scope limitation.
			line = decisionReply.ReplaceAllString(line, "")
		} else if inline != "" {
			line = strings.TrimSpace(strings.Replace(line, inline, "", 1))
		}
		if end := decisionEnd.FindStringIndex(line); question == "" && end != nil {
			start := strings.LastIndex(line[:end[0]], ". ") + 1
			question = strings.TrimSpace(line[start:end[1]])
			line = strings.TrimSpace(line[:start] + " " + line[end[1]:])
		}
		if line != "" {
			prose = append(prose, line)
		}
	}
	if question == "" {
		question = title
	}
	if question == "" {
		question = "What should the agent know?"
	}
	if choices == nil {
		choices = []string{}
	}
	return &GuildDecisionPrompt{Question: decisionPreview(question, 200), Context: decisionSummary(prose), Choices: choices}
}

// Legacy prompts sometimes refer to a different work item. Keep these
// directions as context instead of offering a button for a dependency.
func inlineDecisionChoices(lines []string, key string) (string, []string) {
	pairs := decisionInline.FindAllStringSubmatch(strings.Join(lines, "\n"), 2)
	if len(pairs) != 1 {
		return "", nil
	}
	m := pairs[0]
	if key != "" && (m[1] != "" && !strings.EqualFold(m[1], key) || m[3] != "" && !strings.EqualFold(m[3], key)) {
		return "", nil
	}
	a, b := strings.TrimSpace(m[2]), strings.TrimSpace(m[4])
	if a == "" || b == "" || a == b || len(a) > 512 || len(b) > 512 || strings.Contains(strings.ToLower(b), " or c to ") {
		return "", nil
	}
	return m[0], []string{a, b}
}

// Keep complete, consecutive options only. An ordinary numbered list of
// requirements or progress updates should never become one-click choices.
func decisionChoices(lines []string, text string) []string {
	var choices []string
	var first byte
	for _, line := range lines {
		m := decisionOption.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		label := strings.ToUpper(m[1])
		if len(choices) == 0 {
			first = label[0]
			if first != 'A' && (first != '1' || !decisionChoiceCue.MatchString(text)) {
				return nil
			}
		}
		value := strings.TrimSpace(m[2])
		if len(choices) >= 8 || len(label) != 1 || label[0] != first+byte(len(choices)) || len(value) > 512 || hasString(choices, value) {
			return nil
		}
		choices = append(choices, value)
	}
	if len(choices) < 2 {
		return nil
	}
	return choices
}

// A short final line often states a limit on the decision's scope.
func decisionSummary(lines []string) string {
	const limit = 360
	if n := len(lines); n > 1 {
		last := lines[n-1]
		if room := limit - utf8.RuneCountInString(last) - 1; room >= 120 {
			return decisionPreview(strings.Join(lines[:n-1], " "), room) + " " + last
		}
	}
	return decisionPreview(strings.Join(lines, " "), limit)
}

func decisionPreview(text string, max int) string {
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	return strings.TrimSpace(string([]rune(text)[:max-1])) + "…"
}
