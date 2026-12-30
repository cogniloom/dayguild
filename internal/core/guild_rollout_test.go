package core

import (
	"strings"
	"testing"
	"time"
)

func TestCoordinationRolloutBounds(t *testing.T) {
	s, r, src := coordinationBlock(t, "")
	o := idleOptions()
	p := CoordinationRollout{Binding: HashToken(s.TenantID + "/" + admin.ID + "/" + o.Installation.ID), Delegation: 1, Expires: time.Now().Unix() + 3600, Transfers: []CoordinationTarget{{Key: r.Key, Version: r.Version, JobVersion: src.Version, Job: HashToken(src.ID), Recipient: "inspector"}}}
	check := func(want bool) {
		t.Helper()
		_, e := ParseCoordinationRollout(string(mustJSON(p)))
		if (e == nil) != want {
			t.Fatalf("plan validity: %t, %v", want, e)
		}
	}
	check(true)
	p.Reviews = append(p.Reviews, p.Transfers[0])
	p.Reviews[0].Recipient = ""
	check(false)
	p.Reviews = nil
	p.Transfers[0].Recipient = "dawn"
	check(false)
	p.Transfers[0].Recipient = ""
	check(false)
	p.HiringVersion = 1
	h, _ := specialistProposal(hireExample)
	p.Transfers[0].Specialist = h
	check(true)
	p.Transfers[0].Recipient = "inspector"
	check(false)
	p.Transfers[0].Specialist = nil
	p.Transfers[0].Job = strings.Repeat("x", 64)
	check(false)
}

func TestCoordinationRolloutNewSpecialist(t *testing.T) {
	for _, mode := range []string{"success", "wrong-install", "wrong-grant", "changed-hiring", "conflict", "revoked", "off", "expired", "wrong-token"} {
		t.Run(mode, func(t *testing.T) {
			s, r, src := coordinationBlock(t, "Implement accessible editing.")
			s.Store.guild.Unlimited = true
			if e := s.GuildHiring(admin, true, 0); e != nil {
				t.Fatal(e)
			}
			changeRecovery(t, s, src.ID, func(j *GuildJob) { j.Trail = []string{"writer", "inspector", "dawn"} })
			src = readAutonomous(t, s, src.ID)
			o := idleOptions()
			h, _ := specialistProposal(hireExample)
			p := CoordinationRollout{Binding: HashToken(s.TenantID + "/" + admin.ID + "/" + o.Installation.ID), Delegation: 1, HiringVersion: 1, Expires: time.Now().Unix() + 3600, Transfers: []CoordinationTarget{{Key: r.Key, Version: r.Version, JobVersion: src.Version, Job: HashToken(src.ID), Specialist: h}}}
			tok := "worker"
			switch mode {
			case "wrong-install":
				o.Installation.ID = strings.Repeat("2", 32)
			case "wrong-grant":
				p.Delegation++
			case "changed-hiring":
				p.HiringVersion++
			case "conflict":
				p.Transfers = append(p.Transfers, CoordinationTarget{Key: "MISSING-2", Version: 1, JobVersion: 1, Job: HashToken("missing"), Recipient: "inspector"})
			case "revoked":
				setHiringDelegation(t, s, false, 1)
			case "expired":
				p.Expires = time.Now().Unix() - 1
			case "wrong-token":
				tok = "bad"
			case "off":
				if err := s.GuildCoordination(admin, true, 0); err != nil {
					t.Fatal(err)
				}
				if s.GuildCoordination(admin, false, 0) == nil {
					t.Fatal("stale choice accepted")
				}
				if err := s.GuildCoordination(admin, false, 1); err != nil {
					t.Fatal(err)
				}
			}
			plan, e := ParseCoordinationRollout(string(mustJSON(p)))
			if e != nil {
				t.Fatal(e)
			}
			for range 2 {
				if err := s.ApplyCoordinationRollout(plan, admin.ID, tok, o); err != nil && mode == "success" {
					t.Fatal(err)
				}
			}
			if err := s.Store.Read(func(tx *Tx) error {
				a := tx.personal(admin.ID)
				now, err := get[Record](tx, "record", r.ID)
				if err != nil {
					return err
				}
				count := 0
				for _, res := range all[Resource](tx, "resource") {
					if res.Name == h.Name {
						count++
						if now.Assignees[0] != res.ID || res.Role != h.Role {
							t.Fatal("unexpected recipient")
						}
					}
				}
				if mode == "success" {
					if count != 1 || a.CoordinationVersion != 1 || !a.DawnCoordinates || now.Version != r.Version+1 {
						t.Fatal("missing transfer")
					}
					j := decisionCandidates(all[GuildJob](tx, guildRun))[decisionAssignment{r.ID, now.Assignees[0]}]
					if j == nil || !j.CoordinationTransfer || j.State != "blocked" || j.Turns != src.Turns {
						t.Fatal("transfer changed work")
					}
				} else if count != 0 || a.DawnCoordinates || now.Version != r.Version || now.Assignees[0] != "dawn" {
					t.Fatal("partial migration")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
