package core

import (
	"net/url"
	"regexp"
	"strings"
	"time"
)

type NoticeDelivery struct {
	ID, Email string
	Devices   []GuildPush
}

const reviewNotice = "Dayguild · review"

func (j *GuildJob) notice(t *Tx, title, body, request string) error {
	if u, _ := get[User](t.unrestricted(), "user", j.Owner); !activeUser(u) {
		return nil
	}
	return t.put(guildNotification, &guildInbox{
		Recipient: j.Owner, JobID: j.ID, RequestID: request, JobVersion: j.Version, TurnRef: j.TurnRef,
		GuildNotice: GuildNotice{ProjectID: j.projectID(t), Title: title, Body: body, At: Now()},
	})
}

func (n *guildInbox) visible(t *Tx, p Principal) bool {
	if n.ProjectID != "" && (projectPaused(t, n.ProjectID) || !t.allowed(p, "bases.read", n.ProjectID, "")) {
		return false
	}
	if n.JobID != "" {
		j, err := get[GuildJob](t, guildRun, n.JobID)
		if err != nil || j.Owner != p.ID || j.paused(t) || (j.RecordID != "" && !t.canRecord(p, j.RecordID, false)) {
			return false
		}
		// Revoked and answered turns no longer need input after resume.
		return n.RequestID == "" || j.State == "running" && j.Question != nil && j.Question.RequestID == n.RequestID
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
	return n.Title == "Your Guild is ready" || n.Title == "Agent assignment" || n.Title == "Dayguild · handed_off" || n.Title == "Dayguild · blocked"
}

// Delivery can run well after the member has answered or the task changed.
// Only send for the same actionable question or review.
func (n *guildInbox) deliverable(t *Tx, now int64) bool {
	review := n.Title == reviewNotice
	if !review && n.Title != "Decision needed" && n.Title != "Codex has a question" {
		return !n.routineActivity()
	}
	j, err := get[GuildJob](t, guildRun, n.JobID)
	if err != nil || j.Owner != n.Recipient {
		return false
	}
	if review {
		if j.State != "review" || j.Version != n.JobVersion {
			return false
		}
	} else if t.isDecisionFollowup(j) {
		return false
	}
	p, err := j.actor(t)
	if err != nil {
		return false
	}
	if review {
		// A review can become the team's responsibility before the next
		// worker poll changes its state. Match Needs you at delivery time.
		a := t.personal(p.ID)
		a.Config.Online = a.Seen > now-45
		if t.attentionDetail(p, a, j, t.recoveryStatus(j, a, now), now) == nil {
			return false
		}
	} else if n.RequestID != "" {
		return j.State == "running" && j.Until > now && j.Deadline > now && j.Interactive &&
			j.TurnRef == n.TurnRef && j.Pending == nil && j.Question != nil && j.Question.RequestID == n.RequestID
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
