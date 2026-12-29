package core

import (
	"strings"
	"testing"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
)

func runnerFixture(t *testing.T) (*Service, GuildClaimOptions) {
	t.Helper()
	s, _ := setup(t)
	s.Store.guild = &GuildLimits{}
	if err := s.Store.Write(admin, func(tx *Tx) error {
		if err := tx.put(guildDraft, &GuildDraft{Meta: Meta{ID: "first"}, Done: true}); err != nil {
			return err
		}
		a := tx.personal(admin.ID)
		a.WorkerHash = HashToken("one")
		a.Config = GuildConfig{Paired: true, Mode: "byos", Connected: true}
		return tx.put(guildPrivate, a)
	}); err != nil {
		t.Fatal(err)
	}
	return s, GuildClaimOptions{
		Installation: GuildInstallation{strings.Repeat("a", 32), "linux-amd64", "2.4.1"},
		CodexVersion: "0.179.0", AgentMCP: true, Autonomy: true, Recovery: "ready", Parallelism: 3,
	}
}

func runnerClaim(t *testing.T, s *Service, key string, options GuildClaimOptions, kind string) map[string]any {
	t.Helper()
	j, err := s.GuildClaimWithOptions(admin.ID, key, "byos", options)
	if err != nil || kind == "" && j != nil || kind != "" && j["kind"] != kind {
		t.Fatalf("want %q, got %v (%v)", kind, j["kind"], err)
	}
	if kind == "discover" && (j["prompt"] != "" || j["chatMcpToken"] != nil || j["executionAllowed"] != nil ||
		j["interactive"] != nil || (j["personalTools"] == true) != options.AgentMCP) {
		t.Fatal("discovery used an inference grant or wrong tool mode")
	}
	return j
}

func runnerEvent(t *testing.T, s *Service, key string, job map[string]any, event codex.Event) {
	t.Helper()
	event.ID, event.Lease = job["id"].(string), job["lease"].(string)
	if err := s.GuildEvent(admin.ID, key, event); err != nil {
		t.Fatal(err)
	}
}

func runnerView(t *testing.T, s *Service, n int) ([]runnerReport, GuildConfig) {
	t.Helper()
	v, err := s.GuildView(admin)
	if err != nil {
		t.Fatal(err)
	}
	rows := v["runnerReports"].([]runnerReport)
	if len(rows) != n || strings.Contains(string(mustJSON(rows)), strings.Repeat("a", 32)) ||
		strings.Contains(string(mustJSON(rows)), HashToken("one")) {
		t.Fatal("missing reports or exposed private identity")
	}
	ready := false
	for i, r := range rows {
		if r.Pairing != i+1 {
			t.Fatal("wrong pairing")
		}
		ready = ready || r.Online && r.Connected && r.Autonomy && r.Recovery != "unavailable"
	}
	if v["autonomousRunner"] != ready {
		t.Fatal("disagrees with home readiness")
	}
	return rows, v["assistant"].(GuildConfig)
}

func discoverRunners(t *testing.T, s *Service) {
	t.Helper()
	if _, err := s.GuildAction(admin, "control", GuildAction{Action: "discover"}); err != nil {
		t.Fatal(err)
	}
}

func appendRunner(t *testing.T, s *Service, options GuildClaimOptions, connected bool) string {
	t.Helper()
	key, err := s.GuildAction(admin, "pair", GuildAction{Mode: "byos", AddRunner: true})
	if err != nil {
		t.Fatal(err)
	}
	login := runnerClaim(t, s, key, options, "login")
	runnerEvent(t, s, key, login, codex.Event{Type: "status", Connected: connected})
	return key
}

