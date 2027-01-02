package core

import (
	"encoding/json"
	"fmt"
	"github.com/cogniloom/dayguild/internal/codex"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// GuildLimits is supplied by the subscription service. Enforcement is inside
// Store.Write so REST, MCP, batch edits, scheduled work and approvals agree.
type GuildLimits struct {
	Unlimited  bool `json:"unlimited,omitempty"`
	Portfolios int  `json:"portfolios"`
	Projects   int  `json:"projects"`
	Guests     int  `json:"guests"`
}
type GuildDraft struct {
	Meta
	Name     string   `json:"name"`
	Step     int      `json:"step"`
	Answers  []string `json:"answers"`
	Question string   `json:"question"`
	Done     bool     `json:"done"`
}
type GuildProfile struct {
	ResourceID   string `json:"resourceId"`
	Instructions string `json:"instructions"`
	Model        string `json:"model"`
	Effort       string `json:"effort"`
}
type GuildModel struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Efforts       []string `json:"efforts"`
	DefaultEffort string   `json:"defaultEffort"`
	IsDefault     bool     `json:"isDefault"`
}
type GuildDevice struct {
	URL  string `json:"url"`
	Code string `json:"code"`
}
type GuildConfig struct {
	PendingSignIn     bool            `json:"pendingSignIn,omitempty"`
	Recovery          string          `json:"recovery,omitempty"`
	Parallelism       int             `json:"parallelism,omitempty"`
	Autonomy          bool            `json:"autonomy,omitempty"`
	LiveSupported     bool            `json:"liveSupported,omitempty"`
	Features          *codex.Features `json:"features,omitempty"`
	Mode              string          `json:"mode"`
	Background        bool            `json:"background"`
	AutoClose         bool            `json:"autoClose"`
	Delegated         bool            `json:"delegated"`
	DelegationVersion int64           `json:"delegationVersion"`
	Connected         bool            `json:"connected"`
	Model             string          `json:"model"`
	Effort            string          `json:"effort"`
	Online            bool            `json:"online"`
	Paired            bool            `json:"paired"`
	Device            *GuildDevice    `json:"device,omitempty"`
	Models            []GuildModel    `json:"models"`
	RateLimits        json.RawMessage `json:"rateLimits,omitempty"`
}
type GuildPush struct {
	Platform string `json:"platform,omitempty"`
	Token    string `json:"token,omitempty"`
	Endpoint string `json:"endpoint"`
	Keys     struct {
		Auth   string `json:"auth"`
		P256DH string `json:"p256dh"`
	} `json:"keys"`
	Remove bool `json:"remove,omitempty"`
}
type GuildMemory struct {
	Project  string `json:"project"`
	Topic    string `json:"topic"`
	Revision int64  `json:"revision"`
	Body     string `json:"body"`
}

// The encrypted personal row belongs to this user within this Guild only.
func (s *Service) SetGuildMemory(p Principal, note *GuildMemory) error {
	return s.Store.Write(p, func(t *Tx) error {
		if e := t.validatePrincipal(p); e != nil {
			return e
		}
		a := t.personal(p.ID)
		a.MemoryNote = note
		a.MemoryGeneration = ID()
		a.resetConversations()
		t.silent = true
		return t.put(guildPrivate, a)
	})
}

type personalRunner struct {
	Seen      int64 `json:",omitempty"`
	Autonomy  bool
	Recovery  string
	Hash      string
	Connected bool
}

