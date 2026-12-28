package core

import (
	"encoding/json"
	"sort"
	"strings"
	"time"
)

// AccessPolicy belongs to one physical tenant store. Attribute inputs are edited
// only by a tenant administrator, never inferred from user-editable task fields.
type AccessPolicy struct {
	Meta
	FieldRules        []FieldRule                  `json:"fieldRules"`
	LegacyRoles       bool                         `json:"legacyRoles"`
	Roles             []AccessRole                 `json:"roles"`
	Groups            []AccessGroup                `json:"groups"`
	Grants            []AccessGrant                `json:"grants"`
	Rules             []AccessRule                 `json:"rules"`
	SubjectAttributes map[string]map[string]string `json:"subjectAttributes"`
	BaseAttributes    map[string]map[string]string `json:"baseAttributes"`
}
type AccessRole struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Actions []string `json:"actions"`
}
type AccessGroup struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Users []string `json:"users"`
}
type AccessGrant struct {
	ExpiresAt string `json:"expiresAt,omitempty"`
	ID        string `json:"id"`
	UserID    string `json:"userId"`
	GroupID   string `json:"groupId"`
	RoleID    string `json:"roleId"`
	BaseID    string `json:"baseId"`
	RecordID  string `json:"recordId"`
}
type AccessCondition struct {
	Left   string   `json:"left"`
	Op     string   `json:"op"`
	Right  string   `json:"right"`
	Value  string   `json:"value"`
	Values []string `json:"values"`
}
type AccessRule struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Effect     string            `json:"effect"`
	Actions    []string          `json:"actions"`
	UserID     string            `json:"userId"`
	GroupID    string            `json:"groupId"`
	BaseID     string            `json:"baseId"`
	RecordID   string            `json:"recordId"`
	Conditions []AccessCondition `json:"conditions"`
}
type AccessDecision struct {
	Allowed bool     `json:"allowed"`
	Reason  string   `json:"reason"`
	Matched []string `json:"matched"`
}

var AccessActions = []string{"bases.read", "bases.write", "records.read", "records.write", "views.read", "views.write", "documents.read", "documents.write", "comments.read", "comments.write", "time.read", "time.write", "resources.read", "resources.write", "automations.read", "automations.write", "delivery.read", "delivery.write", "schedule.manage", "audit.read"}

