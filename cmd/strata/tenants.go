package main

import (
	"context"
	"fmt"
	"github.com/cogniloom/dayguild/internal/snapshot"
	"github.com/cogniloom/dayguild/internal/tenancy"
	"github.com/cogniloom/dayguild/web"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func runTenants(data, manifest string) error {
	config, e := tenancy.Load(manifest, data)
	if e != nil {
		return e
	}
	if len(os.Args) > 1 {
		op := os.Args[1]
		if op != "backup-tenant" && op != "restore-tenant" {
			return fmt.Errorf("multi-tenant mode requires explicit backup-tenant ID PATH or restore-tenant ID PATH --confirm-replace; stop all writers first")
		}
		if len(os.Args) < 4 {
			return fmt.Errorf("specify tenant ID and snapshot path")
		}
		t, e := config.Find(os.Args[2])
		if e != nil {
			return e
		}
		path := os.Args[3]
		if op == "backup-tenant" {
			if len(os.Args) != 4 {
				return fmt.Errorf("backup-tenant requires ID PATH")
			}
			if path == "-" {
				return snapshot.Create(t.DataDir, t.ID, "", os.Stdout)
			}
			return writeSnapshot(path, func(out io.Writer) error { return snapshot.Create(t.DataDir, t.ID, "", out) })
		}
		if len(os.Args) != 5 || os.Args[4] != "--confirm-replace" {
			return fmt.Errorf("restore-tenant requires ID PATH --confirm-replace")
		}
		var in io.Reader = os.Stdin
		if path != "-" {
			f, e := os.Open(path)
			if e != nil {
				return e
			}
			defer f.Close()
			in = f
		}
		// Revoke links before restoring; an old credential snapshot must not
		// resurrect a proof accepted by a different workspace.
		if e := tenancy.RevokeTenantLinks(config, t.ID); e != nil {
			return e
		}
		return snapshot.Restore(t.DataDir, t.ID, "", in)
	}
	assets, e := fs.Sub(web.Assets, "public")
	if e != nil {
		return e
	}
	rt, e := tenancy.Open(config, assets)
	if e != nil {
		return e
	}
	defer rt.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	workerCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); rt.Run(workerCtx) }()
	defer func() { cancel(); <-done }()
	server := &http.Server{Addr: env("STRATA_LISTEN", "127.0.0.1:7080"), Handler: rt, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 32 << 10, BaseContext: func(net.Listener) context.Context { return workerCtx }}
	listener, e := net.Listen("tcp", server.Addr)
	if e != nil {
		return e
	}
	slog.Info("Strata tenant router listening", "address", listener.Addr(), "configured_tenants", len(config.Tenants))
	return serve(ctx, server, listener, 10*time.Second)
}