// Runners is populated on the second pairing. Index zero is the original
// worker, including for conversations and leases stored before this upgrade.
type GuildPrivate struct {
	Lessons    []guildLesson      `json:",omitempty"`
	Workspaces []workspaceCatalog `json:",omitempty"`
	Runners    []personalRunner   `json:",omitempty"`
	RunnerInfo []runnerInfo       `json:",omitempty"`
	runner     int                // selected by authentication, never persisted
	Hosts      []connectHost      `json:",omitempty"`
	// Independent of runner heartbeats and reconnects. A settings change
	// invalidates proposals from every prior generation, even after re-enabling.
	HiringEnabled       bool                 `json:",omitempty"`
	HiringVersion       int64                `json:",omitempty"`
	DawnCoordinates     bool                 `json:",omitempty"`
	CoordinationVersion int64                `json:",omitempty"`
	ReleaseReviews      []CoordinationTarget `json:",omitempty"`
	ReviewGrant         int64                `json:",omitempty"`
	ReviewUntil         int64                `json:",omitempty"`
	ReviewInstallation  string               `json:",omitempty"`
	// The preference survives unpairing. Only Config.Background grants work
	// and only while this member has a connected, paired runner.
	BackgroundPreference  *bool `json:",omitempty"`
	Conversations         []guildConversation
	LocalChat             string
	MemoryNote            *GuildMemory
	MemoryGeneration      string
	DawnProfileGeneration string `json:",omitempty"`
	Meta
	Config                         GuildConfig
	Profiles                       []GuildProfile
	WorkerHash, APIKey, ChatThread string
	Seen, DeviceUntil              int64
	Push                           []GuildPush
	EmailEnabled                   bool
}
type GuildNotice struct {
	Meta
	Owner     string `json:"-"`
	ProjectID string `json:"projectId,omitempty"`
	RecordID  string `json:"recordId,omitempty"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	At        string `json:"at"`
	Read      bool   `json:"read"`
	// Filled only for the recipient's current in-app view.
	ActionJobID string `json:"jobId,omitempty"`
	State       string `json:"state,omitempty"`
	ProjectName string `json:"projectName,omitempty"`
	Key         string `json:"key,omitempty"`
	TaskTitle   string `json:"taskTitle,omitempty"`
	AgentName   string `json:"agentName,omitempty"`
}
type guildInbox struct {
	GuildNotice
	Recipient  string
	Delivery   int
	Next       int64
	JobID      string `json:",omitempty"`
	JobVersion int64  `json:",omitempty"`
	TurnRef    string `json:",omitempty"`
	RequestID  string `json:",omitempty"`
}
type GuildMember struct {
	ReviewerProjectID string `json:"reviewerProjectId,omitempty"`
	SourceAccess      bool   `json:"sourceAccess,omitempty"`
	ID                string `json:"id"`
	Name              string `json:"name"`
	Email             string `json:"email"`
	Role              string `json:"role"`
}

const (
	guildDraft        = "dg-setup"
	guildPrivate      = "dg-personal"
	guildRun          = "dg-work"
	guildNotification = "dg-notice"
)

// OnGuildWork registers a nonblocking, post-commit wakeup callback.
func (s *Store) OnGuildWork(fn func(string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onWork = fn
}

func NewGuildStore(path string, key []byte, limits GuildLimits) (*Store, error) {
	if len(key) != 32 || limits.Portfolios < 1 || limits.Projects < 1 || limits.Guests < 0 {
		return nil, fmt.Errorf("invalid guild storage configuration")
	}
	s, e := openStore(path, key)
	if e == nil {
		s.guild = &limits
	}
	return s, e
}
func (s *Service) GuildLogin(m GuildMember, owner, acceptedInvite bool, agent string) (string, error) {
	var current *User
	e := s.Store.Write(Principal{}, func(t *Tx) error {
		if !entityIDPattern.MatchString(m.ID) || !validateEmail(m.Email) || !text(m.Name, 120) {
			return Bad("Invalid identity.")
		}
		existing, _ := get[User](t, "user", m.ID)
		if existing != nil && activeUser(existing) {
			if (existing.Role == "admin") != owner || existing.ReviewerProjectID != m.ReviewerProjectID ||
				existing.SourceAccess != m.SourceAccess || (existing.Role == "reviewer") != (m.ReviewerProjectID != "") {
				return Forbidden()
			}
			current = existing
			return nil
		}
		// Revocation commits here before registry cleanup. A stale registry
		// row must never reactivate a removed member on login or Guild switch.
		if existing != nil && !acceptedInvite {
			return Forbidden()
		}
		if owner && len(all[User](t, "user")) > 0 || owner && m.ReviewerProjectID != "" || m.SourceAccess && m.ReviewerProjectID == "" {
			return Forbidden()
		}
		role := "editor"
		if owner {
			role = "admin"
		} else if m.ReviewerProjectID != "" {
			if _, err := t.reviewProject(m.ReviewerProjectID); err != nil {
				return err
			}
			role = "reviewer"
		}
		current = &User{Meta: Meta{ID: m.ID}, Email: m.Email, Role: role, Name: m.Name,
			ReviewerProjectID: m.ReviewerProjectID, SourceAccess: m.SourceAccess}
		if existing != nil {
			current.Meta = existing.Meta
		}
		if err := t.put("user", current); err != nil {
			return err
		}
		if owner {
			draft := &GuildDraft{Meta: Meta{ID: "first"}, Name: s.WorkspaceName, Answers: []string{}}
			if err := t.put(guildDraft, draft); err != nil {
				return err
			}
			if err := newTeammate(t, "dawn", "Dawn", "Guild Steward"); err != nil {
				return err
			}
		}
		t.event("guild.joined", m.ID, m.Name, nil)
		return nil
	})
	if e != nil {
		return "", e
	}
	token, _, e := s.NewBrowserSession(current, agent)
	return token, e
}

// RemovedGuildMembers returns only committed revocations for registry cleanup.
func (s *Service) RemovedGuildMembers(p Principal) ([]string, error) {
	if !p.IsAdmin() {
		return nil, Forbidden()
	}
	var ids []string
	err := s.Store.ReadAs(p, func(t *Tx) error {
		for _, u := range all[User](t.unrestricted(), "user") {
			if u.Disabled && u.Role != "admin" {
				ids = append(ids, u.ID)
			}
		}
		return nil
	})
	return ids, err
}

func (s *Service) GuildDisable(p Principal, id string) error {
	if !p.IsAdmin() || p.ID == id {
		return Forbidden()
	}
	return s.Store.Write(p, func(t *Tx) error {
		u, e := get[User](t, "user", id)
		if e != nil {
			return e
		}
		if u.Role == "admin" {
			return Forbidden()
		}
		u.Disabled = true
		if e = t.put("user", u); e != nil {
			return e
		}
		if e = revokeUserCredentials(t, id); e != nil {
			return e
		}
		if a, _ := get[GuildPrivate](t, guildPrivate, id); a != nil {
			if e = t.remove(guildPrivate, id, a.Version); e != nil {
				return e
			}
		}
		for _, j := range all[GuildJob](t, guildRun) {
			if j.Owner == id && j.live() {
				if e = j.finish(t, "cancelled", "Membership ended."); e != nil {
					return e
				}
			}
		}
		t.event("guild.left", id, u.Name, nil)
		return nil
	})
}
func newTeammate(t *Tx, id, name, role string) error {
	r := &Resource{Meta: Meta{ID: id}, Name: name, Role: role, Kind: "agent", Color: "#13795b", HoursPerDay: 8, Weekdays: []int{1, 2, 3, 4, 5}, Skills: []string{}, Leave: []Leave{}}
	if e := validateResource(r); e != nil {
		return e
	}
	return t.put("resource", r)
}
func (t *Tx) personal(id string) *GuildPrivate {
	a, _ := get[GuildPrivate](t.unrestricted(), guildPrivate, id)
	if a == nil {
		a = &GuildPrivate{Meta: Meta{ID: id}, Profiles: []GuildProfile{}, Config: GuildConfig{Models: []GuildModel{}}}
	}
	if a.Config.Models == nil {
		a.Config.Models = []GuildModel{}
	}
	return a
}
func (t *Tx) notice(id, projectID, title, body string) error {
	return t.recordNotice(id, projectID, "", title, body)
}
func (t *Tx) recordNotice(id, projectID, recordID, title, body string) error {
	if id == "" || projectPaused(t, projectID) {
		return nil
	}
	if u, _ := get[User](t.unrestricted(), "user", id); !activeUser(u) {
		return nil
	}
	n := &guildInbox{Recipient: id, GuildNotice: GuildNotice{ProjectID: projectID, RecordID: recordID, Title: title, Body: body, At: Now()}}
	return t.put(guildNotification, n)
}

// New assignments start immediately. Claims also reconcile older assignments.
// A handoff keeps the original actor and its limits.
func (t *Tx) guildCommit() error {
	// Reviewer intake never starts a run or wakes a blocked agent.
	if t.actor.Role == "reviewer" {
		return nil
	}
	tx := t.unrestricted()
	var bases, users bool
	var records []string
	for k := range t.changes {
		kind, id := splitKey(k)
		switch kind {
		case "base":
			bases = true
		case "user":
			users = true
		case "record":
			records = append(records, id)
		case "resource":
			if id == "dawn" {
				a, e := get[Resource](tx, "resource", id)
				if e != nil || a.Kind != "agent" || a.Archived || a.UserID != "" {
					return Bad("Dawn must remain an active assistant.")
				}
			}
		}
	}
	if bases && !t.store.guild.Unlimited {
		ports, projects := 0, 0
		for _, b := range all[Base](tx, "base") {
			if b.Kind == "portfolio" {
				ports++
			} else {
				projects++
			}
		}
		if ports > t.store.guild.Portfolios || projects > t.store.guild.Projects {
			return &Problem{409, "Guild plan limit reached. Check the portfolio and project allowances."}
		}
	}
	if users && !t.store.guild.Unlimited {
		count := 0
		for _, u := range all[User](tx, "user") {
			if activeUser(u) {
				count++
			}
		}
		if count > t.store.guild.Guests+1 {
			return &Problem{409, "Guild member limit reached."}
		}
	}
	for _, id := range records {
		old, _ := decode[Record](t.store.docs["record"][id])
		r, _ := get[Record](tx, "record", id)
		if err := tx.trackIdle(id, old, r); err != nil {
			return err
		}
		if r == nil {
			continue
		}
		closed := tx.closedTask(r)
		if !closed {
			if err := tx.checkDawnAssignment(r, old); err != nil {
				return err
			}
		}
		oldIDs := map[string]bool{}
		if old != nil && !tx.closedTask(old) {
			for _, a := range old.Assignees {
				oldIDs[a] = true
			}
		}
		handoffs := map[string]*GuildJob{}
		for _, j := range all[GuildJob](tx, guildRun) {
			if j.RecordID != id {
				continue
			}
			if j.State == "handed_off" && j.SourceVersion == r.Version-1 && j.Owner == t.actor.ID && j.HandoffID != "" {
				handoffs[j.HandoffID] = j
			}
			// An unstarted assignment may follow edits by the original member.
			// Never replace a live turn's snapshot or approve a stale result.
			if (j.live() || j.waitingForConnection()) && (closed || !hasString(r.Assignees, j.AgentID)) {
				j.WaitingForBackground = false
				msg := "Task was closed or reassigned."
				if j.State == "review" {
					msg += "\n" + j.Text
				}
				if e := j.finish(tx, "cancelled", msg); e != nil {
					return e
				}
			} else if j.AutonomyRole != "" && j.State == "queued" && j.SourceVersion != r.Version {
				if e := j.finish(tx, "blocked", "Task changed before the independent check. Review the current task."); e != nil {
					return e
				}
			} else if j.EvidenceFrom != "" && (j.State == "queued" || j.waitingForConnection()) && j.SourceVersion != r.Version {
				j.WaitingForBackground = false
				if e := j.finish(tx, "blocked", "Task changed before the evidence could be checked. Review the current task."); e != nil {
					return e
				}
			} else if j.DecisionFrom != "" && (j.State == "queued" || j.waitingForConnection()) && j.SourceVersion != r.Version {
				// A reply is scoped to the issue the member reviewed. Do
				// not attach it or launch an implicit retry after an edit.
				j.WaitingForBackground = false
				if e := j.finish(tx, "blocked", "This task changed after your answer. Review it before retrying."); e != nil {
					return e
				}
			} else if j.State == "review" && j.SourceVersion != r.Version {
				if e := j.finish(tx, "blocked", "Task changed since this result. Review it before retrying.\n"+j.Text); e != nil {
					return e
				}
			} else if j.waitingForConnection() && j.Owner != t.actor.ID && j.SourceVersion != r.Version {
				// Reconnecting must not adopt a different member's edits.
				j.WaitingForBackground = false
				if e := j.finish(tx, "blocked", "Another member changed this task before connection. Review before retrying."); e != nil {
					return e
				}
			} else if (j.State == "queued" || j.waitingForConnection()) && j.Turns == 0 && j.Owner == t.actor.ID && j.SourceVersion != r.Version {
				// An API edit of a pending personal assignment may narrow its
				// scope. Subsequent edits cannot restore local execution.
				if j.TokenID == "" && j.TokenScope == "" {
					j.TokenID, j.TokenScope = t.actor.TokenID, t.actor.TokenScope
				}
				j.refreshAssignment(r)
				if e := tx.put(guildRun, j); e != nil {
					return e
				}
			}
		}
		if closed || projectPaused(tx, r.BaseID) {
			continue
		}
		if files := t.uploads[id]; len(files) > 0 && t.job == nil && !t.verificationOnly {
			if err := tx.retainUploadWait(old, r, files); err != nil {
				return err
			}
		}
		for _, id := range r.Assignees {
			if oldIDs[id] {
				continue
			}
			oldIDs[id] = true
			a, e := get[Resource](tx, "resource", id)
			if e != nil || a.Archived {
				continue
			}
			if a.Kind == "person" {
				if e = tx.recordNotice(a.UserID, r.BaseID, r.ID, "New assignment", "A task was assigned to you."); e != nil {
					return e
				}
				continue
			}
			if a.Kind != "agent" || t.actor.ID == "" {
				continue
			}
			u, e := get[User](tx, "user", t.actor.ID)
			if e != nil || !activeUser(u) {
				continue
			}
			person := tx.personal(u.ID)
			job := assignmentJob(u.ID, r, id)
			if old != nil && tx.closedTask(old) && len(person.Lessons) > 0 && person.Lessons[0].RecordID == r.ID {
				lesson := person.Lessons[0]
				if prior, err := get[GuildJob](tx, guildRun, lesson.ID); err == nil && prior.SourceVersion+2 == r.Version && prior.Version == lesson.Version {
					job.CorrectionFrom = prior.ID
				}
			}
			var trail []string
			if handoff := handoffs[id]; handoff != nil {
				job.Workspace = handoff.Workspace
				job.HandoffFrom = handoff.ID
				job.RequireReview = handoff.RequireReview
				job.Coordinated = handoff.Coordinated
				if handoff.DelegationVersion > 0 || handoff.Coordinated && tx.dawnCoordinates() {
					job.PriorTurns = handoff.PriorTurns + handoff.Turns
				}
				trail = handoff.Trail
				job.Trail = append(append([]string{}, trail...), id)
			}
			job.TokenID = t.actor.TokenID
			job.TokenScope = t.actor.TokenScope
			if !person.Config.Background || !person.Config.Paired || !person.Config.Connected {
				job.State = "blocked"
				job.WaitingForBackground = true
				job.Text = waitingForBackground
			}
			if len(job.Trail) > 6 || hasString(trail, id) {
				job.State = "blocked"
				job.WaitingForBackground = false
				job.Text = "The handoff stopped to prevent a cycle."
			}
			if e = tx.put(guildRun, job); e != nil {
				return e
			}
		}
	}
	if t.verificationOnly {
		return nil
	}
	return tx.wakeEvidenceWaits(records, t.events, t.directUpdate)
}
func (t *Tx) closedTask(r *Record) bool {
	if r.Archived {
		return true
	}
	b, e := get[Base](t, "base", r.BaseID)
	if e != nil || b.Archived {
		return true
	}
	for _, s := range b.Statuses {
		if s.ID == r.Status {
			return s.Category == "done"
		}
	}
	return true
}
func hasString(list []string, s string) bool {
	for _, v := range list {
		if s == v {
			return true
		}
	}
	return false
}
func question(d *GuildDraft) string {
	q := []string{"What should we call your Guild?", "What would you like your Guild to achieve first?", "What sources and constraints matter most?", "What should we call the first project?", "Who else should join me? List roles with commas, or choose Dawn only.", "How will we know the work is done?", "Ready for me to create your Guild’s first project?"}
	if d.Step == 5 && len(d.Answers) > 4 {
		if strings.Contains(strings.ToLower(d.Answers[4]), "review") {
			return "What should the reviewer check before signing off?"
		}
		if strings.Contains(strings.ToLower(d.Answers[1]), "launch") {
			return "What would make this launch a success?"
		}
	}
	if d.Step == 2 {
		answer := strings.ToLower(d.Answers[1])
		switch {
		case strings.Contains(answer, "app") || strings.Contains(answer, "software") || strings.Contains(answer, "code"):
			return "Which repository and test command should your developers use?"
		case strings.Contains(answer, "market") || strings.Contains(answer, "launch") || strings.Contains(answer, "campaign"):
			return "Who is the audience, and which channels should we prioritize?"
		case strings.Contains(answer, "plan") || strings.Contains(answer, "schedule"):
			return "What dates and dependencies should I protect?"
		}
	}
	if d.Step >= len(q) || d.Done {
		return ""
	}
	return q[d.Step]
}

// GuildFirstGoal is an explicit request to create and assign one task.
// Neither the detailed setup answers nor a chat message imply this request.
type GuildFirstGoal struct {
	GuildID     string `json:"guildId"`
	Version     int64  `json:"version"`
	Goal        string `json:"goal"`
	ProjectName string `json:"projectName"`
	Team        bool   `json:"team,omitempty"`
}

func firstGoalLabel(line string, limit int) string {
	if len(line) <= limit {
		return line
	}
	end := limit - len("…")
	for !utf8.RuneStart(line[end]) {
		end--
	}
	return strings.TrimSpace(line[:end]) + "…"
}

func (s *Service) GuildQuickSetup(p Principal, x GuildFirstGoal) error {
	if !p.IsAdmin() || p.UserVersion == 0 || p.SessionID == "" || p.TokenID != "" || p.TokenScope != "" || p.guildMCP != nil ||
		x.GuildID == "" || x.GuildID != p.TenantID || x.GuildID != s.TenantID || s.Store.guild == nil {
		return Forbidden()
	}
	goal, name := strings.TrimSpace(x.Goal), strings.TrimSpace(x.ProjectName)
	if !text(goal, 1800) || !utf8.ValidString(goal) {
		return Bad("Describe your first task in up to 1,800 bytes.")
	}
	line, _, _ := strings.Cut(goal, "\n")
	line = strings.Join(strings.Fields(line), " ")
	if name == "" {
		name = firstGoalLabel(line, 120)
	}
	if !text(name, 120) || !utf8.ValidString(name) || strings.ContainsAny(name, "\r\n\t") {
		return Bad("Use a single-line project name of up to 120 bytes.")
	}
	return s.Store.Write(p, func(t *Tx) error {
		d, err := get[GuildDraft](t, guildDraft, "first")
		if err != nil {
			return err
		}
		if d.Done || d.Step != 0 || len(d.Answers) != 0 || d.Version != x.Version {
			return Conflict()
		}
		var project *Base
		if err := t.writeAs(p, func(tx *Tx) error {
			project, err = tx.firstGuildProject(name, "")
			if err != nil {
				return err
			}
			assignee := "dawn"
			if !x.Team && tx.dawnCoordinates() {
				return Bad("Dawn coordinates this Guild. Include Scout or use step-by-step setup to choose a specialist.")
			}
			if x.Team {
				// This request authorizes creating Scout only. A matching name
				// cannot authorize assigning an existing resource.
				for _, r := range all[Resource](tx.unrestricted(), "resource") {
					if sameSpecialty(r.Name, "Scout") {
						return &Problem{409, "Scout already exists. Use step-by-step setup or rename the existing resource first."}
					}
				}
				assignee = ID()
				if err := newTeammate(tx, assignee, "Scout", "Project specialist"); err != nil {
					return err
				}
			}
			task := &Record{BaseID: project.ID, Title: firstGoalLabel(line, 240), Kind: "task",
				Status: "backlog", Priority: "normal", Assignees: []string{assignee}}
			if task.Title != goal {
				task.Description = goal
			}
			// guildCommit queues this assignment under existing background consent.
			_, err = saveRecord(tx, task)
			return err
		}); err != nil {
			return err
		}
		return t.finishGuildSetup(d, project)
	})
}

func (t *Tx) firstGuildProject(name, description string) (*Base, error) {
	if len(all[Base](t, "base")) > 0 {
		return nil, Bad("This Guild already has projects. To keep them intact, finish setup manually.")
	}
	b := DefaultBase("portfolio", "Project Portfolio", "PORT")
	project := DefaultBase("project", name, "WORK")
	project.Description = description
	for _, base := range []*Base{b, project} {
		if base == project {
			base.ParentID = b.ID
		}
		if err := validateBase(t, base); err != nil {
			return nil, err
		}
		if err := t.put("base", base); err != nil {
			return nil, err
		}
		if err := defaultViews(t, base); err != nil {
			return nil, err
		}
	}
	return project, nil
}

func (t *Tx) finishGuildSetup(d *GuildDraft, project *Base) error {
	d.Done = true
	t.event("guild.initialized", d.ID, d.Name, nil)
	if err := t.notice(t.actor.ID, project.ID, "Your Guild is ready", "Dawn created your first project."); err != nil {
		return err
	}
	return t.put(guildDraft, d)
}

func (s *Service) GuildSetup(p Principal, step int, answer string, back bool) error {
	if !p.IsAdmin() {
		return Forbidden()
	}
	answer = strings.TrimSpace(answer)
	return s.Store.Write(p, func(t *Tx) error {
		d, e := get[GuildDraft](t, guildDraft, "first")
		if e != nil {
			return e
		}
		if d.Done || d.Step != step {
			return Conflict()
		}
		if back {
			if step == 0 {
				return Bad("Already at first step.")
			}
			d.Step--
			d.Answers = d.Answers[:d.Step]
			return t.put(guildDraft, d)
		}
		if step < 6 {
			if !text(answer, 1800) || (step == 0 || step == 3) && !text(answer, 120) {
				return Bad("Provide a short answer. Names may contain up to 120 bytes.")
			}
			if step == 4 {
				for _, role := range strings.Split(answer, ",") {
					if !text(role, 100) {
						return Bad("Separate short role names with commas.")
					}
				}
			}
			d.Answers = append(d.Answers, answer)
			d.Step++
			return t.put(guildDraft, d)
		}
		if answer != "confirm" {
			return Bad("Review your setup first.")
		}
		project, e := t.firstGuildProject(d.Answers[3], strings.Join([]string{d.Answers[1], d.Answers[2], "Done when " + d.Answers[5]}, "\n"))
		if e != nil {
			return e
		}
		seen := map[string]bool{"dawn": true, "dawn only": true}
		for _, role := range strings.Split(d.Answers[4], ",") {
			role = strings.TrimSpace(role)
			k := strings.ToLower(role)
			if seen[k] {
				continue
			}
			seen[k] = true
			if e = newTeammate(t, ID(), role, role); e != nil {
				return e
			}
		}
		d.Name = d.Answers[0]
		return t.finishGuildSetup(d, project)
	})
}
func (s *Service) GuildView(p Principal) (map[string]any, error) {
	var out map[string]any
	e := s.Store.Read(func(t *Tx) error {
		if e := t.validatePrincipal(p); e != nil {
			return e
		}
		if p.Role == "reviewer" {
			out = t.reviewerView(p, s.TenantID, s.WorkspaceName)
			return nil
		}
		d, e := get[GuildDraft](t, guildDraft, "first")
		if e != nil {
			return e
		}
		d.Question = question(d)
		if !p.IsAdmin() {
			d.Answers = []string{}
			d.Done = true
			d.Question = ""
		}
		a := t.personal(p.ID)
		now := time.Now().Unix()
		a.Config.Online = a.Seen > now-45
		for _, r := range a.Runners {
			if !r.Connected {
				a.Config.PendingSignIn = true
			}
		}
		if a.DeviceUntil < time.Now().Unix() {
			a.Config.Device = nil
		}
		members := []GuildMember{}
		for _, u := range all[User](t, "user") {
			if activeUser(u) {
				m := GuildMember{ID: u.ID, Name: u.Name, Email: u.Email, Role: u.Role}
				if p.IsAdmin() {
					m.ReviewerProjectID, m.SourceAccess = u.ReviewerProjectID, u.SourceAccess
				}
				members = append(members, m)
			}
		}
		type publicJob struct {
			*guildAttentionDetail
			CanCorrect           bool            `json:"canCorrect,omitempty"`
			Recovery             string          `json:"recovery,omitempty"`
			RecoveryCount        int             `json:"recoveryCount,omitempty"`
			RecoverAt            int64           `json:"recoverAt,omitempty"`
			AutonomyRole         string          `json:"autonomyRole,omitempty"`
			CoordinationHeld     bool            `json:"coordinationHeld,omitempty"`
			Superseded           bool            `json:"superseded,omitempty"`
			Working              bool            `json:"working"`
			Pickup               *guildPickup    `json:"pickup,omitempty"`
			Model                string          `json:"model,omitempty"`
			Effort               string          `json:"effort,omitempty"`
			ProjectCreated       bool            `json:"projectCreated,omitempty"`
			ProjectID            string          `json:"projectId,omitempty"`
			ProjectName          string          `json:"projectName,omitempty"`
			HandoffName          string          `json:"handoffName,omitempty"`
			WaitingForBackground bool            `json:"waitingForBackground,omitempty"`
			UpdatedAt            string          `json:"updatedAt"`
			QueuePosition        int             `json:"queuePosition,omitempty"`
			Activity             *codex.Activity `json:"activity,omitempty"`
			Question             *codex.Question `json:"question,omitempty"`
			TurnRef              string          `json:"turnRef,omitempty"`
			Interactive          bool            `json:"interactive,omitempty"`
			Pending              string          `json:"pending,omitempty"`
			Followup             bool            `json:"followup,omitempty"`
			ConversationID       string          `json:"conversationId,omitempty"`
			ID                   string          `json:"id"`
			Kind                 string          `json:"kind"`
			State                string          `json:"state"`
			AgentID              string          `json:"agentId"`
			RecordID             string          `json:"recordId"`
			Input                string          `json:"input"`
			Text                 string          `json:"text"`
			At                   string          `json:"at"`
		}
		// Filter for this member before computing counts and queue positions.
		// Chat receipts and live work must survive bursts of task activity.
		counts := map[string]map[string]int{"chat": {}, "task": {}}
		var visible, queue []*GuildJob
		allJobs := all[GuildJob](t, guildRun)
		// Count current assignments independently of the (bounded) run history.
		// A superseded blocker is still readable, but no longer needs a retry.
		latest := decisionCandidates(allJobs)
		assignments := map[string]int{}
		superseded := map[string]bool{}
		currentAssignments := map[string]bool{}
		coordinationHeld := map[string]bool{}
		for _, j := range allJobs {
			if j.Kind == "brief" || !j.visibleTo(t, p) {
				continue
			}
			if j.Kind == "task" && j.RecordID != "" {
				key := decisionAssignment{j.RecordID, j.AgentID}
				if latest[key] != j {
					superseded[j.ID] = true
				} else if r, e := get[Record](t, "record", j.RecordID); e == nil && !t.closedTask(r) && hasString(r.Assignees, j.AgentID) {
					if a, e := get[Resource](t, "resource", j.AgentID); e == nil && a.Kind == "agent" && !a.Archived && t.canEntity(p, "resource", mustJSON(a), false) {
						assignments[j.State]++
						currentAssignments[j.ID] = true
						coordinationHeld[j.ID] = j.State != "running" && j.heldDawnAssignment(t)
					}
				} else {
					superseded[j.ID] = true
				}
			}
			if byState := counts[j.Kind]; byState != nil {
				byState[j.State]++
			}
			visible = append(visible, j)
			if j.State == "queued" && !coordinationHeld[j.ID] {
				queue = append(queue, j)
			}
		}
		sort.Slice(queue, func(i, j int) bool { return guildQueueLess(queue[i], queue[j]) })
		positions := make(map[string]int, len(queue))
		for index, j := range queue {
			positions[j.ID] = index + 1
		}
		sort.Slice(visible, func(i, j int) bool {
			if visible[i].At == visible[j].At {
				return visible[i].ID > visible[j].ID
			}
			return visible[i].At > visible[j].At
		})
		// Keep the selected transcript visible after resuming an older chat,
		// even if more recent conversations filled the global history window.
		selected := a.activeConversationID()
		remaining := map[string]int{"chat": 50, "selected": 50, "task": 100, "other": 12}
		jobs := []publicJob{}
		attention := []publicJob{}
		details := map[string]*guildAttentionDetail{}
		noticeJobs := map[string]*GuildJob{}
		for _, j := range visible {
			bucket := j.Kind
			if bucket == "chat" && selected != "" && j.ConversationID == selected {
				bucket = "selected"
			} else if bucket != "chat" && bucket != "task" {
				bucket = "other"
			}
			recovery := ""
			var detail *guildAttentionDetail
			if currentAssignments[j.ID] {
				recovery = t.recoveryStatus(j, a, now)
				detail = t.attentionDetail(p, a, j, recovery, now)
			}
			inHistory := j.live() || remaining[bucket] > 0 || recovery != ""
			// A chat link needs a visible transcript. Task links can open
			// the record even after the job leaves the activity window.
			if j.Kind == "chat" && inHistory || latest[decisionAssignment{j.RecordID, j.AgentID}] == j {
				noticeJobs[j.ID] = j
			}
			if !inHistory && detail == nil {
				continue
			}
			projectID := j.projectID(t)
			projectName, handoff := "", ""
			if projectID != "" {
				if b, err := get[Base](t, "base", projectID); err == nil {
					projectName = b.Name
				}
			}
			if j.HandoffID != "" && t.canEntity(p, "resource", t.raw("resource", j.HandoffID), false) {
				if r, err := get[Resource](t, "resource", j.HandoffID); err == nil {
					handoff = r.Name
				}
			}
			pending := ""
			if j.Pending != nil && !j.reconsidering() {
				pending = j.Pending.Kind
				if pending == "decision" {
					pending = "answer"
				}
			}
			job := publicJob{
				CoordinationHeld: coordinationHeld[j.ID],
				Recovery:         recovery, RecoveryCount: j.RecoveryCount, RecoverAt: j.RecoverAt,
				AutonomyRole: j.AutonomyRole, Superseded: superseded[j.ID], Working: j.confirmedWorking(now), Pickup: j.visiblePickup(),
				Model: j.Model, Effort: j.Effort, ProjectID: projectID, ProjectName: projectName, ProjectCreated: j.ProjectCreated, HandoffName: handoff, WaitingForBackground: j.waitingForConnection(), UpdatedAt: j.UpdatedAt, QueuePosition: positions[j.ID],
				Followup: j.Question != nil && t.isDecisionFollowup(j), TurnRef: j.TurnRef, Activity: j.Activity, Question: j.Question, Interactive: j.Interactive, Pending: pending, ConversationID: j.ConversationID, ID: j.ID, Kind: j.Kind, State: j.State, AgentID: j.AgentID, RecordID: j.RecordID, Input: j.Input, Text: j.Text, At: j.At}
			if j.RepairFrom != "" && t.canEntity(p, "resource", t.raw("resource", j.RepairAgent), false) {
				job.AgentID = j.RepairAgent
				if detail != nil {
					if agent, err := get[Resource](t, "resource", j.RepairAgent); err == nil {
						detail.AgentName = agent.Name
					}
				}
			}
			if inHistory {
				// Show only this task's evidence in the owner's personal history.
				// Keep the shared comment and correction prompt free of QA output.
				if j.Kind == "task" && j.State == "done" && j.AutonomyRole == "qa" && len(j.Verifications) == 1 &&
					p.TokenID == "" && p.TokenScope == "" && p.guildMCP == nil && j.currentGrant(a) {
					v := j.Verifications[0]
					if r, e := get[Record](t, "record", j.RecordID); e == nil && r.Key == v.Key && r.Version == v.Version+1 && !r.Archived && t.closedTask(r) {
						job.Text += "\n\n" + v.Text + "\n" + v.Reference
					}
				}
				if r, _ := t.correctionTarget(p, j, latest); r != nil {
					job.CanCorrect = true
					job.guildAttentionDetail = &guildAttentionDetail{Version: j.Version, RecordVersion: r.Version, Key: r.Key, Title: r.Title}
				}
				remaining[bucket]--
				jobs = append(jobs, job)
			}
			if detail != nil {
				details[j.ID] = detail
				job.guildAttentionDetail = detail
				job.Activity = nil // keep the unbounded inbox free of tool traces
				attention = append(attention, job)
			}
		}
		t.attachBriefs(p, allJobs, latest, details)
		cards, answered := t.decisionInbox(p, allJobs, visible)
		pending, followups := []GuildDecision{}, []GuildDecision{}
		for _, card := range cards {
			if card.Followup {
				followups = append(followups, card)
			} else {
				pending = append(pending, card)
			}
		}
		notices := t.memberNotices(p, noticeJobs, details, pending, now)
		assistant, reports := a.runnerReports(allJobs, now)
		if p.TokenID != "" || p.TokenScope != "" || p.guildMCP != nil {
			assistant.Features, reports = nil, []runnerReport{}
		}
		out = map[string]any{"decisions": pending, "decisionFollowups": followups, "answeredDecisions": answered, "assignmentCounts": assignments, "jobCounts": counts, "threads": a.publicThreads(), "memoryNote": a.MemoryNote, "id": s.TenantID, "userId": p.ID, "owner": p.IsAdmin(), "name": d.Name, "members": members, "limits": s.Store.guild, "setup": d, "assistant": assistant, "pairBackground": a.BackgroundPreference == nil || *a.BackgroundPreference, "profiles": a.Profiles, "jobs": jobs, "notifications": notices, "emailEnabled": a.EmailEnabled, "pushEnabled": len(a.Push) > 0}
		out["runnerReports"] = reports
		out["attention"] = attention
		out["autonomousRunner"] = a.hasAutonomousRunner(now)
		out["lessons"] = t.visibleLessons(p, a, "")
		out["hiringEnabled"], out["hiringVersion"] = a.HiringEnabled, a.HiringVersion
		out["dawnCoordinates"] = t.dawnCoordinates()
		if p.IsAdmin() {
			out["coordinationVersion"] = a.CoordinationVersion
		}
		return nil
	})
	return out, e
}