func has(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}
func defaultAccess() AccessPolicy {
	reads := []string{"bases.read", "records.read", "views.read", "documents.read", "comments.read", "time.read", "resources.read"}
	writes := append(append([]string{}, reads...), "records.write", "views.write", "documents.write", "comments.write", "time.write")
	return AccessPolicy{Meta: Meta{ID: "workspace"}, LegacyRoles: true,
		Roles:  []AccessRole{{"reader", "Project reader", reads}, {"contributor", "Project contributor", writes}},
		Groups: []AccessGroup{}, Grants: []AccessGrant{}, Rules: []AccessRule{}, SubjectAttributes: map[string]map[string]string{}, BaseAttributes: map[string]map[string]string{}}
}
func (t *Tx) accessPolicy() AccessPolicy {
	if t.policy != nil {
		return *t.policy
	}
	raw := t.unrestricted().raw("access-policy", "workspace")
	if len(raw) == 0 {
		return defaultAccess()
	}
	var p AccessPolicy
	if json.Unmarshal(raw, &p) != nil {
		return AccessPolicy{}
	} // Corruption fails closed.
	return p
}
func (t *Tx) unrestricted() *Tx { return &Tx{store: t.store, changes: t.changes, actor: t.actor} }
func (t *Tx) inBase(scope, base string) bool {
	if scope == "" {
		return true
	}
	seen := map[string]bool{}
	for base != "" && !seen[base] {
		if base == scope {
			return true
		}
		seen[base] = true
		b, e := get[Base](t.unrestricted(), "base", base)
		if e != nil {
			return false
		}
		base = b.ParentID
	}
	return false
}
func inGroup(iam AccessPolicy, user, group string) bool {
	for _, g := range iam.Groups {
		if g.ID == group && has(g.Users, user) {
			return true
		}
	}
	return false
}
func accessSubject(iam AccessPolicy, p Principal, user, group string) bool {
	return (user == "" || user == p.ID) && (group == "" || inGroup(iam, p.ID, group))
}
func attributeMatch(c AccessCondition, attrs map[string]string) bool {
	left, ok := attrs[c.Left]
	switch c.Op {
	case "exists":
		return ok
	case "not_exists":
		return !ok
	}
	if !ok {
		return false
	}
	right := c.Value
	if c.Right != "" {
		right, ok = attrs[c.Right]
		if !ok {
			return false
		}
	}
	switch c.Op {
	case "eq":
		return left == right
	case "neq":
		return left != right
	case "in":
		return has(c.Values, left)
	}
	return false
}
func (t *Tx) decide(p Principal, action, base, record string) AccessDecision {
	d := AccessDecision{Reason: "No matching grant (default deny)", Matched: []string{}}
	if p.ID == "" || !has(AccessActions, action) {
		return d
	}
	// An assignment may consult other visible work. Its writes, including
	// indirect changes from rules and bulk edits, stay in the assigned project.
	if p.guildMCP != nil && !strings.HasSuffix(action, ".read") {
		switch action {
		case "records.write", "views.write", "documents.write", "comments.write", "time.write":
			if !p.guildMCP.chat && base != p.guildMCP.base {
				return d
			}
		case "bases.write", "automations.write":
			if !p.guildMCP.chat {
				return d
			}
		default:
			return d
		}
	}
	if (p.TokenScope == "read" || p.Role == "viewer") && !strings.HasSuffix(action, ".read") {
		d.Reason = "Read-only identity or token ceiling"
		return d
	}
	iam := t.accessPolicy()
	identityRole := p.IdentityRole
	if identityRole == "" {
		identityRole = p.Role
	}
	permit := identityRole == "admin"
	if permit {
		d.Matched = append(d.Matched, "tenant-administrator")
	}
	// A hosted review invitation has an exact-project ceiling. No ordinary
	// grant, inherited base access or legacy role can expand it. Continue
	// through policy evaluation so explicit denies still apply.
	if identityRole == "reviewer" || p.ReviewerProjectID != "" {
		if identityRole != "reviewer" || p.ReviewerProjectID == "" || base != p.ReviewerProjectID ||
			(action != "bases.read" && action != "records.read" && action != "comments.read" &&
				!(p.reviewerSubmission && (action == "records.write" || action == "comments.write"))) {
			d.Reason = "Outside project reviewer access"
			return d
		}
		permit = true
		d.Matched = append(d.Matched, "project-reviewer")
	}
	if iam.LegacyRoles && (identityRole == "editor" || identityRole == "viewer") {
		permit = true
		d.Matched = append(d.Matched, "legacy-workspace-role")
	}
	for _, g := range iam.Grants {
		if expires(g.ExpiresAt, time.Now()) {
			continue
		}
		if !accessSubject(iam, p, g.UserID, g.GroupID) || !t.inBase(g.BaseID, base) || g.RecordID != "" && g.RecordID != record {
			continue
		}
		for _, r := range iam.Roles {
			if r.ID == g.RoleID && has(r.Actions, action) {
				permit = true
				d.Matched = append(d.Matched, "grant:"+g.ID)
			}
		}
	}
	attrs := map[string]string{}
	for k, v := range iam.SubjectAttributes[p.ID] {
		attrs["subject."+k] = v
	}
	for k, v := range iam.BaseAttributes[base] {
		attrs["resource."+k] = v
	}
	attrs["subject.id"] = p.ID
	attrs["subject.role"] = identityRole
	attrs["resource.id"] = base
	attrs["resource.recordId"] = record
	attrs["context.action"] = action
	denied := false
	for _, r := range iam.Rules {
		if !has(r.Actions, action) || !accessSubject(iam, p, r.UserID, r.GroupID) || !t.inBase(r.BaseID, base) || r.RecordID != "" && r.RecordID != record {
			continue
		}
		matches := true
		for _, c := range r.Conditions {
			if !attributeMatch(c, attrs) {
				matches = false
				break
			}
		}
		if matches {
			d.Matched = append(d.Matched, "rule:"+r.ID)
			if r.Effect == "deny" {
				denied = true
			} else if r.Effect == "allow" {
				permit = true
			}
		}
	}
	if denied {
		d.Reason = "Explicit deny overrides all grants"
		return d
	}
	d.Allowed = permit
	if permit {
		d.Reason = "Allowed by the matching policy"
	}
	return d
}
func (t *Tx) allowed(p Principal, action, base, record string) bool {
	return t.decide(p, action, base, record).Allowed
}
func (t *Tx) canRecord(p Principal, id string, write bool) bool {
	r, e := get[Record](t.unrestricted(), "record", id)
	return e == nil && !projectPaused(t, r.BaseID) && t.recordAllowed(p, r, write)
}

