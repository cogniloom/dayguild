package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/integrations"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// Register the same typed commands for HTTP schema discovery and MCP.
func init() {
	operations = append(operations, operation{"agentRuns.attempts", "Read authorized persisted attempt history for a run.", "read", core.SharedGetInput{}, []string{"id"}})

	operations = append(operations, operation{"inbox.convert", "Link intake to authorized work or create a task while preserving provenance.", "write", core.SharedInboxInput{}, []string{"id", "version"}})

	operations = append(operations,
		operation{"inbox.resolve", "Resolve linked intake after recording evidence and a recovery check.", "write", struct {
			ID       string `json:"id"`
			Version  int64  `json:"version"`
			RecordID string `json:"recordId"`
			Payload  struct {
				Evidence      string `json:"evidence"`
				RecoveryCheck string `json:"recoveryCheck"`
			} `json:"payload"`
		}{}, []string{"id", "version", "recordId", "payload"}},
		operation{"agentRuns.reconcile", "Record verified provider evidence for an uncertain attempt. Requires a human browser session. Confirmed completion returns to review.", "write", struct {
			ID        string `json:"id"`
			Version   int64  `json:"version"`
			AttemptID string `json:"attemptId"`
			Outcome   string `json:"outcome"`
			Evidence  string `json:"evidence"`
		}{}, []string{"id", "version", "attemptId", "outcome", "evidence"}},
		operation{"planning.list", "List authorized proposal metadata.", "read", core.SharedListInput{}, []string{"baseId"}},
		operation{"planning.get", "Read an authorized proposal and its operations.", "read", core.SharedGetInput{}, []string{"id"}})

	operations = append(operations, operation{"todoist.reconcile", "Reconcile an uncertain personal export using its current version and remote evidence.", "write", struct {
		ID           string `json:"id"`
		Version      int64  `json:"version"`
		RemoteTaskID string `json:"remoteTaskId"`
		Outcome      string `json:"outcome"`
	}{}, []string{"id", "version", "outcome"}})

	operations = append(operations, operation{"todoist.export", "Explicitly export an authorized personal action. Uncertain results require reconciliation.", "write", struct {
		BaseID       string `json:"baseId"`
		RecordID     string `json:"recordId"`
		ConnectionID string `json:"connectionId"`
	}{}, []string{"baseId", "recordId", "connectionId"}})

	for _, prefix := range []string{"brands", "assets", "roles", "agentConnections", "skills", "conversations", "inbox", "agentRuns", "todoist"} {
		operations = append(operations,
			operation{prefix + ".list", "List currently authorized shared work metadata.", "read", core.SharedListInput{}, []string{"baseId"}},
			operation{prefix + ".get", "Read currently authorized shared work and evidence.", "read", core.SharedGetInput{}, []string{"id"}})
		if prefix != "inbox" && prefix != "agentRuns" && prefix != "todoist" {
			access := "write"
			if prefix == "agentConnections" {
				access = "admin"
			}
			operations = append(operations, operation{prefix + ".save", "Save version-checked shared work.", access, core.SharedWriteInput{}, []string{"baseId", "version", "payload"}})
		}
	}
	for _, op := range []string{"assets.revise", "assets.comment", "assets.review", "conversations.message"} {
		operations = append(operations, operation{op, "Append authorized shared content.", "write", core.SharedWriteInput{}, []string{"baseId", "parentId", "version", "payload"}})
	}
	for _, op := range []string{"assets.archive", "agentRuns.cancel", "agentRuns.retry"} {
		operations = append(operations, operation{op, "Version-checked shared work transition.", "write", core.SharedVersionInput{}, []string{"id", "version"}})
	}
}

