// Package runner executes administrator-trusted pipelines in a separate process.
// The runner container is a trust boundary from the web app, not a sandbox for
// hostile repositories. In particular, do not attach production credentials to
// a runner that accepts untrusted code.
package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Config struct {
	API, Token, Name, WorkDir string
	AllowedHosts              []string
	Secrets                   map[string]string
	Poll                      time.Duration
	ApprovalTimeout           time.Duration
}

var secretName = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

type Worker struct {
	config Config
	client *http.Client
}

func New(c Config) (*Worker, error) {
	u, e := url.Parse(c.API)
	if e != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("runner API must be an absolute http(s) URL")
	}
	if len(c.Token) < 32 {
		return nil, errors.New("runner token must be at least 32 characters")
	}
	if c.Name == "" {
		c.Name = "compose-runner"
	}
	if c.WorkDir == "" {
		c.WorkDir = "/work"
	}
	if c.ApprovalTimeout == 0 {
		c.ApprovalTimeout = time.Hour
	}
	if c.Poll == 0 {
		c.Poll = 2 * time.Second
	}
	if e = os.MkdirAll(c.WorkDir, 0700); e != nil {
		return nil, e
	}
	reserved := map[string]bool{"PATH": true, "HOME": true, "PWD": true, "LD_PRELOAD": true, "LD_LIBRARY_PATH": true, "BASH_ENV": true, "ENV": true, "SHELLOPTS": true, "GIT_CONFIG": true, "GIT_CONFIG_GLOBAL": true, "GIT_CONFIG_SYSTEM": true}
	for k := range c.Secrets {
		if !secretName.MatchString(k) || reserved[k] || strings.HasPrefix(k, "STRATA_") {
			return nil, fmt.Errorf("job secret name is reserved or invalid: %s", k)
		}
	}
	return &Worker{c, &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("runner API redirects are disabled") }}}, nil
}
func (w *Worker) post(ctx context.Context, p string, data, out any) error {
	b, e := json.Marshal(data)
	if e != nil {
		return e
	}
	req, e := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(w.config.API, "/")+p, bytes.NewReader(b))
	if e != nil {
		return e
	}
	req.Header.Set("Authorization", "Bearer "+w.config.Token)
	req.Header.Set("Content-Type", "application/json")
	res, e := w.client.Do(req)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		v, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		return fmt.Errorf("runner API %d: %s", res.StatusCode, v)
	}
	if out != nil {
		return json.NewDecoder(io.LimitReader(res.Body, 3<<20)).Decode(out)
	}
	return nil
}
func (w *Worker) Run(ctx context.Context) error {
	for {
		if ctx.Err() != nil {
			return nil
		}
		var claim *core.Claim
		if e := w.post(ctx, "/api/runner/claim", map[string]string{"worker": w.config.Name}, &claim); e != nil {
			if ctx.Err() != nil {
				return nil
			}
			slog.Warn("runner claim failed", "error", e)
		} else if claim != nil && claim.Run != nil {
			w.execute(ctx, claim)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(w.config.Poll):
		}
	}
}
func (w *Worker) CheckoutAllowed(repository string) error {
	u, e := url.Parse(repository)
	if e != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" {
		return errors.New("repository must be HTTPS without embedded credentials")
	}
	if u.Port() != "" && u.Port() != "443" {
		return errors.New("repository must use the HTTPS default port")
	}
	for _, host := range w.config.AllowedHosts {
		if strings.EqualFold(strings.TrimSpace(host), u.Hostname()) {
			return nil
		}
	}
	return fmt.Errorf("repository host %s is not in STRATA_GIT_ALLOWED_HOSTS", u.Hostname())
}

type logBuffer struct {
	mu        sync.Mutex
	value     []byte
	secrets   []string
	truncated bool
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	const max = 60000
	take := min(n, max-len(b.value))
	b.value = append(b.value, p[:take]...)
	if take < n {
		b.truncated = true
	}
	return n, nil
}
func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	v := redactLog(string(b.value), b.secrets)
	v = strings.ToValidUTF8(v, "�")
	if b.truncated {
		v += "\n[log truncated at 60 KB]"
	}
	return v
}