// Permission and availability are separate: pausing one project must not
// disable the rest of the workspace's audit history or schedule.
func (t *Tx) recordAllowed(p Principal, r *Record, write bool) bool {
	id := r.ID
	a := "records.read"
	if write {
		a = "records.write"
	}
	return t.allowed(p, "bases.read", r.BaseID, "") && t.allowed(p, "records.read", r.BaseID, id) && t.allowed(p, a, r.BaseID, id)
}
func (t *Tx) canEntity(p Principal, kind string, raw json.RawMessage, write bool) bool {
	if raw == nil {
		return false
	}
	var x struct {
		ID       string   `json:"id"`
		BaseID   string   `json:"baseId"`
		RecordID string   `json:"recordId"`
		ParentID string   `json:"parentId"`
		From     string   `json:"from"`
		To       string   `json:"to"`
		Pipeline Pipeline `json:"pipeline"`
	}
	if json.Unmarshal(raw, &x) != nil {
		return false
	}
	if projectPaused(t, x.BaseID) || kind == "run" && (projectPaused(t, x.Pipeline.BaseID) || recordPaused(t, x.RecordID)) {
		return false
	}
	suffix := ".read"
	if write {
		suffix = ".write"
	}
	scope := func(action, base, record string) bool {
		return t.allowed(p, action+".read", base, record) && t.allowed(p, action+suffix, base, record)
	}
	switch kind {
	case SharedEntityKind:
		var item SharedItem
		if json.Unmarshal(raw, &item) != nil || item.BaseID == "" || t.hasFieldRestrictions(p) {
			return false
		}
		if item.Kind == "agentConnection" && p.Role != "admin" {
			return false
		}
		if item.Kind == "todoistMapping" && item.OwnerID != p.ID {
			return false
		}
		return t.allowed(p, "bases.read", item.BaseID, "") && scope("documents", item.BaseID, "") && (item.RecordID == "" || t.canRecord(p, item.RecordID, write))
	case "base":
		return scope("bases", x.ID, "")
	case "record":
		return t.allowed(p, "bases.read", x.BaseID, "") && scope("records", x.BaseID, x.ID)
	case "view":
		var v View
		if json.Unmarshal(raw, &v) != nil {
			return false
		}
		// Shared filters may contain literal private values. Until per-filter
		// definition redaction exists, restricted users get unfiltered views.
		if len(v.Filters) != 0 && t.hasFieldRestrictions(p) {
			return false
		}
		return t.allowed(p, "bases.read", x.BaseID, "") && scope("views", x.BaseID, "")
	case "document":
		return (x.BaseID == "" || t.allowed(p, "bases.read", x.BaseID, "")) && scope("documents", x.BaseID, "")
	case "rule":
		if t.hasFieldRestrictions(p) {
			return false
		}
		return t.allowed(p, "bases.read", x.BaseID, "") && scope("automations", x.BaseID, "")
	case "dependency":
		return t.canRecord(p, x.From, write) && t.canRecord(p, x.To, write)
	case "comment", "time":
		r, e := get[Record](t.unrestricted(), "record", x.RecordID)
		if e != nil || !t.canRecord(p, x.RecordID, false) {
			return false
		}
		a := "comments"
		if kind == "time" {
			a = "time"
		}
		return scope(a, r.BaseID, r.ID)
	case "resource":
		return scope("resources", "", "")
	case "pipeline":
		return (x.BaseID == "" || t.allowed(p, "bases.read", x.BaseID, "")) && scope("delivery", x.BaseID, "")
	case "run":
		return (x.Pipeline.BaseID == "" || t.allowed(p, "bases.read", x.Pipeline.BaseID, "")) && scope("delivery", x.Pipeline.BaseID, "")
	case "baseline":
		if t.hasPlanningRestrictions(p) {
			return false
		}
		if !t.allowed(p, "schedule.manage", "", "") {
			return false
		}
		var b Baseline
		if json.Unmarshal(raw, &b) != nil {
			return false
		}
		for id := range b.Records {
			if !t.canRecord(p, id, write) {
				return false
			}
		}
		return x.BaseID == "" || t.allowed(p, "bases.read", x.BaseID, "")
	case "user":
		return p.IsAdmin() || (!write && (p.Role != "reviewer" || x.ID == p.ID))
	case "token":
		return p.IsAdmin()
	default:
		return false
	}
}

