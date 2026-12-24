package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"time"
)

// Serve returns when Shutdown starts, not when it finishes. Join the shutdown
// goroutine explicitly so callers do not close dependencies under live handlers.
func serve(ctx context.Context, server *http.Server, listener net.Listener, grace time.Duration) error {
	finished := make(chan struct{})
	shutdownDone := make(chan error, 1)
	go func() {
		select {
		case <-ctx.Done():
		case <-finished:
		}
		// Even a listener failure can leave accepted connections active.
		shutdownCtx, cancel := context.WithTimeout(context.Background(), grace)
		defer cancel()
		err := server.Shutdown(shutdownCtx)
		if err != nil {
			err = errors.Join(err, server.Close())
		}
		shutdownDone <- err
	}()
	err := server.Serve(listener)
	close(finished)
	shutdownErr := <-shutdownDone
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return errors.Join(err, shutdownErr)
}

// Never leave a failed, partially written backup looking like a valid archive.
// O_EXCL preserves an existing destination; only this invocation's file is removed.
func writeSnapshot(path string, write func(io.Writer) error) (err error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, file.Close())
		if err != nil {
			_ = os.Remove(path)
		}
	}()
	if err = write(file); err != nil {
		return err
	}
	return file.Sync()
}
