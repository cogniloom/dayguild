package core

import "testing"

func TestReviewNoticeTracksMemberResponsibility(t *testing.T) {
	for _, stage := range []string{"manual", "eligible", "offline", "taken over", "finished", "revoked", "edited", "reused"} {
		t.Run(stage, func(t *testing.T) {
			s, r := hiringFixture(t, false)
			submitQueueResult(t, s, "complete", "")
			first := claimAutonomous(t, s)
			completeAutonomous(t, s, first, "complete", "Checked all dates")
			switch stage {
			case "manual":
			case "edited":
				r.Title = "Different schedule"
				call(t, s, "records.save", r)
			case "reused":
				if err := s.Store.Write(admin, func(tx *Tx) error {
					j, err := get[GuildJob](tx, guildRun, first["id"].(string))
					if err != nil {
						return err
					}
					j.Text = "A different result"
					return tx.put(guildRun, j)
				}); err != nil {
					t.Fatal(err)
				}
			default:
				setHiringDelegation(t, s, true, 0)
				switch stage {
				case "offline":
					if err := s.Store.Write(admin, func(tx *Tx) error {
						a := tx.personal(admin.ID)
						a.Seen = 0
						return tx.put(guildPrivate, a)
					}); err != nil {
						t.Fatal(err)
					}
				case "taken over", "finished", "revoked":
					qa := claimAutonomous(t, s)
					if qa["reviewOnly"] != true {
						t.Fatal("expected a fresh review")
					}
					if stage == "revoked" {
						setHiringDelegation(t, s, false, 1)
						setHiringDelegation(t, s, true, 2)
					}
					if stage != "taken over" {
						completeAutonomous(t, s, qa, "complete", "Verified all dates again")
					}
				}
			}

			view, err := s.GuildView(admin)
			if err != nil {
				t.Fatal(err)
			}
			want := stage == "manual" || stage == "offline" || stage == "revoked"
			notices := view["notifications"].([]GuildNotice)
			if stage == "finished" {
				if len(notices) != 1 || notices[0].State != "done" || !notices[0].Read || notices[0].Body != "Verified all dates again" {
					t.Fatalf("expected one quiet QA receipt, got %v", notices)
				}
			} else if want && (len(notices) != 1 || notices[0].Title != "Ready for review" || notices[0].TaskTitle != r.Title || notices[0].ActionJobID == "" || notices[0].Read) || !want && len(notices) != 0 {
				t.Fatalf("want one review notice = %v, got %v", want, notices)
			}
			n, err := s.NextNotice()
			if err != nil || (n != nil) != want || want && n.ID != notices[0].ID {
				t.Fatal("delivery did not match the inbox", n, err)
			}
			if extra, err := s.NextNotice(); err != nil || extra != nil {
				t.Fatal("stale review delivered", extra, err)
			}
		})
	}
}
