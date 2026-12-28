package core

import (
	"github.com/cogniloom/dayguild/internal/codex"
	"strings"
	"testing"
	"time"
)

func workspaceFixture() (GuildClaimOptions, WorkspaceReport) {
	id := strings.Repeat("a", 32)
	return GuildClaimOptions{Installation: GuildInstallation{ID: id, Platform: "linux-amd64"}, Workspaces: true, Parallelism: 2}, WorkspaceReport{InstallationID: id, Sources: []WorkspaceSource{{ID: strings.Repeat("b", 64), Label: "test/project"}}}
}

func TestWorkspaceRoutesOnlyConfirmedTasks(t *testing.T) {
	s, r := queueFixture(t, true)
	o, v := workspaceFixture()
	link := WorkspaceLink{ProjectID: r.BaseID, SourceID: v.Sources[0].ID}
	report := func(want int) {
		t.Helper()
		links, e := s.ReportWorkspaces(admin.ID, "worker", o, v)
		if e != nil || len(links) != want || want > 0 && links[0] != link {
			t.Fatal(links, e)
		}
	}
	held := func(opts GuildClaimOptions) {
		t.Helper()
		j, e := s.GuildClaimWithOptions(admin.ID, "worker", "byos", opts)
		if e != nil || j != nil {
			t.Fatalf("unexpected lease %v %v", j, e)
		}
	}
	report(0)
	if e := s.LinkWorkspace(admin, o.Installation.ID, link, ""); e != nil {
		t.Fatal(e)
	}
	held(o)
	report(1)
	v.Bound = []WorkspaceBinding{{r.BaseID, "managed", strings.Repeat("c", 64)}}
	report(1)
	held(o)
	v.Bound[0].SourceID = link.SourceID
	report(1)
	held(GuildClaimOptions{})
	other := o
	other.Installation.ID = strings.Repeat("c", 32)
	held(other)
	other = o
	other.Workspaces = false
	held(other)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		a := tx.personal(admin.ID)
		a.Workspaces[0].Seen = time.Now().Unix() - 1000
		a.Runners = []personalRunner{{Hash: a.WorkerHash, Connected: true}, {Hash: HashToken("second"), Connected: true}}
		return tx.put(guildPrivate, a)
	}); err != nil {
		t.Fatal(err)
	}
	held(o)
	if _, e := s.ReportWorkspaces(admin.ID, "second", o, v); e == nil {
		t.Fatal("pairing took over catalog")
	}
	report(1)
	if j, e := s.GuildClaimWithOptions(admin.ID, "second", "byos", o); e != nil || j != nil {
		t.Fatal("cross-pair lease", j, e)
	}
	// Ordinary projects are still eligible on another host.
	b := parallelProject(t, s, "BBB")
	if j, e := s.GuildClaimWithOptions(admin.ID, "second", "byos", other); e != nil || j["projectId"] != b.BaseID {
		t.Fatal(j, e)
	}
	j, e := s.GuildClaimWithOptions(admin.ID, "worker", "byos", o)
	if e != nil || j["projectId"] != r.BaseID || j["workspaceSourceId"] != link.SourceID || j["executionAllowed"] != true {
		t.Fatal(j, e)
	}
	if s.LinkWorkspace(admin, v.InstallationID, WorkspaceLink{ProjectID: r.BaseID}, "") == nil {
		t.Fatal("active link removed")
	}
}

