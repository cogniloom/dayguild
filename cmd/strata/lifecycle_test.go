package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func localListener(t *testing.T) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener
}

func TestShutdownWaitsForActiveRequest(t *testing.T) {
	listener := localListener(t)
	started, release := make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		_, _ = io.WriteString(w, "completed")
	})}
	defer server.Close()
	served := make(chan error, 1)
	go func() { served <- serve(ctx, server, listener, 2*time.Second) }()
	response := make(chan error, 1)
	go func() {
		client := &http.Client{Timeout: 3 * time.Second}
		res, err := client.Get("http://" + listener.Addr().String())
		if err == nil {
			defer res.Body.Close()
			var raw []byte
			raw, err = io.ReadAll(res.Body)
			if err == nil && string(raw) != "completed" {
				err = errors.New("request was not drained")
			}
		}
		response <- err
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("request did not start")
	}
	cancel()
	select {
	case err := <-served:
		close(release)
		t.Fatalf("returned before active request finished: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	if err := <-response; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown did not complete")
	}
}

func TestServePropagatesListenerFailure(t *testing.T) {
	listener := localListener(t)
	_ = listener.Close()
	if err := serve(context.Background(), &http.Server{}, listener, time.Second); err == nil {
		t.Fatal("closed listener failure was hidden")
	}
}

func TestServeAcceptsAlreadyCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := serve(ctx, &http.Server{}, localListener(t), time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotFileCleanupAndNoOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "backup.tar")
	failure := errors.New("snapshot failed")
	err := writeSnapshot(path, func(w io.Writer) error {
		_, _ = io.WriteString(w, "partial")
		return failure
	})
	if !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("partial archive survived", err)
	}
	if err := writeSnapshot(path, func(w io.Writer) error {
		_, err := io.Copy(w, strings.NewReader("complete"))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("backup permissions", info, err)
	}
	called := false
	err = writeSnapshot(path, func(io.Writer) error { called = true; return nil })
	if err == nil || called {
		t.Fatal("existing archive overwritten")
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "complete" {
		t.Fatal("existing archive changed", string(b), err)
	}
}

func TestShutdownTimeoutIsReportedAndConnectionClosed(t *testing.T) {
	listener := localListener(t)
	started, release, handlerDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer func() { close(release); <-handlerDone }()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		defer close(handlerDone)
		close(started)
		<-release
		_, _ = io.WriteString(w, "late")
	})}
	defer server.Close()
	served := make(chan error, 1)
	go func() { served <- serve(ctx, server, listener, 25*time.Millisecond) }()
	requestDone := make(chan error, 1)
	go func() {
		client := &http.Client{Timeout: 2 * time.Second}
		res, err := client.Get("http://" + listener.Addr().String())
		if res != nil {
			res.Body.Close()
		}
		requestDone <- err
	}()
	<-started
	cancel()
	if err := <-served; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown timeout hidden: %v", err)
	}
	if err := <-requestDone; err == nil {
		t.Fatal("timed-out connection was not closed")
	}
}
