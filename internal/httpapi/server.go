package httpapi

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/githubapp"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"
)

type Config struct {
	SharedConfigPath string
	AccountsOrigin   string
	PublicURL        string
	RunnerToken      string
	WebhookSecret    string
	Assets           fs.FS
	GitHub           *githubapp.Service
}
type session struct {
	UserID      string
	UserVersion int64
	CSRF        string
	Expires     time.Time
}

const maxLoginLimiters = 10000

type limiter struct {
	Count int
	Reset time.Time
}
type asset struct {
	raw, gzip  []byte
	mime, etag string
}
type Server struct {
	oauthIntents         map[string]*oauthIntent
	oauthAuthorizeLimits map[string]limiter
	todoistHTTPClient    *http.Client
	sharedConfig         *SharedIntegrationConfig
	Service              *core.Service
	config               Config
	mu                   sync.Mutex
	limits               map[string]limiter
	loginSlots           chan struct{}
	assets               map[string]asset
	secure               bool
}

func New(svc *core.Service, c Config) (*Server, error) {
	u, e := url.Parse(c.PublicURL)
	if e != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") || u.Path != "" && u.Path != "/" {
		return nil, fmt.Errorf("PUBLIC_URL must be an absolute http(s) origin")
	}
	c.PublicURL = strings.TrimRight(c.PublicURL, "/")
	if svc != nil {
		svc.IdentityPublicURL = c.PublicURL
	}
	tenantID := ""
	if svc != nil {
		tenantID = svc.TenantID
	}
	sharedConfig, err := loadSharedConfig(c.SharedConfigPath, tenantID)
	if err != nil {
		return nil, err
	}
	s := &Server{sharedConfig: sharedConfig, Service: svc, config: c, limits: map[string]limiter{}, assets: map[string]asset{}, loginSlots: make(chan struct{}, 4), secure: u.Scheme == "https"}
	if c.Assets != nil {
		e = fs.WalkDir(c.Assets, ".", func(p string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if d.IsDir() {
				return nil
			}
			raw, e := fs.ReadFile(c.Assets, p)
			if e != nil {
				return e
			}
			var z bytes.Buffer
			g := gzip.NewWriter(&z)
			_, _ = g.Write(raw)
			_ = g.Close()
			h := sha256.Sum256(raw)
			ext := path.Ext(p)
			ct := mime.TypeByExtension(ext)
			// Keep these public asset types stable on minimal Linux images.
			switch ext {
			case ".webmanifest":
				ct = "application/manifest+json"
			case ".ico":
				ct = "image/x-icon"
			case ".png":
				ct = "image/png"
			case ".css":
				ct = "text/css; charset=utf-8"
			case ".webp":
				ct = "image/webp"
			case ".woff2":
				ct = "font/woff2"
			case ".svg":
				ct = "image/svg+xml"
			}
			if ct == "" {
				ct = "application/octet-stream"
			}
			s.assets["/"+p] = asset{raw, z.Bytes(), ct, fmt.Sprintf(`W/"%x"`, h[:12])}
			return nil
		})
		if e != nil {
			return nil, e
		}
	}
	return s, nil
}
func (s *Server) Handler() http.Handler { return http.HandlerFunc(s.serve) }
func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func problem(w http.ResponseWriter, e error) {
	status := core.StatusOf(e)
	message := e.Error()
	if status >= 500 {
		slog.Error("request failed", "error", e)
		message = "The server could not complete the request. Check the current state before retrying."
	}
	write(w, status, map[string]any{"error": message, "status": status})
}
func body(w http.ResponseWriter, r *http.Request) (json.RawMessage, error) {
	if ct, _, e := mime.ParseMediaType(r.Header.Get("Content-Type")); e != nil || ct != "application/json" {
		return nil, &core.Problem{Status: 415, Message: "Use Content-Type: application/json."}
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	b, e := io.ReadAll(r.Body)
	if e != nil {
		var oversized *http.MaxBytesError
		if errors.As(e, &oversized) {
			return nil, &core.Problem{Status: 413, Message: "Request body exceeds 2 MB."}
		}
		return nil, core.Bad("The request body could not be read completely.")
	}
	if !json.Valid(b) {
		return nil, core.Bad("Request must contain valid JSON.")
	}
	return b, nil
}
func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if v := recover(); v != nil {
			slog.Error("HTTP panic recovered", "panic", v)
			write(w, 500, map[string]string{"error": "Unexpected server error."})
		}
	}()
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	external := ""
	if s.config.AccountsOrigin != "" {
		// Only the hosted Guild shell plays content from a project owner's gateway.
		external = " https://*.workers.dev"
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; manifest-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:"+external+"; media-src 'self'"+external+"; font-src 'self'; connect-src 'self'"+external+"; base-uri 'none'; frame-ancestors 'none'; form-action 'self' https://github.com")
	if s.config.AccountsOrigin != "" && (r.URL.Path == "/" || r.URL.Path == "/index.html") {
		// A form navigation must send Origin so Accounts can validate sign-out.
		w.Header().Set("Referrer-Policy", "strict-origin")
		w.Header().Set("Content-Security-Policy", w.Header().Get("Content-Security-Policy")+" "+s.config.AccountsOrigin+"/dayguild/logout")
	}
	if s.secure {
		w.Header().Set("Strict-Transport-Security", "max-age=31536000")
	}
	if s.oauthPublic(w, r) {
		return
	}
	if s.oauthConsent(w, r) {
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != s.config.PublicURL {
		problem(w, &core.Problem{Status: 403, Message: "Origin is not allowed."})
		return
	}
	if s.sharedIntake(w, r) {
		return
	}
	if s.githubPublic(w, r) {
		return
	}
	if r.URL.Path == "/healthz" {
		write(w, 200, map[string]any{"status": "ok", "revision": s.Service.Store.Revision()})
		return
	}
	if r.URL.Path == "/mcp" || r.URL.Path == "/mcp/" {
		s.mcp(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/runner/") {
		s.runner(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/hooks/") {
		s.hook(w, r)
		return
	}
	if s.identityPublic(w, r) {
		return
	}
	if r.URL.Path == "/api/auth/login" {
		s.login(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		w.Header().Set("Cache-Control", "no-store")
		p, session, e := s.authenticate(r)
		if e != nil {
			problem(w, e)
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" && session != nil {
			if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF-Token")), []byte(session.CSRF)) != 1 {
				problem(w, &core.Problem{Status: 403, Message: "CSRF validation failed. Refresh and retry."})
				return
			}
		}
		if s.githubAuthenticated(w, r, p) {
			return
		}
		switch r.URL.Path {
		case "/api/auth/me":
			if r.Method != "GET" {
				w.WriteHeader(405)
				return
			}
			csrf := ""
			if session != nil {
				csrf = session.CSRF
			}
			write(w, 200, map[string]any{"user": p, "csrf": csrf})
			return
		case "/api/auth/logout":
			if r.Method != "POST" {
				w.WriteHeader(405)
				return
			}
			if p.SessionID != "" {
				if e := s.Service.RevokeBrowserSession(p, p.SessionID); e != nil {
					problem(w, e)
					return
				}
			}
			http.SetCookie(w, &http.Cookie{Name: SessionCookieName(s.secure), Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteStrictMode})
			write(w, 200, map[string]bool{"ok": true})
			return
		case "/api/v1/assets/download":
			s.sharedDownload(w, r, p)
			return
		case "/api/v1/bootstrap":
			if r.Method != "GET" {
				w.WriteHeader(405)
				return
			}
			v, e := s.Service.Bootstrap(p)
			if e != nil {
				problem(w, e)
			} else {
				write(w, 200, v)
			}
			return
		case "/api/v1/events":
			if r.Method != "GET" {
				w.WriteHeader(405)
				return
			}
			s.events(w, r)
			return
		case "/api/v1/schema":
			if r.Method != "GET" {
				w.WriteHeader(405)
				return
			}
			write(w, 200, Tools(p))
			return
		}
		prefix := "/api/v1/commands/"
		if strings.HasPrefix(r.URL.Path, prefix) {
			if r.Method != "POST" {
				w.Header().Set("Allow", "POST")
				w.WriteHeader(405)
				return
			}
			data, e := body(w, r)
			if e != nil {
				problem(w, e)
				return
			}
			v, e := s.execute(r.Context(), p, strings.TrimPrefix(r.URL.Path, prefix), data)
			if e != nil {
				problem(w, e)
			} else {
				if observer, ok := w.(interface{ ObserveBaseID(string) }); ok {
					switch result := v.(type) {
					case *core.Record:
						observer.ObserveBaseID(result.BaseID)
					case *core.Base:
						if result.Kind == "project" {
							observer.ObserveBaseID(result.ID)
						}
					}
				}
				write(w, 200, v)
			}
			return
		}
		problem(w, core.Missing())
		return
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		w.WriteHeader(405)
		return
	}
	assetPath := r.URL.Path
	if assetPath == "/site" || assetPath == "/site/" {
		assetPath = "/site.html"
	}
	a, ok := s.assets[assetPath]
	if !ok {
		if r.URL.Path == "/" {
			a, ok = s.assets["/index.html"]
		}
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", a.mime)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", a.etag)
	w.Header().Set("Vary", "Accept-Encoding")
	if matchesETag(r.Header.Values("If-None-Match"), a.etag) {
		w.WriteHeader(304)
		return
	}
	data := a.raw
	if acceptsGzip(r.Header.Values("Accept-Encoding")) {
		data = a.gzip
		w.Header().Set("Content-Encoding", "gzip")
	}
	if r.Method != "HEAD" {
		_, _ = w.Write(data)
	}
}
func (s *Server) execute(ctx context.Context, p core.Principal, op string, data json.RawMessage) (any, error) {
	if op == "todoist.get" || op == "todoist.list" {
		return s.Service.SharedCommand(p, op, data)
	}
	if op == "todoist.reconcile" {
		return s.todoistReconcile(p, data)
	}
	if op == "todoist.export" {
		return s.todoistExport(ctx, p, data)
	}
	if strings.HasPrefix(op, "iam.") {
		return s.Service.AccessCommand(p, op, data)
	}
	if strings.HasPrefix(op, "security.") {
		if op == "security.password" || op == "security.mfa.begin" || op == "security.mfa.disable" || op == "security.mfa.confirm" {
			if !s.securityAttempt(p.ID) {
				return nil, &core.Problem{Status: 429, Message: "Too many account-security attempts. Retry in one minute."}
			}
			select {
			case s.loginSlots <- struct{}{}:
				defer func() { <-s.loginSlots }()
			default:
				return nil, &core.Problem{Status: 429, Message: "Account security is busy. Retry shortly."}
			}
		}
		return s.Service.SecurityCommand(p, op, data)
	}
	if strings.HasPrefix(op, "github.") {
		if s.config.GitHub == nil {
			return nil, &core.Problem{Status: 503, Message: "GitHub integration is not configured on this server."}
		}
		return s.config.GitHub.Execute(ctx, p, op, data)
	}
	switch op {
	case "users.save", "tokens.create", "tokens.delete":
		return s.Service.AuthCommand(p, op, data)
	case "bases.create":
		return s.Service.TemplateCommand(p, data)
	default:
		return s.Service.ExecuteContext(ctx, p, op, data)
	}
}
func (s *Server) authenticate(r *http.Request) (core.Principal, *session, error) {
	if value := r.Header.Get("Authorization"); strings.HasPrefix(value, "Bearer ") {
		p, e := s.Service.Bearer(strings.TrimPrefix(value, "Bearer "))
		p.TenantID = s.Service.TenantID
		return p, nil, e
	}
	cookie, e := r.Cookie(SessionCookieName(s.secure))
	if e != nil {
		return core.Principal{}, nil, &core.Problem{Status: 401, Message: "Sign in to continue."}
	}
	p, stored, e := s.Service.BrowserIdentity(cookie.Value)
	if e != nil {
		return p, nil, e
	}
	return p, &session{UserID: stored.UserID, UserVersion: stored.UserVersion, CSRF: stored.CSRF, Expires: time.Unix(stored.Expires, 0)}, nil
}
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		w.WriteHeader(405)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	b, e := body(w, r)
	if e != nil {
		problem(w, e)
		return
	}
	var a struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if e = json.Unmarshal(b, &a); e != nil || len(a.Email) > 255 || len(a.Password) > 1024 || len(a.Code) > 80 {
		problem(w, core.Bad("Invalid sign-in request."))
		return
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	key := host + "/" + strings.ToLower(strings.TrimSpace(a.Email))
	now := time.Now()
	s.mu.Lock()
	for k, v := range s.limits {
		if now.After(v.Reset) {
			delete(s.limits, k)
		}
	}
	limit, exists := s.limits[key]
	blocked := !exists && len(s.limits) >= maxLoginLimiters
	if !blocked {
		if limit.Reset.IsZero() {
			limit.Reset = now.Add(time.Minute)
		}
		limit.Count++
		s.limits[key] = limit
		blocked = limit.Count > 8
	}
	s.mu.Unlock()
	if blocked {
		w.Header().Set("Retry-After", "60")
		problem(w, &core.Problem{Status: 429, Message: "Too many sign-in attempts. Retry after one minute."})
		return
	}
	select {
	case s.loginSlots <- struct{}{}:
		defer func() { <-s.loginSlots }()
	default:
		problem(w, &core.Problem{Status: 429, Message: "Sign-in is busy. Retry shortly."})
		return
	}
	u, e := s.Service.LoginWithFactor(a.Email, a.Password, a.Code)
	if e != nil {
		problem(w, e)
		return
	}
	token, stored, e := s.Service.NewBrowserSession(u, r.UserAgent())
	if e != nil {
		problem(w, e)
		return
	}
	sess := session{UserID: u.ID, UserVersion: u.Version, CSRF: stored.CSRF, Expires: time.Unix(stored.Expires, 0)}
	s.mu.Lock()
	delete(s.limits, key)
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: SessionCookieName(s.secure), Value: token, Path: "/", MaxAge: 86400, HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteStrictMode})
	write(w, 200, map[string]any{"user": core.Principal{ID: u.ID, Name: u.Name, Email: u.Email, Role: u.Role}, "csrf": sess.CSRF})
}
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	f, ok := w.(http.Flusher)
	if !ok {
		w.WriteHeader(500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	ch, unsubscribe := s.Service.Store.Subscribe()
	defer unsubscribe()
	var sent int64
	projectState := func() {
		if rev := s.Service.Store.ProjectRevision(); rev > sent {
			fmt.Fprintf(w, "event: project-state\ndata: %d\n\n", rev)
			sent = rev
		}
	}
	projectState()
	fmt.Fprintf(w, "event: revision\ndata: %d\n\n", s.Service.Store.Revision())
	f.Flush()
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case rev := <-ch:
			if _, _, e := s.authenticate(r); e != nil {
				return
			}
			projectState()
			fmt.Fprintf(w, "event: revision\ndata: %d\n\n", rev)
			f.Flush()
		case <-ticker.C:
			if _, _, e := s.authenticate(r); e != nil {
				return
			}
			_, _ = fmt.Fprint(w, ": keepalive\n\n")
			f.Flush()
		}
	}
}
func (s *Server) runner(w http.ResponseWriter, r *http.Request) {
	if s.config.RunnerToken == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+s.config.RunnerToken)) != 1 {
		problem(w, &core.Problem{Status: 401, Message: "Invalid runner credential."})
		return
	}
	if r.Method != "POST" {
		w.WriteHeader(405)
		return
	}
	b, e := body(w, r)
	if e != nil {
		problem(w, e)
		return
	}
	var result any
	switch r.URL.Path {
	case "/api/runner/claim":
		var a struct {
			Worker string `json:"worker"`
		}
		if e = json.Unmarshal(b, &a); e == nil {
			result, e = s.Service.Claim(a.Worker)
		}
	case "/api/runner/update":
		var a core.RunUpdate
		if e = json.Unmarshal(b, &a); e == nil {
			result, e = s.Service.UpdateRun(a)
		}
	default:
		e = core.Missing()
	}
	if e != nil {
		problem(w, e)
	} else {
		write(w, 200, result)
	}
}
func (s *Server) hook(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		w.WriteHeader(405)
		return
	}
	if s.config.WebhookSecret == "" {
		problem(w, core.Forbidden())
		return
	}
	b, e := body(w, r)
	if e != nil {
		problem(w, e)
		return
	}
	mac := hmac.New(sha256.New, []byte(s.config.WebhookSecret))
	_, _ = mac.Write(b)
	expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(expected), []byte(r.Header.Get("X-Hub-Signature-256"))) {
		problem(w, core.Forbidden())
		return
	}
	if r.Header.Get("X-GitHub-Event") != "push" {
		write(w, 202, map[string]string{"status": "ignored: only push events are supported"})
		return
	}
	var a struct {
		Ref        string `json:"ref"`
		After      string `json:"after"`
		Deleted    bool   `json:"deleted"`
		Repository struct {
			CloneURL string `json:"clone_url"`
		} `json:"repository"`
	}
	if e = json.Unmarshal(b, &a); e != nil {
		problem(w, core.Bad("Invalid webhook payload."))
		return
	}
	if a.Deleted {
		write(w, 202, map[string]string{"status": "ignored: branch deleted"})
		return
	}
	v, e := s.Service.WebhookRun(strings.TrimPrefix(r.URL.Path, "/api/hooks/"), a.Repository.CloneURL, a.Ref, a.After, r.Header.Get("X-GitHub-Delivery"))
	if e != nil {
		problem(w, e)
	} else {
		write(w, 202, v)
	}
}
func (s *Server) Reap(ctx context.Context) {
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if e := s.Service.ReapRuns(); e != nil {
				slog.Error("reap runs", "error", e)
			}
		}
	}
}

func (s *Server) securityAttempt(user string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	key := "security/" + user
	for k, v := range s.limits {
		if now.After(v.Reset) {
			delete(s.limits, k)
		}
	}
	v, exists := s.limits[key]
	if !exists && len(s.limits) >= maxLoginLimiters {
		return false
	}
	if v.Reset.IsZero() {
		v.Reset = now.Add(time.Minute)
	}
	v.Count++
	s.limits[key] = v
	return v.Count <= 8
}
