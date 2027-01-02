package core

import (
	"crypto/subtle"
	"encoding/json"
	"github.com/cogniloom/dayguild/internal/codex"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"
)

type GuildJob struct {
	UploadTokens         []string            `json:",omitempty"`
	UploadFrom           string              `json:",omitempty"`
	CheckoutDigest       string              `json:",omitempty"`
	CheckoutReceipt      string              `json:",omitempty"`
	BlockerInputs        map[string][]string `json:",omitempty"`
	BlockerHint          string              `json:",omitempty"`
	BlockerReview        bool                `json:",omitempty"`
	CheckoutReview       bool                `json:",omitempty"`
	CheckoutCorrection   bool                `json:",omitempty"`
	CycleFrom            string              `json:",omitempty"`
	CorrectedDigest      string              `json:",omitempty"`
	SuppliedSource       string              `json:",omitempty"`
	LoginTarget          string              `json:",omitempty"`
	LoginPair            string              `json:",omitempty"`
	StatusFor            string              `json:",omitempty"`
	LocalEvidence        string              `json:",omitempty"`
	CoordinationTransfer bool                `json:",omitempty"`
	CoordinationChecks   int                 `json:",omitempty"`
	ReleaseReview        bool                `json:",omitempty"`
	// Preserve this charge with CreatedAt across an explicit retry of the same job ID.
	RepairVersion                        int64               `json:",omitempty"`
	RepairFrom                           string              `json:",omitempty"`
	RepairAgent                          string              `json:",omitempty"`
	RepairCheck                          string              `json:",omitempty"`
	RepairEvidenceOnly                   bool                `json:",omitempty"`
	VerificationInputs                   map[string]string   `json:",omitempty"`
	VerificationDisplay                  map[string]string   `json:",omitempty"`
	InterruptedAdvice                    bool                `json:",omitempty"`
	VerificationOf                       string              `json:",omitempty"`
	Verifications                        []guildVerification `json:",omitempty"`
	Discovery                            *runnerTarget       `json:",omitempty"`
	CorrectionFrom                       string              `json:",omitempty"`
	DelegationVersion                    int64               `json:",omitempty"`
	LessonDigest                         string              `json:",omitempty"`
	Deployment                           *deploymentPlan     `json:",omitempty"`
	CheckAfter                           int64               `json:",omitempty"`
	CheckCount                           int                 `json:",omitempty"`
	BriefTargets                         []attentionComment  `json:"briefTargets,omitempty"`
	Workspace                            *workspaceAffinity  `json:",omitempty"`
	WorkspaceChanged                     bool                `json:",omitempty"`
	Runner                               int                 `json:",omitempty"`
	AgentMCP                             bool                `json:",omitempty"`
	MCPAccessStamp                       string              `json:",omitempty"`
	InstallationID                       string              `json:",omitempty"`
	ChatMCP                              bool                `json:",omitempty"`
	ChatMCPHash                          string              `json:",omitempty"`
	Recovery, RecoveryFrom, RecoveryPair string
	RecoveryCount, RecoveryChecks        int
	RecoverAt                            int64
	StartPending, NoReplay               bool

	CanApprove                       bool                 `json:"canApprove,omitempty"`
	AutonomyEnabled                  bool                 `json:"autonomyEnabled,omitempty"`
	AutonomyRole                     string               `json:"autonomyRole,omitempty"`
	AutonomyFrom                     string               `json:"autonomyFrom,omitempty"`
	RequireReview                    bool                 `json:"requireReview,omitempty"`
	Coordinated                      bool                 `json:"coordinated,omitempty"`
	PriorTurns                       int                  `json:"priorTurns,omitempty"`
	EvidenceFrom                     string               `json:"evidenceFrom,omitempty"`
	EvidenceDigest                   string               `json:"evidenceDigest,omitempty"`
	AwaitEvidence                    bool                 `json:"awaitEvidence,omitempty"`
	Hire                             *GuildHireProposal   `json:"hire,omitempty"`
	HiringVersion                    int64                `json:"hiringVersion,omitempty"`
	RequireReason                    bool                 `json:"requireReason,omitempty"`
	InternalRequest                  string               `json:"internalRequest,omitempty"`
	LastWorkedAt                     string               `json:"lastWorkedAt,omitempty"`
	Pickup                           *guildPickup         `json:"pickup,omitempty"`
	LiveReplies                      []guildDecisionReply `json:"liveReplies,omitempty"`
	Decision                         *guildDecisionReply  `json:"decision,omitempty"`
	DecisionFrom                     string               `json:"decisionFrom,omitempty"`
	HandoffFrom                      string               `json:"handoffFrom,omitempty"`
	HandoffTargets                   []string             `json:"handoffTargets"`
	LastCheckpoint                   string               `json:"lastCheckpoint,omitempty"`
	ProjectCreated                   bool                 `json:"projectCreated,omitempty"`
	ProjectID                        string               `json:"projectId,omitempty"`
	HandoffID                        string               `json:"handoffId,omitempty"`
	WaitingForBackground             bool                 `json:",omitempty"`
	ConversationID, LastAck, TurnRef string
	Operation                        *codex.Operation
	Activity                         *codex.Activity
	Question                         *codex.Question
	Pending                          *codex.Control
	Interactive                      bool
	MemoryGeneration                 string
	Meta
	Owner                                                       string
	Kind                                                        string `json:"kind"`
	State                                                       string `json:"state"`
	AgentID                                                     string `json:"agentId"`
	RecordID                                                    string `json:"recordId"`
	Input                                                       string `json:"input"`
	Text                                                        string `json:"text"`
	At                                                          string `json:"at"`
	ThreadID, TurnID, Model, Effort, Lease, TokenID, TokenScope string
	Until, Deadline, SourceVersion                              int64
	Trail                                                       []string
	Turns                                                       int
}
type GuildAction struct {
	LoginTarget                                                             *string
	Delegated                                                               *bool
	DelegationVersion                                                       int64
	Targets                                                                 []attentionComment
	Version, RecordVersion                                                  int64
	AddRunner                                                               bool
	ConversationID                                                          *string
	PairBackground                                                          *bool
	ID, Action, Mode, APIKey, Text, Model, Effort, ResourceID, Instructions string
	Background, AutoClose                                                   bool
}

// Show the same order in Dawn that the worker uses when leasing a job.
func guildQueueLess(a, b *GuildJob) bool {
	if (a.workerKind() == "task") != (b.workerKind() == "task") {
		return a.workerKind() != "task"
	}
	if a.At == b.At {
		return a.ID < b.ID
	}
	return a.At < b.At
}

func newGuildJob(owner, kind string) *GuildJob {
	return &GuildJob{Owner: owner, Kind: kind, AgentID: "dawn", State: "queued", At: Now()}
}

// These jobs only update the member feed. A private edit should not
// invalidate other members' workspace views. The queue wake is independent.
func (j *GuildJob) privateFeed() bool {
	return j.Kind == "thread" || j.Kind == "chat" || j.Kind == "brief" || j.Kind == "discover" || j.StatusFor != ""
}
func (j *GuildJob) live() bool {
	return j.State == "running" || j.State == "queued" || j.State == "review"
}

// Project creation receipts carry a project ID. Assignments (including
// older runs) derive their scope from the current shared record.
func (j *GuildJob) projectID(t *Tx) string {
	if j.RecordID != "" {
		if r, err := get[struct{ BaseID string }](t.unrestricted(), "record", j.RecordID); err == nil {
			return r.BaseID
		}
	}
	return j.ProjectID
}

func (j *GuildJob) paused(t *Tx) bool {
	return projectPaused(t, j.projectID(t))
}

func (j *GuildJob) visibleTo(t *Tx, p Principal) bool {
	if j.Owner != p.ID || j.RecordID != "" && (!t.canRecord(p, j.RecordID, false) || t.hasFieldRestrictions(p)) {
		return false
	}
	return j.ProjectID == "" || !projectPaused(t, j.ProjectID) && t.canEntity(p, "base", t.raw("base", j.ProjectID), false)
}

