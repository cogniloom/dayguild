package codex

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Worker struct {
	uid                                      uint32
	Project                                  Project
	URL, Token, Mode, Key, State, Executable string
	client                                   *http.Client
}

var stateErr = errors.New("Use a new private state directory for each worker pairing")
var ErrRevoked = errors.New("Pairing rejected. Reconnect in Dayguild")
var errLease = errors.New("Worker lease lost")
var errGateway = errors.New("Dayguild gateway unavailable")

func (w *Worker) prepare() (*os.File, error) {
	if w.Project != (Project{}) && (w.Mode != "byos" || w.Project.validate() != nil) {
		return nil, errProject
	}
	u, err := url.Parse(w.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" || w.Token == "" || w.Mode != "byos" && w.Mode != "byok" || w.Mode == "byos" && w.Key != "" || !filepath.IsAbs(w.State) {
		return nil, errors.New("Invalid worker configuration")
	}
	w.URL = strings.TrimSuffix(w.URL, "/")
	w.Executable, err = resolveExecutable(w.Executable)
	if err != nil {
		return nil, err
	}
	fingerprint := fmt.Sprintf("%x", sha256.Sum256([]byte(w.URL+"\n"+w.Mode+"\n"+w.Token)))
	lock, err := lockState(w.State, fingerprint)
	if err != nil {
		return nil, err
	}
	w.client = &http.Client{Timeout: 40 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return lock, nil
}

func (w *Worker) post(ctx context.Context, path string, v any, j *Job) error {
	body, err := json.Marshal(v)
	if err != nil {
		return errGateway
	}
	route := "/guild/worker/" + path
	if path == "host/claim" {
		route = "/guild/host/claim"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.URL+route, bytes.NewReader(body))
	if err != nil {
		return errGateway
	}
	req.Header.Set("Authorization", "Bearer "+w.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	if path == "claim" {
		req.Header.Set("Prefer", "wait=25")
	}
	res, err := w.client.Do(req)
	if err != nil {
		return errGateway
	}
	defer res.Body.Close()
	if res.StatusCode >= 400 && res.StatusCode < 500 && res.StatusCode != 429 {
		return errLease
	}
	if res.StatusCode/100 != 2 {
		return errGateway
	}
	if j != nil && res.StatusCode != 204 {
		data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		if err != nil || len(data) >= 1<<20 || json.Unmarshal(data, j) != nil || j.ID == "" || j.Lease == "" {
			return errGateway
		}
	} else {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	}
	return nil
}

func (w *Worker) event(ctx context.Context, j Job, e Event) error {
	e.Interactive = j.Interactive
	e.LiveSupported = e.Type == "status" && e.Connected
	e.ID = j.ID
	e.Lease = j.Lease
	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	for attempt := 0; attempt < 3; attempt++ {
		call, stop := context.WithTimeout(ctx, 2500*time.Millisecond)
		err := w.post(call, "event", e, nil)
		stop()
		if err != errGateway {
			return err
		}
		select {
		case <-ctx.Done():
			return errGateway
		case <-time.After(time.Duration(attempt+1) * 200 * time.Millisecond):
		}
	}
	return errGateway
}

// Commands flow in the reverse direction over HTTPS. The worker never
// accepts a socket connection. The lease fences both polling and replies.
func (w *Worker) pollControl(ctx context.Context, j Job) (*Control, error) {
	data, _ := json.Marshal(object{"id": j.ID, "lease": j.Lease})
	req, err := http.NewRequestWithContext(ctx, "POST", w.URL+"/guild/worker/live", bytes.NewReader(data))
	if err != nil {
		return nil, errGateway
	}
	req.Header.Set("Authorization", "Bearer "+w.Token)
	req.Header.Set("Content-Type", "application/json")
	r, err := w.client.Do(req)
	if err != nil {
		return nil, nil
	} // Heartbeats decide if a network outage is fatal.
	defer r.Body.Close()
	if r.StatusCode == 204 || r.StatusCode == 429 || r.StatusCode >= 500 {
		return nil, nil
	}
	if r.StatusCode != 200 {
		return nil, errLease
	}
	var c Control
	if json.NewDecoder(io.LimitReader(r.Body, 65536)).Decode(&c) != nil || c.ID == "" {
		return nil, errGateway
	}
	return &c, nil
}
func (w *Worker) handle(parent context.Context, j Job) {
	if j.Interactive && (j.Kind == "task" || j.Kind == "chat") {
		j.Poll = func(ctx context.Context) (*Control, error) { return w.pollControl(ctx, j) }
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Minute)
	defer cancel()
	pulse, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-pulse.Done():
				return
			case <-ticker.C:
				if w.event(pulse, j, Event{Type: "heartbeat"}) != nil {
					if pulse.Err() == nil {
						cancel()
					}
					return
				}
			}
		}
	}()
	send := func(e Event) error { return w.event(ctx, j, e) }
	e := Event{}
	err := w.run(ctx, j, send, &e)
	stop()
	<-done
	if errors.Is(err, errLease) {
		return
	}
	if err != nil {
		e.Type = "error"
		e.Error = err.Error()
	}
	if w.event(parent, j, e) != nil {
		log.Print("Could not confirm terminal event. Check lease state before retrying.")
	}
}

func (w *Worker) Serve(ctx context.Context) error {
	lock, err := w.prepare()
	if err != nil {
		return err
	}
	defer lock.Close()
	delay := time.Second
	for ctx.Err() == nil {
		var j Job
		started := time.Now()
		err := w.post(ctx, "claim", object{"mode": w.Mode}, &j)
		if err == errLease {
			return ErrRevoked
		}
		if err != nil {
			delay = max(time.Second, min(delay*2, 30*time.Second))
			log.Print("Dayguild unavailable. Retrying claim.")
		} else {
			delay = time.Second
			if time.Since(started) > 5*time.Second {
				delay = 0
			}
			if j.ID != "" {
				w.handle(ctx, j)
				continue
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
	}
	return nil
}
