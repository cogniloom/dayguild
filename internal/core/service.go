package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
)

type Service struct {
	Store                *Store
	TenantID             string
	WorkspaceName        string
	SecurityKey          []byte
	IdentityPublicURL    string
	IdentityMailer       IdentityMailer
	WorkspacesEnabled    bool
	ValidateSessionGrant func(*SessionGrant) error
}

func input[T any](data json.RawMessage) (*T, error) {
	if len(data) == 0 {
		data = []byte("{}")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	var v T
	if e := d.Decode(&v); e != nil {
		return nil, Bad("Invalid request: " + e.Error())
	}
	if d.Decode(new(any)) != io.EOF {
		return nil, Bad("Only one JSON object is permitted.")
	}
	return &v, nil
}
func (s *Service) Bootstrap(p Principal) (map[string]any, error) {
	if p.Role == "reviewer" {
		return nil, Forbidden()
	}
	if e := s.checkIdentity(p); e != nil {
		return nil, e
	}
	out := map[string]any{}
	err := s.Store.ReadAs(p, func(t *Tx) error {
		bases := all[Base](t, "base")
		sort.Slice(bases, func(i, j int) bool { return bases[i].CreatedAt < bases[j].CreatedAt })
		views := all[View](t, "view")
		sort.Slice(views, func(i, j int) bool { return views[i].CreatedAt < views[j].CreatedAt })
		users := all[User](t, "user")
		for _, u := range users {
			u.PasswordHash = ""
		}
		// Read the same projected data as before, but describe the effective
		// worker permissions so workspace_get does not report a writable run
		// as a viewer-only connection.
		if p.GuildMCPWritable() {
			p = p.guildMCPWriter()
		}
		out = map[string]any{"user": p, "bases": bases, "views": views, "resources": all[Resource](t, "resource"), "users": users, "revision": t.store.revision, "version": Version, "deployment": "isolated tenant store / SQLite WAL", "tenantId": s.TenantID, "workspaceName": s.WorkspaceName, "workspacesEnabled": s.WorkspacesEnabled, "access": s.AccessSummaryOutside(t, p), "today": time.Now().UTC().Format("2006-01-02")}
		if t.store.guild != nil {
			if d, e := get[GuildDraft](t.unrestricted(), guildDraft, "first"); e == nil {
				out["workspaceName"] = d.Name
			}
		}
		return nil
	})
	return out, err
}
func (s *Service) Execute(p Principal, op string, data json.RawMessage) (any, error) {
	if p.Role == "reviewer" {
		return nil, Forbidden()
	}
	if strings.HasPrefix(op, "jobs.") {
		return s.JobCommand(p, op, data)
	}
	if strings.HasPrefix(op, "requests.") {
		return s.RequestCommand(p, op, data)
	}
	return s.execute(p, op, data, nil)
}
func (s *Service) execute(p Principal, op string, data json.RawMessage, call *mutationCall) (any, error) {
	if strings.HasPrefix(op, "identity.") {
		return s.IdentityCommand(p, op, data)
	}
	if e := s.authorizeOperation(p, op, data); e != nil {
		return nil, e
	}
	if strings.HasPrefix(op, "agentRuns.") || strings.HasPrefix(op, "roles.") || strings.HasPrefix(op, "agentConnections.") {
		return s.agentRunCommand(p, op, data, call)
	}
	if strings.HasPrefix(op, "planning.") || strings.HasPrefix(op, "conversations.") || strings.HasPrefix(op, "skills.") {
		return s.planningCommand(p, op, data, call)
	}
	for _, prefix := range []string{"brands.", "assets.", "inbox."} {
		if strings.HasPrefix(op, prefix) {
			return s.sharedCommand(p, op, data, call)
		}
	}
	switch op {
	case "workspace.get":
		return s.Bootstrap(p)
	case "records.list":
		q, e := input[Query](data)
		if e != nil {
			return nil, e
		}
		var result QueryResult
		e = s.Store.ReadAs(p, func(t *Tx) error { var e error; result, e = query(t, *q); return e })
		return result, e
	case "records.get":
		a, e := input[TaskRead](data)
		if e != nil {
			return nil, e
		}
		out := map[string]any{}
		e = s.Store.ReadAs(p, func(t *Tx) error {
			cancel := t.beginQuery()
			defer cancel()
			started := time.Now()
			g, e := t.graph([]string{a.ID}, nil, false)
			if e != nil {
				return e
			}
			rows, e := t.computeGraph(g)
			if e != nil {
				return e
			}
			r := rows[a.ID]
			if r == nil {
				return Missing()
			}
			comments := []*Comment{}
			deps := []*Dependency{}
			times := []*TimeEntry{}
			count := 0
			accept := func() error {
				count++
				if count > t.store.readLimits.related {
					return t.queryBudget()
				}
				return nil
			}
			e = t.indexedEach("comment", "recordId", []string{a.ID}, func(id string) error {
				c, e := get[Comment](t, "comment", id)
				if StatusOf(e) == 404 {
					return nil
				}
				if e != nil {
					return e
				}
				if e = accept(); e != nil {
					return e
				}
				comments = append(comments, c)
				return nil
			})
			if e != nil {
				return e
			}
			sort.Slice(comments, func(i, j int) bool {
				if comments[i].CreatedAt == comments[j].CreatedAt {
					return comments[i].ID < comments[j].ID
				}
				return comments[i].CreatedAt < comments[j].CreatedAt
			})
			seen := map[string]bool{}
			for _, field := range []string{"from", "to"} {
				e = t.indexedEach("dependency", field, []string{a.ID}, func(id string) error {
					if seen[id] {
						return nil
					}
					seen[id] = true
					d, e := get[Dependency](t, "dependency", id)
					if StatusOf(e) == 404 {
						return nil
					}
					if e != nil {
						return e
					}
					if e = accept(); e != nil {
						return e
					}
					deps = append(deps, d)
					return nil
				})
				if e != nil {
					return e
				}
			}
			for _, v := range g.times {
				if v.RecordID == a.ID {
					times = append(times, v)
				}
			}
			if e := t.queryErr(); e != nil {
				return e
			}
			g.profile.ElapsedMS = float64(time.Since(started).Microseconds()) / 1000
			out = map[string]any{"record": r, "revision": t.store.revision, "comments": comments, "dependencies": deps, "timeEntries": times, "diagnostics": g.profile}
			if fieldHidden(r.FieldAccess, "description") {
				if a.File != "" {
					return Missing()
				}
				return nil
			}
			if err := t.readTaskFiles(a, r.Description, out); err != nil {
				return err
			}
			if a.File != "" && p.guildMCP != nil && out["data"] != nil {
				j, err := get[GuildJob](t.unrestricted(), guildRun, p.guildMCP.id)
				if err == nil && j.CheckoutReview && j.CheckoutDigest == "" && j.RecordID == a.ID {
					out["reviewReceipt"] = j.fileReceipt(a.File)
				}
			}
			return nil
		})
		if e != nil {
			return nil, e
		}
		audit, e := s.ScopedAudit(p, a.ID, 100)
		out["activity"] = audit
		return out, e
	case "bases.list", "resources.list", "views.list", "automations.list", "documents.list", "dependencies.list", "times.list", "baselines.list", "pipelines.list", "runs.list", "users.list", "tokens.list":
		if (op == "users.list" || op == "tokens.list") && !p.IsAdmin() {
			return nil, Forbidden()
		}
		a, e := input[struct {
			BaseID string `json:"baseId"`
		}](data)
		if e != nil {
			return nil, e
		}
		var result any
		e = s.Store.ReadAs(p, func(t *Tx) error {
			switch op {
			case "bases.list":
				result = all[Base](t, "base")
			case "resources.list":
				result = all[Resource](t, "resource")
			case "views.list":
				v := []*View{}
				for _, x := range all[View](t, "view") {
					if a.BaseID == "" || x.BaseID == a.BaseID {
						v = append(v, x)
					}
				}
				sort.Slice(v, func(i, j int) bool { return v[i].CreatedAt < v[j].CreatedAt })
				result = v
			case "automations.list":
				v := []*Rule{}
				for _, x := range all[Rule](t, "rule") {
					if a.BaseID == "" || x.BaseID == a.BaseID {
						v = append(v, x)
					}
				}
				result = v
			case "documents.list":
				v := []*Document{}
				for _, x := range all[Document](t, "document") {
					if a.BaseID == "" || x.BaseID == a.BaseID {
						v = append(v, x)
					}
				}
				result = v
			case "dependencies.list":
				v := []*Dependency{}
				for _, x := range all[Dependency](t, "dependency") {
					r, _ := get[Record](t, "record", x.To)
					if a.BaseID == "" || r != nil && r.BaseID == a.BaseID {
						v = append(v, x)
					}
				}
				result = v
			case "times.list":
				result = all[TimeEntry](t, "time")
			case "baselines.list":
				v := []*Baseline{}
				for _, x := range all[Baseline](t, "baseline") {
					if a.BaseID == "" || x.BaseID == a.BaseID {
						v = append(v, x)
					}
				}
				result = v
			case "pipelines.list":
				v := []*Pipeline{}
				for _, x := range all[Pipeline](t, "pipeline") {
					if a.BaseID == "" || x.BaseID == a.BaseID {
						v = append(v, x)
					}
				}
				result = v
			case "runs.list":
				v := []*Run{}
				for _, x := range all[Run](t, "run") {
					if a.BaseID == "" || x.Pipeline.BaseID == a.BaseID {
						x.LeaseHash = ""
						v = append(v, x)
					}
				}
				sort.Slice(v, func(i, j int) bool { return v[i].CreatedAt > v[j].CreatedAt })
				if len(v) > 100 {
					v = v[:100]
				}
				result = v
			case "users.list":
				v := all[User](t, "user")
				for _, u := range v {
					u.PasswordHash = ""
				}
				result = v
			case "tokens.list":
				v := all[Token](t, "token")
				for _, x := range v {
					x.Hash = ""
				}
				result = v
			}
			return nil
		})
		return result, e
	case "audit.list":
		a, e := input[struct {
			ID    string `json:"id"`
			Limit int    `json:"limit"`
		}](data)
		if e != nil {
			return nil, e
		}
		return s.ScopedAudit(p, a.ID, a.Limit)
	case "schedule.preview":
		a, e := input[ScheduleInput](data)
		if e != nil {
			return nil, e
		}
		var out ScheduleResult
		e = s.Store.ReadAs(p, func(t *Tx) error {
			var e error
			out, e = Plan(a.Start, t.store.revision, all[Record](t, "record"), all[Resource](t, "resource"), all[Dependency](t, "dependency"), all[Base](t, "base"), all[TimeEntry](t, "time"))
			return e
		})
		return out, e
	case "runs.get":
		a, e := input[struct {
			ID string `json:"id"`
		}](data)
		if e != nil {
			return nil, e
		}
		var out *Run
		e = s.Store.ReadAs(p, func(t *Tx) error {
			var e error
			out, e = get[Run](t, "run", a.ID)
			if out != nil {
				out.LeaseHash = ""
			}
			return e
		})
		return out, e
	}
	if e := requireWrite(p); e != nil {
		return nil, e
	}
	var task *TaskSave
	var uploads []preparedTaskFile
	if op == "records.save" {
		var err error
		task, err = input[TaskSave](data)
		if err != nil {
			return nil, err
		}
		uploads, err = task.prepareUploads()
		if err != nil {
			return nil, err
		}
	}
	var result any
	err := s.writeRequest(p, call, &result, func(t *Tx) error {
		switch op {
		case "bases.save":
			b, e := input[Base](data)
			if e != nil {
				return e
			}
			if b.ID != "" {
				old, e := get[Base](t, "base", b.ID)
				if e != nil {
					return e
				}
				// Full-schema saves from older clients omit paused. Only an
				// explicit boolean is allowed to change the current state.
				var state struct {
					Paused *bool `json:"paused"`
				}
				if e = json.Unmarshal(data, &state); e != nil {
					return Bad("Invalid project state.")
				}
				if state.Paused == nil {
					b.Paused = old.Paused
				}
				if old.ParentID != "" && !t.allowed(p, "bases.read", old.ParentID, "") {
					if b.ParentID != "" && b.ParentID != old.ParentID {
						return Forbidden()
					}
					b.ParentID = old.ParentID
				}
			}
			if e = t.restoreFinancialField("base", b); e != nil {
				return e
			}
			if e = t.authorizeFieldChanges(p, t, "base", t.unrestricted().raw("base", b.ID), mustJSON(b)); e != nil {
				return e
			}
			if e = validateBase(t, b); e != nil {
				return e
			}
			if e = t.put("base", b); e != nil {
				return e
			}
			t.event("base.saved", b.ID, b.Name, nil)
			result = b
		case "records.save":
			r := &task.Record
			if e := t.restoreProjectedRecord(r); e != nil {
				return e
			}
			saved, e := saveRecord(t, r)
			if e != nil {
				return e
			}
			if len(uploads) > 0 {
				if !t.fieldAllowed(p, "record", "write", saved.BaseID, saved.ID, "description") {
					return Forbidden()
				}
				t.uploads = map[string][]preparedTaskFile{saved.ID: uploads}
			}
			result = saved
		case "records.import":
			rows, e := importRecords(t, p, data)
			if e != nil {
				return e
			}
			result = rows
		case "records.batch":
			a, e := input[struct {
				IDs      []string         `json:"ids"`
				Versions map[string]int64 `json:"versions"`
				Field    string           `json:"field"`
				Value    any              `json:"value"`
			}](data)
			if e != nil {
				return e
			}
			if len(a.IDs) == 0 || len(a.IDs) > 200 {
				return Bad("Bulk edits accept 1–200 records.")
			}
			out := []*Record{}
			seen := map[string]bool{}
			for _, id := range a.IDs {
				if seen[id] {
					return Bad("Duplicate record in bulk edit.")
				}
				seen[id] = true
				r, e := get[Record](t, "record", id)
				if e != nil {
					return e
				}
				if !t.fieldAllowed(p, "record", "write", r.BaseID, r.ID, a.Field) {
					return Forbidden()
				}
				if r.Version != a.Versions[id] {
					return Conflict()
				}
				if e = setValue(r, a.Field, a.Value); e != nil {
					return e
				}
				r, e = saveRecord(t, r)
				if e != nil {
					return e
				}
				out = append(out, r)
			}
			result = out
		case "records.archive":
			a, e := input[struct {
				ID       string `json:"id"`
				Version  int64  `json:"version"`
				Archived bool   `json:"archived"`
			}](data)
			if e != nil {
				return e
			}
			r, e := get[Record](t, "record", a.ID)
			if e != nil {
				return e
			}
			if r.Version != a.Version {
				return Conflict()
			}
			if !a.Archived && r.ParentID != "" {
				parent, e := get[Record](t, "record", r.ParentID)
				if e != nil || parent.Archived {
					return Bad("Restore the parent first.")
				}
			}
			targets := map[string]bool{r.ID: true}
			records := all[Record](t, "record")
			change := true
			for change {
				change = false
				for _, c := range records {
					if targets[c.ParentID] && !targets[c.ID] {
						targets[c.ID] = true
						change = true
					}
				}
			}
			for _, c := range records {
				if targets[c.ID] {
					c.Archived = a.Archived
					if e = t.put("record", c); e != nil {
						return e
					}
				}
			}
			if !a.Archived {
				for _, c := range all[Record](t, "record") {
					if targets[c.ID] {
						if e = validateRecord(t, c, c); e != nil {
							return e
						}
					}
				}
				if _, _, e = Graph(all[Record](t, "record"), all[Dependency](t, "dependency")); e != nil {
					return e
				}
			}
			t.event("record.archived", r.ID, r.Title, map[string]any{"archived": a.Archived, "count": len(targets)})
			result = map[string]any{"count": len(targets)}
		case "views.save":
			v, e := input[View](data)
			if e != nil {
				return e
			}
			if _, e = get[Base](t, "base", v.BaseID); e != nil {
				return e
			}
			if e = checkedName(v.Name); e != nil {
				return e
			}
			if len(v.Columns) > 100 || len(v.Filters) > 30 {
				return Bad("Too many view columns or filters.")
			}
			switch v.Type {
			case "table", "board", "list", "gantt", "timeline", "calendar", "workload", "dashboard", "roadmap":
			default:
				return Bad("Unknown view type.")
			}
			if v.Density != "compact" && v.Density != "comfortable" {
				return Bad("Choose compact or comfortable density.")
			}
			if v.ID != "" {
				old, _ := get[View](t, "view", v.ID)
				if old != nil && old.Locked && !p.IsAdmin() {
					return Bad("Only administrators can change a locked view.")
				}
			}
			if v.Locked && !p.IsAdmin() {
				return Forbidden()
			}
			if e = t.put("view", v); e != nil {
				return e
			}
			t.event("view.saved", v.ID, v.Name, map[string]string{"baseId": v.BaseID})
			result = v
		case "views.delete":
			a, e := input[struct {
				ID      string `json:"id"`
				Version int64  `json:"version"`
			}](data)
			if e != nil {
				return e
			}
			v, e := get[View](t, "view", a.ID)
			if e != nil {
				return e
			}
			if v.Locked && !p.IsAdmin() {
				return Forbidden()
			}
			if e = t.remove("view", a.ID, a.Version); e != nil {
				return e
			}
			t.event("view.deleted", v.ID, v.Name, map[string]string{"baseId": v.BaseID})
			result = map[string]bool{"deleted": true}
		case "resources.save":
			if e := requireAdmin(p); e != nil {
				return e
			}
			r, e := input[Resource](data)
			if e != nil {
				return e
			}
			if e = t.restoreFinancialField("resource", r); e != nil {
				return e
			}
			if e = t.authorizeFieldChanges(p, t, "resource", t.unrestricted().raw("resource", r.ID), mustJSON(r)); e != nil {
				return e
			}
			if e = validateResource(r); e != nil {
				return e
			}
			if r.UserID != "" {
				if _, e = get[User](t, "user", r.UserID); e != nil {
					return e
				}
			}
			if e = t.put("resource", r); e != nil {
				return e
			}
			t.event("resource.saved", r.ID, r.Name, nil)
			result = r
		case "dependencies.save":
			d, e := input[Dependency](data)
			if e != nil {
				return e
			}
			if d.Lag < 0 || d.Lag > 3650 {
				return Bad("Dependency lag must be 0–3650 calendar days.")
			}
			a, e := get[Record](t, "record", d.From)
			if e != nil {
				return e
			}
			b, e := get[Record](t, "record", d.To)
			if e != nil {
				return e
			}
			if projectPaused(t, a.BaseID) || projectPaused(t, b.BaseID) {
				return projectPausedError()
			}
			if a.Archived || b.Archived {
				return Bad("Dependencies require active records.")
			}
			for _, v := range all[Dependency](t, "dependency") {
				if v.ID != d.ID && v.From == d.From && v.To == d.To {
					return Bad("This dependency already exists.")
				}
			}
			if e = t.put("dependency", d); e != nil {
				return e
			}
			if _, _, e = Graph(all[Record](t, "record"), all[Dependency](t, "dependency")); e != nil {
				return e
			}
			t.event("dependency.saved", d.To, b.Title, map[string]any{"from": d.From, "lag": d.Lag})
			result = d
		case "dependencies.delete":
			a, e := input[struct {
				ID      string `json:"id"`
				Version int64  `json:"version"`
			}](data)
			if e != nil {
				return e
			}
			d, e := get[Dependency](t, "dependency", a.ID)
			if e != nil {
				return e
			}
			if e = t.remove("dependency", a.ID, a.Version); e != nil {
				return e
			}
			t.event("dependency.deleted", d.To, "Dependency removed", nil)
			result = map[string]bool{"deleted": true}
		case "times.save":
			a, e := input[TimeEntry](data)
			if e != nil {
				return e
			}
			if _, e = date(a.Date); e != nil {
				return e
			}
			if !finite(a.Hours) || a.Hours <= 0 || a.Hours > 24 || len(a.Note) > 2000 {
				return Bad("Log more than 0 and at most 24 hours.")
			}
			r, e := get[Record](t, "record", a.RecordID)
			if e != nil {
				return e
			}
			if r.Archived {
				return Bad("Cannot log time against archived work.")
			}
			for _, v := range all[Record](t, "record") {
				if v.ParentID == r.ID && !v.Archived {
					return Bad("Log time against leaf work, not summaries.")
				}
			}
			if _, e = get[Resource](t, "resource", a.ResourceID); e != nil {
				return e
			}
			total := a.Hours
			for _, v := range all[TimeEntry](t, "time") {
				if v.ID != a.ID && v.ResourceID == a.ResourceID && v.Date == a.Date {
					total += v.Hours
				}
			}
			if total > 24.000001 {
				return Bad("A resource cannot log more than 24 hours in one day.")
			}
			if e = t.put("time", a); e != nil {
				return e
			}
			t.event("time.logged", a.RecordID, r.Title, map[string]any{"hours": a.Hours, "resourceId": a.ResourceID})
			result = a
		case "comments.create":
			a, e := input[struct {
				RecordID  string            `json:"recordId"`
				Body      string            `json:"body"`
				Attention *attentionComment `json:"attention,omitempty"`
			}](data)
			if e != nil {
				return e
			}
			if !text(a.Body, 20000) {
				return Bad("Comment must contain 1–20,000 characters.")
			}
			r, e := get[Record](t, "record", a.RecordID)
			if e != nil {
				return e
			}
			c := &Comment{RecordID: a.RecordID, Body: a.Body, AuthorID: p.ID}
			if e = t.put("comment", c); e != nil {
				return e
			}
			if a.Attention != nil {
				if e = t.checkAttentionComment(p, r, c, a.Attention); e != nil {
					return e
				}
			}
			t.event("comment.added", r.ID, r.Title, nil)
			result = c
		case "automations.save":
			a, e := input[Rule](data)
			if e != nil {
				return e
			}
			if e = checkedName(a.Name); e != nil {
				return e
			}
			if _, e = get[Base](t, "base", a.BaseID); e != nil {
				return e
			}
			if a.Trigger != "record.created" && a.Trigger != "status.changed" {
				return Bad("Choose record.created or status.changed.")
			}
			if len(a.Conditions) > 10 {
				return Bad("An automation supports up to 10 conditions.")
			}
			dummy := &Record{Fields: map[string]any{}}
			if e = setValue(dummy, a.ActionField, a.ActionValue); e != nil {
				return e
			}
			if e = t.put("rule", a); e != nil {
				return e
			}
			t.event("automation.saved", a.ID, a.Name, nil)
			result = a
		case "documents.save":
			a, e := input[Document](data)
			if e != nil {
				return e
			}
			if !text(a.Title, 240) || len(a.Body) > 200000 {
				return Bad("A document title is required; documents support up to 200 KB of text.")
			}
			if a.BaseID != "" {
				if _, e = get[Base](t, "base", a.BaseID); e != nil {
					return e
				}
			}
			if e = t.put("document", a); e != nil {
				return e
			}
			t.event("document.saved", a.ID, a.Title, nil)
			result = a
		case "schedule.commit":
			a, e := input[ScheduleInput](data)
			if e != nil {
				return e
			}
			if a.Revision != t.store.revision {
				return Conflict()
			}
			records := all[Record](t, "record")
			plan, e := Plan(a.Start, t.store.revision, records, all[Resource](t, "resource"), all[Dependency](t, "dependency"), all[Base](t, "base"), all[TimeEntry](t, "time"))
			if e != nil {
				return e
			}
			if len(plan.Unscheduled) > 0 {
				return Bad("Resolve all unscheduled work before applying a workspace schedule.")
			}
			for _, r := range records {
				if v, ok := plan.Entries[r.ID]; ok && v.Start != "" && v.Due != "" {
					r.Start = v.Start
					r.Due = v.Due
					if e = t.put("record", r); e != nil {
						return e
					}
				}
			}
			t.event("schedule.applied", "workspace", "Resource-levelled schedule", map[string]any{"finish": plan.Finish, "records": len(plan.Entries)})
			result = plan
		case "baselines.create":
			a, e := input[struct {
				Name   string `json:"name"`
				BaseID string `json:"baseId"`
			}](data)
			if e != nil {
				return e
			}
			if e = checkedName(a.Name); e != nil {
				return e
			}
			if projectPaused(t, a.BaseID) {
				return projectPausedError()
			}
			b := &Baseline{Name: a.Name, BaseID: a.BaseID, Records: map[string]ScheduleEntry{}}
			for _, r := range all[Record](t, "record") {
				if !r.Archived && !projectPaused(t, r.BaseID) && (a.BaseID == "" || r.BaseID == a.BaseID) {
					b.Records[r.ID] = ScheduleEntry{r.ID, r.Start, r.Due, r.Estimate}
				}
			}
			if e = t.put("baseline", b); e != nil {
				return e
			}
			t.event("baseline.created", b.ID, b.Name, nil)
			result = b
		case "pipelines.save":
			if e := requireAdmin(p); e != nil {
				return e
			}
			a, e := input[Pipeline](data)
			if e != nil {
				return e
			}
			if e = validatePipeline(t, a); e != nil {
				return e
			}
			if e = t.put("pipeline", a); e != nil {
				return e
			}
			t.event("pipeline.saved", a.ID, a.Name, nil)
			result = a
		case "pipelines.run":
			if e := requireAdmin(p); e != nil {
				return e
			}
			a, e := input[struct {
				ID       string `json:"id"`
				RecordID string `json:"recordId"`
				Commit   string `json:"commit"`
			}](data)
			if e != nil {
				return e
			}
			r, e := queueRun(t, a.ID, a.RecordID, a.Commit)
			if e != nil {
				return e
			}
			result = r
		case "runs.approve", "runs.cancel":
			if e := requireAdmin(p); e != nil {
				return e
			}
			a, e := input[struct {
				ID      string `json:"id"`
				Version int64  `json:"version"`
			}](data)
			if e != nil {
				return e
			}
			r, e := get[Run](t, "run", a.ID)
			if e != nil {
				return e
			}
			if r.Version != a.Version {
				return Conflict()
			}
			if op == "runs.approve" {
				if r.Status != "approval" {
					return Bad("This run is not awaiting approval.")
				}
				expiry, err := time.Parse(time.RFC3339Nano, r.LeaseUntil)
				if r.LeaseHash == "" || err != nil || time.Now().After(expiry) {
					return Bad("The runner must hold an active lease before approval.")
				}
				if r.CancelRequested {
					return Bad("This run is being cancelled.")
				}
				r.ApprovedBy = p.ID
				r.Status = "running"
			} else {
				if terminal(r.Status) {
					return Bad("This run has already finished.")
				}
				r.CancelRequested = true
				if r.Status != "running" && r.Status != "approval" {
					r.Status = "cancelled"
					r.FinishedAt = Now()
				}
			}
			if e = t.put("run", r); e != nil {
				return e
			}
			t.event(op, r.ID, r.Pipeline.Name, nil)
			r.LeaseHash = ""
			result = r
		default:
			return Bad("Unknown command: " + op)
		}
		var e error
		result, e = t.projectedResult(p, result)
		return e
	})
	return result, err
}
func saveRecord(t *Tx, r *Record) (*Record, error) {
	if projectPaused(t, r.BaseID) {
		return nil, projectPausedError()
	}
	var old *Record
	if r.ID != "" {
		var e error
		old, e = get[Record](t, "record", r.ID)
		if e != nil {
			return nil, e
		}
		r.Key = old.Key
	} else {
		r.ID = ID()
		b, e := get[Base](t, "base", r.BaseID)
		if e != nil {
			return nil, e
		}
		n := 0
		for _, v := range all[Record](t, "record") {
			if v.BaseID == b.ID {
				var x int
				_, _ = fmt.Sscanf(v.Key, b.Prefix+"-%d", &x)
				if x > n {
					n = x
				}
			}
		}
		r.Key = fmt.Sprintf("%s-%03d", b.Prefix, n+1)
		if r.Position == 0 {
			r.Position = float64(n+1) * 1024
		}
	}
	if r.Assignees == nil {
		r.Assignees = []string{}
	}
	if r.Tags == nil {
		r.Tags = []string{}
	}
	if r.Fields == nil {
		r.Fields = map[string]any{}
	}
	if t.writer != nil {
		if e := t.authorizeFieldChanges(*t.writer, t, "record", mustJSON(old), mustJSON(r)); e != nil {
			return nil, e
		}
	}
	if e := t.preserveHidden(r, old); e != nil {
		return nil, e
	}
	if e := t.authorizeValidationInputs(r, old); e != nil {
		return nil, e
	}
	if e := validateRecord(t, r, old); e != nil {
		return nil, e
	}
	// First-child conversion prevents parent effort from being counted a second time.
	if r.ParentID != "" && (old == nil || r.ParentID != old.ParentID) {
		p, e := get[Record](t, "record", r.ParentID)
		if e != nil {
			return nil, e
		}
		if t.writer != nil && !t.fieldAllowed(*t.writer, "record", "write", p.BaseID, p.ID, "estimate") {
			return nil, Forbidden()
		}
		for _, v := range all[TimeEntry](t, "time") {
			if v.RecordID == p.ID {
				return nil, Bad("This parent already has time entries. Move them to leaf work before adding children.")
			}
		}
		if p.Estimate != 0 {
			p.Estimate = 0
			if e = t.put("record", p); e != nil {
				return nil, e
			}
			t.event("summary.converted", p.ID, p.Title, nil)
		}
	}
	if e := t.authorizePotentialAutomations(r); e != nil {
		return nil, e
	}
	trigger := ""
	if old == nil {
		trigger = "record.created"
	} else if old.Status != r.Status {
		trigger = "status.changed"
	}
	// Reviewer-created issues remain unassigned for maintainer triage, even
	// in a project with an automatic assignment rule.
	if trigger != "" && t.actor.Role != "reviewer" {
		rules := all[Rule](t, "rule")
		sort.Slice(rules, func(i, j int) bool { return rules[i].ID < rules[j].ID })
		original := clone(*r)
		for _, rule := range rules {
			if !rule.Enabled || rule.BaseID != r.BaseID || rule.Trigger != trigger {
				continue
			}
			if e := t.authorizeAutomationFields(rule, r); e != nil {
				return nil, e
			}
			match := true
			for _, f := range rule.Conditions {
				if !matches(rawValue(&original, f.Field), f) {
					match = false
				}
			}
			if match {
				if e := setValue(r, rule.ActionField, rule.ActionValue); e != nil {
					return nil, e
				}
				t.event("automation.executed", r.ID, rule.Name, map[string]any{"ruleId": rule.ID})
			}
		}
		if e := validateRecord(t, r, old); e != nil {
			return nil, e
		}
	}
	if e := t.put("record", r); e != nil {
		return nil, e
	}
	if _, _, e := Graph(all[Record](t, "record"), all[Dependency](t, "dependency")); e != nil {
		return nil, e
	}
	action := "record.created"
	var details any
	if old != nil {
		action = "record.updated"
		details = map[string]any{"before": old, "after": r}
	}
	t.event(action, r.ID, r.Title, details)
	return r, nil
}
func setValue(r *Record, field string, value any) error {
	switch field {
	case "status", "priority":
		s, ok := value.(string)
		if !ok {
			return Bad("Status and priority need a string value.")
		}
		if field == "status" {
			r.Status = s
		} else {
			r.Priority = s
		}
	case "assignees":
		switch values := value.(type) {
		case []string:
			r.Assignees = values
		case []any:
			r.Assignees = []string{}
			for _, v := range values {
				id, ok := v.(string)
				if !ok {
					return Bad("Assignees must be an array of resource ids.")
				}
				r.Assignees = append(r.Assignees, id)
			}
		default:
			return Bad("Assignees must be an array of resource ids.")
		}
	default:
		if !strings.HasPrefix(field, "fields.") {
			return Bad("Only status, priority, assignees and custom fields support this action.")
		}
		if r.Fields == nil {
			r.Fields = map[string]any{}
		}
		r.Fields[strings.TrimPrefix(field, "fields.")] = value
	}
	return nil
}