// A pause must revoke a running lease in the same commit, even if resume
// happens before the next heartbeat. Keep queued work and reviews intact.
func (t *Tx) pauseGuildJobs() error {
	for _, j := range all[GuildJob](t, guildRun) {
		if j.State != "running" || !j.paused(t) {
			continue
		}
		message := "Project paused during this run. Check progress before retrying."
		if j.Pending != nil {
			message += " Delivery of your last input is unconfirmed."
			j.saveUnconfirmedAnswer()
			j.Pending = nil
		}
		if err := j.finish(t, "uncertain", message); err != nil {
			return err
		}
	}
	return nil
}

// A worker can hold a lease while waiting for input. Only count work in a
// current task or chat turn, never a maintenance operation or an expired lease.
func (j *GuildJob) activelyWorking(now int64) bool {
	return (j.Kind == "task" || j.Kind == "chat") && j.State == "running" &&
		j.Lease != "" && j.Until > now && j.Deadline > now && j.Question == nil &&
		(j.Pending == nil || j.Pending.Kind == "steer")
}

func (j *GuildJob) finish(t *Tx, state, msg string) error {
	// Losing an executing release lease cannot prove that the external
	// effect stopped. Never let a cancellation become retryable evidence.
	if j.AutonomyRole == "release" && j.State == "running" && (state == "blocked" || state == "failed" || state == "cancelled") {
		state = "uncertain"
	}
	j.clearLive()
	j.State = state
	j.HandoffTargets = nil
	j.LastCheckpoint = ""
	j.Lease = ""
	j.Until = 0
	j.Text = msg
	if e := t.put(guildRun, j); e != nil {
		return e
	}
	if (j.safeFailure() || j.Recovery == recoveryCheck) && t.recoveryRecord(j, t.personal(j.Owner)) != nil {
		return nil
	}
	if j.Kind == "task" && j.State == "blocked" {
		if t.isDecisionFollowup(j) {
			return nil
		}
		if j.Hire != nil {
			return j.notice(t, "Decision needed", "Open Decisions to review a proposed virtual agent.", "")
		}
		if r, e := get[Record](t, "record", j.RecordID); e == nil && decisionForRecord(j, r) != nil {
			return j.notice(t, "Decision needed", "Open Decisions to reply to your agent.", "")
		}
		return nil
	}
	// Chat replies are already in the conversation. The final task gets
	// one quiet receipt, with no intermediate handoff or submission alerts.
	if j.Kind == "task" && (state == "done" || state == "review") ||
		(j.Kind == "task" || j.Kind == "chat") && (state == "failed" || state == "uncertain") {
		return j.notice(t, "Dayguild · "+state, "Open Dayguild to view the result.", "")
	}
	return nil
}
func (a *GuildPrivate) resolve(agent, model, effort string) (string, string, string, error) {
	profile, _ := a.profile(agent)
	if model == "" {
		model = profile.Model
	}
	if effort == "" {
		effort = profile.Effort
	}
	if model == "" {
		model = a.Config.Model
	}
	if effort == "" {
		effort = a.Config.Effort
	}
	for _, m := range a.Config.Models {
		if (model == "" && m.IsDefault) || model == m.ID {
			if effort == "" {
				effort = m.DefaultEffort
			}
			if hasString(m.Efforts, effort) {
				return m.ID, effort, profile.Instructions, nil
			}
		}
	}
	if model == "" && effort == "" {
		return "", "", profile.Instructions, nil
	}
	return "", "", "", Bad("Refresh your account and select an available model and reasoning level.")
}

