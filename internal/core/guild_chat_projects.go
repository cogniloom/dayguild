package core

import (
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/cogniloom/dayguild/internal/codex"
)

type dawnLookupResult struct {
	TenantID string        `json:"tenantId,omitempty"`
	Revision int64         `json:"revision,omitempty"`
	Projects []dawnProject `json:"projects"`
	More     bool          `json:"more,omitempty"`
}
type dawnProject struct {
	// All current visible assignments, not just the six sampled records.
	MemberAssignmentCounts *map[string]int `json:"memberAssignmentCounts,omitempty"`

	BaseID         string         `json:"baseId,omitempty"`
	Name           string         `json:"name"`
	Prefix         string         `json:"prefix"`
	Kind           string         `json:"kind"`
	Paused         bool           `json:"paused,omitempty"`
	VisibleRecords *int           `json:"visibleRecords,omitempty"`
	StatusCounts   map[string]int `json:"visibleStatusCounts,omitempty"`
	Sample         []dawnIssue    `json:"sample,omitempty"`
	Partial        bool           `json:"partial,omitempty"`
}

type dawnIssue struct {
	MemberRunPhase      string       `json:"memberRunPhase,omitempty"`
	MemberRunReason     string       `json:"memberRunReason,omitempty"`
	MemberQAState       string       `json:"memberQAState,omitempty"`
	MemberScanState     string       `json:"memberScanState,omitempty"`
	MemberCheckoutCycle string       `json:"memberCheckoutCycle,omitempty"`
	MemberPickup        *guildPickup `json:"memberPickup,omitempty"`

	Version                    int64  `json:"version,omitempty"`
	MemberToolsCompleted       int    `json:"memberToolsCompleted,omitempty"`
	MemberQAReceipt            bool   `json:"memberQAReceipt,omitempty"`
	MemberRunNeeds             string `json:"memberRunNeeds,omitempty"`
	ID                         string `json:"id,omitempty"`
	Key                        string `json:"key"`
	Title                      string `json:"title,omitempty"`
	Status                     string `json:"status,omitempty"`
	Priority                   string `json:"priority,omitempty"`
	Updated                    string `json:"updated,omitempty"`
	Due                        string `json:"due,omitempty"`
	Detail                     string `json:"detail,omitempty"`
	MemberRun                  string `json:"memberRun,omitempty"`
	MemberRunUpdated           string `json:"memberRunUpdated,omitempty"`
	MemberReviewTurnsRemaining *int   `json:"memberReviewTurnsRemaining,omitempty"`
	MemberArtifactRecheck      bool   `json:"memberArtifactRecheck,omitempty"`
	MemberRunTurns             int    `json:"memberRunTurns,omitempty"`
	MemberRunRole              string `json:"memberRunRole,omitempty"`
	Blocker                    string `json:"blocker,omitempty"`
}