func TestWorkspaceOneWakeAndRevocation(t *testing.T) {
	s, r := queueFixture(t, true)
	o, v := workspaceFixture()
	link := WorkspaceLink{ProjectID: r.BaseID, SourceID: v.Sources[0].ID}
	block := func() {
		t.Helper()
		j, e := s.GuildClaimWithOptions(admin.ID, "worker", "byos", o)
		if e != nil || j == nil {
			t.Fatal("no lease", e)
		}
		if e := s.GuildEvent(admin.ID, "worker", codex.Event{ID: j["id"].(string), Lease: j["lease"].(string), Type: "result", Outcome: "block", Text: "No usable Git checkout was found."}); e != nil {
			t.Fatal(e)
		}
	}
	report := func() {
		t.Helper()
		if _, e := s.ReportWorkspaces(admin.ID, "worker", o, v); e != nil {
			t.Fatal(e)
		}
	}
	block()
	report()
	if e := s.LinkWorkspace(admin, v.InstallationID, link, ""); e != nil {
		t.Fatal(e)
	}
	v.Bound = []WorkspaceBinding{{r.BaseID, "managed", link.SourceID}}
	report()
	block()
	v.Bound = nil
	report()
	v.Bound = []WorkspaceBinding{{r.BaseID, "managed", link.SourceID}}
	report()
	if j, e := s.GuildClaimWithOptions(admin.ID, "worker", "byos", o); e != nil || j != nil {
		t.Fatal("replayed", j, e)
	}
	if e := s.LinkWorkspace(admin, v.InstallationID, WorkspaceLink{ProjectID: r.BaseID}, ""); e != nil {
		t.Fatal(e)
	}
	if links, e := s.ReportWorkspaces(admin.ID, "worker", o, v); e != nil || len(links) != 0 {
		t.Fatal(links, e)
	}
	if _, e := s.GuildAction(admin, "control", GuildAction{Action: "disconnect"}); e != nil {
		t.Fatal(e)
	}
	if hosts, e := s.GuildWorkspaces(admin); e != nil || len(hosts) != 0 {
		t.Fatal(hosts, e)
	}
	if _, e := s.ReportWorkspaces(admin.ID, "worker", o, v); e == nil {
		t.Fatal("disconnected catalog")
	}
}

func TestWorkspaceValidationAndVisibility(t *testing.T) {
	s, r := queueFixture(t, true)
	o, v := workspaceFixture()
	link := WorkspaceLink{ProjectID: r.BaseID, SourceID: v.Sources[0].ID}
	if s.LinkWorkspace(admin, v.InstallationID, link, "") == nil {
		t.Fatal("accepted unknown host")
	}
	for _, label := range []string{"", "..", "/home/user", "git@example.test", "https://secret.test", "slug/a/b", "<img>"} {
		v.Sources[0].Label = label
		if _, e := s.ReportWorkspaces(admin.ID, "worker", o, v); e == nil {
			t.Fatal(label)
		}
	}
	v.Sources[0].Label = "owner/repo"
	if _, e := s.ReportWorkspaces(admin.ID, "worker", o, v); e != nil {
		t.Fatal(e)
	}
	if s.LinkWorkspace(admin, v.InstallationID, WorkspaceLink{ProjectID: r.BaseID, SourceID: strings.Repeat("c", 64)}, "") == nil {
		t.Fatal("accepted unknown source")
	}
	if s.LinkWorkspace(admin, v.InstallationID, WorkspaceLink{ProjectID: "other", SourceID: link.SourceID}, "") == nil {
		t.Fatal("accepted foreign project")
	}
	if e := s.LinkWorkspace(admin, v.InstallationID, link, ""); e != nil {
		t.Fatal(e)
	}
	other := admin
	other.TokenID = "scoped"
	if _, e := s.GuildWorkspaces(other); e == nil {
		t.Fatal("API token got catalog")
	}
	setGuildPause(t, s, r.BaseID, true)
	if s.LinkWorkspace(admin, v.InstallationID, link, "") == nil {
		t.Fatal("paused project")
	}
	v.Bound = []WorkspaceBinding{{r.BaseID, "managed", link.SourceID}, {"foreign", "folder", ""}}
	if links, e := s.ReportWorkspaces(admin.ID, "worker", o, v); e != nil || len(links) > 0 {
		t.Fatal(links, e)
	}
	if hosts, e := s.GuildWorkspaces(admin); e != nil || len(hosts) != 1 || len(hosts[0].Bound) != 0 || len(hosts[0].Links) != 0 {
		t.Fatal(hosts, e)
	}
	if _, e := s.GuildAction(admin, "pair", GuildAction{Mode: "byos"}); e != nil {
		t.Fatal(e)
	}
	if hosts, e := s.GuildWorkspaces(admin); e != nil || len(hosts) != 0 {
		t.Fatal(hosts, e)
	}
}

