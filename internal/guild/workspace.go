package guild

import (
	"net/http"

	"github.com/cogniloom/dayguild/internal/core"
)

// Invoked only after browser authentication and, on mutation, CSRF checks.
func (s *Server) workspaces(w http.ResponseWriter, r *http.Request, i *instance, p core.Principal) error {
	if r.Method == "POST" {
		var change struct {
			ExpectedIsolation bool    `json:"expectedIsolation"`
			InstallationID    string  `json:"installationId"`
			ProjectID         string  `json:"projectId"`
			ExpectedSourceID  string  `json:"expectedSourceId"`
			SourceID          *string `json:"sourceId"`
		}
		if e := decodeBody(w, r, &change); e != nil {
			return e
		}
		if change.SourceID == nil || !installationID.MatchString(change.InstallationID) || change.ProjectID == "" {
			return core.Bad("Choose a computer, project and checkout.")
		}
		if e := i.svc.LinkWorkspace(p, change.InstallationID, core.WorkspaceLink{ProjectID: change.ProjectID, SourceID: *change.SourceID, Isolated: change.ExpectedIsolation}, change.ExpectedSourceID); e != nil {
			return e
		}
		s.wake.signal(p.TenantID + "/" + p.ID)
	}
	hosts, e := i.svc.GuildWorkspaces(p)
	if e != nil {
		return e
	}
	output(w, 200, map[string]any{"guildId": p.TenantID, "userId": p.ID, "hosts": hosts})
	return nil
}

func reportWorkspaces(w http.ResponseWriter, r *http.Request, i *instance, id, token string) error {
	var report core.WorkspaceReport
	if e := decodeBody(w, r, &report); e != nil {
		return e
	}
	o := claimOptions(r, "byos")
	if o.Parallelism == 0 || !o.Workspaces || o.Installation.ID == "" {
		return core.Forbidden()
	}
	links, e := i.svc.ReportWorkspaces(id, token, o, report)
	if e != nil {
		return e
	}
	out := map[string]any{"links": links}
	if len(r.Header.Values("X-Dayguild-Review-Candidates")) == 1 && r.Header.Get("X-Dayguild-Review-Candidates") == "1" {
		out["reviews"] = i.svc.ReviewCandidates(id, token, o)
	}
	output(w, 200, out)
	return nil
}