func dawnWords(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// A runner may retain old tool output. Keep only a server-side fingerprint
// of the read scope to avoid resuming it after access or pause changes.
// Project names, records and counts never enter a chat through this path.
func (t *Tx) dawnAccessStamp(p Principal) string {
	policy := t.accessPolicy()
	view := *t
	view.policy = &policy
	scope := map[string]string{}
	type baseScope struct {
		ID, ParentID     string
		Paused, Archived bool
	}
	for _, b := range all[baseScope](t.unrestricted(), "base") {
		if !view.allowed(p, "bases.read", b.ID, "") {
			continue
		}
		if b.Archived || b.Paused {
			scope[b.ID] = "inactive"
		} else if len(policy.Grants)+len(policy.Rules)+len(policy.FieldRules) > 0 {
			// Inherited grants may change when a base is reparented.
			scope[b.ID] = b.ParentID
		}
	}
	now := time.Now()
	var expired []string
	for _, g := range policy.Grants {
		if accessSubject(policy, p, g.UserID, g.GroupID) && expires(g.ExpiresAt, now) {
			expired = append(expired, g.ID)
		}
	}
	access := []any{p.Role, p.IdentityRole, policy.Version, expired, scope}
	if p.TokenID != "" || p.TokenScope != "" {
		access = append(access, p.TokenID, p.TokenScope)
	}
	return HashToken(string(mustJSON(access)))
}

// Only an explicit project_status call reaches this read-only projection.
// An empty or ambiguous search returns names and prefixes for disambiguation.
// A single active match can include a bounded sample of visible issues.
func (t *Tx) dawnLookup(p Principal, j *GuildJob, query, focus string) (any, error) {
	if j == nil || !j.mcpEnabled() || j.Owner != p.ID || t.validatePrincipal(p) != nil {
		return nil, Forbidden()
	}
	if len(query) > 120 || len(focus) > 256 || strings.ContainsRune(query+focus, 0) {
		return nil, Bad("Use a project name or prefix and short focus keywords.")
	}
	view := *t
	policy := t.accessPolicy()
	view.reader, view.policy = &p, &policy
	defer view.beginQuery()()
	query = strings.TrimSpace(query)
	needle := strings.Join(dawnWords(query), "")
	var matches []*Base
	best := 0
	for _, b := range all[Base](&view, "base") {
		// Portfolios can own assignments too. Preserve the project-only
		// directory and fuzzy search. Require an exact portfolio lookup.
		if b.Archived || b.Kind == "portfolio" && (query == "" || !strings.EqualFold(query, b.Prefix) && !strings.EqualFold(query, b.Name)) {
			continue
		}
		name := strings.Join(dawnWords(b.Name), "")
		score := 0
		switch {
		case query == "":
		case strings.EqualFold(query, b.Prefix):
			score = 3
		case strings.EqualFold(query, b.Name) || needle != "" && name == needle:
			score = 2
		case needle != "" && strings.Contains(name, needle):
			score = 1
		default:
			continue
		}
		if score > best {
			best, matches = score, nil
		}
		if score == best {
			matches = append(matches, b)
		}
	}
	sort.Slice(matches, func(i, k int) bool { return matches[i].Prefix < matches[k].Prefix })
	result := dawnLookupResult{Projects: []dawnProject{}, More: len(matches) > 32}
	// An imported board can preserve IDs and keys across independent stores.
	// The authenticated lease supplies the same identity as workspace_get.
	if j.AgentMCP && p.TenantID != "" {
		result.TenantID, result.Revision = p.TenantID, t.store.revision
	}
	for _, b := range matches[:min(32, len(matches))] {
		project := dawnProject{Name: b.Name, Prefix: b.Prefix, Kind: b.Kind, Paused: b.Paused}
		// Updated workers can use these IDs for a targeted catalog read.
		if j.AgentMCP {
			project.BaseID = b.ID
		}
		if query != "" && len(matches) == 1 && !b.Paused {
			var owner Principal
			if len(policy.FieldRules) == 0 {
				owner = t.statusOwner(p, j)
			}
			project.load(&view, b, j, owner, strings.ToLower(focus))
		}
		result.Projects = append(result.Projects, project)
	}
	// Escaped Unicode and HTML can be substantially larger than excerpts.
	// Keep a compact response even when every field needs escaping.
	for len(mustJSON(result)) > 20<<10 {
		if n := len(result.Projects); n > 1 {
			result.Projects, result.More = result.Projects[:n-1], true
		} else if n := len(result.Projects[0].Sample); n > 1 {
			result.Projects[0].Sample = result.Projects[0].Sample[:n-1]
		} else {
			break
		}
	}
	return result, nil
}

// A credential for an API integration cannot read the private worker feed.
// The project_status endpoint downgrades a validated lease to a reader.
// Recheck that lease to validate private receipts as the active member,
// never to change the project query's permissions.
func (t *Tx) statusOwner(reader Principal, caller *GuildJob) Principal {
	if caller.TokenID != "" || caller.TokenScope != "" || reader.TokenID != "" || reader.guildMCP != nil {
		return Principal{}
	}
	owner := reader
	if reader.TokenScope != "" {
		var err error
		owner, err = caller.mcpPrincipal(t)
		if err != nil || owner.ID != reader.ID {
			return Principal{}
		}
	}
	if t.personal(owner.ID).MemoryGeneration != caller.MemoryGeneration {
		return Principal{}
	}
	return owner
}

func (project *dawnProject) load(view *Tx, b *Base, j *GuildJob, owner Principal, focus string) {
	var latest map[decisionAssignment]*GuildJob
	var jobs []*GuildJob
	if owner.ID != "" {
		jobs = all[GuildJob](view.unrestricted(), guildRun)
		latest = decisionCandidates(jobs)
	}
	terms := map[string]bool{}
	for _, word := range dawnWords(focus) {
		terms[word] = true
	}
	if terms["sales"] || terms["selling"] {
		terms["checkout"], terms["orders"], terms["revenue"] = true, true, true
	}
	if terms["release"] {
		terms["launch"], terms["deploy"] = true, true
	}
	type candidate struct {
		issue dawnIssue
		run   *GuildJob
		score int
	}
	var best []candidate
	counts := map[string]int{}
	assignments := map[string]int{}
	private := view.unrestricted()
	scanned := 0
	err := view.indexedEach("record", "baseId", []string{b.ID}, func(id string) error {
		r, err := get[Record](view, "record", id)
		if err != nil || r.Archived {
			return nil
		}
		scanned++
		if scanned > 1000 {
			return view.queryBudget()
		}
		row := dawnIssue{Key: r.Key, Title: decisionPreview(r.Title, 140), Status: r.Status, Priority: r.Priority,
			Updated: r.UpdatedAt, Due: r.Due, Detail: decisionPreview(strings.TrimSpace(r.Description), 200)}
		if j.AgentMCP {
			row.ID, row.Version = r.ID, r.Version
		}
		score := 0
		closed := false
		for _, status := range b.Statuses {
			if status.ID == r.Status {
				row.Status = status.Name
				closed = status.Category == "done"
				counts[status.Name]++
				if status.Category != "done" {
					score += 3
				}
			}
		}
		if r.Priority == "urgent" || r.Priority == "high" || r.Kind == "risk" || r.Kind == "decision" {
			score += 2
		}
		if r.Key != "" && strings.Contains(focus, strings.ToLower(r.Key)) {
			score += 100
		}
		for _, term := range dawnWords(r.Title) {
			if terms[term] {
				score += 5
				break
			}
		}
		// Never carry another member's work, a prior attempt or private
		// output into a field-restricted view.
		var selected *GuildJob
		for _, agent := range r.Assignees {
			run := latest[decisionAssignment{r.ID, agent}]
			if run == nil || run.Owner != view.reader.ID || run.MemoryGeneration != j.MemoryGeneration || run.TokenID != "" || run.TokenScope != "" {
				continue
			}
			// Completion increments the task version in the same commit.
			// Reopening, a later edit or reassignment invalidates this receipt.
			if closed {
				if run.State != "done" || run.SourceVersion+1 != r.Version || r.Progress != 100 {
					continue
				}
			} else if run.SourceVersion != r.Version || run.State == "done" {
				continue
			}
			assignments[run.State]++
			// Keep one sample per record but count each distinct assignee.
			if row.MemberRun == "blocked" {
				continue
			}
			selected = run
			row.MemberRun = run.State
			row.MemberPickup = run.visiblePickup()
			row.MemberToolsCompleted = run.completedTools()
			row.MemberQAReceipt = run.State == "done" && run.AutonomyRole == "qa" && len(run.Verifications) == 1 &&
				run.Verifications[0].Key == r.Key && run.Verifications[0].Version == run.SourceVersion &&
				run.Verifications[0].State == "verified" && run.Verifications[0].AllCriteria
			row.MemberRunNeeds = ""
			switch {
			case run.Question != nil || run.State == "blocked" && decisionForRecord(run, r) != nil:
				row.MemberRunNeeds = "decision"
			case run.State == "running" && (row.MemberPickup == nil || row.MemberPickup.TurnStartedAt == ""):
				row.MemberRunNeeds = "worker confirmation"
				if row.MemberPickup != nil && row.MemberPickup.ReadyAt != "" {
					row.MemberRunNeeds = "turn start"
				} else if row.MemberPickup != nil && row.MemberPickup.ReceivedAt != "" {
					row.MemberRunNeeds = "Codex readiness"
				}
			case run.State == "queued" && run.InstallationID != "" && run.pinnedOffline(view.unrestricted().personal(view.reader.ID)):
				row.MemberRunNeeds = "offline"
			case run.State == "failed" || run.State == "uncertain":
				row.MemberRunNeeds = "check outcome"
			}
			// Include reserved and spent private checks without conflating them
			// with the turns on the immutable original assignment.
			row.MemberReviewTurnsRemaining = nil
			row.MemberArtifactRecheck = false
			if run.State == "blocked" || run.State == "uncertain" {
				if a := private.personal(view.reader.ID); run.delegated(a) {
					remaining := max(0, 8-private.localReviewTurns(run))
					row.MemberReviewTurnsRemaining = &remaining
					row.MemberArtifactRecheck = remaining == 0 && row.MemberRunNeeds != "decision" && private.visibleArtifactRecheck(owner, run, latest)
					if remaining == 0 && row.MemberRunNeeds == "" {
						row.MemberRunNeeds = "turn limit"
						if row.MemberArtifactRecheck {
							row.MemberRunNeeds = "corrected evidence"
						}
					}
				}
			}
			row.MemberRunTurns = run.PriorTurns + run.Turns
			row.MemberRunRole = run.runLabel()
			row.MemberRunUpdated = run.UpdatedAt
			if run.State == "blocked" {
				score += 2
			}
		}
		best = append(best, candidate{row, selected, score})
		sort.Slice(best, func(i, k int) bool {
			if best[i].score != best[k].score {
				return best[i].score > best[k].score
			}
			if best[i].issue.Updated != best[k].issue.Updated {
				return best[i].issue.Updated > best[k].issue.Updated
			}
			return best[i].issue.Key < best[k].issue.Key
		})
		best = best[:min(len(best), 6)]
		return nil
	})
	if err != nil {
		project.Partial = true
	} else {
		project.VisibleRecords = &scanned
		project.StatusCounts = counts
		if latest != nil {
			project.MemberAssignmentCounts = &assignments
		}
	}
	for _, c := range best {
		if c.run != nil {
			c.issue.memberProgress(c.run)
			if c.run.State == "blocked" || c.run.State == "uncertain" || c.run.State == "failed" {
				c.issue.memberChecks(private, owner, c.run, latest, jobs)
			}
		}
		project.Sample = append(project.Sample, c.issue)
	}
}

func (j *GuildJob) pinnedOffline(a *GuildPrivate) bool {
	return (j.Workspace != nil || j.RepairCheck != "") && j.Runner >= 0 && j.Runner < max(1, len(a.Runners)) && !a.runnerOnline(j.Runner, time.Now().Unix())
}

// Report what this lease actually demonstrated. A claim reserves a slot,
// receipt confirms delivery, and only later progress proves a turn started.
func (row *dawnIssue) memberProgress(run *GuildJob) {
	p := row.MemberPickup
	switch {
	case run.State == "queued":
		row.MemberRunPhase = "queued"
	case row.MemberToolsCompleted > 0:
		row.MemberRunPhase = "tools completed"
	case p != nil && p.TurnStartedAt != "":
		row.MemberRunPhase = "started"
	case p != nil && p.ReadyAt != "":
		row.MemberRunPhase = "ready"
	case p != nil && p.ReceivedAt != "":
		row.MemberRunPhase = "received"
	case p != nil && p.ClaimedAt != "":
		row.MemberRunPhase = "reserved"
	}
	if row.MemberQAReceipt {
		row.MemberQAState = "verified"
	} else if run.AutonomyRole == "qa" || run.AutonomyRole == "releaseReview" {
		switch run.State {
		case "queued", "running", "failed":
			row.MemberQAState = privateCheckStage(run)
		case "blocked":
			row.MemberQAState = "waiting"
		case "uncertain":
			row.MemberQAState = "unconfirmed"
		}
	}
	switch run.State {
	case "failed", "uncertain", "blocked":
		row.MemberRunReason = row.safeRunReason(run)
		if run.State == "blocked" {
			// Retain the previous field for older readers, without publishing
			// the assignee's private report or an excerpt from a tool.
			row.Blocker = row.MemberRunReason
		}
	}
}

// Fixed descriptions only. Worker errors can contain private paths, task
// content and credentials. Do not copy even part of an unrecognized error.
func (row *dawnIssue) safeRunReason(j *GuildJob) string {
	switch row.MemberRunNeeds {
	case "decision":
		return "A decision is pending"
	case "corrected evidence":
		return "QA needs corrected evidence"
	case "turn limit":
		return "No review turns remain on this assignment"
	}
	switch j.Recovery {
	case recoveryStartup:
		return "The worker stopped before starting the turn"
	case recoveryCheck:
		return "The previous turn needs a receipt check"
	case recoveryLimit:
		return "The automatic recovery limit was reached"
	case codex.ReceiptMissingHost:
		return "The worker was missing the Codex code-mode host"
	case codex.ReceiptAborted:
		return "The turn stopped before any tools ran"
	}
	switch j.Text {
	case "Codex did not respond in time":
		return "Codex response timed out"
	case "Connection lost. Verify the last result before retrying.":
		return "The worker connection ended before confirmation"
	case "Reconnect your own Codex account", "An authorized connection is required.":
		return "The worker needs an authorized Codex connection"
	case usageWindowBlock:
		return "Codex usage window exhausted"
	case "Model or effort no longer available. Review your settings.":
		return "The configured Codex model or effort is unavailable"
	case "The task or access changed. No result was applied.", "Assignment, permissions or task version changed. Review before retrying.":
		return "The assignment or its permissions changed"
	}
	if j.State == "blocked" {
		switch {
		case j.waitingForConnection():
			return "Waiting for a connected worker"
		case j.needsSource():
			return "The project checkout is unavailable"
		case strings.HasPrefix(strings.ToLower(strings.TrimSpace(j.Text)), "needs a release receipt"):
			return "Needs a release receipt"
		case j.AwaitEvidence:
			return "The assignment needs supporting evidence"
		}
		return "The worker reported a blocker"
	}
	switch row.MemberRunPhase {
	case "reserved":
		return "Worker receipt was not confirmed"
	case "received":
		return "The worker received the assignment but Codex readiness was not confirmed"
	case "ready":
		return "Codex was ready but the turn start was not confirmed"
	case "started":
		return "The turn started without a confirmed outcome"
	case "tools completed":
		return "Tools ran without a confirmed task outcome"
	}
	if j.State == "uncertain" {
		return "The interrupted run has no confirmed outcome"
	}
	return "The worker failed without a confirmed result"
}

// Inspect at most the sampled assignments. Use the same input and grant
// checks as the private inbox. Never put the job, verdict text, request,
// device, reference or an unrelated member's check in project_status.
func (row *dawnIssue) memberChecks(t *Tx, owner Principal, src *GuildJob, latest map[decisionAssignment]*GuildJob, jobs []*GuildJob) {
	a := t.personal(owner.ID)
	if !src.delegated(a) || !t.blockerOwner(owner) || !src.visibleTo(t, owner) {
		return
	}
	target := attentionComment{src.ID, src.Version, src.SourceVersion}
	_, d, err := t.checkedAttentionTarget(owner, target, latest)
	if err != nil {
		return
	}
	current := map[string]*guildAttentionDetail{src.ID: d}
	t.attachCheckoutCycles(owner, jobs, latest, current)
	row.MemberCheckoutCycle = d.CheckoutCycle
	newer := func(j, prior *GuildJob) bool {
		return prior == nil || prior.At < j.At || prior.At == j.At && prior.ID < j.ID
	}
	var qa, scan *GuildJob
	for _, j := range jobs {
		if j.Kind != "brief" || j.Owner != owner.ID || j.TokenID != "" || j.TokenScope != "" || j.InterruptedAdvice || j.CheckoutCorrection ||
			!slices.Contains(j.BriefTargets, target) || !j.briefGrant(a) || !j.visibleTo(t, owner) {
			continue
		}
		if j.VerificationOf != "" && newer(j, qa) {
			qa = j
		} else if len(j.BlockerInputs) != 0 && len(j.BriefTargets) == 1 && newer(j, scan) {
			scan = j
		}
	}
	if qa != nil {
		t.attachVerification(owner, qa, latest, current)
		switch {
		case d.Verification == nil:
			row.MemberQAState = "stale"
		case d.Verification.State == "running":
			row.MemberQAState = privateCheckStage(qa)
		case d.Verification.State == "waiting":
			row.MemberQAState = "waiting"
		case d.Verification.State == "failed":
			row.MemberQAState = "failed"
		}
	}
	if scan != nil && newer(scan, qa) && t.currentBrief(owner, scan, latest) != "" {
		row.MemberScanState = privateCheckStage(scan)
		if scan.State == "done" && len(scan.Verifications) == 1 {
			v := scan.Verifications[0]
			if v.Key == d.Key && v.Version == d.RecordVersion && v.State == "waiting" {
				row.MemberScanState = "waiting"
			} else if v.Key == d.Key && v.Version == d.RecordVersion && scan.blockerFound(a) {
				row.MemberScanState = "needs QA"
			}
		}
	}
}

func privateCheckStage(j *GuildJob) string {
	switch j.State {
	case "queued":
		return "queued"
	case "running":
		now := time.Now().Unix()
		if j.Lease != "" && j.Until > now && j.Deadline > now {
			return "running"
		}
		return "unconfirmed"
	}
	return "failed"
}
