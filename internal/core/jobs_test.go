package core

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func jobsFixture(t *testing.T) (*Service, *Base, Principal) {
	t.Helper()
	s, b := setup(t)
	s.SecurityKey = []byte(strings.Repeat("K", 32))
	s.TenantID = "alpha"
	p, e := s.SessionUser("admin", 1)
	if e != nil {
		t.Fatal(e)
	}
	p.TenantID = s.TenantID
	return s, b, p
}
func jobArgs(b *Base, title string) json.RawMessage {
	return mustJSON(Record{BaseID: b.ID, Title: title, Kind: "task", Status: "backlog", Priority: "normal"})
}
func queue(t *testing.T, s *Service, p Principal, op string, args json.RawMessage) Job {
	t.Helper()
	return as(t, s, p, "jobs.enqueue", JobInput{RequestID: Secret(), Operation: op, Arguments: args}).(Job)
}
func jobGet(t *testing.T, s *Service, p Principal, id string) Job {
	t.Helper()
	return as(t, s, p, "jobs.get", map[string]any{"id": id}).(Job)
}
func process(t *testing.T, s *Service) {
	t.Helper()
	if e := s.ProcessJob(context.Background()); e != nil {
		t.Fatal(e)
	}
}
func stored(t *testing.T, s *Service, id string) *storedJob {
	t.Helper()
	var j *storedJob
	if e := s.Store.db.With(func(c *sqlite.Conn) error { var e error; j, e = loadJob(c, id); return e }); e != nil {
		t.Fatal(e)
	}
	return j
}
func editJob(t *testing.T, s *Service, id string, fn func(*storedJob)) {
	t.Helper()
	if e := s.jobWrite(Principal{}, func(_ *Tx, c *sqlite.Conn) error {
		j, e := loadJob(c, id)
		if e != nil {
			return e
		}
		fn(j)
		return saveJob(c, j, false)
	}); e != nil {
		t.Fatal(e)
	}
}
func TestJobsPreflightAndAtomicCompletion(t *testing.T) {
	s, b, p := jobsFixture(t)
	revision := s.Store.Revision()
	j := queue(t, s, p, "records.save", jobArgs(b, "Deferred private text"))
	if s.Store.Revision() != revision || call(t, s, "records.list", Query{BaseID: b.ID}).(QueryResult).Total != 0 {
		t.Fatal("preflight committed business changes")
	}
	raw := string(mustJSON(stored(t, s, j.ID)))
	if strings.Contains(raw, "Deferred private text") {
		t.Fatal("unencrypted arguments")
	}
	if strings.Contains(string(mustJSON(j)), "payload") || strings.Contains(string(mustJSON(j)), "lease") {
		t.Fatal("private job internals exposed")
	}
	process(t, s)
	got := jobGet(t, s, p, j.ID)
	if got.State != "succeeded" || got.Attempts != 1 || got.ReceiptID == "" || stored(t, s, j.ID).Payload != "" {
		t.Fatal(got)
	}
	for i := 0; i < 3; i++ {
		process(t, s)
	}
	result := call(t, s, "records.list", Query{BaseID: b.ID}).(QueryResult)
	if result.Total != 1 || result.Records[0].Key != "TST-001" {
		t.Fatal("duplicate effect or preview reserved number", result.Total)
	}
	page := as(t, s, p, "requests.list", map[string]any{}).(RequestPage)
	if len(page.Receipts) != 1 {
		t.Fatal(page)
	}
}
func TestJobsSchedulingDedupeAndConcurrentWorkers(t *testing.T) {
	s, b, p := jobsFixture(t)
	a := JobInput{RequestID: Secret(), Operation: "records.save", Arguments: jobArgs(b, "Once")}
	var wg sync.WaitGroup
	ids := make(chan string, 12)
	errs := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, e := s.Execute(p, "jobs.enqueue", mustJSON(a))
			if e != nil {
				errs <- e
				return
			}
			ids <- v.(Job).ID
		}()
	}
	wg.Wait()
	close(errs)
	close(ids)
	for e := range errs {
		t.Error(e)
	}
	var id string
	for v := range ids {
		if id != "" && id != v {
			t.Fatal("duplicate job")
		}
		id = v
	}
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if e := s.ProcessJob(context.Background()); e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	if j := jobGet(t, s, p, id); j.State != "succeeded" || j.Attempts != 1 {
		t.Fatal(j)
	}
	if call(t, s, "records.list", Query{}).(QueryResult).Total != 1 {
		t.Fatal("duplicate effect")
	}
	a.Arguments = jobArgs(b, "Different")
	reject(t, s, p, "jobs.enqueue", a, 409)
}
func TestJobsFutureCancelAndStaleVersion(t *testing.T) {
	s, b, p := jobsFixture(t)
	a := JobInput{RequestID: Secret(), Operation: "records.save", Arguments: jobArgs(b, "Later"), RunAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}
	j := as(t, s, p, "jobs.enqueue", a).(Job)
	process(t, s)
	if jobGet(t, s, p, j.ID).State != "queued" {
		t.Fatal("executed early")
	}
	reject(t, s, p, "jobs.cancel", map[string]any{"id": j.ID, "version": j.Version + 1}, 409)
	got := as(t, s, p, "jobs.cancel", map[string]any{"id": j.ID, "version": j.Version}).(Job)
	if got.State != "cancelled" || stored(t, s, j.ID).Payload != "" {
		t.Fatal(got)
	}
	process(t, s)
	if call(t, s, "records.list", Query{}).(QueryResult).Total != 0 {
		t.Fatal("cancelled effect")
	}
}
func TestJobsLeaseFencingAndCrashRecovery(t *testing.T) {
	s, b, p := jobsFixture(t)
	j := queue(t, s, p, "records.save", jobArgs(b, "Recover"))
	old, e := s.claimJob(context.Background())
	if e != nil || old == nil {
		t.Fatal(e)
	}
	process(t, s)
	if jobGet(t, s, p, j.ID).State != "running" {
		t.Fatal("active lease stolen")
	}
	editJob(t, s, j.ID, func(j *storedJob) { j.LeaseUntil = time.Now().Unix() - 1 })
	newer, e := s.claimJob(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	if e = s.executeClaim(context.Background(), old); e == nil {
		t.Fatal("stale worker committed")
	}
	if e = s.failJob(old, errors.New("stale")); e != nil {
		t.Fatal(e)
	}
	if stored(t, s, j.ID).Lease != newer.Lease {
		t.Fatal("stale worker overwrote owner")
	}
	if e = s.executeClaim(context.Background(), newer); e != nil {
		t.Fatal(e)
	}
	if jobGet(t, s, p, j.ID).State != "succeeded" {
		t.Fatal("not recovered")
	}
}
func TestJobsCancellationFencesAlreadyClaimedWork(t *testing.T) {
	s, b, p := jobsFixture(t)
	j := queue(t, s, p, "records.save", jobArgs(b, "Never"))
	claim, e := s.claimJob(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	current := jobGet(t, s, p, j.ID)
	as(t, s, p, "jobs.cancel", map[string]any{"id": j.ID, "version": current.Version})
	if e = s.executeClaim(context.Background(), claim); e == nil {
		t.Fatal("cancelled worker wrote")
	}
	if e = s.failJob(claim, errors.New("old worker")); e != nil {
		t.Fatal(e)
	}
	if jobGet(t, s, p, j.ID).State != "cancelled" || call(t, s, "records.list", Query{}).(QueryResult).Total != 0 {
		t.Fatal("cancelled effect")
	}
}
func TestJobsCommitFailureRollsBackEffectAndReceipt(t *testing.T) {
	s, b, p := jobsFixture(t)
	j := queue(t, s, p, "records.save", jobArgs(b, "Atomic"))
	if e := s.Store.db.With(func(c *sqlite.Conn) error {
		return c.Exec(`CREATE TRIGGER job_fail BEFORE UPDATE ON background_jobs WHEN NEW.state='succeeded' BEGIN SELECT RAISE(ABORT,'test fault'); END`)
	}); e != nil {
		t.Fatal(e)
	}
	process(t, s)
	got := jobGet(t, s, p, j.ID)
	if got.State != "retry_wait" || call(t, s, "records.list", Query{}).(QueryResult).Total != 0 {
		t.Fatal("partially committed", got)
	}
	if len(as(t, s, p, "requests.list", map[string]any{}).(RequestPage).Receipts) != 0 {
		t.Fatal("receipt escaped rollback")
	}
	if e := s.Store.db.With(func(c *sqlite.Conn) error { return c.Exec(`DROP TRIGGER job_fail`) }); e != nil {
		t.Fatal(e)
	}
	as(t, s, p, "jobs.runNow", map[string]any{"id": j.ID, "version": got.Version})
	process(t, s)
	if jobGet(t, s, p, j.ID).State != "succeeded" || call(t, s, "records.list", Query{}).(QueryResult).Total != 1 {
		t.Fatal("retry did not recover")
	}
}
func TestJobsPermissionRevocationAndOwnerIsolation(t *testing.T) {
	s, b, other, p, iam := accessFixture(t)
	s.SecurityKey = []byte(strings.Repeat("S", 32))
	reject(t, s, p, "jobs.enqueue", JobInput{RequestID: Secret(), Operation: "records.save", Arguments: jobArgs(other, "Hidden")}, 403)
	j := queue(t, s, p, "records.save", jobArgs(b, "Authorized initially"))
	ap, e := s.SessionUser("admin", 1)
	if e != nil {
		t.Fatal(e)
	}
	reject(t, s, ap, "jobs.get", map[string]any{"id": j.ID}, 404)
	if len(as(t, s, ap, "jobs.list", JobQuery{}).(JobPage).Jobs) != 0 {
		t.Fatal("admin read another owner's jobs")
	}
	iam.Grants = nil
	savePolicy(t, s, iam)
	process(t, s)
	got := jobGet(t, s, p, j.ID)
	if got.State != "dead_letter" || got.LastCode != "permission_denied" || got.CanRetry {
		t.Fatal(got)
	}
	if call(t, s, "records.list", Query{}).(QueryResult).Total != 0 {
		t.Fatal("revoked grant executed")
	}
}
func TestJobsCredentialChangeInvalidatesPendingAuthority(t *testing.T) {
	s, b, p := jobsFixture(t)
	j := queue(t, s, p, "records.save", jobArgs(b, "No old authority"))
	if e := s.Store.Write(admin, func(tx *Tx) error {
		u, e := get[User](tx, "user", p.ID)
		if e != nil {
			return e
		}
		return tx.put("user", u)
	}); e != nil {
		t.Fatal(e)
	}
	process(t, s)
	fresh, e := s.SessionUser(p.ID, 2)
	if e != nil {
		t.Fatal(e)
	}
	got := jobGet(t, s, fresh, j.ID)
	if got.LastCode != "account_changed" || got.State != "dead_letter" {
		t.Fatal(got)
	}
	if stored(t, s, j.ID).Payload != "" {
		t.Fatal("invalid authority payload retained")
	}
}
func TestJobsVersionConflictCannotOverwriteNewerWork(t *testing.T) {
	s, b, p := jobsFixture(t)
	r := rec(t, s, b, "Before", 1)
	scheduled := *r
	scheduled.Title = "Scheduled edit"
	j := queue(t, s, p, "records.save", mustJSON(scheduled))
	r.Title = "Newer user edit"
	call(t, s, "records.save", r)
	process(t, s)
	if got := jobGet(t, s, p, j.ID); got.State != "dead_letter" || got.LastCode != "version_conflict" || got.CanRetry {
		t.Fatal(got)
	}
	if detail(t, s, r.ID).Title != "Newer user edit" {
		t.Fatal("overwrote newer work")
	}
}
func TestJobsRestoreAndReopenBoundaries(t *testing.T) {
	s, b, p := jobsFixture(t)
	j := queue(t, s, p, "records.save", jobArgs(b, "Resume after restart"))
	path := filepath.Join(t.TempDir(), "copy.db")
	if e := s.Store.Backup(path); e != nil {
		t.Fatal(e)
	}
	st, e := NewStore(path)
	if e != nil {
		t.Fatal(e)
	}
	defer st.Close()
	reopened := &Service{Store: st, SecurityKey: s.SecurityKey, TenantID: s.TenantID}
	process(t, reopened)
	if jobGet(t, reopened, p, j.ID).State != "succeeded" {
		t.Fatal("reopen failed")
	}
	if e = s.Store.db.Transaction(QuarantineJobsOnRestore); e != nil {
		t.Fatal(e)
	}
	process(t, s)
	got := jobGet(t, s, p, j.ID)
	if got.State != "cancelled" || got.LastCode != "backup_restored" {
		t.Fatal(got)
	}
}
func TestJobsPayloadTenantOwnerAndIDBinding(t *testing.T) {
	s, b, p := jobsFixture(t)
	j := queue(t, s, p, "records.save", jobArgs(b, "Sensitive"))
	private := stored(t, s, j.ID)
	raw, e := base64.RawStdEncoding.DecodeString(private.Payload)
	if e != nil {
		t.Fatal(e)
	}
	for _, field := range []string{"tenant", "owner", "id"} {
		t.Run(field, func(t *testing.T) {
			copy := *private
			service := *s
			switch field {
			case "tenant":
				service.TenantID = "beta"
			case "owner":
				copy.Actor = "other"
			case "id":
				copy.ID = "other"
			}
			if _, e := service.jobCrypt(&copy, raw, false); e == nil {
				t.Fatal("ciphertext crossed domain")
			}
		})
	}
	editJob(t, s, j.ID, func(j *storedJob) { j.Payload = "invalid" })
	process(t, s)
	if got := jobGet(t, s, p, j.ID); got.State != "dead_letter" || got.LastCode != "invalid_command" {
		t.Fatal(got)
	}
}
func TestJobsBoundedBackoffDeadLetterAndManualRetry(t *testing.T) {
	s, b, p := jobsFixture(t)
	j := queue(t, s, p, "records.save", jobArgs(b, "Retry"))
	for i := 0; i < 5; i++ {
		editJob(t, s, j.ID, func(j *storedJob) { j.Due = 0 })
		claim, e := s.claimJob(context.Background())
		if e != nil || claim == nil {
			t.Fatal(e)
		}
		if e = s.failJob(claim, errors.New("secret internal error")); e != nil {
			t.Fatal(e)
		}
	}
	got := jobGet(t, s, p, j.ID)
	if got.State != "dead_letter" || !got.CanRetry || strings.Contains(string(mustJSON(got)), "secret internal") {
		t.Fatal(got)
	}
	as(t, s, p, "jobs.retry", map[string]any{"id": j.ID, "version": got.Version})
	process(t, s)
	if got = jobGet(t, s, p, j.ID); got.State != "succeeded" || got.Attempts != 6 {
		t.Fatal(got)
	}
	for i := 0; i < 100; i++ {
		n := jobBackoff(j.ID, i)
		if n < 5 || n > 906 {
			t.Fatal(n)
		}
	}
}
func TestJobsShutdownReturnsUncommittedLease(t *testing.T) {
	s, b, p := jobsFixture(t)
	j := queue(t, s, p, "records.save", jobArgs(b, "Shutdown"))
	claim, e := s.claimJob(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e = s.executeClaim(ctx, claim); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if e = s.failJob(claim, e); e != nil {
		t.Fatal(e)
	}
	if got := jobGet(t, s, p, j.ID); got.State != "queued" || got.Attempts != 0 {
		t.Fatal(got)
	}
	process(t, s)
	if jobGet(t, s, p, j.ID).State != "succeeded" {
		t.Fatal("not resumed")
	}
}
func TestJobsPaginationAndInputValidation(t *testing.T) {
	s, b, p := jobsFixture(t)
	for i := 0; i < 5; i++ {
		queue(t, s, p, "records.save", jobArgs(b, "Queue"))
	}
	first := as(t, s, p, "jobs.list", JobQuery{Limit: 2}).(JobPage)
	second := as(t, s, p, "jobs.list", JobQuery{Limit: 2, Cursor: first.NextCursor}).(JobPage)
	if len(first.Jobs) != 2 || first.Counts["queued"] != 5 || len(second.Jobs) != 2 || first.Jobs[1].ID == second.Jobs[0].ID {
		t.Fatal(first, second)
	}
	for _, q := range []JobQuery{{Limit: 101}, {Limit: -1}, {Cursor: "-1"}, {State: "injected"}} {
		reject(t, s, p, "jobs.list", q, 400)
	}
	for _, op := range []string{"pipelines.run", "users.save", "github.action", "requests.execute", "jobs.enqueue"} {
		reject(t, s, p, "jobs.enqueue", JobInput{RequestID: Secret(), Operation: op, Arguments: mustJSON(map[string]any{})}, 400)
	}
	reject(t, s, p, "jobs.enqueue", JobInput{RequestID: Secret(), Operation: "records.save", Arguments: jobArgs(b, "X"), RunAt: "2026-01-01T10:00"}, 400)
	reject(t, s, p, "jobs.enqueue", JobInput{RequestID: Secret(), Operation: "records.save", Arguments: jobArgs(b, "X"), MaxAttempts: 100}, 400)
	linked := p
	linked.LinkedSession = true
	reject(t, s, linked, "jobs.enqueue", JobInput{}, 401)
}
func TestJobsAllLocalCommandTypes(t *testing.T) {
	s, b, p := jobsFixture(t)
	r := rec(t, s, b, "Item", 1)
	res := resource(t, s)
	args := []struct {
		op string
		a  any
	}{{"comments.create", map[string]any{"recordId": r.ID, "body": "Queued comment"}}, {"times.save", TimeEntry{RecordID: r.ID, ResourceID: res.ID, Date: "2026-09-07", Hours: 1}}, {"documents.save", Document{BaseID: b.ID, Title: "Queued document", Body: "Context"}}, {"records.archive", map[string]any{"id": r.ID, "version": r.Version, "archived": true}}}
	for _, v := range args {
		t.Run(v.op, func(t *testing.T) {
			j := queue(t, s, p, v.op, mustJSON(v.a))
			process(t, s)
			if got := jobGet(t, s, p, j.ID); got.State != "succeeded" {
				t.Fatal(got)
			}
		})
	}
}

func TestJobsActiveLimitsIncludeManualRetries(t *testing.T) {
	s, b, p := jobsFixture(t)
	dead := queue(t, s, p, "records.save", jobArgs(b, "Retry candidate"))
	editJob(t, s, dead.ID, func(j *storedJob) {
		j.Attempts = 1
		j.MaxAttempts = 1
		j.transition("dead_letter", "temporarily_unavailable")
	})
	var first Job
	for i := 0; i < 100; i++ {
		first = queue(t, s, p, "records.save", jobArgs(b, "Pending"))
	}
	reject(t, s, p, "jobs.enqueue", JobInput{RequestID: Secret(), Operation: "records.save", Arguments: jobArgs(b, "Overflow")}, 429)
	dead = jobGet(t, s, p, dead.ID)
	reject(t, s, p, "jobs.retry", map[string]any{"id": dead.ID, "version": dead.Version}, 429)
	as(t, s, p, "jobs.cancel", map[string]any{"id": first.ID, "version": first.Version})
	as(t, s, p, "jobs.retry", map[string]any{"id": dead.ID, "version": dead.Version})
	got := as(t, s, p, "jobs.list", JobQuery{}).(JobPage)
	if got.Counts["queued"] != 100 {
		t.Fatal(got.Counts)
	}
}
func TestJobsFieldProtectionBeforeAndAfterScheduling(t *testing.T) {
	s, b, r, p, iam := fieldFixture(t)
	s.SecurityKey = []byte(strings.Repeat("K", 32))
	projected := projectedMap(memberDetail(t, s, p, r.ID).Record)
	delete(projected, "fieldAccess")
	projected["title"] = "Authorized public update"
	j := queue(t, s, p, "records.save", mustJSON(projected))
	process(t, s)
	if jobGet(t, s, p, j.ID).State != "succeeded" || detail(t, s, r.ID).Fields["private_text"] != "secret-red-canary" {
		t.Fatal("queued projection damaged private fields")
	}
	next := projectedMap(memberDetail(t, s, p, r.ID).Record)
	delete(next, "fieldAccess")
	next["title"] = "No longer allowed"
	j = queue(t, s, p, "records.save", mustJSON(next))
	iam.FieldRules = append(iam.FieldRules, FieldRule{ID: "title-write", Kind: "record", Name: "Lock title", Field: "title", Effect: "deny", Actions: []string{"write"}, UserID: p.ID, BaseID: b.ID})
	savePolicy(t, s, iam)
	process(t, s)
	if jobGet(t, s, p, j.ID).LastCode != "permission_denied" || detail(t, s, r.ID).Title != "Authorized public update" {
		t.Fatal("queued job ignored field revocation")
	}
	reject(t, s, p, "jobs.enqueue", JobInput{RequestID: Secret(), Operation: "records.save", Arguments: mustJSON(next)}, 403)
	if strings.Contains(string(mustJSON(as(t, s, p, "jobs.list", JobQuery{}))), "secret-red-canary") {
		t.Fatal("job listing disclosed secret")
	}
}
func TestJobsTokenRevocationAndCurrentPolicy(t *testing.T) {
	s, b, p := jobsFixture(t)
	auth := func(op string, args any) any {
		t.Helper()
		v, e := s.AuthCommand(p, op, mustJSON(args))
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	v := auth("tokens.create", map[string]any{"name": "Deferred write", "scope": "write", "days": 1}).(map[string]any)
	tok := v["token"].(*Token)
	tp, e := s.Bearer(v["secret"].(string))
	if e != nil {
		t.Fatal(e)
	}
	tp.TenantID = s.TenantID
	j := queue(t, s, tp, "records.save", jobArgs(b, "Token operation"))
	auth("tokens.delete", map[string]any{"id": tok.ID, "version": tok.Version})
	process(t, s)
	if jobGet(t, s, p, j.ID).LastCode != "permission_denied" {
		t.Fatal("revoked token executed")
	}
	v = auth("tokens.create", map[string]any{"name": "Restricted write", "scope": "write", "days": 1}).(map[string]any)
	tp, e = s.Bearer(v["secret"].(string))
	if e != nil {
		t.Fatal(e)
	}
	tp.TenantID = s.TenantID
	j = queue(t, s, tp, "records.save", jobArgs(b, "Scope cannot escalate"))
	pv, e := s.AccessCommand(p, "iam.get", nil)
	if e != nil {
		t.Fatal(e)
	}
	iam := pv.(map[string]any)["policy"].(AccessPolicy)
	// A write token retains its scope and obeys new field denials.
	iam.FieldRules = append(iam.FieldRules, FieldRule{ID: "title-denial", Name: "Deny title", Kind: "record", Field: "title", Effect: "deny", UserID: p.ID, BaseID: b.ID, Actions: []string{"write"}})
	if tp.Role != "editor" || stored(t, s, j.ID).TokenScope != "write" {
		t.Fatal("lost token ceiling")
	}

	savePolicy(t, s, iam)
	process(t, s)
	if jobGet(t, s, p, j.ID).LastCode != "permission_denied" {
		t.Fatal("token escaped current deny")
	}
}

func TestJobsRejectEpochScheduleAndDuplicateArgumentKeys(t *testing.T) {
	s, b, p := jobsFixture(t)
	reject(t, s, p, "jobs.enqueue", JobInput{RequestID: Secret(), Operation: "records.save", Arguments: jobArgs(b, "Epoch"), RunAt: "1970-01-01T00:00:00Z"}, 400)
	reject(t, s, p, "jobs.enqueue", JobInput{RequestID: Secret(), Operation: "records.save", Arguments: json.RawMessage(`{"title":"one","title":"two"}`)}, 400)
}
