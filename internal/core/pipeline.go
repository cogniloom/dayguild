package core

import (
	"crypto/subtle"
	"encoding/json"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"time"
)

var refPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./-]{0,199}$`)
var commitPattern = regexp.MustCompile(`^([a-f0-9]{40}|[a-f0-9]{64})$`)

func terminal(status string) bool {
	return status == "passed" || status == "failed" || status == "cancelled"
}
func validatePipeline(t *Tx, p *Pipeline) error {
	if !text(p.Name, 120) || len(p.Steps) == 0 || len(p.Steps) > 30 {
		return Bad("Pipelines need a name and 1–30 steps.")
	}
	if p.BaseID != "" {
		if _, e := get[Base](t, "base", p.BaseID); e != nil {
			return e
		}
		if projectPaused(t, p.BaseID) {
			return projectPausedError()
		}
	}
	if p.Repository != "" && (!validURL(p.Repository) || !strings.HasPrefix(p.Repository, "https://")) {
		return Bad("Repositories must use HTTPS without embedded credentials.")
	}
	if !refPattern.MatchString(p.Ref) || strings.Contains(p.Ref, "..") || strings.Contains(p.Ref, "//") {
		return Bad("Choose a valid branch or tag name.")
	}
	if len(p.Environment) > 120 {
		return Bad("Environment name is too long.")
	}
	seen := map[string]bool{}
	ci, security, deploy := false, false, false
	for _, step := range p.Steps {
		if !identifier.MatchString(step.ID) || seen[step.ID] || !text(step.Name, 120) || !text(step.Command, 10000) || step.Timeout < 1 || step.Timeout > 1800 {
			return Bad("Each step needs a unique lowercase id, name, command and timeout of 1–1800 seconds.")
		}
		seen[step.ID] = true
		switch step.Stage {
		case "ci":
			if deploy {
				return Bad("CI must run before deployment.")
			}
			ci = true
		case "security":
			if deploy {
				return Bad("Security must run before deployment.")
			}
			security = true
		case "deploy":
			if !ci || !security {
				return Bad("Deployment requires preceding CI and security gates.")
			}
			deploy = true
		default:
			return Bad("Step stage must be ci, security or deploy.")
		}
	}
	return nil
}
func queueRun(t *Tx, pipelineID, recordID, commit string) (*Run, error) {
	p, e := get[Pipeline](t, "pipeline", pipelineID)
	if e != nil {
		return nil, e
	}
	if !p.Enabled {
		return nil, Bad("This pipeline is disabled.")
	}
	if e = validatePipeline(t, p); e != nil {
		return nil, e
	}
	if recordID != "" {
		r, e := get[Record](t, "record", recordID)
		if e != nil {
			return nil, e
		}
		if p.BaseID != "" && r.BaseID != p.BaseID {
			return nil, Bad("Linked work must belong to the pipeline's base.")
		}
		if projectPaused(t, r.BaseID) {
			return nil, projectPausedError()
		}
	}
	if commit != "" && !commitPattern.MatchString(commit) {
		return nil, Bad("Invalid commit SHA.")
	}
	pending := 0
	for _, r := range all[Run](t, "run") {
		if r.PipelineID == pipelineID && !terminal(r.Status) {
			pending++
		}
	}
	if pending >= 20 {
		return nil, Bad("This pipeline already has 20 unfinished runs.")
	}
	r := &Run{PipelineID: p.ID, Pipeline: *p, RecordID: recordID, ActorID: t.actor.ID, Status: "queued", Commit: commit, Results: []StepResult{}}
	if e = t.put("run", r); e != nil {
		return nil, e
	}
	t.event("pipeline.queued", r.ID, p.Name, map[string]any{"recordId": recordID, "approvalRequired": r.Status == "approval"})
	return r, nil
}

type Claim struct {
	Run   *Run   `json:"run"`
	Lease string `json:"lease"`
}
type RunUpdate struct {
	ID      string       `json:"id"`
	Lease   string       `json:"lease"`
	Status  string       `json:"status"`
	Commit  string       `json:"commit"`
	Results []StepResult `json:"results"`
	Message string       `json:"message"`
}

func (s *Service) Claim(worker string) (*Claim, error) {
	if !text(worker, 120) {
		return nil, Bad("A worker identifier is required.")
	}
	var out *Claim
	e := s.Store.Write(Principal{ID: "runner", Name: worker, Role: "runner"}, func(t *Tx) error {
		reapRuns(t)
		runs := all[Run](t, "run")
		sort.Slice(runs, func(i, j int) bool { return runs[i].CreatedAt < runs[j].CreatedAt })
		for _, r := range runs {
			if r.Status != "queued" || r.CancelRequested || projectPaused(t, r.Pipeline.BaseID) || recordPaused(t, r.RecordID) {
				continue
			}
			secret := Secret()
			r.LeaseHash = HashToken(secret)
			r.LeaseUntil = time.Now().UTC().Add(90 * time.Second).Format(time.RFC3339Nano)
			r.Worker = worker
			r.Status = "running"
			r.StartedAt = Now()
			if e := t.put("run", r); e != nil {
				return e
			}
			t.event("pipeline.started", r.ID, r.Pipeline.Name, nil)
			r.LeaseHash = ""
			out = &Claim{r, secret}
			break
		}
		return nil
	})
	return out, e
}
func reapRuns(t *Tx) {
	for _, r := range all[Run](t, "run") {
		if r.Status != "running" && r.Status != "approval" {
			continue
		}
		until, e := time.Parse(time.RFC3339Nano, r.LeaseUntil)
		if e != nil || time.Now().After(until) {
			r.Status = "failed"
			r.FinishedAt = Now()
			r.Message = "Runner lease expired. Not retried automatically because deployment commands may have side effects."
			_ = t.put("run", r)
			t.event("pipeline.lease_expired", r.ID, r.Pipeline.Name, nil)
		}
	}
}
func (s *Service) ReapRuns() error {
	return s.Store.Write(Principal{ID: "system", Name: "System", Role: "admin"}, func(t *Tx) error { reapRuns(t); return nil })
}
func (s *Service) UpdateRun(u RunUpdate) (map[string]any, error) {
	out := map[string]any{}
	e := s.Store.Write(Principal{ID: "runner", Name: "Runner", Role: "runner"}, func(t *Tx) error {
		r, e := get[Run](t, "run", u.ID)
		if e != nil {
			return e
		}
		if subtle.ConstantTimeCompare([]byte(HashToken(u.Lease)), []byte(r.LeaseHash)) != 1 {
			return Forbidden()
		}
		if r.Status != "running" && r.Status != "approval" {
			return Bad("The run no longer holds an active lease.")
		}
		expiry, e := time.Parse(time.RFC3339Nano, r.LeaseUntil)
		if e != nil || time.Now().After(expiry) {
			return Bad("Runner lease expired.")
		}
		if u.Status != "running" && u.Status != "approval" && u.Status != "passed" && u.Status != "failed" && u.Status != "cancelled" {
			return Bad("Invalid run status.")
		}
		before := clone(*r)
		if len(u.Results) < len(r.Results) {
			return Bad("Step history cannot be removed.")
		}
		if len(u.Results) > len(r.Pipeline.Steps) {
			return Bad("Too many step results.")
		}
		for i, v := range u.Results {
			expected := r.Pipeline.Steps[i]
			if expected.Stage == "deploy" && r.ApprovedBy == "" {
				return Bad("Deployment approval is missing.")
			}
			if i < len(r.Results) && terminal(r.Results[i].Status) && !reflect.DeepEqual(r.Results[i], v) {
				return Bad("Completed gate results are immutable.")
			}
			if v.ID != expected.ID || v.Stage != expected.Stage || len(v.Log) > 70000 {
				return Bad("Step results must match the immutable pipeline snapshot.")
			}
			if v.Status != "running" && v.Status != "passed" && v.Status != "failed" && v.Status != "cancelled" {
				return Bad("Invalid step status.")
			}
			if i < len(u.Results)-1 && (v.Status != "passed" || v.ExitCode != 0) {
				return Bad("A failed gate cannot be followed by another step.")
			}
		}
		if u.Status == "approval" {
			n := len(u.Results)
			if n == 0 || n >= len(r.Pipeline.Steps) || r.Pipeline.Steps[n].Stage != "deploy" {
				return Bad("Approval is requested immediately before a deployment step.")
			}
			ci, security := false, false
			for _, v := range u.Results {
				if v.Status != "passed" || v.ExitCode != 0 {
					return Bad("All preceding gates must pass before requesting approval.")
				}
				ci = ci || v.Stage == "ci"
				security = security || v.Stage == "security"
			}
			if !ci || !security {
				return Bad("CI and security evidence are required for deployment approval.")
			}
			if r.Pipeline.Repository != "" && u.Commit == "" && r.Commit == "" {
				return Bad("Pin the tested commit before requesting deployment approval.")
			}
		}
		if u.Status == "passed" {
			if len(u.Results) != len(r.Pipeline.Steps) {
				return Bad("All configured gates must finish before a run can pass.")
			}
			for _, v := range u.Results {
				if v.Status != "passed" || v.ExitCode != 0 {
					return Bad("A successful run requires every step to pass.")
				}
			}
		}
		if u.Commit != "" {
			if !commitPattern.MatchString(u.Commit) {
				return Bad("Invalid commit SHA.")
			}
			if r.Commit != "" && r.Commit != u.Commit {
				return Bad("A run cannot change its pinned commit.")
			}
			r.Commit = u.Commit
		}
		r.Status = u.Status
		if r.Status == "approval" && r.ApprovedBy != "" {
			r.Status = "running"
		}
		r.Results = u.Results
		r.Message = u.Message
		if len(r.Message) > 2000 {
			r.Message = r.Message[:2000]
		}
		r.LeaseUntil = time.Now().UTC().Add(90 * time.Second).Format(time.RFC3339Nano)
		if r.CancelRequested && terminal(r.Status) {
			r.Status = "cancelled"
		}
		if terminal(r.Status) {
			r.FinishedAt = Now()
			t.event("pipeline."+r.Status, r.ID, r.Pipeline.Name, map[string]any{"commit": r.Commit, "recordId": r.RecordID})
		}
		comparable := clone(*r)
		comparable.LeaseUntil = before.LeaseUntil
		if reflect.DeepEqual(before, comparable) {
			raw, err := json.Marshal(r)
			if err != nil {
				return err
			}
			t.changes["run/"+r.ID] = raw
			t.silent = true
		} else if e = t.put("run", r); e != nil {
			return e
		}
		out["approvedBy"] = r.ApprovedBy
		out["cancelRequested"] = r.CancelRequested
		out["version"] = r.Version
		return nil
	})
	return out, e
}
func (s *Service) WebhookRun(pipelineID, repo, ref, commit, delivery string) (*Run, error) {
	var result *Run
	e := s.Store.Write(Principal{ID: "webhook", Name: "Git webhook", Role: "admin"}, func(t *Tx) error {
		p, e := get[Pipeline](t, "pipeline", pipelineID)
		if e != nil {
			return e
		}
		if !p.WebhookEnabled {
			return Forbidden()
		}
		if strings.TrimSuffix(strings.TrimSuffix(p.Repository, "/"), ".git") != strings.TrimSuffix(strings.TrimSuffix(repo, "/"), ".git") || ref != "refs/heads/"+p.Ref {
			return Bad("Webhook repository or branch does not match this pipeline.")
		}
		if !text(delivery, 200) {
			return Bad("A webhook delivery identifier is required.")
		}
		key := HashToken(pipelineID + delivery)
		if t.raw("delivery", key) != nil {
			return &Problem{409, "This webhook delivery has already been processed."}
		}
		result, e = queueRun(t, pipelineID, "", commit)
		if e != nil {
			return e
		}
		marker := struct {
			Meta
			RunID string `json:"runId"`
		}{Meta: Meta{ID: key}, RunID: result.ID}
		b, _ := json.Marshal(marker)
		t.changes["delivery/"+key] = b
		return nil
	})
	return result, e
}
