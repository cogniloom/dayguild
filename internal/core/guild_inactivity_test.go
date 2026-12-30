package core

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
)

func idleSnapshot(t *testing.T, s *Service, id string) *idleRule {
	t.Helper()
	var q *idleRule
	if e := s.Store.Read(func(tx *Tx) error { var e error; q, e = get[idleRule](tx, idleKind, id); return e }); e != nil {
		t.Fatal(e)
	}
	return q
}
func armIdle(t *testing.T, s *Service, r *Record) *idleRule {
	t.Helper()
	q := idleSnapshot(t, s, r.ID)
	out, e := s.GuildInactivity(admin, InactivityInput{ID: r.ID, Version: q.Version, RecordVersion: r.Version, Action: "arm", Count: 1, Unit: "minutes", Target: "reviewer"})
	if e != nil || out["next"] != q.Since.Add(time.Minute) {
		t.Fatal(out, e)
	}
	return idleSnapshot(t, s, r.ID)
}
func TestInactivityRestartRace(t *testing.T) {
	s, r := queueFixture(t, true)
	q := armIdle(t, s, r)
	path := filepath.Join(t.TempDir(), "restart.db")
	if e := s.Store.Backup(path); e != nil {
		t.Fatal(e)
	}
	st, e := NewStore(path)
	if e != nil {
		t.Fatal(e)
	}
	defer st.Close()
	st.guild = s.Store.guild
	s = &Service{Store: st}
	if _, _, e = s.ExpireInactivity(q.due().Add(-time.Nanosecond), 0); e != nil {
		t.Fatal(e)
	}
	if idleSnapshot(t, s, r.ID).Owner != "writer" {
		t.Fatal("early")
	}
	start := make(chan struct{})
	results := make(chan error, 8)
	for range 8 {
		go func() { <-start; results <- s.expireIdle(q, q.due()) }()
	}
	close(start)
	for range 8 {
		if e = <-results; e != nil {
			t.Fatal(e)
		}
	}
	if _, _, e = s.ExpireInactivity(q.due().Add(time.Hour), 0); e != nil {
		t.Fatal(e)
	}
	after := idleSnapshot(t, s, r.ID)
	if after.Owner != "reviewer" || after.Target != "" || queueJob(t, s, "writer").State != "cancelled" || queueJob(t, s, "reviewer").SourceVersion != r.Version+1 {
		t.Fatal(after)
	}
	events, e := st.Audit(r.ID, 100)
	if e != nil {
		t.Fatal(e)
	}
	count := 0
	for _, a := range events {
		if a.Action == "assignment.inactive" {
			count++
		}
	}
	if count != 1 {
		t.Fatal(count)
	}
	if claimQueueTask(t, s)["id"] != queueJob(t, s, "reviewer").ID {
		t.Fatal("wrong lease")
	}
	if j, e := s.GuildClaim(admin.ID, "worker", "byos"); e != nil || j != nil {
		t.Fatal(j, e)
	}
	for _, target := range []string{"writer", "reviewer"} {
		if _, e = s.GuildInactivity(admin, InactivityInput{ID: r.ID, Version: after.Version, RecordVersion: r.Version + 1, Action: "arm", Count: 1, Unit: "hours", Target: target}); e == nil {
			t.Fatal("cycle")
		}
	}
}
func TestInactivityGuards(t *testing.T) {
	for _, test := range []string{"progress", "owner", "done", "pause", "decision", "disable", "edit", "ping"} {
		t.Run(test, func(t *testing.T) {
			var s *Service
			var r *Record
			if test == "decision" {
				s, r, _ = blockedDecisionFixture(t)
			} else {
				s, r = queueFixture(t, true)
			}
			q := armIdle(t, s, r)
			switch test {
			case "pause":
				setGuildPause(t, s, r.BaseID, true)
			case "progress", "owner", "done", "ping":
				switch test {
				case "progress":
					r.Progress = 42
				case "owner":
					r.Assignees = nil
				case "done":
					r.Status = "done"
				case "ping":
					r.Title += " [ping]"
				}
				r = call(t, s, "records.save", r).(*Record)
				if test == "progress" {
					updated := idleSnapshot(t, s, r.ID)
					if !updated.Since.After(q.Since) || updated.Since.Format(time.RFC3339Nano) != r.UpdatedAt {
						t.Fatal(updated)
					}
				}
			case "disable", "edit":
				x := InactivityInput{ID: r.ID, RecordVersion: r.Version, Version: q.Version, Action: "disable"}
				if test == "edit" {
					x.Action = "arm"
					x.Count = 2
					x.Unit = "days"
					x.Target = "reviewer"
				}
				out, e := s.GuildInactivity(admin, x)
				if e != nil {
					t.Fatal(e)
				}
				if test == "edit" && out["next"] != q.Since.Add(48*time.Hour) {
					t.Fatal(out)
				}
				if _, e = s.GuildInactivity(admin, x); e == nil {
					t.Fatal("stale edit")
				}
			}
			if e := s.expireIdle(q, q.due()); e != nil {
				t.Fatal(e)
			}
			if _, _, e := s.ExpireInactivity(q.due(), 0); e != nil {
				t.Fatal(e)
			}
			if e := s.Store.Read(func(tx *Tx) error {
				current, e := get[Record](tx, "record", r.ID)
				if e != nil {
					return e
				}
				if hasString(current.Assignees, "reviewer") != (test == "ping") {
					t.Errorf("unexpected assignment %v", current.Assignees)
				}
				return nil
			}); e != nil {
				t.Fatal(e)
			}
		})
	}
}

