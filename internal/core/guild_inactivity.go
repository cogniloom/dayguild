package core

import (
	"crypto/sha256"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
)

const idleKind = "dg-inactivity"

type InactivityInput struct {
	ID                     string
	Version, RecordVersion int64
	Action, Unit, Target   string
	Count                  int64
}

type idleRule struct {
	Meta
	Owner, Member, Target, Unit string
	Count                       int64
	Since                       time.Time
	Trail                       []string
	LastDiff                    [32]byte
}

func inactivityInterval(n int64, unit string) time.Duration {
	step := map[string]time.Duration{"minutes": time.Minute, "hours": time.Hour, "days": 24 * time.Hour}[unit]
	if step == 0 || n <= 0 || n > int64((1<<63-1)/step) {
		return 0
	}
	return time.Duration(n) * step
}

func (q *idleRule) due() time.Time { return q.Since.Add(inactivityInterval(q.Count, q.Unit)) }

// Explicit retries reuse a job ID but start a new attempt. A timer attached
// to the old assignment must not undo the owner's fresh choice of agent.
func (t *Tx) disableIdleOnRetry(id string) error {
	if t.raw(idleKind, id) == nil {
		return nil
	}
	q, err := get[idleRule](t, idleKind, id)
	if err != nil {
		return err
	}
	q.Target, q.Member, q.Since = "", "", time.Now().UTC()
	q.LastDiff = [32]byte{}
	return t.put(idleKind, q)
}

// Observe the final record after automations. Runner heartbeats and queue
// bookkeeping never enter the progress clock.
func (t *Tx) trackIdle(id string, old, r *Record) error {
	if r == nil || r.Kind != "task" || len(r.Assignees) != 1 || t.closedTask(r) || !t.idleAgent(r.Assignees[0]) {
		if t.raw(idleKind, id) == nil {
			return nil
		}
		q, e := get[idleRule](t, idleKind, id)
		if e != nil {
			return e
		}
		return t.remove(idleKind, q.ID, q.Version)
	}
	q := &idleRule{Meta: Meta{ID: r.ID}}
	if t.raw(idleKind, r.ID) != nil {
		var e error
		q, e = get[idleRule](t, idleKind, r.ID)
		if e != nil {
			return e
		}
	}
	if old == nil || !slices.Equal(old.Assignees, r.Assignees) || q.Owner != r.Assignees[0] {
		q.Owner = r.Assignees[0]
		q.LastDiff = [32]byte{}
		if q.Target == q.Owner {
			q.Trail = append(q.Trail, q.Owner)
		} else {
			q.Trail = []string{q.Owner}
		}
		q.Target, q.Member = "", ""
	} else if r.Progress <= old.Progress && r.Status == old.Status {
		return nil
	}
	at, e := time.Parse(time.RFC3339Nano, r.UpdatedAt)
	if e != nil {
		return e
	}
	q.Since = at
	return t.put(idleKind, q)
}
func (t *Tx) idleAgent(id string) bool {
	if id == "" || id == "dawn" {
		return false
	}
	a, e := get[Resource](t, "resource", id)
	return e == nil && a.Kind == "agent" && !a.Archived && a.UserID == ""
}

func (s *Service) GuildInactivity(p Principal, x InactivityInput) (map[string]any, error) {
	var out map[string]any
	err := s.Store.Write(p, func(t *Tx) error {
		if s.Store.guild == nil || !hiringOwner(p) || p.guildMCP != nil || p.UserVersion > 0 && p.SessionID == "" || !t.canRecord(p, x.ID, true) || t.hasFieldRestrictions(p) {
			return Forbidden()
		}
		r, e := get[Record](t, "record", x.ID)
		if e != nil {
			return e
		}
		if r.Version != x.RecordVersion || r.Kind != "task" || len(r.Assignees) != 1 || t.closedTask(r) {
			return Conflict()
		}
		q := &idleRule{Meta: Meta{ID: r.ID}, Owner: r.Assignees[0], Trail: r.Assignees}
		if t.raw(idleKind, r.ID) != nil {
			q, e = get[idleRule](t, idleKind, r.ID)
			if e != nil {
				return e
			}
		} else {
			// Legacy assignments have no reliable historical progress clock.
			q.Since = time.Now().UTC()
		}
		if q.Owner != r.Assignees[0] || x.Action != "disable" && !t.idleAgent(q.Owner) {
			return Conflict()
		}
		if x.Action != "read" {
			if x.Version != q.Version {
				return Conflict()
			}
			switch x.Action {
			case "disable":
				q.Target, q.Member = "", ""
			case "arm":
				if inactivityInterval(x.Count, x.Unit) == 0 || hasString(q.Trail, x.Target) || q.Owner == x.Target ||
					!t.idleAgent(x.Target) || !t.canEntity(p, "resource", t.raw("resource", x.Target), false) {
					return Bad("Choose a positive wait and an active agent outside this assignment chain.")
				}
				q.Target, q.Member, q.Unit, q.Count = x.Target, p.ID, x.Unit, x.Count
			default:
				return Bad("Unknown inactivity action.")
			}
			if e = t.put(idleKind, q); e != nil {
				return e
			}
			t.event("inactivity."+x.Action, r.ID, r.Title, nil)
		}
		out = map[string]any{"version": q.Version, "target": q.Target, "count": q.Count, "unit": q.Unit, "trail": q.Trail}
		if q.Target != "" {
			out["next"] = q.due()
		}
		return nil
	})
	return out, err
}

