package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

type Meta struct {
	ID        string `json:"id"`
	Version   int64  `json:"version"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

func (m *Meta) Metadata() *Meta { return m }

type Entity interface{ Metadata() *Meta }

func ID() string {
	var b [12]byte
	if _, e := rand.Read(b[:]); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b[:])
}
func Now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

type Problem struct {
	Status  int
	Message string
}

func (e *Problem) Error() string { return e.Message }
func Bad(s string) error         { return &Problem{400, s} }
func Forbidden() error           { return &Problem{403, "You do not have permission to perform this action."} }
func Missing() error             { return &Problem{404, "This item no longer exists or is unavailable."} }
func Conflict() error {
	return &Problem{409, "This item changed since you opened it. Refresh and try again; your changes have not overwritten anyone else's."}
}
func StatusOf(e error) int {
	var p *Problem
	if errors.As(e, &p) {
		return p.Status
	}
	return 500
}
func clone[T any](v T) T { b, _ := json.Marshal(v); var r T; _ = json.Unmarshal(b, &r); return r }
func decode[T any](b json.RawMessage) (*T, error) {
	if len(b) == 0 {
		return nil, Missing()
	}
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, fmt.Errorf("stored data: %w", err)
	}
	return &v, nil
}

type Status struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Color    string `json:"color"`
	Category string `json:"category"`
	WIP      int    `json:"wip"`
}
type Field struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Type          string   `json:"type"`
	Required      bool     `json:"required"`
	Options       []string `json:"options"`
	Formula       string   `json:"formula"`
	RelationField string   `json:"relationField"`
	TargetField   string   `json:"targetField"`
	Aggregate     string   `json:"aggregate"`
}
type Base struct {
	Meta
	Paused      bool                `json:"paused"`
	CanPause    *bool               `json:"canPause,omitempty"` // current principal only, never persisted
	FieldAccess *FieldAccess        `json:"fieldAccess,omitempty"`
	Name        string              `json:"name"`
	Description string              `json:"description"`
	Kind        string              `json:"kind"`
	Prefix      string              `json:"prefix"`
	ParentID    string              `json:"parentId"`
	Color       string              `json:"color"`
	Budget      float64             `json:"budget"`
	Currency    string              `json:"currency"`
	Statuses    []Status            `json:"statuses"`
	Types       []string            `json:"types"`
	Fields      []Field             `json:"fields"`
	Transitions map[string][]string `json:"transitions"`
	Archived    bool                `json:"archived"`
}
type Record struct {
	Meta
	FieldAccess *FieldAccess   `json:"fieldAccess,omitempty"`
	BaseID      string         `json:"baseId"`
	Key         string         `json:"key"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	Kind        string         `json:"kind"`
	Status      string         `json:"status"`
	Priority    string         `json:"priority"`
	ParentID    string         `json:"parentId"`
	Assignees   []string       `json:"assignees"`
	Estimate    float64        `json:"estimate"`
	Start       string         `json:"start"`
	NotBefore   string         `json:"notBefore"`
	Due         string         `json:"due"`
	Deadline    string         `json:"deadline"`
	Progress    float64        `json:"progress"`
	Fields      map[string]any `json:"fields"`
	Tags        []string       `json:"tags"`
	Position    float64        `json:"position"`
	Archived    bool           `json:"archived"`
}
type Dependency struct {
	Meta
	From string `json:"from"`
	To   string `json:"to"`
	Lag  int    `json:"lag"`
}
type Filter struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value any    `json:"value"`
}
type View struct {
	Meta
	BaseID          string   `json:"baseId"`
	Name            string   `json:"name"`
	Type            string   `json:"type"`
	Columns         []string `json:"columns"`
	Filters         []Filter `json:"filters"`
	GroupBy         string   `json:"groupBy"`
	SortBy          string   `json:"sortBy"`
	SortDir         string   `json:"sortDir"`
	Density         string   `json:"density"`
	IncludeChildren bool     `json:"includeChildren"`
	ShowArchived    bool     `json:"showArchived"`
	Locked          bool     `json:"locked"`
}
type Leave struct {
	Start string `json:"start"`
	End   string `json:"end"`
	Note  string `json:"note"`
}
type Resource struct {
	Meta
	FieldAccess *FieldAccess `json:"fieldAccess,omitempty"`
	Name        string       `json:"name"`
	Role        string       `json:"role"`
	Kind        string       `json:"kind"`
	UserID      string       `json:"userId"`
	Color       string       `json:"color"`
	HoursPerDay float64      `json:"hoursPerDay"`
	Weekdays    []int        `json:"weekdays"`
	Rate        float64      `json:"rate"`
	Skills      []string     `json:"skills"`
	Leave       []Leave      `json:"leave"`
	Archived    bool         `json:"archived"`
}
type TimeEntry struct {
	Meta
	RecordID   string  `json:"recordId"`
	ResourceID string  `json:"resourceId"`
	Date       string  `json:"date"`
	Hours      float64 `json:"hours"`
	Note       string  `json:"note"`
}
type Comment struct {
	Meta
	RecordID string `json:"recordId"`
	AuthorID string `json:"authorId"`
	Body     string `json:"body"`
}
type Rule struct {
	Meta
	BaseID      string   `json:"baseId"`
	Name        string   `json:"name"`
	Enabled     bool     `json:"enabled"`
	Trigger     string   `json:"trigger"`
	Conditions  []Filter `json:"conditions"`
	ActionField string   `json:"actionField"`
	ActionValue any      `json:"actionValue"`
}
type Document struct {
	Meta
	BaseID string `json:"baseId"`
	Title  string `json:"title"`
	Body   string `json:"body"`
}
type User struct {
	Meta
	ReviewerProjectID   string `json:"reviewerProjectId,omitempty"`
	SourceAccess        bool   `json:"sourceAccess,omitempty"`
	Name                string `json:"name"`
	Email               string `json:"email"`
	Role                string `json:"role"`
	PasswordHash        string `json:"passwordHash,omitempty"`
	Disabled            bool   `json:"disabled"`
	MembershipKind      string `json:"membershipKind,omitempty"`
	MembershipExpiresAt string `json:"membershipExpiresAt,omitempty"`
}
type Token struct {
	Meta
	Name      string `json:"name"`
	UserID    string `json:"userId"`
	Scope     string `json:"scope"`
	Hash      string `json:"hash,omitempty"`
	ExpiresAt string `json:"expiresAt"`
}
type Principal struct {
	reviewerSubmission bool   // only for checking explicit denies on reviewer intake
	ReviewerProjectID  string `json:"reviewerProjectId,omitempty"`
	SourceAccess       bool   `json:"sourceAccess,omitempty"`
	guildMCP           *guildMCPLease
	readContext        context.Context
	LinkedSession      bool   `json:"-"`
	UserVersion        int64  `json:"-"`
	TokenID            string `json:"-"`
	// IdentityRole records the local role before an API-token scope ceiling.
	IdentityRole string `json:"-"`
	TenantID     string `json:"tenantId,omitempty"`
	SessionID    string `json:"-"`
	TokenScope   string `json:"-"`
	ID           string `json:"id"`
	Name         string `json:"name"`
	Email        string `json:"email"`
	Role         string `json:"role"`
}