func TestWorkspaceRemovedSourceAndPollIdempotence(t *testing.T) {
	s, r := queueFixture(t, true)
	o, v := workspaceFixture()
	link := WorkspaceLink{ProjectID: r.BaseID, SourceID: v.Sources[0].ID}
	report := func(want int) {
		t.Helper()
		links, e := s.ReportWorkspaces(admin.ID, "worker", o, v)
		if e != nil || len(links) != want {
			t.Fatal(links, e)
		}
	}
	report(0)
	if e := s.LinkWorkspace(admin, v.InstallationID, link, ""); e != nil {
		t.Fatal(e)
	}
	v.Bound = []WorkspaceBinding{{r.BaseID, "managed", link.SourceID}}
	report(1)
	revision := func() int64 {
		var version int64
		if e := s.Store.Read(func(tx *Tx) error { version = tx.personal(admin.ID).Version; return nil }); e != nil {
			t.Fatal(e)
		}
		return version
	}
	before := revision()
	report(1)
	if revision() != before {
		t.Fatal("unchanged heartbeat rewrote private catalog")
	}
	v.Sources = nil
	report(0)
	if j, e := s.GuildClaimWithOptions(admin.ID, "worker", "byos", o); e != nil || j != nil {
		t.Fatal("source removed but job claimed", j, e)
	}
	if e := s.LinkWorkspace(admin, v.InstallationID, WorkspaceLink{ProjectID: r.BaseID}, link.SourceID); e != nil {
		t.Fatal(e)
	}
	// An old acknowledgment arriving after unlink cannot recreate the link.
	v.Sources = []WorkspaceSource{{ID: link.SourceID, Label: "owner/repo"}}
	report(0)
	j, e := s.GuildClaimWithOptions(admin.ID, "worker", "byos", o)
	if e != nil || j["projectId"] != r.BaseID || j["workspaceSourceId"] != nil {
		t.Fatal(j, e)
	}
}

func TestWorkspaceUnlinkBeforeFirstLease(t *testing.T) {
	s, r := queueFixture(t, true)
	o, v := workspaceFixture()
	link := WorkspaceLink{ProjectID: r.BaseID, SourceID: v.Sources[0].ID}
	initial := claimQueueTask(t, s)
	if e := s.GuildEvent(admin.ID, "worker", codex.Event{ID: initial["id"].(string), Lease: initial["lease"].(string), Type: "result", Outcome: "block", Text: "No usable Git checkout was found."}); e != nil {
		t.Fatal(e)
	}
	if _, e := s.ReportWorkspaces(admin.ID, "worker", o, v); e != nil {
		t.Fatal(e)
	}
	if e := s.LinkWorkspace(admin, v.InstallationID, link, ""); e != nil {
		t.Fatal(e)
	}
	v.Bound = []WorkspaceBinding{{r.BaseID, "managed", link.SourceID}}
	if _, e := s.ReportWorkspaces(admin.ID, "worker", o, v); e != nil {
		t.Fatal(e)
	}
	if e := s.LinkWorkspace(admin, v.InstallationID, WorkspaceLink{ProjectID: r.BaseID}, link.SourceID); e != nil {
		t.Fatal(e)
	}
	if j, e := s.GuildClaimWithOptions(admin.ID, "worker", "byos", o); e != nil || j != nil {
		t.Fatal("unlinked job claimed", j, e)
	}
	if prev := queueJob(t, s, "writer"); prev.ID != initial["id"] || prev.State != "blocked" {
		t.Fatal("original blocker lost")
	}
}

