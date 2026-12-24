package agents

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/cogniloom/dayguild/internal/core"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

type idleBackend struct {
	recoveries atomic.Int32
	claims     atomic.Int32
	fail       bool
}

func (b *idleBackend) RecoverAgentRuns() error {
	b.recoveries.Add(1)
	if b.fail {
		return errors.New("blocked")
	}
	return nil
}
func (b *idleBackend) ClaimAgentRun() (*core.AgentRunDispatch, error) {
	b.claims.Add(1)
	return nil, nil
}
func (*idleBackend) CompleteAgentRun(string, string, int64, string, int64, error) error { return nil }
func TestServiceLifecycle(t *testing.T) {
	b := &idleBackend{}
	s := &Service{Backend: b, Interval: time.Millisecond}
	s.Start(context.Background())
	s.Start(context.Background())
	deadline := time.Now().Add(time.Second)
	for b.claims.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	s.Stop()
	if b.recoveries.Load() != 1 || b.claims.Load() == 0 {
		t.Fatalf("recoveries=%d claims=%d", b.recoveries.Load(), b.claims.Load())
	}
}
func TestRecoveryFailureBlocksDispatch(t *testing.T) {
	b := &idleBackend{fail: true}
	(&Service{Backend: b}).Run(context.Background())
	if b.claims.Load() != 0 {
		t.Fatal("claimed after recovery failed")
	}
}

type progressBackend struct {
	endpoint  string
	claims    atomic.Int32
	progress  atomic.Int32
	completed chan error
}

func (*progressBackend) RecoverAgentRuns() error { return nil }
func (b *progressBackend) ClaimAgentRun() (*core.AgentRunDispatch, error) {
	if b.claims.Add(1) != 1 {
		return nil, nil
	}
	return &core.AgentRunDispatch{RunID: "run", AttemptID: "attempt", Generation: 7, Kind: "http", Endpoint: b.endpoint, Deadline: time.Now().Add(time.Second)}, nil
}
func (b *progressBackend) ReportAgentProgress(run, attempt string, generation int64, message string) error {
	if run != "run" || attempt != "attempt" || generation != 7 || message != "running" {
		return errors.New("wrong progress correlation")
	}
	b.progress.Add(1)
	return errors.New("cancel requested")
}
func (b *progressBackend) CompleteAgentRun(_, _ string, _ int64, _ string, cost int64, err error) error {
	if cost != -1 {
		return errors.New("failure cost must be unknown")
	}
	b.completed <- err
	return nil
}
func TestServiceForwardsProgressAndCancellation(t *testing.T) {
	var cancelled atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if body["action"] == "cancel" {
			cancelled.Add(1)
			w.Write([]byte(`{}`))
			return
		}
		w.WriteHeader(202)
		w.Write([]byte(`{"handle":"opaque","progress":"running","cancelSupported":true}`))
	}))
	defer provider.Close()
	b := &progressBackend{endpoint: provider.URL, completed: make(chan error, 1)}
	s := &Service{Backend: b, Interval: time.Millisecond}
	s.Start(context.Background())
	defer s.Stop()
	select {
	case err := <-b.completed:
		if err == nil || b.progress.Load() != 1 || cancelled.Load() != 1 {
			t.Fatal(err, b.progress.Load(), cancelled.Load())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("completion timed out")
	}
}