const idleRetry = 5 * time.Minute

// Process a bounded batch of due rules, ordered by deadline then ID. Only
// a wake time and offset leave the Guild. The offset skips overdue rules
// that still cannot run, so a held assignment cannot starve the next one.
func (s *Service) ExpireInactivity(now time.Time, offset int64) (time.Time, int64, error) {
	var due []*idleRule
	if e := s.Store.Read(func(t *Tx) error {
		for _, q := range all[idleRule](t, idleKind) {
			if q.Target != "" && !now.Before(q.due()) {
				due = append(due, q)
			}
		}
		return nil
	}); e != nil {
		return time.Time{}, 0, e
	}
	compare := func(a, b *idleRule) int {
		if c := a.due().Compare(b.due()); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	}
	slices.SortFunc(due, compare)
	if offset < 0 || offset >= int64(len(due)) {
		offset = 0
	}
	batch := due[offset:min(offset+claimBatchLimit, int64(len(due)))]
	var errs []error
	for _, q := range batch {
		if e := s.expireIdle(q, now); e != nil {
			errs = append(errs, e)
		}
	}
	var next time.Time
	var skipped int64
	more := false
	if err := s.Store.Read(func(t *Tx) error {
		for _, q := range all[idleRule](t, idleKind) {
			if q.Target == "" {
				continue
			}
			at := q.due()
			if !at.After(now) {
				if len(batch) == 0 || compare(q, batch[len(batch)-1]) > 0 {
					more = true
				} else {
					skipped++
				}
				at = now.Add(idleRetry)
			}
			if next.IsZero() || at.Before(next) {
				next = at
			}
		}
		return nil
	}); err != nil {
		return time.Time{}, 0, err
	}
	if more {
		return now, skipped, errors.Join(errs...)
	}
	return next, 0, errors.Join(errs...)
}

func (s *Service) expireIdle(selected *idleRule, now time.Time) error {
	var p Principal
	if e := s.Store.Read(func(t *Tx) error {
		u, e := get[User](t, "user", selected.Member)
		if e == nil && activeUser(u) {
			p = principal(u)
		}
		return nil
	}); e != nil {
		return e
	}
	if !p.IsAdmin() {
		return nil
	}
	return s.Store.Write(p, func(t *Tx) error {
		q, e := get[idleRule](t, idleKind, selected.ID)
		if e != nil || q.Version != selected.Version || q.CreatedAt != selected.CreatedAt || !q.Since.Equal(selected.Since) || q.Member != p.ID || q.Target == "" || q.Target == q.Owner || hasString(q.Trail, q.Target) || inactivityInterval(q.Count, q.Unit) == 0 || now.Before(q.due()) {
			return nil
		}
		r, e := get[Record](t, "record", q.ID)
		if e != nil || !t.idleTransferAllowed(p, q, r, now) {
			return nil
		}
		if e = t.writeAs(p, func(tx *Tx) error {
			r.Assignees = []string{q.Target}
			_, err := saveRecord(tx, r)
			return err
		}); e != nil {
			return e
		}
		t.event("assignment.inactive", r.ID, r.Title, map[string]any{"from": q.Owner, "to": q.Target, "since": q.Since, "deadline": q.due(), "count": q.Count, "unit": q.Unit, "version": r.Version})
		return nil
	})
}

var idleHold = regexp.MustCompile(`(?im)(?:^|[.!?:]\s+)[ \t]*(?:please )?(?:on[ _-]?hold|hold|paused?|blocked|waiting|awaiting|pending (?:decision|approval)|needs? (?:decision|approval)|(?:do not|don['’]t) (?:move|assign|touch)|` +
	`(?:leave|keep) (?:(?:this|the) (?:task )?|it )?(?:assigned to|with)|(?:remain|stay) assigned to)\b`)
var idleReview = regexp.MustCompile(`(?i)(?:^|[ _-])(?:hold|held|approval|approve|review|decision|blocked|paused|waiting|deferred)(?:$|[ _-])`)

func idleStop(text string) bool {
	// A timer can move writable work. Never use a history-based exception.
	return coordinationHold.MatchString(text) || reviewWait(text) || idleHold.MatchString(text)
}