func TestInactivityWorkerBoundary(t *testing.T) {
	s, r := queueFixture(t, true)
	armIdle(t, s, r)
	job := claimQueueTask(t, s)
	event := codex.Event{ID: job["id"].(string), Lease: job["lease"].(string), Type: "progress", Activity: &codex.Activity{Status: "running"}}
	send := func() {
		t.Helper()
		if e := s.GuildEvent(admin.ID, "worker", event); e != nil {
			t.Fatal(e)
		}
	}
	if e := s.Store.Write(admin, func(tx *Tx) error {
		q, e := get[idleRule](tx, idleKind, r.ID)
		if e != nil {
			return e
		}
		q.Since = time.Now().UTC().Add(-59 * time.Second)
		return tx.put(idleKind, q)
	}); e != nil {
		t.Fatal(e)
	}
	old := idleSnapshot(t, s, r.ID)
	send()
	if idleSnapshot(t, s, r.ID).Version != old.Version {
		t.Fatal("ping reset")
	}
	event.Activity.Diff = "+draft"
	send()
	current := idleSnapshot(t, s, r.ID)
	if !current.Since.Before(old.due()) || !current.Since.After(old.Since) {
		t.Fatal("progress outside final second")
	}
	send()
	if idleSnapshot(t, s, r.ID).Version != current.Version {
		t.Fatal("duplicate reset")
	}
	event.Activity.Diff = " \t\r\n"
	send()
	if idleSnapshot(t, s, r.ID).Version != current.Version {
		t.Fatal("blank heartbeat reset the deadline")
	}
	event.Activity.Diff = ""
	send()
	event.Activity.Diff = "+draft"
	send()
	if idleSnapshot(t, s, r.ID).Version != current.Version {
		t.Fatal("duplicate following heartbeat reset the deadline")
	}
	if e := s.expireIdle(old, old.due()); e != nil {
		t.Fatal(e)
	}
	if _, _, e := s.ExpireInactivity(old.due(), 0); e != nil {
		t.Fatal(e)
	}
	if idleSnapshot(t, s, r.ID).Owner != "writer" {
		t.Fatal("stale transfer")
	}
	if _, _, e := s.ExpireInactivity(current.due(), 0); e != nil {
		t.Fatal(e)
	}
	if idleSnapshot(t, s, r.ID).Owner != "writer" || queueJob(t, s, "writer").State != "running" {
		t.Fatal("timer interrupted live work")
	}
}