// ReadAs filters before query/rollup/search/pagination rather than hiding rows in
// the browser. Related identifiers are projected too, not merely their bodies.
func (s *Store) ReadAs(p Principal, fn func(*Tx) error) error {
	return s.Read(func(t *Tx) error {
		if e := t.validatePrincipal(p); e != nil {
			return e
		}
		iam := t.accessPolicy()
		t.policy = &iam
		t.reader = &p
		t.readContext = p.readContext
		return fn(t)
	})
}
func (t *Tx) project(kind string, raw json.RawMessage) json.RawMessage {
	if t.reader == nil {
		return raw
	}
	p := *t.reader
	if !t.canEntity(p, kind, raw, false) {
		return nil
	}
	switch kind {
	case "record":
		var r Record
		if json.Unmarshal(raw, &r) != nil {
			return nil
		}
		if r.ParentID != "" && !t.canRecord(p, r.ParentID, false) {
			r.ParentID = ""
		}
		b, _ := get[Base](t.unrestricted(), "base", r.BaseID)
		if b != nil {
			for _, f := range b.Fields {
				if f.Type == "relation" {
					ids := []string{}
					for _, id := range stringsFrom(r.Fields[f.ID]) {
						if t.canRecord(p, id, false) {
							ids = append(ids, id)
						}
					}
					if _, ok := r.Fields[f.ID]; ok {
						r.Fields[f.ID] = ids
					}
				}
			}
		}
		raw, _ = json.Marshal(r)
	case "base":
		var b Base
		_ = json.Unmarshal(raw, &b)
		if b.Kind == "project" {
			viewer := p
			if p.AllowsGuildMCPWrite("bases.save") {
				viewer = p.guildMCPWriter()
			}
			canPause := viewer.CanWrite() && t.allowed(viewer, "bases.write", b.ID, "")
			b.CanPause = &canPause
		}
		if b.ParentID != "" && !t.allowed(p, "bases.read", b.ParentID, "") {
			b.ParentID = ""
		}
		raw, _ = json.Marshal(b)
	case "run":
		var r Run
		_ = json.Unmarshal(raw, &r)
		r.LeaseHash = ""
		if r.RecordID != "" && !t.canRecord(p, r.RecordID, false) {
			r.RecordID = ""
		}
		raw, _ = json.Marshal(r)
	case "user":
		var u User
		_ = json.Unmarshal(raw, &u)
		u.PasswordHash = ""
		if !p.IsAdmin() && p.ID != u.ID {
			u.Email = ""
			u.ReviewerProjectID, u.SourceAccess = "", false
		}
		raw, _ = json.Marshal(u)
	}
	return t.projectFields(kind, raw)
}

// WriteAs validates the complete transaction (including automation side effects)
// before durability. Validation uses the complete graph, never a truncated plan.
func (s *Store) WriteAs(p Principal, fn func(*Tx) error) error {
	return s.Write(p, func(t *Tx) error { return t.writeAs(p, fn) })
}