func TestRunnerReportsIndependentDiscovery(t *testing.T) {
	s, one := runnerFixture(t)
	runnerClaim(t, s, "one", one, "")
	// Even equal installation IDs are separate when authenticated by two pairings.
	two := GuildClaimOptions{AgentMCP: true, Installation: one.Installation, Parallelism: 1}
	two.Installation.Platform, two.Installation.Version = "darwin-arm64", "2.3.0"
	second := appendRunner(t, s, two, true)
	runnerClaim(t, s, second, two, "")
	rows, config := runnerView(t, s, 2)
	if rows[0].Parallelism != 3 || !rows[0].Autonomy || rows[0].Recovery != "ready" || rows[0].CodexVersion != one.CodexVersion ||
		rows[0].InstallationHint != "aaaaaaaa" || rows[0].Platform != one.Installation.Platform || rows[0].Version != one.Installation.Version ||
		rows[1].CodexVersion != "" || rows[1].Autonomy || rows[1].Parallelism != 1 || rows[1].Version != "2.3.0" ||
		!config.Autonomy || config.Parallelism != 3 || config.Features != nil {
		t.Fatal("runner settings overwritten by a sibling")
	}
	discoverRunners(t, s)
	discoverRunners(t, s)
	b := runnerClaim(t, s, second, two, "discover")
	a := runnerClaim(t, s, "one", one, "discover")
	discoverRunners(t, s)
	rows, _ = runnerView(t, s, 2)
	if !rows[0].Pending || !rows[1].Pending {
		t.Fatal("lost in-flight discovery")
	}
	reply := codex.Event{Type: "features", ID: a["id"].(string), Lease: a["lease"].(string), Features: &codex.Features{EnabledHooks: 4, CountsReported: true, Skills: []string{"Design"}}}
	if err := s.GuildEvent(admin.ID, second, reply); StatusOf(err) != 409 {
		t.Fatal("sibling answered another runner's discovery")
	}
	runnerEvent(t, s, "one", a, reply)
	runnerEvent(t, s, second, b, codex.Event{Type: "features", Features: &codex.Features{Skills: []string{"Review"}}})
	rows, config = runnerView(t, s, 2)
	if rows[0].Features.EnabledHooks != 4 || !rows[0].Features.CountsReported || rows[0].Features.Skills[0] != "Design" ||
		rows[1].Features.CountsReported || rows[1].Features.Skills[0] != "Review" || rows[0].Pending || rows[1].Pending ||
		rows[0].DiscoveredAt == 0 || rows[1].DiscoveredAt == 0 || config.Features != nil {
		t.Fatal("attribution lost or unscoped tools exposed")
	}
	runnerClaim(t, s, "one", one, "")
	runnerClaim(t, s, second, two, "")
}

func TestRunnerReportsUpgradeAndReplacement(t *testing.T) {
	s, opts := runnerFixture(t)
	runnerClaim(t, s, "one", opts, "")
	scoped := admin
	scoped.TokenScope = "admin"
	if _, err := s.GuildAction(scoped, "control", GuildAction{Action: "discover"}); StatusOf(err) != 403 {
		t.Fatal("token requested private profile")
	}
	runnerClaim(t, s, "one", opts, "")
	discoverRunners(t, s)
	report := codex.Event{Type: "features", Features: &codex.Features{Skills: []string{"Design"}}}
	runnerEvent(t, s, "one", runnerClaim(t, s, "one", opts, "discover"), report)
	_, config := runnerView(t, s, 1)
	if config.Features == nil || config.Features.Skills[0] != "Design" {
		t.Fatal("legacy single-runner view lost its scoped snapshot")
	}
	opts.Installation.Version, opts.CodexVersion = "2.4.2", ""
	job := runnerClaim(t, s, "one", opts, "discover")
	rows, config := runnerView(t, s, 1)
	if rows[0].Features != nil || rows[0].CodexVersion != "" || config.Features != nil || !rows[0].Pending {
		t.Fatal("old data survived a version change")
	}
	runnerEvent(t, s, "one", job, codex.Event{Type: "error", Error: "unavailable"})
	runnerClaim(t, s, "one", opts, "")
	discoverRunners(t, s)
	stale := runnerClaim(t, s, "one", opts, "discover")
	opts.Installation.ID = strings.Repeat("b", 32)
	runnerClaim(t, s, "one", opts, "")
	report.ID, report.Lease = stale["id"].(string), stale["lease"].(string)
	if err := s.GuildEvent(admin.ID, "one", report); StatusOf(err) != 409 {
		t.Fatal("accepted late reply for previous installation")
	}
	discoverRunners(t, s)
	opts.Installation.ID = strings.Repeat("c", 32)
	runnerClaim(t, s, "one", opts, "")
	rows, _ = runnerView(t, s, 1)
	if rows[0].Pending || rows[0].Features != nil || rows[0].InstallationHint != "cccccccc" {
		t.Fatal("copied credential inherited discovery")
	}
}

func TestRunnerReportsLegacyOptIn(t *testing.T) {
	for _, kind := range []string{"prior", "queued", "scoped", "new"} {
		t.Run(kind, func(t *testing.T) {
			s, opts := runnerFixture(t)
			if err := s.Store.Write(admin, func(tx *Tx) error {
				a := tx.personal(admin.ID)
				a.Runners = []personalRunner{{Hash: a.WorkerHash, Connected: true}, {Hash: HashToken("two")}}
				if kind == "prior" || kind == "scoped" {
					a.Config.Features = &codex.Features{Skills: []string{"Unbound"}}
				}
				if kind == "queued" || kind == "scoped" {
					j := newGuildJob(admin.ID, "discover")
					if kind == "scoped" {
						j.State, j.TokenScope = "done", "admin"
					}
					if err := tx.put(guildRun, j); err != nil {
						return err
					}
				}
				return tx.put(guildPrivate, a)
			}); err != nil {
				t.Fatal(err)
			}
			rows, config := runnerView(t, s, 2)
			if config.Features != nil || rows[0].Features != nil || rows[1].Features != nil {
				t.Fatal("legacy snapshot assigned to an unverified profile")
			}
			runnerClaim(t, s, "two", opts, "")
			if kind == "prior" || kind == "queued" {
				job := runnerClaim(t, s, "one", opts, "discover")
				runnerEvent(t, s, "one", job, codex.Event{Type: "error", Error: "Unavailable"})
			}
			runnerClaim(t, s, "one", opts, "")
			discoverRunners(t, s)
			runnerClaim(t, s, "two", opts, "")
			rows, _ = runnerView(t, s, 2)
			if rows[1].Connected || !rows[1].Online || rows[1].Pending || !rows[0].Pending {
				t.Fatal("offline or signed-out runner received a discovery request")
			}
		})
	}
}

