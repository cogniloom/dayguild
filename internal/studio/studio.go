//go:build linux || darwin || windows

package studio

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

type message struct {
	ID     json.RawMessage
	Method string
	Params obj
	Result any
	Error  json.RawMessage
}
type approval struct {
	code string
	run  func() error
}
type session struct {
	cat                                   catalog
	out                                   io.Writer
	send                                  func(obj) error
	root, dir, thread, turn, model, login string
	effort, personality                   string
	edit, verbose                         bool
	seq, serial                           int
	calls                                 map[int]string
	requests                              map[int]message
	confirm                               *approval
	fragments                             map[string]string
}

func (s *session) say(format string, values ...any) { fmt.Fprintf(s.out, format, values...) }
func newSession(cat catalog, root string, w io.Writer, send func(obj) error) *session {
	return &session{cat: cat, out: w, send: send, root: root, dir: filepath.Join(root, "work"), calls: map[int]string{}, requests: map[int]message{}, fragments: map[string]string{}}
}
func private(root string) error {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || filepath.Dir(root) == root || !validPath(root) {
		return errors.New("use a dedicated absolute Studio directory")
	}
	marker := filepath.Join(root, ".studio")
	for _, path := range []string{root, filepath.Join(root, "home"), filepath.Join(root, "home", "codex"), filepath.Join(root, "work"), filepath.Join(root, "temp")} {
		if e := privateDirectory(path); e != nil {
			return e
		}
		if path == root {
			files, e := os.ReadDir(root)
			if e != nil {
				return e
			}
			if len(files) == 0 {
				f, e := os.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				if e != nil {
					return e
				}
				if e = f.Close(); e != nil {
					return e
				}
			} else if info, e := os.Lstat(marker); e != nil || !info.Mode().IsRegular() || unsafeComponent(marker) {
				return errors.New("Studio needs its own empty directory on first run")
			}
		}
	}
	return nil
}

func process(ctx context.Context, executable, root string) (<-chan message, func(obj) error, func(), error) {
	if !filepath.IsAbs(executable) {
		return nil, nil, nil, errors.New("use an absolute Codex executable")
	}
	if e := private(root); e != nil {
		return nil, nil, nil, e
	}
	cmd := exec.Command(executable, "app-server", "--stdio", "-c", `cli_auth_credentials_store="file"`, "-c", `sandbox_mode="read-only"`, "-c", `approval_policy="on-request"`, "-c", "analytics.enabled=false")
	in, e := cmd.StdinPipe()
	if e != nil {
		return nil, nil, nil, e
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		in.Close()
		return nil, nil, nil, e
	}
	terminate, e := startServer(cmd, root)
	if e != nil {
		in.Close()
		out.Close()
		return nil, nil, nil, e
	}
	events := make(chan message, 32)
	stop := make(chan struct{})
	go func() {
		defer close(events)
		reader := bufio.NewScanner(out)
		reader.Buffer(nil, 16<<20)
		for reader.Scan() {
			var m message
			if json.Unmarshal(reader.Bytes(), &m) != nil {
				return
			}
			select {
			case events <- m:
			case <-stop:
				return
			case <-ctx.Done():
				return
			}
		}
	}()
	closeServer := func() {
		// Give Codex an EOF to flush the conversation. Reap only after
		// terminating any remaining members of this private process tree.
		_ = in.Close()
		timer := time.NewTimer(time.Second)
	drain:
		for {
			select {
			case _, ok := <-events:
				if !ok {
					break drain
				}
			case <-timer.C:
				break drain
			}
		}
		timer.Stop()
		close(stop)
		terminate()
		_ = cmd.Wait()
	}
	send := func(v obj) error {
		result := make(chan error, 1)
		go func() { result <- json.NewEncoder(in).Encode(v) }()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
			return errors.New("Codex input timed out")
		case e := <-result:
			return e
		}
	}
	return events, send, closeServer, nil
}
func (s *session) call(method string, params any) error {
	s.seq++
	s.calls[s.seq] = method
	err := s.send(obj{"id": s.seq, "method": method, "params": params})
	if err != nil {
		delete(s.calls, s.seq)
	}
	return err
}
func (s *session) initialize(ctx context.Context, events <-chan message) error {
	e := s.call("initialize", obj{"clientInfo": obj{"name": "dayguild_studio", "title": "Dayguild Studio", "version": "1.0.0"}})
	if e != nil {
		return e
	}
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return errors.New("Codex initialization timed out")
		case m, ok := <-events:
			if !ok {
				return errors.New("Codex exited before initialization")
			}
			if string(m.ID) == "1" && m.Method == "" {
				if as(m.Result) == nil {
					return errors.New("Codex rejected initialization")
				}
				delete(s.calls, 1)
				return s.send(obj{"method": "initialized"})
			}
			if e := s.receive(m); e != nil {
				return e
			}
		}
	}
}

// Run starts a private child. Neither stdin nor stdout may be redirected.
func Run(ctx context.Context, executable, state string) error {
	if !terminal(os.Stdin) || !terminal(os.Stdout) {
		return errors.New("Studio requires an interactive terminal on stdin and stdout")
	}
	cat, e := load()
	if e != nil {
		return e
	}
	events, send, stop, e := process(ctx, executable, state)
	if e != nil {
		return e
	}
	defer stop()
	s := newSession(cat, state, os.Stdout, send)
	if e = s.initialize(ctx, events); e != nil {
		return e
	}
	s.say("Dayguild Studio  ·  Codex App Server  ·  local stdio\nPrivate profile  %s\nNo connection to Dayguild. Model requests, apps and plugins may contact external services.\nDo not paste secrets. Treat server output as untrusted.\n%s", clean(state), guide)
	lines := make(chan string)
	done := make(chan struct{})
	defer close(done)
	go func() {
		defer close(lines)
		r := bufio.NewScanner(os.Stdin)
		r.Buffer(nil, 1<<20)
		for r.Scan() {
			select {
			case lines <- r.Text():
			case <-done:
				return
			}
		}
	}()
	s.say("studio › ")
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case m, ok := <-events:
			if !ok {
				return errors.New("Codex App Server stopped or returned an invalid frame")
			}
			if e = s.receive(m); e != nil {
				return e
			}
			if len(m.ID) > 0 || m.Method == "account/login/completed" {
				s.say("studio › ")
			}
		case line, ok := <-lines:
			if !ok || line == "quit" || line == "exit" || line == "/quit" {
				return nil
			}
			if e = s.command(line); e != nil {
				s.say("! %s\n", clean(e.Error()))
			}
			s.say("studio › ")
		}
	}
}
