package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"github.com/cogniloom/dayguild/internal/agents"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/githubapp"
	"github.com/cogniloom/dayguild/internal/httpapi"
	"github.com/cogniloom/dayguild/internal/mail"
	"github.com/cogniloom/dayguild/internal/snapshot"
	"github.com/cogniloom/dayguild/web"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
func main() {
	if err := run(); err != nil {
		slog.Error("strata stopped", "error", err)
		os.Exit(1)
	}
}
func localKeys() ([]byte, []byte, error) {
	_, mainSet := os.LookupEnv("STRATA_DB_KEY")
	_, githubSet := os.LookupEnv("STRATA_GITHUB_DB_KEY")
	if !mainSet && !githubSet {
		return nil, nil, nil
	}
	var keys [3][]byte
	for i, name := range []string{"STRATA_DB_KEY", "STRATA_GITHUB_DB_KEY", "STRATA_INTEGRATION_KEY"} {
		key, err := hex.DecodeString(os.Getenv(name))
		if err != nil || len(key) != 32 || bytes.Equal(key, make([]byte, 32)) {
			return nil, nil, fmt.Errorf("%s must be a nonzero 64-character hex key", name)
		}
		for _, previous := range keys[:i] {
			if bytes.Equal(previous, key) {
				return nil, nil, fmt.Errorf("database and integration keys must be distinct")
			}
		}
		keys[i] = key
	}
	return keys[0], keys[1], nil
}
func run() error {
	data := env("STRATA_DATA_DIR", "./data")
	if e := os.MkdirAll(data, 0700); e != nil {
		return e
	}
	if os.Getenv("DAYGUILD_ORIGIN") != "" {
		return runGuild(data)
	}
	if manifest := os.Getenv("STRATA_TENANTS_FILE"); manifest != "" {
		return runTenants(data, manifest)
	}
	dbKey, ghKey, e := localKeys()
	if e != nil {
		return e
	}
	if len(os.Args) > 1 && (os.Args[1] == "backup-all" || os.Args[1] == "restore-all") {
		if dbKey != nil {
			return fmt.Errorf("use an offline volume snapshot for encrypted storage")
		}
		tenant := env("STRATA_TENANT_ID", "default")
		key := os.Getenv("STRATA_INTEGRATION_KEY")
		if os.Args[1] == "backup-all" {
			if len(os.Args) != 3 {
				return fmt.Errorf("usage (all writers stopped): strata backup-all PATH.tar or -")
			}
			if os.Args[2] == "-" {
				return snapshot.Create(data, tenant, key, os.Stdout)
			}
			return writeSnapshot(os.Args[2], func(out io.Writer) error {
				return snapshot.Create(data, tenant, key, out)
			})
		}
		if len(os.Args) != 4 || os.Args[3] != "--confirm-replace" {
			return fmt.Errorf("usage (all writers stopped): strata restore-all PATH.tar --confirm-replace")
		}
		var in io.Reader = os.Stdin
		if os.Args[2] != "-" {
			f, e := os.Open(os.Args[2])
			if e != nil {
				return e
			}
			defer f.Close()
			in = f
		}
		return snapshot.Restore(data, tenant, key, in)
	}
	if _, e := os.Stat(filepath.Join(data, snapshot.Guard)); e == nil {
		return fmt.Errorf("an interrupted restore blocks startup; re-run a complete restore")
	}
	store, e := core.NewStoreWithKey(filepath.Join(data, "strata.db"), dbKey)
	if e != nil {
		return e
	}
	defer store.Close()
	if len(os.Args) > 1 && os.Args[1] == "backup" {
		if len(os.Args) != 3 {
			return fmt.Errorf("usage: strata backup /path/to/snapshot.db")
		}
		if _, e := os.Stat(os.Args[2]); e == nil {
			return fmt.Errorf("backup destination already exists")
		}
		if e := store.Backup(os.Args[2]); e != nil {
			return e
		}
		_ = os.Chmod(os.Args[2], 0600)
		fmt.Println(os.Args[2])
		return nil
	}
	svc := &core.Service{Store: store, TenantID: env("STRATA_TENANT_ID", "default"), WorkspaceName: env("STRATA_WORKSPACE_NAME", "Your workspace")}
	if e = svc.EnsureAdmin(env("STRATA_ADMIN_EMAIL", "admin@localhost.test"), env("STRATA_ADMIN_NAME", "Workspace admin"), os.Getenv("STRATA_ADMIN_PASSWORD")); e != nil {
		return e
	}
	if os.Getenv("STRATA_DEMO_DATA") == "true" {
		if e = svc.SeedDemo(); e != nil {
			return e
		}
	}
	key, e := githubapp.LoadKey(data, os.Getenv("STRATA_INTEGRATION_KEY"))
	if e != nil {
		return e
	}
	svc.SecurityKey = key
	mailer, e := mail.FromEnvironment()
	if e != nil {
		return e
	}
	if mailer != nil {
		svc.IdentityMailer = mailer
	}
	gh, e := githubapp.New(filepath.Join(data, "github.db"), svc, githubapp.Config{TenantID: env("STRATA_TENANT_ID", "default"), PublicURL: env("STRATA_PUBLIC_URL", "http://localhost:7080"), EncryptionKey: key, DatabaseKey: ghKey})
	if e != nil {
		return e
	}
	defer gh.Close()
	assets, e := fs.Sub(web.Assets, "public")
	if e != nil {
		return e
	}
	handler, e := httpapi.New(svc, httpapi.Config{SharedConfigPath: os.Getenv("STRATA_SHARED_INTEGRATIONS_CONFIG"), PublicURL: env("STRATA_PUBLIC_URL", "http://localhost:7080"), RunnerToken: os.Getenv("STRATA_RUNNER_TOKEN"), WebhookSecret: os.Getenv("STRATA_WEBHOOK_SECRET"), Assets: assets, GitHub: gh})
	if e != nil {
		return e
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	workerCtx, cancelWorkers := context.WithCancel(ctx)
	var workers sync.WaitGroup
	defer func() {
		cancelWorkers()
		workers.Wait() // Workers must stop before their database connections close.
	}()
	srv := &http.Server{
		Addr: env("STRATA_LISTEN", "127.0.0.1:7080"), Handler: handler.Handler(),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		IdleTimeout: 90 * time.Second, MaxHeaderBytes: 32 << 10,
		BaseContext: func(net.Listener) context.Context { return workerCtx },
	}
	listener, e := net.Listen("tcp", srv.Addr)
	if e != nil {
		return e
	}
	for _, work := range []func(context.Context){handler.Reap, gh.Run, svc.RunIdentityMail, svc.RunJobs, (&agents.Service{Backend: svc, Schedule: svc.ScheduleSkills}).Run} {
		workers.Add(1)
		go func(work func(context.Context)) {
			defer workers.Done()
			work(workerCtx)
		}(work)
	}
	slog.Info("strata listening", "address", listener.Addr(), "public_url", env("STRATA_PUBLIC_URL", "http://localhost:7080"))
	return serve(ctx, srv, listener, 10*time.Second)
}
