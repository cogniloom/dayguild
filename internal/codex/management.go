package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Features is deliberately a projection. Provider URLs, config, tokens,
// plugin files and any machine-local paths must stay with the owner.
type Features struct {
	// These counts include entries beyond the bounded list of display names.
	CountsReported bool     `json:"countsReported,omitempty"`
	CallableApps   int      `json:"callableApps,omitempty"`
	EnabledPlugins int      `json:"enabledPlugins,omitempty"`
	EnabledSkills  int      `json:"enabledSkills,omitempty"`
	EnabledHooks   int      `json:"enabledHooks,omitempty"`
	Version        string   `json:"version"`
	Hooks          []string `json:"hooks"`
	Skills         []string `json:"skills"`
	Plugins        []string `json:"plugins"`
	Apps           []string `json:"apps"`
	MCP            []string `json:"mcp"`
	Profiles       []string `json:"profiles"`
	Providers      []string `json:"providers"`
	Features       []string `json:"features"`
	Warnings       []string `json:"warnings"`
}
type Operation struct {
	Action string `json:"action"`
	Text   string `json:"text,omitempty"`
}
type entry struct {
	Name, ID, RuntimeName                 string
	Enabled, Callable, Installed, Allowed bool
	Skills, Plugins                       []entry
	Hooks                                 []hookEntry
}

// Skip all commands, hook input, source paths, project matchers and warnings.
// The app-server reports enabled=true even for hooks awaiting local trust.
type hookEntry struct {
	EventName, TrustStatus string
	Enabled                bool
}

func (f *Features) addHook(h hookEntry) {
	switch h.EventName {
	case "preModelRequest", "postModelRequest", "preToolUse", "permissionRequest", "postToolUse",
		"preCompact", "postCompact", "sessionStart", "sessionEnd", "userPromptSubmit",
		"subagentStart", "subagentStop", "stop", "interrupt":
	default:
		return
	}
	name := h.EventName
	switch {
	case !h.Enabled:
		name += " (off)"
	case h.TrustStatus == "trusted" || h.TrustStatus == "managed":
		f.EnabledHooks++
	case h.TrustStatus == "modified":
		name += " (modified)"
	default:
		name += " (untrusted)"
	}
	if len(f.Hooks) < 256 {
		f.Hooks = append(f.Hooks, name)
	}
}

func (s *server) discover(ctx context.Context) (*Features, error) {
	f := &Features{Version: "Connect " + ConnectVersion(), Hooks: []string{}, Skills: []string{}, Plugins: []string{}, Apps: []string{}, MCP: []string{}, Profiles: []string{}, Providers: []string{}, Features: []string{}, Warnings: []string{}}
	if s.version != "" {
		f.Version += " · Codex " + s.version
	}
	for _, q := range []struct {
		method string
		dest   *[]string
	}{
		{"hooks/list", &f.Hooks}, {"skills/list", &f.Skills}, {"plugin/installed", &f.Plugins}, {"app/installed", &f.Apps}, {"mcpServerStatus/list", &f.MCP}, {"permissionProfile/list", &f.Profiles}, {"modelProvider/list", &f.Providers}, {"experimentalFeature/list", &f.Features},
	} {
		var r struct {
			Data, Marketplaces, Apps []entry
			NextCursor               string
		}
		params := object{}
		if q.method == "app/installed" {
			params["forceRefresh"] = true
		}
		if q.method == "mcpServerStatus/list" {
			params["detail"] = "toolsAndAuthOnly"
			params["limit"] = 8
		}
		if err := s.call(ctx, q.method, params, &r); err != nil {
			if !errors.Is(err, errRPC) {
				return nil, fmt.Errorf("%s: %w", q.method, err)
			}
			f.Warnings = append(f.Warnings, q.method+" unavailable")
			continue
		}
		for page := 1; r.NextCursor != "" && page < 6 && len(r.Data) < 256; page++ {
			var next struct {
				Data       []entry
				NextCursor string
			}
			params["cursor"] = r.NextCursor
			if err := s.call(ctx, q.method, params, &next); err != nil {
				if errors.Is(err, errRPC) {
					break
				}
				return nil, err
			}
			if next.NextCursor == r.NextCursor {
				break
			}
			r.Data = append(r.Data, next.Data...)
			r.NextCursor = next.NextCursor
		}
		list := r.Data
		switch q.method {
		case "hooks/list":
			total := 0
			for _, dir := range r.Data {
				total += len(dir.Hooks)
				for _, hook := range dir.Hooks {
					f.addHook(hook)
				}
			}
			if total > len(f.Hooks) {
				f.Warnings = append(f.Warnings, q.method+" shows a limited selection")
			}
			continue
		case "app/installed":
			list = r.Apps
		case "plugin/installed":
			list = nil
			for _, p := range r.Marketplaces {
				list = append(list, p.Plugins...)
			}
		case "skills/list":
			list = nil
			for _, dir := range r.Data {
				list = append(list, dir.Skills...)
			}
		}
		for _, v := range list {
			if !v.Enabled {
				continue
			}
			switch q.method {
			case "plugin/installed":
				f.EnabledPlugins++
			case "app/installed":
				if v.Callable {
					f.CallableApps++
				}
			case "skills/list":
				f.EnabledSkills++
			}
		}
		if len(list) > 256 || r.NextCursor != "" {
			f.Warnings = append(f.Warnings, q.method+" shows a limited selection")
		}
		for _, v := range list[:min(len(list), 256)] {
			name := strings.TrimSpace(v.Name)
			if name == "" {
				name = v.RuntimeName
			}
			if name == "" {
				name = v.ID
			}
			if name == "" || len(name) > 100 || strings.ContainsAny(name, "/\\\r\n\x00") {
				continue
			}
			switch q.method {
			case "experimentalFeature/list", "skills/list", "plugin/installed":
				if !v.Enabled {
					name += " (off)"
				}
			case "permissionProfile/list":
				if !v.Allowed {
					name += " (restricted)"
				}
			case "app/installed":
				if !v.Enabled {
					name += " (off)"
				} else if !v.Callable {
					name += " (unavailable)"
				}
			}
			*q.dest = append(*q.dest, name)
		}
	}
	return f, nil
}

