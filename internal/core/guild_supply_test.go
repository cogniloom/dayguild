package core

import (
	"slices"
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/codex"
)

func supplyFixture(t *testing.T, description string) (*Service, *Record, *GuildJob, GuildLocalEvidence) {
	t.Helper()
	s, r, dawn := coordinationBlock(t, description)
	if err := transferBlock(s, dawn, "inspector"); err != nil {
		t.Fatal(err)
	}
	var src *GuildJob
	if err := s.Store.Read(func(tx *Tx) error {
		current, err := get[Record](tx, "record", r.ID)
		if err != nil {
			return err
		}
		r = current
		src = decisionCandidates(all[GuildJob](tx, guildRun))[decisionAssignment{r.ID, "inspector"}]
		if src == nil || !src.CoordinationTransfer || !src.needsSource() || src.SourceVersion != r.Version {
			t.Fatal("expected the new specialist's blocked assignment")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return s, r, src, GuildLocalEvidence{Key: r.Key, Version: r.Version, Digest: strings.Repeat("3a", 32)}
}

func submitSource(t *testing.T, s *Service, v GuildLocalEvidence, want string) {
	t.Helper()
	state, err := s.GuildSupplySource(admin.ID, "worker", idleOptions().Installation.ID, v)
	if want == "" {
		if err == nil || state != "" {
			t.Fatalf("ineligible source queued as %q", state)
		}
	} else if err != nil || state != want {
		t.Fatalf("expected %q, got %q (%v)", want, state, err)
	}
}

func checkSupplyRecord(t *testing.T, s *Service, r *Record, src *GuildJob, count int) {
	t.Helper()
	if err := s.Store.Read(func(tx *Tx) error {
		current, err := get[Record](tx, "record", r.ID)
		if err != nil || current.Version != r.Version || current.Status != r.Status ||
			!slices.Equal(current.Assignees, r.Assignees) || tx.closedTask(current) {
			t.Fatal("supply changed the shared task", err)
		}
		old, err := get[GuildJob](tx, guildRun, src.ID)
		if err != nil || old.State != src.State || old.Text != src.Text || old.Version != src.Version {
			t.Fatal("supply changed the source receipt", err)
		}
		n := 0
		for _, j := range all[GuildJob](tx, guildRun) {
			if j.SuppliedSource != "" && j.RepairFrom != "" {
				n++
			}
		}
		if n != count {
			t.Fatalf("expected %d supplied assignments, got %d", count, n)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestGuildSupplySpecialistAndIndependentReview(t *testing.T) {
	s, r, src, v := supplyFixture(t, "")
	submitSource(t, s, v, "queued")
	submitSource(t, s, v, "queued")
	other := v
	other.Digest = strings.Repeat("a", 64)
	submitSource(t, s, other, "")
	checkSupplyRecord(t, s, r, src, 1)
	c := runnerClaim(t, s, "worker", idleOptions(), "task")
	j := readAutonomous(t, s, c["id"].(string))
	if j.AgentID != "inspector" || j.RepairAgent != src.AgentID || j.RepairFrom != src.ID || j.RepairCheck != src.ID ||
		j.RecordID != r.ID || j.Owner != src.Owner || j.Runner != src.Runner || j.InstallationID != src.InstallationID ||
		j.MemoryGeneration != src.MemoryGeneration || j.DelegationVersion != src.DelegationVersion ||
		j.SourceVersion != v.Version || j.SuppliedSource != v.Digest || !j.NoReplay || !j.Coordinated || !slices.Equal(j.Trail, src.Trail) ||
		j.PriorTurns != src.PriorTurns+src.Turns || j.Turns != 1 || j.CanApprove || len(j.HandoffTargets) != 0 {
		t.Fatal("wrong specialist, evidence scope or turn budget")
	}
	prompt, instructions := c["prompt"].(string), c["instructions"].(string)
	if !strings.Contains(prompt, v.Digest) || !strings.Contains(prompt, "suppliedManifestSHA256") || !strings.Contains(prompt, r.Key) ||
		!strings.Contains(instructions, ".dayguild-evidence/") || !strings.Contains(instructions, "source/") ||
		c["reviewOnly"] == true || c["executionAllowed"] != true || c["interactive"] == true || c["humanApproval"] == true ||
		c["publishResults"] == true || c["threadId"] != "" {
		t.Fatal("missing source instructions or unexpected worker authority")
	}
	reader, err := s.GuildMCPActor(c["chatMcpToken"].(string))
	if err != nil || reader.GuildMCPWritable() {
		t.Fatal("specialist received shared workspace write access", err)
	}
	submitSource(t, s, v, "running")
	submitSource(t, s, other, "")
	runnerClaim(t, s, "worker", idleOptions(), "")
	recoveryEvent(t, s, c, localReviewEvent(v.Digest))
	checkSupplyRecord(t, s, r, src, 1)
	qa := runnerClaim(t, s, "worker", idleOptions(), "task")
	review := readAutonomous(t, s, qa["id"].(string))
	if review.AutonomyRole != "qa" || review.AutonomyFrom != j.ID || review.RepairCheck != src.ID ||
		review.SuppliedSource != v.Digest || !strings.Contains(qa["prompt"].(string), v.Digest) || !strings.Contains(qa["prompt"].(string), "sourceCheck") ||
		review.PriorTurns != j.PriorTurns+1 || qa["reviewOnly"] != true || qa["interactive"] == true ||
		qa["humanApproval"] == true || qa["publishResults"] == true || qa["threadId"] != "" {
		t.Fatal("missing independent, read-only QA")
	}
	submitSource(t, s, v, "")
	recoveryEvent(t, s, qa, localReviewEvent(v.Digest))
	submitSource(t, s, v, "")
	if err := s.Store.Read(func(tx *Tx) error {
		done, err := get[Record](tx, "record", r.ID)
		if err != nil || done.Version != r.Version+1 || !tx.closedTask(done) || !slices.Equal(done.Assignees, r.Assignees) {
			t.Fatal("independent QA failed to close the right assignment", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestGuildSupplyRequiresLocalProofAtBothStages(t *testing.T) {
	for _, stage := range []string{"specialist", "qa"} {
		t.Run(stage, func(t *testing.T) {
			s, r, src, v := supplyFixture(t, "")
			submitSource(t, s, v, "queued")
			c := runnerClaim(t, s, "worker", idleOptions(), "task")
			if stage == "qa" {
				recoveryEvent(t, s, c, localReviewEvent(v.Digest))
				c = runnerClaim(t, s, "worker", idleOptions(), "task")
				if c["reviewOnly"] != true {
					t.Fatal("expected independent QA")
				}
			}
			vague := localReviewEvent(v.Digest)
			vague.Activity.Items[0].Type = "webSearch"
			recoveryEvent(t, s, c, vague)
			if j := readAutonomous(t, s, c["id"].(string)); j.State != "blocked" {
				t.Fatal("nonlocal activity accepted as proof of the supplied snapshot")
			}
			submitSource(t, s, v, "")
			checkSupplyRecord(t, s, r, src, 1)
		})
	}
}

func TestGuildSupplyDuplicateRace(t *testing.T) {
	s, r, src, v := supplyFixture(t, "")
	const requests = 6
	results := make(chan bool, requests)
	for range requests {
		go func() {
			state, err := s.GuildSupplySource(admin.ID, "worker", idleOptions().Installation.ID, v)
			results <- state == "queued" && err == nil
		}()
	}
	for range requests {
		if !<-results {
			t.Error("duplicate request did not return the existing queue state")
		}
	}
	checkSupplyRecord(t, s, r, src, 1)
}

func TestGuildSupplyConcurrencyAndDailyLimit(t *testing.T) {
	for _, mode := range []string{"group review", "busy", "daily limit", "last available"} {
		t.Run(mode, func(t *testing.T) {
			s, r, src, v := supplyFixture(t, "")
			if err := s.Store.Write(admin, func(tx *Tx) error {
				if mode == "group review" {
					j := newGuildJob(admin.ID, "brief")
					j.BriefTargets = []attentionComment{{src.ID, src.Version, r.Version}}
					return tx.put(guildRun, j)
				}
				for i := range dailyBriefLimit {
					j := newGuildJob(admin.ID, "task")
					j.RecordID, j.SuppliedSource, j.RepairFrom = ID(), v.Digest, ID()
					if mode == "busy" {
						return tx.put(guildRun, j)
					}
					j.State = "blocked"
					if i == 0 && mode == "last available" {
						// QA shares its author's digest and costs no additional supply.
						j.AutonomyRole, j.RepairFrom = "qa", ""
					}
					if err := tx.put(guildRun, j); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "last available":
				submitSource(t, s, v, "queued")
			case "daily limit":
				if _, err := s.GuildSupplySource(admin.ID, "worker", idleOptions().Installation.ID, v); StatusOf(err) != 429 {
					t.Fatal("daily allowance not enforced", err)
				}
			default:
				submitSource(t, s, v, "")
			}
		})
	}
}

func TestGuildSupplyChargesPriorReview(t *testing.T) {
	s, r, src, v := supplyFixture(t, "")
	digest := strings.Repeat("cb", 32)
	queueLocalReview(t, s, r, digest)
	submitSource(t, s, v, "")
	reviewer := runnerClaim(t, s, "worker", idleOptions(), "task")
	result := localReviewEvent(digest)
	result.Outcome = "block"
	recoveryEvent(t, s, reviewer, result)
	submitSource(t, s, v, "queued")
	c := runnerClaim(t, s, "worker", idleOptions(), "task")
	j := readAutonomous(t, s, c["id"].(string))
	if j.PriorTurns != src.PriorTurns+src.Turns+1 || j.SuppliedSource != v.Digest {
		t.Fatal("earlier independent check disappeared from the budget")
	}
}

func TestGuildSupplyLeaseExpiryIsNotAReplyOrRetry(t *testing.T) {
	s, r, src, v := supplyFixture(t, "")
	submitSource(t, s, v, "queued")
	c := runnerClaim(t, s, "worker", idleOptions(), "task")
	id := c["id"].(string)
	changeRecovery(t, s, id, func(j *GuildJob) { j.Until = 1 })
	if err := s.ExpireGuildLeases(); err != nil {
		t.Fatal(err)
	}
	j := readAutonomous(t, s, id)
	if j.State != "uncertain" || j.Lease != "" || !j.NoReplay || j.safeFailure() {
		t.Fatal("lost lease treated as a safe retry")
	}
	if err := s.GuildEvent(admin.ID, "worker", codex.Event{ID: id, Lease: c["lease"].(string), Type: "result", Outcome: "complete", Text: "Late result."}); StatusOf(err) != 409 {
		t.Fatal("accepted a late result", err)
	}
	submitSource(t, s, v, "")
	v.Digest = strings.Repeat("cd", 32)
	submitSource(t, s, v, "")
	checkSupplyRecord(t, s, r, src, 1)
}

func TestGuildSupplyInvalidReferences(t *testing.T) {
	s, r, src, v := supplyFixture(t, "")
	installation := idleOptions().Installation.ID
	for _, test := range []struct {
		owner, token, installation string
		ref                        GuildLocalEvidence
		status                     int
	}{
		{admin.ID, "worker", "", v, 400},
		{admin.ID, "worker", installation, GuildLocalEvidence{"test-1", v.Version, v.Digest}, 400},
		{admin.ID, "worker", installation, GuildLocalEvidence{v.Key, 0, v.Digest}, 400},
		{admin.ID, "worker", installation, GuildLocalEvidence{v.Key, v.Version, v.Digest[1:]}, 400},
		{admin.ID, "worker", installation, GuildLocalEvidence{v.Key, v.Version, strings.ToUpper(v.Digest)}, 400},
		{admin.ID, "other", installation, v, 403},
		{"another", "worker", installation, v, 403},
		{admin.ID, "worker", strings.Repeat("d", 32), v, 403},
		{admin.ID, "worker", installation, GuildLocalEvidence{"OTHER-1", v.Version, v.Digest}, 409},
		{admin.ID, "worker", installation, GuildLocalEvidence{v.Key, v.Version - 1, v.Digest}, 409},
	} {
		state, err := s.GuildSupplySource(test.owner, test.token, test.installation, test.ref)
		if state != "" || StatusOf(err) != test.status {
			t.Fatalf("want HTTP %d, got %q (%v)", test.status, state, err)
		}
	}
	checkSupplyRecord(t, s, r, src, 0)
}

func TestGuildSupplyExclusions(t *testing.T) {
	for _, mode := range []string{"hold", "comment hold", "preexisting work", "prior repair", "unrelated blocker", "scheduled", "uncertain", "stopped", "question", "pending", "lease", "other member", "other runner", "other installation", "stale grant", "scoped token", "no QA turn", "queued check", "revoked", "paused", "changed assignment", "mode off", "recovery unavailable", "full", "workspace route"} {
		t.Run(mode, func(t *testing.T) {
			description := ""
			if mode == "hold" {
				description = "Do not start until the coordinator approves."
			}
			s, r, src, v := supplyFixture(t, description)
			switch mode {
			case "hold":
			case "comment hold":
				// A preexisting note, without creating an evidence-wake event.
				if err := s.Store.Write(admin, func(tx *Tx) error {
					return tx.put("comment", &Comment{RecordID: r.ID, AuthorID: admin.ID, Body: "Do not proceed until Saturday."})
				}); err != nil {
					t.Fatal(err)
				}
			case "queued check":
				queueLocalReview(t, s, r, strings.Repeat("4c", 32))
			case "revoked":
				setHiringDelegation(t, s, false, 1)
				setHiringDelegation(t, s, true, 2)
			case "paused":
				setGuildPause(t, s, r.BaseID, true)
			case "changed assignment":
				r.Assignees = []string{"writer"}
				call(t, s, "records.save", r)
			case "mode off", "recovery unavailable", "full", "workspace route":
				if err := s.Store.Write(admin, func(tx *Tx) error {
					a := tx.personal(admin.ID)
					switch mode {
					case "mode off":
						a.DawnCoordinates = false
					case "recovery unavailable":
						a.Config.Recovery = "unavailable"
					case "full":
						a.Config.RateLimits = mustJSON(codex.Limits{Primary: &codex.Window{UsedPercent: 100}})
					case "workspace route":
						a.Workspaces = []workspaceCatalog{{WorkspaceHost: WorkspaceHost{Links: []WorkspaceLink{{ProjectID: r.BaseID}}}}}
					}
					return tx.put(guildPrivate, a)
				}); err != nil {
					t.Fatal(err)
				}
			default:
				changeRecovery(t, s, src.ID, func(j *GuildJob) {
					switch mode {
					case "preexisting work":
						j.CoordinationTransfer = false
					case "prior repair":
						j.RepairFrom = "earlier"
					case "unrelated blocker":
						j.Text = "The publish action needs approval."
					case "scheduled":
						j.Text += "\nThe workflow is still running."
					case "uncertain":
						j.State = "uncertain"
					case "stopped":
						j.Recovery = "stopped"
					case "question":
						j.Question = &codex.Question{}
					case "pending":
						j.Pending = &codex.Control{}
					case "lease":
						j.Lease = "leased"
					case "other member":
						j.Owner = "other"
					case "other runner":
						j.Runner++
					case "other installation":
						j.InstallationID = strings.Repeat("6", 32)
					case "stale grant":
						j.MemoryGeneration += "new"
					case "scoped token":
						j.TokenScope = "read"
					case "no QA turn":
						j.CoordinationChecks = 7 - j.Turns - j.PriorTurns
					}
				})
			}
			submitSource(t, s, v, "")
			if err := s.Store.Read(func(tx *Tx) error {
				for _, j := range all[GuildJob](tx, guildRun) {
					if j.SuppliedSource != "" {
						t.Fatal("an ineligible submission left a runnable job")
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestGuildSupplyRechecksEligibilityAfterQueue(t *testing.T) {
	for _, mode := range []string{"delegation", "owner preference", "new evidence", "record changed"} {
		t.Run(mode, func(t *testing.T) {
			s, r, _, v := supplyFixture(t, "")
			submitSource(t, s, v, "queued")
			switch mode {
			case "delegation":
				setHiringDelegation(t, s, false, 1)
				setHiringDelegation(t, s, true, 2)
			case "owner preference":
				setRoutingFixture(t, s, false)
			case "new evidence":
				call(t, s, "comments.create", evidenceCommentInput(r, "Monday morning."))
			case "record changed":
				r.Title = "Different requested change"
				call(t, s, "records.save", r)
			}
			_, err := s.GuildClaimWithOptions(admin.ID, "worker", "byos", idleOptions())
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Store.Read(func(tx *Tx) error {
				for _, j := range all[GuildJob](tx, guildRun) {
					if j.SuppliedSource == v.Digest {
						if j.live() || j.Lease != "" || j.Turns != 0 {
							t.Fatal("stale supplied work obtained a lease")
						}
						return nil
					}
				}
				t.Fatal("lost the invalidated job history")
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