// writeAs validates the shared changes before a caller appends a private
// receipt to the same transaction. An error must abort the whole write.
func (t *Tx) writeAs(p Principal, fn func(*Tx) error) error {
	iam := t.accessPolicy()
	t.policy = &iam
	t.writer = &p
	before := &Tx{store: t.store, changes: map[string]json.RawMessage{}, policy: &iam}
	if e := fn(t); e != nil {
		return e
	}
	after := &Tx{store: t.store, changes: t.changes, policy: &iam}
	for key, raw := range t.changes {
		kind, id := splitKey(key)
		old := t.store.docs[kind][id]
		if old != nil && !before.canEntity(p, kind, old, true) {
			return Forbidden()
		}
		if raw != nil && !after.canEntity(p, kind, raw, true) {
			return Forbidden()
		}
		if e := before.authorizeFieldChanges(p, after, kind, old, raw); e != nil {
			return e
		}
		if kind == "base" && !before.allowed(p, "bases.write", "", "") {
			var a, b Base
			_ = json.Unmarshal(old, &a)
			_ = json.Unmarshal(raw, &b)
			if old != nil && a.ParentID != b.ParentID {
				return Forbidden()
			}
		}
		if kind == "record" && raw != nil {
			var r Record
			_ = json.Unmarshal(raw, &r)
			if r.ParentID != "" && !after.canRecord(p, r.ParentID, false) {
				var prev Record
				_ = json.Unmarshal(old, &prev)
				if prev.ParentID != r.ParentID {
					return Forbidden()
				}
			}
			b, _ := get[Base](after.unrestricted(), "base", r.BaseID)
			if b != nil {
				for _, f := range b.Fields {
					if f.Type == "relation" {
						for _, ref := range stringsFrom(r.Fields[f.ID]) {
							if !after.canRecord(p, ref, false) {
								var prev Record
								_ = json.Unmarshal(old, &prev)
								if !has(stringsFrom(prev.Fields[f.ID]), ref) {
									return Forbidden()
								}
							}
						}
					}
				}
			}
		}
	}
	return nil
}
func (s *Service) Permission(p Principal, action, base, record string) bool {
	ok := false
	_ = s.Store.Read(func(t *Tx) error {
		if e := t.validatePrincipal(p); e != nil {
			return e
		}
		ok = t.allowed(p, action, base, record)
		return nil
	})
	return ok
}
func (s *Service) AccessCommand(p Principal, op string, data json.RawMessage) (any, error) {
	if !p.IsAdmin() {
		return nil, Forbidden()
	}
	if e := s.checkIdentity(p); e != nil {
		return nil, e
	}
	switch op {
	case "iam.get":
		var v AccessPolicy
		e := s.Store.Read(func(t *Tx) error { v = t.accessPolicy(); return nil })
		return map[string]any{"policy": v, "actions": AccessActions}, e
	case "iam.check":
		a, e := input[struct {
			UserID   string `json:"userId"`
			Action   string `json:"action"`
			BaseID   string `json:"baseId"`
			RecordID string `json:"recordId"`
			Field    string `json:"field"`
			Kind     string `json:"kind"`
		}](data)
		if e != nil {
			return nil, e
		}
		var result AccessDecision
		e = s.Store.Read(func(t *Tx) error {
			u, e := get[User](t, "user", a.UserID)
			if e != nil || !activeUser(u) {
				return Missing()
			}
			if a.Field != "" {
				kind := a.Kind
				if kind == "" {
					kind = "record"
				}
				result = t.effectiveFieldDecision(principal(u), kind, a.Action, a.BaseID, a.RecordID, a.Field)
			} else {
				result = t.decide(principal(u), a.Action, a.BaseID, a.RecordID)
			}
			return nil
		})
		return result, e
	case "iam.save":
		a, e := input[AccessPolicy](data)
		if e != nil {
			return nil, e
		}
		a.ID = "workspace"
		e = s.Store.Write(p, func(t *Tx) error {
			if e := validateAccess(t, a); e != nil {
				return e
			}
			if e := t.put("access-policy", a); e != nil {
				return e
			}
			t.event("iam.policy.saved", "workspace", "Access policy updated", map[string]any{"version": a.Version, "legacyRoles": a.LegacyRoles})
			return nil
		})
		return a, e
	}
	return nil, Bad("Unknown access command.")
}
func validateAccess(t *Tx, p *AccessPolicy) error {
	if e := validateFieldRules(t, p); e != nil {
		return e
	}
	if len(p.Roles) > 100 || len(p.Groups) > 500 || len(p.Grants) > 5000 || len(p.Rules) > 500 {
		return Bad("Access policy exceeds its documented limits.")
	}
	roleIDs, groupIDs, grantIDs, ruleIDs := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	validID := func(id string, seen map[string]bool) bool {
		if id == "" || !entityIDPattern.MatchString(id) || seen[id] {
			return false
		}
		seen[id] = true
		return true
	}
	validActions := func(xs []string) bool {
		if len(xs) == 0 || len(xs) > len(AccessActions) {
			return false
		}
		seen := map[string]bool{}
		for _, x := range xs {
			if !has(AccessActions, x) || seen[x] {
				return false
			}
			seen[x] = true
		}
		return true
	}
	for _, r := range p.Roles {
		if !validID(r.ID, roleIDs) || !text(r.Name, 120) || !validActions(r.Actions) {
			return Bad("Roles need unique IDs, names and known actions.")
		}
	}
	for _, g := range p.Groups {
		if !validID(g.ID, groupIDs) || !text(g.Name, 120) || len(g.Users) > 10000 {
			return Bad("Invalid group.")
		}
		seen := map[string]bool{}
		for _, id := range g.Users {
			if seen[id] {
				return Bad("Duplicate group member.")
			}
			seen[id] = true
			if _, e := get[User](t, "user", id); e != nil {
				return Bad("Unknown group member.")
			}
		}
	}
	scope := func(user, group, base, record string) bool {
		if user != "" {
			if _, e := get[User](t, "user", user); e != nil {
				return false
			}
		}
		if group != "" && !groupIDs[group] {
			return false
		}
		if base != "" {
			if _, e := get[Base](t, "base", base); e != nil {
				return false
			}
		}
		if record != "" {
			r, e := get[Record](t, "record", record)
			if e != nil || !t.inBase(base, r.BaseID) {
				return false
			}
		}
		return true
	}
	for _, g := range p.Grants {
		if g.ExpiresAt != "" {
			if _, e := time.Parse(time.RFC3339, g.ExpiresAt); e != nil {
				return Bad("Invalid grant expiry.")
			}
		}
		if !validID(g.ID, grantIDs) || !roleIDs[g.RoleID] || (g.UserID == "") == (g.GroupID == "") || !scope(g.UserID, g.GroupID, g.BaseID, g.RecordID) {
			return Bad("Invalid grant: choose one user or group, a role, and a valid scope.")
		}
	}
	validAttr := func(s string) bool {
		return strings.HasPrefix(s, "subject.") || strings.HasPrefix(s, "resource.") || s == "context.action"
	}
	for _, r := range p.Rules {
		if !validID(r.ID, ruleIDs) || !text(r.Name, 120) || (r.Effect != "allow" && r.Effect != "deny") || !validActions(r.Actions) || len(r.Conditions) > 20 || !scope(r.UserID, r.GroupID, r.BaseID, r.RecordID) {
			return Bad("Invalid attribute policy.")
		}
		for _, c := range r.Conditions {
			if !validAttr(c.Left) || c.Right != "" && !validAttr(c.Right) || !has([]string{"eq", "neq", "in", "exists", "not_exists"}, c.Op) || len(c.Value) > 500 || len(c.Values) > 100 {
				return Bad("Invalid policy condition.")
			}
		}
	}
	for kind, values := range map[string]map[string]map[string]string{"user": p.SubjectAttributes, "base": p.BaseAttributes} {
		if len(values) > 10000 {
			return Bad("Too many attribute subjects.")
		}
		for id, attrs := range values {
			if t.raw(kind, id) == nil || len(attrs) > 30 {
				return Bad("Unknown attribute subject or too many attributes.")
			}
			for k, v := range attrs {
				if !entityIDPattern.MatchString(k) || has([]string{"id", "role", "recordId", "action"}, k) || len(v) > 500 {
					return Bad("Invalid or reserved attribute name.")
				}
			}
		}
	}
	return nil
}
func (s *Service) ScopedAudit(p Principal, id string, limit int) ([]Audit, error) {
	out := []Audit{}
	// Hold the authorization snapshot through the historical read. Revoking a
	// policy or identity cannot race between the check and the returned rows.
	err := s.Store.Read(func(t *Tx) error {
		if e := t.validatePrincipal(p); e != nil {
			return e
		}
		if !t.allowed(p, "audit.read", "", "") || t.hasFieldRestrictions(p) {
			return nil
		}
		for _, r := range all[Record](t, "record") {
			if !t.recordAllowed(p, r, false) {
				return nil
			}
		}
		hasPaused := false
		for _, b := range all[Base](t, "base") {
			hasPaused = hasPaused || b.Paused
			if !t.allowed(p, "bases.read", b.ID, "") {
				return nil
			}
		}
		var e error
		out, e = s.Store.Audit(id, limit)
		if e == nil && hasPaused {
			out = t.activeAudit(p, out)
		}
		return e
	})
	return out, err
}
func (s *Service) authorizeOperation(p Principal, op string, data json.RawMessage) error {
	if p.TenantID != "" && s.TenantID != "" && p.TenantID != s.TenantID {
		return Forbidden()
	}
	if strings.HasPrefix(op, "schedule.") || op == "baselines.create" {
		return s.Store.Read(func(t *Tx) error {
			if t.hasPlanningRestrictions(p) {
				return Forbidden()
			}
			if !t.allowed(p, "schedule.manage", "", "") || !t.allowed(p, "resources.read", "", "") {
				return Forbidden()
			}
			for _, r := range all[Record](t, "record") {
				if !t.recordAllowed(p, r, op != "schedule.preview") || !t.allowed(p, "time.read", r.BaseID, r.ID) {
					return Forbidden()
				}
			}
			return nil
		})
	}
	// Check target IDs before detailed validation so inaccessible data cannot be
	// probed through differences in error messages or optimistic-lock responses.
	kinds := map[string]string{"records.save": "record", "records.archive": "record", "views.save": "view", "views.delete": "view", "bases.save": "base", "pipelines.run": "pipeline", "documents.save": "document", "dependencies.save": "dependency", "dependencies.delete": "dependency", "times.save": "time", "automations.save": "rule", "resources.save": "resource", "pipelines.save": "pipeline", "runs.cancel": "run", "runs.approve": "run"}
	kind, edit := kinds[op]
	if !edit && op != "records.batch" && op != "comments.create" {
		return nil
	}
	var a struct {
		ID       string   `json:"id"`
		IDs      []string `json:"ids"`
		BaseID   string   `json:"baseId"`
		RecordID string   `json:"recordId"`
		ParentID string   `json:"parentId"`
		From     string   `json:"from"`
		To       string   `json:"to"`
	}
	if json.Unmarshal(data, &a) != nil {
		return Bad("Invalid command.")
	}
	return s.Store.Read(func(t *Tx) error {
		// Explain the pause only to callers with access to the target.
		checkRecord := func(id string, write bool) error {
			r, e := get[Record](t, "record", id)
			if e != nil || !t.recordAllowed(p, r, write) {
				return Forbidden()
			}
			if projectPaused(t, r.BaseID) {
				return projectPausedError()
			}
			return nil
		}
		if a.ID != "" && kind == "record" {
			if e := checkRecord(a.ID, true); e != nil {
				return e
			}
		} else if a.ID != "" {
			raw := t.raw(kind, a.ID)
			if raw == nil || !t.canEntity(p, kind, raw, true) {
				return Forbidden()
			}
		}
		for _, id := range a.IDs {
			if e := checkRecord(id, true); e != nil {
				return e
			}
		}
		for _, id := range []string{a.RecordID, a.From, a.To} {
			if id != "" {
				if e := checkRecord(id, false); e != nil {
					return e
				}
			}
		}
		if a.ParentID != "" {
			if kind == "base" {
				if !t.allowed(p, "bases.read", a.ParentID, "") {
					return Forbidden()
				}
			} else if !t.canRecord(p, a.ParentID, false) {
				return Forbidden()
			}
		}
		if a.BaseID != "" && !t.allowed(p, "bases.read", a.BaseID, "") {
			return Forbidden()
		}
		if projectPaused(t, a.BaseID) {
			return projectPausedError()
		}
		return nil
	})
}
func (s *Service) AccessSummary(p Principal) map[string]any {
	caps := map[string]bool{}
	_ = s.Store.Read(func(t *Tx) error {
		for _, a := range AccessActions {
			caps[a] = t.allowed(p, a, "", "")
		}
		return nil
	})
	keys := make([]string, 0)
	for a, v := range caps {
		if v {
			keys = append(keys, a)
		}
	}
	sort.Strings(keys)
	return map[string]any{"workspaceActions": keys, "scopedResults": true, "fieldPermissions": true}
}

