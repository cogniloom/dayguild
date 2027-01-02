package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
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

const chatMCPPath = "/guild/worker/mcp"

// Codex merges CLI overrides with saved server entries. Check the effective
// configuration before opening or resuming a thread and starting its tools.
func (s *server) checkChatMCP(ctx context.Context, origin string) error {
	var settings struct {
		Config struct {
			Servers map[string]struct {
				URL        string
				Enabled    bool
				Bearer     string            `json:"bearer_token_env_var"`
				Tools      []string          `json:"enabled_tools"`
				Helper     json.RawMessage   `json:"http_headers_helper"`
				Headers    map[string]string `json:"http_headers"`
				EnvHeaders map[string]string `json:"env_http_headers"`
			} `json:"mcp_servers"`
		}
	}
	if err := s.call(ctx, "config/read", object{}, &settings); err != nil {
		return err
	}
	name, tools := "dayguild", []string{"project_status"}
	if s.agentMCP {
		name, tools = "dayguild_run", []string{"project_status", "dayguild_tools", "dayguild_call"}
	}
	lookup := settings.Config.Servers[name]
	if !lookup.Enabled || lookup.URL != origin+chatMCPPath ||
		lookup.Bearer != "" || !slices.Equal(lookup.Tools, tools) || len(lookup.Helper) != 0 ||
		len(lookup.Headers) != 0 || len(lookup.EnvHeaders) != 0 {
		return errors.New("Codex did not confirm the Dayguild tools. Check the Connect profile")
	}
	return nil
}

// Thread overrides travel only over the private app-server stdio channel.
// Neither the worker credential nor the lease belongs in process arguments,
// inherited hook/shell environments, prompts or saved user configuration.
func (s *server) bindChatMCP(ctx context.Context, p object, origin, token string) error {
	if err := s.checkChatMCP(ctx, origin); err != nil {
		return err
	}
	name, tools, startup, timeout := "dayguild", []string{"project_status"}, 5, 15
	if s.agentMCP {
		name, tools, startup, timeout = "dayguild_run", []string{"project_status", "dayguild_tools", "dayguild_call"}, 10, 20
	}
	p["config"] = object{"mcp_servers": object{name: object{
		"url": origin + chatMCPPath, "http_headers": object{"Authorization": "Bearer " + token},
		"enabled": true, "enabled_tools": tools, "startup_timeout_sec": startup, "tool_timeout_sec": timeout,
	}}}
	return nil
}

type server struct {
	agentMCP, personal bool
	resumePath         string
	humanApproval      bool
	workspace, scratch string
	cmd                *exec.Cmd
	stop               func()
	in                 io.WriteCloser
	messages           chan message
	done               chan struct{}
	seq                int
	pending            []message
	version            string
}

