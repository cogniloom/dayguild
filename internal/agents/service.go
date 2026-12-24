package agents

import (
	"context"
	"github.com/cogniloom/dayguild/internal/core"
	"log/slog"
	"sync"
	"time"
)

// Backend keeps claims and completions durable and fenced in the tenant store.
type Backend interface {
	RecoverAgentRuns() error
	ClaimAgentRun() (*core.AgentRunDispatch, error)
	CompleteAgentRun(string, string, int64, string, int64, error) error
}

// ProgressBackend optionally persists fenced untrusted progress and checks
// cancellation/revocation before each asynchronous poll.
type ProgressBackend interface {
	ReportAgentProgress(string, string, int64, string) error
}

type Service struct {
	Backend  Backend
	Schedule func(time.Time) error
	Interval time.Duration
	mu       sync.Mutex
	cancel   context.CancelFunc
	done     chan struct{}
}

// Start starts one bounded worker; repeated calls while running are harmless.
func (s *Service) Start(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		return
	}
	ctx, s.cancel = context.WithCancel(ctx)
	s.done = make(chan struct{})
	go func() { defer close(s.done); s.Run(ctx) }()
}
func (s *Service) Stop() {
	s.mu.Lock()
	if s.cancel == nil {
		s.mu.Unlock()
		return
	}
	s.cancel()
	done := s.done
	s.mu.Unlock()
	<-done
	s.mu.Lock()
	s.cancel = nil
	s.mu.Unlock()
}

// Run never redispatches an uncertain attempt. Core owns authorization and fencing.
func (s *Service) Run(ctx context.Context) {
	if s.Backend == nil {
		return
	}
	if err := s.Backend.RecoverAgentRuns(); err != nil {
		slog.Error("agent recovery blocked")
		return
	}
	interval := s.Interval
	if interval <= 0 {
		interval = time.Second
	}
	timer := time.NewTicker(interval)
	defer timer.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		if s.Schedule != nil {
			if err := s.Schedule(time.Now().UTC()); err != nil {
				slog.Error("skill scheduling failed")
			}
		}
		dispatch, err := s.Backend.ClaimAgentRun()
		if err != nil {
			slog.Error("agent claim failed")
		}
		if err == nil && dispatch != nil {
			callCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
			if !dispatch.Deadline.IsZero() {
				cancel()
				callCtx, cancel = context.WithDeadline(ctx, dispatch.Deadline)
			}
			req := Request{RunID: dispatch.RunID, AttemptID: dispatch.AttemptID, Instructions: dispatch.Instructions, Input: dispatch.Input}
			if progress, ok := s.Backend.(ProgressBackend); ok {
				req.Progress = func(message string) error {
					return progress.ReportAgentProgress(dispatch.RunID, dispatch.AttemptID, dispatch.Generation, message)
				}
			}
			result, executionErr := Execute(callCtx, Config{Kind: dispatch.Kind, Endpoint: dispatch.Endpoint, Model: dispatch.Model, Token: dispatch.Token}, req)
			cancel()
			if executionErr != nil {
				result.CostMicros = -1
			}
			if err := s.Backend.CompleteAgentRun(dispatch.RunID, dispatch.AttemptID, dispatch.Generation, result.Output, result.CostMicros, executionErr); err != nil {
				slog.Error("agent completion persistence failed")
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}
