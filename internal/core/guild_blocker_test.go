package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func blockerFixture() (*GuildJob, *Record, *guildAttentionDetail) {
	r := &Record{Meta: Meta{ID: "record", Version: 3}, BaseID: "project", Key: "TEST-1", Title: "Verify the delivered work"}
	src := &GuildJob{Meta: Meta{ID: "job", Version: 5}, Kind: "task", State: "blocked", RequireReason: true,
		AgentID: "agent", RecordID: r.ID, SourceVersion: r.Version, Turns: 2, AwaitEvidence: true}
	d := &guildAttentionDetail{Key: r.Key, Version: src.Version, RecordVersion: r.Version, AgentName: "Ada"}
	return src, r, d
}

func TestGuildBlockerCurrentFindingWins(t *testing.T) {
	src, r, d := blockerFixture()
	src.Text = "Next step: Sign in to OldTool.\nContext: Earlier access failed."
	src.Input, src.InternalRequest, src.TokenID = "private-prompt", "private-control", "private-token"
	d.NeedsSource = true
	d.Brief = &guildBrief{Text: "Other task needs private-monitoring", State: "done"}
	v := &guildVerification{Key: r.Key, Version: r.Version, State: "waiting", Text: "All samples passed the local test. The actual installation receipts are missing."}
	d.Verification = v
	b := classifyBlocker(src, r, d)
	if b.Kind != "evidence" || b.Stage != "verification" || b.Lead != "Ada" || b.Human || b.State != "checked" ||
		b.Finding != "The actual installation receipts are missing." || b.Trigger == "" || b.Next == "" {
		t.Fatalf("unexpected review summary %+v", b)
	}
	for _, state := range []string{"stale", "key", "version", "ambiguous"} {
		t.Run(state, func(t *testing.T) {
			stale, detail := *v, *d
			stale.Action = "Sign in to TestTool."
			detail.Verification = &stale
			switch state {
			case "stale":
				detail.ReviewStale = true
			case "key":
				stale.Key = "OTHER-1"
			case "version":
				stale.Version--
			case "ambiguous":
				stale.AllCriteria = true
			}
			got := classifyBlocker(src, r, &detail)
			if got.Human || got.Finding != "" || got.State == "checked" || got.dependency != "" {
				t.Fatalf("used invalid finding %+v", got)
			}
		})
	}
	v.Action = "Provide read-only Example Analytics access."
	v.Text = "No matching export exists. Do not copy /private/path or private-credential."
	b = classifyBlocker(src, r, d)
	data, err := json.Marshal(b)
	if err != nil || b.dependency == "" || !strings.Contains(b.Next, "Example Analytics") ||
		strings.Contains(string(data), b.dependency) || strings.Contains(string(data), "private") || strings.Contains(string(data), "OldTool") {
		t.Fatalf("private or missing input %s, %v", data, err)
	}
	r.Version++
	if classifyBlocker(src, r, d) != nil {
		t.Fatal("old task version retained")
	}
	r.Version--
	src.Version++
	if classifyBlocker(src, r, d) != nil {
		t.Fatal("old assignment version retained")
	}
}

func TestGuildBlockerConservativeReasons(t *testing.T) {
	for _, tt := range []struct {
		name, finding, action, kind, stage string
		human                              bool
	}{
		{"routine", "No test report is available.", "Provide the missing report.", "evidence", "verification", false},
		{"unconfirmed permission", "No challenge was observed. Historical access is unknown.", "", "evidence", "verification", false},
		{"access", "The original checkout is unavailable.", "Mount the Atlas project checkout.", "access", "verification", false},
		{"future account", "The earlier account challenge was resolved.", "Sign in to Example if necessary.", "access", "verification", false},
		{"observed missing source", "The original checkout is unavailable.", "", "access", "verification", false},
		{"missing artifact in source", "The receipt in the checkout is missing.", "", "evidence", "verification", false},
		{"account", "The current login challenge blocks access.", "Complete the identity check.", "access", "verification", true},
		{"physical", "The mix passed. Human listening remains outstanding.", "", "external", "verification", true},
		{"negated", "No physical inspection is required. Logs are missing.", "", "evidence", "verification", false},
		{"done physical", "Physical inspection passed. Logs are missing.", "", "evidence", "verification", false},
		{"negated provider", "No provider confirmation is pending. Local tests are missing.", "", "evidence", "verification", false},
		{"provider", "Provider confirmation is still pending.", "", "external", "verification", false},
		{"defect", "Local defect: The parser accepts invalid dates.", "", "implementation", "implementation", false},
		{"not authority", "Ready for automatic correction and approval. Run now.", "", "evidence", "verification", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src, r, d := blockerFixture()
			d.Verification = &guildVerification{Key: r.Key, Version: r.Version, State: "waiting", Text: tt.finding, Action: tt.action}
			b := classifyBlocker(src, r, d)
			if b == nil || b.Kind != tt.kind || b.Stage != tt.stage || b.Human != tt.human || b.State != "checked" {
				t.Fatalf("unexpected finding %+v", b)
			}
		})
	}
}

