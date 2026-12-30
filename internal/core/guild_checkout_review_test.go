package core

import (
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

// Start with actual delegated work on an isolated, acknowledged project link.
// Keep the original result, private consultation and review in separate jobs.
type checkoutReviewCase struct {
	s              *Service
	r              *Record
	src            *GuildJob
	o              GuildClaimOptions
	source, digest string
}

func checkoutReviewFixture(t *testing.T, mode string) checkoutReviewCase {
	t.Helper()
	s, r := hiringFixture(t, false)
	setRoutingFixture(t, s, true)
	setHiringDelegation(t, s, true, 0)
	r.Description = "Verify the current schedule and all weekdays. No publishing."
	if mode == "historical" {
		r.Description = resolvedBuildWait
	}
	if mode == "hold" {
		r.Description += " Wait for the account holder."
	}
	if mode == "scheduled" {
		r.Title = "Check the draft at the next authorized publication"
	}
	r = call(t, s, "records.save", r).(*Record)
	o, host := isolatedWorkspace(t, s, r.BaseID)
	o.Autonomy, o.AgentMCP, o.Recovery = true, true, "ready"
	task := runnerClaim(t, s, "worker", o, "task")
	completeAutonomous(t, s, task, "block", "Private author report.")
	coordinator := runnerClaim(t, s, "worker", o, "task")
	id := coordinator["id"].(string)
	if mode == "internal" || mode == "interrupted" {
		recoveryEvent(t, s, coordinator, codex.Event{Type: "progress", ThreadID: "original-thread", TurnID: "original-turn", Activity: &codex.Activity{Diff: "private activity"}})
		recoveryEvent(t, s, coordinator, codex.Event{Type: "error", Uncertain: true, Error: "private interrupted operation"})
		if mode == "internal" {
			changeRecovery(t, s, id, func(j *GuildJob) { j.InternalRequest = "Private coordination request." })
		}
	} else {
		completeAutonomous(t, s, coordinator, "block", "Next step: Restore the test log.\nContext: A test needs verification.\nTried: The private log expired.\nOnly you: Only the administrator can restore it.\nRecommendation: Restore this log.")
	}
	src := readAutonomous(t, s, id)
	if src.AgentID != "writer" || src.AutonomyRole != "dawn" || src.Workspace == nil || !src.Workspace.Isolated || src.DelegationVersion == 0 || src.Lease != "" {
		t.Fatalf("expected a settled delegated consultation, got %s", src.State)
	}
	if mode == "interrupted" || mode == "internal" {
		if src.State != "uncertain" {
			t.Fatal("expected an interrupted attempt")
		}
	} else if src.State != "blocked" || !src.AwaitEvidence {
		t.Fatal("expected an evidence wait", src.State)
	}
	return checkoutReviewCase{s, r, src, o, host.Sources[0].ID, strings.Repeat("3a", 32)}
}

func (f checkoutReviewCase) proof() GuildClaimOptions {
	o := f.o
	o.CheckoutProofs = HashToken(f.source+"\n"+f.r.ID) + f.digest
	return o
}

func (f checkoutReviewCase) claim(t *testing.T) map[string]any {
	t.Helper()
	before := f.s.Store.Revision()
	for range 2 {
		got := f.s.ReviewCandidates(admin.ID, "worker", f.o)
		if len(got) != 1 || got[0].ProjectID != f.r.BaseID || got[0].RecordID != f.r.ID {
			t.Fatalf("missing scoped checkout candidate: %+v", got)
		}
	}
	if f.s.Store.Revision() != before {
		t.Fatal("discovery mutated the workspace")
	}
	c := runnerClaim(t, f.s, "worker", f.proof(), "task")
	if c["id"] == f.src.ID || c["threadId"] != "" || c["reviewOnly"] != true || c["executionAllowed"] != true ||
		c["workspaceSourceId"] != f.source || c["isolated"] != true || c["recordId"] != f.r.ID || c["projectId"] != f.r.BaseID || c["checkoutDigest"] != f.digest {
		t.Fatal("checkout inspection did not receive a fresh, read-only isolated lease")
	}
	for _, key := range []string{"agentMcp", "personalTools", "chatMcpToken", "humanApproval", "interactive", "publishResults", "recoveryEnabled"} {
		if c[key] != nil && c[key] != false {
			t.Fatal("excess inspection access", key)
		}
	}
	prompt := c["prompt"].(string)
	if !strings.Contains(prompt, f.r.Key) || !strings.Contains(prompt, "acceptanceCriteria") {
		t.Fatal("lost the task scope")
	}
	for _, private := range []string{"Private coordination request.", "Private author report.", "private log expired", "private activity", "private interrupted operation"} {
		if strings.Contains(prompt, private) {
			t.Fatal("exposed prior private context")
		}
	}
	qa := readAutonomous(t, f.s, c["id"].(string))
	if !qa.CheckoutReview || qa.State != "running" || qa.RecordID != f.r.ID || qa.SourceVersion != f.r.Version || qa.VerificationOf != f.src.ID {
		t.Fatal("review detached from the active assignment")
	}
	runnerClaim(t, f.s, "worker", f.proof(), "")
	return c
}

func (f checkoutReviewCase) event() codex.Event {
	e := localReviewEvent(f.digest)
	e.Text = strings.TrimPrefix(e.Text, f.digest+"\n")
	e.CheckoutDigest = f.digest
	return e
}

func (f checkoutReviewCase) unchanged(t *testing.T) {
	t.Helper()
	src := readAutonomous(t, f.s, f.src.ID)
	if src.Version != f.src.Version || src.State != f.src.State || src.Turns != f.src.Turns || src.InternalRequest != f.src.InternalRequest || src.Lease != "" {
		t.Fatal("the inspection altered the original attempt")
	}
}

func TestCheckoutReviewDelegatedEvidence(t *testing.T) {
	for _, mode := range []string{"blocked", "historical", "interrupted", "internal", "waiting"} {
		t.Run(mode, func(t *testing.T) {
			f := checkoutReviewFixture(t, mode)
			claim := f.claim(t)
			e := f.event()
			if mode == "waiting" {
				e.Outcome = "block"
				e.Text = "The evidence lacks the final Thursday check."
			}
			recoveryEvent(t, f.s, claim, e)
			f.unchanged(t)
			if mode != "waiting" {
				verifyLocalClose(t, f.s, f.r, f.src, f.digest)
				runnerClaim(t, f.s, "worker", f.proof(), "")
				return
			}
			j := readAutonomous(t, f.s, claim["id"].(string))
			if j.State != "done" || len(j.Verifications) != 1 || j.Verifications[0].State != "waiting" || j.Verifications[0].AllCriteria {
				t.Fatal("missing private waiting verdict")
			}
			assertRepairPrivate(t, f.s, f.r)
			// Even if another advisory check is due, it cannot take the same
			// checkout evidence or resume the interrupted task.
			next, err := f.s.GuildClaimWithOptions(admin.ID, "worker", "byos", f.proof())
			if err != nil || next["kind"] == "task" || next["checkoutDigest"] != nil {
				t.Fatal("duplicate checkout lease", err)
			}
		})
	}
}

func TestCheckoutReviewRejectsStaleOrUnsupportedResult(t *testing.T) {
	for _, mode := range []string{"missing digest", "changed digest", "no command", "incomplete command", "stale assignment", "revoked", "comment", "unconfirmed"} {
		t.Run(mode, func(t *testing.T) {
			f := checkoutReviewFixture(t, "blocked")
			c := f.claim(t)
			e := f.event()
			switch mode {
			case "missing digest":
				e.CheckoutDigest = ""
				e.Text = f.digest + "\n" + e.Text // the model cannot attest to its own checkout
			case "changed digest":
				e.CheckoutDigest = strings.Repeat("1c", 32)
			case "no command":
				e.Activity.Items[0].Type = "webSearch"
			case "incomplete command":
				e.Activity.Items[0].Status = "failed"
			case "unconfirmed":
				e.Uncertain = true
			case "stale assignment":
				changeRecovery(t, f.s, f.src.ID, func(j *GuildJob) { j.SourceVersion++ })
			case "revoked":
				setHiringDelegation(t, f.s, false, 1)
			case "comment":
				call(t, f.s, "comments.create", evidenceCommentInput(f.r, "The original schedule changed. Do not review it."))
			}
			e.ID, e.Lease = c["id"].(string), c["lease"].(string)
			if err := f.s.GuildEvent(admin.ID, "worker", e); err != nil && StatusOf(err) != 409 {
				t.Fatal(err)
			}
			if j := readAutonomous(t, f.s, e.ID); j.State == "done" || len(j.Verifications) != 0 {
				t.Fatal("accepted unsupported or stale evidence")
			}
			if r := detail(t, f.s, f.r.ID); r.Version != f.r.Version || r.Progress == 100 {
				t.Fatal("unconfirmed review advanced the record")
			}
		})
	}
}

func TestCheckoutReviewCandidateGuards(t *testing.T) {
	for _, mode := range []string{"hold", "scheduled", "other worker", "wrong installation", "not isolated", "disabled", "expired grant", "no grant", "exhausted", "paused", "unconfirmed reply"} {
		t.Run(mode, func(t *testing.T) {
			f := checkoutReviewFixture(t, mode)
			token := "worker"
			switch mode {
			case "other worker":
				token = "unrelated"
			case "wrong installation":
				f.o.Installation.ID = strings.Repeat("c", 32)
			case "not isolated":
				f.o.Isolation = false
			case "disabled":
				setHiringDelegation(t, f.s, false, 1)
			case "expired grant":
				setHiringDelegation(t, f.s, false, 1)
				setHiringDelegation(t, f.s, true, 2)
			case "no grant":
				changeRecovery(t, f.s, f.src.ID, func(j *GuildJob) { j.DelegationVersion = 0 })
			case "exhausted":
				changeRecovery(t, f.s, f.src.ID, func(j *GuildJob) { j.PriorTurns = 8 - j.Turns })
			case "paused":
				setGuildPause(t, f.s, f.r.BaseID, true)
			case "unconfirmed reply":
				changeRecovery(t, f.s, f.src.ID, func(j *GuildJob) { j.LiveReplies = []guildDecisionReply{{Unconfirmed: true}} })
			}
			before := f.s.Store.Revision()
			if got := f.s.ReviewCandidates(admin.ID, token, f.o); len(got) != 0 {
				t.Fatal("exposed ineligible record for local discovery")
			}
			if f.s.Store.Revision() != before {
				t.Fatal("discovery mutated the workspace")
			}
			// A stale proof cannot bypass the grant, hold or source checks.
			claim, err := f.s.GuildClaimWithOptions(admin.ID, token, "byos", f.proof())
			if err != nil && mode != "other worker" && mode != "wrong installation" {
				t.Fatal(err)
			}
			if claim["checkoutDigest"] != nil {
				t.Fatal("leased ineligible checkout")
			}
		})
	}
}

func TestCheckoutReviewNeedsMatchingProof(t *testing.T) {
	for _, mode := range []string{"missing", "wrong issue", "wrong checkout", "invalid digest", "duplicate proof", "too many"} {
		t.Run(mode, func(t *testing.T) {
			f := checkoutReviewFixture(t, "blocked")
			o := f.proof()
			switch mode {
			case "missing":
				o.CheckoutProofs = ""
			case "wrong issue":
				o.CheckoutProofs = HashToken(f.source+"\nother") + f.digest
			case "wrong checkout":
				o.CheckoutProofs = HashToken("other\n"+f.r.ID) + f.digest
			case "duplicate proof":
				o.CheckoutProofs += "," + o.CheckoutProofs
			case "too many":
				o.CheckoutProofs = strings.Repeat(o.CheckoutProofs+",", 32) + o.CheckoutProofs
			case "invalid digest":
				o.CheckoutProofs = HashToken(f.source+"\n"+f.r.ID) + strings.Repeat("z", 64)
			}
			claim, err := f.s.GuildClaimWithOptions(admin.ID, "worker", "byos", o)
			if err != nil && StatusOf(err) != 400 {
				t.Fatal(err)
			}
			if claim["kind"] == "task" || claim["checkoutDigest"] != nil || claim["workspaceSourceId"] != nil {
				t.Fatal("admitted checkout without matching proof")
			}
			f.unchanged(t)
		})
	}
}

func TestCheckoutReviewChangedDigestLimits(t *testing.T) {
	f := checkoutReviewFixture(t, "blocked")
	for i, digest := range []string{strings.Repeat("cd", 32), strings.Repeat("7d", 32)} {
		f.digest = digest
		claim := f.claim(t)
		review := readAutonomous(t, f.s, claim["id"].(string))
		if review.PriorTurns != f.src.PriorTurns+f.src.Turns+i || review.Turns != 1 {
			t.Fatal("incorrect review accounting")
		}
		e := f.event()
		e.Outcome = "block"
		e.Text = "The revised schedule is still missing Thursday."
		recoveryEvent(t, f.s, claim, e)
		f.unchanged(t)
	}
	f.digest = strings.Repeat("ae", 32)
	next, err := f.s.GuildClaimWithOptions(admin.ID, "worker", "byos", f.proof())
	if err != nil || next["kind"] == "task" || next["checkoutDigest"] != nil {
		t.Fatal("same version restarted after two inspections", err)
	}
	assertRepairPrivate(t, f.s, f.r)
}

func TestCheckoutReviewRespectsVerificationBudget(t *testing.T) {
	for _, mode := range []string{"shared spent", "project available", "daily spent"} {
		t.Run(mode, func(t *testing.T) {
			f := checkoutReviewFixture(t, "blocked")
			f.s.Store.guild.Unlimited = mode != "shared spent"
			count := sharedVerificationLimit
			if mode == "daily spent" {
				count = dailyVerificationLimit
			}
			seedVerificationAttempts(t, f.s, count)
			if mode == "project available" {
				f.claim(t)
				return
			}
			claim, err := f.s.GuildClaimWithOptions(admin.ID, "worker", "byos", f.proof())
			if err != nil || claim["checkoutDigest"] != nil || claim["kind"] == "task" {
				t.Fatal("automatic review exceeded allowance", err)
			}
			f.unchanged(t)
		})
	}
}

func TestCheckoutReviewConcurrentClaims(t *testing.T) {
	f := checkoutReviewFixture(t, "internal")
	o := f.proof()
	o.Parallelism = 4
	type result struct {
		claim map[string]any
		err   error
	}
	start := make(chan struct{})
	results := make(chan result, o.Parallelism)
	for range o.Parallelism {
		go func() {
			<-start
			c, err := f.s.GuildClaimWithOptions(admin.ID, "worker", "byos", o)
			results <- result{c, err}
		}()
	}
	close(start)
	var lease map[string]any
	for range o.Parallelism {
		got := <-results
		if got.err != nil {
			t.Error(got.err)
		}
		if got.claim != nil {
			if lease != nil {
				t.Error("parallel slots claimed additional work for the same checkout")
			}
			lease = got.claim
		}
	}
	if lease["checkoutDigest"] != f.digest || lease["reviewOnly"] != true {
		t.Fatal("missing unique inspection lease")
	}
	recoveryEvent(t, f.s, lease, f.event())
	verifyLocalClose(t, f.s, f.r, f.src, f.digest)
	f.unchanged(t)
}

func TestCheckoutReviewOrderPreservesUploadsAndLimits(t *testing.T) {
	f := checkoutReviewFixture(t, "blocked")
	latest := map[decisionAssignment]*GuildJob{}
	var rows []*GuildJob
	for _, id := range []string{"upload", "notes", "tested", "manifest"} {
		j := *f.src
		j.ID, j.RecordID, j.State = id, id, "blocked"
		if id == "upload" {
			j.UploadFrom = "original"
		}
		latest[decisionAssignment{id, j.AgentID}] = &j
		rows = append(rows, &j)
	}
	route := func(id string) string { return HashToken(f.source+"\n"+id) + f.digest }
	raw := route("manifest") + "," + route("tested") + "," + route("notes")
	order := prioritizedSources(latest, checkoutProofs(raw))
	for i, index := range []int{0, 3, 2, 1} {
		if order[i] != rows[index] {
			t.Fatal("priority did not respect current upload or proof ordering")
		}
	}
	if checkoutProofs(raw+","+route("tested")) != nil {
		t.Fatal("duplicate proof accepted")
	}
	o := f.proof()
	o.CheckoutProofs = route("other") + "," + o.CheckoutProofs
	claim := runnerClaim(t, f.s, "worker", o, "task")
	if claim["recordId"] != f.r.ID || claim["reviewOnly"] != true || claim["checkoutDigest"] != f.digest {
		t.Fatal("ordering changed review authority")
	}
}
