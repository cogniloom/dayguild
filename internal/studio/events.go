package studio

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var deviceCode = regexp.MustCompile("^[A-Za-z0-9-]{4,32}$")

func (s *session) display(v any) {
	b, e := json.MarshalIndent(redacted(v), "", "  ")
	if e != nil {
		return
	}
	if len(b) > 64000 {
		b = append(b[:64000], []byte("\n… display limited. Use a smaller page.")...)
	}
	s.say("%s\n", clean(string(b)))
}
func (s *session) result(m message) {
	var id int
	if json.Unmarshal(m.ID, &id) != nil {
		return
	}
	method, ok := s.calls[id]
	if !ok {
		return
	}
	delete(s.calls, id)
	s.say("\n[%s] ", method)
	if len(m.Error) != 0 && string(m.Error) != "null" {
		var info struct{ Code int }
		_ = json.Unmarshal(m.Error, &info)
		s.say("Rejected by Codex (code %d). Check help %s, sign-in and project access.\n", info.Code, method)
		return
	}
	result := as(m.Result)
	switch method {
	case "model/list":
		// Preserve the model's advertised choices without relaxing redaction
		// of reasoning fields in thread content, events or extension output.
		for _, raw := range array(result["data"]) {
			m := as(raw)
			if m == nil {
				continue
			}
			m["defaultEffort"] = str(m["defaultReasoningEffort"])
			options := []any{}
			for _, v := range array(m["supportedReasoningEfforts"]) {
				o := as(v)
				if label := str(o["reasoningEffort"]); label != "" {
					options = append(options, obj{"effort": label, "description": str(o["description"])})
				}
			}
			m["effortOptions"] = options
		}
	case "account/login/start":
		code := str(result["userCode"])
		if result["type"] == "chatgptDeviceCode" && result["verificationUrl"] == "https://auth.openai.com/codex/device" && deviceCode.MatchString(code) {
			s.login = str(result["loginId"])
			s.say("Open https://auth.openai.com/codex/device in your own browser.\nPrivate one-time code  %s\nDo not share this code. Await completion or use cancel-login.\n", code)
		} else {
			s.say("Unexpected sign-in response. Details withheld.\n")
		}
		return
	case "account/login/cancel", "account/logout":
		s.login = ""
	case "thread/start", "thread/resume", "thread/fork":
		thread := as(result["thread"])
		s.thread = str(thread["id"])
		s.turn = ""
		s.display(obj{"id": s.thread, "name": thread["name"], "cwd": thread["cwd"], "model": result["model"]})
		s.say("Use send <message>, history or review.\n")
		return
	case "turn/start":
		turn := as(result["turn"])
		if turn["status"] == "inProgress" {
			s.turn = str(turn["id"])
		}
		s.display(obj{"id": turn["id"], "status": turn["status"]})
		return
	case "review/start":
		s.turn = str(as(result["turn"])["id"])
		if id := str(result["reviewThreadId"]); id != "" {
			s.thread = id
		}
	case "fs/readFile":
		b, e := base64.StdEncoding.DecodeString(str(result["dataBase64"]))
		if e != nil || !utf8.Valid(b) || blocked(string(b)) {
			s.say("Binary or sensitive contents withheld.\n")
			return
		}
		s.display(string(b))
		return
	}
	s.display(m.Result)
}

func (s *session) prompt(id int, m message) {
	s.say("\n[request %d · %s]\n", id, m.Method)
	s.display(m.Params)
	switch m.Method {
	case "item/tool/requestUserInput":
		s.say("reply %d {\"questionId\":[\"answer\"]} or deny %d\n", id, id)
	case "mcpServer/elicitation/request":
		s.say("reply %d <form JSON object> or deny %d\n", id, id)
	case "item/tool/call":
		s.say("Provide your own structured result with reply %d <JSON object> or deny %d. Studio executes no tool here.\n", id, id)
	case "item/permissions/requestApproval":
		s.say("Permission expansion unavailable. Use deny %d.\n", id)
	default:
		s.say("Review this action carefully. allow %d once or deny %d\n", id, id)
	}
}
func (s *session) refuse(m message) error {
	return s.send(obj{"id": m.ID, "error": obj{"code": -32601, "message": "Request unavailable in Studio"}})
}
func (s *session) incoming(m message) error {
	if _, ok := s.cat[server].Methods[m.Method]; !ok || len(s.requests) >= 32 {
		return s.refuse(m)
	}
	switch m.Method {
	case "account/chatgptAuthTokens/refresh", "attestation/generate":
		s.say("\nPrivate authentication request declined. Use device login.\n")
		return s.refuse(m)
	case "item/tool/requestUserInput":
		for _, q := range array(m.Params["questions"]) {
			if as(q)["isSecret"] == true {
				return s.refuse(m)
			}
		}
	}
	s.serial++
	s.requests[s.serial] = m
	s.prompt(s.serial, m)
	return nil
}
func (s *session) respond(id int, op, raw string) error {
	m, ok := s.requests[id]
	if !ok {
		return errors.New("unknown or resolved request")
	}
	var fields obj
	if op == "reply" {
		if json.Unmarshal([]byte(raw), &fields) != nil || fields == nil || blocked(fields) {
			return errors.New("provide a non-sensitive JSON object")
		}
	} else if raw != "" {
		return errors.New("expected only the request number")
	}
	result := obj{}
	switch m.Method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval", "execCommandApproval", "applyPatchApproval":
		if op == "reply" {
			return errors.New("use allow or deny")
		}
		decision := "decline"
		legacy := m.Method == "execCommandApproval" || m.Method == "applyPatchApproval"
		if legacy {
			decision = "abort"
		}
		if op == "allow" {
			if m.Params["grantRoot"] != nil || m.Params["networkApprovalContext"] != nil || blocked(m.Params) {
				return unsafeInput
			}
			if strings.Contains(strings.ToLower(m.Method), "command") && m.Params["command"] == nil {
				return errors.New("no command to inspect")
			}
			if !s.edit && (m.Method == "item/fileChange/requestApproval" || m.Method == "applyPatchApproval") {
				return errors.New("read-only project")
			}
			decision = "accept"
			if legacy {
				decision = "approved"
			}
		}
		result["decision"] = decision
	case "item/permissions/requestApproval":
		if op != "deny" {
			return errors.New("permission expansion unavailable")
		}
		result = obj{"permissions": obj{}, "scope": "turn"}
	case "item/tool/requestUserInput":
		answers := obj{}
		if op != "deny" {
			for _, q := range array(m.Params["questions"]) {
				k := str(as(q)["id"])
				values := array(fields[k])
				if len(values) == 0 {
					return errors.New("supply answers for each question")
				}
				for _, v := range values {
					if _, ok := v.(string); !ok {
						return errors.New("answers must be arrays of strings")
					}
				}
				answers[k] = obj{"answers": values}
			}
			if len(answers) != len(fields) {
				return errors.New("unknown question ID")
			}
		}
		result["answers"] = answers
	case "mcpServer/elicitation/request":
		if op == "deny" {
			result["action"] = "decline"
		} else if op == "reply" && m.Params["mode"] == "form" {
			result = obj{"action": "accept", "content": fields}
		} else {
			return errors.New("use a form reply or deny")
		}
	case "item/tool/call":
		if op == "deny" {
			result = obj{"success": false, "errorMessage": "Declined locally"}
		} else if op == "reply" {
			result = obj{"success": true, "structuredContent": fields}
		} else {
			return errors.New("provide a structured reply")
		}
	default:
		return errors.New("unknown request")
	}
	send := func() error {
		if _, ok := s.requests[id]; !ok {
			return errors.New("request already resolved")
		}
		delete(s.requests, id)
		return s.send(obj{"id": m.ID, "result": result})
	}
	if op == "deny" {
		return send()
	}
	return s.stage(fmt.Sprintf("Reply to %d (%s) %s", id, m.Method, jsonText(redacted(result))), send)
}

