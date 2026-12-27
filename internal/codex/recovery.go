package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
)

// Receipt checks are read-only. They never start a model, open the project,
// or upload a transcript. Only the pairing that owns the thread can check it.
type ReceiptCheck struct {
	ID       string `json:"id"`
	Version  int64  `json:"version"`
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
}

type ReceiptResult struct {
	ReceiptCheck
	Verdict string `json:"verdict"`
}

const (
	ReceiptMissingHost = "missing_host"
	ReceiptAborted     = "aborted_before_tools"
	ReceiptOther       = "other"
	ReceiptUnknown     = "unknown"
	ReceiptBatch       = 8
)

func (w *Worker) recoveryMode() string {
	if !w.autonomous() || w.State == "" || w.Executable == "" {
		return ""
	}
	if w.RuntimeReady != nil && !w.RuntimeReady() {
		return "unavailable"
	}
	return "ready"
}

func (w *Worker) reportReceipts(ctx context.Context, checks []ReceiptCheck) error {
	if len(checks) == 0 || len(checks) > ReceiptBatch || w.recoveryMode() != "ready" {
		return errGateway
	}
	out := make([]ReceiptResult, 0, len(checks))
	for _, c := range checks {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		out = append(out, ReceiptResult{c, w.checkReceipt(c)})
	}
	return w.post(ctx, "recovery", out, nil)
}

var rolloutID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

func (w *Worker) checkReceipt(c ReceiptCheck) string {
	if !rolloutID.MatchString(c.ThreadID) || !rolloutID.MatchString(c.TurnID) {
		return ReceiptUnknown
	}
	root := filepath.Join(w.State, "codex", "sessions")
	if w.UseCodexProfile && w.Mode == "byos" && w.profileThread(c.ThreadID) {
		home, e := os.UserHomeDir()
		if e != nil {
			return ReceiptUnknown
		}
		root = filepath.Join(home, ".codex", "sessions")
	}
	// No caller-supplied paths. Reject symlinks, ambiguous matches and
	// truncated or oversized records rather than treating gaps as inactivity.
	names, err := fsGlobRollout(root, c.ThreadID)
	if err != nil || len(names) != 1 {
		return ReceiptUnknown
	}
	path := filepath.Join(root, names[0])
	real, err := filepath.EvalSymlinks(path)
	if err != nil || real != path {
		return ReceiptUnknown
	}
	info, err := os.Lstat(path)
	const max = 8 << 20
	if err != nil || !info.Mode().IsRegular() || info.Size() > max {
		return ReceiptUnknown
	}
	file, err := os.Open(path)
	if err != nil {
		return ReceiptUnknown
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil || !os.SameFile(info, before) || before.Size() != info.Size() {
		return ReceiptUnknown
	}
	verdict := inspectReceipt(io.LimitReader(file, max+1), c)
	after, err := file.Stat()
	if err != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return ReceiptUnknown
	}
	return verdict
}

// Use a fixed pattern relative to the private session directory so even
// metacharacters in a user's home directory have no effect.
func fsGlobRollout(root, id string) ([]string, error) {
	return fs.Glob(os.DirFS(root), "????/??/??/rollout-*-"+id+".jsonl")
}

// The pinned Codex serializer writes this failure before the code-mode
// process exists. Never search model prose, generic stderr or partial logs.
var missingHostOutput = regexp.MustCompile(`^failed to spawn code-mode host (?:/|[A-Za-z]:\\)[^\r\n]+[/\\]codex-code-mode-host(\.exe)?: host executable was not found$`)

type receiptLine struct {
	Type    string
	Payload struct {
		Type, ID, Originator, Name, Status, Role, Reason string
		Thread                                           string `json:"thread_id"`
		Turn                                             string `json:"turn_id"`
		Call                                             string `json:"call_id"`
		Output                                           json.RawMessage
		Item                                             struct{ Type string }
	}
}

// Recognize only a complete, single-turn history. Unknown native record
// kinds, a successful or unresolved tool, approvals, and earlier turns all
// disqualify an automatic retry. An empty activity preview is never proof.
func inspectReceipt(r io.Reader, c ReceiptCheck) string {
	scan := bufio.NewScanner(r)
	scan.Buffer(nil, 1<<20)
	meta, started, contextSeen, assistant := false, false, false, false
	terminal := ""
	calls := map[string]bool{}
	for scan.Scan() {
		var line receiptLine
		if json.Unmarshal(scan.Bytes(), &line) != nil {
			return ReceiptUnknown
		}
		p := line.Payload
		if terminal != "" || p.Thread != "" && p.Thread != c.ThreadID || p.Turn != "" && p.Turn != c.TurnID {
			return ReceiptOther
		}
		if !meta {
			if line.Type != "session_meta" || p.Originator != "dayguild" || p.ID != c.ThreadID {
				return ReceiptOther
			}
			meta = true
			continue
		}
		if !started {
			if line.Type != "event_msg" || p.Type != "task_started" || p.Turn != c.TurnID {
				return ReceiptOther
			}
			started = true
			continue
		}
		switch line.Type {
		case "turn_context":
			if contextSeen || p.Turn != c.TurnID {
				return ReceiptOther
			}
			contextSeen = true
		case "world_state", "token_usage_record":
		case "event_msg":
			switch p.Type {
			case "token_count", "thread_settings_applied":
			case "item_completed":
				switch p.Item.Type {
				case "UserMessage", "Reasoning":
				case "AgentMessage":
					assistant = true
				default:
					return ReceiptOther
				}
			case "task_complete", "turn_aborted":
				if p.Turn != c.TurnID || p.Type == "turn_aborted" && p.Reason != "interrupted" {
					return ReceiptOther
				}
				terminal = p.Type
			default:
				return ReceiptOther
			}
		case "response_item":
			switch p.Type {
			case "message":
				switch p.Role {
				case "developer", "system", "user":
				case "assistant":
					assistant = true
				default:
					return ReceiptOther
				}
			case "additional_tools", "configuration_update", "reasoning":
			case "custom_tool_call":
				if _, seen := calls[p.Call]; seen || p.Name != "exec" || p.Call == "" || p.Status != "completed" {
					return ReceiptOther
				}
				calls[p.Call] = false
			case "custom_tool_call_output":
				var output string
				if done, ok := calls[p.Call]; !ok || done || json.Unmarshal(p.Output, &output) != nil || !missingHostOutput.MatchString(output) {
					return ReceiptOther
				}
				calls[p.Call] = true
			default:
				return ReceiptOther
			}
		default:
			return ReceiptOther
		}
	}
	if scan.Err() != nil || !contextSeen || terminal == "" {
		return ReceiptUnknown
	}
	if len(calls) > 0 {
		for _, failed := range calls {
			if !failed {
				return ReceiptOther
			}
		}
		return ReceiptMissingHost
	}
	if terminal == "turn_aborted" && !assistant {
		return ReceiptAborted
	}
	return ReceiptOther
}
