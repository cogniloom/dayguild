package codex

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"regexp"
	"sort"
	"time"
)

var workspaceLabel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}(/[A-Za-z0-9][A-Za-z0-9._-]{0,99})?$`)

type workspaceSource struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}
type workspaceBinding struct {
	Isolated  bool   `json:"isolated,omitempty"`
	ProjectID string `json:"projectId"`
	Kind      string `json:"kind"`
	SourceID  string `json:"sourceId,omitempty"`
}
type workspaceReport struct {
	InstallationID string             `json:"installationId"`
	Sources        []workspaceSource  `json:"sources"`
	Bound          []workspaceBinding `json:"bound"`
}

func (w *Worker) sourceID(label, dir string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(w.installationID+"\n"+label+"\n"+dir)))
}

// A lease must name the exact source that the idle worker acknowledged.
// A missing or replaced directory must never fall back to another checkout.
func (w *Worker) managedWorkspace(j Job) (string, error) {
	if j.Isolated != w.Execution.Isolated || (j.Isolated && !identifier.MatchString(j.RecordID)) ||
		!w.catalogReady || j.Kind != "task" || !j.ExecutionAllowed ||
		j.WorkspaceSourceID == "" || w.managed[j.ProjectID] != j.WorkspaceSourceID ||
		w.Execution.Projects[j.ProjectID] != "" || w.ValidateExecution() != nil {
		return "", errExecution
	}
	for label, dir := range w.Execution.Sources {
		if w.sourceID(label, dir) == j.WorkspaceSourceID && realWorkspace(dir) {
			return dir, nil
		}
	}
	return "", errExecution
}

// Publish only local opt-in labels, opaque IDs and the project IDs explicitly
// bound by this pairing. Never send paths or enumerate files on disk.
func (w *Worker) workspaceReport() workspaceReport {
	report := workspaceReport{InstallationID: w.installationID, Sources: []workspaceSource{}, Bound: []workspaceBinding{}}
	for label, dir := range w.Execution.Sources {
		if !realWorkspace(dir) {
			continue
		}
		report.Sources = append(report.Sources, workspaceSource{ID: w.sourceID(label, dir), Label: label})
	}
	for id := range w.Execution.Projects {
		report.Bound = append(report.Bound, workspaceBinding{ProjectID: id, Kind: "local"})
	}
	for id, source := range w.managed {
		report.Bound = append(report.Bound, workspaceBinding{ProjectID: id, Kind: "managed", SourceID: source})
	}
	sort.Slice(report.Sources, func(i, j int) bool { return report.Sources[i].Label < report.Sources[j].Label })
	sort.Slice(report.Bound, func(i, j int) bool { return report.Bound[i].ProjectID < report.Bound[j].ProjectID })
	return report
}

func (w *Worker) workspaceLinks(ctx context.Context) (map[string]string, []reviewCandidate, error) {
	report := w.workspaceReport()
	res, err := w.workerRequest(ctx, "workspaces", report)
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, nil, errGateway
	}
	var reply struct {
		Reviews []reviewCandidate  `json:"reviews"`
		Links   []workspaceBinding `json:"links"`
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 128<<10))
	if err != nil || len(data) >= 128<<10 || json.Unmarshal(data, &reply) != nil || reply.Links == nil || len(reply.Links)+len(w.Execution.Projects) > 256 {
		return nil, nil, errGateway
	}
	available := make(map[string]bool, len(report.Sources))
	for _, s := range report.Sources {
		available[s.ID] = true
	}
	links := map[string]string{}
	for _, link := range reply.Links {
		if link.Isolated != w.Execution.Isolated || !identifier.MatchString(link.ProjectID) || w.Execution.Projects[link.ProjectID] != "" || !available[link.SourceID] || links[link.ProjectID] != "" {
			return nil, nil, errGateway
		}
		links[link.ProjectID] = link.SourceID
		delete(available, link.SourceID)
	}
	return links, reply.Reviews, nil
}

// Only the dispatch loop changes bindings and only after all running workers
// have finished. Older gateways may not support this route. Keep polling for
// ordinary work in that case, without granting a remote path or changing grants.
func (w *Worker) syncWorkspaces(parent context.Context, idle bool) {
	if idle {
		w.catalogReady = false
		w.checkoutProofs = ""
	}
	if w.Mode != "byos" || w.Execution.Mode != "auto_review" || w.installationID == "" || w.ValidateExecution() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	next, candidates, err := w.workspaceLinks(ctx)
	if err != nil || !idle {
		return
	}
	changed := !maps.Equal(w.managed, next)
	w.managed = next
	if changed {
		// An unlink or replacement can race the acknowledgement. A stale
		// snapshot must not advertise managed work on the next claim.
		confirmed, reviews, err := w.workspaceLinks(ctx)
		if err != nil || !maps.Equal(confirmed, next) {
			return
		}
		candidates = reviews
	}
	w.catalogReady = true
	w.checkoutProofs = w.reviewable(parent, candidates)
}