func isolatedWorkspace(t *testing.T, s *Service, id string) (GuildClaimOptions, WorkspaceReport) {
	t.Helper()
	o, v := workspaceFixture()
	o.Isolation = true
	link := WorkspaceLink{ProjectID: id, SourceID: v.Sources[0].ID, Isolated: true}
	if _, err := s.ReportWorkspaces(admin.ID, "worker", o, v); err != nil {
		t.Fatal(err)
	}
	stale := link
	stale.Isolated = false
	if err := s.LinkWorkspace(admin, v.InstallationID, stale, ""); err == nil {
		t.Fatal("stale mode approved")
	}
	if err := s.LinkWorkspace(admin, v.InstallationID, link, ""); err != nil {
		t.Fatal(err)
	}
	v.Bound = []WorkspaceBinding{{id, "managed", link.SourceID}}
	if links, err := s.ReportWorkspaces(admin.ID, "worker", o, v); err != nil || len(links) != 1 {
		t.Fatal(links, err)
	}
	if hosts, err := s.GuildWorkspaces(admin); err != nil || len(hosts) != 1 || !hosts[0].Isolation || len(hosts[0].Links) != 1 || !hosts[0].Links[0].Isolated {
		t.Fatal(hosts, err)
	}
	return o, v
}

func TestWorkspaceIsolatedParallelIssues(t *testing.T) {
	s, r := queueFixture(t, true)
	o, v := isolatedWorkspace(t, s, r.BaseID)
	o.Parallelism = 4
	if err := s.Store.Write(admin, func(tx *Tx) error {
		job := assignmentJob(admin.ID, r, "writer")
		return tx.put(guildRun, job)
	}); err != nil {
		t.Fatal(err)
	}
	second := parallelTask(t, s, r.BaseID)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		a := tx.personal(admin.ID)
		a.Runners = []personalRunner{{Hash: a.WorkerHash, Connected: true}, {Hash: HashToken("second"), Connected: true}}
		return tx.put(guildPrivate, a)
	}); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if j, e := s.GuildClaimWithOptions(admin.ID, "second", "byos", o); e != nil || j != nil {
			t.Fatal("cross-runner lease", j, e)
		}
		j, e := s.GuildClaimWithOptions(admin.ID, "worker", "byos", o)
		if e != nil || j == nil || j["recordId"] != []string{r.ID, second.ID}[i] || j["isolated"] != true || j["workspaceSourceId"] != v.Sources[0].ID {
			t.Fatal("expected separate isolated issue", j, e)
		}
	}
	if j, e := s.GuildClaimWithOptions(admin.ID, "worker", "byos", o); e != nil || j != nil {
		t.Fatal("same issue overlapped", j, e)
	}
}

func TestWorkspaceIsolationModeChangeAndQA(t *testing.T) {
	s, r := queueFixture(t, true)
	o, v := isolatedWorkspace(t, s, r.BaseID)
	o.Autonomy = true
	issue := func() map[string]any {
		t.Helper()
		j, e := s.GuildClaimWithOptions(admin.ID, "worker", "byos", o)
		if e != nil || j["recordId"] != r.ID || j["isolated"] != true || j["workspaceSourceId"] != v.Sources[0].ID {
			t.Fatal("wrong workspace", j, e)
		}
		return j
	}
	completeAutonomous(t, s, issue(), "continue", "Draft in issue clone.")
	completeAutonomous(t, s, issue(), "complete", "Checked draft in issue clone.")
	direct := o
	direct.Isolation = false
	if links, e := s.ReportWorkspaces(admin.ID, "worker", direct, v); e != nil || len(links) != 0 {
		t.Fatal("silent mode change", links, e)
	}
	for _, claim := range []GuildClaimOptions{o, direct} {
		if j, e := s.GuildClaimWithOptions(admin.ID, "worker", "byos", claim); e != nil || j != nil {
			t.Fatal("wrong mode leased", j, e)
		}
	}
	if e := s.LinkWorkspace(admin, v.InstallationID, WorkspaceLink{ProjectID: r.BaseID}, v.Sources[0].ID); e == nil {
		t.Fatal("detached pending QA")
	}
	if _, e := s.ReportWorkspaces(admin.ID, "worker", o, v); e != nil {
		t.Fatal(e)
	}
	if q := issue(); q["reviewOnly"] != true {
		t.Fatal("no QA")
	}
}