func (p Principal) CanWrite() bool {
	return p.Role == "admin" || p.Role == "editor" || p.Role == "member"
}
func (p Principal) IsAdmin() bool { return p.Role == "admin" }

type Step struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Stage   string `json:"stage"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}
type Pipeline struct {
	Meta
	Name           string `json:"name"`
	BaseID         string `json:"baseId"`
	Repository     string `json:"repository"`
	Ref            string `json:"ref"`
	Environment    string `json:"environment"`
	Steps          []Step `json:"steps"`
	Enabled        bool   `json:"enabled"`
	WebhookEnabled bool   `json:"webhookEnabled"`
}
type StepResult struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Stage      string `json:"stage"`
	Status     string `json:"status"`
	ExitCode   int    `json:"exitCode"`
	Log        string `json:"log"`
	StartedAt  string `json:"startedAt"`
	FinishedAt string `json:"finishedAt"`
}
type Run struct {
	Meta
	PipelineID      string       `json:"pipelineId"`
	Pipeline        Pipeline     `json:"pipeline"`
	RecordID        string       `json:"recordId"`
	ActorID         string       `json:"actorId"`
	ApprovedBy      string       `json:"approvedBy"`
	Status          string       `json:"status"`
	Commit          string       `json:"commit"`
	Results         []StepResult `json:"results"`
	Worker          string       `json:"worker"`
	LeaseHash       string       `json:"leaseHash,omitempty"`
	LeaseUntil      string       `json:"leaseUntil"`
	StartedAt       string       `json:"startedAt"`
	FinishedAt      string       `json:"finishedAt"`
	CancelRequested bool         `json:"cancelRequested"`
	Message         string       `json:"message"`
}
type Baseline struct {
	Meta
	Name    string                   `json:"name"`
	BaseID  string                   `json:"baseId"`
	Records map[string]ScheduleEntry `json:"records"`
}
type Audit struct {
	ID       string `json:"id"`
	ActorID  string `json:"actorId"`
	Actor    string `json:"actor"`
	Action   string `json:"action"`
	EntityID string `json:"entityId"`
	Name     string `json:"name"`
	At       string `json:"at"`
	Details  any    `json:"details,omitempty"`
}
