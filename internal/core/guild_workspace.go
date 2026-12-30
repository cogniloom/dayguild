package core

import (
	"github.com/cogniloom/dayguild/internal/codex"
	"regexp"
	"slices"
	"time"
)

// Local paths and repository URLs stay on Connect. These catalog IDs have
// meaning only within one member's authenticated pairing and installation.
type WorkspaceSource struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}
type WorkspaceBinding struct {
	ProjectID string `json:"projectId"`
	Kind      string `json:"kind"`
	SourceID  string `json:"sourceId,omitempty"`
}
type WorkspaceReport struct {
	InstallationID string             `json:"installationId"`
	Sources        []WorkspaceSource  `json:"sources"`
	Bound          []WorkspaceBinding `json:"bound"`
}
type WorkspaceLink struct {
	Isolated  bool   `json:"isolated"`
	ProjectID string `json:"projectId"`
	SourceID  string `json:"sourceId"`
}
type WorkspaceHost struct {
	Isolation bool `json:"isolation"`
	WorkspaceReport
	Platform string          `json:"platform"`
	Seen     int64           `json:"seen"`
	Links    []WorkspaceLink `json:"links"`
}

// Only the browser can change Links. Remember the first acknowledgment
// independently of the current binding so reconnects never replay a task.
type workspaceCatalog struct {
	WorkspaceHost
	Runner     int
	Confirmed  map[string]bool
	DrainUntil int64 `json:",omitempty"`
}

const workspaceFresh = 90