func TestInactivityGuardsDuringExpiry(t *testing.T) {
	for _, test := range []string{
		"running", "approval", "decision reply", "review", "interrupted", "uncertain", "cancelled",
		"failed", "recovery", "coordinator", "QA", "delegated review", "quota", "other member", "token",
		"stale", "background off", "archived target", "admin disabled", "comment", "future", "hold",
		"review status", "manual hold", "expired lease", "previous work", "recovered", "start pending",
		"coordinated transfer", "evidence", "keep current specialist",
	} {
		t.Run(test, func(t *testing.T) {
			s, r := queueFixture(t, true)
			q := armIdle(t, s, r)
			job := queueJob(t, s, "writer")
			if err := s.Store.Write(admin, func(tx *Tx) error {
				switch test {
				case "running":
					job.State, job.Lease = "running", "active"
				case "approval":
					job.Question = &codex.Question{Approval: &codex.HumanCommand{}}
				case "decision reply":
					job.DecisionFrom = "decision"
				case "review", "cancelled", "failed", "uncertain":
					job.State = test
				case "interrupted":
					job.NoReplay = true
				case "recovery":
					job.Recovery = "checking"
				case "expired lease":
					job.Deadline = time.Now().Add(-time.Hour).Unix()
				case "previous work":
					job.LastWorkedAt = Now()
				case "recovered":
					job.RecoveryFrom = "source-run"
				case "start pending":
					job.StartPending = true
				case "coordinated transfer":
					job.CoordinationTransfer = true
				case "evidence":
					job.AwaitEvidence = true
				case "coordinator":
					job.AutonomyRole = "dawn"
				case "QA":
					job.AutonomyRole = "qa"
				case "delegated review":
					job.RequireReview = true
				case "quota":
					job.State, job.Text = "blocked", usageWindowBlock
				case "other member":
					job.Owner = "other"
				case "token":
					job.TokenID = "scoped"
				case "stale":
					job.SourceVersion--
				case "background off":
					account := tx.personal(admin.ID)
					account.Config.Background = false
					return tx.put(guildPrivate, account)
				case "archived target":
					agent, err := get[Resource](tx, "resource", "reviewer")
					if err != nil {
						return err
					}
					agent.Archived = true
					return tx.put("resource", agent)
				case "admin disabled":
					user, err := get[User](tx, "user", admin.ID)
					if err != nil {
						return err
					}
					user.Disabled = true
					return tx.put("user", user)
				case "comment":
					return tx.put("comment", &Comment{RecordID: r.ID, AuthorID: admin.ID, Body: strings.Repeat("Long context. ", 120) + "Do not reassign this task."})
				case "future":
					r.NotBefore = time.Now().Add(48 * time.Hour).UTC().Format(time.DateOnly)
					return tx.put("record", r)
				case "hold":
					r.Tags = []string{"on-hold"}
					return tx.put("record", r)
				case "review status":
					r.Status = "review"
					return tx.put("record", r)
				case "manual hold":
					r.Description = "Owner instruction. Hold until the editor approves this."
					return tx.put("record", r)
				case "keep current specialist":
					return tx.put("comment", &Comment{RecordID: r.ID, AuthorID: admin.ID, Body: "Owner request: Keep this task assigned to Writer."})
				}
				return tx.put(guildRun, job)
			}); err != nil {
				t.Fatal(err)
			}
			if _, _, err := s.ExpireInactivity(q.due().Add(time.Hour), 0); err != nil {
				t.Fatal(err)
			}
			if after := idleSnapshot(t, s, r.ID); after.Owner != "writer" || after.Target != "reviewer" {
				t.Fatal("automatic reassignment over a hold", after)
			}
		})
	}
}

func TestInactivityRestrictsOwnershipAndTarget(t *testing.T) {
	s, r := queueFixture(t, true)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		if err := newTeammate(tx, "dawn", "Dawn", "Coordinator"); err != nil {
			return err
		}
		return tx.put("resource", &Resource{Meta: Meta{ID: "human"}, Name: "Human", Kind: "person", UserID: admin.ID})
	}); err != nil {
		t.Fatal(err)
	}
	q := idleSnapshot(t, s, r.ID)
	x := InactivityInput{ID: r.ID, RecordVersion: r.Version, Version: q.Version, Action: "arm", Count: 1, Unit: "hours"}
	for _, id := range []string{"writer", "dawn", "human", "missing"} {
		x.Target = id
		if _, err := s.GuildInactivity(admin, x); err == nil {
			t.Fatalf("invalid recipient %s", id)
		}
	}
	x.Target = "reviewer"
	for _, actor := range []Principal{{Role: "admin", ID: admin.ID, TokenScope: "all"}, {Role: "admin", ID: admin.ID, TokenID: "token"}, {Role: "editor", ID: admin.ID}} {
		if _, err := s.GuildInactivity(actor, x); StatusOf(err) != 403 {
			t.Fatalf("non-owner could arm: %v", err)
		}
	}
	for _, id := range []string{"human", "dawn"} {
		r.Assignees = []string{id}
		r = call(t, s, "records.save", r).(*Record)
		x.Version, x.RecordVersion = 0, r.Version
		if _, err := s.GuildInactivity(admin, x); err == nil {
			t.Fatalf("could schedule away from %s", id)
		}
	}
}

