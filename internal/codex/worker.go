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
	"strconv"
	"strings"
	"time"
)

type Worker struct {
	checkoutProofs   string                     // refreshed only while idle, never persisted
	checkoutReceipts map[string]reviewInventory // revalidate packets at turn start and completion
	// Native Connect selects the matching local account. An API request
	// can never set a home directory or enroll a hosted runner.
	UseCodexProfile                          bool
	BundledCodexVersion                      string
	profileHome                              string
	RuntimeReady                             func() bool
	uid                                      uint32
	Execution                                Execution
	Project                                  Project
	URL, Token, Mode, Key, State, Executable string
	installationID                           string
	managed                                  map[string]string // project ID to locally verified source ID
	catalogReady                             bool
	client                                   *http.Client
}

var stateErr = errors.New("Use a new private state directory for each worker pairing")
var ErrRevoked = errors.New("Pairing rejected. Reconnect in Dayguild")
var errLease = errors.New("Worker lease lost")
var errGateway = errors.New("Dayguild gateway unavailable")

// One-shot requests use the same paired origin and redirect policy as the
// service without acquiring its lock or creating an installation.
func (w *Worker) prepareGateway() error {
	u, err := url.Parse(w.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Path != "" && u.Path != "/" || w.Token == "" || w.Mode != "byos" && w.Mode != "byok" || w.Mode == "byos" && w.Key != "" || !filepath.IsAbs(w.State) {
		return errors.New("Invalid worker configuration")
	}
	w.URL = strings.TrimSuffix(w.URL, "/")
	w.client = &http.Client{Timeout: 40 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return nil
}

func (w *Worker) prepare() (*os.File, error) {
	if err := w.ValidateExecution(); err != nil {
		return nil, err
	}
	if w.Project != (Project{}) && (w.Mode != "byos" || w.Project.validate() != nil) {
		return nil, errProject
	}
	if err := w.prepareGateway(); err != nil {
		return nil, err
	}
	var err error
	w.Executable, err = resolveExecutable(w.Executable)
	if err != nil {
		return nil, err
	}
	fingerprint := fmt.Sprintf("%x", sha256.Sum256([]byte(w.URL+"\n"+w.Mode+"\n"+w.Token)))
	lock, err := lockState(w.State, fingerprint)
	if err != nil {
		return nil, err
	}
	if w.Mode == "byos" {
		w.installationID, err = ensureInstallationID(w.State)
		if err != nil {
			lock.Close()
			return nil, err
		}
	}
	return lock, nil
}

func (w *Worker) workerRequest(ctx context.Context, path string, v any) (*http.Response, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return nil, errGateway
	}
	route := "/guild/worker/" + path
	if path == "host/claim" {
		route = "/guild/host/claim"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.URL+route, bytes.NewReader(body))
	if err != nil {
		return nil, errGateway
	}
	req.Header.Set("Authorization", "Bearer "+w.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	if path == "claim" || path == "host/claim" {
		req.Header.Set("X-Dayguild-Chat-MCP", "1")
		req.Header.Set("X-Dayguild-Agent-MCP", "1")
	}
	if path == "results" {
		req.Header.Set("X-Dayguild-Installation", w.installationID)
	}
	if path == "claim" {
		req.Header.Set("Prefer", "wait=25")
	}
	if path == "claim" || path == "workspaces" || path == "evidence" || path == "supply" {
		if w.Mode == "byos" && w.installationID != "" {
			req.Header.Set("X-Dayguild-Installation", w.installationID)
			req.Header.Set("X-Dayguild-Connect-Version", ConnectVersion())
			if w.BundledCodexVersion != "" {
				req.Header.Set("X-Dayguild-Codex-Version", w.BundledCodexVersion)
			}
			req.Header.Set("X-Dayguild-Platform", ConnectPlatform)
		}
	}
	if path == "claim" || path == "workspaces" {
		if path == "workspaces" || w.catalogReady {
			req.Header.Set("X-Dayguild-Workspaces", "1")
			if w.Execution.Isolated {
				req.Header.Set("X-Dayguild-Isolation", "1")
			}
		}
		if w.Mode == "byos" && w.Execution.Mode == "auto_review" {
			// Older gateways reject unknown JSON fields. They can safely
			// ignore these headers and continue issuing one lease at a time.
			req.Header.Set("X-Dayguild-Parallelism", strconv.Itoa(w.parallelism()))
			if w.autonomous() {
				req.Header.Set("X-Dayguild-Autonomy", "1")
				if mode := w.recoveryMode(); mode != "" {
					req.Header.Set("X-Dayguild-Recovery", mode)
					if mode == "ready" && w.Execution.Isolated && w.installationID != "" {
						if path == "workspaces" {
							req.Header.Set("X-Dayguild-Review-Candidates", "1")
							req.Header.Set("X-Dayguild-Checkout-Correction", "1")
						} else if w.catalogReady && w.checkoutProofs != "" {
							req.Header.Set("X-Dayguild-Checkout-Proofs", w.checkoutProofs)
							req.Header.Set("X-Dayguild-Checkout-Correction", "1")
						}
					}
				}
			}
		}
	}
	res, err := w.client.Do(req)
	if err != nil {
		return nil, errGateway
	}
	return res, nil
}

func (w *Worker) post(ctx context.Context, path string, v any, j *Job) error {
	res, err := w.workerRequest(ctx, path, v)
	if err != nil {
		return err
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
		if err != nil || len(data) >= 1<<20 || json.Unmarshal(data, j) != nil {
			return errGateway
		}
		if w.offlineCheckoutProfile(*j) != "" && (path != "claim" || !w.checkoutGrant(*j)) {
			return errGateway
		}
		if len(j.ReceiptChecks) > 0 {
			if path != "claim" || j.ID != "" || j.Lease != "" || j.Kind != "" || j.CheckoutDigest != "" {
				return errGateway
			}
			if err := w.reportReceipts(ctx, j.ReceiptChecks); err != nil {
				return errGateway
			}
			return nil
		}
		if j.ID == "" || j.Lease == "" {
			return errGateway
		}
		if j.CheckoutDigest != "" && (path != "claim" || !w.offeredCheckout(*j)) {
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
	// New gateways request an acknowledgement before workspace setup or
	// model execution. A rejected or unconfirmed lease must not start work.
	if j.Kind == "task" && j.AcknowledgePickup && w.event(parent, j, Event{Type: "received"}) != nil {
		return
	}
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
		// turn/start is the point of no return. A worker transport fault
		// is retryable without a native receipt only before that boundary.
		e.RuntimeFailure = j.CheckoutDigest == "" && j.RecoveryEnabled && (errors.Is(err, errServer) || errors.Is(err, errTimeout) || errors.Is(err, errGateway))
	}
	// A transient outage may outlast one event delivery. Resend only the
	// same terminal receipt, under the same lease, never the model turn.
	delivery, end := context.WithTimeout(parent, 32*time.Second)
	defer end()
	for {
		err := w.event(delivery, j, e)
		if err == nil {
			return
		}
		if err != errGateway || delivery.Err() != nil {
			break
		}
		select {
		case <-delivery.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
	log.Print("Could not confirm terminal event. Check lease state before retrying.")
}

func (w *Worker) Serve(ctx context.Context) error {
	return w.ServeReady(ctx, nil)
}

// ServeReady signals the launcher only after validation and exclusive state acquisition.
func (w *Worker) ServeReady(ctx context.Context, ready func() error) error {
	lock, err := w.prepare()
	if err != nil {
		return err
	}
	defer lock.Close()
	if ready != nil {
		if err := ready(); err != nil {
			return err
		}
	}
	if len(w.Execution.Publishers) != 0 {
		queue, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			w.publishResults(queue)
		}()
		defer func() { stop(); <-done }()
	}
	return w.dispatch(ctx, w.parallelism(), w.handle)
}

// Keep a single long poll per pairing. Concurrent work holds the state
// lock until every process exits, including on revocation and shutdown.
func (w *Worker) dispatch(parent context.Context, limit int, handle func(context.Context, Job)) error {
	if w.Mode != "byos" || limit < 1 || limit > MaxParallelism {
		limit = 1
	}
	ctx, cancel := context.WithCancel(parent)
	running := make(map[string]Job, limit)
	done := make(chan string, limit)
	defer func() {
		cancel()
		for len(running) > 0 {
			delete(running, <-done)
		}
	}()
	delay := time.Second
	// A new service session must confirm this installation’s current links.
	w.managed, w.catalogReady = nil, false
	var nextSync time.Time
	for ctx.Err() == nil {
		select {
		case lease := <-done:
			delete(running, lease)
			continue
		default:
		}
		if len(running) == limit {
			select {
			case <-ctx.Done():
				return nil
			case lease := <-done:
				delete(running, lease)
				continue
			}
		}
		if time.Now().After(nextSync) {
			w.syncWorkspaces(ctx, len(running) == 0)
			nextSync = time.Now().Add(20 * time.Second)
		}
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
				// Cancellation may release a server lease before the previous
				// local process has actually exited. Fence its workspace here too.
				if w.waitForWorkspace(ctx, j, running, done) {
					running[j.Lease] = j
					go func() {
						defer func() { done <- j.Lease }()
						handle(ctx, j)
					}()
					continue
				}
				delay = time.Second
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
