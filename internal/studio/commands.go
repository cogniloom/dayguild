package studio

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const guide = `
  Start       login  ·  account  ·  project <absolute path>  ·  new
  Chat        send <text>  ·  steer <text>  ·  interrupt  ·  review
  Settings    model <id>  ·  effort <level>  ·  personality friendly|pragmatic|none
  Threads     fork  ·  compact  ·  rename <name>  ·  goal [objective]  ·  clear-goal
  Return      threads  ·  resume <id>  ·  history  ·  status
  Inspect     models  ·  skills  ·  plugins  ·  apps  ·  mcp
  Details     app <id>  ·  plugin <name>  ·  thread <id>  ·  hooks  ·  installed
  Profile     providers  ·  profiles  ·  config  ·  features  ·  sections  ·  limits  ·  usage
  Explore     palette  ·  find <word>  ·  help <method or type>  ·  template <method>
  Request     call <method> <JSON params>    e.g. call thread/list {"limit":5}
  Events      events [filter]  ·  requests [filter]  ·  watch on|off
  Respond     pending  ·  reply <number> <JSON>  ·  allow <number>  ·  deny <number>
  Control     confirm <code>  ·  cancel  ·  cancel-login  ·  logout  ·  quit
  Project     project is read-only. Use project-write <path> for workspace edits.
`

var aliases = map[string]string{
	"account": "account/read", "models": "model/list", "threads": "thread/list", "skills": "skills/list", "plugins": "plugin/list", "installed": "plugin/installed", "apps": "app/list", "mcp": "mcpServerStatus/list", "hooks": "hooks/list", "limits": "account/rateLimits/read", "usage": "account/usage/read", "providers": "modelProvider/list", "profiles": "permissionProfile/list", "sections": "threadSection/list", "config": "config/read", "features": "experimentalFeature/list",
}

