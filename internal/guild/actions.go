package guild

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"github.com/cogniloom/dayguild/internal/codex"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"net/http"
	"time"
)

func (s *Server) action(w http.ResponseWriter, r *http.Request, i *instance, p core.Principal, op string) error {
	if s.c.Ledger == "" && (op == "memory-preview" || op == "memory-save") {
		return core.Missing()
	}
	var e error
	result := map[string]any{"ok": true}
	switch op {
	case "live":
		var c codex.Control
		if e = decodeBody(w, r, &c); e != nil {
			return e
		}
		if !s.exempt[p.ID] && !s.limit("live/"+p.ID, 24) {
			return busy()
		}
		e = i.svc.GuildLive(p, c)
	case "inactivity":
		var x core.InactivityInput
		if e = decodeBody(w, r, &x); e != nil {
			return e
		}
		result, e = s.inactivityRule(i, p, x)
	case "hiring", "coordination":
		var x struct {
			Enabled *bool
			Version *int64
		}
		if e = decodeBody(w, r, &x); e != nil {
			return e
		}
		if x.Enabled == nil || x.Version == nil {
			return core.Bad("Provide the preference and its current version.")
		}
		if op == "coordination" {
			e = i.svc.GuildCoordination(p, *x.Enabled, *x.Version)
		} else {
			e = i.svc.GuildHiring(p, *x.Enabled, *x.Version)
		}
	case "hire":
		var x core.GuildHireAction
		if e = decodeBody(w, r, &x); e != nil {
			return e
		}
		if !s.exempt[p.ID] && !s.limit("decision/"+p.ID, 60) {
			return busy()
		}
		j, err := i.svc.GuildHire(p, x)
		if err != nil {
			return err
		}
		result["jobId"], result["state"] = j.ID, j.State
		if j.HandoffID != "" {
			result["resourceId"] = j.HandoffID
		}
	case "decision":
		var x core.GuildDecisionAnswer
		if e = decodeBody(w, r, &x); e != nil {
			return e
		}
		if !s.exempt[p.ID] && !s.limit("decision/"+p.ID, 60) {
			return busy()
		}
		next, err := i.svc.GuildAnswerDecision(p, x)
		if err != nil {
			return err
		}
		result["jobId"], result["state"], result["waitingForBackground"] = next.ID, next.State, next.WaitingForBackground
	case "thread":
		var x core.GuildAction
		if e = decodeBody(w, r, &x); e != nil {
			return e
		}
		if !s.exempt[p.ID] && !s.limit("work/"+p.ID, 18) {
			return busy()
		}
		e = i.svc.GuildThread(p, x)
	case "memory-preview":
		return s.memoryPreview(w, r, p)
	case "memory-save", "memory-clear":
		var data struct{ GuildID, PreviewID string }
		if err := decodeBody(w, r, &data); err != nil {
			return err
		}
		if data.GuildID != p.TenantID {
			return core.Forbidden()
		}
		var note *core.GuildMemory
		if op == "memory-save" {
			rec, ok := s.auth.take("preview", data.PreviewID, memoryBinding(p))
			if !ok || rec.memory == nil {
				return core.Bad("This preview expired. Choose the note again in Rembero.")
			}
			note = rec.memory
		}
		e = i.svc.SetGuildMemory(p, note)
	case "invite":
		if !s.exempt[p.ID] && !s.limit("invites/"+p.ID, 6) {
			return busy()
		}
		e = s.inviteMember(w, r, i, p)
	case "create", "memory-skip", "setup", "rename", "switch", "remove", "read", "preferences":
		var x struct {
			ID, Email, Name, Answer string
			Step                    int
			Back, EmailEnabled      bool
			Quick                   *core.GuildFirstGoal
		}
		if e = decodeBody(w, r, &x); e != nil {
			return e
		}
		if x.Quick != nil && (op != "setup" || x.Back || x.Step != 0 || x.Answer != "") {
			return core.Bad("Choose one setup method.")
		}
		switch op {
		case "create":
			if !s.exempt[p.ID] {
				return core.Forbidden()
			}
			s.identity.Lock()
			defer s.identity.Unlock()
			gid := core.ID()
			e = s.registry.Transaction(func(tx *sqlite.Conn) error {
				if err := tx.Exec("INSERT INTO guilds(id,owner,name) VALUES(?,?,?)", gid, p.ID, "My Guild"); err != nil {
					return err
				}
				return tx.Exec("INSERT INTO members(guild,account) VALUES(?,?)", gid, p.ID)
			})
			if e == nil {
				e = s.session(w, r, gid, p.ID, false)
			}
			if e == nil {
				e = i.svc.RevokeBrowserSession(p, p.SessionID)
			}
		case "setup":
			if x.Quick != nil {
				e = i.svc.GuildQuickSetup(p, *x.Quick)
				break
			}
			e = i.svc.GuildSetup(p, x.Step, x.Answer, x.Back)
			if e == nil && x.Step == 6 && !x.Back {
				var v map[string]any
				v, e = i.svc.GuildView(p)
				if e == nil {
					e = s.exec("UPDATE guilds SET name=? WHERE id=?", v["name"].(string), p.TenantID)
				}
			}
		case "memory-skip":
			e = s.exec("INSERT INTO memory_choice(account,choice) VALUES(?,'skipped') ON CONFLICT(account) DO NOTHING", p.ID)
		case "rename":
			if e = i.svc.GuildRename(p, x.Name); e == nil {
				e = s.exec("UPDATE guilds SET name=? WHERE id=?", x.Name, p.TenantID)
			}
		case "switch":
			s.identity.Lock()
			defer s.identity.Unlock()
			if x.ID != p.TenantID {
				if e = s.session(w, r, x.ID, p.ID, false); e == nil {
					e = i.svc.RevokeBrowserSession(p, p.SessionID)
				}
			}
		case "remove":
			s.identity.Lock()
			defer s.identity.Unlock()
			if e = i.svc.GuildDisable(p, x.ID); e == nil {
				e = s.removeMemberships(p.TenantID, []string{x.ID})
			}
		default:
			e = i.svc.GuildPreference(p, op, x.ID, x.EmailEnabled, core.GuildPush{})
		}
	case "push", "native":
		var d core.GuildPush
		if e = decodeBody(w, r, &d); e != nil {
			return e
		}
		if !d.Remove && s.c.PushURL == "" {
			return core.Bad("Push delivery is not configured.")
		}
		e = i.svc.GuildPreference(p, op, "", false, d)
	case "pair", "control", "profile", "chat", "config", "job":
		var x core.GuildAction
		if e = decodeBody(w, r, &x); e != nil {
			return e
		}
		if (op == "pair" || op == "control" || op == "chat" || op == "job" && (x.Action == "prepare" || x.Action == "correct")) && !s.exempt[p.ID] && !s.limit("work/"+p.ID, 18) {
			return busy()
		}
		if op == "pair" && x.Mode == "byok" && s.c.HostToken == "" {
			return core.Bad("Hosted runners are currently unavailable.")
		}
		if op == "chat" {
			receipt, err := i.svc.GuildChat(p, x)
			if err != nil {
				return err
			}
			result["jobId"] = receipt.JobID
			if receipt.ProjectID != "" {
				result["projectId"] = receipt.ProjectID
			}
			break
		}
		var token string
		token, e = i.svc.GuildAction(p, op, x)
		if e == nil && op == "job" && x.Action == "prepare" {
			result["jobId"] = token
		}
		if e == nil && (op == "pair" || op == "control" && x.Action == "unpair") {
			if op == "pair" && x.Mode == "byok" {
				e = s.exec("INSERT OR REPLACE INTO hosting (guild,account,token) VALUES(?,?,?)", p.TenantID, p.ID, token)
			} else {
				e = s.exec("DELETE FROM hosting WHERE guild=? AND account=?", p.TenantID, p.ID)
				if token != "" {
					result["token"] = token
				}
			}
		}
	default:
		return core.Missing()
	}
	if e != nil {
		return e
	}
	output(w, 200, result)
	return nil
}

