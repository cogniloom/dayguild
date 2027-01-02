package core

import (
	"regexp"
	"slices"
	"strings"
)

// A private, descriptive view of the current obstacle. It grants no permission,
// changes no task state and cannot be used to approve or replay an operation.
type guildBlocker struct {
	Kind    string   `json:"kind"`
	Stage   string   `json:"stage"`
	State   string   `json:"state"`
	Lead    string   `json:"lead"`
	Next    string   `json:"next"`
	Trigger string   `json:"trigger"`
	Group   string   `json:"group"`
	Related []string `json:"related,omitempty"`
	Human   bool     `json:"human"`
	Finding string   `json:"finding,omitempty"`
	Request string   `json:"request,omitempty"`

	dependency string
}

var (
	blockerDeviceReport    = regexp.MustCompile(`(?i)^provide (?:the )?(?:dated )?physical [\pL\pN -]{3,48} (?:results|recordings|observations) for .{8,210}$`)
	blockerAccount         = regexp.MustCompile(`(?i)^(?:confirm (?:the )?.{2,64} (?:destination|address) in .{2,48} settings|share (?:the )?administrator .{2,80} notice for .{2,60}|reconnect (?:the )?original .{2,64} checkout and (?:its )?registered .{2,40} installation)\.?$`)
	blockerCheckoutName    = regexp.MustCompile(`^(?:Make|Mount|Link|Connect|Reconnect) (?:the )?(?:integrated )?([A-Z][\pL\pN_-]{2,30}) (?:[\pL\pN_-]{2,24} )?checkout\b`)
	blockerAnalyticsSource = regexp.MustCompile(`^(?:Connect|Provide) (?:existing )?(?:free |read[- ]only )?([A-Z][\pL\pN_-]{2,30} Analytics) access or provide (?:a |an )?(?:native )?(?:historical )?export(?: for [A-Z]{2,8}-[0-9]+)?\.?$`)
	blockerRelease         = regexp.MustCompile(`(?i)^(?:deploy|publish|release|roll out|migrate|(?:complete|perform|finish) (?:the )?(?:protected )?(?:release|migration|deployment))\b`)
	blockerAccess          = regexp.MustCompile(`(?i)^(?:please )?(?:connect|reconnect|mount|link|sign in|authenticate|(?:grant|provide|restore|enable|request) .{0,80}\baccess)\b`)
	blockerPhysical        = regexp.MustCompile(`(?i)(?:^|[.!?] )(?:an? )?(?:(?:human|subjective|attended|headphone) (?:listening|assessment|judg[e]?ment)|(?:physical|in-person) (?:inspection|test|confirmation)) (?:is |remains? )?(?:still )?(?:required|outstanding|pending)(?:[.!]|$| for )`)
	blockerMissing         = regexp.MustCompile(`(?i)\b(?:missing|outstanding|required|pending|unverified|unavailable|cannot|lack(?:s|ing)?|needs?|requires?|incomplete|unknown|blank|absent|unconfirmed|inaccessible)\b`)
	blockerSignIn          = regexp.MustCompile(`(?i)^(?:please )?(?:(?:sign|log) in to [\pL\pN _-]{2,64}|complete (?:the )?(?:identity check|two-factor verification|account verification))\.?$`)
	blockerConditional     = regexp.MustCompile(`(?i)\b(?:if|unless|when|maybe|optional|might|would|later|after|before|and|or|then)\b`)
	blockerProvider        = regexp.MustCompile(`(?i)(?:^|[.!?] )(?:the )?(?:vendor|provider|supplier|recipient|carrier|third[- ]party|external) (?:confirmation|response|reply|approval|delivery|decision|review) (?:is |remains? )?(?:still )?(?:pending|outstanding)\b`)
	blockerNestedSource    = regexp.MustCompile(`(?i)\b(?:in|inside|from|within|under|of|using|on) (?:[\pL\pN_-]+ ){0,4}` + sourceNoun)
	blockerMetrics         = regexp.MustCompile(`(?i)\b(?:metrics?|impressions|outbound clicks|analytics|attribution|conversion rates?|click-through rates?)\b`)
	blockerAnalytics       = regexp.MustCompile(`^(?i:(?:please )?(?:connect|provide|enable|restore|grant) (?:existing )?(?:(?:free|read[- ]only) )?)([A-Z][\pL\pN_-]{2,30} Analytics) access\.?$`)
	blockerSource          = regexp.MustCompile(`(?i)^(?:please )?(?:connect|reconnect|mount|link|provide|supply|share|attach|upload|restore|grant) (?:[\pL\pN_-]+ ){1,15}(?:access|repository|checkout|records?|reports?|logs?|receipts?|exports?|evidence|read-only)\.?$`)
	blockerNamed           = regexp.MustCompile(`\b([A-Z][\pL\pN_-]{2,}|[\pL]+[-_][0-9]+) (?:project|operator|build|service|account|repository|checkout|records?|reports?|logs?|receipts?|exports?|evidence)\b`)
	blockerGeneric         = regexp.MustCompile(`(?i)^(?:the|new|missing|original|latest|old|existing|current|project|account|service|source|client|test|private|team|public|full|shared|local|native|your|our|build|free|read-only)$`)
)