func split(s string) (string, string) {
	a, b, _ := strings.Cut(strings.TrimSpace(s), " ")
	return a, strings.TrimSpace(b)
}
func (s *session) stage(label string, action func() error) error {
	var b [4]byte
	if _, e := rand.Read(b[:]); e != nil {
		return e
	}
	s.confirm = &approval{hex.EncodeToString(b[:]), action}
	s.say("\nReview  %s\nType confirm %s to proceed once, or cancel.\n", clean(label), s.confirm.code)
	return nil
}
func (s *session) project(raw string, edit bool) error {
	if !filepath.IsAbs(raw) || clean(raw) != raw || !validPath(raw) {
		return errors.New("choose an absolute directory")
	}
	dir, e := filepath.EvalSymlinks(raw)
	if e != nil {
		return errors.New("directory not found")
	}
	state, e := filepath.EvalSymlinks(s.root)
	if e != nil {
		return errors.New("cannot resolve Studio state")
	}
	fi, e := os.Stat(dir)
	if e != nil || !fi.IsDir() || filepath.Dir(dir) == dir || !validPath(dir) || privatePath.MatchString(filepath.ToSlash(dir)) || inside(dir, state) || inside(state, dir) {
		return errors.New("choose a project outside Studio state")
	}
	if s.turn != "" || len(s.calls) > 0 || len(s.requests) > 0 {
		return errors.New("finish pending actions before switching projects")
	}
	mode := "read-only"
	if edit {
		mode = "workspace writes allowed"
	}
	return s.stage(fmt.Sprintf("Use %q for new or resumed threads (%s). Trust this project's instructions and integrations only if you know them.", dir, mode), func() error {
		s.dir = dir
		s.edit = edit
		s.thread = ""
		s.say("Project selected. Type new or resume <id>.\n")
		return nil
	})
}
func (s *session) request(method string, params any) error {
	if e := s.check(method, params); e != nil {
		return e
	}
	if len(s.calls) >= 64 {
		return errors.New("too many pending calls")
	}
	if mode(method) == "inspect" {
		return s.call(method, params)
	}
	return s.stage(method+" "+jsonText(redacted(params)), func() error { return s.call(method, params) })
}
func (s *session) command(line string) error {
	op, arg := split(strings.TrimPrefix(strings.TrimSpace(line), "/"))
	if op == "confirm" {
		choice := s.confirm
		if choice == nil || arg != choice.code {
			return errors.New("no matching confirmation")
		}
		s.confirm = nil
		return choice.run()
	}
	switch op {
	case "":
		return nil
	case "?", "help", "template", "schema":
		if arg == "" {
			s.say("%s", guide)
		} else {
			s.describe(arg)
		}
		return nil
	case "find", "palette":
		s.palette(client, arg)
		return nil
	case "events":
		s.palette(notice, arg)
		return nil
	case "requests":
		s.palette(server, arg)
		return nil
	case "watch":
		s.verbose = arg == "on"
		s.say("Verbose events %t\n", s.verbose)
		return nil
	case "status":
		s.say("Project %q  edits %t\nThread %q  turn %q  model %q\n", s.dir, s.edit, s.thread, s.turn, s.model)
		s.say("Effort %q  personality %q\n", s.effort, s.personality)
		return nil
	case "pending":
		if len(s.requests) == 0 {
			s.say("No pending server requests.\n")
		}
		for id, m := range s.requests {
			s.prompt(id, m)
		}
		if s.confirm != nil {
			s.say("One action awaits confirmation. Type cancel to discard it.\n")
		}
		return nil
	case "cancel":
		s.confirm = nil
		return nil
	}
	if s.confirm != nil {
		return errors.New("confirm or cancel the pending action first")
	}
	if blocked(arg) {
		return unsafeInput
	}
	if method, ok := aliases[op]; ok {
		if arg != "" {
			return errors.New("use call to pass parameters")
		}
		return s.request(method, obj{})
	}
	switch op {
	case "app", "plugin", "thread":
		if arg == "" {
			return errors.New("supply the name or ID shown by " + op + "s")
		}
		switch op {
		case "app":
			return s.request("app/read", obj{"appIds": []any{arg}, "includeTools": true})
		case "plugin":
			return s.request("plugin/read", obj{"pluginName": arg})
		default:
			return s.request("thread/read", obj{"threadId": arg})
		}
	case "project", "project-write":
		return s.project(arg, op == "project-write")
	case "effort":
		if len(arg) > 64 || strings.ContainsAny(arg, " \t") {
			return errors.New("choose one effort level shown by models")
		}
		s.effort = arg
		s.say("Effort for new turns %q\n", arg)
		return nil
	case "personality":
		switch arg {
		case "friendly", "pragmatic", "none", "":
			s.personality = arg
			s.say("Personality for new turns %q\n", arg)
			return nil
		}
		return errors.New("choose friendly, pragmatic or none")
	case "model":
		if s.model != arg {
			s.effort = ""
		}
		s.model = arg
		s.say("Model for new turns %q\n", arg)
		return nil
	case "login":
		return s.request("account/login/start", obj{"type": "chatgptDeviceCode"})
	case "cancel-login":
		if s.login == "" {
			return errors.New("no device login in progress")
		}
		return s.request("account/login/cancel", obj{"loginId": s.login})
	case "logout":
		return s.request("account/logout", nil)
	case "new", "resume":
		if s.turn != "" {
			return errors.New("finish the current turn first")
		}
		p := obj{}
		method := "thread/start"
		if op == "resume" {
			if arg == "" {
				return errors.New("resume needs an ID from threads")
			}
			method = "thread/resume"
			p["threadId"] = arg
		} else if arg != "" {
			return errors.New("use new, then send <text>")
		}
		if s.model != "" {
			p["model"] = s.model
		}
		return s.request(method, p)
	case "fork", "compact", "rename", "goal", "clear-goal":
		if s.thread == "" || s.turn != "" {
			return errors.New("select an idle thread first")
		}
		p := obj{"threadId": s.thread}
		if op != "rename" && op != "goal" && arg != "" {
			return errors.New("this command takes no arguments")
		}
		switch op {
		case "fork":
			return s.request("thread/fork", p)
		case "compact":
			return s.request("thread/compact/start", p)
		case "rename":
			if arg == "" {
				return errors.New("supply a name")
			}
			p["name"] = arg
			return s.request("thread/name/set", p)
		case "goal":
			if arg == "" {
				return s.request("thread/goal/get", p)
			}
			p["objective"], p["status"], p["origin"] = arg, "paused", "user"
			return s.request("thread/goal/set", p)
		default:
			return s.request("thread/goal/clear", p)
		}
	case "history", "send", "steer", "interrupt", "review":
		if s.thread == "" {
			return errors.New("use new or resume <id> first")
		}
		p := obj{"threadId": s.thread}
		if op == "history" {
			p["limit"] = 10
			p["itemsView"] = "full"
			return s.request("thread/turns/list", p)
		}
		if op == "review" {
			p["target"] = obj{"type": "uncommittedChanges"}
			return s.request("review/start", p)
		}
		if op == "interrupt" || op == "steer" {
			if s.turn == "" {
				return errors.New("no active turn")
			}
			if op == "interrupt" {
				p["turnId"] = s.turn
				return s.request("turn/interrupt", p)
			}
			p["expectedTurnId"] = s.turn
		} else if s.turn != "" {
			return errors.New("use steer while a turn is running")
		}
		if arg == "" {
			return errors.New("enter a message")
		}
		p["input"] = []any{obj{"type": "text", "text": arg}}
		if op == "steer" {
			return s.request("turn/steer", p)
		}
		if s.model != "" {
			p["model"] = s.model
		}
		if s.effort != "" {
			p["effort"] = s.effort
		}
		if s.personality != "" {
			p["personality"] = s.personality
		}
		return s.request("turn/start", p)
	case "reply", "allow", "deny":
		id, raw := split(arg)
		n, e := strconv.Atoi(id)
		if e != nil {
			return errors.New("use the request number shown by pending")
		}
		return s.respond(n, op, raw)
	case "call":
		method, raw := split(arg)
		var p any
		if raw == "" {
			p = obj{}
			if str(as(s.cat[client].Methods[method].Params)["type"]) == "null" {
				p = nil
			}
		} else if json.Unmarshal([]byte(raw), &p) != nil {
			return errors.New("invalid JSON parameters")
		}
		return s.request(method, p)
	default:
		return errors.New("unknown command. Type help or palette")
	}
}