// Only scoped operations chosen in the signed-in member's UI can run
// here. The remote connection never accepts a method name or raw params.
func (w *Worker) manage(ctx context.Context, s *server, j Job, e *Event) (bool, error) {
	switch j.Kind {
	case "discover":
		f, err := s.discover(ctx)
		if f != nil && w.Mode == "byos" {
			if s.personal {
				f.Version += " · Codex profile"
			} else {
				f.Version += " · Connect profile"
			}
		}
		if err != nil {
			return true, err
		}
		e.Type = "features"
		// Older gateways reject any new event fields. Only send the totals
		// after the gateway explicitly requested them in this discovery job.
		if j.ReportCounts {
			f.CountsReported = true
		} else {
			f.CallableApps, f.EnabledPlugins, f.EnabledSkills, f.EnabledHooks = 0, 0, 0, 0
		}
		e.Features = f
		return true, nil
	case "thread":
		if w.Mode != "byos" || j.Operation == nil || !identifier.MatchString(j.ThreadID) {
			return true, errServer
		}
		err := s.manageThread(ctx, j.ThreadID, *j.Operation, e)
		if err == nil && s.personal && j.Operation.Action == "fork" {
			err = w.recordProfileThread(e.ThreadID)
		}
		return true, err
	}
	return false, nil
}

func (s *server) manageThread(ctx context.Context, id string, op Operation, e *Event) error {
	p := object{"threadId": id}
	var result struct{ Thread struct{ ID string } }
	resume := func(method string) error {
		args := object{"threadId": id, "approvalPolicy": "on-request", "sandbox": "read-only", "excludeTurns": true}
		if err := s.call(ctx, method, args, &result); err != nil {
			return err
		}
		if !identifier.MatchString(result.Thread.ID) || (method == "thread/resume" && result.Thread.ID != id) {
			return errServer
		}
		return nil
	}
	errInvalid := errors.New("Invalid conversation operation")
	var method string
	switch op.Action {
	case "resume":
		method = "thread/resume"
	case "fork":
		method = "thread/fork"
	case "archive":
		method = "thread/archive"
	case "unarchive":
		method = "thread/unarchive"
	case "rename":
		if op.Text == "" || len(op.Text) > 96 {
			return errInvalid
		}
		p["name"] = op.Text
		method = "thread/name/set"
	case "goal", "clearGoal", "compact":
		if err := resume("thread/resume"); err != nil {
			return err
		}
		switch op.Action {
		case "goal":
			if op.Text == "" || len(op.Text) > 2000 {
				return errInvalid
			}
			// Do not start a self-directed loop when updating a conversation.
			p["objective"] = op.Text
			p["status"] = "paused"
			p["origin"] = "user"
			method = "thread/goal/set"
		case "clearGoal":
			method = "thread/goal/clear"
		case "compact":
			method = "thread/compact/start"
		}
	default:
		return errInvalid
	}
	var err error
	e.Uncertain = true
	if method == "thread/resume" || method == "thread/fork" {
		err = resume(method)
	} else {
		err = s.call(ctx, method, p, nil)
	}
	if err != nil {
		if errors.Is(err, errRPC) {
			e.Uncertain = false
			return fmt.Errorf("Codex declined %s. Check conversation state and feature availability", op.Action)
		}
		return err
	}
	if op.Action == "compact" {
		wait, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		for {
			m, err := s.notification(wait)
			if err != nil {
				return err
			}
			var n struct {
				ThreadID string
				Turn     struct{ Status string }
			}
			if json.Unmarshal(m.Params, &n) != nil || n.ThreadID != id || m.Method != "turn/completed" {
				continue
			}
			if n.Turn.Status != "completed" {
				return errors.New("Compaction did not complete")
			}
			break
		}
	}
	e.Type = "thread"
	e.ThreadID = id
	if op.Action == "fork" {
		if result.Thread.ID == id {
			return errServer
		}
		e.ThreadID = result.Thread.ID
	}
	e.Uncertain = false
	return nil
}
