//go:build !windows

package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/cogniloom/dayguild/internal/codex"
)

func main() {
	syscall.Umask(0077)
	path := os.Getenv("DAYGUILD_HOST_TOKEN_FILE")
	info, err := os.Stat(path)
	if err != nil || !privateRuntime(info) || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 16384 {
		log.Fatal("Mount a private host token file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		log.Fatal("Cannot read host token")
	}
	slots := 1
	if value := os.Getenv("DAYGUILD_HOST_SLOTS"); value != "" {
		slots, _ = strconv.Atoi(value)
	}
	h := codex.Host{URL: os.Getenv("DAYGUILD_URL"), Token: strings.TrimSpace(string(data)), Slots: slots}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := h.Serve(ctx); err != nil {
		log.Fatal(err)
	}
}