func (s *Service) AccessSummaryOutside(t *Tx, p Principal) map[string]any {
	keys := []string{}
	for _, a := range AccessActions {
		if t.allowed(p, a, "", "") {
			keys = append(keys, a)
		}
	}
	byBase := map[string][]string{}
	for _, b := range all[Base](t, "base") {
		actions := []string{}
		for _, a := range AccessActions {
			if t.allowed(p, a, b.ID, "") {
				actions = append(actions, a)
			}
		}
		byBase[b.ID] = actions
	}
	return map[string]any{"workspaceActions": keys, "baseActions": byBase, "identityManagement": p.guildMCP == nil && t.canManageIdentity(p), "scopedResults": true, "fieldPermissions": true}
}

// A principal assembled by HTTP carries the account version and credential ID.
// Revalidate under the same store lock as the data operation to close revocation
// races. Zero-version principals are reserved for trusted in-process jobs/tests.
func (t *Tx) validatePrincipal(p Principal) error {
	if p.guildMCP != nil {
		return t.validateGuildMCP(p)
	}
	if p.UserVersion == 0 {
		return nil
	}
	u, e := get[User](t.unrestricted(), "user", p.ID)
	if e != nil || !activeUser(u) || u.Version != p.UserVersion ||
		p.ReviewerProjectID != u.ReviewerProjectID || p.SourceAccess != u.SourceAccess ||
		(u.Role == "reviewer") != (p.Role == "reviewer") {
		return &Problem{401, "Account changed. Sign in again."}
	}
	if p.SessionID != "" {
		v, e := get[BrowserSession](t.unrestricted(), "browser-session", p.SessionID)
		if e != nil || v.UserID != u.ID || v.UserVersion != u.Version || v.Expires <= time.Now().Unix() {
			return &Problem{401, "Session expired. Sign in again."}
		}
	}
	if p.TokenID != "" {
		v, e := get[Token](t.unrestricted(), "token", p.TokenID)
		if e != nil || v.UserID != u.ID {
			return Forbidden()
		}
		expiry, e := time.Parse(time.RFC3339, v.ExpiresAt)
		if e != nil || !time.Now().Before(expiry) {
			return Forbidden()
		}
	}
	return nil
}
func (s *Service) checkIdentity(p Principal) error {
	if p.LinkedSession {
		verified, _, e := s.BrowserProof(p.SessionID)
		if e != nil || verified.ID != p.ID || verified.UserVersion != p.UserVersion {
			return &Problem{401, "Workspace sign-in expired. Sign in again."}
		}
	}
	if p.TenantID != "" && s.TenantID != "" && p.TenantID != s.TenantID {
		return Forbidden()
	}
	return s.Store.Read(func(t *Tx) error { return t.validatePrincipal(p) })
}

