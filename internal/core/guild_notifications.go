package core

import (
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

type NoticeDelivery struct {
	ID, Email string
	Devices   []GuildPush
}

const doneNotice = "Dayguild · done"

func (j *GuildJob) notice(t *Tx, title, body, request string) error {
	if u, _ := get[User](t.unrestricted(), "user", j.Owner); !activeUser(u) {
		return nil
	}
	n := &guildInbox{
		Recipient: j.Owner, JobID: j.ID, RequestID: request, JobVersion: j.Version, TurnRef: j.TurnRef,
		GuildNotice: GuildNotice{ProjectID: j.projectID(t), Title: title, Body: body, At: Now()},
	}
	if title == doneNotice {
		n.Read, n.Delivery = true, -1
	}
	return t.put(guildNotification, n)
}

func (n *guildInbox) visible(t *Tx, p Principal) bool {
	if n.ProjectID != "" && (projectPaused(t, n.ProjectID) || !t.allowed(p, "bases.read", n.ProjectID, "")) {
		return false
	}
	if n.JobID != "" {
		j, err := get[GuildJob](t, guildRun, n.JobID)
		if err != nil || !j.visibleTo(t, p) || j.paused(t) || n.ProjectID != "" && j.projectID(t) != n.ProjectID {
			return false
		}
		// Revoked and answered turns no longer need input after resume.
		return n.RequestID == "" || j.State == "running" && j.Question != nil && j.Question.RequestID == n.RequestID
	}
	if n.RecordID != "" {
		r, err := get[Record](t, "record", n.RecordID)
		if err != nil || r.BaseID != n.ProjectID || !t.canRecord(p, r.ID, false) || t.hasFieldRestrictions(p) || t.closedTask(r) {
			return false
		}
		for _, id := range r.Assignees {
			if a, err := get[Resource](t, "resource", id); err == nil && a.Kind == "person" && a.UserID == p.ID && !a.Archived {
				return true
			}
		}
		return false
	}
	if n.ProjectID == "" {
		// Older alerts carried no identifying scope. Set those aside while
		// a project is paused rather than guessing which task they describe.
		for id := range t.store.docs["base"] {
			if projectPaused(t, id) {
				return false
			}
		}
	}
	return true
}

// Keep old activity receipts in storage without treating routine work as a
// new interruption. Explicit assignments to people still use New assignment.
func (n *guildInbox) routineActivity() bool {
	switch n.Title {
	case "Your Guild is ready", "Agent assignment", "Dayguild · handed_off", "Dayguild · submitted", "Dayguild · cancelled", "Dayguild · blocked":
		return true
	}
	// Older generic events have no reliable link. Matching a date or
	// project could attribute a private chat reply to the wrong task.
	return n.JobID == "" && (strings.HasPrefix(n.Title, "Dayguild · ") || n.question())
}

func (n *guildInbox) question() bool {
	return n.Title == "Decision needed" || n.Title == "Codex has a question"
}

func (n *guildInbox) currentResult(j *GuildJob) bool {
	if j.Version != n.JobVersion {
		return false
	}
	if n.Title == "Check interrupted run" || n.Title == "Recovery paused" {
		return j.Kind == "task" && (j.State == "uncertain" || j.State == "failed" || j.State == "blocked")
	}
	return n.Title == "Dayguild · "+j.State && (j.State == "review" || j.State == "failed" || j.State == "uncertain" || j.State == "done" && j.Kind == "task")
}

func (n *guildInbox) currentQuestion(j *GuildJob, now int64) bool {
	return j.State == "running" && j.Until > now && j.Deadline > now && j.Interactive &&
		j.TurnRef == n.TurnRef && j.Pending == nil && j.Question != nil && j.Question.RequestID == n.RequestID
}

// Rank before applying the display limit. A burst of completed work must
// never evict a question or assignment, even one the member has already read.
func (n *guildInbox) priority() int {
	switch {
	case n.question():
		return 0
	case n.Title == doneNotice:
		return 4
	case !n.Read:
		return 1
	case n.JobID != "" || n.RecordID != "":
		return 2
	default:
		return 3
	}
}

// Project from the same authorized jobs and current actions as the inbox,
// never from a timestamp, a matching title, or the limited activity history.
func (t *Tx) memberNotices(p Principal, jobs map[string]*GuildJob, details map[string]*guildAttentionDetail, pending []GuildDecision, now int64) []GuildNotice {
	out := []GuildNotice{}
	if p.TokenID != "" || p.TokenScope != "" || p.guildMCP != nil {
		return out
	}
	var inbox []*guildInbox
	for _, n := range all[guildInbox](t, guildNotification) {
		if n.Recipient == p.ID && !n.routineActivity() {
			inbox = append(inbox, n)
		}
	}
	sort.Slice(inbox, func(i, k int) bool {
		a, b := inbox[i], inbox[k]
		if a.priority() != b.priority() {
			return a.priority() < b.priority()
		}
		if a.Read != b.Read {
			return !a.Read
		}
		if a.At == b.At {
			return a.ID > b.ID
		}
		return a.At > b.At
	})
	questions := map[string]GuildDecision{}
	for _, d := range pending {
		questions[d.ID] = d
	}
	shownQuestion := false
	for _, n := range inbox {
		if shownQuestion && n.question() {
			continue
		}
		item := n.GuildNotice // Never persist a title, agent report or question on the notification.
		if n.JobID != "" {
			j := jobs[n.JobID]
			if j == nil || !n.describe(t, &item, j, details[j.ID], questions[j.ID], now) {
				continue
			}
			item.RecordID = j.RecordID
			if j.Kind == "task" {
				agent, err := get[Resource](t, "resource", j.AgentID)
				if err != nil || agent.Archived || agent.Kind != "agent" || !t.canEntity(p, "resource", mustJSON(agent), false) {
					continue
				}
				item.AgentName = agent.Name
				if role := j.runLabel(); role != "" {
					item.AgentName = role
				}
			} else {
				item.AgentName = "Dawn"
			}
		} else if !n.visible(t, p) {
			continue
		} else if n.RecordID != "" {
			item.State, item.Body = "assigned", "You’re assigned to this task."
		}
		if item.RecordID != "" {
			r, err := get[Record](t, "record", item.RecordID)
			if err != nil || r.Archived || n.ProjectID != "" && n.ProjectID != r.BaseID {
				continue
			}
			if item.State == "done" && (r.Version != jobs[n.JobID].SourceVersion+1 || !t.closedTask(r)) {
				continue
			}
			item.ProjectID, item.Key, item.TaskTitle = r.BaseID, r.Key, r.Title
		}
		if item.ProjectID != "" {
			b, err := get[Base](t, "base", item.ProjectID)
			if err != nil || b.Paused || b.Archived || !t.allowed(p, "bases.read", b.ID, "") {
				continue
			}
			item.ProjectName = b.Name
		}
		out = append(out, item)
		shownQuestion = shownQuestion || n.question()
		if len(out) == 100 {
			break
		}
	}
	return out
}

func (n *guildInbox) describe(t *Tx, item *GuildNotice, j *GuildJob, detail *guildAttentionDetail, d GuildDecision, now int64) bool {
	if n.question() {
		item.State, item.ActionJobID = "question", j.ID
		if n.RequestID != "" {
			if _, err := j.actor(t); err != nil || !n.currentQuestion(j, now) || t.isDecisionFollowup(j) {
				return false
			}
			if q := j.Question; q.Approval == nil && len(q.Questions) > 0 {
				item.Body = noticePreview(q.Questions[0].Question, item.Body)
			}
			return true
		}
		if d.ID != j.ID || d.Version != n.JobVersion {
			return false
		}
		item.Body = noticePreview(d.Question, item.Body)
		return true
	}
	if !n.currentResult(j) {
		return false
	}
	if j.Kind == "chat" {
		item.State, item.ActionJobID = "chat", j.ID
		item.Title, item.Body = "Dawn’s reply stopped", "Open your conversation to check the last reply."
		return true
	}
	item.State = j.State
	if j.State == "done" {
		item.Title, item.Read = "Task completed", true
		item.Body = noticePreview(j.Text, "The full result is saved on the task.")
		return true
	}
	if detail == nil || detail.Version != n.JobVersion {
		return false
	}
	item.ActionJobID = j.ID
	switch j.State {
	case "review":
		item.Title, item.Body = "Ready for review", noticePreview(j.Text, "Approve the result or request changes.")
	case "failed":
		item.Title, item.Body = "Task stopped", "Check the last attempt before retrying."
	case "uncertain":
		item.Title, item.Body = "Result unconfirmed", "The run was interrupted. Check what finished before retrying."
	case "blocked":
		item.State = "failed"
	}
	return true
}

// A short outcome can help in the private inbox. Leave technical evidence,
// commands and the submitted report under a QA result on the task itself.
var noticeDetail = regexp.MustCompile("(?i)[`{}<>\\[\\]@/\\\\=]|[a-z0-9_-]{28,}|\\b(token|secret|password|credential|bearer|api[ _-]?key|sha256|digest|manifest|MCP|CI receipt)\\b")

func noticePreview(report, fallback string) string {
	report = strings.TrimPrefix(report, "Accepted by independent QA under delegated review.\n")
	report = strings.TrimPrefix(report, "Independent QA\n")
	line, _, _ := strings.Cut(strings.TrimSpace(report), "\n")
	line, _, sentence := strings.Cut(line, ". ")
	line = strings.Trim(strings.Join(strings.Fields(line), " "), "*#- ")
	if len(strings.Fields(line)) < 2 || noticeDetail.MatchString(line) {
		return fallback
	}
	if sentence {
		line += "."
	}
	return decisionPreview(line, 160)
}

// Delivery can run well after the member has answered or the task changed.
// Only send for the same actionable question or review.
func (n *guildInbox) deliverable(t *Tx, now int64) bool {
	if n.routineActivity() || n.Title == doneNotice {
		return false
	}
	if n.JobID == "" {
		return true
	}
	j, err := get[GuildJob](t, guildRun, n.JobID)
	if err != nil || j.Owner != n.Recipient {
		return false
	}
	if !n.question() {
		if !n.currentResult(j) {
			return false
		}
		if j.Kind == "chat" {
			return true
		}
	} else if t.isDecisionFollowup(j) {
		return false
	}
	p, err := j.actor(t)
	if err != nil {
		return false
	}
	if !n.question() {
		// A review can become the team's responsibility before the next
		// worker poll changes its state. Match Needs you at delivery time.
		a := t.personal(p.ID)
		a.Config.Online = a.Seen > now-45
		if t.attentionDetail(p, a, j, t.recoveryStatus(j, a, now), now) == nil {
			return false
		}
	} else if n.RequestID != "" {
		return n.currentQuestion(j, now)
	} else if j.Version != n.JobVersion || t.pendingDecision(p, j) == nil {
		return false
	}
	last := decisionCandidates(all[GuildJob](t, guildRun))[decisionAssignment{j.RecordID, j.AgentID}]
	return last != nil && last.ID == j.ID
}

func (s *Service) GuildRename(p Principal, name string) error {
	if !p.IsAdmin() || !text(name, 120) {
		return Forbidden()
	}
	return s.Store.Write(p, func(t *Tx) error {
		d, e := get[GuildDraft](t, guildDraft, "first")
		if e != nil {
			return e
		}
		d.Name = name
		return t.put(guildDraft, d)
	})
}

var mobileToken = regexp.MustCompile("^[A-Za-z0-9_:.~-]{16,}$")

func validDevice(d GuildPush) bool {
	if d.Platform == "ios" || d.Platform == "android" {
		return len(d.Token) <= 4096 && mobileToken.MatchString(d.Token) && d.Endpoint == ""
	}
	u, e := url.Parse(d.Endpoint)
	if e != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.Fragment != "" || len(d.Endpoint) > 4096 || d.Token != "" || d.Platform != "web" {
		return false
	}
	switch host := u.Hostname(); {
	case host == "fcm.googleapis.com", host == "updates.push.services.mozilla.com", host == "web.push.apple.com", strings.HasSuffix(host, ".push.apple.com"), strings.HasSuffix(host, ".notify.windows.com"), host == "push.services.mozilla.com":
		return d.Remove || text(d.Keys.Auth, 256) && text(d.Keys.P256DH, 256)
	}
	return false
}
func (s *Service) GuildPreference(p Principal, operation, id string, enabled bool, d GuildPush) error {
	return s.Store.Write(p, func(t *Tx) error {
		if operation == "read" {
			for _, n := range all[guildInbox](t, guildNotification) {
				if n.Recipient == p.ID && !n.Read && (id == "" || id == n.ID) && n.visible(t, p) {
					n.Read = true
					if e := t.put(guildNotification, n); e != nil {
						return e
					}
				}
			}
			return nil
		}
		a := t.personal(p.ID)
		if operation == "preferences" {
			a.EmailEnabled = enabled
		} else {
			if operation == "push" {
				d.Platform = "web"
			} else if d.Platform != "ios" && d.Platform != "android" {
				return Bad("Unknown device platform.")
			}
			if !validDevice(d) {
				return Bad("Unsupported notification destination.")
			}
			keep := []GuildPush{}
			for _, old := range a.Push {
				if old.Endpoint != d.Endpoint || old.Token != d.Token {
					keep = append(keep, old)
				}
			}
			if !d.Remove {
				if len(keep) >= 10 {
					return Bad("Remove an unused device before adding another.")
				}
				keep = append(keep, d)
			}
			a.Push = keep
		}
		return t.put(guildPrivate, a)
	})
}

// Lease a notification without holding the store lock across delivery. The
// transport sends generic text so lock screens cannot reveal project data.
func (s *Service) NextNotice() (*NoticeDelivery, error) {
	var result *NoticeDelivery
	err := s.Store.Write(Principal{}, func(t *Tx) error {
		now := time.Now().Unix()
		for _, n := range all[guildInbox](t, guildNotification) {
			if n.Delivery < 0 || n.Next > now || n.Read {
				continue
			}
			t.silent = true
			u, e := get[User](t, "user", n.Recipient)
			if e == nil && activeUser(u) && !n.visible(t, principal(u)) {
				continue
			}
			a := t.personal(n.Recipient)
			if e != nil || !activeUser(u) || !a.EmailEnabled && len(a.Push) == 0 || n.Delivery >= 5 || !n.deliverable(t, now) {
				n.Delivery = -1
				if e := t.put(guildNotification, n); e != nil {
					return e
				}
				continue
			}
			result = &NoticeDelivery{ID: n.ID, Devices: a.Push}
			if a.EmailEnabled {
				result.Email = u.Email
			}
			n.Delivery++
			n.Next = now + int64(30<<n.Delivery)
			return t.put(guildNotification, n)
		}
		return nil
	})
	return result, err
}
func (s *Service) NoticeDelivered(id string) error {
	return s.Store.Write(Principal{}, func(t *Tx) error {
		n, e := get[guildInbox](t, guildNotification, id)
		if e != nil {
			return e
		}
		n.Delivery = -1
		t.silent = true
		return t.put(guildNotification, n)
	})
}
