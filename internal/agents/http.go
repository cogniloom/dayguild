package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"
)

// Generic protocol v1 retains immediate POST
// {version,runId,attemptId,instructions,input,model} -> 200 {output,costMicros?}.
// An optional 202 {handle,progress?,cancelSupported?} starts async execution.
// Strata POSTs {version:1,action:"poll",runId,attemptId,handle} to the SAME
// configured endpoint every second. A poll returns 202 with the same handle,
// or 200 with a final result. No provider supplied URLs or redirects are used.
// Handles are opaque <=1024 bytes. Progress is <=4096 bytes. At most 120 polls
// occur and the caller deadline (default 60 seconds) bounds the entire exchange.
// If advertised, cancellation POSTs the same envelope with action:"cancel",
// bounded to two seconds. Cancellation is best effort; callers retain uncertain
// outcomes when external effects cannot be reconciled. Attempt IDs do not imply
// provider idempotency. No shell or returned tool commands are executed.
func executeHTTP(ctx context.Context, cfg Config, req Request) (Result, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
	}
	payload := map[string]any{"version": 1, "runId": req.RunID, "attemptId": req.AttemptID, "instructions": req.Instructions, "input": req.Input, "model": cfg.Model}
	var raw json.RawMessage
	status, err := postStatus(ctx, cfg, payload, &raw)
	if err != nil {
		return Result{}, err
	}
	handle := ""
	cancelSupported := false
	cancelRemote := func() {
		if handle == "" || !cancelSupported {
			return
		}
		cancelCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		var ignored json.RawMessage
		_, _ = postStatus(cancelCtx, cfg, map[string]any{"version": 1, "action": "cancel", "runId": req.RunID, "attemptId": req.AttemptID, "handle": handle}, &ignored)
	}
	for polls := 0; ; polls++ {
		if ctx.Err() != nil {
			cancelRemote()
			return Result{}, ctx.Err()
		}
		var response struct {
			Output          *string `json:"output"`
			CostMicros      *int64  `json:"costMicros"`
			Handle          string  `json:"handle"`
			Progress        string  `json:"progress"`
			CancelSupported bool    `json:"cancelSupported"`
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&response); err != nil {
			cancelRemote()
			return Result{}, errors.New("invalid generic provider response")
		}
		if status == 200 {
			if response.Output == nil || response.Handle != "" {
				cancelRemote()
				return Result{}, errors.New("provider result output required")
			}
			cost := int64(-1)
			if response.CostMicros != nil {
				cost = *response.CostMicros
				if cost < 0 {
					return Result{}, errors.New("invalid provider cost")
				}
			}
			return Result{Output: *response.Output, CostMicros: cost}, nil
		}
		if status != 202 || response.Output != nil || response.CostMicros != nil || response.Handle == "" || len(response.Handle) > 1024 || len(response.Progress) > 4096 || (handle != "" && handle != response.Handle) {
			cancelRemote()
			return Result{}, errors.New("invalid asynchronous provider response")
		}
		handle = response.Handle
		cancelSupported = cancelSupported || response.CancelSupported
		if req.Progress != nil {
			if err := req.Progress(response.Progress); err != nil {
				cancelRemote()
				return Result{}, err
			}
		}
		if polls >= 120 {
			cancelRemote()
			return Result{}, errors.New("provider polling limit exceeded")
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			cancelRemote()
			return Result{}, ctx.Err()
		case <-timer.C:
		}
		raw = nil
		status, err = postStatus(ctx, cfg, map[string]any{"version": 1, "action": "poll", "runId": req.RunID, "attemptId": req.AttemptID, "handle": handle}, &raw)
		if err != nil {
			cancelRemote()
			return Result{}, err
		}
	}
}