// Group only the same specific requested input after visibility checks. Different
// qualifiers (account, device, destination, period) must stay separate. Never
// group on a category, a date in task history or a partial match in a brief.
func blockerDependency(action string) string {
	if noticeDetail.MatchString(action) || strings.ContainsAny(action, "\r\n") {
		return ""
	}
	action = strings.Join(strings.Fields(action), " ")
	if match := blockerAnalytics.FindStringSubmatch(action); match != nil && !blockerGeneric.MatchString(strings.TrimSuffix(match[1], " Analytics")) {
		return HashToken("analytics\n" + match[1])
	}
	_, object, _ := strings.Cut(strings.TrimPrefix(action, "Please "), " ")
	match := blockerNamed.FindStringSubmatch(object)
	if !blockerSource.MatchString(action) || match == nil || blockerGeneric.MatchString(match[1]) {
		return ""
	}
	return HashToken("request\n" + strings.TrimSuffix(action, "."))
}

// Read the leading report protocol only. A second request is ambiguous, and
// quoted output or an earlier investigation cannot speak for this assignment.
func blockerStep(report string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(report), "\n")
	step, ok := strings.CutPrefix(line, "Next step:")
	if !ok && reviewWait(line) {
		return line
	}
	if !ok || strings.Contains(report, "\nNext step:") {
		return ""
	}
	return strings.TrimSpace(step)
}

// Select a short factual excerpt of the current review, preferring the gap
// over a list of passing checks. Keep technical details in the original view.
func blockerFinding(report string) string {
	first := ""
	for sentence := range strings.SplitSeq(strings.Join(strings.Fields(report), " "), ". ") {
		if noticeDetail.MatchString(sentence) || len(strings.Fields(sentence)) < 3 {
			continue
		}
		sentence = decisionPreview(strings.TrimSuffix(sentence, ".")+".", 240)
		if blockerMissing.MatchString(sentence) || strings.HasPrefix(sentence, "No ") && !strings.Contains(sentence, " action ") {
			return sentence
		}
		if first == "" {
			first = sentence
		}
	}
	return first
}

