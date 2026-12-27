package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"strings"
)

const (
	elicitationMethod = "mcpServer/elicitation/request"
	permissionsMethod = "item/permissions/requestApproval"
)

func (s *server) declineRequest(ctx context.Context, m message) error {
	result := object{"action": "decline"}
	if m.Method == permissionsMethod {
		// Never extend the sandbox, even for one turn.
		result = object{"permissions": object{}, "scope": "turn"}
	}
	return s.send(ctx, object{"id": m.ID, "result": result})
}

type elicitation struct {
	ThreadID, TurnID, EnvironmentID string
	Mode, ServerName, Message       string
	Meta                            json.RawMessage `json:"_meta"`
	RequestedSchema                 struct {
		Schema     string `json:"$schema"`
		Type       string
		Required   []string
		Properties map[string]struct {
			Type, Title, Description string
			Enum                     []string
		}
	}
}

// A connector can supply arbitrary text. Accept only short plain choices and
// simple scalar arguments. URLs, paths, credentials and opaque values stay local.
var plainMCPText = regexp.MustCompile(`^[\pL\pN _,'()-]+$`)
var privateMCPText = regexp.MustCompile(`(?i)(pass(word|wd|code|phrase)|secret|token|key|auth|otp|credential|cookie|login|sign[ _-]?in|bearer|private|verification|pin\b|session|scope|permission|grant|persistent|always allow|sk-|[0-9]{6}|[a-z0-9]{25})`)

func safeMCPText(v string) bool {
	return v != "" && len(v) <= 192 && strings.TrimSpace(v) == v && plainMCPText.MatchString(v) && !privateMCPText.MatchString(v)
}

func (p elicitation) toolQuestion() string {
	// Ignore connector-supplied descriptions and display overrides. Show
	// the actual tool name and every argument, or decline the request.
	var meta struct {
		Kind   string `json:"codex_approval_kind"`
		Tool   string `json:"tool_name"`
		Params object `json:"tool_params"`
	}
	decoder := json.NewDecoder(bytes.NewReader(p.Meta))
	decoder.UseNumber()
	if decoder.Decode(&meta) != nil || meta.Kind != "mcp_tool_call" || !identifier.MatchString(meta.Tool) || !safeMCPText(meta.Tool) {
		return ""
	}
	if meta.Params == nil || len(p.RequestedSchema.Properties) != 0 || len(p.RequestedSchema.Required) != 0 {
		return ""
	}
	for name, value := range meta.Params {
		if !identifier.MatchString(name) || !safeMCPText(name) {
			return ""
		}
		switch v := value.(type) {
		case bool, nil:
		case json.Number:
			if len(v) > 5 {
				return ""
			}
		case string:
			if !safeMCPText(v) {
				return ""
			}
		default:
			return ""
		}
	}
	params, err := json.Marshal(meta.Params)
	if err != nil || len(params) > 384 {
		return ""
	}
	question := "Allow " + p.ServerName + " to run " + meta.Tool + " once"
	if len(meta.Params) > 0 {
		question += " with " + string(params)
	}
	return question + "?"
}

// Build the complete set of native responses locally. The gateway may only
// return one of the displayed choices, never arbitrary content or grants.
func (t *liveTurn) askElicitation(m message, task bool) bool {
	if t.question != nil || len(m.Params) > 16384 {
		return false
	}
	var p elicitation
	decoder := json.NewDecoder(bytes.NewReader(m.Params))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&p) != nil || p.Mode != "form" || !identifier.MatchString(p.ServerName) || !safeMCPText(p.ServerName) {
		return false
	}
	if p.RequestedSchema.Type != "object" || p.RequestedSchema.Properties == nil {
		return false
	}
	q := PromptQuestion{ID: "mcp", Header: "MCP · " + p.ServerName, Options: []Choice{{Label: "Decline"}}}
	choices := map[string]object{"Decline": {"action": "decline"}}
	add := func(label string, content object) {
		q.Options = append(q.Options, Choice{Label: label})
		choices[label] = object{"action": "accept", "content": content}
	}
	if p.Meta != nil && string(p.Meta) != "null" {
		q.Question = p.toolQuestion()
		if q.Question == "" {
			return false
		}
		add("Approve once", object{})
	} else {
		// No URL flows, verification challenges, free text or hidden defaults.
		msg := strings.TrimSuffix(strings.TrimSuffix(p.Message, "?"), ".")
		if !safeMCPText(msg) || len(p.RequestedSchema.Properties) != 1 {
			return false
		}
		for name, field := range p.RequestedSchema.Properties {
			required := p.RequestedSchema.Required
			if !identifier.MatchString(name) || !safeMCPText(name) || len(required) > 0 && (len(required) != 1 || required[0] != name) {
				return false
			}
			q.Question = msg
			for _, text := range []string{field.Title, field.Description} {
				if text != "" {
					text = strings.TrimSuffix(strings.TrimSuffix(text, "?"), ".")
					if !safeMCPText(text) {
						return false
					}
					q.Question += ". " + text
				}
			}
			q.Question += ". What should I send to " + p.ServerName + " for " + name + "?"
			switch {
			case field.Type == "boolean" && len(field.Enum) == 0:
				add("Yes", object{name: true})
				add("No", object{name: false})
			case field.Type == "string" && len(field.Enum) > 0 && len(field.Enum) <= 7:
				for _, value := range field.Enum {
					if !safeMCPText(value) || choices[value] != nil || strings.EqualFold(value, "Decline") {
						return false
					}
					add(value, object{name: value})
				}
			default:
				return false
			}
		}
	}
	if task {
		q.Question = "Tried: The connector paused to request confirmation.\nOnly you: Only you can authorize this reply.\nQuestion: " + q.Question
	}
	if !t.askMember(m.ID, q) {
		return false
	}
	t.elicitation = choices
	return true
}
