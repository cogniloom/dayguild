package core

import (
	"strings"
	"testing"
)

func TestAttentionResumeReasonsStayPrivate(t *testing.T) {
	s, _ := hiringFixture(t, false)
	setHiringDelegation(t, s, true, 0)
	job := idleBlock(t, s)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		j, err := get[GuildJob](tx, guildRun, job.ID)
		if err != nil {
			return err
		}
		j.State, j.Text, j.InternalRequest = "uncertain", "Codex did not respond in time", "private-request-dont-copy"
		return tx.put(guildRun, j)
	}); err != nil {
		t.Fatal(err)
	}
	d := readAttention(t, s, admin, 1)[0]
	if d.ResumeReason != "internal" || d.AwaitEvidence || strings.Contains(string(mustJSON(d)), "private-request-dont-copy") {
		t.Fatalf("incorrect wait: %+v", d)
	}
	check := func(j GuildJob, want string) {
		t.Helper()
		j.Owner = admin.ID
		a := &GuildPrivate{Config: GuildConfig{Delegated: true}}
		if got := j.resumeReason(admin, a); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		for _, p := range []Principal{{ID: "different"}, {ID: admin.ID, TokenScope: "read"}, {ID: admin.ID, TokenID: "scoped"}} {
			if j.resumeReason(p, a) != "" {
				t.Fatal("exposed private recovery metadata")
			}
		}
		a.Config.Delegated = false
		if j.resumeReason(admin, a) != "" {
			t.Fatal("nondelegated job")
		}
	}
	check(GuildJob{State: "uncertain"}, "legacy")
	check(GuildJob{State: "uncertain", DelegationVersion: 1}, "interrupted")
	check(GuildJob{State: "blocked", CoordinationTransfer: true, RepairCheck: "private"}, "transfer")
	check(GuildJob{State: "blocked", RepairCheck: "private"}, "specialist")
	check(GuildJob{State: "blocked", UploadFrom: "private"}, "uploadStopped")
	check(GuildJob{State: "running", UploadFrom: "private"}, "")
	check(GuildJob{State: "done", InternalRequest: "private"}, "")
}

func TestAttentionSignInRequiresLinkedOnlineComputer(t *testing.T) {
	now := int64(3000)
	h := workspaceCatalog{Runner: 1}
	h.InstallationID = "second"
	a := &GuildPrivate{Config: GuildConfig{Mode: "byos", Paired: true, Connected: true}, Runners: []personalRunner{
		{Connected: true, Seen: now}, {Connected: false, Seen: now},
	}, RunnerInfo: make([]runnerInfo, 2)}
	a.RunnerInfo[0].Target.Installation.ID = "first"
	a.RunnerInfo[1].Target.Installation.ID = h.InstallationID
	if !a.linkedSignIn(h, now) {
		t.Fatal("missing sign-in guidance for project's second computer")
	}
	if a.linkedSignIn(h, now+90) {
		t.Fatal("offline computer presented as signed out")
	}
	h.InstallationID = "different"
	if a.linkedSignIn(h, now) {
		t.Fatal("different installation")
	}
	h.InstallationID = "first"
	for _, i := range []int{-1, 0, 2} {
		h.Runner = i
		if a.linkedSignIn(h, now) {
			t.Fatal("unrelated or missing runner")
		}
	}
}

func TestAttentionOnlyDescribesEligibleUploadReview(t *testing.T) {
	s, r, _ := uploadWaitFixture(t, false)
	call(t, s, "records.save", waitUpload(*r, "faebced012345678"))
	item := readAttention(t, s, admin, 1)[0]
	if item.ResumeReason != "upload" || item.AwaitEvidence || item.Verification != nil {
		t.Fatalf("file addition confused with an active review or a writable follow-up: %+v", item)
	}
	setHiringDelegation(t, s, false, 1)
	setHiringDelegation(t, s, true, 2)
	item = readAttention(t, s, admin, 1)[0]
	if item.ResumeReason != "uploadStopped" || item.AwaitEvidence || item.Verification != nil {
		t.Fatalf("revoked grant still presented as eligible: %+v", item)
	}
}