func TestInactivityReconnectBeforeTimer(t *testing.T) {
	for _, state := range []string{"queued", "waiting for connection"} {
		t.Run(state, func(t *testing.T) {
			s, r := queueFixture(t, true)
			q := armIdle(t, s, r)
			if state != "queued" {
				j := queueJob(t, s, "writer")
				j.State, j.Text, j.WaitingForBackground = "blocked", waitingForBackground, true
				if err := s.Store.Write(admin, func(tx *Tx) error { return tx.put(guildRun, j) }); err != nil {
					t.Fatal(err)
				}
			}
			q.Since = time.Now().UTC().Add(-2 * time.Minute)
			if err := s.Store.Write(admin, func(tx *Tx) error { return tx.put(idleKind, q) }); err != nil {
				t.Fatal(err)
			}
			if job, err := s.GuildClaim(admin.ID, "worker", "byos"); job != nil || err != nil {
				t.Fatalf("reconnect claimed overdue assignment %v %v", job, err)
			}
			if _, _, err := s.ExpireInactivity(time.Now().UTC(), 0); err != nil {
				t.Fatal(err)
			}
			if claimQueueTask(t, s)["id"] != queueJob(t, s, "reviewer").ID {
				t.Fatal("wrong owner on reconnect")
			}
		})
	}
}

