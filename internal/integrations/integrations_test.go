package integrations

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestIntake(t *testing.T) {
	body := []byte(`{"kind":"email","external_id":"m1","recipient":"inbox","sender":"a","title":"Hello"}`)
	key := []byte("12345678901234567890123456789012")
	now := time.Now()
	ts := strconv.FormatInt(now.Unix(), 10)
	sig := IntakeSignature(body, ts, "nonce", key)
	if _, err := VerifyIntake(body, ts, "nonce", sig, [][]byte{key}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyIntake(body, ts, "nonce", sig, [][]byte{key}, now.Add(6*time.Minute)); err == nil {
		t.Fatal("accepted stale signature")
	}
	body[0] = ' '
	if _, err := VerifyIntake(body, ts, "nonce", sig, [][]byte{key}, now); err == nil {
		t.Fatal("accepted tampering")
	}
}
func TestTodoist(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/tasks" || r.Header.Get("Authorization") != "Bearer secret" || r.Header.Get("X-Request-Id") != "durable-id" {
			t.Error("incorrect provider request")
		}
		w.Write([]byte(`{"id":"remote","is_completed":false}`))
	}))
	defer server.Close()
	c := TodoistClient{Token: "secret", BaseURL: server.URL + "/api/v1"}
	task, err := c.Export(context.Background(), "durable-id", TodoistExport{Content: "Selected action"})
	if err != nil || task.ID != "remote" {
		t.Fatalf("%+v %v", task, err)
	}
}
func TestTodoistUncertain(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer server.Close()
	_, err := (TodoistClient{Token: "secret", BaseURL: server.URL}).Export(context.Background(), "id", TodoistExport{Content: "action"})
	if !errors.Is(err, ErrUncertain) {
		t.Fatal(err)
	}
}
