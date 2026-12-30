package core

import "testing"

func TestGuildDecisionCompetingAnswers(t *testing.T) {
	s, record, original := blockedDecisionFixture(t)
	type result struct {
		answer string
		job    *GuildJob
		err    error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	for _, answer := range []string{"Monday", "Tuesday"} {
		go func(x GuildDecisionAnswer, answer string) {
			x.Answer = answer
			<-start
			j, err := s.GuildAnswerDecision(admin, x)
			results <- result{answer, j, err}
		}(original, answer)
	}
	close(start)
	winner, loser := <-results, <-results
	if winner.err != nil {
		winner, loser = loser, winner
	}
	if winner.err != nil || loser.err == nil || StatusOf(loser.err) != 409 {
		t.Fatalf("want one success and one conflict, got %v and %v", winner.err, loser.err)
	}
	j := winner.job
	if j == nil || j.Owner != admin.ID || j.AgentID != "writer" || j.RecordID != record.ID || j.DecisionFrom != original.ID {
		t.Fatal("wrong owner or follow-up")
	}
	pending, history := visibleDecisions(t, s, admin)
	if len(pending) != 0 || len(history) != 1 || history[0].Answer != winner.answer || history[0].AnsweredAt == "" || history[0].FollowupID != j.ID {
		t.Fatal("missing or overwritten decision history")
	}
	original.Answer = winner.answer
	replay, err := s.GuildAnswerDecision(admin, original)
	if err != nil || replay.ID != j.ID {
		t.Fatal("retry changed follow-up")
	}
	_, after := visibleDecisions(t, s, admin)
	if len(after) != 1 || after[0].AnsweredAt != history[0].AnsweredAt || after[0].Answer != winner.answer || after[0].ID != history[0].ID {
		t.Fatal("retry changed answer history")
	}
	if claimQueueTask(t, s)["id"] != j.ID {
		t.Fatal("wrong job in queue")
	}
}
