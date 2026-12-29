package core

import (
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func firstGoalFixture(t *testing.T) (*Service, Principal, GuildFirstGoal) {
	t.Helper()
	st, err := NewStore(filepath.Join(t.TempDir(), "first.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	st.guild = &GuildLimits{Portfolios: 1, Projects: 1, Guests: 1}
	s := &Service{Store: st, TenantID: "fresh", WorkspaceName: "Studio"}
	token, err := s.GuildLogin(GuildMember{ID: admin.ID, Name: "Owner", Email: "owner@example.test"}, true, false, "setup")
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := s.BrowserIdentity(token)
	if err != nil {
		t.Fatal(err)
	}
	view, err := s.GuildView(p)
	if err != nil {
		t.Fatal(err)
	}
	return s, p, GuildFirstGoal{GuildID: s.TenantID, Version: view["setup"].(*GuildDraft).Version, Goal: "Check CSV exports"}
}

func TestGuildQuickSetup(t *testing.T) {
	for _, ready := range []bool{false, true} {
		s, p, req := firstGoalFixture(t)
		if ready {
			req.ProjectName = "  Data tools  "
			if err := s.Store.Write(p, func(tx *Tx) error {
				a := tx.personal(p.ID)
				a.Config = GuildConfig{Paired: true, Connected: true, Background: true, Mode: "byos"}
				a.WorkerHash = HashToken("worker")
				return tx.put(guildPrivate, a)
			}); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.GuildQuickSetup(p, req); err != nil {
			t.Fatal(err)
		}
		if view, err := s.GuildView(p); err != nil || len(view["notifications"].([]GuildNotice)) != 0 {
			t.Fatal("starting the first assignment should leave no routine alerts", err)
		}
		if n, err := s.NextNotice(); n != nil || err != nil {
			t.Fatal("setup confirmation should not page the member", err)
		}
		if err := s.GuildQuickSetup(p, req); StatusOf(err) != 409 {
			t.Fatalf("duplicate request: %v", err)
		}
		if err := s.Store.Read(func(tx *Tx) error {
			d, err := get[GuildDraft](tx, guildDraft, "first")
			if err != nil || !d.Done || d.Name != "Studio" || d.Version != req.Version+1 {
				t.Fatal("wrong draft", d, err)
			}
			rows, jobs := all[Record](tx, "record"), all[GuildJob](tx, guildRun)
			if len(rows) != 1 || len(jobs) != 1 || len(all[Base](tx, "base")) != 2 || len(all[Resource](tx, "resource")) != 1 {
				t.Fatal("expected a single task, assignment, project, portfolio and Dawn")
			}
			r, j := rows[0], jobs[0]
			b, err := get[Base](tx, "base", r.BaseID)
			name := req.Goal
			if ready {
				name = "Data tools"
			}
			if err != nil || b.Name != name || b.ParentID == "" || b.Kind != "project" || len(all[View](tx, "view")) != 10 {
				t.Fatal("wrong project", b, err)
			}
			if r.Title != req.Goal || r.Kind != "task" || r.Status != "backlog" || r.Priority != "normal" || r.Key != "WORK-001" || len(r.Assignees) != 1 || r.Assignees[0] != "dawn" {
				t.Fatal("wrong task", r)
			}
			if j.Owner != p.ID || j.AgentID != "dawn" || j.RecordID != r.ID || j.SourceVersion != r.Version || ready != (j.State == "queued") || ready == j.waitingForConnection() {
				t.Fatal("wrong assignment", j)
			}
			c := tx.personal(p.ID).Config
			if c.Background != ready || c.Paired != ready || c.Connected != ready || c.Delegated || c.AutoClose {
				t.Fatal("consent changed")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if ready {
			job := claimQueueTask(t, s)
			if !strings.Contains(job["prompt"].(string), req.Goal) {
				t.Fatal("missing goal")
			}
		}
	}
}

func TestGuildQuickSetupPreservesMultilineGoal(t *testing.T) {
	s, p, req := firstGoalFixture(t)
	req.Goal = "A" + strings.Repeat("🧭", 70) + "\nCheck it on mobile."
	if err := s.GuildQuickSetup(p, req); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Read(func(tx *Tx) error {
		r := all[Record](tx, "record")[0]
		b, err := get[Base](tx, "base", r.BaseID)
		if err != nil || !utf8.ValidString(b.Name) || !utf8.ValidString(r.Title) || len(b.Name) > 120 || len(r.Title) > 240 ||
			!strings.HasSuffix(b.Name, "…") || !strings.HasSuffix(r.Title, "…") || r.Description != req.Goal {
			t.Fatal("lost goal or split UTF-8")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestGuildQuickSetupScoutAndDawn(t *testing.T) {
	s, p, req := firstGoalFixture(t)
	if err := s.Store.Write(p, func(tx *Tx) error {
		a := tx.personal(p.ID)
		a.Config = GuildConfig{Paired: true, Connected: true, Mode: "byos"}
		a.WorkerHash = HashToken("worker")
		return tx.put(guildPrivate, a)
	}); err != nil {
		t.Fatal(err)
	}
	setHiringDelegation(t, s, true, 0)
	req.Team = true
	if err := s.GuildQuickSetup(p, req); err != nil {
		t.Fatal(err)
	}
	scout := claimAutonomous(t, s)
	if scout == nil || !strings.Contains(scout["prompt"].(string), "Scout") || !strings.Contains(scout["prompt"].(string), "Project specialist") {
		t.Fatal("the first worker did not receive Scout's role")
	}
	source := readAutonomous(t, s, scout["id"].(string))
	if source.AgentID == "dawn" || source.AutonomyRole != "" || source.DelegationVersion != 1 {
		t.Fatal("unexpected first worker or changed delegation")
	}
	completeAutonomous(t, s, scout, "block", "The export fixture is missing.")
	dawn := claimAutonomous(t, s)
	if dawn == nil || !strings.Contains(dawn["instructions"].(string), "You are Dawn coordinating") || !strings.Contains(dawn["prompt"].(string), "The export fixture is missing.") {
		t.Fatal("Dawn did not receive Scout's blocker")
	}
	next := readAutonomous(t, s, dawn["id"].(string))
	if next.AutonomyFrom != source.ID || next.AutonomyRole != "dawn" || next.AgentID != source.AgentID || next.RecordID != source.RecordID || next.DelegationVersion != source.DelegationVersion {
		t.Fatal("coordination lost the original assignment or grant")
	}
}

func TestGuildQuickSetupScoutConflict(t *testing.T) {
	for _, kind := range []string{"agent", "person", "equipment", "archived"} {
		t.Run(kind, func(t *testing.T) {
			s, p, req := firstGoalFixture(t)
			existing := &Resource{Meta: Meta{ID: "existing"}, Kind: kind, Name: "  sCoUt ", Role: "Original", Color: "#13795b"}
			if kind == "archived" {
				existing.Kind, existing.Archived = "agent", true
			}
			if err := s.Store.Write(p, func(tx *Tx) error { return tx.put("resource", existing) }); err != nil {
				t.Fatal(err)
			}
			req.Team = true
			if err := s.GuildQuickSetup(p, req); StatusOf(err) != 409 {
				t.Fatal("did not reject conflicting name", err)
			}
			if err := s.Store.Read(func(tx *Tx) error {
				r, err := get[Resource](tx, "resource", existing.ID)
				if err != nil || r.Version != existing.Version || r.Name != existing.Name || r.Role != existing.Role || len(all[Resource](tx, "resource")) != 2 {
					t.Fatal("changed or duplicated an existing resource")
				}
				if len(all[Base](tx, "base")) != 0 || len(all[Record](tx, "record")) != 0 || len(all[GuildJob](tx, guildRun)) != 0 {
					t.Fatal("conflict left a partial setup")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			req.Team = false
			if err := s.GuildQuickSetup(p, req); err != nil {
				t.Fatal("the original form should still work", err)
			}
			queueJob(t, s, "dawn")
		})
	}
}

func TestGuildQuickSetupBoundaries(t *testing.T) {
	s, p, req := firstGoalFixture(t)
	req.Team = true
	for _, reason := range []string{"nonowner", "no session", "api", "foreign", "stale", "empty", "too long", "invalid name", "multiline name", "plan limit"} {
		t.Run(reason, func(t *testing.T) {
			actor, x := p, req
			switch reason {
			case "nonowner":
				actor.Role = "editor"
			case "no session":
				actor.SessionID = ""
			case "api":
				actor.TokenScope = "write"
			case "foreign":
				x.GuildID = "other"
			case "stale":
				x.Version++
			case "empty":
				x.Goal = "  "
			case "too long":
				x.Goal = strings.Repeat("ü", 901)
			case "invalid name":
				x.ProjectName = strings.Repeat("z", 121)
			case "multiline name":
				x.ProjectName = "a\nb"
			case "plan limit":
				s.Store.guild.Projects = 0
				defer func() { s.Store.guild.Projects = 1 }()
			}
			if err := s.GuildQuickSetup(actor, x); err == nil {
				t.Fatal("request accepted")
			}
			if err := s.Store.Read(func(tx *Tx) error {
				d, err := get[GuildDraft](tx, guildDraft, "first")
				if err != nil || d.Done || d.Version != req.Version || len(all[Base](tx, "base")) != 0 || len(all[Record](tx, "record")) != 0 || len(all[GuildJob](tx, guildRun)) != 0 || len(all[Resource](tx, "resource")) != 1 {
					t.Fatal("failed setup made changes")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
	if err := s.GuildSetup(p, 0, "Saved name", false); err != nil {
		t.Fatal(err)
	}
	req.Version++
	if err := s.GuildQuickSetup(p, req); StatusOf(err) != 409 {
		t.Fatal("replaced existing draft", err)
	}
	if err := s.GuildSetup(p, 1, "", true); err != nil {
		t.Fatal(err)
	}
	if err := s.GuildQuickSetup(p, req); StatusOf(err) != 409 {
		t.Fatal("stale form after Back was accepted", err)
	}
	req.Version++
	if _, err := s.CreateBase(p, "project", "Existing", "OLD", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.GuildQuickSetup(p, req); StatusOf(err) != 400 {
		t.Fatal("accepted after a project was created", err)
	}
}
