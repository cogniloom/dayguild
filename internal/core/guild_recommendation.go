package core

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Presentation only. The existing member action must send the chosen text
// against the current job and record versions. Never construct an approval,
// a live choice, a credential or a missing fact from an agent's prose.
type guildRecommendation struct {
	Recommendation string `json:"recommendation,omitempty"`
	SuggestedReply string `json:"suggestedReply,omitempty"`
}

const recommendInstructions = `
Write for a busy person unfamiliar with the task. Use short sentences and plain English. Explain the goal and practical effect. Missing proof does not mean failure. Keep commands, event names, jargon and technical evidence below the summary. Run checks yourself. Never ask the member to interpret logs.
For a live choice, put the best option first and mark it (recommended). For blocks, immediately after the required three decision or four dependency lines, add:
Recommendation: the simplest useful choice, why, and what happens next
Suggested reply: a concise, accurate reply the member could accept unchanged
Omit Suggested reply unless a reply alone can help. Never insert placeholders, secrets, invented facts or a claim that the member has acted. Do not request approval by comment. Put supporting details last. Name a missing repository there if relevant.`

func recommendation(msg string) (guildRecommendation, string) {
	lines := strings.Split(strings.ReplaceAll(msg, "\r\n", "\n"), "\n")
	var rec guildRecommendation
	var kept []string
	for i, line := range lines {
		// Read only the leading structured fields, never quoted tool output
		// later in the report. An ambiguous duplicate cannot be one-click.
		key, value, ok := strings.Cut(line, ":")
		value = strings.TrimSpace(value)
		if i < 6 && ok && (key == "Recommendation" || key == "Suggested reply") {
			if !text(value, 2048) || strings.IndexFunc(value, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
				return guildRecommendation{}, msg
			}
			if key == "Recommendation" {
				if rec.Recommendation != "" {
					return guildRecommendation{}, msg
				}
				rec.Recommendation = value
			} else {
				if rec.SuggestedReply != "" || rec.Recommendation == "" {
					return guildRecommendation{}, msg
				}
				rec.SuggestedReply = value
			}
			continue
		}
		kept = append(kept, line)
	}
	if rec.Recommendation == "" {
		return guildRecommendation{}, msg
	}
	if utf8.RuneCountInString(rec.SuggestedReply) > 480 || strings.ContainsAny(rec.SuggestedReply, "[]{}<>") {
		rec.SuggestedReply = ""
	}
	return rec, strings.Join(kept, "\n")
}

// A recommendation alone can still send the member to debug the system.
// Use the existing single private reconsideration for incomplete explanations.
// Decisions and older reports can supply the context in Tried and Only you.
func needsExplanation(msg string) bool {
	advice, _ := recommendation(msg)
	if advice.Recommendation == "" || strings.Contains(advice.Recommendation, "`") {
		return true
	}
	var tried, reason bool
	for _, line := range strings.SplitN(msg, "\n", 7) {
		key, value, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(value) == "" {
			continue
		}
		switch key {
		case "Next step":
			if strings.Contains(value, "`") {
				return true
			}
		case "Tried":
			tried = true
		case "Only you":
			reason = true
		}
	}
	return !tried || !reason
}