// On reconnect, a claim can beat the next timer pass. Reserve only the
// due, still eligible assignment for the timer under the same store lock.
func (t *Tx) idleTransferPending(j *GuildJob, now time.Time) bool {
	if j.Kind != "task" || t.raw(idleKind, j.RecordID) == nil {
		return false
	}
	q, err := get[idleRule](t, idleKind, j.RecordID)
	if err != nil || q.Target == "" || q.Owner != j.AgentID || q.Member != j.Owner || now.Before(q.due()) {
		return false
	}
	u, err := get[User](t, "user", q.Member)
	if err != nil || !activeUser(u) {
		return false
	}
	r, err := get[Record](t, "record", q.ID)
	return err == nil && t.idleTransferAllowed(principal(u), q, r, now)
}

func (t *Tx) idleTransferAllowed(p Principal, q *idleRule, r *Record, now time.Time) bool {
	if t.store.guild == nil || !p.IsAdmin() || r.Kind != "task" || !slices.Equal(r.Assignees, []string{q.Owner}) ||
		t.closedTask(r) || projectPaused(t, r.BaseID) || !t.canRecord(p, r.ID, true) || t.hasFieldRestrictions(p) || t.pausedPrerequisite(p, r.ID) ||
		!t.idleAgent(q.Owner) || !t.idleAgent(q.Target) || !t.canEntity(p, "resource", t.raw("resource", q.Target), false) ||
		r.NotBefore > now.UTC().Format(time.DateOnly) || idleReview.MatchString(r.Status) || slices.ContainsFunc(r.Tags, idleReview.MatchString) ||
		idleStop(r.Title) || idleStop(r.Description) {
		return false
	}
	base, e := get[Base](t, "base", r.BaseID)
	if e != nil || slices.ContainsFunc(base.Statuses, func(s Status) bool { return s.ID == r.Status && idleReview.MatchString(s.Name) }) {
		return false
	}
	// Evidence previews are truncated. Check the full task comments here
	// without copying comment content into the rule or audit.
	held := false
	if err := t.indexedEach("comment", "recordId", []string{r.ID}, func(id string) error {
		c, err := get[Comment](t, "comment", id)
		if err == nil && idleStop(c.Body) {
			held = true
		}
		return err
	}); err != nil || held {
		return false
	}

	// A silent agent can still be executing a command. Only an unstarted
	// ordinary assignment may move. Expired leases and interrupted work
	// need their original recovery or review path, never a new attempt.
	jobs := all[GuildJob](t, guildRun)
	j := decisionCandidates(jobs)[decisionAssignment{r.ID, q.Owner}]
	if j == nil || j.Owner != p.ID || j.SourceVersion != r.Version || j.TokenID != "" || j.TokenScope != "" ||
		j.State != "queued" && !j.waitingForConnection() || j.Turns != 0 || j.PriorTurns != 0 || j.NoReplay ||
		j.Deadline != 0 || j.Until != 0 || j.LastWorkedAt != "" || j.StartPending || j.RecoveryFrom != "" ||
		j.CoordinationTransfer || j.AwaitEvidence || j.LocalEvidence != "" || j.VerificationOf != "" ||
		j.AutonomyRole != "" || j.AutonomyFrom != "" || j.Recovery != "" || j.Deployment != nil || j.Workspace != nil ||
		j.RepairFrom != "" || j.CorrectionFrom != "" || j.DecisionFrom != "" || j.EvidenceFrom != "" || j.HandoffFrom != "" ||
		j.Hire != nil || j.Question != nil || j.Pending != nil || j.Decision != nil || j.InternalRequest != "" ||
		j.CheckAfter != 0 || j.RequireReview || j.Coordinated || hasString(j.Trail, q.Target) || !t.personal(p.ID).Config.Background ||
		!j.waitingForConnection() && idleStop(j.Text) {
		return false
	}
	for _, other := range jobs {
		if other.RecordID == r.ID && (other.Lease != "" || other.State == "running" || other.State == "uncertain" ||
			other.State == "review" || other.ID != j.ID && (other.live() || other.waitingForConnection())) {
			return false
		}
		if other.live() && slices.ContainsFunc(other.BriefTargets, func(v attentionComment) bool { return v.ID == j.ID }) {
			return false
		}
	}
	return true
}

func (t *Tx) idleProgress(j *GuildJob, diff string) error {
	if strings.TrimSpace(diff) == "" || t.raw(idleKind, j.RecordID) == nil {
		return nil
	}
	q, e := get[idleRule](t, idleKind, j.RecordID)
	if e != nil {
		return e
	}
	// A heartbeat may clear the live activity between identical snapshots.
	digest := sha256.Sum256([]byte(diff))
	if q.Owner != j.AgentID || q.LastDiff == digest {
		return nil
	}
	q.LastDiff = digest
	q.Since = time.Now().UTC()
	return t.put(idleKind, q)
}
