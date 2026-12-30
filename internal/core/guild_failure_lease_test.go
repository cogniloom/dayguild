package core

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

type failureRunner struct {
	key     string
	options GuildClaimOptions
}

// A second pairing gets its own login, installation and claim credentials.
// Synchronize at the service boundary without depending on which worker wins.
func failureRunners(t *testing.T, s *Service) [2]failureRunner {
	t.Helper()
	one, two := idleOptions(), idleOptions()
	two.Installation.ID = strings.Repeat("b", 32)
	return [2]failureRunner{{"worker", one}, {appendRunner(t, s, two, true), two}}
}

func raceForTask(t *testing.T, s *Service, workers [2]failureRunner) (int, map[string]any) {
	t.Helper()
	var jobs [2]map[string]any
	var errs [2]error
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	for i, w := range workers {
		ready.Add(1)
		done.Add(1)
		go func() {
			defer done.Done()
			ready.Done()
			<-start
			jobs[i], errs[i] = s.GuildClaimWithOptions(admin.ID, w.key, "byos", w.options)
		}()
	}
	ready.Wait()
	close(start)
	done.Wait()
	winner := -1
	for i, job := range jobs {
		if errs[i] != nil {
			t.Fatal("worker claim failed", errs[i])
		}
		if job == nil {
			continue
		}
		if winner != -1 || job["kind"] != "task" {
			t.Fatal("expected one task lease")
		}
		winner = i
	}
	if winner == -1 {
		t.Fatal("both connected runners missed the assignment")
	}
	rows, _ := runnerView(t, s, 2)
	for i, row := range rows {
		if !row.Connected || !row.Online || row.InstallationHint != workers[i].options.Installation.ID[:8] {
			t.Fatal("both distinct installations must be live")
		}
	}
	job := jobs[winner]
	actual := readAutonomous(t, s, job["id"].(string))
	if actual.State != "running" || actual.Lease == "" || actual.Lease != job["lease"] || actual.Runner != winner || actual.InstallationID != workers[winner].options.Installation.ID || actual.Turns != 1 {
		t.Fatal("persisted lease does not match the one winning worker")
	}
	return winner, job
}