func TestRunnerReportsBusyAndOffline(t *testing.T) {
	s, opts := runnerFixture(t)
	runnerClaim(t, s, "one", opts, "")
	second := appendRunner(t, s, opts, true)
	if _, err := s.GuildAction(admin, "chat", GuildAction{Text: "test"}); err != nil {
		t.Fatal(err)
	}
	chat := runnerClaim(t, s, "one", opts, "chat")
	discoverRunners(t, s)
	runnerClaim(t, s, "one", opts, "")
	runnerEvent(t, s, second, runnerClaim(t, s, second, opts, "discover"), codex.Event{Type: "features", Features: &codex.Features{}})
	runnerEvent(t, s, "one", chat, codex.Event{Type: "result", Text: "test complete"})
	runnerEvent(t, s, "one", runnerClaim(t, s, "one", opts, "discover"), codex.Event{Type: "features", Features: &codex.Features{}})
	if err := s.Store.Write(admin, func(tx *Tx) error {
		a := tx.personal(admin.ID)
		a.Runners[1].Seen = time.Now().Unix() - 90
		return tx.put(guildPrivate, a)
	}); err != nil {
		t.Fatal(err)
	}
	discoverRunners(t, s)
	rows, _ := runnerView(t, s, 2)
	if !rows[0].Pending || rows[1].Pending || rows[1].Online || rows[1].Features == nil {
		t.Fatal("offline report lost or targeted")
	}
	runnerClaim(t, s, second, opts, "")
	if _, err := s.GuildAction(admin, "control", GuildAction{Action: "disconnect"}); err != nil {
		t.Fatal(err)
	}
	rows, _ = runnerView(t, s, 2)
	for _, row := range rows {
		if row.Pending || row.Connected || row.Features != nil || row.DiscoveredAt != 0 {
			t.Fatal("disconnect retained profile data")
		}
	}
}

func TestRunnerReportsIdleRefreshNeverConsumesWork(t *testing.T) {
	s, _ := hiringFixture(t, false)
	opts := GuildClaimOptions{AgentMCP: true, Autonomy: true, Parallelism: 1, Recovery: "unavailable"}
	if err := s.Store.Write(admin, func(tx *Tx) error {
		a := tx.personal(admin.ID)
		a.Config.Features = &codex.Features{Version: "old"}
		return tx.put(guildPrivate, a)
	}); err != nil {
		t.Fatal(err)
	}
	// No recovery means no execution. A non-inference discovery is safe.
	job := runnerClaim(t, s, "worker", opts, "discover")
	runnerEvent(t, s, "worker", job, codex.Event{Type: "features", Features: &codex.Features{Version: "current"}})
	runnerClaim(t, s, "worker", opts, "")
	rows, _ := runnerView(t, s, 1)
	if rows[0].Recovery != "unavailable" || rows[0].Features.Version != "current" {
		t.Fatal("broken recovery blocked discovery or hid runner status")
	}
	opts.Recovery = "ready"
	runnerClaim(t, s, "worker", opts, "task")
}

func TestRunnerReportsPresenceAndExpiry(t *testing.T) {
	s, opts := runnerFixture(t)
	runnerClaim(t, s, "one", opts, "")
	discoverRunners(t, s)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		for _, j := range all[GuildJob](tx, guildRun) {
			if j.Kind == "discover" {
				j.At = time.Now().Add(-time.Hour).Format(time.RFC3339Nano)
				if err := tx.put(guildRun, j); err != nil {
					return err
				}
			}
		}
		a := tx.personal(admin.ID)
		a.Hosts[0].LastSeen = time.Now().Unix() - 90
		return tx.put(guildPrivate, a)
	}); err != nil {
		t.Fatal(err)
	}
	copy := opts.Installation
	copy.ID = strings.Repeat("b", 32)
	if err := s.ObserveGuildHost(admin.ID, "one", copy); err != nil {
		t.Fatal(err)
	}
	rows, _ := runnerView(t, s, 1)
	if rows[0].Online || rows[0].Pending || rows[0].InstallationHint != "aaaaaaaa" {
		t.Fatal("secondary presence alone revived an earlier installation or stale discovery")
	}
	runnerClaim(t, s, "one", opts, "")
	discoverRunners(t, s)
	opts.Installation.Version = "2.5.0"
	runnerClaim(t, s, "one", opts, "discover")
}