func (w *Worker) start() (*server, error) { return w.startWithInput(false) }
func (w *Worker) startWithInput(input bool) (*server, error) {
	return w.startSession(input, "", Job{})
}
func (w *Worker) startSession(input bool, workspace string, job Job) (*server, error) {
	reviewOnly, chatMCPToken := job.ReviewOnly, job.ChatMCPToken
	store := "file"
	if w.Mode == "byok" {
		store = "ephemeral"
	}
	args := []string{"app-server", "--stdio", "-c", "analytics.enabled=false"}
	if w.profileHome == "" {
		args = append(args, "-c", "cli_auth_credentials_store=\""+store+"\"")
	}
	// All turns inherit Codex's configured tools and hook trust decisions.
	// The separate local execution grant still controls shell access.
	if job.AgentMCP {
		endpoint, _ := json.Marshal(w.URL + chatMCPPath)
		args = append(args, "-c", `mcp_servers={dayguild_run={enabled=true,url=`+string(endpoint)+`,enabled_tools=["project_status","dayguild_tools","dayguild_call"],startup_timeout_sec=10,tool_timeout_sec=20}}`)
	} else if chatMCPToken != "" {
		// The origin comes exclusively from the validated pairing. The lease
		// secret belongs to this process, never the command line or TOML.
		endpoint, _ := json.Marshal(w.URL + chatMCPPath)
		args = append(args, "-c", `mcp_servers={dayguild={url=`+string(endpoint)+`,enabled_tools=["project_status"],startup_timeout_sec=5,tool_timeout_sec=15}}`,
			"-c", "mcp_optional_startup_grace_ms=0", "-c", `shell_environment_policy.inherit="none"`)
	}
	if workspace == "" {
		args = append(args, "--disable", "shell_tool", "--disable", "unified_exec")
	} else {
		// Select a named workspace-write profile so account state and other
		// projects are outside the ordinary file read scope as well as writes.
		profile, access := "dayguild", "write"
		if reviewOnly {
			// A reviewer may build and test in scratch without editing the
			// project. Both profiles report workspaceWrite because of scratch.
			profile, access = "dayguild-review", "read"
		}
		grants := `":minimal"="read", ":workspace_roots"="` + access + `", ":tmpdir"="write"`
		offline := w.offlineCheckoutProfile(job)
		if offline == correctionProfile {
			// A correction never edits receipts or Git metadata. Protect even
			// ignored and tracked evidence that a status listing would omit.
			for _, name := range []string{".dayguild-evidence", ".git"} {
				key, _ := json.Marshal(filepath.Join(workspace, name))
				grants += ", " + string(key) + `="read"`
			}
		}
		if offline != "" {
			profile = offline
			args = append(args, "--disable", "multi_agent", "--disable", "multi_agent_v2")
		} else {
			grants += w.skillGrants()
		}
		if runtime.GOOS == "linux" {
			// Codex re-executes itself in the Linux sandbox. A bundled copy
			// outside the system paths must remain readable, unlike the rest
			// of the installation or the member's home directory.
			binary, err := filepath.EvalSymlinks(w.Executable)
			if err != nil || !filepath.IsAbs(binary) {
				return nil, errExecution
			}
			file, err := os.Stat(binary)
			if err != nil || !file.Mode().IsRegular() {
				return nil, errExecution
			}
			key, _ := json.Marshal(binary)
			grants += ", " + string(key) + `="read"`
		}
		if job.CheckoutDigest != "" {
			args = append(args, "-c", `web_search="disabled"`, "-c", "mcp_servers={}", "--disable", "apps", "--disable", "plugins", "--disable", "hooks")
		} else {
			args = append(args, "-c", `web_search="live"`)
		}
		args = append(args, "-c", `default_permissions="`+profile+`"`,
			"-c", "permissions."+profile+".filesystem={ "+grants+" }")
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
	var tmp string
	if workspace != "" {
		tmp, err = os.MkdirTemp("", "dayguild-job-")
		if err != nil {
			in.Close()
			out.Close()
			return nil, errExecution
		}
		// Build tools normally write caches beneath HOME, which is private
		// runner state. Keep them writable and isolated for this job only.
		c.Env = append(c.Env,
			"TMPDIR="+tmp, "TEMP="+tmp, "TMP="+tmp,
			"XDG_CACHE_HOME="+filepath.Join(tmp, "cache"),
			"GOCACHE="+filepath.Join(tmp, "go-build"),
			"GOPATH="+filepath.Join(tmp, "go"),
			"npm_config_cache="+filepath.Join(tmp, "npm"),
		)
	}
	stop, err := w.startProcess(c)
	if tmp != "" {
		if err != nil {
			_ = os.RemoveAll(tmp)
		} else {
			shutdown := stop
			stop = func() { shutdown(); _ = os.RemoveAll(tmp) }
		}
	}
	if err != nil {
		in.Close()
		out.Close()
		return nil, errServer
	}
	s := &server{agentMCP: job.AgentMCP, personal: w.profileHome != "", workspace: workspace, scratch: tmp, cmd: c, stop: stop, in: in, messages: make(chan message, 16), done: make(chan struct{})}
	go func() {
		defer close(s.messages)
		scanner := bufio.NewScanner(out)
		// A connected profile can publish a large app/tool catalog in one event.
		scanner.Buffer(nil, 16<<20)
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
	return s.nextForCall(ctx, false)
}

func (s *server) nextForCall(ctx context.Context, live bool) (message, error) {
	for {
		select {
		case m, ok := <-s.messages:
			if !ok {
				return message{}, errServer
			}
			if m.Method == "" || len(m.ID) == 0 || m.Method == "item/tool/requestUserInput" || s.humanApproval && m.Method == approvalMethod {
				return m, nil
			}
			if !s.agentMCP || m.Method != elicitationMethod && m.Method != permissionsMethod {
				return message{}, s.reject(ctx, m)
			}
			// A request can arrive before the turn/start or steer reply.
			// Only stream can bind it to a live turn and its member.
			if live && m.Method == elicitationMethod {
				return m, nil
			}
			if err := s.declineRequest(ctx, m); err != nil {
				return message{}, err
			}
		case <-ctx.Done():
			return message{}, errTimeout
		}
	}
}
func bufferedMethod(method string) bool {
	switch method {
	case elicitationMethod, approvalMethod, "turn/completed", "item/plan/delta", "item/mcpToolCall/progress", "item/completed", "item/started", "item/agentMessage/delta", "thread/tokenUsage/updated", "turn/plan/updated", "turn/diff/updated", "thread/status/changed", "item/tool/requestUserInput", "serverRequest/resolved":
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
		m, err := s.nextForCall(ctx, method == "turn/start" || method == "turn/steer")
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
	params := object{"clientInfo": object{"name": "dayguild", "title": "Dayguild", "version": "2.0.0"}}
	if s.humanApproval {
		params["capabilities"] = object{"experimentalApi": true, "requiredHumanApproval": true}
	}
	if err := s.call(ctx, "initialize", params, &init); err != nil {
		return err
	}
	// Do not transmit the user agent, OS information or local paths.
	if m := versionPattern.FindStringSubmatch(init.UserAgent); m != nil {
		s.version = m[1]
	}
	return s.send(ctx, object{"method": "initialized"})
}