func (s *Server) sharedDownload(w http.ResponseWriter, r *http.Request, p core.Principal) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(405)
		return
	}
	input, _ := json.Marshal(core.SharedGetInput{ID: r.URL.Query().Get("id")})
	result, err := s.Service.SharedCommand(p, "assets.get", input)
	if err != nil {
		problem(w, err)
		return
	}
	view, ok := result.(core.SharedView)
	if !ok {
		problem(w, core.Bad("Asset content is unavailable."))
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="asset.txt"`)
	w.Header().Set("Cache-Control", "no-store")
	if strings.HasPrefix(view.Content, "data:") {
		if comma := strings.Index(view.Content, ","); comma >= 0 && strings.HasSuffix(view.Content[:comma], ";base64") {
			decoded, err := base64.StdEncoding.DecodeString(view.Content[comma+1:])
			if err == nil {
				_, _ = w.Write(decoded)
				return
			}
		}
	}
	fmt.Fprint(w, view.Content)
}

// SharedIntegrationConfig is a server-owned tenant configuration, never a client input.
type SharedIntegrationConfig struct {
	TenantID string                         `json:"tenantId"`
	Intake   map[string]SharedIntakeConfig  `json:"intake"`
	Todoist  map[string]SharedTodoistConfig `json:"todoist"`
}
type SharedIntakeConfig struct {
	BaseID string   `json:"baseId"`
	UserID string   `json:"userId"`
	Keys   []string `json:"keys"`
}
type SharedTodoistConfig struct {
	UserID string `json:"userId"`
	Token  string `json:"token"`
}

func loadSharedConfig(path string, tenant string) (*SharedIntegrationConfig, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("shared integration config must be owner-only")
	}
	var c SharedIntegrationConfig
	d := json.NewDecoder(io.LimitReader(f, 1<<20))
	d.DisallowUnknownFields()
	if err = d.Decode(&c); err != nil {
		return nil, err
	}
	if c.TenantID != tenant || tenant == "" {
		return nil, fmt.Errorf("shared integration config tenant mismatch")
	}
	return &c, nil
}
func (s *Server) sharedIntake(w http.ResponseWriter, r *http.Request) bool {
	const prefix = "/api/v1/intake/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return true
	}
	id := strings.TrimPrefix(r.URL.Path, prefix)
	if s.sharedConfig == nil {
		problem(w, core.Missing())
		return true
	}
	cfg, ok := s.sharedConfig.Intake[id]
	if !ok {
		problem(w, core.Missing())
		return true
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, integrations.MaxIntakeBytes))
	if err != nil {
		problem(w, core.Bad("Intake exceeds request limit."))
		return true
	}
	keys := [][]byte{}
	for _, k := range cfg.Keys {
		keys = append(keys, []byte(k))
	}
	envelope, err := integrations.VerifyIntake(raw, r.Header.Get("X-Strata-Timestamp"), r.Header.Get("X-Strata-Nonce"), r.Header.Get("X-Strata-Signature"), keys, time.Now())
	if err != nil {
		problem(w, &core.Problem{Status: 401, Message: "Invalid intake authentication or envelope."})
		return true
	}
	p, _, err := s.Service.LocalIdentity(cfg.UserID)
	p.TenantID = s.Service.TenantID
	if err != nil {
		problem(w, err)
		return true
	}
	result, err := s.Service.PersistSharedIntake(p, cfg.BaseID, id, r.Header.Get("X-Strata-Nonce"), envelope)
	if err != nil {
		problem(w, err)
	} else {
		write(w, 200, result)
	}
	return true
}
func (s *Server) todoistExport(ctx context.Context, p core.Principal, raw json.RawMessage) (any, error) {
	var a struct {
		BaseID       string `json:"baseId"`
		RecordID     string `json:"recordId"`
		ConnectionID string `json:"connectionId"`
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if err := d.Decode(&a); err != nil {
		return nil, core.Bad("Invalid export input.")
	}
	if s.sharedConfig == nil {
		return nil, core.Bad("Todoist is not configured.")
	}
	cfg, ok := s.sharedConfig.Todoist[a.ConnectionID]
	if !ok || cfg.UserID != p.ID {
		return nil, core.Forbidden()
	}
	recordInput, _ := json.Marshal(core.SharedGetInput{ID: a.RecordID})
	recordResult, err := s.Service.ExecuteContext(ctx, p, "records.get", recordInput)
	if err != nil {
		return nil, err
	}
	encoded, _ := json.Marshal(recordResult)
	var recordEnvelope struct {
		Record struct {
			Title  string `json:"title"`
			BaseID string `json:"baseId"`
		} `json:"record"`
	}
	if json.Unmarshal(encoded, &recordEnvelope) != nil || recordEnvelope.Record.BaseID != a.BaseID || recordEnvelope.Record.Title == "" {
		return nil, core.Forbidden()
	}
	reservation, err := s.Service.PersistTodoistMapping(p, a.BaseID, a.RecordID, "", "uncertain")
	if err != nil {
		return nil, err
	}
	task, err := (integrations.TodoistClient{Token: cfg.Token, HTTPClient: s.todoistHTTPClient}).Export(ctx, reservation.ID, integrations.TodoistExport{Content: recordEnvelope.Record.Title})
	if err != nil {
		return map[string]any{"mapping": reservation, "state": "uncertain", "message": "Remote export could not be confirmed. Reconcile this mapping before another export."}, nil
	}
	return s.Service.ReconcileTodoistMapping(p, reservation.ID, reservation.Version, task.ID, "confirmed")
}

func (s *Server) todoistReconcile(p core.Principal, raw json.RawMessage) (any, error) {
	var a struct {
		ID           string `json:"id"`
		Version      int64  `json:"version"`
		RemoteTaskID string `json:"remoteTaskId"`
		Outcome      string `json:"outcome"`
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if err := d.Decode(&a); err != nil {
		return nil, core.Bad("Invalid reconciliation input.")
	}
	return s.Service.ReconcileTodoistMapping(p, a.ID, a.Version, a.RemoteTaskID, a.Outcome)
}
