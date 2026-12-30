package core

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func releaseReviewFixture(t *testing.T, exhausted bool) (*Service, *Record, *GuildJob, GuildClaimOptions, *CoordinationRollout) {
	t.Helper()
	s, r, src, o := interruptedFixture(t, "")
	s.Store.guild.Unlimited = true
	changeRecovery(t, s, src.ID, func(j *GuildJob) {
		if exhausted {
			// A delegated coordinator lost its connection on the last turn.
			j.DelegationVersion, j.PriorTurns = 1, 8-j.Turns
		} else {
			// An early interruption, before checkout and delegation metadata.
			j.AutonomyRole, j.AutonomyFrom, j.PriorTurns = "", "", 0
			j.InstallationID, j.Workspace = "", nil
		}
	})
	src = readAutonomous(t, s, src.ID)
	plan, err := ParseCoordinationRollout(string(mustJSON(CoordinationRollout{
		Binding:    HashToken(s.TenantID + "/" + admin.ID + "/" + o.Installation.ID),
		Delegation: 1, Expires: time.Now().Add(time.Hour).Unix(),
		Reviews: []CoordinationTarget{{Key: r.Key, Version: src.SourceVersion, JobVersion: src.Version, Job: HashToken(src.ID)}},
	})))
	if err != nil {
		t.Fatal(err)
	}
	return s, r, src, o, plan
}