func TestWorkspaceIsolationRecovery(t *testing.T) {
	s, r := queueFixture(t, true)
	o, v := isolatedWorkspace(t, s, r.BaseID)
	o.Autonomy = true
	o.Recovery = "ready"
	j, e := s.GuildClaimWithOptions(admin.ID, "worker", "byos", o)
	if e != nil || j == nil {
		t.Fatal("no first lease", e)
	}
	recoveryEvent(t, s, j, codex.Event{Type: "error", Error: "server unavailable", RuntimeFailure: true})
	due(t, s, j["id"].(string))
	next, e := s.GuildClaimWithOptions(admin.ID, "worker", "byos", o)
	if e != nil || next["id"] == j["id"] || next["recordId"] != r.ID || next["isolated"] != true || next["workspaceSourceId"] != v.Sources[0].ID {
		t.Fatal(next, e)
	}
	if job := readAutonomous(t, s, next["id"].(string)); job.Workspace == nil || !job.Workspace.Isolated || job.RecoveryFrom != j["id"] {
		t.Fatal("recovery affinity lost")
	}
}

func TestWorkspaceDrainGivesConnectAnIdlePoll(t *testing.T) {
	s, _ := queueFixture(t, true)
	o, v := workspaceFixture()
	claim := func() map[string]any {
		t.Helper()
		j, e := s.GuildClaimWithOptions(admin.ID, "worker", "byos", o)
		if e != nil {
			t.Fatal(e)
		}
		return j
	}
	active := claim()
	linked := parallelProject(t, s, "BBB")
	other := parallelProject(t, s, "CCC")
	for range 18 {
		parallelTask(t, s, other.BaseID)
	}
	if _, e := s.ReportWorkspaces(admin.ID, "worker", o, v); e != nil {
		t.Fatal(e)
	}
	link := WorkspaceLink{ProjectID: linked.BaseID, SourceID: v.Sources[0].ID}
	if e := s.LinkWorkspace(admin, v.InstallationID, link, ""); e != nil {
		t.Fatal(e)
	}
	if j := claim(); j != nil {
		t.Fatal("refilled slot during sync", j)
	}
	if _, e := s.GuildAction(admin, "chat", GuildAction{Text: "Hello"}); e != nil {
		t.Fatal(e)
	}
	chat := claim()
	if chat["kind"] != "chat" {
		t.Fatal("chat blocked by pending link")
	}
	for _, job := range []map[string]any{chat, active} {
		if _, e := s.GuildAction(admin, "job", GuildAction{Action: "cancel", ID: job["id"].(string)}); e != nil {
			t.Fatal(e)
		}
	}
	if j := claim(); j != nil {
		t.Fatal("did not allow an idle long poll", j)
	}
	if e := s.Store.Read(func(tx *Tx) error {
		wait := tx.personal(admin.ID).Workspaces[0].DrainUntil - time.Now().Unix()
		if wait <= 25 || wait > 45 {
			t.Fatal("wrong idle poll window", wait)
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	if _, e := s.GuildAction(admin, "control", GuildAction{Action: "status"}); e != nil {
		t.Fatal(e)
	}
	control := claim()
	if control["kind"] != "status" {
		t.Fatal("control blocked by pending link")
	}
	if _, e := s.GuildAction(admin, "job", GuildAction{Action: "cancel", ID: control["id"].(string)}); e != nil {
		t.Fatal(e)
	}
	v.Bound = []WorkspaceBinding{{linked.BaseID, "managed", link.SourceID}}
	if _, e := s.ReportWorkspaces(admin.ID, "worker", o, v); e != nil {
		t.Fatal(e)
	}
	if j := claim(); j["projectId"] != linked.BaseID || j["workspaceSourceId"] != link.SourceID {
		t.Fatal("linked task was not dispatched", j)
	}
	if j := claim(); j["projectId"] != other.BaseID {
		t.Fatal("ordinary work did not resume", j)
	}
}

func TestWorkspaceDrainLimitedToActionableLinks(t *testing.T) {
	for _, tc := range []string{"expired", "paused", "missing", "mode", "installation", "runner", "stale", "override", "mismatch", "no-task"} {
		t.Run(tc, func(t *testing.T) {
			s, r := queueFixture(t, true)
			other := parallelProject(t, s, "BBB")
			o, v := workspaceFixture()
			if _, e := s.ReportWorkspaces(admin.ID, "worker", o, v); e != nil {
				t.Fatal(e)
			}
			link := WorkspaceLink{ProjectID: r.BaseID, SourceID: v.Sources[0].ID}
			if e := s.LinkWorkspace(admin, v.InstallationID, link, ""); e != nil {
				t.Fatal(e)
			}
			token := "worker"
			switch tc {
			case "paused":
				setGuildPause(t, s, r.BaseID, true)
			case "mode":
				o.Isolation = true
			case "installation":
				o.Installation.ID = strings.Repeat("c", 32)
			case "no-task":
				r.Assignees = nil
				call(t, s, "records.save", r)
			case "missing", "override", "mismatch":
				if tc == "missing" {
					v.Sources = nil
				} else if tc == "override" {
					v.Bound = []WorkspaceBinding{{r.BaseID, "local", ""}}
				} else {
					v.Bound = []WorkspaceBinding{{r.BaseID, "managed", strings.Repeat("c", 64)}}
				}
				if _, e := s.ReportWorkspaces(admin.ID, "worker", o, v); e != nil {
					t.Fatal(e)
				}
			default:
				if e := s.Store.Write(admin, func(tx *Tx) error {
					a := tx.personal(admin.ID)
					switch tc {
					case "expired":
						a.Workspaces[0].DrainUntil = time.Now().Unix() - 1
					case "stale":
						a.Workspaces[0].Seen = time.Now().Unix() - workspaceFresh - 1
					case "runner":
						token = "another"
						a.Runners = []personalRunner{{Hash: a.WorkerHash, Connected: true}, {Hash: HashToken(token), Connected: true}}
					}
					return tx.put(guildPrivate, a)
				}); e != nil {
					t.Fatal(e)
				}
			}
			if j, e := s.GuildClaimWithOptions(admin.ID, token, "byos", o); e != nil || j["projectId"] != other.BaseID {
				t.Fatal("starved unrelated work", j, e)
			}
		})
	}
}

func TestWorkspaceDrainAfterMissedIdleSync(t *testing.T) {
	s, r := queueFixture(t, true)
	o, v := workspaceFixture()
	o.Isolation = true
	link := WorkspaceLink{ProjectID: r.BaseID, SourceID: v.Sources[0].ID, Isolated: true}
	if _, e := s.ReportWorkspaces(admin.ID, "worker", o, v); e != nil {
		t.Fatal(e)
	}
	if e := s.LinkWorkspace(admin, o.Installation.ID, link, ""); e != nil {
		t.Fatal(e)
	}
	other := parallelProject(t, s, "BBB")
	missed := o
	missed.Workspaces, missed.Isolation = false, false
	if j, e := s.GuildClaimWithOptions(admin.ID, "worker", "byos", missed); e != nil || j != nil {
		t.Fatal("no idle sync opportunity", j, e)
	}
	v.Bound = []WorkspaceBinding{{r.BaseID, "managed", link.SourceID}}
	if _, e := s.ReportWorkspaces(admin.ID, "worker", o, v); e != nil {
		t.Fatal(e)
	}
	if j, e := s.GuildClaimWithOptions(admin.ID, "worker", "byos", missed); e != nil || j["projectId"] != other.BaseID || j["workspaceSourceId"] != nil {
		t.Fatal("missing headers allowed a managed lease", j, e)
	}
	if j, e := s.GuildClaimWithOptions(admin.ID, "worker", "byos", o); e != nil || j["projectId"] != r.BaseID || j["isolated"] != true {
		t.Fatal("confirmed isolated lease did not start", j, e)
	}
}
