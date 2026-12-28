package guild

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/sqlite"
)

// Empty scope is the original whole-Guild invitation. Keep both columns
// in the same row so scope cannot disappear independently of membership.
func migrateReviewerScopes(tx *sqlite.Conn) error {
	for _, table := range []string{"invites", "members"} {
		rows, err := tx.Query("PRAGMA table_info(" + table + ")")
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, row := range rows {
			seen[row["name"].(string)] = true
		}
		if !seen["reviewer_project"] {
			if err = tx.Exec("ALTER TABLE " + table + " ADD COLUMN reviewer_project TEXT NOT NULL DEFAULT ''"); err != nil {
				return err
			}
		}
		if !seen["source_access"] {
			if err = tx.Exec("ALTER TABLE " + table + " ADD COLUMN source_access INTEGER NOT NULL DEFAULT 0 CHECK(source_access=0 OR (source_access=1 AND reviewer_project<>''))"); err != nil {
				return err
			}
		}
	}
	return nil
}

// An invalid reviewer invite must never degrade to an ordinary editor invite.
func (s *Server) inviteMember(w http.ResponseWriter, r *http.Request, i *instance, p core.Principal) error {
	if !p.IsAdmin() {
		return core.Forbidden()
	}
	var arg struct {
		Email        string
		ProjectID    json.RawMessage
		SourceAccess json.RawMessage
	}
	if err := decodeBody(w, r, &arg); err != nil {
		return err
	}
	project := ""
	source := false
	if arg.SourceAccess != nil && (string(arg.SourceAccess) == "null" || json.Unmarshal(arg.SourceAccess, &source) != nil) {
		return core.Bad("Choose whether the reviewer may see source files.")
	}
	if arg.ProjectID != nil || arg.SourceAccess != nil {
		if json.Unmarshal(arg.ProjectID, &project) != nil || project == "" {
			return core.Bad("Select a project for this reviewer.")
		}
		if err := i.svc.CheckReviewerProject(project); err != nil {
			return err
		}
		if !i.svc.Permission(p, "bases.read", project, "") {
			return core.Forbidden()
		}
	}
	// A crash or failed registry commit after GuildDisable must not
	// leave a removed member occupying a seat or blocking re-invitation.
	if err := s.reconcileRemovals(i.svc, p); err != nil {
		return err
	}
	return s.invite(r.Context(), p, arg.Email, project, source)
}

// Verify the target before consuming the invitation. GuildLogin rechecks
// in the Guild transaction before creating the scoped user.
func (s *Server) checkReviewerInvite(invite, email string) error {
	rows, err := s.rows("SELECT guild,reviewer_project FROM invites WHERE hash=? AND email=? AND expires>?", core.HashToken(invite), email, time.Now().Unix())
	if err != nil {
		return err
	}
	if len(rows) != 1 {
		return core.Forbidden()
	}
	project := rows[0]["reviewer_project"].(string)
	if project == "" {
		return nil
	}
	i, release, err := s.acquire(rows[0]["guild"].(string))
	if err != nil {
		return err
	}
	defer release()
	return i.svc.CheckReviewerProject(project)
}

func reviewerRoute(path, method string) bool {
	switch method {
	case http.MethodGet:
		return path == "/api/auth/me" || path == "/guild/me" || path == "/guild/reviewer/issues"
	case http.MethodPost:
		return path == "/api/auth/logout" || path == "/guild/switch" ||
			path == "/guild/reviewer/create" || path == "/guild/reviewer/comment" ||
			strings.HasPrefix(path, "/guild/results/")
	}
	return false
}

func (s *Server) reviewerIssues(w http.ResponseWriter, r *http.Request, i *instance, p core.Principal) error {
	issues, err := i.svc.ReviewerIssues(p, r.URL.Query().Get("recordId"))
	if err != nil {
		return err
	}
	output(w, 200, map[string]any{"issues": issues})
	return nil
}

func (s *Server) reviewerWrite(w http.ResponseWriter, r *http.Request, i *instance, p core.Principal, op string) error {
	if p.Role != "reviewer" {
		return core.Forbidden()
	}
	if !s.limit("review/"+p.TenantID+"/"+p.ID, 30) {
		return busy()
	}
	var id string
	var err error
	switch op {
	case "create":
		var arg struct{ Title, Description string }
		if err = decodeBody(w, r, &arg); err != nil {
			return err
		}
		id, err = i.svc.ReviewerCreate(p, arg.Title, arg.Description)
	case "comment":
		var arg struct{ RecordID, Body string }
		if err = decodeBody(w, r, &arg); err != nil {
			return err
		}
		id = arg.RecordID
		err = i.svc.ReviewerComment(p, id, arg.Body)
	default:
		return core.Missing()
	}
	if err != nil {
		return err
	}
	output(w, 200, map[string]any{"recordId": id})
	return nil
}