func TestReleaseReviewCurrentOwnerAndOriginalReceipt(t *testing.T) {
	for _, mode := range []string{"legacy", "exhausted", "waiting"} {
		t.Run(mode, func(t *testing.T) {
			s, r, src, o, plan := releaseReviewFixture(t, mode == "exhausted")
			ref := GuildLocalEvidence{r.Key, r.Version, strings.Repeat("91", 32)}
			submit := func() (string, error) {
				return s.GuildLocalReview(admin.ID, "worker", o.Installation.ID, ref)
			}
			if _, err := submit(); err == nil {
				t.Fatal("review available without current owner authorization")
			}
			if err := s.ApplyCoordinationRollout(plan, admin.ID, "worker", o); err != nil {
				t.Fatal(err)
			}
			view, err := s.GuildView(admin)
			if err != nil || view["dawnCoordinates"] != true || strings.Contains(string(mustJSON(view)), plan.Reviews[0].Job) {
				t.Fatal("unexpected coordination projection", err)
			}
			queueLocalReview(t, s, r, ref.Digest)
			if v := readAttention(t, s, admin, 1)[0].Verification; v == nil || v.State != "running" {
				t.Fatal("missing pending private review")
			}
			claim := runnerClaim(t, s, "worker", o, "task")
			check := readAutonomous(t, s, claim["id"].(string))
			if check.ID == src.ID || check.VerificationOf != src.ID || !check.ReleaseReview || !check.NoReplay ||
				check.PriorTurns != src.PriorTurns+src.Turns || check.Turns != 1 || check.DelegationVersion != plan.Delegation ||
				check.InstallationID != o.Installation.ID || check.Runner != src.Runner || check.Workspace == nil ||
				claim["workspaceSourceId"] != check.Workspace.SourceID || claim["threadId"] != "" || claim["reviewOnly"] != true ||
				claim["executionAllowed"] != true || claim["publishResults"] == true || claim["interactive"] == true ||
				claim["humanApproval"] == true || strings.Contains(claim["prompt"].(string), "private") ||
				!strings.Contains(claim["prompt"].(string), ref.Digest) || !strings.Contains(claim["prompt"].(string), `"interrupted":true`) {
				t.Fatal("review inherited an old context or used an unexpected grant")
			}
			token := claim["chatMcpToken"].(string)
			if actor, err := s.GuildMCPActor(token); err != nil || actor.GuildMCPWritable() {
				t.Fatal("review should have a read-only actor", err)
			}
			if state, err := submit(); err != nil || state != "running" {
				t.Fatal("running request was not idempotent", state, err)
			}
			event := localReviewEvent(ref.Digest)
			if mode == "waiting" {
				event.Outcome = "block"
			}
			recoveryEvent(t, s, claim, event)
			if !reflect.DeepEqual(src, readAutonomous(t, s, src.ID)) {
				t.Fatal("interrupted source changed")
			}
			if _, err := s.GuildMCPActor(token); err == nil {
				t.Fatal("settled review retained tool access")
			}
			if mode == "waiting" {
				if v := readAttention(t, s, admin, 1)[0].Verification; v == nil || v.State != "waiting" {
					t.Fatal("waiting verdict was hidden")
				}
				if state, err := submit(); err != nil || state != "done" {
					t.Fatal("settled request was not idempotent", state, err)
				}
				ref.Digest = strings.Repeat("ac", 32)
				if _, err := submit(); err == nil {
					t.Fatal("one authorization allowed a second artifact")
				}
				return
			}
			verifyLocalClose(t, s, r, src, ref.Digest)
			if err := s.Store.Read(func(tx *Tx) error {
				jobs := all[GuildJob](tx, guildRun)
				qa := decisionCandidates(jobs)[decisionAssignment{r.ID, src.AgentID}]
				if !qa.ReleaseReview || !qa.NoReplay || qa.ID == src.ID || qa.ID == check.ID || qa.Runner != check.Runner ||
					qa.InstallationID != check.InstallationID || qa.DelegationVersion != check.DelegationVersion ||
					qa.MemoryGeneration != check.MemoryGeneration || !reflect.DeepEqual(qa.Workspace, check.Workspace) {
					t.Fatal("accepted QA did not identify its actual authorization")
				}
				for _, j := range jobs {
					if j.RecordID == r.ID && j.live() {
						t.Fatal("duplicate lease or replay queued")
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestReleaseReviewRequiresExactScope(t *testing.T) {
	for _, mode := range []string{"wrong binding", "expired", "grant", "job", "job version", "record version", "legacy workspace", "legacy parent", "changed pairing", "other installation", "limited"} {
		t.Run(mode, func(t *testing.T) {
			s, r, src, o, plan := releaseReviewFixture(t, false)
			target := &plan.Reviews[0]
			switch mode {
			case "wrong binding":
				plan.Binding = HashToken("another tenant")
			case "expired":
				plan.Expires = time.Now().Unix() - 1
			case "grant":
				plan.Delegation++
			case "job":
				target.Job = HashToken("another job")
			case "job version":
				target.JobVersion++
			case "record version":
				target.Version++
			case "limited":
				s.Store.guild.Unlimited = false
			default:
				changeRecovery(t, s, src.ID, func(j *GuildJob) {
					switch mode {
					case "legacy workspace":
						j.Workspace = &workspaceAffinity{ProjectID: r.BaseID, InstallationID: o.Installation.ID}
					case "legacy parent":
						j.AutonomyFrom = ID()
					case "changed pairing":
						j.RecoveryPair = "different"
					case "other installation":
						j.InstallationID = strings.Repeat("c", 32)
					}
				})
				target.JobVersion = readAutonomous(t, s, src.ID).Version
			}
			err := s.ApplyCoordinationRollout(plan, admin.ID, "worker", o)
			if mode != "wrong binding" && mode != "expired" && err == nil {
				t.Fatal("applied an invalid authorization")
			}
			if err := s.Store.Read(func(tx *Tx) error {
				if a := tx.personal(admin.ID); a.DawnCoordinates || a.CoordinationVersion != 0 || len(a.ReleaseReviews) != 0 {
					t.Fatal("invalid rollout changed the owner's preferences")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.GuildLocalReview(admin.ID, "worker", o.Installation.ID, GuildLocalEvidence{r.Key, r.Version, strings.Repeat("e1", 32)}); err == nil {
				t.Fatal("invalid scope allowed review")
			}
		})
	}
}

func TestReleaseReviewAuthorizationMustStayCurrent(t *testing.T) {
	for _, mode := range []string{"expired before claim", "expired before result", "revoked delegation", "owner disabled", "source missing", "evidence changed"} {
		t.Run(mode, func(t *testing.T) {
			s, r, src, o, plan := releaseReviewFixture(t, mode == "expired before result")
			if err := s.ApplyCoordinationRollout(plan, admin.ID, "worker", o); err != nil {
				t.Fatal(err)
			}
			digest := strings.Repeat("cd", 32)
			queueLocalReview(t, s, r, digest)
			var claim map[string]any
			if mode != "expired before claim" {
				claim = runnerClaim(t, s, "worker", o, "task")
			}
			switch mode {
			case "expired before claim", "expired before result":
				if err := s.Store.Write(Principal{}, func(tx *Tx) error {
					a := tx.personal(admin.ID)
					a.ReviewUntil = time.Now().Unix() - 1
					return tx.put(guildPrivate, a)
				}); err != nil {
					t.Fatal(err)
				}
			case "revoked delegation":
				setHiringDelegation(t, s, false, 1)
				setHiringDelegation(t, s, true, 2)
			case "owner disabled":
				if err := s.GuildCoordination(admin, false, 1); err != nil {
					t.Fatal(err)
				}
			case "source missing":
				_, report := workspaceFixture()
				report.Sources = nil
				if _, err := s.ReportWorkspaces(admin.ID, "worker", o, report); err != nil {
					t.Fatal(err)
				}
			case "evidence changed":
				call(t, s, "comments.create", evidenceCommentInput(r, "New information since review started."))
			}
			if claim == nil {
				runnerClaim(t, s, "worker", o, "")
			} else {
				if _, err := s.GuildMCPActor(claim["chatMcpToken"].(string)); err == nil {
					t.Fatal("stale authorization retained tool access")
				}
				event := localReviewEvent(digest)
				event.ID, event.Lease = claim["id"].(string), claim["lease"].(string)
				if err := s.GuildEvent(admin.ID, "worker", event); err != nil && StatusOf(err) != 409 {
					t.Fatal(err)
				}
			}
			if err := s.Store.Read(func(tx *Tx) error {
				current, err := get[Record](tx, "record", r.ID)
				if err != nil || current.Version != r.Version || tx.closedTask(current) {
					t.Fatal("stale review closed or modified work", err)
				}
				for _, j := range all[GuildJob](tx, guildRun) {
					if j.ReleaseReview && (j.live() || j.State == "done" || len(j.Verifications) != 0) {
						t.Fatal("stale authorization left active work or an accepted result")
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(src, readAutonomous(t, s, src.ID)) {
				t.Fatal("changed the original interrupted assignment")
			}
			if _, err := s.GuildLocalReview(admin.ID, "worker", o.Installation.ID, GuildLocalEvidence{r.Key, r.Version, digest}); err == nil {
				t.Fatal("stale authorization replayed")
			}
		})
	}
}
