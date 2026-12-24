//go:build !windows

package codex

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"testing"
)

func TestHostedNetwork(t *testing.T) {
	for _, url := range []string{"http://example.org", "https://localhost", "https://127.0.0.1", "https://10.2.3.4", "https://169.254.169.254", "https://example.org:8080", "https://[::1]", "https://a@example.org"} {
		if _, err := hostClient(url); err == nil {
			t.Fatalf("accepted %q", url)
		}
	}
	for _, ip := range []string{"::ffff:127.0.0.1", "::1", "fc00::1", "169.254.169.254", "100.64.0.1"} {
		if external(netip.MustParseAddr(ip)) {
			t.Fatalf("accepted %q", ip)
		}
	}
	if _, err := hostClient("https://app.dayguild.com"); err != nil {
		t.Fatal(err)
	}
}

func TestHostedClaims(t *testing.T) {
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var events []Event
	client := &http.Client{Transport: mockHTTP(func(r *http.Request) (*http.Response, error) {
		body := ""
		switch r.URL.Path {
		case "/guild/host/claim":
			if r.Header.Get("Authorization") != "Bearer host" {
				t.Error("wrong host credential")
			}
			body = `{"mode":"byok","workerToken":"user","id":"id","lease":"lease","apiKey":"fake-key","kind":"chat","prompt":"test"}`
		case "/guild/worker/event":
			if r.Header.Get("Authorization") != "Bearer user" {
				t.Error("wrong worker credential")
			}
			data, _ := io.ReadAll(r.Body)
			var e Event
			if json.Unmarshal(data, &e) != nil || strings.Contains(string(data), "fake-key") {
				t.Error("invalid event")
			}
			events = append(events, e)
		default:
			t.Error("wrong route")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	w := Worker{Token: "host", URL: "https://example.org", client: client, Executable: exe}
	var j Job
	ctx := context.Background()
	if err := w.post(ctx, "host/claim", object{}, &j); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Job){
		func(j *Job) { j.Mode = "byos" }, func(j *Job) { j.APIKey = "" }, func(j *Job) { j.WorkerToken = "host" }, func(j *Job) { j.ThreadID = "other" }, func(j *Job) { j.WorkerToken = "" },
	} {
		bad := j
		change(&bad)
		if w.hostJob(ctx, bad, dir, 0) != errClaim {
			t.Fatal("unsafe hosted job accepted")
		}
	}
	if err := w.hostJob(ctx, j, dir, 0); err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 || events[2].Type != "result" || events[2].Text != "Hello" {
		t.Fatal("hosted mock failed", events)
	}
	if data, err := os.ReadDir(dir); err != nil || len(data) > 0 {
		t.Fatal("sandbox not cleaned up")
	}
	events = nil
	j.Kind = "disconnect"
	j.APIKey = ""
	if err := w.hostJob(ctx, j, dir, 0); err != nil || len(events) != 1 || events[0].Connected {
		t.Fatal("disconnect", err)
	}
}
