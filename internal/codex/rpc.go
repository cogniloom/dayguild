package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"
)

type object = map[string]any
type message struct {
	ID                    json.RawMessage
	Method                string
	Params, Result, Error json.RawMessage
}

var (
	errServer  = errors.New("Codex stopped or returned an invalid response")
	errTimeout = errors.New("Codex did not respond in time")
	errRPC     = errors.New("Codex rejected the request")
)

type server struct {
	cmd      *exec.Cmd
	stop     func()
	in       io.WriteCloser
	messages chan message
	done     chan struct{}
	seq      int
	pending  []message
	version  string
}

func (w *Worker) start() (*server, error) { return w.startWithInput(false) }
func (w *Worker) startWithInput(input bool) (*server, error) {
	store := "file"
	if w.Mode == "byok" {
		store = "ephemeral"
	}
	args := []string{"app-server", "--stdio", "-c", "cli_auth_credentials_store=\"" + store + "\"", "-c", `web_search="disabled"`, "-c", "analytics.enabled=false"}
	for _, feature := range []string{"shell_tool", "unified_exec", "multi_agent", "apps", "plugins", "hooks", "in_app_browser"} {
		args = append(args, "--disable", feature)
	}
	if input {
		args = append(args, "--enable", "default_mode_request_user_input")
	}
	c := exec.Command(w.Executable, args...)
	c.Dir = filepath.Join(w.State, "work")
	in, err := c.StdinPipe()
	if err != nil {
		return nil, errServer
	}
	out, err := c.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, errServer
	}
	stop, err := w.startProcess(c)
	if err != nil {
		in.Close()
		out.Close()
		return nil, errServer
	}
	s := &server{cmd: c, stop: stop, in: in, messages: make(chan message, 16), done: make(chan struct{})}
	go func() {
		defer close(s.messages)
		scanner := bufio.NewScanner(out)
		scanner.Buffer(nil, 4<<20)
		for scanner.Scan() {
			var m message
			if json.Unmarshal(scanner.Bytes(), &m) != nil {
				return
			}
			select {
			case s.messages <- m:
			case <-s.done:
				return
			}
		}
	}()
	return s, nil
}

func (s *server) close() {
	close(s.done)
	s.stop()
	_ = s.in.Close()
	_ = s.cmd.Wait()
}

func (s *server) send(ctx context.Context, v object) error {
	done := make(chan error, 1)
	go func() { done <- json.NewEncoder(s.in).Encode(v) }()
	select {
	case err := <-done:
		if err != nil {
			return errServer
		}
		return nil
	case <-ctx.Done():
		return errTimeout
	case <-time.After(5 * time.Second):
		return errTimeout
	}
}
func (s *server) reject(ctx context.Context, m message) error {
	_ = s.send(ctx, object{"id": m.ID, "error": object{"code": -32601, "message": "Unsupported interactive request"}})
	return errors.New("Codex requested an unsupported interactive action")
}
func (s *server) next(ctx context.Context) (message, error) {
	select {
	case m, ok := <-s.messages:
		if !ok {
			return message{}, errServer
		}
		if m.Method != "" && len(m.ID) > 0 && m.Method != "item/tool/requestUserInput" {
			return message{}, s.reject(ctx, m)
		}
		return m, nil
	case <-ctx.Done():
		return message{}, errTimeout
	}
}
func bufferedMethod(method string) bool {
	switch method {
	case "turn/completed", "item/plan/delta", "item/mcpToolCall/progress", "item/completed", "item/started", "item/agentMessage/delta", "thread/tokenUsage/updated", "turn/plan/updated", "turn/diff/updated", "thread/status/changed", "item/tool/requestUserInput", "serverRequest/resolved":
		return true
	}
	return false
}

func (s *server) call(ctx context.Context, method string, params object, dst any) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	s.seq++
	if err := s.send(ctx, object{"id": s.seq, "method": method, "params": params}); err != nil {
		return err
	}
	queued := 0
	for _, m := range s.pending {
		queued += len(m.Params)
	}
	for {
		m, err := s.next(ctx)
		if err != nil {
			return err
		}
		if m.Method != "" {
			active := method == "thread/compact/start" || method == "turn/start" || method == "turn/steer" || method == "turn/interrupt"
			if len(m.ID) > 0 && !active {
				return s.reject(ctx, m)
			}
			if active && bufferedMethod(m.Method) || method == "account/login/start" && m.Method == "account/login/completed" {
				queued += len(m.Params)
				if len(s.pending) >= 512 || queued > 2<<20 {
					return errServer
				}
				s.pending = append(s.pending, m)
			}
			continue
		}
		var id int
		if json.Unmarshal(m.ID, &id) != nil || id != s.seq {
			return errServer
		}
		if len(m.Error) > 0 && string(m.Error) != "null" {
			return errRPC
		}
		if len(m.Result) == 0 || dst != nil && json.Unmarshal(m.Result, dst) != nil {
			return errServer
		}
		return nil
	}
}
func (s *server) notification(ctx context.Context) (message, error) {
	if len(s.pending) > 0 {
		m := s.pending[0]
		s.pending = s.pending[1:]
		return m, nil
	}
	return s.next(ctx)
}

var versionPattern = regexp.MustCompile(`^dayguild/([0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5})(?: |$)`)

func (s *server) initialize(ctx context.Context) error {
	var init struct{ UserAgent string }
	if err := s.call(ctx, "initialize", object{"clientInfo": object{"name": "dayguild", "title": "Dayguild", "version": "2.0.0"}}, &init); err != nil {
		return err
	}
	// Do not transmit the user agent, OS information or local paths.
	if m := versionPattern.FindStringSubmatch(init.UserAgent); m != nil {
		s.version = m[1]
	}
	return s.send(ctx, object{"method": "initialized"})
}
