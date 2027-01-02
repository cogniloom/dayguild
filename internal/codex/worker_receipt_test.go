package codex

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestPickupRejectedBeforeExecution(t *testing.T) {
	calls := 0
	w := Worker{Mode: "byos", URL: "https://example.org", Token: "personal"}
	w.client = &http.Client{Transport: mockHTTP(func(r *http.Request) (*http.Response, error) {
		calls++
		var e Event
		if err := json.NewDecoder(r.Body).Decode(&e); err != nil || e.Type != "received" || e.ID != "current" || e.Lease != "lease" || r.URL.Path != "/guild/worker/event" {
			t.Fatal("expected assignment receipt before any activity")
		}
		return &http.Response{StatusCode: 409, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	w.handle(context.Background(), Job{Kind: "task", ID: "current", Lease: "lease", AcknowledgePickup: true})
	if calls != 1 {
		t.Fatal("retried stale delivery or continued execution", calls)
	}
}
