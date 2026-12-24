// Package githubapp integrates GitHub without exposing installation credentials to
// browsers, MCP clients, repository code, or Strata's execution runner.
package githubapp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"io"
	"net/http"
	"regexp"
	"time"
)

const APIVersion = "2022-11-28" // Explicit supported contract; see docs/github.md.
var ident = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,119}$`)
var slugPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,99}$`)

type Config struct {
	TenantID      string
	PublicURL     string
	EncryptionKey []byte
	DatabaseKey   []byte // Optional SQLCipher key, independent of the credential key.
	// Test injection is code-only; production endpoints cannot be supplied by users.
	Transport http.RoundTripper
	Clock     func() time.Time
}
type App struct {
	ID            int64  `json:"id"`
	Slug          string `json:"slug"`
	ClientID      string `json:"clientId"`
	PrivateKey    string `json:"privateKey"`
	ClientSecret  string `json:"clientSecret"`
	WebhookSecret string `json:"webhookSecret"`
	Mode          string `json:"mode"`
	Security      bool   `json:"security"`
}
type Installation struct {
	AccessVersion int64             `json:"accessVersion"`
	CheckedAt     int64             `json:"checkedAt"`
	ID            int64             `json:"id"`
	Account       string            `json:"account"`
	Active        bool              `json:"active"`
	Permissions   map[string]string `json:"permissions"`
}
type Repository struct {
	AccessVersion  int64             `json:"accessVersion"`
	CheckedAt      int64             `json:"checkedAt"`
	ID             int64             `json:"id"`
	InstallationID int64             `json:"installationId"`
	FullName       string            `json:"fullName"`
	Description    string            `json:"description"`
	URL            string            `json:"url"`
	DefaultBranch  string            `json:"defaultBranch"`
	Private        bool              `json:"private"`
	Archived       bool              `json:"archived"`
	Active         bool              `json:"active"`
	Topics         []string          `json:"topics"`
	BaseIDs        []string          `json:"baseIds"`
	Attributes     map[string]string `json:"attributes"`
	Actions        []string          `json:"actions,omitempty"`
	LastSync       string            `json:"lastSync"`
}
type Object struct {
	RepoID    int64           `json:"repoId"`
	Kind      string          `json:"kind"`
	ID        string          `json:"id"`
	Number    int64           `json:"number"`
	Title     string          `json:"title"`
	State     string          `json:"state"`
	URL       string          `json:"url"`
	Author    string          `json:"author"`
	UpdatedAt string          `json:"updatedAt"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}
type Grant struct {
	UserID string `json:"userId"`
	RepoID int64  `json:"repoId"` // 0 = every connected repository in this tenant.
	Role   string `json:"role"`
}
type Condition struct {
	Left   string   `json:"left"` // subject.team, resource.environment, context.action
	Op     string   `json:"op"`   // eq, neq, in, exists; absent attributes never match.
	Value  string   `json:"value,omitempty"`
	Values []string `json:"values,omitempty"`
	Right  string   `json:"right,omitempty"` // Compare two trusted attributes.
}
type Policy struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Effect     string      `json:"effect"` // allow or deny; deny wins.
	Actions    []string    `json:"actions"`
	RepoID     int64       `json:"repoId"`
	UserID     string      `json:"userId,omitempty"`
	Conditions []Condition `json:"conditions"`
}
type IAM struct {
	Version    int64                        `json:"version"`
	Grants     []Grant                      `json:"grants"`
	Policies   []Policy                     `json:"policies"`
	Attributes map[string]map[string]string `json:"attributes"`
}
type Link struct {
	RecordID   string `json:"recordId"`
	RepoID     int64  `json:"repoId"`
	Kind       string `json:"kind"`
	ExternalID string `json:"externalId"`
}
type Task struct {
	NextPath   string `json:"nextPath,omitempty"`
	Generation string `json:"generation"`
	ID         string `json:"id"`
	RepoID     int64  `json:"repoId"`
	Kind       string `json:"kind"`
	Path       string `json:"path"`
	Page       int    `json:"page"`
	Attempts   int    `json:"attempts"`
	State      string `json:"state"`
	Due        int64  `json:"due"`
	Error      string `json:"error"`
}
type Event struct {
	ReadAction string `json:"readAction"`
	ID         string `json:"id"`
	RepoID     int64  `json:"repoId"`
	Type       string `json:"type"`
	Action     string `json:"action"`
	Actor      string `json:"actor"`
	Title      string `json:"title"`
	At         string `json:"at"`
}
type Page struct {
	Items  []Object `json:"items"`
	Total  int64    `json:"total"`
	Offset int      `json:"offset"`
	Limit  int      `json:"limit"`
}
type Args struct {
	RepoID    int64           `json:"repoId"`
	Kind      string          `json:"kind"`
	ID        string          `json:"id"`
	Number    int64           `json:"number"`
	Search    string          `json:"search"`
	State     string          `json:"state"`
	Limit     int             `json:"limit"`
	Offset    int             `json:"offset"`
	BaseID    string          `json:"baseId"`
	RecordID  string          `json:"recordId"`
	Action    string          `json:"action"`
	RequestID string          `json:"requestId"`
	Data      json.RawMessage `json:"data"`
}

func decode[T any](b []byte) (T, error) {
	var v T
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if e := d.Decode(&v); e != nil {
		return v, core.Bad("Invalid request: " + e.Error())
	}
	if d.Decode(new(any)) != io.EOF {
		return v, core.Bad("Only one JSON object is allowed.")
	}
	return v, nil
}
func jsonText(v any) string {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return string(b)
}
func obj(b []byte) map[string]any {
	var m map[string]any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	_ = d.Decode(&m)
	if m == nil {
		return map[string]any{}
	}
	return m
}
func m(v any) map[string]any {
	x, _ := v.(map[string]any)
	if x == nil {
		return map[string]any{}
	}
	return x
}
func str(v any) string { s, _ := v.(string); return s }
func num(v any) int64 {
	switch n := v.(type) {
	case json.Number:
		i, _ := n.Int64()
		return i
	case float64:
		return int64(n)
	case int64:
		return n
	}
	return 0
}
func boolean(v any) bool { b, _ := v.(bool); return b }
func arr(v any) []any    { a, _ := v.([]any); return a }
func stringsOf(v any) []string {
	a := []string{}
	for _, x := range arr(v) {
		if s := str(x); s != "" {
			a = append(a, s)
		}
	}
	return a
}
func contains(a []string, v string) bool {
	for _, s := range a {
		if s == v {
			return true
		}
	}
	return false
}
func externalID(v map[string]any) string {
	if n := num(v["id"]); n > 0 {
		return fmt.Sprint(n)
	}
	if s := str(v["sha"]); s != "" {
		return s
	}
	return str(v["name"])
}
func bounded(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