func TestGuildFailureReleasesOneLeaseAcrossPairings(t *testing.T) {
	s, r := hiringFixture(t, false)
	initial := queueJob(t, s, "writer")
	workers := failureRunners(t, s)
	winner, job := raceForTask(t, s, workers)
	owner, other := workers[winner], workers[1-winner]
	if job["id"] != initial.ID {
		t.Fatal("wrong task")
	}
	const marker = "private worker failure marker"
	failure := codex.Event{Type: "error", ID: initial.ID, Lease: job["lease"].(string), Error: marker}
	if _, err := s.GuildPoll(admin.ID, other.key, failure.ID, failure.Lease); StatusOf(err) != 409 {
		t.Fatal("other pairing could poll this lease")
	}
	if err := s.GuildEvent(admin.ID, other.key, failure); StatusOf(err) != 409 {
		t.Fatal("other pairing could release this lease")
	}
	if _, err := s.GuildPoll(admin.ID, owner.key, failure.ID, failure.Lease); err != nil {
		t.Fatal("lost valid lease", err)
	}

	sent, err := s.GuildChat(admin, GuildAction{Text: "Check status of " + r.Key})
	if err != nil {
		t.Fatal(err)
	}
	chat := runnerClaim(t, s, other.key, other.options, "chat")
	if chat["id"] != sent.JobID {
		t.Fatal("missing independent status conversation")
	}
	token := chat["chatMcpToken"].(string)
	status := func(want string) {
		t.Helper()
		result, err := s.GuildChatMCP(token, true, "TST", r.Key)
		if err != nil {
			t.Fatal(err)
		}
		lookup := result.(dawnLookupResult)
		if len(lookup.Projects) != 1 || strings.Contains(string(mustJSON(lookup)), marker) {
			t.Fatal("missing project or exposed private failure")
		}
		project := lookup.Projects[0]
		if project.MemberAssignmentCounts == nil || (*project.MemberAssignmentCounts)[want] != 1 {
			t.Fatal("wrong project assignment counts")
		}
		for _, row := range project.Sample {
			if row.Key == r.Key {
				if row.Status != "Backlog" || row.MemberRun != want || row.MemberRunTurns != 1 || row.MemberRunUpdated == "" || row.Blocker != "" {
					t.Fatal("wrong board or worker status")
				}
				return
			}
		}
		t.Fatal("missing assigned task")
	}
	status("running")
	next := parallelTask(t, s, r.BaseID)
	for _, w := range workers {
		runnerClaim(t, s, w.key, w.options, "")
	}

	// Simulate redelivery of the same error. Only one transaction can commit.
	errs := make(chan error, 2)
	start := make(chan struct{})
	for range 2 {
		go func() { <-start; errs <- s.GuildEvent(admin.ID, owner.key, failure) }()
	}
	close(start)
	first, second := <-errs, <-errs
	if first != nil {
		first, second = second, first
	}
	if first != nil || StatusOf(second) != 409 {
		t.Fatal("duplicate completion did not resolve to one success and one conflict")
	}
	if _, err := s.GuildPoll(admin.ID, owner.key, failure.ID, failure.Lease); StatusOf(err) != 409 {
		t.Fatal("failed lease remained usable")
	}
	if _, err := s.GuildMCPActor(job["chatMcpToken"].(string)); StatusOf(err) != 403 {
		t.Fatal("failed task retained tool access")
	}
	status("failed")

	// The same project now has capacity. Neither worker may replay the failure.
	i, claim := raceForTask(t, s, workers)
	active := readAutonomous(t, s, claim["id"].(string))
	if active.RecordID != next.ID || active.Lease == failure.Lease {
		t.Fatal("released capacity did not pass to the next assignment")
	}
	stale := codex.Event{Type: "result", Outcome: "complete", ID: failure.ID, Lease: failure.Lease, Text: "stale completion"}
	if err := s.GuildEvent(admin.ID, owner.key, stale); StatusOf(err) != 409 {
		t.Fatal("late success replaced a failure")
	}
	if _, err := s.GuildPoll(admin.ID, workers[i].key, active.ID, active.Lease); err != nil {
		t.Fatal("late result disturbed the next worker", err)
	}
	status("failed")
	runnerEvent(t, s, other.key, chat, codex.Event{Type: "result", Text: "Status checked."})
	if out, err := s.GuildChatMCP(token, true, "TST", r.Key); StatusOf(err) != 403 || out != nil {
		t.Fatal("finished chat retained access")
	}

	// Reopen a SQLite snapshot to verify that the failure survived persistence.
	path := filepath.Join(t.TempDir(), "readback.db")
	if err := s.Store.Backup(path); err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.guild = s.Store.guild
	reopened := &Service{Store: store, TenantID: s.TenantID}
	failed := readAutonomous(t, reopened, initial.ID)
	if failed.State != "failed" || failed.Text != marker || failed.Turns != 1 || failed.Lease != "" || failed.Until != 0 || failed.Recovery != "" {
		t.Fatal("wrong persisted failure")
	}
	if current := detail(t, reopened, r.ID); current.Version != r.Version || current.Status != r.Status || current.Progress != r.Progress {
		t.Fatal("failure changed the board")
	}
	view, err := reopened.GuildView(admin)
	if err != nil {
		t.Fatal(err)
	}
	var history []struct{ ID, State, Text string }
	if err := json.Unmarshal(mustJSON(view["jobs"]), &history); err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, entry := range history {
		if strings.Contains(entry.Text, marker) {
			if entry.ID != initial.ID || entry.State != "failed" || entry.Text != marker {
				t.Fatal("private error escaped into an unrelated job")
			}
			found++
		}
	}
	if found != 1 {
		t.Fatal("expected exactly one private failure in member history")
	}
	if err := store.Read(func(tx *Tx) error {
		notices := 0
		for _, n := range all[guildInbox](tx, guildNotification) {
			if n.JobID == failed.ID && n.Recipient == admin.ID && n.Title == "Dayguild · failed" {
				notices++
			}
		}
		if notices != 1 || len(all[Comment](tx, "comment")) != 0 {
			t.Fatal("failure did not produce one private receipt")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestGuildFailureSpecialistLeaseIsNotReplayed(t *testing.T) {
	s, r := hiringFixture(t, false)
	workers := failureRunners(t, s)
	setHiringDelegation(t, s, true, 0)
	src := idleBlock(t, s)
	sendVerification(t, s, verificationClaim(t, s), repairGap(r, "The calendar lacks a row for Friday. Restore it and check the schedule."))
	winner, claim := raceForTask(t, s, workers)
	j := readAutonomous(t, s, claim["id"].(string))
	if winner != src.Runner || j.RepairFrom != src.ID || j.RepairAgent != "writer" || !j.NoReplay {
		t.Fatal("specialist escaped source pairing or lost repair identity")
	}
	runnerEvent(t, s, workers[winner].key, claim, codex.Event{Type: "error", Error: "Failed before startup", RuntimeFailure: true})
	failed := readAutonomous(t, s, j.ID)
	if failed.State != "failed" || failed.Lease != "" || failed.Until != 0 || failed.Recovery != "" || failed.RecoverAt != 0 || !failed.NoReplay {
		t.Fatal("failed repair scheduled another execution")
	}
	for _, w := range workers {
		runnerClaim(t, s, w.key, w.options, "")
	}
	if after := readAutonomous(t, s, src.ID); after.Version != src.Version || after.Turns != src.Turns || after.State != "blocked" {
		t.Fatal("failed repair changed the original blocker")
	}
	if latest := readAutonomous(t, s, j.ID); latest.Version != failed.Version || latest.Turns != 1 {
		t.Fatal("failed specialist was retried")
	}
	assertRepairPrivate(t, s, r)
}
