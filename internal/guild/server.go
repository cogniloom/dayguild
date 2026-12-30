// Package guild provides a fail-closed public entry point over the original
// workspace service. Only a verified subject can provision a new database.
package guild

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cogniloom/dayguild/internal/codex"
	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/httpapi"
	"github.com/cogniloom/dayguild/internal/sqlite"
)

type Mailer interface {
	Send(context.Context, string, string, string) error
}
type Config struct {
	Origin, Accounts, Ledger, Data, Downloads, PushURL, PushKey, PushToken, HostToken string
	Key                                                                               []byte
	Assets                                                                            fs.FS
	Mail                                                                              Mailer
	Client                                                                            *http.Client
	Limits                                                                            core.GuildLimits
	MaxOpen                                                                           int
	TrustedProxy                                                                      *net.IPNet
}
type instance struct {
	inactivity sync.Mutex
	svc        *core.Service
	handler    http.Handler
	refs       int
	used       time.Time
	cancel     context.CancelFunc
}
type limit struct {
	at   time.Time
	used int
}
type Server struct {
	timerWG      sync.WaitGroup
	coordination *core.CoordinationRollout
	connectCache connectReleaseCache

	insights *insights
	wake     wakeHub
	waits    chan struct{}
	links    linkStore
	c        Config
	registry *sqlite.DB
	exempt   map[string]bool // Immutable for the lifetime of the server.
	auth     *OAuth
	static   http.Handler
	mu       sync.Mutex
	identity sync.Mutex
	limits   map[string]limit
	open     map[string]*instance
	slots    chan struct{}
	streams  chan struct{}
	ctx      context.Context
	cancel   context.CancelFunc
}

var idPattern = regexp.MustCompile("^[0-9a-f]{24}$")

