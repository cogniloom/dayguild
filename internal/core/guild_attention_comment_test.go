package core

import (
	"strings"
	"testing"
)

func TestGuildAttentionCommentTracked(t *testing.T) {
	s, r := queueFixture(t, true)
	id := blockForEvidence(t, s)
	j := queueJob(t, s, "writer")
	note := strings.Repeat("ñ", 480)
	args := map[string]any{
		"recordId": r.ID, "body": note,
		"attention": attentionComment{ID: id, Version: j.Version, RecordVersion: r.Version},
	}
	key := ID()
	first := tracked(t, s, admin, key, "comments.create", args)
	second := tracked(t, s, admin, key, "comments.create", args)
	if first.Replayed || !second.Replayed || first.Receipt.ID != second.Receipt.ID {
		t.Fatal("duplicate request did not reuse the original receipt")
	}
	fail(t, s, "comments.create", args, 409)
	if err := s.Store.Read(func(tx *Tx) error {
		comments := all[Comment](tx, "comment")
		if len(comments) != 1 || comments[0].Body != note || comments[0].AuthorID != admin.ID ||
			strings.Contains(string(mustJSON(comments)), id) {
			t.Fatal("unexpected comment or private assignment data")
		}
		jobs := all[GuildJob](tx, guildRun)
		next := decisionCandidates(jobs)[decisionAssignment{r.ID, j.AgentID}]
		if len(jobs) != 2 || next == nil || next.EvidenceFrom != id || next.PriorTurns != 1 || next.State != "queued" {
			t.Fatal("expected one bounded follow-up")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestGuildAttentionCommentRejectsBeforePublishing(t *testing.T) {
	for _, mode := range []string{"version", "recordVersion", "record", "length", "reserved", "decision", "owner", "recovery", "budget", "background", "superseded", "review", "scope", "multiple"} {
		t.Run(mode, func(t *testing.T) {
			s, r := queueFixture(t, true)
			id := blockForEvidence(t, s)
			j := queueJob(t, s, "writer")
			target := r.ID
			note := "Venue has been booked."
			status := 409
			switch mode {
			case "version":
				j.Version++
			case "recordVersion":
				r.Version++
			case "record":
				target = rec(t, s, &Base{Meta: Meta{ID: r.BaseID}}, "Other task", 1).ID
			case "length":
				note, status = strings.Repeat("a", 481), 400
			case "reserved":
				note, status = "Dayguild · handoff\nOld update", 400
			default:
				if err := s.Store.Write(admin, func(tx *Tx) error {
					switch mode {
					case "decision":
						j.Text = datesReason + "Which day?"
					case "owner":
						j.Owner, status = "another", 404
					case "recovery":
						j.Recovery = recoveryCheck
					case "budget":
						j.PriorTurns = 7
					case "background":
						a := tx.personal(admin.ID)
						a.Config.Background = false
						return tx.put(guildPrivate, a)
					case "superseded":
						return tx.put(guildRun, assignmentJob(admin.ID, r, j.AgentID))
					case "review":
						j.State = "review"
					case "scope":
						j.TokenScope = "read"
					case "multiple":
						r.Assignees = append(r.Assignees, "reviewer")
						if err := tx.put("record", r); err != nil {
							return err
						}
						j.SourceVersion = r.Version
					}
					return tx.put(guildRun, j)
				}); err != nil {
					t.Fatal(err)
				}
			}
			before := s.Store.Revision()
			args := map[string]any{
				"recordId": target, "body": note,
				"attention": attentionComment{ID: id, Version: j.Version, RecordVersion: r.Version},
			}
			fail(t, s, "requests.execute", RequestInput{ID(), "comments.create", mustJSON(args)}, status)
			if before != s.Store.Revision() {
				t.Fatal("rejected update committed changes")
			}
		})
	}
}