func (s *Service) GuildAction(p Principal, operation string, b GuildAction) (string, error) {
	var returned string
	e := s.Store.Write(p, func(t *Tx) error {
		a := t.personal(p.ID)
		if operation == "job" && (b.Action == "correct" || b.Action == "forget") {
			return t.correctWork(p, a, b)
		}
		if operation == "job" && b.Action == "prepare" {
			var err error
			returned, err = t.queueBrief(p, a, b.Targets)
			return err
		}
		if operation == "connect" || operation == "pair" && b.AddRunner {
			if b.Mode != "byos" || b.APIKey != "" || a.Config.Paired && a.Config.Mode != "byos" {
				return Conflict()
			}
			operation = "pair"
			if a.Config.Paired {
				// Append before the replacement path can cancel work or reset threads.
				if len(a.Runners) >= 32 {
					return &Problem{429, "Personal runner limit reached."}
				}
				if len(a.Runners) == 0 {
					a.prepareRunnerInfo(all[GuildJob](t, guildRun))
					// Before the second credential every installation belonged to the first.
					for i := range a.Hosts {
						a.Hosts[i].Pairing = 1
					}
					a.Runners = []personalRunner{{Hash: a.WorkerHash, Seen: a.Seen, Connected: a.Config.Connected, Autonomy: a.Config.Autonomy, Recovery: a.Config.Recovery}}
					a.Config.Autonomy, a.Config.Recovery, a.Config.Parallelism = false, "", 0
				}
				returned = "worker." + s.TenantID + "." + p.ID + "." + Secret()
				login := newGuildJob(p.ID, "login")
				login.Runner = len(a.Runners)
				a.Runners = append(a.Runners, personalRunner{Hash: HashToken(returned)})
				if err := t.put(guildRun, login); err != nil {
					return err
				}
				return t.put(guildPrivate, a)
			}
		}
		// An opt-in may atomically assign pending hires. Validate the
		// shared changes before staging private expired-lease receipts.
		if operation == "config" {
			if b.Background && !a.Config.Connected {
				return Bad("Connect Codex first.")
			}
			a.Config.Model = b.Model
			a.Config.Effort = b.Effort
			if _, _, _, e := a.resolve("", b.Model, b.Effort); e != nil {
				return e
			}
			a.BackgroundPreference = &b.Background
			a.Config.Background = b.Background
			if err := t.saveDelegation(p, a, b); err != nil {
				return err
			}
			a.Config.AutoClose = b.AutoClose && !a.Config.Delegated
		}
		now := time.Now().Unix()
		live := 0
		statusPending, threadPending := false, false
		for _, j := range all[GuildJob](t, guildRun) {
			if j.Owner != p.ID || !j.live() || j.State == "review" {
				continue
			}
			// Private checks share the chat scratch space. Yield to a direct
			// member message without cancelling a requested brief or any task.
			// If chat validation fails the transaction rolls this back too.
			if operation == "chat" && p.TokenID == "" && p.TokenScope == "" && p.guildMCP == nil && j.automaticBrief() && j.LocalEvidence == "" && j.CheckoutDigest == "" {
				if e := j.finish(t, "cancelled", "Dawn stopped this check to answer your message."); e != nil {
					return e
				}
				continue
			}
			if operation == "config" && j.automaticBrief() && !j.briefGrant(a) {
				if e := j.finish(t, "cancelled", "Delegation changed."); e != nil {
					return e
				}
				continue
			}
			if operation == "config" && j.releaseStage() && !j.currentGrant(a) {
				if e := j.finish(t, "blocked", delegationEnded); e != nil {
					return e
				}
				continue
			}
			if j.State == "running" && j.Until <= now {
				if e := j.expireLease(t, "Worker stopped responding. Verify the last result before retrying."); e != nil {
					return e
				}
				continue
			}
			threadPending = threadPending || j.Kind == "thread"
			if operation == "pair" || operation == "control" && (b.Action == "disconnect" || b.Action == "unpair") {
				if e := j.finish(t, "cancelled", "Worker disconnected."); e != nil {
					return e
				}
			} else if j.Discovery == nil && (operation != "chat" || j.Kind == "chat") && !j.paused(t) {
				live++
				statusPending = statusPending || j.Kind == "status"
			}
		}
		enqueue := func(kind string) error {
			// A full account window without a reset timestamp needs a status
			// refresh even if waiting assignments fill the normal queue.
			if live >= 32 && !(kind == "status" && !statusPending && a.usageWindowFull(now)) {
				return &Problem{429, "Personal worker queue is busy. Please wait."}
			}
			j := newGuildJob(p.ID, kind)
			if kind == "chat" || kind == "discover" {
				j.TokenID, j.TokenScope = p.TokenID, p.TokenScope
			}
			t.silent = j.privateFeed()
			if kind == "chat" {
				j.ID = ID()
				returned = j.ID
				j.Input = b.Text
				j.Model = b.Model
				j.Effort = b.Effort
				if threadPending {
					return pendingChatChange()
				}
				if err := t.bindChat(a, j, b.ConversationID); err != nil {
					return err
				}
			}
			return t.put(guildRun, j)
		}
		reset := func() {
			if a.BackgroundPreference == nil && a.Config.Paired {
				previous := a.Config.Background
				a.BackgroundPreference = &previous
			}
			generation := a.Config.DelegationVersion
			if a.Config.Delegated {
				generation++
			}
			a.Config = GuildConfig{Models: []GuildModel{}, DelegationVersion: generation}
			a.WorkerHash = ""
			a.Runners = nil
			a.RunnerInfo = nil
			a.Hosts = nil
			a.Workspaces = nil
			a.APIKey = ""
			a.resetConversations()
			a.Seen = 0
			a.DeviceUntil = 0
		}
		switch operation {
		case "pair":
			if (b.Mode != "byos" && b.Mode != "byok") || b.Mode == "byos" && b.APIKey != "" || b.Mode == "byok" && (!text(b.APIKey, 1024) || len(b.APIKey) < 16) {
				return Bad("Choose a personal subscription or enter your own API key.")
			}
			reset()
			returned = "worker." + s.TenantID + "." + p.ID + "." + Secret()
			a.WorkerHash = HashToken(returned)
			a.APIKey = b.APIKey
			a.Config.Mode = b.Mode
			a.Config.Paired = true
			if b.PairBackground != nil {
				a.BackgroundPreference = b.PairBackground
			} else if a.BackgroundPreference == nil {
				// Only an explicit preference enables background work on a new pairing.
				a.BackgroundPreference = new(bool)
			}
			if e := enqueue("login"); e != nil {
				return e
			}
		case "control":
			if !a.Config.Paired {
				return Bad("Pair a personal worker first.")
			}
			if b.LoginTarget != nil {
				if b.Action != "login" {
					return Bad("Choose a runner for sign-in only.")
				}
				if live >= 32 {
					return &Problem{429, "Personal worker queue is busy. Please wait."}
				}
				return t.queueRunnerLogin(p, a, *b.LoginTarget, now)
			}
			switch b.Action {
			case "unpair":
				reset()
			case "status", "login", "disconnect", "discover":
				if b.Action == "discover" && !a.Config.Connected {
					return Bad("Connect Codex first.")
				}
				if b.Action == "discover" && a.Config.Mode == "byos" {
					if err := t.requestRunnerDiscovery(p, a, now); err != nil {
						return err
					}
					break
				}
				if b.Action == "disconnect" {
					a.Config.Connected = false
					a.revokeDelegation()
					a.Workspaces = nil
					a.Config.LiveSupported = false
					a.Config.Features = nil
					for i := range a.RunnerInfo {
						a.RunnerInfo[i].clearTools()
					}
					a.Config.RateLimits = nil
					a.Config.Background = false
					a.Config.Device = nil
					a.resetConversations()
					a.APIKey = ""
				}
				if b.Action == "login" && a.Config.Mode == "byok" && a.APIKey == "" {
					return Bad("Pair your key again.")
				}
				if len(a.Runners) > 0 {
					if live+len(a.Runners) > 32 {
						return &Problem{429, "Personal worker queue is busy. Please wait."}
					}
					for i := range a.Runners {
						if b.Action == "login" && a.Runners[i].Connected {
							continue
						}
						if b.Action == "disconnect" {
							a.Runners[i].Connected = false
						}
						j := newGuildJob(p.ID, b.Action)
						j.Runner = i
						if err := t.put(guildRun, j); err != nil {
							return err
						}
					}
					break
				}
				if e := enqueue(b.Action); e != nil {
					return e
				}
			default:
				return Bad("Unknown worker action.")
			}
		case "config":
			if !b.Background {
				for _, j := range all[GuildJob](t, guildRun) {
					if j.Owner == p.ID && j.Kind == "task" && j.live() && j.State != "review" {
						if e := j.finish(t, "cancelled", "Background access was revoked."); e != nil {
							return e
						}
					}
				}
			}
		case "profile":
			if _, e := t.profileResource(p, b.ResourceID); e != nil {
				return e
			}
			if e := a.saveProfile(GuildProfile{b.ResourceID, b.Instructions, b.Model, b.Effort}); e != nil {
				return e
			}
			if b.ResourceID == "dawn" {
				a.resetConversations()
			}
		case "chat":
			if !a.Config.Connected || !text(b.Text, 16000) {
				return Bad("Connect Codex for conversation, or create a project directly with “Create a project called Atlas”.")
			}
			if _, _, _, e := a.resolve("dawn", b.Model, b.Effort); e != nil {
				return e
			}
			return enqueue("chat")
		case "job":
			var j *GuildJob
			var e error
			if b.Version != 0 || b.RecordVersion != 0 {
				j, e = t.attentionTarget(p, b.ID, b.Version, b.RecordVersion)
				if e != nil {
					return e
				}
			} else {
				j, e = get[GuildJob](t, guildRun, b.ID)
				if e != nil || j.Owner != p.ID || j.paused(t) {
					return Missing()
				}
			}
			switch b.Action {
			case "cancel":
				if !j.live() {
					if j.safeFailure() || j.needsReceipt(time.Now().Unix()) || j.Recovery == codex.ReceiptUnknown {
						current := decisionCandidates(all[GuildJob](t, guildRun))[decisionAssignment{j.RecordID, j.AgentID}]
						if current == nil || current.ID != j.ID || !j.visibleTo(t, p) {
							return Conflict()
						}
						j.Recovery = "stopped"
						j.NoReplay = true
						j.RecoverAt = 0
						return t.put(guildRun, j)
					}
					return Conflict()
				}
				return j.finish(t, "cancelled", "Cancelled by owner.")
			case "approve":
				if j.State != "review" || j.Kind != "task" {
					return Conflict()
				}
				return j.apply(t, p, "complete", "", j.Text, true)
			case "retry":
				if j.State != "blocked" && j.State != "failed" && j.State != "cancelled" && j.State != "uncertain" {
					return Conflict()
				}
				if j.Hire != nil {
					if t.pendingDecision(p, j) != nil || j.Decision != nil {
						return Conflict()
					}
					j.Hire = nil
				}
				if j.Kind == "chat" {
					if threadPending {
						return pendingChatChange()
					}
					if j.ConversationID != a.activeConversationID() || j.MemoryGeneration != a.MemoryGeneration {
						return changedChat()
					}
				}
				if j.Kind != "task" && j.Kind != "chat" {
					return Bad("Use reconnect for account operations.")
				}
				if !a.Config.Connected || j.Kind == "task" && !a.Config.Background {
					return Bad("Enable your own connection and background grant first.")
				}
				if j.RecordID != "" {
					r, e := get[Record](t, "record", j.RecordID)
					if e != nil || !t.canRecord(p, r.ID, true) || t.closedTask(r) || !hasString(r.Assignees, j.AgentID) {
						return Conflict()
					}
					current := decisionCandidates(all[GuildJob](t, guildRun))[decisionAssignment{j.RecordID, j.AgentID}]
					if current == nil || current.ID != j.ID {
						return Conflict()
					}
					if j.AgentID == "dawn" && r.Kind != "decision" && t.dawnCoordinates() {
						return Bad(dawnAssignmentMessage)
					}
					if e := t.disableIdleOnRetry(r.ID); e != nil {
						return e
					}
					if j.AutonomyRole != "" {
						// Explicit retries return to the assignee on a fresh context.
						j.AutonomyRole, j.AutonomyFrom = "", ""
						j.Coordinated = false
					}
					j.refreshAssignment(r)
					j.TokenID, j.TokenScope = p.TokenID, p.TokenScope
				} else if j.TokenID == "" && j.TokenScope == "" {
					j.TokenID, j.TokenScope = p.TokenID, p.TokenScope
				}
				j.clearLive()
				j.Recovery, j.RecoveryFrom, j.RecoveryPair = "", "", ""
				j.RecoveryCount, j.RecoveryChecks, j.RecoverAt = 0, 0, 0
				j.NoReplay, j.StartPending = false, false
				j.DelegationVersion, j.Deployment, j.CheckAfter, j.CheckCount = 0, nil, 0, 0
				j.CorrectionFrom = ""
				j.RepairFrom, j.RepairAgent, j.RepairCheck = "", "", ""
				j.RepairEvidenceOnly = false
				j.CoordinationTransfer, j.CoordinationChecks, j.SuppliedSource = false, 0, ""
				j.UploadFrom, j.UploadTokens = "", nil
				j.Activity = nil
				j.State = "queued"
				j.WaitingForBackground = false
				j.WorkspaceChanged = false
				j.Workspace = nil
				j.AwaitEvidence, j.EvidenceFrom, j.EvidenceDigest = false, "", ""
				j.Text = ""
				j.PriorTurns, j.Turns = 0, 0
				j.InternalRequest = ""
				j.LastCheckpoint = ""
				j.HandoffTargets = nil
				j.At = Now()
				j.Model = b.Model
				j.Effort = b.Effort
				j.ThreadID = ""
				j.TurnID = ""
				return t.put(guildRun, j)
			default:
				return Bad("Unknown run action.")
			}
		default:
			return Missing()
		}
		return t.put(guildPrivate, a)
	})
	return returned, e
}