// Redact overlapping matches as a union of ranges before changing any bytes.
// Replacing a shorter secret first, or repairing invalid UTF-8 first, can make
// a longer/overlapping secret unrecognizable. Partial suffixes are withheld from
// each published snapshot because a later write may complete the secret.
func redactLog(value string, secrets []string) string {
	type span struct{ start, end int }
	spans := []span{}
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		for offset := 0; offset < len(value); {
			n := strings.Index(value[offset:], secret)
			if n < 0 {
				break
			}
			start := offset + n
			spans = append(spans, span{start, start + len(secret)})
			offset = start + 1
		}
		for n := min(len(secret)-1, len(value)); n > 0; n-- {
			if strings.HasSuffix(value, secret[:n]) {
				spans = append(spans, span{len(value) - n, len(value)})
				break
			}
		}
	}
	if len(spans) == 0 {
		return value
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
	var out strings.Builder
	position := 0
	for i := 0; i < len(spans); {
		current := spans[i]
		i++
		for i < len(spans) && spans[i].start <= current.end {
			current.end = max(current.end, spans[i].end)
			i++
		}
		out.WriteString(value[position:current.start])
		out.WriteString("[REDACTED]")
		position = current.end
	}
	out.WriteString(value[position:])
	return out.String()
}

func (w *Worker) jobEnv(home, id string) []string {
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "TMPDIR=" + home, "CI=true", "STRATA_RUN_ID=" + id, "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "LANG=C.UTF-8"}
	for k, v := range w.config.Secrets {
		env = append(env, k+"="+v)
	}
	return env
}
func command(ctx context.Context, dir string, env []string, log io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdout = log
	cmd.Stderr = log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 2 * time.Second
	return cmd.Run()
}

type controlReply struct {
	Cancel     bool   `json:"cancelRequested"`
	ApprovedBy string `json:"approvedBy"`
}

