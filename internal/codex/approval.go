package codex

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
)

const approvalMethod = "item/commandExecution/requestApproval"

// Only the managed human checkpoint is eligible. A denial by the automatic
// reviewer is final. No policy amendments or session grants are offered.
type HumanCommand struct {
	Command       string `json:"command"`
	Cwd           string `json:"cwd"`
	Reason        string `json:"reason,omitempty"`
	EnvironmentID string `json:"environmentId,omitempty"`
}

var credentialPattern = regexp.MustCompile(`(?i)(authorization:|bearer\s+|-----BEGIN .*PRIVATE KEY|://[^/\s]+@|(?:password|passwd|secret|token|api[_-]?key)\s*[=: ]\s*\S|sk-[a-zA-Z0-9_-]{16,})`)

func (a HumanCommand) Valid() bool {
	if strings.TrimSpace(a.Command) == "" || strings.TrimSpace(a.Cwd) == "" || len(a.Command) > 8192 || len(a.Cwd) > 2048 || len(a.Reason) > 2048 || len(a.EnvironmentID) > 256 {
		return false
	}
	for _, v := range []string{a.Command, a.Cwd, a.Reason, a.EnvironmentID} {
		if credentialPattern.MatchString(v) || strings.ContainsFunc(v, func(r rune) bool { return unicode.Is(unicode.Cf, r) || unicode.IsControl(r) && r != '\n' && r != '\t' }) {
			return false
		}
	}
	return true
}

func (a HumanCommand) Prompt() PromptQuestion {
	return PromptQuestion{ID: "command", Header: "Codex approval", Question: "Allow this command once?", Options: []Choice{{Label: "Decline"}, {Label: "Approve once"}}}
}

func (t *liveTurn) askApproval(m message) bool {
	var p struct {
		HumanCommand
		Kind, ItemID           string
		NetworkApprovalContext json.RawMessage
	}
	if t.question != nil || requestName(m.ID) == "" || json.Unmarshal(m.Params, &p) != nil || p.Kind != "humanCommand" || p.ItemID == "" || !p.Valid() || len(p.NetworkApprovalContext) > 0 && string(p.NetworkApprovalContext) != "null" {
		return false
	}
	if !t.askMember(m.ID, p.Prompt()) {
		return false
	}
	t.question.Approval = &p.HumanCommand
	return true
}

// A native request ID can be replayed. Each presentation gets a fresh
// member-facing ID. Only this process knows the original JSON-RPC ID.
func (t *liveTurn) askMember(id json.RawMessage, question PromptQuestion) bool {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil || !t.ask(id, []PromptQuestion{question}) {
		return false
	}
	t.question.RequestID = hex.EncodeToString(nonce[:])
	return true
}