func (j *GuildJob) actor(t *Tx) (Principal, error) {
	u, e := get[User](t, "user", j.Owner)
	if e != nil || !activeUser(u) {
		return Principal{}, Forbidden()
	}
	p := principal(u)
	p.TokenID = j.TokenID
	p.TokenScope = j.TokenScope
	if e = t.validatePrincipal(p); e != nil {
		return Principal{}, e
	}
	if j.Kind == "task" {
		r, e := get[Record](t, "record", j.RecordID)
		if e != nil || !t.canRecord(p, j.RecordID, true) || t.hasFieldRestrictions(p) || r.Version != j.SourceVersion || !hasString(r.Assignees, j.AgentID) || t.closedTask(r) {
			return Principal{}, Conflict()
		}
		if j.RepairCheck != "" && (j.State == "running" || j.State == "queued") {
			repair := j
			if j.RepairFrom == "" {
				repair = t.autonomySource(j)
				if j.AutonomyRole != "qa" || repair == nil || repair.RepairFrom == "" || repair.RepairCheck != j.RepairCheck || repair.SuppliedSource != j.SuppliedSource ||
					repair.Runner != j.Runner || repair.InstallationID != j.InstallationID || !j.delegated(t.personal(p.ID)) {
					return Principal{}, Conflict()
				}
			}
			if src, finding := t.repairContext(p, repair, r); src == nil || finding == "" {
				return Principal{}, Conflict()
			}
		}
		if j.AutonomyRole != "" && j.State != "review" && (t.autonomySource(j) == nil || t.personal(j.Owner).MemoryGeneration != j.MemoryGeneration || j.AutonomyRole == "dawn" && !t.canCoordinate(p)) {
			return Principal{}, Conflict()
		}
		a, e := get[Resource](t, "resource", j.AgentID)
		if e != nil || a.Archived || a.Kind != "agent" || !t.canEntity(p, "resource", mustJSON(a), false) {
			return Principal{}, Forbidden()
		}
	}
	return p, nil
}
func (t *Tx) worker(id, token string) (*GuildPrivate, error) {
	a := t.personal(id)
	u, _ := get[User](t, "user", id)
	if !activeUser(u) || !a.Config.Paired {
		return nil, Forbidden()
	}
	hash := []byte(HashToken(token))
	for i, r := range a.Runners {
		if subtle.ConstantTimeCompare([]byte(r.Hash), hash) == 1 {
			a.runner = i
			return a, nil
		}
	}
	if subtle.ConstantTimeCompare([]byte(a.WorkerHash), hash) != 1 {
		return nil, Forbidden()
	}
	return a, nil
}

// Evaluate local execution grants against the runner that owns this lease.
// The member-wide summary is for display only.
func (a *GuildPrivate) runnerAutonomy(slot int) bool {
	if len(a.Runners) == 0 {
		return slot == 0 && a.Config.Autonomy
	}
	return slot >= 0 && slot < len(a.Runners) && a.Runners[slot].Autonomy
}
func (a *GuildPrivate) runnerRecovery(slot int) string {
	if len(a.Runners) == 0 {
		return a.Config.Recovery
	}
	if slot < 0 || slot >= len(a.Runners) {
		return ""
	}
	return a.Runners[slot].Recovery
}

func (a *GuildPrivate) acceptsJob(j *GuildJob) bool {
	if j.Kind == "discover" && a.Config.Mode == "byos" {
		return j.Runner == a.runner && j.Discovery != nil && a.workspaceConnected(a.runner)
	}
	switch j.Kind {
	case "login", "status", "disconnect":
		return j.Runner == a.runner
	}
	if len(a.Runners) > 0 && !a.Runners[a.runner].Connected {
		return false
	}
	if c := a.conversation(j.ConversationID); c != nil && c.RunnerID != "" {
		return c.Runner == a.runner
	}
	return j.ThreadID == "" || j.Runner == a.runner
}

func (a *GuildPrivate) usageWindowFull(now int64) bool {
	var limits codex.Limits
	if json.Unmarshal(a.Config.RateLimits, &limits) == nil {
		for _, window := range []*codex.Window{limits.Primary, limits.Secondary} {
			if window != nil && window.UsedPercent >= 100 && (window.ResetsAt == nil || *window.ResetsAt > now) {
				return true
			}
		}
	}
	return false
}

func (s *Service) GuildClaim(id, token, mode string) (map[string]any, error) {
	return s.GuildClaimWithOptions(id, token, mode, GuildClaimOptions{})
}

// Only an upgraded personal worker may advertise local execution limits.
// Neither the task body nor a browser account preference sets this grant.
type GuildClaimOptions struct {
	CheckoutProofs     string
	CheckoutCorrection bool
	CodexVersion       string
	Isolation          bool
	Workspaces         bool
	Installation       GuildInstallation
	// A legacy runner can only expose project_status in an unscoped chat.
	// Both tool protocols are independent of personal execution.
	AgentMCP    bool
	ChatMCP     bool
	Recovery    string
	Parallelism int
	Autonomy    bool
}

