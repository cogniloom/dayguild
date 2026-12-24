package snapshot

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/githubapp"
	"path/filepath"
	"testing"
	"time"
)

func TestRestoreQuarantinesPendingBackgroundEffects(t *testing.T) {
	dir := source(t, "")
	key, e := githubapp.LoadKey(dir, "")
	must(t, e)
	st, e := core.NewStore(filepath.Join(dir, "strata.db"))
	must(t, e)
	svc := &core.Service{Store: st, SecurityKey: key, TenantID: "test-tenant"}
	p, e := svc.SessionUser("admin", 1)
	must(t, e)
	p.TenantID = svc.TenantID
	base, e := svc.CreateBase(p, "project", "Queue restore", "REST", "")
	must(t, e)
	args, _ := json.Marshal(core.Record{BaseID: base.ID, Title: "Must not replay after restore", Kind: "task", Status: "backlog", Priority: "normal"})
	input, _ := json.Marshal(core.JobInput{RequestID: "restore-pending-job-01", Operation: "records.save", Arguments: args, RunAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339)})
	v, e := svc.Execute(p, "jobs.enqueue", input)
	must(t, e)
	job := v.(core.Job)
	st.Close()
	var archive bytes.Buffer
	must(t, Create(dir, "test-tenant", "", &archive))
	target := t.TempDir()
	must(t, Restore(target, "test-tenant", "", bytes.NewReader(archive.Bytes())))
	st, e = core.NewStore(filepath.Join(target, "strata.db"))
	must(t, e)
	defer st.Close()
	svc = &core.Service{Store: st, SecurityKey: key, TenantID: "test-tenant"}
	p, _, e = svc.LocalIdentity("admin")
	must(t, e)
	p.TenantID = svc.TenantID
	data, _ := json.Marshal(map[string]string{"id": job.ID})
	v, e = svc.Execute(p, "jobs.get", data)
	must(t, e)
	got := v.(core.Job)
	if got.State != "cancelled" || got.LastCode != "backup_restored" {
		t.Fatal(got)
	}
	must(t, svc.ProcessJob(context.Background()))
	data, _ = json.Marshal(core.Query{BaseID: base.ID})
	v, e = svc.Execute(p, "records.list", data)
	must(t, e)
	if v.(core.QueryResult).Total != 0 {
		t.Fatal("restored job executed")
	}
}
