package httpapi

import (
	"encoding/json"
	"github.com/cogniloom/dayguild/internal/core"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// GitHub callbacks cannot rely on the main SameSite=Strict session cookie.
// Each uses a separate HttpOnly, short-lived cookie plus one-time server state.
func (s *Server) githubCookie(w http.ResponseWriter, v string) {
	age := 600
	if v == "" {
		age = -1
	}
	http.SetCookie(w, &http.Cookie{Name: "strata_github_flow", Value: v, Path: "/api/github/", HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteLaxMode, MaxAge: age})
}
func (s *Server) githubPublic(w http.ResponseWriter, r *http.Request) bool {
	path := r.URL.Path
	if path != "/api/github/webhook" && path != "/api/github/setup/callback" && path != "/api/github/oauth/callback" && path != "/api/github/installed" {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	if s.config.GitHub == nil {
		problem(w, &core.Problem{Status: 503, Message: "GitHub integration is unavailable."})
		return true
	}
	if path == "/api/github/webhook" {
		if r.Method != "POST" {
			w.WriteHeader(405)
			return true
		}
		r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
		b, e := io.ReadAll(r.Body)
		if e != nil {
			problem(w, &core.Problem{Status: 413, Message: "Webhook exceeds 10 MB."})
			return true
		}
		duplicate, e := s.config.GitHub.Webhook(r.Header.Get("X-GitHub-Delivery"), r.Header.Get("X-GitHub-Event"), r.Header.Get("X-Hub-Signature-256"), b)
		if e != nil {
			problem(w, e)
		} else {
			write(w, 202, map[string]any{"accepted": true, "duplicate": duplicate})
		}
		return true
	}
	if r.Method != "GET" {
		w.WriteHeader(405)
		return true
	}
	if path == "/api/github/installed" {
		// installation_id is untrusted. Verification starts from an authenticated
		// local administrator and GitHub user authorization, never this parameter.
		http.Redirect(w, r, "/#github", http.StatusSeeOther)
		return true
	}
	cookie, e := r.Cookie("strata_github_flow")
	if e != nil {
		problem(w, core.Bad("Connection state expired. Sign in and start GitHub setup again."))
		return true
	}
	s.githubCookie(w, "")
	if strings.HasSuffix(path, "setup/callback") {
		e = s.config.GitHub.FinishSetup(r.Context(), r.URL.Query().Get("code"), r.URL.Query().Get("state"), cookie.Value)
	} else {
		e = s.config.GitHub.FinishConnect(r.Context(), r.URL.Query().Get("code"), r.URL.Query().Get("state"), cookie.Value)
	}
	if e != nil {
		problem(w, e)
		return true
	}
	http.Redirect(w, r, "/#github", http.StatusSeeOther)
	return true
}
func (s *Server) githubAuthenticated(w http.ResponseWriter, r *http.Request, p core.Principal) bool {
	if strings.HasPrefix(r.URL.Path, "/api/github/artifacts/") {
		if r.Method != "GET" {
			w.WriteHeader(405)
			return true
		}
		if s.config.GitHub == nil {
			problem(w, core.Missing())
			return true
		}
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/github/artifacts/"), "/")
		if len(parts) != 2 {
			problem(w, core.Bad("Invalid artifact path."))
			return true
		}
		repo, e := strconv.ParseInt(parts[0], 10, 64)
		if e != nil || repo <= 0 {
			problem(w, core.Bad("Invalid repository ID."))
			return true
		}
		target, e := s.config.GitHub.ArtifactURL(r.Context(), p, repo, parts[1])
		if e != nil {
			problem(w, e)
			return true
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		http.Redirect(w, r, target, http.StatusSeeOther)
		return true
	}

	if r.URL.Path != "/api/github/setup/start" && r.URL.Path != "/api/github/connect/start" {
		return false
	}
	if r.Method != "POST" {
		w.WriteHeader(405)
		return true
	}
	if s.config.GitHub == nil {
		problem(w, &core.Problem{Status: 503, Message: "GitHub integration is unavailable."})
		return true
	}
	if !p.IsAdmin() {
		problem(w, core.Forbidden())
		return true
	}
	b, e := body(w, r)
	if e != nil {
		problem(w, e)
		return true
	}
	if r.URL.Path == "/api/github/connect/start" {
		target, cookie, e := s.config.GitHub.StartConnect(p)
		if e != nil {
			problem(w, e)
		} else {
			s.githubCookie(w, cookie)
			write(w, 200, map[string]string{"url": target})
		}
		return true
	}
	var in struct {
		Owner    string `json:"owner"`
		Mode     string `json:"mode"`
		Security bool   `json:"security"`
	}
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.DisallowUnknownFields()
	if e = d.Decode(&in); e != nil {
		problem(w, core.Bad("Invalid GitHub setup options."))
		return true
	}
	out, cookie, e := s.config.GitHub.StartSetup(p, in.Owner, in.Mode, in.Security)
	if e != nil {
		problem(w, e)
	} else {
		s.githubCookie(w, cookie)
		write(w, 200, out)
	}
	return true
}