func (s *Service) GuildClaimWithOptions(id, token, mode string, options GuildClaimOptions) (map[string]any, error) {
	if mode != "byos" || options.Parallelism < 1 || options.Parallelism > codex.MaxParallelism {
		options.Parallelism, options.Autonomy = 0, false
	}
	if mode != "byos" {
		options.Installation = GuildInstallation{}
	}
	if !options.Autonomy || (options.Recovery != "ready" && options.Recovery != "unavailable") {
		options.Recovery = ""
	}
	limit := max(options.Parallelism, 1)
	var reply map[string]any
	e := s.Store.Write(Principal{}, func(t *Tx) error {
		a, e := t.worker(id, token)
		if e != nil || a.Config.Mode != mode {
			return Forbidden()
		}
		now := time.Now().Unix()
		observed, e := a.observeHost(options.Installation, now)
		if e != nil {
			return e
		}
		jobs := all[GuildJob](t, guildRun)
		if mode == "byos" && a.observeRunner(options, jobs) {
			observed = true
		}
		if len(a.Runners) > 0 {
			r := &a.Runners[a.runner]
			if r.Autonomy != options.Autonomy || r.Recovery != options.Recovery {
				r.Autonomy, r.Recovery = options.Autonomy, options.Recovery
				observed = true
			}
		} else if a.Config.Parallelism != options.Parallelism || a.Config.Autonomy != options.Autonomy || a.Config.Recovery != options.Recovery {
			a.Config.Recovery = options.Recovery
			a.Config.Parallelism = options.Parallelism
			a.Config.Autonomy = options.Autonomy
			observed = true
		}
		if observed || now-a.Seen >= 15 {
			a.Seen = now
			t.silent = true
			if e = t.put(guildPrivate, a); e != nil {
				return e
			}
		}
		queue := []*GuildJob{}
		localRunning := 0
		var localDeadline int64
		var pendingLink *workspaceCatalog
		var running []codex.Job
		discoveryOnly := options.Recovery == "unavailable"
		for _, j := range jobs {
			if j.Owner != id {
				continue
			}
			if j.LoginTarget != "" && j.State == "queued" && (j.Deadline <= now || j.LoginTarget != a.runnerLoginTarget(j.Runner)) {
				if err := j.finish(t, "cancelled", "Sign-in expired or the runner changed. Choose the runner again."); err != nil {
					return err
				}
				continue
			}
			if mode == "byos" && j.Kind == "discover" && j.live() {
				if !a.currentDiscovery(j, now) {
					if err := j.finish(t, "cancelled", "Discovery request expired or runner changed."); err != nil {
						return err
					}
					continue
				}
				if j.Runner != a.runner {
					continue
				}
			}
			if j.State == "running" {
				if j.Until > now && j.Deadline > now {
					if j.Runner == a.runner {
						localRunning++
						if j.InstallationID == options.Installation.ID {
							localDeadline = max(localDeadline, j.Deadline)
						}
					}
					running = append(running, j.concurrencyJob(t, j.Workspace))
					if localRunning >= limit {
						return nil
					}
					if j.workerKind() != "task" && j.workerKind() != "chat" {
						if j.Runner == a.runner {
							return nil
						}
						// Account operations remain serialized. They do
						// not touch a different pairing's local discovery.
						discoveryOnly = true
					}
					continue
				}
				if e = j.expireLease(t, "Heartbeat lost. Confirm existing work before retrying."); e != nil {
					return e
				}
			}
			if j.LocalEvidence != "" && (j.Runner != a.runner || j.InstallationID != options.Installation.ID || !options.Autonomy || options.Parallelism < 1 || options.Recovery != "ready" || !options.AgentMCP || a.usageWindowFull(now)) {
				continue
			}
			if j.RepairCheck != "" && (j.Runner != a.runner || j.InstallationID != options.Installation.ID || !options.Autonomy || options.Recovery != "ready" || !options.AgentMCP) {
				continue
			}
			if j.State == "queued" && j.CheckAfter <= now && a.acceptsJob(j) && (j.AutonomyRole == "" || options.Autonomy) && !j.paused(t) && !j.heldDawnAssignment(t) &&
				(j.RecoveryFrom == "" || options.Recovery == "ready") {
				if _, ok, pending := a.workspaceRoute(t, j, options, now); ok {
					queue = append(queue, j)
				} else if pending != nil && pendingLink == nil {
					if _, err := j.actor(t); err == nil {
						pendingLink = pending
					}
				}
			}
		}
		if discoveryOnly {
			// Local recovery problems block execution but not read-only
			// discovery. Never let a task through this exception.
			selected := queue[:0]
			for _, j := range queue {
				if j.Discovery != nil {
					selected = append(selected, j)
				}
			}
			queue = selected
		}
		full := a.usageWindowFull(now)
		draining := false
		if !discoveryOnly && pendingLink != nil && a.Config.Background && !full {
			draining, e = a.drainForWorkspace(t, pendingLink, now, localDeadline)
			if e != nil {
				return e
			}
		}
		canOverlap := func(j *GuildJob, workspace *workspaceAffinity) bool {
			if len(running) == 0 {
				return true
			}
			candidate := j.concurrencyJob(t, workspace)
			if j.Kind == "chat" {
				candidate.ThreadID = a.ChatThread
			}
			for _, active := range running {
				if !candidate.CanOverlap(active) {
					return false
				}
			}
			return true
		}
		var receipts []codex.ReceiptCheck
		if !discoveryOnly && (len(a.Runners) == 0 || a.Runners[a.runner].Connected) && a.Config.Connected && a.Config.Background && !full {
			// A conflict with an existing lease leaves this slot free for
			// another project. Account and thread operations still take
			// priority and drain running work before any new task starts.
			available := func(j *GuildJob) bool {
				if j.workerKind() != "task" && j.workerKind() != "chat" {
					return true
				}
				workspace, ok, _ := a.workspaceRoute(t, j, options, now)
				return ok && canOverlap(j, workspace)
			}
			if !draining && !slices.ContainsFunc(queue, available) {
				queue, e = t.recoverAssignments(id, jobs, options.Autonomy)
			}
			if e == nil && options.Recovery == "ready" {
				next, checks := t.recoverRuntime(a, jobs, now)
				if next != nil {
					queue = append(queue, next)
				} else if len(checks) > 0 {
					receipts = checks
				}
			}
			if e == nil && !draining && len(receipts) == 0 && options.Autonomy && !slices.ContainsFunc(queue, available) {
				queue, e = t.recoverAutonomy(id, jobs, now)
			}
			if e != nil {
				return e
			}
		}
		if mode == "byos" && len(queue) == 0 && len(receipts) == 0 && localRunning == 0 &&
			a.workspaceConnected(a.runner) && a.RunnerInfo[a.runner].Refresh {
			// An automatic refresh consumes its one attempt on the first
			// idle claim, even when discovery fails or the lease expires.
			a.RunnerInfo[a.runner].Refresh = false
			if err := t.put(guildPrivate, a); err != nil {
				return err
			}
			queue = append(queue, a.discoveryJob(a.runner))
		}
		if !discoveryOnly && !draining && len(queue) == 0 && len(receipts) == 0 && len(running) == 0 {
			if check := a.idlePairingStatus(jobs, options); check != nil {
				queue = append(queue, check)
			} else if j := t.idleBrief(a, jobs, options, now); j != nil {
				if j.CheckoutReview || j.CheckoutCorrection || j.BlockerReview {
					actor, err := j.actor(t)
					if err != nil {
						return err
					}
					if err := t.preserveVerificationSiblings(actor, j, jobs, decisionCandidates(jobs)); err != nil {
						return err
					}
				}
				queue = append(queue, j)
			} else if next, err := t.idleRepair(a, jobs, options, now); err != nil {
				return err
			} else if next != nil {
				queue = append(queue, next)
			} else if scan := t.idleBlockerScan(a, jobs, options, now); scan != nil {
				queue = append(queue, scan)
			}
		}
		sort.Slice(queue, func(i, j int) bool { return guildQueueLess(queue[i], queue[j]) })
		// Avoid a full long poll after each stale entry. Bound the amount of
		// work under the store lock and issue at most one lease per claim.
		checked := 0
		for _, j := range queue {
			if checked >= claimBatchLimit {
				break
			}
			if draining && j.workerKind() == "task" {
				continue
			}
			workspace, ok, _ := a.workspaceRoute(t, j, options, now)
			if !ok {
				continue
			}
			// A different computer can sign in without waiting for a long
			// turn. Control jobs remain serialized for the shared device code.
			if len(running) > 0 && !((j.Kind == "login" || j.Discovery != nil) && localRunning == 0) {
				if j.workerKind() != "task" && j.workerKind() != "chat" {
					// Drain running work before changing accounts or threads.
					return nil
				}
				if !canOverlap(j, workspace) {
					continue
				}
			}
			checked++
			// A reconnect can add jobs to the queue after the first scan.
			if t.idleTransferPending(j, time.Now()) {
				continue
			}
			if j.RecoveryFrom != "" && j.Turns == 0 {
				j.At = Now()
			}
			p, e := j.actor(t)
			var block string
			switch {
			case e != nil:
				block = "Assignment, permissions or task version changed. Review before retrying."
			case j.CorrectionFrom != "" && !t.correctionAvailable(p, a, j):
				block = "Correction withdrawn or changed. Check the original result before starting new work."
			case j.releaseStage() && !j.currentGrant(a):
				block = delegationEnded
			case j.Kind == "task" && j.PriorTurns+j.Turns >= 8:
				block = "Turn limit reached. Inspect the work before continuing."
			case j.Kind == "task" && (!a.Config.Background || !a.Config.Connected) || j.workerKind() == "chat" && !a.Config.Connected:
				block = "An authorized connection is required."
				if j.Kind == "task" && j.Turns == 0 {
					j.WaitingForBackground = true
					block = waitingForBackground
				}
			case j.Kind == "chat" && j.ConversationID != "" && (j.ConversationID != a.activeConversationID() || j.MemoryGeneration != a.MemoryGeneration):
				block = "This conversation changed before the message was sent. Open a chat to send it again."
			case j.Kind == "thread":
				conv := a.conversation(j.ConversationID)
				if mode != "byos" || !a.Config.Connected || conv == nil || j.Operation == nil || j.MemoryGeneration != a.MemoryGeneration {
					block = "Conversation no longer available."
				} else {
					j.ThreadID = conv.RunnerID
				}
			case full && j.Kind == "task" && j.Turns == 0:
				// All remaining entries are tasks for this member. Leave first
				// turns intact until reset or a status refresh reports capacity.
				return nil
			case full && (j.Kind == "task" || j.workerKind() == "chat"):
				block = usageWindowBlock
			}
			if block != "" {
				if err := j.finish(t, "blocked", block); err != nil {
					return err
				}
				continue
			}
			prompt, instructions, projectID := j.Input, "", ""
			var reviewTargets []codex.ReviewTarget
			// Bind capabilities once for every inference turn, including
			// one-shot chat projections. Prompt type never removes tools.
			if j.workerKind() == "task" || j.workerKind() == "chat" {
				j.AgentMCP = options.AgentMCP && j.CheckoutDigest == ""
				j.ChatMCP = !j.AgentMCP && options.ChatMCP && j.workerKind() == "chat" && j.AgentID == "dawn" && j.TokenID == "" && j.TokenScope == ""
			}
			if j.Kind == "brief" {
				instructions = briefInstructions
				if len(j.BlockerInputs) != 0 {
					instructions = blockerScanInstructions + scopeReviewInstructions
				} else if j.VerificationOf != "" {
					instructions = verificationInstructions + scopeReviewInstructions
					if j.InterruptedAdvice {
						instructions = interruptedAdviceInstructions
					} else if j.LocalEvidence != "" {
						instructions = localReviewInstructions + scopeReviewInstructions
					} else if j.CheckoutCorrection {
						instructions = checkoutCorrectionInstructions + scopeReviewInstructions
					} else if j.CheckoutDigest != "" {
						instructions = checkoutInstructions + scopeReviewInstructions
						if j.CycleFrom != "" {
							instructions += correctedReviewInstructions
						}
						if j.CheckoutReceipt != "" {
							instructions += "\nCheck newManifestSHA256 under .dayguild-evidence/<key>/<newManifestSHA256>/. For this new packet, the sha256 entries are relative to that directory. Require checkoutSHA256 to equal correctedCheckoutSHA256. Verify every file and judge the evidence independently. A packet alone cannot show completion."
						}
					} else if j.CheckoutReview {
						instructions += uploadInstructions
					} else if j.EvidenceFrom != "" {
						instructions += t.checkRunHints(j)
					}
				} else if j.automaticBrief() {
					instructions += projectBriefInstructions
				}
				projectID = j.ProjectID
				j.MemoryGeneration = a.MemoryGeneration
				if j.AgentMCP {
					instructions += "\n" + j.agentInstructions(p)
				} else if j.ChatMCP {
					instructions += "\n" + chatLookupInstructions
				}
				prompt = t.currentBrief(p, j, decisionCandidates(jobs))
				needsResults := j.workerKind() == "chat" && (len(j.BlockerInputs) != 0 || j.VerificationOf != "")
				if prompt != "" && needsResults {
					reviewTargets = t.reviewTargets(p, j)
				}
				if prompt == "" || needsResults && len(reviewTargets) == 0 {
					if err := j.finish(t, "cancelled", "Assignments changed."); err != nil {
						return err
					}
					continue
				}
				if needsResults {
					instructions += reviewFormat(reviewTargets)
				}
				j.Model, j.Effort = a.Config.Model, a.Config.Effort
				if j.CheckoutCorrection || len(j.BlockerInputs) != 0 {
					j.Model, j.Effort, _, e = a.resolve(j.AgentID, "", "")
					if e != nil {
						return e
					}
				}
			} else if j.Kind == "task" || j.Kind == "chat" {
				// Starting a new memory selection also starts a fresh model
				// context. A completed older turn cannot restore that context.
				if j.MemoryGeneration != a.MemoryGeneration {
					j.ThreadID, j.TurnID = "", ""
					j.InternalRequest = ""
					j.HandoffTargets, j.LastCheckpoint = nil, ""
					if j.Turns > 0 {
						j.Text = ""
					}
				}
				j.MemoryGeneration = a.MemoryGeneration
				var extra string
				j.Model, j.Effort, extra, e = a.resolve(j.workerRole(), j.Model, j.Effort)
				if e != nil {
					if err := j.finish(t, "blocked", "Model or effort no longer available. Review your settings."); err != nil {
						return err
					}
					continue
				}
				if j.Kind == "task" {
					j.AutonomyEnabled = options.Autonomy && j.TokenID == "" && j.TokenScope == ""
					j.Runner = a.runner
					// Use this claim's verified route for the very first prompt too.
					j.Workspace = workspace
					j.bindDelegation(t, a)
				}
				prompt, instructions, projectID = t.guildPrompt(p, a, j, jobs)
				if j.delegated(a) && j.RepairFrom == "" {
					instructions += j.delegationPrompt()
				}
				if extra != "" {
					instructions += "\n" + extra
				}
			}
			if mode == "byok" {
				j.ThreadID = ""
			}
			j.State = "running"
			if j.Kind == "task" {
				j.RequireReason = true
			}
			if j.Kind == "task" || j.Kind == "chat" {
				j.Pickup = &guildPickup{ClaimedAt: Now()}
			}
			j.Turns++
			j.Runner = a.runner
			j.InstallationID = options.Installation.ID
			if j.Kind == "login" && mode == "byos" && a.runner > 0 {
				j.LoginPair, j.MemoryGeneration = a.recoveryPair(), a.MemoryGeneration
				j.DelegationVersion = a.Config.DelegationVersion
			}
			j.Lease = Secret()
			j.Until = now + 45
			j.Deadline = now + 920
			reply = map[string]any{"id": j.ID, "kind": j.workerKind(), "lease": j.Lease, "prompt": prompt, "instructions": instructions, "projectId": projectID, "threadId": j.ThreadID, "model": j.Model, "effort": j.Effort}
			if len(reviewTargets) != 0 {
				reply["reviewTargets"] = reviewTargets
			}
			if j.Kind == "discover" {
				reply["reportCounts"] = true
			}
			if j.CheckoutDigest != "" {
				reply["checkoutDigest"] = j.CheckoutDigest
			}
			if j.LocalEvidence != "" || j.CheckoutDigest != "" {
				reply["executionAllowed"] = true
			}
			if j.workerKind() == "task" && options.Workspaces {
				reply["recordId"] = j.RecordID
			}
			if workspace != nil {
				reply["workspaceSourceId"] = workspace.SourceID
				if workspace.Isolated {
					reply["isolated"] = true
				}
			}
			if j.AgentMCP {
				reply["agentMcp"] = true
			}
			if options.AgentMCP && mode == "byos" && j.TokenID == "" && j.TokenScope == "" &&
				(j.AgentMCP || j.Kind == "discover" || j.Kind == "thread") {
				reply["personalTools"] = true
			}
			if j.ChatMCP || j.AgentMCP {
				reply["chatMcpToken"] = j.newChatMCPToken(s.TenantID)
			}
			if j.CheckoutCorrection {
				reply["checkoutCorrection"] = true
			} else if j.readOnlyReview() || j.RepairEvidenceOnly || j.Kind == "brief" {
				reply["reviewOnly"] = true
			}
			// A positive grant is required at both ends. A legacy gateway,
			// scoped token, hosted runner or ordinary chat cannot opt in.
			j.CanApprove = false
			if j.Kind == "task" && mode == "byos" && options.Parallelism > 0 && j.TokenID == "" && j.TokenScope == "" {
				reply["acknowledgePickup"] = true
				reply["executionAllowed"] = true
				if options.Recovery == "ready" && j.Turns == 1 && j.AutonomyRole != "release" {
					j.StartPending = true
					j.RecoveryPair = a.recoveryPair()
					reply["recoveryEnabled"] = true
				}
				if !j.readOnlyReview() && j.RepairFrom == "" {
					j.CanApprove = true
					reply["humanApproval"] = true
					if p.IsAdmin() && workspace != nil && t.resultStore(projectID).Endpoint != "" {
						reply["publishResults"] = true
					}
				}
			}
			if (j.Kind == "task" || j.Kind == "chat") && j.RepairCheck == "" {
				reply["interactive"] = true
			}
			if j.Kind == "thread" {
				reply["operation"] = j.Operation
				if j.Operation.Action == "fork" {
					j.ThreadID = ""
				}
			}
			if mode == "byok" && j.Kind != "disconnect" {
				reply["apiKey"] = a.APIKey
			}
			t.silent = j.privateFeed()
			return t.put(guildRun, j)
		}
		if len(receipts) > 0 {
			reply = map[string]any{"receiptChecks": receipts}
		}
		return nil
	})
	return reply, e
}
func (s *Service) GuildEvent(id, token string, v codex.Event) error {
	return s.Store.Write(Principal{}, func(t *Tx) error {
		a, e := t.worker(id, token)
		if e != nil {
			return e
		}
		j, e := get[GuildJob](t, guildRun, v.ID)
		now := time.Now().Unix()
		if e != nil || j.Owner != id || j.Runner != a.runner || j.State != "running" || j.Lease == "" || j.Lease != v.Lease || j.Until <= now || j.Deadline <= now {
			return Conflict()
		}
		p, e := j.actor(t)
		if e != nil {
			if v.Type == "received" {
				return Conflict()
			}
			return j.finish(t, "blocked", "The task or access changed. No result was applied.")
		}
		t.actor = p
		t.silent = j.privateFeed()
		j.Until = now + 45
		a.Seen = now
		if len(a.Runners) > 0 {
			a.Runners[a.runner].Seen = now
		}
		// During a long task the worker sends events instead of claims.
		// Refresh only the installation holding this validated lease.
		for i := range a.Hosts {
			if a.Hosts[i].ID == j.InstallationID && (a.Hosts[i].Pairing == 0 || a.Hosts[i].Pairing == j.Runner+1) {
				a.Hosts[i].Pairing = j.Runner + 1
				a.Hosts[i].LastSeen = now
				break
			}
		}
		if len(v.Text) > 128<<10 || len(v.Error) > 512 || len(v.Models) > 256 || len(v.ThreadID) > 128 || len(v.TurnID) > 128 {
			return Bad("Invalid worker event.")
		}
		// Delivery is neither turn/start nor an acknowledgement of live
		// input. Never touch the recovery fence, prior text or work clock.
		if v.Type == "received" {
			if j.Kind != "task" || j.Pickup == nil || j.paused(t) || j.TokenID != "" || j.TokenScope != "" ||
				v.ThreadID != "" || v.TurnID != "" || v.Activity != nil || v.Ack != "" || v.Question != nil ||
				v.Text != "" || v.Outcome != "" || v.Error != "" || v.Handoff != "" || v.Uncertain || v.RuntimeFailure {
				return Conflict()
			}
			if j.Pickup.ReceivedAt != "" {
				return nil
			}
			if j.Pickup.ReadyAt != "" || j.Pickup.TurnStartedAt != "" {
				return Conflict()
			}
			j.Pickup.ReceivedAt = Now()
			t.silent = true
			if err := t.put(guildPrivate, a); err != nil {
				return err
			}
			return t.put(guildRun, j)
		}
		if j.Kind == "brief" {
			return t.briefEvent(p, a, j, v)
		}
		if j.StatusFor != "" {
			return j.pairingStatusEvent(t, a, v, now)
		}
		if j.LoginTarget != "" && j.LoginTarget != a.runnerLoginTarget(j.Runner) {
			a.Config.Device, a.DeviceUntil = nil, 0
			if err := t.put(guildPrivate, a); err != nil {
				return err
			}
			return j.finish(t, "cancelled", "The runner changed. Choose the runner again.")
		}
		if j.RepairCheck != "" && (v.Interactive || v.Question != nil || v.Ack != "") {
			return Conflict()
		}
		if v.ThreadID != "" {
			if j.ThreadID != "" && j.ThreadID != v.ThreadID {
				return Conflict()
			}
			j.ThreadID = v.ThreadID
		}
		if v.TurnID != "" {
			if j.TurnID != "" && j.TurnID != v.TurnID {
				return Conflict()
			}
			j.TurnID = v.TurnID
		}
		if v.Type == "progress" && j.TurnID != "" && v.Interactive && j.TurnRef == "" {
			j.TurnRef = ID()
		}
		// Record work up to a question or result, and from the acknowledgement
		// that resumes a turn. Waiting heartbeats and human edits do not count.
		j.recordPickup(v)
		wasWorking := j.confirmedWorking(now)
		if j.Kind == "task" && (wasWorking || v.Type == "result") {
			j.LastWorkedAt = Now()
		}
		// Preserve evidence of activity even after a later snapshot rolls it off.
		if v.Activity != nil && (len(v.Activity.Items) > 0 || v.Activity.Diff != "") {
			j.NoReplay = true
		}
		// Even a resolved prompt or a steering message forbids automatic replay.
		if v.Question != nil || j.Question != nil || j.Pending != nil || v.Ack != "" {
			j.NoReplay = true
		}
		if v.Type == "progress" || v.TurnID != "" || v.Activity != nil {
			j.StartPending = false
		}
		if err := j.updateLive(t, v); err != nil {
			return err
		}
		if j.Kind == "task" && !wasWorking && j.confirmedWorking(now) {
			j.LastWorkedAt = Now()
		}
		// A confirmed interrupt may already have ended or requeued the turn.
		if j.State != "running" {
			return nil
		}
		if j.reconsidering() {
			t.silent = true
			return t.put(guildRun, j)
		}
		switch v.Type {
		case "thread":
			return j.threadResult(t, a)
		case "features":
			if j.Kind != "discover" || v.Features == nil || len(mustJSON(v.Features)) > 96<<10 {
				return Conflict()
			}
			if a.Config.Mode == "byos" {
				if j.Discovery == nil && len(a.RunnerInfo) == 0 {
					// A pre-upgrade lease cannot establish its version.
					// Preserve the request for an attributed idle refresh.
					a.prepareRunnerInfo(all[GuildJob](t, guildRun))
					if err := t.put(guildPrivate, a); err != nil {
						return err
					}
				}
				if !a.currentDiscovery(j, now) || j.InstallationID != j.Discovery.Installation.ID {
					return j.finish(t, "cancelled", "Runner changed before discovery completed.")
				}
				info := &a.RunnerInfo[a.runner]
				info.Features, info.DiscoveredAt, info.Refresh = v.Features, now, false
			} else {
				a.Config.Features = v.Features
			}
			if err := t.put(guildPrivate, a); err != nil {
				return err
			}
			return j.finish(t, "done", "Capabilities refreshed.")
		case "heartbeat":
			t.silent = true
		case "progress":
			// The private activity feed is refreshed independently of the workspace.
			t.silent = true
			j.Interactive = v.Interactive && j.TurnID != "" && (j.Kind == "chat" || j.Kind == "task")
			j.Text = v.Text
		case "device":
			u, e := url.Parse(v.VerificationURL)
			if j.Kind != "login" || a.Config.Mode != "byos" || e != nil || u.Host != "auth.openai.com" || u.Scheme != "https" || u.User != nil || !text(v.UserCode, 40) {
				return Bad("Invalid sign-in link.")
			}
			a.Config.Device = &GuildDevice{v.VerificationURL, v.UserCode}
			a.DeviceUntil = now + 600
		case "status":
			if j.Kind != "login" && j.Kind != "disconnect" && j.Kind != "status" {
				return Conflict()
			}
			a.Config.Device = nil
			if j.Kind == "login" && len(a.Runners) > 0 && a.Config.Connected && !a.Runners[a.runner].Connected {
				// An additional sign-in only changes this slot. Preserve the active
				// connection's defaults, allowance, live support and background grant.
				a.Runners[a.runner].Connected = v.Connected
				if err := t.put(guildPrivate, a); err != nil {
					return err
				}
				if !v.Connected {
					return j.finish(t, "failed", "Sign-in did not complete on this runner. Choose it again to retry.")
				}
				return j.finish(t, "done", "Runner signed in.")
			}
			a.Config.Connected = v.Connected && j.Kind != "disconnect"
			if !a.Config.Connected && a.runner < len(a.RunnerInfo) {
				a.RunnerInfo[a.runner].clearTools()
			}
			if len(a.Runners) > 0 {
				a.Runners[a.runner].Connected = a.Config.Connected
				if !a.Config.Connected {
					for _, r := range a.Runners {
						if r.Connected {
							a.Config.Connected = true
							if e = t.put(guildPrivate, a); e != nil {
								return e
							}
							return j.finish(t, "done", "Connection checked.")
						}
					}
				}
			}
			if a.Config.Connected && a.BackgroundPreference != nil {
				a.Config.Background = *a.BackgroundPreference
			}
			a.Config.LiveSupported = a.Config.Connected && v.LiveSupported
			a.Config.Models = []GuildModel{}
			for _, m := range v.Models {
				a.Config.Models = append(a.Config.Models, GuildModel{m.ID, m.Name, m.Efforts, m.DefaultEffort, m.IsDefault})
			}
			a.Config.RateLimits = mustJSON(v.RateLimits)
			if !a.Config.Connected {
				a.Config.Features = nil
				a.revokeDelegation()
				a.resetConversations()
				a.Config.Background = false
			}
			if e = t.put(guildPrivate, a); e != nil {
				return e
			}
			return j.finish(t, "done", "Connection checked.")
		case "result":
			if !text(v.Text, 128<<10) {
				return Bad("Missing result.")
			}
			if j.Kind == "chat" {
				a.rememberThread(j, "")
				if e = t.put(guildPrivate, a); e != nil {
					return e
				}
				return j.finish(t, "done", v.Text)
			}
			if j.Kind != "task" || !a.Config.Background {
				return Forbidden()
			}
			if j.RepairCheck != "" {
				return j.finishRepair(t, p, a, v)
			}
			return j.autonomousResult(t, p, a, v.Outcome, v.Handoff, v.Text)
		case "error":
			if v.RuntimeFailure && !j.NoReplay && j.RecoveryPair == a.recoveryPair() && j.Turns == 1 {
				// Even if the server accepted the ready event, a failed acknowledgement
				// leaves the worker before turn/start and permits a fresh attempt.
				if !v.Uncertain && j.TurnID == "" && j.noToolActivity() {
					j.scheduleRecovery(recoveryStartup, now)
				} else if v.Uncertain && j.ThreadID != "" && j.TurnID != "" && j.noToolActivity() {
					j.Recovery = recoveryCheck
				}
			}
			state := "failed"
			if v.Uncertain {
				state = "uncertain"
			}
			if j.Kind == "login" {
				a.Config.Device = nil
			}
			if e = t.put(guildPrivate, a); e != nil {
				return e
			}
			return j.finish(t, state, v.Error)
		default:
			return Bad("Unknown worker event.")
		}
		if e = t.put(guildPrivate, a); e != nil {
			return e
		}
		return t.put(guildRun, j)
	})
}
func (j *GuildJob) apply(t *Tx, p Principal, outcome, handoff, msg string, approved bool) error {
	if _, e := j.actor(t); e != nil {
		return Conflict()
	}
	r, e := get[Record](t, "record", j.RecordID)
	if e != nil {
		return e
	}
	switch outcome {
	case "block":
		// A terminal reply would need a new turn. Keep the report and a
		// working retry action visible instead of accepting an unusable reply.
		if j.delegatedLimit() {
			j.AwaitEvidence = false
			return j.finish(t, "blocked", "Next step: The team used all eight turns on this task.\nSuggestion: Use Retry run to give the team a fresh attempt after resolving the remaining obstacle.\n\n"+msg)
		}
		if proposal, ok := specialistProposal(msg); ok {
			return j.proposeSpecialist(t, p, proposal)
		}
		_, questionText := recommendation(msg)
		if j.RequireReason && taskDecision(msg, r.Key) == nil && asksForDecision(questionText) {
			// A duplicate of a confirmed answer does not justify another turn.
			if !t.alreadyAnswered(j, parseDecisionPrompt(msg, r.Title, r.Key)) {
				return j.reconsider(t, msg)
			}
		}
		// Infrastructure failures, uncertain stops and user questions never
		// qualify for an automatic evidence follow-up.
		j.AwaitEvidence = j.RequireReason && taskDecision(msg, r.Key) == nil
		if j.AwaitEvidence && j.DelegationVersion > 0 {
			j.InternalRequest = ""
		}
		return j.finish(t, "blocked", msg)
	case "continue":
		// Do not pay for another turn that just repeats the same checkpoint.
		checkpoint := HashToken(strings.TrimSpace(msg))
		if j.LastCheckpoint == checkpoint {
			return j.finish(t, "blocked", "The agent repeated its checkpoint. Review before retrying.\n"+msg)
		}
		j.LastCheckpoint = checkpoint
		if j.PriorTurns+j.Turns >= 8 {
			return j.finish(t, "blocked", "Turn limit reached. "+msg)
		}
		j.clearLive()
		j.Activity = nil
		j.State = "queued"
		j.Text = msg
		j.Lease = ""
		j.TurnID = ""
		j.At = Now()
		return t.put(guildRun, j)
	case "handoff":
		// Expand only this job's short references. Validate the real
		// recipient against current workspace permissions below.
		if j.HandoffTargets != nil {
			target := ""
			for i, id := range j.HandoffTargets {
				if handoff == recipientRef(i) || handoff == id {
					target = id
					break
				}
			}
			if target == "" {
				return j.finish(t, "blocked", "The proposed recipient was not offered. "+msg)
			}
			handoff = target
		}
		if (j.DelegationVersion > 0 || j.Coordinated && t.dawnCoordinates()) && j.PriorTurns+j.Turns >= 8 {
			return j.finish(t, "blocked", "Turn limit reached. "+msg)
		}
		if handoff == "dawn" && r.Kind != "decision" && t.dawnCoordinates() {
			if !t.canConsultDawn(j, t.personal(j.Owner)) {
				return j.finish(t, "blocked", "Dawn cannot coordinate this assignment. "+msg)
			}
			return j.askDawn(t, r, msg)
		}
		if handoff == "dawn" && j.delegated(t.personal(j.Owner)) {
			if t.canCoordinate(p) && j.workerRole() != "dawn" {
				return j.askDawn(t, r, msg)
			}
			return j.finish(t, "blocked", "Dawn cannot coordinate this assignment. "+msg)
		}
		a, e := get[Resource](t, "resource", handoff)
		if e != nil || a.Archived || a.Kind != "agent" || hasString(j.Trail, handoff) || len(j.Trail) >= 6 || hasString(r.Assignees, handoff) || !t.canEntity(p, "resource", mustJSON(a), false) {
			return j.finish(t, "blocked", "The agent handoff was unavailable. "+msg)
		}
		for i, s := range r.Assignees {
			if s == j.AgentID {
				r.Assignees[i] = handoff
			}
		}
		j.State = "handed_off"
		j.HandoffID = handoff
	case "complete":
		if !approved || len(r.Assignees) > 1 && j.State != "review" {
			return j.finish(t, "review", msg)
		}
		b, e := get[Base](t, "base", r.BaseID)
		if e != nil {
			return e
		}
		if !markTaskDone(b, r) {
			if j.State == "review" {
				return Bad("Add a Done status to this project's workflow before approving and closing the issue.")
			}
			return j.finish(t, "review", msg)
		}
		j.State = "done"
	default:
		return Bad("Unknown task result.")
	}
	return j.saveTaskOutcome(t, p, r, msg)
}

