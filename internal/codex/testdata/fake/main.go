// Test-only stdio peer. Build explicitly under a disposable PATH, never as the
// installed Codex CLI. It cannot grant real access or accept API credentials.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type dict = map[string]any

// Echo the MCP settings passed to the disposable peer so the real worker
// can verify its effective server configuration. Never resolve a bearer.
func mcpSettings() dict {
	servers := dict{}
	for _, arg := range os.Args[2:] {
		settings, ok := strings.CutPrefix(arg, "mcp_servers={")
		if !ok {
			continue
		}
		name, fields, ok := strings.Cut(settings, "={")
		if !ok {
			continue
		}
		server := dict{"enabled": true}
		for _, key := range []string{"enabled", "url", "bearer_token_env_var", "enabled_tools"} {
			_, raw, found := strings.Cut(fields, key+"=")
			if found {
				var value any
				if json.NewDecoder(strings.NewReader(raw)).Decode(&value) == nil {
					server[key] = value
				}
			}
		}
		servers[name] = server
	}
	return servers
}

func main() {
	if len(os.Args) < 2 || os.Args[1] != "app-server" {
		os.Exit(1)
	}
	marker := filepath.Join(os.Getenv("CODEX_HOME"), "simulated-login")
	input := json.NewDecoder(os.Stdin)
	output := json.NewEncoder(os.Stdout)
	send := func(m dict) {
		if output.Encode(m) != nil {
			os.Exit(1)
		}
	}
	note := func(method string, p dict) { send(dict{"method": method, "params": p}) }
	for {
		var r struct {
			ID     int
			Method string
			Params dict
		}
		if input.Decode(&r) != nil {
			return
		}
		answer := dict{}
		switch r.Method {
		case "initialize":
			answer["userAgent"] = "dayguild-offline-fake"
		case "initialized":
			continue
		case "config/read":
			answer["config"] = dict{"mcp_servers": mcpSettings()}
		case "account/read":
			answer["requiresOpenaiAuth"] = true
			if _, err := os.Stat(marker); err == nil {
				answer["account"] = dict{"type": "chatgpt", "planType": "plus"}
			}
		case "account/login/start":
			if r.Params["type"] != "chatgptDeviceCode" {
				return
			}
			send(dict{"id": r.ID, "result": dict{"type": "chatgptDeviceCode", "verificationUrl": "https://auth.openai.com/codex/device", "userCode": "TEST-ONLY", "loginId": "fake"}})
			time.Sleep(4 * time.Second)
			if os.WriteFile(marker, []byte("simulation"), 0600) != nil {
				return
			}
			note("account/login/completed", dict{"loginId": "fake", "success": true})
			continue
		case "account/logout":
			os.Remove(marker)
		case "account/login/cancel":
			answer["status"] = "canceled"
		case "model/list":
			answer["data"] = []dict{{"model": "offline-test", "displayName": "Simulated Codex", "isDefault": true, "defaultReasoningEffort": "medium", "supportedReasoningEfforts": []dict{{"reasoningEffort": "medium"}}}}
		case "account/rateLimits/read":
			answer["rateLimits"] = dict{"primary": dict{"usedPercent": 12, "windowDurationMins": 300}}
		case "hooks/list":
			answer["data"] = []dict{{"hooks": []dict{{"eventName": "sessionStart", "trustStatus": "trusted", "enabled": true, "command": "/tmp/local-private"}}}}
		case "skills/list":
			answer["data"] = []dict{{"skills": []dict{{"name": "design", "enabled": true, "path": "/tmp/local-private"}}}}
		case "plugin/installed":
			answer["marketplaces"] = []dict{}
		case "app/installed", "mcpServerStatus/list", "permissionProfile/list", "modelProvider/list", "experimentalFeature/list":
			answer["data"] = []dict{{"name": "Sample entry", "enabled": true, "allowed": true, "isEnabled": true}}
		case "thread/fork":
			answer["thread"] = dict{"id": "branch-1"}
		case "thread/archive", "thread/unarchive", "thread/name/set", "thread/goal/set", "thread/goal/clear":
		case "thread/compact/start":
			note("turn/completed", dict{"threadId": r.Params["threadId"], "turn": dict{"id": "compact-turn", "status": "completed"}})
		case "thread/resume":
			answer["thread"] = dict{"id": r.Params["threadId"]}
		case "thread/start":
			answer["thread"] = dict{"id": fmt.Sprintf("thread-%d", time.Now().UnixNano())}
		case "turn/start":
			tid := fmt.Sprintf("turn-%d", time.Now().UnixNano())
			send(dict{"id": r.ID, "result": dict{"turn": dict{"id": tid}}})
			text := "Simulated subscription reply. What would you like to plan?"
			if strings.Contains(fmt.Sprint(r.Params["input"]), "exercise live controls") {
				thread := r.Params["threadId"]
				note("turn/plan/updated", dict{"threadId": thread, "turnId": tid, "plan": []dict{{"step": "Prepare a draft", "status": "inProgress"}}})
				var control struct {
					ID             int
					Method         string
					Params, Result dict
				}
				if input.Decode(&control) != nil || control.Method != "turn/steer" || control.Params["expectedTurnId"] != tid {
					return
				}
				send(dict{"id": control.ID, "result": dict{"turnId": tid}})
				send(dict{"id": 985, "method": "item/tool/requestUserInput", "params": dict{"threadId": thread, "turnId": tid, "questions": []dict{{"id": "color", "header": "Design", "question": "Which color?"}}}})
				if input.Decode(&control) != nil || control.ID != 985 || !strings.Contains(fmt.Sprint(control.Result["answers"]), "amber") {
					return
				}
				text = "Guidance and choice accepted"
			}
			if r.Params["outputSchema"] != nil {
				text = `{"outcome":"block","text":"Simulation only. Awaiting human review.","handoff":""}`
			}
			note("item/completed", dict{"threadId": r.Params["threadId"], "turnId": tid, "item": dict{"type": "agentMessage", "phase": "final_answer", "text": text}})
			note("turn/completed", dict{"threadId": r.Params["threadId"], "turn": dict{"id": tid, "status": "completed"}})
			continue
		case "turn/interrupt":
		default:
			return
		}
		send(dict{"id": r.ID, "result": answer})
	}
}