// Only BYOK credentials can be issued to the host pool. BYOS pairing tokens
// are returned once to their owner and never enter the hosting registry.
func (s *Server) hostClaim(w http.ResponseWriter, r *http.Request) {
	if s.c.HostToken == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+s.c.HostToken)) != 1 {
		fail(w, core.Forbidden())
		return
	}
	var b struct{}
	if e := decodeBody(w, r, &b); e != nil {
		fail(w, e)
		return
	}
	list, e := s.rows("SELECT guild,account,token FROM hosting ORDER BY checked ASC LIMIT 8")
	if e != nil {
		fail(w, e)
		return
	}
	for _, row := range list {
		gid := row["guild"].(string)
		user := row["account"].(string)
		token := row["token"].(string)
		if e = s.exec("UPDATE hosting SET checked=? WHERE guild=? AND account=?", time.Now().UnixNano(), gid, user); e != nil {
			fail(w, e)
			return
		}
		i, release, e := s.acquire(gid)
		if e != nil {
			continue
		}
		job, e := i.svc.GuildClaimWithOptions(user, token, "byok", workerMCPOptions(r))
		release()
		if e != nil || job == nil {
			continue
		}
		job["workerToken"] = token
		job["mode"] = "byok"
		output(w, 200, job)
		return
	}
	output(w, 204, nil)
}
func (s *Server) deliver(ctx context.Context, svc *core.Service) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		_ = svc.ExpireGuildLeases()
		n, e := svc.NextNotice()
		if e != nil || n == nil {
			continue
		}
		sent := true
		if n.Email != "" && (s.c.Mail == nil || s.c.Mail.Send(ctx, n.Email, "Dayguild activity", "Open Dayguild to view your private notification.\n\n"+s.c.Origin+"/#notifications") != nil) {
			sent = false
		}
		for _, device := range n.Devices {
			data, _ := json.Marshal(map[string]any{"platform": device.Platform, "endpoint": device.Endpoint, "token": device.Token, "keys": device.Keys, "title": "Dayguild", "body": "You have a new notification."})
			req, e := http.NewRequestWithContext(ctx, "POST", s.c.PushURL+"/send", bytes.NewReader(data))
			if e != nil {
				sent = false
				continue
			}
			req.Header.Set("Authorization", "Bearer "+s.c.PushToken)
			req.Header.Set("Content-Type", "application/json")
			resp, e := s.c.Client.Do(req)
			if e != nil {
				sent = false
				continue
			}
			resp.Body.Close()
			if resp.StatusCode != 204 && resp.StatusCode != 410 {
				sent = false
			}
		}
		if sent {
			_ = svc.NoticeDelivered(n.ID)
		}
	}
}