func markTaskDone(b *Base, r *Record) bool {
	for _, st := range b.Statuses {
		if st.Category == "done" {
			r.Status, r.Progress = st.ID, 100
			return true
		}
	}
	return false
}

func (j *GuildJob) saveTaskOutcome(t *Tx, p Principal, r *Record, msg string) error {
	var e error
	t.writer = &p
	if _, e = saveRecord(t, r); e != nil {
		return e
	}
	if e = t.put("comment", &Comment{RecordID: r.ID, AuthorID: p.ID, Body: "Dayguild · " + j.State + "\n" + msg}); e != nil {
		return e
	}
	return j.finish(t, j.State, msg)
}

func (s *Service) GuildWorkerSlot(id, token, mode string) (int, error) {
	slot := 0
	err := s.Store.Read(func(t *Tx) error {
		a, e := t.worker(id, token)
		if e != nil || a.Config.Mode != mode {
			return Forbidden()
		}
		slot = a.runner
		return nil
	})
	return slot, err
}

// ExpireGuildLeases fences a lost worker even if no replacement connects.
// Replaying a model turn without knowing its outcome could spend twice.
func (s *Service) ExpireGuildLeases() error {
	return s.Store.Write(Principal{}, func(t *Tx) error {
		now := time.Now().Unix()
		for _, j := range all[GuildJob](t, guildRun) {
			if j.State != "running" || (j.Until > now && j.Deadline > now) {
				continue
			}
			if j.Kind == "login" {
				a := t.personal(j.Owner)
				a.Config.Device = nil
				a.DeviceUntil = 0
				if err := t.put(guildPrivate, a); err != nil {
					return err
				}
			}
			if e := j.expireLease(t, "Connection lost. Verify the last result before retrying."); e != nil {
				return e
			}
		}
		return nil
	})
}
