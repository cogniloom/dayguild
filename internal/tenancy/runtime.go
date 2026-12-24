package tenancy

import (
	"context"
	"fmt"
	"github.com/cogniloom/dayguild/internal/agents"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/githubapp"
	"github.com/cogniloom/dayguild/internal/httpapi"
	"github.com/cogniloom/dayguild/internal/mail"
	"github.com/cogniloom/dayguild/internal/snapshot"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type instance struct {
	handler *httpapi.Server
	core    *core.Store
	github  *githubapp.Service
	service *core.Service
	tenant  Tenant
}
type Runtime struct {
	mu          sync.RWMutex
	provisionMu sync.Mutex
	hosts       map[string]*instance
	ids         map[string]*instance
	config      Config
	assets      fs.FS
	registry    *registry
	flows       *handoffs
	ctx         context.Context
	workers     sync.WaitGroup
	stopping    bool
}

func (inst *instance) close() {
	if inst.github != nil {
		_ = inst.github.Close()
	}
	if inst.core != nil {
		_ = inst.core.Close()
	}
}
func (rt *Runtime) openInstance(t Tenant, password string) (*instance, error) {
	if e := os.MkdirAll(t.DataDir, 0700); e != nil {
		return nil, e
	}
	if _, e := os.Stat(filepath.Join(t.DataDir, snapshot.Guard)); e == nil {
		return nil, fmt.Errorf("tenant %s has an interrupted restore", t.ID)
	}
	runner, e := Secret(t.RunnerTokenFile)
	if e != nil {
		return nil, e
	}
	webhook, e := Secret(t.WebhookSecretFile)
	if e != nil {
		return nil, e
	}
	st, e := core.NewStore(filepath.Join(t.DataDir, "strata.db"))
	if e != nil {
		return nil, e
	}
	inst := &instance{core: st, tenant: t}
	ok := false
	defer func() {
		if !ok {
			inst.close()
		}
	}()
	key, e := githubapp.LoadKey(t.DataDir, "")
	if e != nil {
		return nil, e
	}
	svc := &core.Service{Store: st, TenantID: t.ID, WorkspaceName: t.Name, SecurityKey: key, WorkspacesEnabled: true, ValidateSessionGrant: rt.verifyGrant}
	mailer, e := mail.FromEnvironment()
	if e != nil {
		return nil, e
	}
	if mailer != nil {
		svc.IdentityMailer = mailer
	}
	inst.service = svc
	if e = svc.EnsureAdmin(t.AdminEmail, t.AdminName, password); e != nil {
		return nil, fmt.Errorf("tenant %s bootstrap failed: %w", t.ID, e)
	}
	gh, e := githubapp.New(filepath.Join(t.DataDir, "github.db"), svc, githubapp.Config{TenantID: t.ID, PublicURL: t.PublicURL, EncryptionKey: key})
	if e != nil {
		return nil, e
	}
	inst.github = gh
	sharedConfigPath := filepath.Join(t.DataDir, "shared-integrations.json")
	if _, err := os.Stat(sharedConfigPath); os.IsNotExist(err) {
		sharedConfigPath = ""
	} else if err != nil {
		return nil, err
	}
	server, e := httpapi.New(svc, httpapi.Config{SharedConfigPath: sharedConfigPath, PublicURL: t.PublicURL, RunnerToken: runner, WebhookSecret: webhook, Assets: rt.assets, GitHub: gh})
	if e != nil {
		return nil, e
	}
	inst.handler = server
	ok = true
	return inst, nil
}
func Open(c Config, assets fs.FS) (*Runtime, error) {
	if c.DataRoot == "" {
		return nil, fmt.Errorf("load a validated tenant manifest before opening the runtime")
	}
	rt := &Runtime{hosts: map[string]*instance{}, ids: map[string]*instance{}, config: c, assets: assets, flows: newHandoffs()}
	ok := false
	defer func() {
		if !ok {
			rt.Close()
		}
	}()
	if e := os.MkdirAll(c.DataRoot, 0700); e != nil {
		return nil, e
	}
	reg, e := openRegistry(filepath.Join(c.DataRoot, "workspace-registry.db"))
	if e != nil {
		return nil, e
	}
	rt.registry = reg
	managed, e := reg.managed()
	if e != nil {
		return nil, e
	}
	c.Tenants = append(c.Tenants, managed...)
	c, e = c.normalise("", c.DataRoot)
	if e != nil {
		return nil, e
	}
	rt.config = c
	used := map[string]bool{}
	for _, t := range c.Tenants {
		password, e := Secret(t.AdminPasswordFile)
		if e != nil {
			return nil, e
		}
		for _, path := range []string{t.RunnerTokenFile, t.WebhookSecretFile} {
			v, e := Secret(path)
			if e != nil {
				return nil, e
			}
			if v == "" {
				continue
			}
			if len(v) < 32 || used[v] {
				return nil, fmt.Errorf("runner/webhook credentials must be unique and at least 32 characters")
			}
			used[v] = true
		}
		inst, e := rt.openInstance(t, password)
		if e != nil {
			return nil, e
		}
		u, _ := url.Parse(t.PublicURL)
		rt.hosts[u.Host] = inst
		rt.ids[t.ID] = inst
	}
	ok = true
	return rt, nil
}
func (rt *Runtime) byID(id string) *instance { rt.mu.RLock(); defer rt.mu.RUnlock(); return rt.ids[id] }
func (rt *Runtime) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rt.mu.RLock()
	inst := rt.hosts[strings.ToLower(r.Host)]
	stopping := rt.stopping
	rt.mu.RUnlock()
	if stopping {
		http.Error(w, "Workspace service is stopping", 503)
		return
	}
	if inst != nil {
		if strings.HasPrefix(r.URL.Path, "/api/workspaces") {
			rt.workspaceHTTP(inst, w, r)
			return
		}
		inst.handler.Handler().ServeHTTP(w, r)
		return
	}
	hostname, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		hostname = r.Host
	}
	ip := net.ParseIP(hostname)
	remote, _, _ := net.SplitHostPort(r.RemoteAddr)
	remoteIP := net.ParseIP(remote)
	if r.Method == "GET" && r.URL.Path == "/healthz" && ip != nil && ip.IsLoopback() && remoteIP != nil && remoteIP.IsLoopback() {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "Unknown workspace origin", http.StatusMisdirectedRequest)
}

// Called while rt.mu is held. New tenants can start workers during normal runtime,
// but no Add may race with Wait once shutdown starts.
func (rt *Runtime) startWorkers(inst *instance) {
	if rt.ctx == nil || rt.stopping {
		return
	}
	for _, work := range []func(context.Context){inst.handler.Reap, inst.github.Run, inst.service.RunIdentityMail, inst.service.RunJobs, (&agents.Service{Backend: inst.service, Schedule: inst.service.ScheduleSkills}).Run} {
		rt.workers.Add(1)
		go func(work func(context.Context)) { defer rt.workers.Done(); work(rt.ctx) }(work)
	}
}
func (rt *Runtime) Run(ctx context.Context) {
	rt.mu.Lock()
	rt.ctx = ctx
	for _, inst := range rt.hosts {
		rt.startWorkers(inst)
	}
	rt.mu.Unlock()
	<-ctx.Done()
	rt.mu.Lock()
	rt.stopping = true
	rt.mu.Unlock()
	rt.workers.Wait()
}
func (rt *Runtime) Close() {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.stopping = true
	for _, inst := range rt.hosts {
		inst.close()
	}
	if rt.registry != nil {
		_ = rt.registry.db.Close()
	}
}
