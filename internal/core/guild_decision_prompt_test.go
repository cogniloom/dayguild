package core

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDecisionForBlock(t *testing.T) {
	for _, tc := range []struct {
		name, text, question, context string
		choices                       []string
	}{
		{"structured", "Context: Both venues are available.\nQuestion: Which space should we book?\nA) Library — seats 80\nB) Garden — seats 150", "Which space should we book?", "Both venues are available.", []string{"Library — seats 80", "Garden — seats 150"}},
		{"markdown", "**Question:** Which time works?\r\n- **A.** Morning\r\n- **B.** Afternoon\r\nNo bookings yet.", "Which time works?", "No bookings yet.", []string{"Morning", "Afternoon"}},
		{"numeric", "We can accommodate one group. Which group goes first?\n1. Adults\n2. Children", "Which group goes first?", "We can accommodate one group.", []string{"Adults", "Children"}},
		{"free text", "Please provide the event date.", "What should the agent know?", "Please provide the event date.", nil},
		{"multiple inputs", "Can you supply both documents?\n1. Brief\n2. Schedule", "Can you supply both documents?", "1. Brief 2. Schedule", nil},
		{"missing choice", "Which draft?\nA. Short\nC. Long", "Which draft?", "A. Short C. Long", nil},
		{"duplicate choices", "Which draft?\nA. Short\nB. Short", "Which draft?", "A. Short B. Short", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := &GuildJob{Kind: "task", State: "blocked", Turns: 1, Text: tc.text}
			got := decisionForBlock(j)
			if got == nil || got.Question != tc.question || got.Context != tc.context || got.Choices == nil || !slices.Equal(got.Choices, tc.choices) || j.Text != tc.text {
				t.Fatalf("unexpected prompt: %#v", got)
			}
		})
	}
}

func TestDecisionLineEndings(t *testing.T) {
	for _, br := range []string{"\n", "\r\n", "\r"} {
		card := strings.Join([]string{"Question: Which space?", "A. Library", "B. Garden", "Reply A or B. No booking."}, br)
		r := &Record{Kind: "decision", Description: card}
		j := &GuildJob{Kind: "task", State: "blocked", Turns: 1, Text: "Awaiting your selection."}
		p := decisionForRecord(j, r)
		if p == nil || p.Question != "Which space?" || p.Context != "No booking." ||
			!slices.Equal(p.Choices, []string{"Library", "Garden"}) || r.Description != card {
			t.Fatalf("import %q: %#v", br, p)
		}
		r.Description = "Decision recorded" + br + "Library" + br + "Only if free." + br + br + card
		if !recordedDecision(r.Description) || decisionForRecord(j, r) != nil {
			t.Fatalf("answer reopened for %q", br)
		}
		if recordedDecision("Decision recorded" + br + br + "Scope only") {
			t.Fatalf("empty answer accepted for %q", br)
		}
		j.RequireReason = true
		j.Text = "Tried: Both venues are available." + br + "Only you: We need your preference." + br + card
		if p := decisionForRecord(j, r); p == nil || p.Question != "Which space?" || len(p.Choices) != 2 {
			t.Fatalf("follow-up %q: %#v", br, p)
		}
	}
}

func TestDecisionIgnoresUnrelatedBlocks(t *testing.T) {
	for _, text := range []string{
		"Your Codex usage window is full. Refresh your connection and retry after the reset.",
		"Assignment, permissions or task version changed. Review before retrying.",
		"Task changed since this result. Review it before retrying.\nContinue?",
		"Turn limit reached. How many tickets?",
		"The agent repeated its checkpoint. Review before retrying.\nWhich schedule?",
	} {
		if p := decisionForBlock(&GuildJob{Kind: "task", State: "blocked", Turns: 1, Text: text}); p != nil {
			t.Errorf("%q offered as a decision: %#v", text, p)
		}
	}
	for _, j := range []GuildJob{
		{Kind: "chat", State: "blocked", Turns: 1},
		{Kind: "task", State: "queued", Turns: 1},
		{Kind: "task", State: "blocked", Turns: 0},
		{Kind: "task", State: "blocked", Turns: 1, WaitingForBackground: true},
	} {
		j.Text = "Which time should we use?"
		if decisionForBlock(&j) != nil {
			t.Errorf("unrelated job exposed: %s %s", j.Kind, j.State)
		}
	}
}

func TestDecisionDoesNotClipAnswer(t *testing.T) {
	text := strings.Repeat("珊", 380) + "\nWhich opening?\nA) " + strings.Repeat("🐱", 180) + "\nB) None"
	p := decisionForBlock(&GuildJob{Kind: "task", State: "blocked", Turns: 1, Text: text})
	if p == nil || len(p.Choices) != 0 || !utf8.ValidString(p.Context) || utf8.RuneCountInString(p.Context) > 360 {
		t.Fatalf("invalid projection: %#v", p)
	}
}

