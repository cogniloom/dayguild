package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestProviders(t *testing.T) {
	const role = "Write a report with all required sections."
	const input = "  Keep\nthis input intact.\n"
	for _, kind := range []string{"http", "openai"} {
		t.Run(kind, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer secret" {
					t.Error("missing token")
				}
				var payload struct {
					Instructions, Input string
					Messages            []struct{ Role, Content string }
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Error(err)
					return
				}
				want := outputDefault + "\n" + role
				if kind == "http" {
					if payload.Input != input || payload.Instructions != want {
						t.Error("changed input or missing output guidance")
					}
					w.Write([]byte(`{"output":"done","costMicros":12}`))
				} else {
					m := payload.Messages
					if len(m) != 2 || m[0].Role != "system" || m[0].Content != want || m[1].Role != "user" || m[1].Content != input {
						t.Error("changed messages or missing output guidance")
					}
					w.Write([]byte(`{"choices":[{"message":{"content":"done"},"finish_reason":"stop"}]}`))
				}
			}))
			defer s.Close()
			got, err := Execute(context.Background(), Config{Kind: kind, Endpoint: s.URL, Model: "fake", Token: "secret"}, Request{Instructions: role, Input: input})
			if err != nil || got.Output != "done" {
				t.Fatalf("%+v %v", got, err)
			}
			if kind == "openai" && got.CostMicros != -1 {
				t.Fatal("cost must be unknown")
			}
		})
	}
}
func TestRejectedResponses(t *testing.T) {
	for _, body := range []string{`{`, `{"handle":"pending"}`, strings.Repeat("x", maxBody+1)} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
		_, err := Execute(context.Background(), Config{Kind: "http", Endpoint: s.URL}, Request{})
		s.Close()
		if err == nil {
			t.Fatal("accepted invalid result")
		}
	}
}
func TestEndpointAndCancellation(t *testing.T) {
	for _, endpoint := range []string{"http://example.com", "https://127.0.0.1@evil.invalid", "ftp://localhost"} {
		if _, err := Execute(context.Background(), Config{Kind: "http", Endpoint: endpoint}, Request{}); err == nil {
			t.Fatal(endpoint)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("cancelled request dispatched") }))
	defer s.Close()
	if _, err := Execute(ctx, Config{Kind: "http", Endpoint: s.URL}, Request{}); err == nil {
		t.Fatal("accepted cancellation")
	}
}

func TestHTTPAsyncPoll(t *testing.T) {
	var polls atomic.Int32
	var progress []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if r.URL.Path != "/execute" || r.Header.Get("Authorization") != "Bearer secret" {
			t.Error("endpoint/auth changed")
		}
		if body["action"] == "poll" {
			if body["instructions"] != nil || body["input"] != nil {
				t.Error("poll resent agent context")
			}
			if body["handle"] != "opaque: /?x" || body["runId"] != "run" {
				t.Error("lost correlation")
			}
			if polls.Add(1) == 2 {
				w.Write([]byte(`{"output":"done"}`))
				return
			}
			w.WriteHeader(202)
			w.Write([]byte(`{"handle":"opaque: /?x","progress":"working"}`))
			return
		}
		if body["instructions"] != outputDefault {
			t.Error("missing output guidance for an empty role")
		}
		w.WriteHeader(202)
		w.Write([]byte(`{"handle":"opaque: /?x","progress":"accepted"}`))
	}))
	defer s.Close()
	result, err := Execute(context.Background(), Config{Kind: "http", Endpoint: s.URL + "/execute", Token: "secret"}, Request{RunID: "run", Progress: func(v string) error { progress = append(progress, v); return nil }})
	if err != nil || result.Output != "done" || result.CostMicros != -1 || polls.Load() != 2 || len(progress) != 2 {
		t.Fatal(result, err, polls.Load(), progress)
	}
}
func TestHTTPAsyncCancellationAndFence(t *testing.T) {
	for _, fence := range []bool{false, true} {
		t.Run(fmt.Sprint(fence), func(t *testing.T) {
			var cancelled atomic.Int32
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				json.NewDecoder(r.Body).Decode(&body)
				if body["action"] == "cancel" {
					cancelled.Add(1)
					w.Write([]byte(`{}`))
					return
				}
				w.WriteHeader(202)
				w.Write([]byte(`{"handle":"opaque","cancelSupported":true}`))
			}))
			defer s.Close()
			_, err := Execute(ctx, Config{Kind: "http", Endpoint: s.URL}, Request{Progress: func(string) error {
				if fence {
					return errors.New("fenced")
				}
				cancel()
				return nil
			}})
			if err == nil || cancelled.Load() != 1 {
				t.Fatal(err, cancelled.Load())
			}
		})
	}
}
func TestHTTPAsyncRejectsURLsAndBounds(t *testing.T) {
	for _, body := range []string{`{"handle":"h","pollUrl":"http://invalid/"}`, `{"handle":"h","progress":` + strconv.Quote(strings.Repeat("x", 4097)) + `}`, `{"handle":` + strconv.Quote(strings.Repeat("x", 1025)) + `}`, `{"output":"done","handle":"h"}`} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(202); w.Write([]byte(body)) }))
		_, err := Execute(context.Background(), Config{Kind: "http", Endpoint: s.URL}, Request{})
		s.Close()
		if err == nil {
			t.Fatal("accepted invalid async body")
		}
	}
	var reached atomic.Int32
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached.Add(1) }))
	defer dest.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, dest.URL, 307) }))
	defer source.Close()
	if _, err := Execute(context.Background(), Config{Kind: "http", Endpoint: source.URL}, Request{}); err == nil || reached.Load() != 0 {
		t.Fatal("followed redirect", err)
	}
}
func TestHTTPAsyncDeadline(t *testing.T) {
	var requests atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(202)
		w.Write([]byte(`{"handle":"opaque"}`))
	}))
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := Execute(ctx, Config{Kind: "http", Endpoint: s.URL}, Request{})
	if err == nil || requests.Load() != 1 {
		t.Fatal(err, requests.Load())
	}
}