func validOrigin(origin string) bool {
	u, e := url.Parse(origin)
	if e != nil || u.Host == "" || u.User != nil || u.Scheme+"://"+u.Host != origin {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())
}
func derive(k []byte, scope string) []byte {
	h := hmac.New(sha256.New, k)
	h.Write([]byte("dayguild-v1/" + scope))
	return h.Sum(nil)
}
func New(c Config) (*Server, error) {
	plan, err := core.ParseCoordinationRollout(os.Getenv("DAYGUILD_COORDINATION_ROLLOUT"))
	if err != nil {
		return nil, err
	}
	if !validOrigin(c.Origin) || !oauthOrigin.MatchString(c.Accounts) || c.Accounts == c.Origin || c.Accounts == c.Ledger || (c.Ledger != "" && !validOrigin(c.Ledger)) || c.Origin == c.Ledger || len(c.Key) != 32 || c.Data == "" {
		return nil, errors.New("invalid Guild origins, data directory or key")
	}
	if c.MaxOpen == 0 {
		c.MaxOpen = 24
	}
	if c.MaxOpen < 1 || c.MaxOpen > 256 {
		return nil, errors.New("invalid Guild cache size")
	}
	if c.Limits == (core.GuildLimits{}) {
		c.Limits = core.GuildLimits{Portfolios: 1, Projects: 5, Guests: 3}
	}
	if c.Client == nil {
		c.Client = &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	if e := os.MkdirAll(c.Data, 0700); e != nil {
		return nil, e
	}
	db, e := sqlite.OpenKey(filepath.Join(c.Data, "registry.db"), derive(c.Key, "registry"))
	if e != nil {
		return nil, e
	}
	e = db.Transaction(func(tx *sqlite.Conn) error {
		for _, q := range []string{
			"CREATE TABLE IF NOT EXISTS accounts (id TEXT PRIMARY KEY, sub TEXT UNIQUE NOT NULL, email TEXT NOT NULL, name TEXT NOT NULL)",
			"CREATE TABLE IF NOT EXISTS memory_choice (account TEXT PRIMARY KEY REFERENCES accounts(id), choice TEXT NOT NULL CHECK(choice IN ('skipped','connected')))",
			"CREATE TABLE IF NOT EXISTS guilds (id TEXT PRIMARY KEY, owner TEXT UNIQUE NOT NULL REFERENCES accounts(id), name TEXT NOT NULL)",
			"CREATE TABLE IF NOT EXISTS inactivity_watch (guild TEXT PRIMARY KEY REFERENCES guilds(id) ON DELETE CASCADE, due INTEGER NOT NULL, skipped INTEGER NOT NULL DEFAULT 0)",
			"CREATE INDEX IF NOT EXISTS inactivity_due ON inactivity_watch(due)",
			"CREATE TABLE IF NOT EXISTS members (guild TEXT REFERENCES guilds(id), account TEXT REFERENCES accounts(id), PRIMARY KEY(guild,account))",
			"CREATE INDEX IF NOT EXISTS member_lookup ON members(account)",
			"CREATE TABLE IF NOT EXISTS invites (hash TEXT PRIMARY KEY,guild TEXT REFERENCES guilds(id), email TEXT NOT NULL, expires INTEGER NOT NULL, UNIQUE(guild,email))",
			"CREATE TABLE IF NOT EXISTS hosting (guild TEXT,account TEXT,token TEXT, checked INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(guild,account))",
			`CREATE TABLE IF NOT EXISTS ideas (
                id TEXT PRIMARY KEY, product TEXT NOT NULL CHECK(product IN ('dayguild','rembero')),
                author TEXT NOT NULL REFERENCES accounts(id), title TEXT NOT NULL, detail TEXT NOT NULL,
                created INTEGER NOT NULL, UNIQUE(product,title COLLATE NOCASE))`,
			"CREATE INDEX IF NOT EXISTS idea_author ON ideas(author,created)",
			"CREATE INDEX IF NOT EXISTS idea_product ON ideas(product,created)",
			`CREATE TABLE IF NOT EXISTS idea_votes (
                idea TEXT NOT NULL REFERENCES ideas(id) ON DELETE CASCADE,
                voter TEXT NOT NULL REFERENCES accounts(id), PRIMARY KEY(idea,voter))`,
			"CREATE INDEX IF NOT EXISTS idea_voter ON idea_votes(voter,idea)",
		} {
			if e := tx.Exec(q); e != nil {
				return e
			}
		}
		return migrateReviewerScopes(tx)
	})
	if e != nil {
		db.Close()
		return nil, e
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{c: c, waits: make(chan struct{}, 256), registry: db, open: map[string]*instance{}, limits: map[string]limit{}, slots: make(chan struct{}, 64), streams: make(chan struct{}, 64), ctx: ctx, cancel: cancel}
	s.coordination = plan
	if e = s.loadPlans(); e != nil {
		s.Close()
		return nil, e
	}
	static, e := httpapi.New(nil, httpapi.Config{PublicURL: c.Origin, AccountsOrigin: c.Accounts, Assets: c.Assets})
	if e != nil {
		s.Close()
		return nil, e
	}
	s.static = static.Handler()
	s.connectReleases(s.availableDownloads())
	if path := os.Getenv("DAYGUILD_INSIGHTS_SOCKET"); path != "" {
		if e := s.startInsights(path); e != nil {
			s.Close()
			return nil, e
		}
	}
	s.auth = &OAuth{Origin: c.Origin, Accounts: c.Accounts, Ledger: c.Ledger, Connected: func(sub string) error {
		return s.exec("INSERT INTO memory_choice(account,choice) SELECT id,'connected' FROM accounts WHERE sub=? ON CONFLICT(account) DO UPDATE SET choice='connected'", sub)
	}, Client: c.Client, Login: s.login, Current: s.current}
	s.timerWG.Add(1)
	go s.watchInactivity()
	go func() {
		tick := time.NewTicker(30 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-tick.C:
				s.links.Lock()
				s.links.prune(now)
				s.links.Unlock()
			}
		}
	}()
	return s, nil
}
func (s *Server) Close() {
	s.cancel()
	s.timerWG.Wait()
	if s.insights != nil {
		s.insights.http.Close()
		s.insights.wg.Wait()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, i := range s.open {
		i.cancel()
		i.svc.Store.Close()
	}
	s.registry.Close()
}
func (s *Server) rows(q string, args ...any) ([]sqlite.Row, error) {
	var rows []sqlite.Row
	e := s.registry.With(func(c *sqlite.Conn) error { var e error; rows, e = c.Query(q, args...); return e })
	return rows, e
}
func (s *Server) exec(q string, args ...any) error {
	return s.registry.With(func(c *sqlite.Conn) error { return c.Exec(q, args...) })
}
func (s *Server) acquire(gid string) (*instance, func(), error) {
	none := func() {}
	if !idPattern.MatchString(gid) {
		return nil, none, unauthorized()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.open[gid]; i != nil {
		i.refs++
		return i, s.release(i), nil
	}
	rows, e := s.rows("SELECT name,owner FROM guilds WHERE id=?", gid)
	if e != nil {
		return nil, none, e
	}
	if len(rows) != 1 {
		return nil, none, unauthorized()
	}
	if len(s.open) >= s.c.MaxOpen {
		oldest := ""
		for id, i := range s.open {
			if i.refs == 0 && (oldest == "" || i.used.Before(s.open[oldest].used)) {
				oldest = id
			}
		}
		if oldest == "" {
			return nil, none, &core.Problem{Status: 503, Message: "All active Guild slots are in use. Try again shortly."}
		}
		i := s.open[oldest]
		i.cancel()
		i.svc.Store.Close()
		delete(s.open, oldest)
	}
	limits := s.c.Limits
	limits.Unlimited = s.exempt[rows[0]["owner"].(string)]
	store, e := core.NewGuildStore(filepath.Join(s.c.Data, gid+".db"), derive(s.c.Key, "database/"+gid), limits)
	if e != nil {
		return nil, none, e
	}
	store.OnGuildWork(func(owner string) { s.wake.signal(gid + "/" + owner) })
	svc := &core.Service{Store: store, SecurityKey: derive(s.c.Key, "content/"+gid), TenantID: gid, WorkspaceName: rows[0]["name"].(string), IdentityPublicURL: s.c.Origin}
	h, e := httpapi.New(svc, httpapi.Config{PublicURL: s.c.Origin})
	if e != nil {
		store.Close()
		return nil, none, e
	}
	ctx, cancel := context.WithCancel(s.ctx)
	i := &instance{svc: svc, handler: h.Handler(), refs: 1, used: time.Now(), cancel: cancel}
	s.open[gid] = i
	go svc.RunJobs(ctx)
	go s.deliver(ctx, svc)
	return i, s.release(i), nil
}
func (s *Server) release(i *instance) func() {
	return func() { s.mu.Lock(); i.refs--; i.used = time.Now(); s.mu.Unlock() }
}
func (s *Server) secure() bool { return strings.HasPrefix(s.c.Origin, "https://") }
func (s *Server) selector() string {
	if s.secure() {
		return "__Host-dayguild"
	}
	return "dayguild"
}
func (s *Server) session(w http.ResponseWriter, r *http.Request, gid, uid string, acceptedInvite bool) error {
	rows, e := s.rows("SELECT a.name,a.email,g.owner,m.reviewer_project,m.source_access FROM accounts a JOIN members m ON m.account=a.id JOIN guilds g ON g.id=m.guild WHERE m.guild=? AND m.account=?", gid, uid)
	if e != nil {
		return e
	}
	if len(rows) != 1 {
		return core.Forbidden()
	}
	row := rows[0]
	i, release, e := s.acquire(gid)
	if e != nil {
		return e
	}
	defer release()
	member := core.GuildMember{ID: uid, Name: row["name"].(string), Email: row["email"].(string),
		ReviewerProjectID: row["reviewer_project"].(string), SourceAccess: row["source_access"].(int64) == 1}
	token, e := i.svc.GuildLogin(member, row["owner"] == uid, acceptedInvite, r.UserAgent())
	if e != nil {
		return e
	}
	for name, v := range map[string]string{s.selector(): gid, httpapi.SessionCookieName(s.secure()): token} {
		http.SetCookie(w, &http.Cookie{Name: name, Value: v, HttpOnly: true, Path: "/", MaxAge: 86400, Secure: s.secure(), SameSite: http.SameSiteLaxMode})
	}
	return nil
}
func (s *Server) login(w http.ResponseWriter, r *http.Request, id Identity, invite string) error {
	s.identity.Lock()
	defer s.identity.Unlock()
	email := strings.ToLower(strings.TrimSpace(id.Email))
	m, err := mail.ParseAddress(email)
	if err != nil || m.Address != email || len(id.Sub) != 32 || len(email) > 254 {
		return core.Forbidden()
	}
	if strings.TrimSpace(id.Name) == "" || len(id.Name) > 120 {
		id.Name = "Guild member"
	}
	if invite != "" {
		if err := s.checkReviewerInvite(invite, email); err != nil {
			return err
		}
	}
	var gid, uid string
	e := s.registry.Transaction(func(tx *sqlite.Conn) error {
		uid = core.ID()
		if e := tx.Exec("INSERT INTO accounts(id,sub,email,name) VALUES(?,?,?,?) ON CONFLICT(sub) DO UPDATE SET email=excluded.email,name=excluded.name", uid, id.Sub, email, id.Name); e != nil {
			return e
		}
		rows, e := tx.Query("SELECT id FROM accounts WHERE sub=?", id.Sub)
		if e != nil {
			return e
		}
		uid = rows[0]["id"].(string)
		if invite != "" {
			entries, e := tx.Query("SELECT guild,reviewer_project,source_access FROM invites WHERE hash=? AND email=? AND expires>?", core.HashToken(invite), email, time.Now().Unix())
			if e != nil {
				return e
			}
			if len(entries) != 1 {
				return core.Forbidden()
			}
			gid = entries[0]["guild"].(string)
			n, e := tx.Query("SELECT COUNT(*) AS n,(SELECT owner FROM guilds WHERE id=members.guild) AS owner FROM members WHERE guild=?", gid)
			if e != nil {
				return e
			}
			if !s.exempt[fmt.Sprint(n[0]["owner"])] && n[0]["n"].(int64) >= int64(s.c.Limits.Guests+1) {
				return core.Bad("This Guild is full.")
			}
			// The grant is part of the membership from its first observable
			// instant, before a local identity or browser session can exist.
			if e = tx.Exec("INSERT INTO members(guild,account,reviewer_project,source_access) VALUES(?,?,?,?)", gid, uid, entries[0]["reviewer_project"], entries[0]["source_access"]); e != nil {
				return e
			}
			return tx.Exec("DELETE FROM invites WHERE hash=?", core.HashToken(invite))
		} else {
			owned, e := tx.Query("SELECT id FROM guilds WHERE owner=? ORDER BY rowid LIMIT 1", uid)
			if e != nil {
				return e
			}
			if len(owned) == 1 {
				gid = owned[0]["id"].(string)
			} else {
				// A returning reviewer without a personal Guild should
				// land on their project, not an empty onboarding workflow.
				joined, err := tx.Query("SELECT guild FROM members WHERE account=? AND reviewer_project<>'' ORDER BY rowid LIMIT 1", uid)
				if err != nil {
					return err
				}
				if len(joined) != 0 {
					gid = joined[0]["guild"].(string)
					return nil
				}
				gid = core.ID()
				if e = tx.Exec("INSERT INTO guilds VALUES(?,?,?)", gid, uid, "My Guild"); e != nil {
					return e
				}
			}
		}
		return tx.Exec("INSERT OR IGNORE INTO members(guild,account) VALUES(?,?)", gid, uid)
	})
	if e != nil {
		return e
	}
	return s.session(w, r, gid, uid, invite != "")
}

// Hold identity across the Guild read and registry write so a fresh
// invitation cannot be accepted between them. Never hold it for mail I/O.
func (s *Server) reconcileRemovals(svc *core.Service, p core.Principal) error {
	s.identity.Lock()
	defer s.identity.Unlock()
	ids, err := svc.RemovedGuildMembers(p)
	if err != nil || len(ids) == 0 {
		return err
	}
	return s.removeMemberships(p.TenantID, ids)
}

func (s *Server) removeMemberships(gid string, ids []string) error {
	return s.registry.Transaction(func(tx *sqlite.Conn) error {
		for _, id := range ids {
			if err := tx.Exec("DELETE FROM members WHERE guild=? AND account=?", gid, id); err != nil {
				return err
			}
			if err := tx.Exec("DELETE FROM hosting WHERE guild=? AND account=?", gid, id); err != nil {
				return err
			}
		}
		return nil
	})
}

func unauthorized() error { return &core.Problem{Status: 401, Message: "Sign in to Dayguild."} }
func (s *Server) browser(r *http.Request) (*instance, core.Principal, *core.BrowserSession, func(), error) {
	empty := func() {}
	g, e := r.Cookie(s.selector())
	c, e2 := r.Cookie(httpapi.SessionCookieName(s.secure()))
	if e != nil || e2 != nil {
		return nil, core.Principal{}, nil, empty, unauthorized()
	}
	i, release, e := s.acquire(g.Value)
	if e != nil {
		return nil, core.Principal{}, nil, empty, e
	}
	p, b, e := i.svc.BrowserIdentity(c.Value)
	if e != nil {
		release()
		return nil, core.Principal{}, nil, empty, unauthorized()
	}
	return i, p, b, release, nil
}
func (s *Server) current(r *http.Request) (Identity, error) {
	_, p, _, release, e := s.browser(r)
	if e != nil {
		return Identity{}, e
	}
	defer release()
	a, e := s.rows("SELECT sub,email,name FROM accounts WHERE id=?", p.ID)
	if e != nil || len(a) != 1 {
		return Identity{}, unauthorized()
	}
	return Identity{Sub: a[0]["sub"].(string), Name: a[0]["name"].(string), Email: a[0]["email"].(string)}, nil
}
func (s *Server) invite(ctx context.Context, p core.Principal, address, project string, source bool) error {
	if !p.IsAdmin() {
		return core.Forbidden()
	}
	if s.c.Mail == nil {
		return &core.Problem{Status: 503, Message: "Invitation delivery is not configured."}
	}
	email := strings.ToLower(strings.TrimSpace(address))
	addr, e := mail.ParseAddress(email)
	if e != nil || email != addr.Address || len(email) > 254 {
		return core.Bad("Enter a valid email address.")
	}
	token := core.Secret()
	digest := core.HashToken(token)
	e = s.registry.Transaction(func(tx *sqlite.Conn) error {
		if e := tx.Exec("DELETE FROM invites WHERE expires<=?", time.Now().Unix()); e != nil {
			return e
		}
		found, e := tx.Query("SELECT 1 FROM accounts JOIN members ON members.account=accounts.id WHERE guild=? AND email=?", p.TenantID, email)
		if e != nil {
			return e
		}
		if len(found) > 0 {
			return core.Bad("Already a member.")
		}
		n, e := tx.Query("SELECT (SELECT owner FROM guilds WHERE id=?) AS owner,(SELECT COUNT(*) FROM members WHERE guild=?)+(SELECT COUNT(*) FROM invites WHERE guild=? AND email<>?) as n", p.TenantID, p.TenantID, p.TenantID, email)
		if e != nil {
			return e
		}
		if !s.exempt[fmt.Sprint(n[0]["owner"])] && n[0]["n"].(int64) >= int64(s.c.Limits.Guests+1) {
			return core.Bad("Member and pending invitation limit reached.")
		}
		return tx.Exec("INSERT OR REPLACE INTO invites(hash,guild,email,expires,reviewer_project,source_access) VALUES(?,?,?,?,?,?)", digest, p.TenantID, email, time.Now().Add(48*time.Hour).Unix(), project, source)
	})
	if e != nil {
		return e
	}
	intro := "Join the Guild with this email address."
	if project != "" {
		intro = "Join as a project reviewer to add issues, comment and review published results."
		if source {
			intro += " This invitation includes published source files."
		}
	}
	e = s.c.Mail.Send(ctx, email, "Your invitation to Dayguild", intro+" This invitation expires in 48 hours.\n\n"+s.c.Origin+"/guild/join?token="+token+"\n\nIf you did not expect this invitation, you can ignore it.")
	if e != nil {
		s.exec("DELETE FROM invites WHERE hash=?", digest)
		return &core.Problem{Status: 503, Message: "Invitation could not be sent."}
	}
	return nil
}
func (s *Server) limit(key string, n int) bool {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.limits) > 20000 {
		for k, l := range s.limits {
			if now.After(l.at) {
				delete(s.limits, k)
			}
		}
	}
	l, ok := s.limits[key]
	if !ok && len(s.limits) > 20000 {
		return false
	}
	if now.After(l.at) {
		l = limit{at: now.Add(time.Minute)}
	}
	l.used++
	s.limits[key] = l
	return l.used <= n
}
func output(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if status != 204 {
		_ = json.NewEncoder(w).Encode(v)
	}
}
func fail(w http.ResponseWriter, e error) {
	status := core.StatusOf(e)
	msg := "Service temporarily unavailable."
	if status < 500 {
		msg = e.Error()
	}
	if status == 429 {
		w.Header().Set("Retry-After", "60")
	}
	output(w, status, map[string]any{"error": msg, "status": status})
}
func busy() error {
	return &core.Problem{Status: 429, Message: "Request limit reached. Please retry shortly."}
}
func decodeBody(w http.ResponseWriter, r *http.Request, v any) error {
	typ, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if r.Method != "POST" || e != nil || typ != "application/json" {
		return core.Bad("Use POST and JSON.")
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(v) != nil || dec.Decode(new(any)) != io.EOF {
		return core.Bad("Invalid request.")
	}
	return nil
}
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'")
	if s.secure() {
		w.Header().Set("Strict-Transport-Security", "max-age=31536000")
	}
	path := r.URL.Path
	if path == "/healthz" {
		output(w, 200, map[string]string{"status": "ok"})
		return
	}
	origin, _ := url.Parse(s.c.Origin)
	if !strings.EqualFold(r.Host, origin.Host) {
		fail(w, core.Forbidden())
		return
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if s.c.TrustedProxy != nil && s.c.TrustedProxy.Contains(net.ParseIP(host)) {
		if ip := net.ParseIP(strings.TrimSpace(r.Header.Get("X-Real-Ip"))); ip != nil {
			host = ip.String()
		}
	}
	budget := 300
	if path == "/mcp" || path == "/mcp/" {
		budget = 100
	} else if path == "/guild/worker/live" || path == "/guild/worker/event" {
		// Parallel turns each poll controls and deliver progress and lease
		// heartbeats. Keep this traffic separate from browser/claim quotas.
		budget = 160 * codex.MaxParallelism
	}
	bucket := fmt.Sprint(budget)
	// Each uncached page loads dozens of JS modules. Keep their requests
	// out of the per-address budget for worker claims and member actions.
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && strings.HasPrefix(path, "/assets/") {
		bucket = "assets"
	}
	if !s.limit("address/"+host+"/"+bucket, budget) {
		fail(w, busy())
		return
	}
	slots := s.slots
	if path == "/guild/worker/claim" && r.Header.Get("Prefer") == "wait=25" {
		slots = s.waits
	}
	if path == "/api/v1/events" {
		slots = s.streams
	}
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		fail(w, busy())
		return
	}
	if !strings.HasPrefix(path, "/api/") && !strings.HasPrefix(path, "/guild/") && path != "/mcp" && path != "/mcp/" {
		if path != "/" && path != "/index.html" && path != "/site" && path != "/site/" && path != "/site.js" && path != "/site.html" && !strings.HasPrefix(path, "/assets/") && !strings.HasPrefix(path, "/favicon") && !strings.HasPrefix(path, "/icon-") && path != "/apple-touch-icon.png" && path != "/site.webmanifest" && path != "/sw.js" && path != "/offline.html" && !strings.HasSuffix(path, ".css") && !strings.HasSuffix(path, ".webmanifest") {
			http.NotFound(w, r)
			return
		}
		s.static.ServeHTTP(w, r)
		return
	}
	var event *usageEvent
	if s.insights != nil {
		if action := usageAction(path); action != "" {
			event = &usageEvent{ResponseWriter: w, usage: usage{action: action, status: 200}}
			w = event
			defer s.recordUsage(event, time.Now())
		}
	}
	if path == "/guild/login" || path == "/guild/join" || path == "/guild/callback" {
		if !s.limit("login/"+host, 30) {
			fail(w, busy())
			return
		}
	}
	if s.auth.Serve(w, r) {
		return
	}
	if r.Header.Get("Origin") != "" && r.Header.Get("Origin") != s.c.Origin {
		fail(w, core.Forbidden())
		return
	}
	if path == "/guild/link/start" {
		if e := s.startLink(w, r, host); e != nil {
			fail(w, e)
		}
		return
	}
	if path == "/guild/link/poll" {
		if e := s.pollLink(w, r); e != nil {
			fail(w, e)
		}
		return
	}
	if path == "/guild/results/verify" {
		s.verifyResult(w, r)
		return
	}
	if path == "/guild/worker/mcp" {
		s.chatMCP(w, r)
		return
	}
	if strings.HasPrefix(path, "/guild/worker/") {
		s.worker(w, r)
		return
	}
	if path == "/guild/host/claim" {
		s.hostClaim(w, r)
		return
	}
	if path == "/api/auth/login" || strings.HasPrefix(path, "/api/auth/") && path != "/api/auth/me" && path != "/api/auth/logout" || strings.HasPrefix(path, "/api/runner/") || strings.HasPrefix(path, "/api/hooks/") || strings.HasPrefix(path, "/api/identity/") {
		fail(w, core.Forbidden())
		return
	}
	bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if strings.HasPrefix(bearer, "dg.") && !strings.HasPrefix(path, "/guild/") {
		parts := strings.Split(bearer, ".")
		if len(parts) != 3 {
			fail(w, unauthorized())
			return
		}
		i, release, e := s.acquire(parts[1])
		if e != nil {
			fail(w, e)
			return
		}
		defer release()
		p, e := i.svc.Bearer(bearer)
		if e != nil {
			fail(w, e)
			return
		}
		if event != nil {
			event.user = p.ID
			event.guild = i.svc.TenantID
		}
		if !s.exempt[p.ID] && !s.limit("bearer/"+parts[1]+"/"+p.ID, 90) {
			fail(w, busy())
			return
		}
		i.handler.ServeHTTP(w, r)
		return
	}
	if path == "/mcp" || path == "/mcp/" || r.Header.Get("Authorization") != "" {
		fail(w, unauthorized())
		return
	}
	if board, ok := strings.CutPrefix(path, "/guild/ideas/"); ok {
		s.ideas(w, r, board)
		return
	}
	i, p, b, release, e := s.browser(r)
	if e != nil {
		fail(w, e)
		return
	}
	defer release()
	if event != nil {
		event.user = p.ID
		event.guild = i.svc.TenantID
	}
	if !s.exempt[p.ID] && !s.limit("account/"+p.ID, 180) {
		fail(w, busy())
		return
	}
	// Reviewers use a small, explicit browser API. Do not mount the
	// regular workspace, stream, account integrations or worker controls.
	if p.Role == "reviewer" && !reviewerRoute(path, r.Method) {
		fail(w, core.Forbidden())
		return
	}
	if !strings.HasPrefix(path, "/guild/") {
		i.handler.ServeHTTP(w, r)
		return
	}
	if r.Method == "GET" && path == "/guild/activity" {
		feed, err := i.svc.GuildActivity(p)
		if err != nil {
			fail(w, err)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		output(w, 200, feed)
		return
	}
	if r.Method == "GET" && path == "/guild/reviewer/issues" {
		if e = s.reviewerIssues(w, r, i, p); e != nil {
			fail(w, e)
		}
		return
	}
	if r.Method == "GET" && path == "/guild/link/info" {
		if e := s.linkInfo(w, r); e != nil {
			fail(w, e)
		}
		return
	}
	if r.Method == "GET" && strings.HasPrefix(path, "/guild/download/") {
		platform := strings.TrimPrefix(path, "/guild/download/")
		if s.c.Downloads == "" || downloads[platform] == "" {
			http.NotFound(w, r)
			return
		}
		if version := r.URL.Query().Get("version"); version != "" {
			file, info := s.openConnectRelease(platform, version)
			if file == nil {
				fail(w, &core.Problem{Status: http.StatusConflict, Message: "This release changed. Refresh Connected hosts and try again."})
				return
			}
			defer file.Close()
			w.Header().Set("Content-Disposition", "attachment; filename="+downloads[platform])
			http.ServeContent(w, r, platform, info.ModTime(), file)
			return
		}
		w.Header().Set("Content-Disposition", "attachment; filename="+downloads[platform])
		http.ServeFile(w, r, filepath.Join(s.c.Downloads, platform))
		return
	}
	if path == "/guild/workspaces" && r.Method == "GET" {
		if e = s.workspaces(w, r, i, p); e != nil {
			fail(w, e)
		}
		return
	}
	if path == "/guild/hosts" && r.Method == "GET" {
		hosts, err := i.svc.GuildHosts(p)
		if err != nil {
			fail(w, err)
			return
		}
		output(w, 200, map[string]any{
			"guildId": p.TenantID, "userId": p.ID, "hosts": hosts,
			"releases": s.connectReleases(s.availableDownloads()),
		})
		return
	}
	if path == "/guild/task-metrics" && r.Method == "GET" {
		values := r.URL.Query()["minutes"]
		if len(values) != 1 {
			fail(w, core.Bad("Choose a time window in minutes."))
			return
		}
		minutes, err := strconv.Atoi(values[0])
		if err != nil {
			fail(w, core.Bad("Choose a whole number of minutes."))
			return
		}
		metrics, err := i.svc.GuildTaskMetrics(p, minutes)
		if err != nil {
			fail(w, err)
			return
		}
		output(w, 200, metrics)
		return
	}
	if path == "/guild/me" && r.Method == "GET" {
		v, e := i.svc.GuildView(p)
		if e != nil {
			fail(w, e)
			return
		}
		list, e := s.rows("SELECT g.id,g.name FROM guilds g JOIN members m ON g.id=m.guild WHERE m.account=? ORDER BY g.name", p.ID)
		if e != nil {
			fail(w, e)
			return
		}
		v["guilds"] = list
		v["accounts"] = s.c.Accounts
		if p.Role == "reviewer" {
			output(w, 200, v)
			return
		}
		v["canCreateGuild"] = s.exempt[p.ID]
		v["downloads"] = s.availableDownloads()
		v["ledgerUrl"] = s.c.Ledger
		choices, err := s.rows("SELECT choice FROM memory_choice WHERE account=?", p.ID)
		if err != nil {
			fail(w, err)
			return
		}
		v["memoryChoice"] = ""
		if len(choices) == 1 {
			v["memoryChoice"] = choices[0]["choice"]
		}
		v["pushKey"] = s.c.PushKey
		output(w, 200, v)
		return
	}
	if r.Method != "POST" || r.Header.Get("Origin") != s.c.Origin || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF-Token")), []byte(b.CSRF)) != 1 {
		fail(w, core.Forbidden())
		return
	}
	if op, ok := strings.CutPrefix(path, "/guild/results/"); ok {
		if e = s.handleResults(w, r, i, p, op); e != nil {
			fail(w, e)
		}
		return
	}
	if op, ok := strings.CutPrefix(path, "/guild/reviewer/"); ok {
		if e = s.reviewerWrite(w, r, i, p, op); e != nil {
			fail(w, e)
		}
		return
	}
	if path == "/guild/workspaces" && r.Method == "POST" {
		if e = s.workspaces(w, r, i, p); e != nil {
			fail(w, e)
		}
		return
	}
	if path == "/guild/link/approve" {
		if e := s.approveLink(w, r, i, p); e != nil {
			fail(w, e)
		}
		return
	}
	if e = s.action(w, r, i, p, strings.TrimPrefix(path, "/guild/")); e != nil {
		fail(w, e)
	}
}
func (s *Server) worker(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	parts := strings.Split(token, ".")
	if !ok || len(parts) != 4 || parts[0] != "worker" || !idPattern.MatchString(parts[2]) {
		fail(w, unauthorized())
		return
	}
	key, budget := "worker/"+parts[1]+"/"+parts[2], 160
	if r.URL.Path == "/guild/worker/event" || r.URL.Path == "/guild/worker/live" {
		key += "/activity"
		budget *= codex.MaxParallelism
	}
	if !s.limit(key, budget) {
		fail(w, busy())
		return
	}
	if r.URL.Path == "/guild/worker/claim" {
		var b struct{ Mode string }
		if e := decodeBody(w, r, &b); e != nil {
			fail(w, e)
			return
		}
		s.waitForWork(w, r, parts[1], parts[2], token, b.Mode)
		return
	}
	i, release, e := s.acquire(parts[1])
	if e != nil {
		fail(w, e)
		return
	}
	defer release()
	switch r.URL.Path {
	case "/guild/worker/evidence", "/guild/worker/supply":
		var v core.GuildLocalEvidence
		if e = decodeBody(w, r, &v); e == nil {
			var state string
			if r.URL.Path == "/guild/worker/supply" {
				state, e = i.svc.GuildSupplySource(parts[2], token, claimInstallation(r.Header).ID, v)
			} else {
				state, e = i.svc.GuildLocalReview(parts[2], token, claimInstallation(r.Header).ID, v)
			}
			if e == nil {
				s.wake.signal(parts[1] + "/" + parts[2])
				output(w, 200, map[string]string{"state": state})
				return
			}
		}
	case "/guild/worker/results":
		if e = s.workerResults(w, r, i, parts[2], token); e == nil {
			return
		}
	case "/guild/worker/workspaces":
		if e = reportWorkspaces(w, r, i, parts[2], token); e == nil {
			return
		}
	case "/guild/worker/recovery":
		var reports []codex.ReceiptResult
		if e = decodeBody(w, r, &reports); e == nil {
			e = i.svc.GuildRecovery(parts[2], token, reports)
			if e == nil {
				output(w, 204, nil)
				return
			}
		}
	case "/guild/worker/live":
		var v struct{ ID, Lease string }
		if e = decodeBody(w, r, &v); e == nil {
			var cmd *codex.Control
			cmd, e = i.svc.GuildPoll(parts[2], token, v.ID, v.Lease)
			if e == nil {
				if cmd == nil {
					output(w, 204, nil)
				} else {
					output(w, 200, cmd)
				}
				return
			}
		}
	case "/guild/worker/event":
		var v codex.Event
		if e = decodeBody(w, r, &v); e == nil {
			e = i.svc.GuildEvent(parts[2], token, v)
			if e == nil {
				// A parallel worker may already be waiting for a project or
				// management slot. A terminal event releases that reservation.
				switch v.Type {
				case "result", "error", "status", "features", "thread":
					s.wake.signal(parts[1] + "/" + parts[2])
				}
				output(w, 200, map[string]bool{"ok": true})
				return
			}
		}
	default:
		e = core.Missing()
	}
	fail(w, e)
}