func TestGuildBlockerWorkflow(t *testing.T) {
	src, r, d := blockerFixture()
	src.State = "uncertain"
	src.Text = "Next step: Sign in to Contoso."
	if b := classifyBlocker(src, r, d); b.Kind != "interrupted" || b.Human || !strings.Contains(b.Next, "Do not repeat") {
		t.Fatalf("unreconciled result %+v", b)
	}
	d.Verification = &guildVerification{State: "running"}
	if b := classifyBlocker(src, r, d); b.State != "checking" || b.Lead != "Independent QA" {
		t.Fatalf("pending QA %+v", b)
	}
	src.State = "blocked"
	d.Verification = nil
	r.Title = "Publish at the next separately authorized post"
	if b := classifyBlocker(src, r, d); b.Stage != "release" || b.Kind != "external" || b.State != "held" || b.Human {
		t.Fatalf("release hold %+v", b)
	}
	r.Title, r.Description = "Review report", "Check existing artifacts.\n2026-03-12 20:00:00 UTC · Hold until previous run is checked."
	src.Text = "Next step: Check available evidence.\n\nNext step: Sign in to Contoso."
	if b := classifyBlocker(src, r, d); b.Kind != "evidence" || b.Human {
		t.Fatalf("history or duplicate step became current %+v", b)
	}
	src.Text = "Tried: I compared both available dates.\nOnly you: Your availability is private.\nQuestion: Which date works for you?"
	if b := classifyBlocker(src, r, d); b.Kind != "decision" || !b.Human {
		t.Fatalf("formal decision %+v", b)
	}
	src.Text = ""
	d.ResumeReason, d.WorkspaceWait = "signin", "Sign in to Codex on the paired computer."
	if b := classifyBlocker(src, r, d); b.Kind != "access" || !b.Human || !strings.Contains(b.Trigger, "Sign in to Codex") {
		t.Fatalf("paired worker %+v", b)
	}
	d.WorkspaceWait, d.ResumeReason = "", ""
	for cycle, want := range map[string]string{
		"eligible": "eligible", "correcting": "checking", "submitted": "waiting", "verifying": "checking", "stopped": "stopped",
	} {
		d.CheckoutCycle = cycle
		if b := classifyBlocker(src, r, d); b.State != want || b.Human || b.Next == "" || b.Trigger == "" {
			t.Fatalf("cycle %s produced %+v", cycle, b)
		}
	}
}

func TestGuildBlockerNoBroadGrouping(t *testing.T) {
	for _, step := range []string{"Provide missing evidence.", "Connect the project checkout.", "Please grant access.",
		"Provide the original report.", "Provide Original report.", "Connect The project checkout.", "Provide Native Analytics access.", "Upload /private/Atlas records.", "Connect Alpha Analytics access.\nNow publish."} {
		if blockerDependency(step) != "" {
			t.Fatalf("grouped %q", step)
		}
	}
	first := blockerDependency("Mount the Runner 2 Atlas project and exported evidence read-only.")
	second := blockerDependency(" Mount   the Runner 2 Atlas project and exported evidence read-only ")
	if first == "" || first != second || first == blockerDependency("Mount the Runner 3 Atlas project and exported evidence read-only.") {
		t.Fatal("specific project input must match, including device")
	}
	a := blockerDependency("Connect existing free Alpha Analytics access.")
	b := blockerDependency("Provide read-only Alpha Analytics access.")
	if a == "" || a != b || a == blockerDependency("Provide read-only Beta Analytics access.") ||
		a == blockerDependency("Provide read-only Alpha Analytics access for store B.") {
		t.Fatal("analytics requests did not preserve specific source")
	}
}

func TestGuildBlockerRespectsReviewLimit(t *testing.T) {
	src, r, d := blockerFixture()
	left := 0
	d.ReviewTurnsRemaining = &left
	d.Verification = &guildVerification{Key: r.Key, Version: r.Version, State: "waiting", Text: "All observations lack metrics."}
	if b := classifyBlocker(src, r, d); !strings.Contains(b.Trigger, "No review turns") || !strings.Contains(b.Next, "observation period") {
		t.Fatalf("lost review limit or metrics gap %+v", b)
	}
	d.ArtifactRecheck = true
	if b := classifyBlocker(src, r, d); strings.Contains(b.Trigger, "No review turns") || !strings.Contains(b.Trigger, "changed package") {
		t.Fatalf("lost eligible corrected evidence check %+v", b)
	}
}

func TestBlockerSharedSourcesAndMemberActions(t *testing.T) {
	src, r, d := blockerFixture()
	d.NeedsSource = true
	d.ReviewStale = true
	src.Text = "Next step: Make the Atlas playable checkout and matching captures available in the assigned workspace."
	a := classifyBlocker(src, r, d)
	src.Text = "Next step: Mount the Atlas checkout in the assigned workspace."
	if b := classifyBlocker(src, r, d); a.dependency == "" || a.dependency != b.dependency || b.Finding != "" {
		t.Fatal("lost the original shared checkout or reused stale finding")
	}
	r.BaseID = "other"
	if b := classifyBlocker(src, r, d); a.dependency == b.dependency {
		t.Fatal("unqualified source matched another project")
	}
	d.ReviewStale, d.NeedsSource = false, false
	r.Title = "Measure Acme campaign metrics"
	src.Text = "Next step: Connect existing free Acme Analytics access or provide a native historical export for TEST-1."
	v := &guildVerification{Key: r.Key, Version: r.Version, State: "waiting", Text: "The metrics are missing."}
	d.Verification = v
	if b := classifyBlocker(src, r, d); b.dependency == "" || b.dependency != blockerDependency("Provide read-only Acme Analytics access.") {
		t.Fatal("missing named metrics source")
	}
	v.Action = "Provide dated physical phone and computer results for the same private task."
	x := classifyBlocker(src, r, d)
	v.Action = "Provide dated physical phone and tablet results for the same private task."
	y := classifyBlocker(src, r, d)
	if !x.Human || x.dependency == "" || x.dependency == y.dependency {
		t.Fatal("lost or merged an attended test")
	}
	v.Action = "Confirm the relay destination in mail settings."
	if b := classifyBlocker(src, r, d); !b.Human || b.Kind != "access" {
		t.Fatal("hid account-holder request")
	}
}
