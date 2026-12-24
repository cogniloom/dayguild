package githubapp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/githubapp"
	"github.com/cogniloom/dayguild/internal/httpapi"
	"github.com/cogniloom/dayguild/web"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// This opt-in server is compiled only by `go test -c`; never by cmd/strata.
func TestGitHubBrowserServer(t *testing.T) {
	if os.Getenv("STRATA_GITHUB_BROWSER") != "1" {
		t.Skip("opt-in browser harness")
	}
	dir := os.Getenv("STRATA_TEST_DIR")
	if dir == "" {
		t.Fatal("isolated test directory required")
	}
	port := os.Getenv("STRATA_TEST_PORT")
	if port == "" {
		port = "9311"
	}
	st, e := core.NewStore(filepath.Join(dir, "core.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer st.Close()
	svc := &core.Service{Store: st}
	if e = svc.EnsureAdmin("admin@example.test", "Test administrator", githubapp.TestPassword); e != nil {
		t.Fatal(e)
	}
	if e = svc.SeedDemo(); e != nil {
		t.Fatal(e)
	}
	gh, _ := githubapp.NewTestService(t, svc, dir)
	pub, e := fs.Sub(web.Assets, "public")
	if e != nil {
		t.Fatal(e)
	}
	server, e := httpapi.New(svc, httpapi.Config{PublicURL: "http://localhost:" + port, RunnerToken: "test-runner-token-not-real-00000000000000", Assets: pub, GitHub: gh})
	if e != nil {
		t.Fatal(e)
	}
	p := core.Principal{ID: "admin", Name: "Test administrator", Role: "admin"}
	// Tests create their own local users and token; no shared or deployed accounts.
	v, e := svc.AuthCommand(p, "tokens.create", json.RawMessage(`{"name":"browser assertions","scope":"admin","days":1}`))
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(dir, "token"), []byte(v.(map[string]any)["secret"].(string)), 0600); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	// The real worker executes API requests through the contract fixture transport.
	go gh.Run(ctx)
	listener, e := net.Listen("tcp", "127.0.0.1:"+port)
	if e != nil {
		t.Fatal(e)
	}
	httpServer := &http.Server{Handler: server.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		_ = httpServer.Shutdown(shutdown)
	}()
	fmt.Println("GITHUB_BROWSER_READY")
	if e = httpServer.Serve(listener); e != nil && e != http.ErrServerClosed {
		t.Fatal(e)
	}
}
