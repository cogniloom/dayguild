package core

import (
	"fmt"
	"regexp"
	"strings"
)

type GuildChatReceipt struct {
	JobID, ProjectID string
}

// Parse only a standalone command from the submitting member. Model output,
// imported records, thread history and attached notes never reach this parser.
var (
	projectStart  = regexp.MustCompile(`(?i)^(?:hey\s+)?(?:dawn[,!]?\s+)?(?:please\s+)?(?:(?:can|could|would)\s+you\s+(?:please\s+)?)?(?:(?:create|add|make|start|set\s+up)\s+(?:(?:me|us)\s+)?(?:a\s+)?(?:new\s+)?project|new\s+project)\b`)
	projectLabel  = regexp.MustCompile(`(?i)^(?:(?:called|named|titled|with\s+(?:the\s+)?name)\s+|(?:name|project name)\s*[:=]\s*|[:=]\s*)`)
	projectBrief  = regexp.MustCompile(`(?is)^(?:[.!:\n-]\s*(.*?)\b)?(?:project\s+)?name\s*[:=]\s*([^\n]+)$`)
	projectSuffix = regexp.MustCompile(`(?i)(?:,?\s+please)?[.?!]*$`)
	extraRequest  = regexp.MustCompile(`(?i)\s+(?:and|then)\s+(?:also\s+)?(?:create|add|set|invite|assign|delete|send|run|make|start|use|put|do|give|share|tell|write|build|move|link|open|deploy)\b`)
	plainProject  = regexp.MustCompile(`^[\pL\pN][\pL\pN_&+ .'’/-]*$`)
)

func projectCommand(message string) (name, description string, err error) {
	input := strings.TrimSpace(message)
	prefix := projectStart.FindString(input)
	if prefix == "" {
		return "", "", nil
	}
	tail := input[len(prefix):]
	rest := strings.TrimSpace(tail)
	if strings.HasPrefix(tail, "\n") || strings.HasPrefix(tail, "\r\n") {
		rest = "\n" + rest
	}
	hint := Bad("No project created. Send a project name on its own, for example “Create a project called Atlas”.")
	if strings.TrimSpace(rest) == "" {
		return "", "", hint
	}
	if match := projectBrief.FindStringSubmatch(rest); match != nil {
		description = strings.TrimSpace(match[1])
		name = match[2]
	} else if label := projectLabel.FindString(rest); label != "" {
		name = rest[len(label):]
	} else {
		// "Create a project plan for..." is a discussion, not a name.
		// Bare names are accepted only in the short command form.
		if len(strings.Fields(rest)) > 1 && !strings.HasPrefix(rest, `"`) && !strings.HasPrefix(rest, "“") {
			return "", "", nil
		}
		switch strings.ToLower(strings.Trim(rest, ".?!")) {
		case "plan", "proposal", "brief", "template", "timeline", "outline", "board", "report", "scope", "description", "schedule", "summary", "roadmap", "charter", "task", "overview", "idea", "budget", "checklist":
			return "", "", nil
		case "called", "named", "please", "name", "":
			return "", "", hint
		}
		name = rest
	}
	name = strings.TrimSpace(projectSuffix.ReplaceAllString(strings.TrimSpace(name), ""))
	if strings.HasPrefix(name, "Description:") || strings.ContainsAny(description, "\x00") {
		return "", "", hint
	}
	quoted := false
	for _, pair := range [][2]string{{`"`, `"`}, {"“", "”"}, {"'", "'"}, {"‘", "’"}} {
		if len(name) >= len(pair[0])+len(pair[1]) && strings.HasPrefix(name, pair[0]) && strings.HasSuffix(name, pair[1]) {
			name = strings.TrimSpace(name[len(pair[0]) : len(name)-len(pair[1])])
			quoted = true
			break
		}
	}
	if !text(name, 120) || len(description) > 10000 || strings.ContainsAny(name, "\r\n\t") || (!quoted && (!plainProject.MatchString(name) || extraRequest.MatchString(name) || strings.Contains(name, ". "))) {
		return "", "", hint
	}
	return strings.Join(strings.Fields(name), " "), description, nil
}

// Match the project editor's four-letter suggestion, accounting for archived
// projects and for names with no suitable Latin letters.
func projectPrefix(name string, used map[string]bool) string {
	stem := ""
	for _, r := range strings.ToUpper(name) {
		if r >= 'A' && r <= 'Z' {
			stem += string(r)
		}
		if len(stem) == 4 {
			break
		}
	}
	if len(stem) < 2 {
		stem = "PRJ"
	}
	if !used[stem] {
		return stem
	}
	for i := 2; ; i++ {
		suffix := fmt.Sprint(i)
		candidate := stem[:min(len(stem), 8-len(suffix))] + suffix
		if !used[candidate] {
			return candidate
		}
	}
}