// Buffer partial lines so a credential split over multiple deltas is never
// printed piece by piece. Long lines are discarded rather than split.
func (s *session) stream(key, text string, flush bool) {
	if _, ok := s.fragments[key]; !ok && len(s.fragments) >= 64 {
		return
	}
	rest := s.fragments[key] + text
	if flush {
		rest += "\n"
	}
	for {
		line, tail, ok := strings.Cut(rest, "\n")
		if !ok {
			break
		}
		if len(line) > 16384 || strings.HasPrefix(line, "\x00") {
			s.say("  │ [long line omitted]\n")
		} else {
			s.say("  │ %s\n", redacted(line))
		}
		rest = tail
	}
	if len(rest) > 16384 {
		rest = "\x00"
	}
	if rest == "" {
		delete(s.fragments, key)
	} else {
		s.fragments[key] = rest
	}
}
func (s *session) receive(m message) error {
	if m.Method == "" {
		s.result(m)
		return nil
	}
	if len(m.ID) > 0 && string(m.ID) != "null" {
		return s.incoming(m)
	}
	if _, ok := s.cat[notice].Methods[m.Method]; !ok || strings.Contains(strings.ToLower(m.Method), "reasoning") {
		return nil
	}
	p := m.Params
	switch m.Method {
	case "account/login/completed":
		s.login = ""
		s.say("\nDevice sign-in successful  %t\n", p["success"] == true)
	case "serverRequest/resolved":
		for n, req := range s.requests {
			if string(req.ID) == jsonText(p["requestId"]) {
				delete(s.requests, n)
			}
		}
	case "item/agentMessage/delta", "item/plan/delta":
		s.stream(str(p["itemId"]), str(p["delta"]), false)
	case "turn/started":
		if str(p["threadId"]) == s.thread {
			s.turn = str(as(p["turn"])["id"])
		}
		s.say("\n[turn started]\n")
	case "turn/completed":
		for k := range s.fragments {
			s.stream(k, "", true)
		}
		turn := as(p["turn"])
		if str(turn["id"]) == s.turn {
			s.turn = ""
		}
		s.say("[turn %q]\nstudio › ", clean(str(turn["status"])))
	case "item/started", "item/completed":
		item := as(p["item"])
		if item["type"] == "reasoning" {
			return nil
		}
		if m.Method == "item/completed" {
			if k := str(item["id"]); s.fragments[k] != "" {
				s.stream(k, "", true)
			}
		}
		if s.verbose && item["type"] != "agentMessage" {
			s.say("[%s] ", m.Method)
			s.display(item)
		}
	case "error", "warning", "guardianWarning", "configWarning", "deprecationNotice":
		s.say("\n[%s] ", m.Method)
		s.display(p)
	case "command/exec/outputDelta", "process/outputDelta", "item/commandExecution/outputDelta":
		if !s.verbose {
			return nil
		}
		data := str(p["delta"])
		if raw := str(p["deltaBase64"]); raw != "" {
			b, e := base64.StdEncoding.DecodeString(raw)
			if e == nil && utf8.Valid(b) {
				data = string(b)
			}
		}
		s.stream("command-"+str(p["processId"])+"-"+strconv.Quote(str(p["itemId"])), data, false)
	default:
		if s.verbose {
			s.say("\n[%s] ", m.Method)
			s.display(p)
		}
	}
	return nil
}