var (
	workspaceID    = regexp.MustCompile(`^[a-f0-9]{64}$`)
	workspaceLabel = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,99}(/[a-zA-Z0-9][a-zA-Z0-9._-]{0,99})?$`)
)

func (v WorkspaceReport) valid() bool {
	if len(v.Sources) > 256 || len(v.Bound) > 256 {
		return false
	}
	sources, projects := map[string]bool{}, map[string]bool{}
	for _, s := range v.Sources {
		if !workspaceID.MatchString(s.ID) || !workspaceLabel.MatchString(s.Label) || sources[s.ID] {
			return false
		}
		sources[s.ID] = true
	}
	for _, b := range v.Bound {
		if b.ProjectID == "" || len(b.ProjectID) > 128 || projects[b.ProjectID] {
			return false
		}
		projects[b.ProjectID] = true
		switch b.Kind {
		case "local", "folder":
			if b.SourceID != "" {
				return false
			}
		case "managed":
			if !workspaceID.MatchString(b.SourceID) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (v WorkspaceReport) has(id string) bool {
	return slices.ContainsFunc(v.Sources, func(s WorkspaceSource) bool { return s.ID == id })
}

func (v WorkspaceReport) binding(project string) WorkspaceBinding {
	for _, b := range v.Bound {
		if b.ProjectID == project {
			return b
		}
	}
	return WorkspaceBinding{}
}

func (a *GuildPrivate) workspaceConnected(slot int) bool {
	return a.Config.Mode == "byos" && a.Config.Paired && a.Config.Connected && (len(a.Runners) == 0 && slot == 0 || slot >= 0 && slot < len(a.Runners) && a.Runners[slot].Connected)
}

func (t *Tx) workspaceAllowed(p Principal, project string) bool {
	b, e := get[Base](t, "base", project)
	return e == nil && b.Kind == "project" && !b.Paused && !t.hasFieldRestrictions(p) && t.canEntity(p, "base", t.raw("base", project), true)
}

func (s *Service) ReportWorkspaces(id, token string, options GuildClaimOptions, v WorkspaceReport) ([]WorkspaceLink, error) {
	links := []WorkspaceLink{}
	installation := options.Installation
	if !options.Workspaces || options.Parallelism < 1 || options.Parallelism > codex.MaxParallelism || v.InstallationID == "" || v.InstallationID != installation.ID || !v.valid() {
		return nil, Bad("Invalid Connect catalog.")
	}
	err := s.Store.Write(Principal{}, func(t *Tx) error {
		a, e := t.worker(id, token)
		if e != nil || !a.workspaceConnected(a.runner) {
			return Forbidden()
		}
		u, e := get[User](t, "user", id)
		if e != nil {
			return Forbidden()
		}
		p := principal(u)
		// Never store a path or a guessed foreign ID, even in a private field.
		v.Bound = slices.DeleteFunc(slices.Clone(v.Bound), func(b WorkspaceBinding) bool { return !t.workspaceAllowed(p, b.ProjectID) })
		var h *workspaceCatalog
		for i := range a.Workspaces {
			if a.Workspaces[i].InstallationID == installation.ID {
				h = &a.Workspaces[i]
				if h.Runner != a.runner {
					return Forbidden()
				}
				break
			}
		}
		if h == nil {
			if len(a.Workspaces) >= 32 {
				return Bad("Too many Connect catalogs.")
			}
			a.Workspaces = append(a.Workspaces, workspaceCatalog{Runner: a.runner, Confirmed: map[string]bool{}})
			h = &a.Workspaces[len(a.Workspaces)-1]
		}
		var wake []string
		for _, l := range h.Links {
			if options.Isolation != l.Isolated || !t.workspaceAllowed(p, l.ProjectID) || !v.has(l.SourceID) || v.binding(l.ProjectID).Kind == "local" {
				continue
			}
			links = append(links, l)
			if b := v.binding(l.ProjectID); b.Kind == "managed" && b.SourceID == l.SourceID && !h.Confirmed[l.ProjectID] {
				h.Confirmed[l.ProjectID] = true
				wake = append(wake, l.ProjectID)
			}
		}
		now := time.Now().Unix()
		unchanged := len(wake) == 0 && h.Isolation == options.Isolation && h.Platform == installation.Platform && slices.Equal(v.Sources, h.Sources) && slices.Equal(v.Bound, h.Bound)
		if unchanged && now-h.Seen < 30 {
			return nil
		}
		h.Isolation = options.Isolation
		h.WorkspaceReport, h.Platform, h.Seen = v, installation.Platform, now
		t.silent = true
		if e = t.put(guildPrivate, a); e != nil {
			return e
		}
		for _, project := range wake {
			if e = t.wakeWorkspaceWaits(id, project); e != nil {
				return e
			}
		}
		if len(wake) > 0 {
			t.silent = false
		}
		return nil
	})
	return links, err
}

func (s *Service) workspaceMember(t *Tx, p Principal) (*GuildPrivate, error) {
	if p.ID == "" || p.TokenID != "" || p.TokenScope != "" || p.guildMCP != nil || p.TenantID != s.TenantID || t.validatePrincipal(p) != nil {
		return nil, Forbidden()
	}
	u, e := get[User](t, "user", p.ID)
	if e != nil || !activeUser(u) {
		return nil, Forbidden()
	}
	return t.personal(p.ID), nil
}

func (s *Service) GuildWorkspaces(p Principal) ([]WorkspaceHost, error) {
	hosts := []WorkspaceHost{}
	e := s.Store.Read(func(t *Tx) error {
		a, e := s.workspaceMember(t, p)
		if e != nil {
			return e
		}
		for _, h := range a.Workspaces {
			v := h.WorkspaceHost
			if !a.workspaceConnected(h.Runner) {
				v.Seen = 0
			}
			v.Sources = append([]WorkspaceSource{}, v.Sources...)
			v.Bound = []WorkspaceBinding{}
			v.Links = []WorkspaceLink{}
			for _, b := range h.Bound {
				if t.workspaceAllowed(p, b.ProjectID) {
					v.Bound = append(v.Bound, b)
				}
			}
			for _, l := range h.Links {
				if t.workspaceAllowed(p, l.ProjectID) {
					v.Links = append(v.Links, l)
				}
			}
			hosts = append(hosts, v)
		}
		return nil
	})
	return hosts, e
}

func (s *Service) LinkWorkspace(p Principal, installation string, link WorkspaceLink, expectedSource string) error {
	return s.Store.Write(p, func(t *Tx) error {
		a, e := s.workspaceMember(t, p)
		if e != nil || !t.workspaceAllowed(p, link.ProjectID) {
			return Forbidden()
		}
		var h *workspaceCatalog
		var previous string
		for i := range a.Workspaces {
			host := &a.Workspaces[i]
			if host.InstallationID == installation {
				h = host
			}
			for _, l := range host.Links {
				if l.ProjectID == link.ProjectID {
					if host.InstallationID != installation {
						return Bad("Unlink the current computer first.")
					}
					previous = l.SourceID
				} else if host.InstallationID == installation && l.SourceID == link.SourceID {
					return Bad("This checkout already belongs to another project.")
				}
			}
		}
		if h == nil {
			return Forbidden()
		}
		if expectedSource != "" && previous != expectedSource {
			return Conflict()
		}
		if link.SourceID != "" {
			if h.Isolation != link.Isolated {
				return Bad("Connect changed its isolation mode. Refresh the folder list.")
			}
			if previous != "" && previous != link.SourceID {
				return Bad("Unlink the current checkout first.")
			}
			if !a.workspaceConnected(h.Runner) || time.Now().Unix()-h.Seen > workspaceFresh || !h.has(link.SourceID) {
				return Bad("Reconnect this computer and refresh the checkout list.")
			}
			if h.binding(link.ProjectID).Kind == "local" {
				return Bad("Remove the local override in Connect first.")
			}
			projects := map[string]bool{link.ProjectID: true}
			for _, b := range h.Bound {
				projects[b.ProjectID] = true
			}
			for _, l := range h.Links {
				projects[l.ProjectID] = true
			}
			if len(projects) > 256 {
				return Bad("Too many checkout links on this computer.")
			}
		}
		if previous == link.SourceID {
			return nil
		}
		t.silent = true
		for _, j := range all[GuildJob](t, guildRun) {
			if j.Owner != p.ID || j.workerKind() != "task" || (j.State != "running" && j.State != "queued") || j.projectID(t) != link.ProjectID {
				continue
			}
			if j.LocalEvidence != "" && j.State == "queued" && j.Lease == "" {
				if err := j.finish(t, "cancelled", "The workspace changed before review."); err != nil {
					return err
				}
				continue
			}
			if j.State == "running" || j.ThreadID != "" || j.Turns > 0 || j.Workspace != nil {
				return Bad("Finish or stop the active project run before changing its checkout.")
			}
			// A pending wakeup has no lease or execution history. Withdrawing
			// its link must expose the original blocked result again, never
			// launch the follow-up in the default folder.
			if link.SourceID == "" && j.WorkspaceChanged && j.EvidenceFrom != "" && j.Lease == "" {
				if e := t.remove(guildRun, j.ID, j.Version); e != nil {
					return e
				}
				t.silent = false
			}
		}
		h.Links = slices.DeleteFunc(h.Links, func(l WorkspaceLink) bool { return l.ProjectID == link.ProjectID })
		delete(h.Confirmed, link.ProjectID)
		if link.SourceID != "" {
			h.Links = append(h.Links, link)
			h.DrainUntil = 0
		}
		return t.put(guildPrivate, a)
	})
}

// Once work starts, continuation, QA, recovery and handoffs must inspect
// the same files. Even an explicit mode change cannot silently move a run
// from an issue clone back into the shared checkout.
type workspaceAffinity struct {
	InstallationID, ProjectID, SourceID string
	Runner                              int
	Isolated                            bool
}

// workspaceRoute has already verified the live binding. Keep the label out
// of the stored affinity, shared assignment and developer instructions.
func (a *GuildPrivate) linkedSourceLabel(route *workspaceAffinity) string {
	if route == nil || route.Runner != a.runner {
		return ""
	}
	for _, host := range a.Workspaces {
		if host.Runner != route.Runner || host.InstallationID != route.InstallationID {
			continue
		}
		for _, source := range host.Sources {
			if source.ID == route.SourceID {
				return source.Label
			}
		}
	}
	return ""
}

func (j *GuildJob) concurrencyJob(t *Tx, workspace *workspaceAffinity) codex.Job {
	candidate := codex.Job{ID: j.ID, Kind: j.workerKind(), ThreadID: j.ThreadID, ProjectID: j.projectID(t), RecordID: j.RecordID}
	if workspace != nil {
		candidate.ProjectID = workspace.ProjectID
		candidate.WorkspaceSourceID = workspace.SourceID
		candidate.Isolated = workspace.Isolated
	}
	return candidate
}

// Enforce the selected installation even for jobs discovered during a claim.
// Never let an unavailable host or a legacy claim fall back to an empty folder.
func (a *GuildPrivate) workspaceRoute(t *Tx, j *GuildJob, o GuildClaimOptions, now int64) (*workspaceAffinity, bool, *workspaceCatalog) {
	if j.workerKind() != "task" || len(a.Workspaces) == 0 {
		return nil, j.Workspace == nil, nil
	}
	project := j.projectID(t)
	for i := range a.Workspaces {
		h := &a.Workspaces[i]
		for _, l := range h.Links {
			if l.ProjectID != project {
				continue
			}
			if h.Runner != a.runner || h.InstallationID != o.Installation.ID || o.Parallelism == 0 ||
				(o.Workspaces && o.Isolation != l.Isolated) || h.Isolation != l.Isolated || j.TokenID != "" || j.TokenScope != "" ||
				!a.workspaceConnected(a.runner) || now-h.Seen > workspaceFresh || !h.has(l.SourceID) {
				return nil, false, nil
			}
			route := workspaceAffinity{h.InstallationID, project, l.SourceID, h.Runner, l.Isolated}
			if j.Workspace != nil && *j.Workspace != route {
				return nil, false, nil
			}
			b := h.binding(project)
			u, e := get[User](t, "user", a.ID)
			if e != nil || !t.workspaceAllowed(principal(u), project) {
				return nil, false, nil
			}
			// Only a valid, unacknowledged link on this installation can
			// ask for an idle sync. Local overrides and mismatches never drain.
			if !h.Confirmed[project] && (b.Kind == "" || b.Kind == "folder") {
				return nil, false, h
			}
			// A failed idle sync makes Connect omit both workspace headers
			// until its next idle sync. A fresh report from this same pairing
			// can justify yielding a slot above, never granting a lease.
			if !o.Workspaces {
				return nil, false, nil
			}
			return &route, h.Confirmed[project] && b.Kind == "managed" && b.SourceID == l.SourceID, nil
		}
	}
	return nil, j.Workspace == nil, nil
}

// Connect only adopts new links when no local jobs are running. Give the
// existing leases time to finish and allow an idle long poll (25s) plus sync.
// Clamp the deadline on early completion. Heartbeats and repeated reports
// never extend it; a broken sync cannot keep ordinary assignments paused.
func (a *GuildPrivate) drainForWorkspace(t *Tx, h *workspaceCatalog, now, localDeadline int64) (bool, error) {
	until := max(now, localDeadline) + 45
	if h.DrainUntil == 0 || until < h.DrainUntil {
		h.DrainUntil = until
		t.silent = true
		if err := t.put(guildPrivate, a); err != nil {
			return false, err
		}
	}
	return now < h.DrainUntil, nil
}