func (w *Worker) execute(parent context.Context, claim *core.Claim) {
	run := claim.Run
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	heartCtx, stopHeart := context.WithCancel(ctx)
	defer stopHeart()
	root, e := os.MkdirTemp(w.config.WorkDir, "run-")
	if e != nil {
		_ = w.post(ctx, "/api/runner/update", core.RunUpdate{ID: run.ID, Lease: claim.Lease, Status: "failed", Message: "Cannot create job workspace."}, nil)
		return
	}
	defer os.RemoveAll(root)
	home, checkout := filepath.Join(root, "home"), filepath.Join(root, "source")
	if e = os.Mkdir(home, 0700); e == nil {
		e = os.Mkdir(checkout, 0700)
	}
	if e != nil {
		_ = w.post(ctx, "/api/runner/update", core.RunUpdate{ID: run.ID, Lease: claim.Lease, Status: "failed", Message: "Cannot initialize job workspace."}, nil)
		return
	}
	env := w.jobEnv(home, run.ID)
	secrets := []string{w.config.Token, claim.Lease}
	for _, v := range w.config.Secrets {
		secrets = append(secrets, v)
	}
	var mu, sending sync.Mutex
	results := []core.StepResult{}
	commit, message, phase, approved := run.Commit, "", "running", run.ApprovedBy
	var current *logBuffer
	var apiError error
	cancelRequested := false
	// Serialize snapshots and writes. A delayed heartbeat can never overwrite a newer
	// gate result, approval state, or final result.
	send := func(sendCtx context.Context) (controlReply, error) {
		sending.Lock()
		defer sending.Unlock()
		mu.Lock()
		copyResults := append([]core.StepResult{}, results...)
		if current != nil && len(copyResults) > 0 {
			copyResults[len(copyResults)-1].Log = current.String()
		}
		update := core.RunUpdate{ID: run.ID, Lease: claim.Lease, Status: phase, Commit: commit, Results: copyResults, Message: message}
		mu.Unlock()
		var reply controlReply
		e := w.post(sendCtx, "/api/runner/update", update, &reply)
		if e == nil {
			mu.Lock()
			approved = reply.ApprovedBy
			cancelRequested = cancelRequested || reply.Cancel
			mu.Unlock()
			if reply.Cancel {
				cancel()
			}
		}
		return reply, e
	}
	heartDone := make(chan struct{})
	go func() {
		defer close(heartDone)
		tick := time.NewTicker(3 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-heartCtx.Done():
				return
			case <-tick.C:
				if _, err := send(heartCtx); err != nil {
					if heartCtx.Err() == nil {
						mu.Lock()
						apiError = err
						mu.Unlock()
						cancel()
					}
					return
				}
			}
		}
	}()
	status := "passed"
	checkoutLog := &logBuffer{secrets: secrets}
	if run.Pipeline.Repository != "" {
		e = w.CheckoutAllowed(run.Pipeline.Repository)
		checkoutCtx, checkoutCancel := context.WithTimeout(ctx, 120*time.Second)
		if e == nil {
			e = command(checkoutCtx, checkout, env, checkoutLog, "git", "-c", "http.followRedirects=false", "-c", "protocol.file.allow=never", "clone", "--depth=1", "--no-checkout", "--single-branch", "--branch", run.Pipeline.Ref, "--", run.Pipeline.Repository, ".")
		}
		if e == nil && commit != "" {
			e = command(checkoutCtx, checkout, env, checkoutLog, "git", "-c", "http.followRedirects=false", "fetch", "--depth=1", "origin", commit)
		}
		ref := "HEAD"
		if commit != "" {
			ref = commit
		}
		if e == nil {
			e = command(checkoutCtx, checkout, env, checkoutLog, "git", "-c", "core.hooksPath=/dev/null", "checkout", "--detach", ref)
		}
		if e == nil {
			var b bytes.Buffer
			e = command(checkoutCtx, checkout, env, &b, "git", "rev-parse", "HEAD")
			if e == nil {
				mu.Lock()
				commit = strings.TrimSpace(b.String())
				mu.Unlock()
			}
		}
		checkoutCancel()
		if e != nil {
			status = "failed"
			mu.Lock()
			message = "Checkout failed: " + e.Error() + "\n" + checkoutLog.String()
			mu.Unlock()
		}
	}
	if status == "passed" {
		for _, step := range run.Pipeline.Steps {
			if ctx.Err() != nil {
				status = "cancelled"
				break
			}
			if step.Stage == "deploy" {
				mu.Lock()
				needApproval := approved == ""
				if needApproval {
					phase = "approval"
				}
				mu.Unlock()
				if needApproval {
					if _, err := send(ctx); err != nil {
						status = "failed"
						mu.Lock()
						message = "Could not request deployment approval: " + err.Error()
						mu.Unlock()
						break
					}
					deadline := time.NewTimer(w.config.ApprovalTimeout)
					poll := time.NewTicker(200 * time.Millisecond)
					waiting := true
					for waiting {
						select {
						case <-ctx.Done():
							status = "cancelled"
							waiting = false
						case <-deadline.C:
							status = "failed"
							mu.Lock()
							message = "Deployment approval timed out. No deployment command ran."
							mu.Unlock()
							waiting = false
						case <-poll.C:
							mu.Lock()
							waiting = approved == ""
							mu.Unlock()
						}
					}
					deadline.Stop()
					poll.Stop()
					if status != "passed" {
						break
					}
					mu.Lock()
					phase = "running"
					mu.Unlock()
				}
			}
			buf := &logBuffer{secrets: secrets}
			mu.Lock()
			results = append(results, core.StepResult{ID: step.ID, Name: step.Name, Stage: step.Stage, Status: "running", StartedAt: core.Now()})
			current = buf
			mu.Unlock()
			reply, err := send(ctx)
			if err != nil || reply.Cancel {
				status = "failed"
				if reply.Cancel {
					status = "cancelled"
				}
				mu.Lock()
				message = "The runner could not start this gate safely."
				mu.Unlock()
				break
			}
			stepCtx, stopStep := context.WithTimeout(ctx, time.Duration(step.Timeout)*time.Second)
			err = command(stepCtx, checkout, env, buf, "/bin/sh", "-eu", "-c", step.Command)
			timedOut := stepCtx.Err() == context.DeadlineExceeded
			stopStep()
			exit, stepStatus := 0, "passed"
			if err != nil {
				exit = 1
				var ee *exec.ExitError
				if errors.As(err, &ee) {
					exit = ee.ExitCode()
				}
				stepStatus = "failed"
				if timedOut {
					_, _ = buf.Write([]byte("\n[step timed out]"))
				}
				if ctx.Err() != nil {
					stepStatus = "cancelled"
				}
			}
			mu.Lock()
			last := &results[len(results)-1]
			last.Status = stepStatus
			last.ExitCode = exit
			last.FinishedAt = core.Now()
			last.Log = buf.String()
			current = nil
			mu.Unlock()
			if err != nil {
				status = stepStatus
				break
			}
		}
	}
	// Stopping an otherwise healthy heartbeat is not a control-plane failure.
	stopHeart()
	<-heartDone
	mu.Lock()
	if cancelRequested || parent.Err() != nil {
		status = "cancelled"
	}
	if apiError != nil {
		status = "failed"
		message = "Runner lost its control connection; execution was terminated."
	}
	phase = status
	mu.Unlock()
	finalCtx, finalCancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer finalCancel()
	if _, err := send(finalCtx); err != nil {
		slog.Error("report pipeline result", "run", run.ID, "error", err)
	} else {
		slog.Info("pipeline completed", "run", run.ID, "status", status)
	}
}
