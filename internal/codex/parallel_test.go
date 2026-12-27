package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParallelWorkerCapacityAndRevocation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	w := Worker{Mode: "byos", URL: "https://example.test", Token: "personal", Execution: Execution{Mode: "auto_review", Parallel: 2, Autonomy: true}}
	var claims, active atomic.Int32
	firstPair := make(chan Job, 2)
	release := make(chan struct{}, 1)
	w.client = &http.Client{Transport: mockHTTP(func(r *http.Request) (*http.Response, error) {
		var body map[string]any
		if r.URL.Path != "/guild/worker/claim" || r.Header.Get("X-Dayguild-Parallelism") != "2" || r.Header.Get("X-Dayguild-Autonomy") != "1" || r.Header.Get("Prefer") != "wait=25" || json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 1 || body["mode"] != "byos" {
			t.Error("unexpected claim headers or body")
		}
		n := claims.Add(1)
		code := 200
		if n > 2 {
			code = 403
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(fmt.Sprintf(`{"id":"job-%d","kind":"task","projectId":"project-%d","lease":"lease-%d"}`, n, n, n)))}, nil
	})}
	result := make(chan error, 1)
	go func() {
		result <- w.dispatch(ctx, w.parallelism(), func(ctx context.Context, j Job) {
			active.Add(1)
			defer active.Add(-1)
			firstPair <- j
			select {
			case <-ctx.Done():
			case <-release:
			}
		})
	}()
	for range 2 {
		select {
		case <-firstPair:
		case <-ctx.Done():
			t.Fatal("two distinct tasks were not launched together")
		}
	}
	if claims.Load() != 2 || active.Load() != 2 {
		t.Fatal("exceeded capacity or not concurrent")
	}
	release <- struct{}{}
	select {
	case err := <-result:
		if !errors.Is(err, ErrRevoked) || active.Load() != 0 || claims.Load() != 3 {
			t.Fatalf("did not stop active tasks on revocation: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("worker never joined active tasks")
	}
}

func TestParallelWorkerWaitsForPreviousProcess(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	w := Worker{Mode: "byos", URL: "https://example.test", Token: "personal", Execution: Execution{Mode: "auto_review", Parallel: 2}}
	running := map[string]Job{"one": {ID: "first", Lease: "one", ProjectID: "A", Kind: "task", ThreadID: "t"}}
	next := Job{ID: "next", Lease: "two", ProjectID: "A", Kind: "task"}
	for _, j := range []Job{next, {ID: "other", Kind: "chat", ThreadID: "t"}, {ID: "first", Kind: "task", ProjectID: "B"}, {Kind: "disconnect"}, {Kind: "task"}} {
		if j.CanOverlap(running["one"]) {
			t.Fatal("unsafe overlap")
		}
	}
	var checked atomic.Bool
	w.client = &http.Client{Transport: mockHTTP(func(r *http.Request) (*http.Response, error) {
		var event Event
		if r.URL.Path != "/guild/worker/event" || json.NewDecoder(r.Body).Decode(&event) != nil || event.Type != "heartbeat" || event.ID != "next" || event.Lease != "two" {
			t.Error("pending lease not rechecked")
		}
		checked.Store(true)
		return &http.Response{StatusCode: 409, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	done := make(chan string, 1)
	done <- "one"
	if w.waitForWorkspace(ctx, next, running, done) || !checked.Load() || len(running) != 0 {
		t.Fatal("job cancelled during handover was started")
	}
}

func TestParallelWorkerOnlyAdvertisesExecutionWhenEnabled(t *testing.T) {
	for _, tc := range []struct {
		mode      string
		execution Execution
		want      string
	}{{"byos", Execution{}, ""}, {"byos", Execution{Mode: "auto_review"}, "1"}, {"byok", Execution{Mode: "auto_review", Parallel: 3, Autonomy: true}, ""}} {
		w := Worker{Mode: tc.mode, Execution: tc.execution, URL: "https://example.test", Token: "personal"}
		w.client = &http.Client{Transport: mockHTTP(func(r *http.Request) (*http.Response, error) {
			if r.Header.Get("X-Dayguild-Parallelism") != tc.want || r.Header.Get("X-Dayguild-Autonomy") != "" {
				t.Errorf("unexpected execution advertisement for %v %v", tc.mode, tc.execution.Mode)
			}
			return &http.Response{StatusCode: 204, Body: io.NopCloser(strings.NewReader(""))}, nil
		})}
		if err := w.post(context.Background(), "claim", object{"mode": tc.mode}, &Job{}); err != nil {
			t.Fatal(err)
		}
	}
}
