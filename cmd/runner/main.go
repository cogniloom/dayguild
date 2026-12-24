package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/cogniloom/dayguild/internal/runner"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
)

func main() {
	if e := run(); e != nil {
		slog.Error("runner stopped", "error", e)
		os.Exit(1)
	}
}
func run() error {
	if os.Geteuid() == 0 && os.Getenv("STRATA_TEST_ALLOW_ROOT") != "true" {
		return fmt.Errorf("refusing to execute jobs as root; run the Compose runner as its non-root user")
	}
	secrets := map[string]string{}
	if path := os.Getenv("STRATA_JOB_SECRETS_FILE"); path != "" {
		b, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		if e = json.Unmarshal(b, &secrets); e != nil {
			return e
		}
	}
	hosts := os.Getenv("STRATA_GIT_ALLOWED_HOSTS")
	if hosts == "" {
		hosts = "github.com,gitlab.com,codeberg.org"
	}
	w, e := runner.New(runner.Config{API: os.Getenv("STRATA_API_URL"), Token: os.Getenv("STRATA_RUNNER_TOKEN"), Name: os.Getenv("STRATA_RUNNER_NAME"), WorkDir: os.Getenv("STRATA_WORK_DIR"), AllowedHosts: strings.Split(hosts, ","), Secrets: secrets})
	if e != nil {
		return e
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return w.Run(ctx)
}