func (s *Service) GuildChat(p Principal, b GuildAction) (GuildChatReceipt, error) {
	if !text(b.Text, 16000) {
		return GuildChatReceipt{}, Bad("Enter a message of up to 16,000 bytes.")
	}
	name, description, err := projectCommand(b.Text)
	if err != nil {
		return GuildChatReceipt{}, err
	}
	if name == "" {
		id, e := s.GuildAction(p, "chat", b)
		return GuildChatReceipt{JobID: id}, e
	}
	if err := requireWrite(p); err != nil {
		return GuildChatReceipt{}, err
	}
	var receipt GuildChatReceipt
	err = s.Store.Write(p, func(t *Tx) error {
		for _, other := range all[GuildJob](t, guildRun) {
			if other.Owner == p.ID && other.Kind == "thread" && other.live() {
				return pendingChatChange()
			}
		}
		var project *Base
		created := false
		// Look up and create inside the same lock so duplicate submissions
		// cannot race each other or create duplicate views.
		err := t.writeAs(p, func(tx *Tx) error {
			used := map[string]bool{}
			var portfolios []string
			for _, base := range all[Base](tx, "base") {
				used[base.Prefix] = true
				if !tx.canEntity(p, "base", mustJSON(base), false) {
					continue
				}
				if base.Kind == "portfolio" && !base.Archived && tx.allowed(p, "bases.write", base.ID, "") {
					portfolios = append(portfolios, base.ID)
				}
				if base.Kind == "project" && strings.EqualFold(strings.TrimSpace(base.Name), name) {
					if base.Paused {
						return Bad("That project is paused. Resume it or choose a different name.")
					}
					if base.Archived {
						return Bad("That project is archived. Restore it or choose a different name.")
					}
					if project != nil {
						return Bad("More than one project has this name. Choose a unique project name.")
					}
					project = base
				}
			}
			if project != nil {
				return nil
			}
			project = DefaultBase("project", name, projectPrefix(name, used))
			project.Description = description
			if len(portfolios) == 1 {
				project.ParentID = portfolios[0]
			}
			created = true
			return insertBase(tx, project)
		})
		if err != nil {
			return err
		}
		a := t.personal(p.ID)
		j := newGuildJob(p.ID, "chat")
		j.Input = b.Text
		j.ProjectID = project.ID
		j.ProjectCreated = created
		if err := t.bindChat(a, j, b.ConversationID); err != nil {
			return err
		}
		j.State = "done"
		j.Text = "Project “" + project.Name + "” already exists. I left it unchanged."
		if created {
			j.Text = "Created project “" + project.Name + "”. It’s ready for your first task."
			if err := t.notice(p.ID, project.ID, "Project created", project.Name); err != nil {
				return err
			}
		}
		if err := t.put(guildRun, j); err != nil {
			return err
		}
		receipt = GuildChatReceipt{JobID: j.ID, ProjectID: project.ID}
		return nil
	})
	if err != nil {
		return GuildChatReceipt{}, err
	}
	return receipt, nil
}

func changedChat() error {
	return &Problem{409, "Conversation changed. Check the current chat before sending again."}
}

func pendingChatChange() error {
	return &Problem{409, "Wait for the conversation update before sending a message."}
}

// Pick the transcript inside the same transaction that accepts a message.
// The first exchange needs a stable ID before a personal runner returns a
// thread, and hosted runners don't have persistent thread IDs at all.
func (t *Tx) bindChat(a *GuildPrivate, j *GuildJob, expected *string) error {
	j.MemoryGeneration = a.MemoryGeneration
	j.ConversationID = a.activeConversationID()
	if expected != nil && *expected != j.ConversationID {
		return changedChat()
	}
	c := a.conversation(j.ConversationID)
	if c == nil {
		name := conversationName(j.Input)
		if j.ProjectID != "" {
			// A paused or private project may later hide the receipt.
			name = "Project creation"
		}
		j.ConversationID = ID()
		a.LocalChat = j.ConversationID
		a.ChatThread = ""
		a.Conversations = append(a.Conversations, guildConversation{ID: j.ConversationID, Name: name, Updated: j.At})
	} else {
		c.Updated = j.At
	}
	return t.put(guildPrivate, a)
}

func (a *GuildPrivate) activeConversationID() string {
	if a.ChatThread == "" {
		return a.LocalChat
	}
	for _, c := range a.Conversations {
		if c.RunnerID == a.ChatThread && !c.Archived {
			return c.ID
		}
	}
	return ""
}
