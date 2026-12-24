package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"strings"

	"github.com/cogniloom/dayguild/internal/codex"
)

func secret(path string) string {
	data, err := os.ReadFile(path)
	if err != nil || len(data) > 16384 || strings.TrimSpace(string(data)) == "" {
		log.Fatal("Missing or invalid worker secret file")
	}
	return strings.TrimSpace(string(data))
}

func configured() codex.Worker {
	if os.Getenv("DAYGUILD_CONSENT") != "yes" {
		log.Fatal("Set DAYGUILD_CONSENT=yes only after reviewing the data and background usage policy")
	}
	w := codex.Worker{URL: os.Getenv("DAYGUILD_URL"), Token: secret(os.Getenv("DAYGUILD_TOKEN_FILE")), State: os.Getenv("DAYGUILD_STATE"), Mode: os.Getenv("DAYGUILD_MODE")}

	if path := os.Getenv("DAYGUILD_KEY_FILE"); path != "" {
		w.Key = secret(path)
	}
	return w
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), workerSignals()...)
	exit := launch(ctx, os.Args[1:])
	stop()
	os.Exit(exit)
}