// Call only after attaching permission-checked reviews to the current detail.
// A private brief may discuss several assignments. Never copy or classify
// that prose, worker prompts, stored decisions, credentials or control data.
func classifyBlocker(src *GuildJob, r *Record, d *guildAttentionDetail) *guildBlocker {
	if src == nil || r == nil || d == nil || src.Kind != "task" || r.Archived ||
		src.RecordID != r.ID || src.Version != d.Version || src.SourceVersion != r.Version ||
		d.RecordVersion != r.Version || d.Key != r.Key || r.Version <= 0 || src.Version <= 0 {
		return nil
	}
	switch src.State {
	case "blocked", "uncertain", "failed", "review", "queued":
	default:
		return nil
	}
	b := &guildBlocker{Kind: "evidence", Stage: "verification", State: "waiting", Lead: strings.TrimSpace(d.AgentName),
		Next:    "Compare the original requirements with the available records and identify the first missing result.",
		Trigger: "A new result or matching source record becomes available for review."}
	if b.Lead == "" {
		b.Lead = "Dawn"
	}
	if src.releaseStage() || src.ReleaseReview || src.Deployment != nil || blockerRelease.MatchString(strings.TrimSpace(r.Title)) {
		b.Stage = "release"
		b.Next = "Check existing release and rollback records against the intended revision. Keep release actions separate."
		b.Trigger = "Matching release evidence is available for independent review."
	}
	if src.Question != nil || !d.ReviewStale && d.Verification == nil && src.Decision == nil && src.RequireReason && src.DecisionFrom == "" && len(src.LiveReplies) == 0 && decisionForRecord(src, r) != nil {
		b.Kind, b.Human = "decision", true
		b.Next = "Keep the pending choice in Decisions and preserve the current work."
		b.Trigger = "The member records an answer to the current question."
		return b
	}

	v := d.Verification
	fresh := !d.ReviewStale && v != nil && v.State == "waiting" && v.Key == r.Key && v.Version == r.Version &&
		!v.AllCriteria && strings.TrimSpace(v.Text) != ""
	action, finding := "", ""
	if fresh {
		finding = v.Text
		b.State, b.Finding, action = "checked", blockerFinding(v.Text), strings.TrimSpace(v.Action)
	} else if !d.ReviewStale && v == nil && src.State == "blocked" && d.CheckoutCycle == "" {
		action = blockerStep(src.Text)
	}
	auth := blockerSignIn.MatchString(action) && !blockerConditional.MatchString(action)
	source := sourceRequest.MatchString("Next step: "+action) || !fresh && d.NeedsSource ||
		fresh && sourceBlock.MatchString(finding) && !blockerNestedSource.MatchString(finding)
	held := heldStatus.MatchString(r.Status) || slices.ContainsFunc(r.Tags, heldStatus.MatchString) ||
		reviewWait(r.Title) || reviewWait(action) || reviewStop.MatchString(finding)
	// Dated progress notes can contain superseded holds. A display hint
	// cannot remove restrictions enforced on the full record and comments.
	for line := range strings.SplitSeq(r.Description, "\n") {
		line = strings.TrimSpace(line)
		if datedEntry.MatchString(line) || datedReport.MatchString(line) {
			break
		}
		held = held || reviewWait(line)
	}

	// Only structured, already validated workflow state describes actual work.
	switch d.CheckoutCycle {
	case "eligible", "correcting":
		b.Kind, b.Stage, b.State = "implementation", "implementation", "eligible"
		if d.CheckoutCycle == "correcting" {
			b.State = "checking"
		}
		b.Next = "Reproduce the observed defect in the isolated copy and test the smallest permitted correction."
		b.Trigger = "A changed copy with test evidence is ready for independent review."
		return b
	case "submitted", "verifying":
		b.Stage, b.Lead, b.State, b.Finding = "verification", "Independent QA", "waiting", ""
		if d.CheckoutCycle == "verifying" {
			b.State = "checking"
		}
		b.Next = "Reproduce the original failure and test the corrected copy against every requirement."
		b.Trigger = "Independent QA returns a verdict for the changed copy."
		return b
	case "stopped":
		b.State, b.Finding = "stopped", ""
		b.Next = "Inspect the last correction and its test evidence before considering any further attempt."
		b.Trigger = "A new review confirms the state of the isolated copy."
		return b
	}
	if !d.ReviewStale && v != nil && v.State == "running" && (v.Key == "" || v.Key == r.Key) && (v.Version == 0 || v.Version == r.Version) {
		b.State, b.Lead = "checking", "Independent QA"
		b.Next = "Await the independent check of the current evidence."
		b.Trigger = "The check returns a verdict for this task version."
		return b
	}
	switch {
	case src.State == "uncertain" && !fresh:
		b.Kind = "interrupted"
		b.Next = "Compare existing changes, receipts and logs with the last attempt. Do not repeat the operation."
		b.Trigger = "A read-only check establishes what happened before the interruption."
	case d.WorkspaceWait != "" || src.waitingForConnection():
		b.Kind, b.Human = "access", d.ResumeReason == "signin"
		b.Next = d.WorkspaceWait
		if b.Next == "" {
			b.Next = "Check the paired worker’s connection and background settings."
		}
		b.Trigger = "An authorized worker confirms the project connection."
		if b.Human {
			b.Trigger = "Sign in to Codex on the computer linked to this project."
			b.Next = "Check that the linked worker picks up the assignment after sign-in."
		}
	case held:
		b.Kind, b.State = "external", "held"
		b.Next = "Keep the hold in place. Check existing receipts before any separately authorized action."
		b.Trigger = "The stated condition is met or the hold is explicitly lifted."
	case fresh && blockerDeviceReport.MatchString(action):
		b.Kind, b.Human = "external", true
		b.Next = "Prepare the device checks and compare the dated observations with each task’s requirements."
		b.Trigger = "The requested results are available from the physical devices."
		b.dependency = HashToken("devices\n" + r.BaseID + "\n" + strings.Join(strings.Fields(action), " "))
	case fresh && blockerAccount.MatchString(action):
		b.Kind, b.Human = "access", true
		b.Next = "Reconcile the existing records once the account holder or registered operator confirms access."
		b.Trigger = "The authorized operator confirms the account or device state."
	case blockerProvider.MatchString(finding) || deferredRepair.MatchString(finding):
		b.Kind = "external"
		b.Next = "Check the existing status or receipt without repeating the request."
		b.Trigger = "The pending operation ends or the outside party responds."
	case blockerAccess.MatchString(action) || auth || source:
		b.Kind, b.Human = "access", auth
		b.Next = "Check existing read-only connections and authorized exports for the missing records."
		b.Trigger = "The requested source is readable by the assigned team."
		if b.Human {
			b.Next = "Keep the work paused while the account holder completes the sign-in challenge."
			b.Trigger = "The existing connection reports that authentication succeeded."
		} else if source {
			b.Next = "Locate the original project checkout and match its revision to the requested artifacts."
			b.Trigger = "The linked worker confirms access to the matching checkout and artifacts."
		}
	case blockerPhysical.MatchString(finding):
		b.Kind, b.Human = "external", true
		b.Next = "Prepare the verified materials for an attended check and keep automated results separate."
		b.Trigger = "A person records the requested observations for the same version."
	case fresh && action == "" && strings.HasPrefix(strings.TrimSpace(finding), "Local defect:") && len(strings.Fields(finding)) >= 6:
		b.Kind, b.Stage = "implementation", "implementation"
		b.Next = "Reproduce the reported defect in the isolated copy before proposing a correction."
		b.Trigger = "A permitted correction has reproducible tests and is ready for independent review."
	case d.ReviewStale:
		b.Next = "Check the changed evidence against the current requirements. Discard the earlier verdict."
		b.Trigger = "A fresh review covers the current evidence."
	case d.ArtifactRecheck:
		b.Next = "Compare the corrected evidence package with the missing criteria."
		b.Trigger = "The paired worker supplies a changed package for the final review."
	case blockerMetrics.MatchString(b.Finding) && blockerMissing.MatchString(b.Finding):
		b.Next = "Match native reports by identifier and observation period. Keep missing measurements separate from zero counts."
		b.Trigger = "Source reports cover the same items and time windows."
	case localTestRequest.MatchString(action):
		b.Next = "Find the test suite for this revision and check whether it covers the missing behavior."
		b.Trigger = "A reproducible test result covers the acceptance criteria on this revision."
	case evidenceLookup.MatchString(action):
		b.Next = "Look for the requested records in the authorized project history and verify their origin."
		b.Trigger = "Primary records match the original task and the relevant time period."
	case v != nil && v.State == "failed" || src.State == "failed":
		b.State = "stopped"
		b.Next = "Inspect the failed attempt and preserve any existing output before planning another check."
		b.Trigger = "The cause of the failed check is resolved and its prior effects are known."
	}
	if b.Kind == "access" || b.Kind == "evidence" && fresh {
		b.dependency = blockerDependency(action)
		// Different artifacts can depend on one named checkout. Confine
		// that match to this project, even when two projects share a name.
		if src.State == "blocked" && !b.Human && v == nil && source && d.NeedsSource {
			if match := blockerCheckoutName.FindStringSubmatch(blockerStep(src.Text)); match != nil && !blockerGeneric.MatchString(match[1]) {
				b.dependency = HashToken("checkout\n" + r.BaseID + "\n" + match[1])
			}
		}
		// A QA report can name the missing measurements while the original
		// request identifies the service. Require both to match.
		if fresh && action == "" && blockerMetrics.MatchString(finding) && blockerMissing.MatchString(finding) {
			if match := blockerAnalyticsSource.FindStringSubmatch(blockerStep(src.Text)); match != nil && strings.Contains(r.Title, strings.TrimSuffix(match[1], " Analytics")) {
				b.dependency = blockerDependency("Provide read-only " + match[1] + " access.")
			}
		}
		if match := blockerAnalytics.FindStringSubmatch(strings.Join(strings.Fields(action), " ")); match != nil && b.dependency != "" {
			b.Next = "Look for a read-only " + match[1] + " connection or native export covering the required dates."
			b.Trigger = "A matching " + match[1] + " report is available to the team."
		}
	}
	if d.ReviewTurnsRemaining != nil && *d.ReviewTurnsRemaining == 0 && !d.ArtifactRecheck && d.CheckoutCycle == "" {
		b.Trigger += " No review turns remain on this assignment."
	}
	return b
}