// Preserve references that were omitted by the read projection. Users cannot
// erase or replace a relationship they cannot see by saving a projected record.
func (t *Tx) preserveHidden(r, old *Record) error {
	if old == nil || t.writer == nil {
		return nil
	}
	p := *t.writer
	if old.ParentID != "" && !t.canRecord(p, old.ParentID, false) {
		if r.ParentID != "" && r.ParentID != old.ParentID {
			return Forbidden()
		}
		r.ParentID = old.ParentID
	}
	b, e := get[Base](t.unrestricted(), "base", old.BaseID)
	if e != nil {
		return e
	}
	for _, f := range b.Fields {
		if f.Type != "relation" {
			continue
		}
		ids := stringsFrom(r.Fields[f.ID])
		for _, id := range stringsFrom(old.Fields[f.ID]) {
			if !t.canRecord(p, id, false) && !has(ids, id) {
				ids = append(ids, id)
			}
		}
		if _, exists := old.Fields[f.ID]; exists {
			r.Fields[f.ID] = ids
		}
	}
	return nil
}
func (t *Tx) projectedResult(p Principal, result any) (any, error) {
	view := &Tx{store: t.store, changes: t.changes, reader: &p, policy: t.policy}
	switch v := result.(type) {
	case *Record:
		return decode[Record](view.project("record", mustJSON(v)))
	case []*Record:
		out := []*Record{}
		for _, r := range v {
			v, e := decode[Record](view.project("record", mustJSON(r)))
			if e != nil {
				return nil, e
			}
			out = append(out, v)
		}
		return out, nil
	case *Base:
		return decode[Base](view.project("base", mustJSON(v)))
	case *Resource:
		return decode[Resource](view.project("resource", mustJSON(v)))
	case *Run:
		return decode[Run](view.project("run", mustJSON(v)))
	}
	return result, nil
}
func mustJSON(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