func TestDecisionImportedOptions(t *testing.T) {
	j := &GuildJob{Kind: "task", State: "blocked", Turns: 1, Text: "Awaiting your selection. I recommend A."}
	r := &Record{Kind: "decision", Title: "Select a venue", Description: "The audience is small.\n\nA. Try the library. Keep the booking provisional.\nB. Wait until spring.\n\nReply ABC-012 A or B. Neither option confirms a booking."}
	p := decisionForRecord(j, r)
	if p == nil || p.Question != r.Title || p.Context != "The audience is small. Neither option confirms a booking." || !slices.Equal(p.Choices, []string{"Try the library. Keep the booking provisional.", "Wait until spring."}) {
		t.Fatalf("incorrect imported projection: %#v", p)
	}
	r.Description = strings.Replace(r.Description, "Reply ABC-012 A or B. Neither option confirms a booking.", "Reply with ABC-012 and A or B in this chat, or write your own answer here.", 1)
	if p := decisionForRecord(j, r); p.Context != "The audience is small." {
		t.Fatal("old reply guidance retained")
	}
	r.Kind = "task"
	if p := decisionForRecord(j, r); p != nil {
		t.Fatal("invented a decision for a status report")
	}
}

func TestDecisionLegacyPrompts(t *testing.T) {
	r := &Record{Title: "Choose venue"}
	for _, text := range []string{
		"Reply ABC-003 A to try the library or ABC-003 B to wait. No booking yet.",
		"Choose A to try the library or B to wait. No booking yet.",
		"No booking yet.\nA — try the library\nB — wait",
	} {
		p := decisionForRecord(&GuildJob{Kind: "task", State: "blocked", Turns: 1, Text: text}, r)
		if p == nil || p.Context != "No booking yet." || !slices.Equal(p.Choices, []string{"try the library", "wait"}) {
			t.Fatalf("incorrect legacy projection: %#v", p)
		}
	}
	for _, text := range []string{"Dawn needs a decision on the proposed handoff. Waiting for input.", "Dawn needs a decision on the proposed handoff. Which day?\nA. Monday\nB. Tuesday", "Blocked by missing approval.", "Still waiting for the customer to reply.", "Blocked by another decision.", "The results have not been verified.", "No access to the project repository."} {
		p := decisionForRecord(&GuildJob{Kind: "task", State: "blocked", Turns: 1, Text: text}, r)
		if p != nil {
			t.Fatal("ordinary block was turned into a decision", text)
		}
	}
}

func TestDecisionFollowupUsesNewQuestion(t *testing.T) {
	j := &GuildJob{Kind: "task", State: "blocked", Turns: 1, DecisionFrom: "previous", Text: "Context: Venue selected.\nQuestion: Pick a time\nA. Noon\nB. Evening"}
	r := &Record{Kind: "decision", Title: "Select a venue", Description: "A. Library\nB. Garden"}
	p := decisionForRecord(j, r)
	if p == nil || p.Context != "Venue selected." || p.Question != "Pick a time" || !slices.Equal(p.Choices, []string{"Noon", "Evening"}) {
		t.Fatalf("offered earlier choices again: %#v", p)
	}
	j.Text = "Choose A to reserve the room or B to wait.\nChoose A to invite guests or B to wait."
	if p := decisionForRecord(j, r); len(p.Choices) != 0 {
		t.Fatal("merged two separate questions")
	}
}

func TestDecisionKeepsScope(t *testing.T) {
	r := &Record{Key: "ABC-001", Kind: "decision", Title: "Select venue"}
	j := &GuildJob{Kind: "task", State: "blocked", Turns: 1, Text: "Reply ABC-002 A to book the space or ABC-002 B to wait."}
	if p := decisionForRecord(j, r); p != nil {
		t.Fatal("offered a choice for a dependency")
	}
	r.Description = strings.Repeat("Long context. ", 48) + "\nA. Try a draft\nB. Wait\nReply ABC-001 A or B. Neither option books a venue."
	if p := decisionForRecord(j, r); !strings.HasSuffix(p.Context, "Neither option books a venue.") || utf8.RuneCountInString(p.Context) > 360 {
		t.Fatalf("missing scope disclaimer: %#v", p)
	}
}

func TestDecisionKeepsCurrentQuestionAfterLiveReply(t *testing.T) {
	r := &Record{Kind: "decision", Title: "Select venue", Description: "A. Library\nB. Garden"}
	j := &GuildJob{Kind: "task", State: "blocked", Turns: 1, Text: "How many visitors?", LiveReplies: []guildDecisionReply{{Answer: "Library"}}}
	p := decisionForRecord(j, r)
	if p.Question != "How many visitors?" || len(p.Choices) != 0 {
		t.Fatalf("old card overrode the pending question: %#v", p)
	}
	j.LiveReplies = nil
	j.Text = "Context: The venue is selected.\nQuestion: Which hour?\nA) Noon — morning setup\nB) Three — afternoon setup"
	p = decisionForRecord(j, r)
	if p.Question != "Which hour?" || !slices.Equal(p.Choices, []string{"Noon — morning setup", "Three — afternoon setup"}) {
		t.Fatalf("new options replaced by imported choices: %#v", p)
	}
}

func TestDecisionKeepsExactPatternAndSeparatesInlineGuidance(t *testing.T) {
	j := &GuildJob{Kind: "task", State: "blocked", Turns: 1, Text: "**Question:** Which files should I list? Reply A to include src/**/README.md or B to list the root only. No changes will be made."}
	p := decisionForBlock(j)
	if p.Question != "Which files should I list?" || p.Context != "No changes will be made." || !slices.Equal(p.Choices, []string{"include src/**/README.md", "list the root only"}) {
		t.Fatalf("incorrect inline choices: %#v", p)
	}
}