func TestInactivityExplicitRetry(t *testing.T) {
	s, r := queueFixture(t, true)
	q := armIdle(t, s, r)
	q.Since = time.Now().UTC().Add(-2 * time.Minute)
	if err := s.Store.Write(admin, func(tx *Tx) error { return tx.put(idleKind, q) }); err != nil {
		t.Fatal(err)
	}
	job := queueJob(t, s, "writer")
	for _, action := range []string{"cancel", "retry"} {
		if _, err := s.GuildAction(admin, "job", GuildAction{Action: action, ID: job.ID}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.expireIdle(q, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if after := idleSnapshot(t, s, r.ID); after.Target != "" || !after.Since.After(q.Since) || claimQueueTask(t, s)["id"] != job.ID {
		t.Fatal("prior rule survived the owner's retry", after)
	}
}

func TestInactivityHeldRulesYieldToNextBatchAndFutureDeadline(t *testing.T) {
	s, r := queueFixture(t, true)
	// Every rule in the first batch is held. None should starve the next
	// eligible assignment or cause perpetual immediate polling.
	now := time.Now().UTC()
	for n := range claimBatchLimit {
		held := call(t, s, "records.save", Record{
			BaseID: r.BaseID, Title: "On hold", Kind: "task", Status: "backlog",
			Priority: "normal", Assignees: []string{"writer"},
		}).(*Record)
		q := armIdle(t, s, held)
		q.Since = now.Add(-time.Hour - time.Duration(n)*time.Minute)
		if err := s.Store.Write(admin, func(tx *Tx) error { return tx.put(idleKind, q) }); err != nil {
			t.Fatal(err)
		}
	}
	run := armIdle(t, s, r)
	now = run.due()
	next, offset, err := s.ExpireInactivity(now, 0)
	if err != nil || offset != claimBatchLimit || !next.Equal(now) || idleSnapshot(t, s, r.ID).Owner != "writer" {
		t.Fatal("first pass failed to yield", next, offset, err)
	}
	next, offset, err = s.ExpireInactivity(now, offset)
	if err != nil || offset != 0 || !next.Equal(now.Add(idleRetry)) || idleSnapshot(t, s, r.ID).Owner != "reviewer" {
		t.Fatal("held batch starved assignment or did not back off", next, offset, err)
	}
	future := call(t, s, "records.save", Record{
		BaseID: r.BaseID, Title: "Later", Kind: "task", Status: "backlog",
		Priority: "normal", Assignees: []string{"writer"},
	}).(*Record)
	event := armIdle(t, s, future)
	event.Since = now
	if err := s.Store.Write(admin, func(tx *Tx) error { return tx.put(idleKind, event) }); err != nil {
		t.Fatal(err)
	}
	next, offset, err = s.ExpireInactivity(now, 0)
	if err != nil || offset != 0 || !next.Equal(event.due()) {
		t.Fatal("backoff hid earlier future deadline", next, offset, err)
	}
}

func TestInactivityCycleAndScope(t *testing.T) {
	s, r := queueFixture(t, true)
	if e := s.Store.Write(admin, func(tx *Tx) error { return newTeammate(tx, "editor", "editor", "editor") }); e != nil {
		t.Fatal(e)
	}
	q := armIdle(t, s, r)
	if _, _, e := s.ExpireInactivity(q.due(), 0); e != nil {
		t.Fatal(e)
	}
	q = idleSnapshot(t, s, r.ID)
	x := InactivityInput{ID: r.ID, Version: q.Version, RecordVersion: r.Version + 1, Action: "arm", Count: 1, Unit: "hours", Target: "editor"}
	if _, e := s.GuildInactivity(Principal{ID: admin.ID, Role: "editor"}, x); e == nil {
		t.Fatal("editor configured rule")
	}
	out, e := s.GuildInactivity(admin, x)
	if e != nil || out["next"] != q.Since.Add(time.Hour) {
		t.Fatal(out, e)
	}
	if _, _, e := s.ExpireInactivity(q.Since.Add(time.Hour), 0); e != nil {
		t.Fatal(e)
	}
	q = idleSnapshot(t, s, r.ID)
	if q.Owner != "editor" {
		t.Fatal(q)
	}
	x.Version = q.Version
	x.RecordVersion++
	x.Target = "writer"
	if _, e = s.GuildInactivity(admin, x); e == nil {
		t.Fatal("three-way cycle")
	}
}

func TestInactivityOfflineRestartClaims(t *testing.T) {
	s, r := queueFixture(t, true)
	setConnected := func(connected bool) {
		t.Helper()
		if err := s.Store.Write(admin, func(tx *Tx) error {
			p := tx.personal(admin.ID)
			p.Config.Connected = connected
			return tx.put(guildPrivate, p)
		}); err != nil {
			t.Fatal(err)
		}
	}
	setConnected(false)
	q := armIdle(t, s, r)
	if _, _, err := s.ExpireInactivity(q.due(), 0); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "offline.db")
	if err := s.Store.Backup(path); err != nil {
		t.Fatal(err)
	}
	st, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.guild = s.Store.guild
	s = &Service{Store: st}
	if err := s.expireIdle(q, q.due()); err != nil {
		t.Fatal(err)
	}
	pending := queueJob(t, s, "reviewer")
	if !pending.waitingForConnection() || pending.SourceVersion != r.Version+1 {
		t.Fatal("replacement did not wait for reconnect")
	}
	setConnected(true)
	const attempts = 8
	start := make(chan struct{})
	type result struct {
		job map[string]any
		err error
	}
	results := make(chan result, attempts)
	for i := 0; i < attempts; i++ {
		go func() {
			<-start
			j, err := s.GuildClaim(admin.ID, "worker", "byos")
			results <- result{j, err}
		}()
	}
	close(start)
	count := 0
	for i := 0; i < attempts; i++ {
		res := <-results
		if res.err != nil {
			t.Error(res.err)
		}
		if res.job == nil {
			continue
		}
		count++
		if res.job["id"] != pending.ID || res.job["kind"] != "task" {
			t.Error("wrong assignment leased")
		}
	}
	if count != 1 {
		t.Fatalf("got %d leases, want one", count)
	}
	if old := queueJob(t, s, "writer"); old.State != "cancelled" || old.Turns != 0 {
		t.Error("previous assignment still active or started")
	}
	if j := queueJob(t, s, "reviewer"); j.State != "running" || j.SourceVersion != r.Version+1 || j.WaitingForBackground {
		t.Error("replacement did not resume at current revision")
	}
}
