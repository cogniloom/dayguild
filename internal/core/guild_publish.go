package core

import (
	"crypto/hmac"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
)

type PublishAction struct {
	Op, ID, Lease, Ticket string
	Manifest              codex.ResultManifest
	Receipts              []string
}

var resultCommit = regexp.MustCompile(`^[a-f0-9]{40}([a-f0-9]{24})?$`)
var resultName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9 ._-]{0,159}$`)

func validManifest(m codex.ResultManifest) bool {
	if !text(m.Title, 180) || len(m.Summary) > 2000 || len(m.Tests) > 2000 || len(m.Snapshot) > 160 || len(m.Engine) > 160 || len(m.Platform) > 160 || len(m.Changes) > 200 || len(m.Files) < 1 || len(m.Files) > 64 {
		return false
	}
	for _, c := range m.Changes {
		if !text(c.Path, 300) || path.Clean(c.Path) != c.Path || c.Path == "." || c.Path == ".." || strings.HasPrefix(c.Path, "../") || strings.HasPrefix(c.Path, "/") ||
			strings.ContainsAny(c.Path, "\\:\x00\r\n") || len(c.Summary) > 300 || c.Status != "added" && c.Status != "modified" && c.Status != "removed" {
			return false
		}
	}
	seen := map[string]bool{}
	var total int64
	for _, f := range m.Files {
		name := strings.ToLower(f.Name)
		if !resultName.MatchString(f.Name) || seen[name] || len(f.Label) > 160 || !resultHex.MatchString(f.SHA256) || f.Size < 1 || f.Size > 16<<30 || f.Verified != (f.Kind == "build") {
			return false
		}
		total += f.Size
		seen[name] = true
		ext := path.Ext(name)
		switch f.Kind {
		case "image":
			if !has([]string{".png", ".jpg", ".jpeg", ".webp"}, ext) {
				return false
			}
		case "video":
			if ext != ".mp4" && ext != ".webm" {
				return false
			}
		case "audio":
			if !has([]string{".mp3", ".wav", ".ogg", ".m4a"}, ext) {
				return false
			}
		case "build", "source":
			if ext != ".zip" && !strings.HasSuffix(name, ".tar.gz") {
				return false
			}
			if f.Kind == "build" && (f.Name != "build.zip" || !text(m.Engine, 160) || !resultCommit.MatchString(m.Snapshot) || !text(m.Tests, 2000) || !text(m.Platform, 160)) {
				return false
			}
		case "diff":
			if !has([]string{".diff", ".patch", ".txt"}, ext) {
				return false
			}
		default:
			return false
		}
	}
	return total <= 32<<30
}

// An upload may outlive the agent lease. Never carry its permission to a
// different run, account, endpoint, pairing or workspace binding.
func publicationActive(a *GuildPrivate, r *resultRevision) bool {
	if !a.Config.Background || !a.workspaceConnected(a.runner) {
		return false
	}
	for _, h := range a.Workspaces {
		if h.Runner != a.runner || h.InstallationID != r.Installation || !h.Confirmed[r.Project] || !h.has(r.Source) {
			continue
		}
		b := h.binding(r.Project)
		if b.Kind != "managed" || b.SourceID != r.Source {
			continue
		}
		for _, l := range h.Links {
			if l.ProjectID == r.Project && l.SourceID == r.Source && h.Isolation == l.Isolated {
				return true
			}
		}
	}
	return false
}

func (t *Tx) reserveResult(p Principal, worker *GuildPrivate, token, installation string, a PublishAction, now int64) (any, error) {
	j, e := get[GuildJob](t, guildRun, a.ID)
	if e != nil || j.Owner != p.ID || j.Kind != "task" || j.Runner != worker.runner || j.Workspace == nil ||
		installation == "" || j.InstallationID != installation || j.Workspace.InstallationID != installation || !j.CanApprove ||
		j.AutonomyRole == "qa" || j.TokenID != "" || j.TokenScope != "" || !j.activelyWorking(now) || !hmac.Equal([]byte(j.Lease), []byte(a.Lease)) {
		return nil, Forbidden()
	}
	if _, e = j.actor(t); e != nil {
		return nil, e
	}
	project := j.projectID(t)
	st := t.resultStore(project)
	if project != j.Workspace.ProjectID || st.Endpoint == "" || !t.resultProject(p, project) {
		return nil, Forbidden()
	}
	ticket := HashToken("publish\n" + j.Lease + "\n" + j.ID + "\n" + token)
	id := HashToken(ticket)[:24]
	r := &resultRevision{Meta: Meta{ID: id}, Project: project, Record: j.RecordID, Job: j.ID, Publisher: p.ID,
		Pair: HashToken(token), Installation: installation, Source: j.Workspace.SourceID, Endpoint: st.Endpoint,
		SourceVersion: j.SourceVersion, Turn: j.Turns, StorageVersion: st.Version, Expires: now + 7*86400, State: "reserved"}
	if !publicationActive(worker, r) {
		return nil, Forbidden()
	}
	if old, e := get[resultRevision](t, resultKind, id); e == nil {
		if old.StorageVersion != st.Version || old.State == "failed" {
			return nil, Conflict()
		}
	} else if e = t.put(resultKind, r); e != nil {
		return nil, e
	}
	return map[string]string{"ticket": ticket}, nil
}

func (s *Service) PublishResult(id, token, installation string, a PublishAction) (any, error) {
	var out any = map[string]bool{"ok": true}
	e := s.Store.Write(Principal{}, func(t *Tx) error {
		t.silent = true
		now := time.Now().Unix()
		worker, e := t.worker(id, token)
		if e != nil {
			return e
		}
		u, e := get[User](t, "user", id)
		if e != nil || !activeUser(u) || !principal(u).IsAdmin() {
			return Forbidden()
		}
		p := principal(u)
		if a.Op == "reserve" {
			out, e = t.reserveResult(p, worker, token, installation, a, now)
			return e
		}
		if !resultHex.MatchString(a.Ticket) {
			return Forbidden()
		}
		r, e := get[resultRevision](t, resultKind, HashToken(a.Ticket)[:24])
		if e != nil || r.Expires <= now || r.Publisher != id || r.Pair != HashToken(token) || r.Installation != installation || !publicationActive(worker, r) {
			return Forbidden()
		}
		if a.Op == "fail" {
			if r.Published != "" {
				return Conflict()
			}
			if r.State == "failed" {
				return nil
			}
			r.State = "failed"
			r.Manifest = codex.ResultManifest{}
			return t.put(resultKind, r)
		}
		st := t.resultStore(r.Project)
		if st.Endpoint != r.Endpoint || st.Version != r.StorageVersion || !t.resultProject(p, r.Project) || !t.canRecord(p, r.Record, true) {
			return Forbidden()
		}
		if r.Published != "" {
			if a.Op == "finish" && r.State != "revoked" {
				return nil
			}
			return Conflict()
		}
		j, e := get[GuildJob](t, guildRun, r.Job)
		record := t.resultRecord(p, r.Project, r.Record)
		if e != nil || r.State == "failed" || j.Turns != r.Turn || j.Owner != id || j.Runner != worker.runner || j.InstallationID != installation ||
			record == nil || j.RecordID != record.ID || j.SourceVersion != r.SourceVersion || !hasString(record.Assignees, j.AgentID) {
			return Conflict()
		}
		switch j.State {
		case "running":
			if !j.activelyWorking(now) {
				return Conflict()
			}
			if a.Op == "finish" || a.Op == "check" {
				return &Problem{425, "Waiting for the assignment result."}
			}
		case "review", "done", "submitted":
		default:
			return Conflict()
		}
		if record.Version != r.SourceVersion && !(record.Version == r.SourceVersion+1 && t.closedTask(record) && (j.State == "done" || j.State == "submitted")) {
			return Conflict()
		}
		key, e := s.resultKey(st)
		if e != nil {
			return e
		}
		switch a.Op {
		case "check":
			return nil
		case "start":
			if !validManifest(a.Manifest) {
				return Bad("Invalid project result manifest.")
			}
			if r.State == "reserved" {
				r.Manifest = a.Manifest
				r.State = "uploading"
				for range r.Manifest.Files {
					r.Objects = append(r.Objects, ID())
				}
				if e = t.put(resultKind, r); e != nil {
					return e
				}
			} else if resultJSON(r.Manifest) != resultJSON(a.Manifest) {
				return Conflict()
			}
			urls := []string{}
			for n := range r.Manifest.Files {
				urls = append(urls, s.resultLink(r, n, "write", min(now+7200, r.Expires)).url(key))
			}
			out = map[string]any{"urls": urls}
			return nil
		case "finish":
			if r.State != "uploading" || len(a.Receipts) != len(r.Objects) {
				return Conflict()
			}
			for n, receipt := range a.Receipts {
				version, err := s.resultLink(r, n, "write", 0).receipt(key, receipt)
				if err != nil {
					return err
				}
				r.Versions = append(r.Versions, version)
			}
			r.State = "ready"
			r.Published = Now()
			t.silent = false
			if e = t.put(resultKind, r); e != nil {
				return e
			}
			return t.notice(id, r.Project, "Results ready", "New files are available for review on a project issue.")
		default:
			return Missing()
		}
	})
	return out, e
}
