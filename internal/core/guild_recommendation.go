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
When the member really must act, recommend one specific course and explain why it is best based on the checks you ran. For a live choice, put it first and mark its label (recommended). For a decision block, immediately after the three required lines, or for a dependency block after Next step, include:
Recommendation: the concrete action and its reason
Suggested reply: a concise, accurate reply the member could accept unchanged
Omit Suggested reply unless a reply alone can help. Never insert placeholders, secrets, invented facts or a claim that the member has acted. Do not request approval by comment. Include what you tried and why only the member can unblock you.`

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
