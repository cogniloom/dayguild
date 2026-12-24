package httpapi

import (
	"crypto/rand"
	"encoding/base64"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cogniloom/dayguild/internal/core"
)

type oauthIntent struct {
	Input                       core.OAuthAuthorizationInput
	State, Cookie, CSRF, Client string
	Expires                     time.Time
}

func oauthRandom() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
func (s *Server) oauthRedirect(w http.ResponseWriter, r *http.Request, i *oauthIntent, code, failure string) {
	u, _ := url.Parse(i.Input.RedirectURI)
	q := u.Query()
	q.Set("iss", s.oauthConfig().Issuer)
	if i.State != "" {
		q.Set("state", i.State)
	}
	if failure != "" {
		q.Set("error", failure)
	} else {
		q.Set("code", code)
	}
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}
func (s *Server) oauthConsent(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/oauth/authorize" && r.URL.Path != "/oauth/authorize/resume" {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "same-origin")
	if !s.oauthEnabled() {
		oauthBrowserFailure(w, 404, "invalid_request")
		return true
	}
	if r.URL.Path == "/oauth/authorize" {
		if r.Method != "GET" {
			oauthBrowserFailure(w, 405, "invalid_request")
			return true
		}
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		if host == "" {
			host = r.RemoteAddr
		}
		now := time.Now()
		s.mu.Lock()
		if s.oauthAuthorizeLimits == nil {
			s.oauthAuthorizeLimits = map[string]limiter{}
		}
		for k, v := range s.oauthAuthorizeLimits {
			if now.After(v.Reset) {
				delete(s.oauthAuthorizeLimits, k)
			}
		}
		l := s.oauthAuthorizeLimits[host]
		if l.Reset.IsZero() {
			l.Reset = now.Add(time.Minute)
		}
		l.Count++
		allowed := l.Count <= 120 && (len(s.oauthAuthorizeLimits) < 10000 || s.oauthAuthorizeLimits[host].Count > 0)
		if allowed {
			s.oauthAuthorizeLimits[host] = l
		}
		s.mu.Unlock()
		if !allowed {
			oauthBrowserFailure(w, 429, "temporarily_unavailable")
			return true
		}
		if len(r.URL.RawQuery) > 16384 {
			oauthBrowserFailure(w, 400, "invalid_request")
			return true
		}
		q := r.URL.Query()
		client, err := s.Service.OAuthClient(s.oauthConfig(), q.Get("client_id"))
		if err != nil {
			oauthBrowserFailure(w, 400, "invalid_request")
			return true
		}
		valid := false
		for _, v := range client.RedirectURIs {
			if v == q.Get("redirect_uri") {
				valid = true
			}
		}
		if !valid {
			oauthBrowserFailure(w, 400, "invalid_request")
			return true
		}
		i := &oauthIntent{Input: core.OAuthAuthorizationInput{ClientID: q.Get("client_id"), RedirectURI: q.Get("redirect_uri"), Resource: q.Get("resource"), Scope: q.Get("scope"), CodeChallenge: q.Get("code_challenge")}, State: q.Get("state"), Client: client.ClientName}
		challenge, ce := base64.RawURLEncoding.DecodeString(i.Input.CodeChallenge)
		goodScope := i.Input.Scope != ""
		for _, v := range strings.Fields(i.Input.Scope) {
			if v != "mcp:read" && v != "mcp:write" {
				goodScope = false
			}
		}
		if q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || ce != nil || len(challenge) != 32 || !goodScope || i.Input.Resource != s.oauthConfig().Resource {
			s.oauthRedirect(w, r, i, "", "invalid_request")
			return true
		}
		i.Cookie = oauthBrowserBinding(r)
		i.CSRF = oauthRandom()
		i.Expires = now.Add(10 * time.Minute)
		id := oauthRandom()
		s.mu.Lock()
		if s.oauthIntents == nil {
			s.oauthIntents = map[string]*oauthIntent{}
		}
		for k, v := range s.oauthIntents {
			if now.After(v.Expires) {
				delete(s.oauthIntents, k)
			}
		}
		if len(s.oauthIntents) >= 1024 {
			s.mu.Unlock()
			oauthBrowserFailure(w, 503, "temporarily_unavailable")
			return true
		}
		s.oauthIntents[id] = i
		s.mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: "strata_oauth_intent", Value: i.Cookie, Path: "/oauth/authorize", HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteLaxMode, MaxAge: 600})
		http.Redirect(w, r, "/#oauth-login?intent="+id, 303)
		return true
	}
	if r.Method != "GET" && r.Method != "POST" {
		oauthBrowserFailure(w, 405, "invalid_request")
		return true
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	if err := r.ParseForm(); err != nil {
		oauthBrowserFailure(w, 400, "invalid_request")
		return true
	}
	id := r.Form.Get("intent")
	s.mu.Lock()
	i := s.oauthIntents[id]
	s.mu.Unlock()
	cookie, err := r.Cookie("strata_oauth_intent")
	if i == nil || time.Now().After(i.Expires) || err != nil || cookie.Value != i.Cookie {
		oauthBrowserFailure(w, 400, "invalid_request")
		return true
	}
	p, session, err := s.authenticate(r)
	if err != nil || session == nil || p.SessionID == "" || p.LinkedSession {
		http.Redirect(w, r, "/#oauth-login?intent="+url.QueryEscape(id)+"&local=1", http.StatusSeeOther)
		return true
	}
	if r.Method == "GET" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		callback, _ := url.Parse(i.Input.RedirectURI)
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; font-src 'self'; img-src 'self'; manifest-src 'self'; form-action 'self' "+callback.Scheme+"://"+callback.Host+"; frame-ancestors 'none'")
		_ = consentTemplate.Execute(w, map[string]string{"ID": id, "CSRF": i.CSRF, "Client": i.Client, "Scope": i.Input.Scope, "Identity": p.Email, "Read": oauthScope(i.Input.Scope, "mcp:read"), "Write": oauthScope(i.Input.Scope, "mcp:write")})
		return true
	}
	if r.Header.Get("Origin") != s.oauthConfig().Issuer || r.PostForm.Get("csrf") != i.CSRF {
		oauthBrowserFailure(w, 403, "invalid_request")
		return true
	}
	s.mu.Lock()
	if s.oauthIntents[id] != i {
		s.mu.Unlock()
		oauthBrowserFailure(w, 400, "invalid_request")
		return true
	}
	delete(s.oauthIntents, id)
	s.mu.Unlock()
	if r.PostForm.Get("approve") != "yes" {
		s.oauthRedirect(w, r, i, "", "access_denied")
		return true
	}
	code, err := s.Service.OAuthAuthorize(s.oauthConfig(), p, i.Input)
	if err != nil {
		s.oauthRedirect(w, r, i, "", "access_denied")
		return true
	}
	s.oauthRedirect(w, r, i, code, "")
	return true
}

func oauthScope(scope, value string) string {
	for _, v := range strings.Fields(scope) {
		if v == value {
			return "yes"
		}
	}
	return ""
}

const oauthHead = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Connect to Dayguild</title><link rel="icon" href="/favicon.ico" sizes="any"><link rel="icon" href="/favicon.svg" type="image/svg+xml"><link rel="icon" href="/favicon-32.png" type="image/png" sizes="32x32"><link rel="apple-touch-icon" href="/apple-touch-icon.png" sizes="180x180"><link rel="manifest" href="/site.webmanifest"><meta name="theme-color" content="#faf7f2"><meta name="color-scheme" content="light"><meta name="application-name" content="Dayguild"><meta name="apple-mobile-web-app-title" content="Dayguild"><link rel="stylesheet" href="/oauth.css"></head><body><main class="oauth-card"><a class="oauth-brand" href="/" aria-label="Dayguild"><img src="/assets/dayguild-mark.svg" alt=""><strong>Dayguild</strong></a>`

var consentTemplate = template.Must(template.New("consent").Parse(oauthHead + `<p class="eyebrow">App connection</p><h1>Connect {{.Client}}<br>to Dayguild</h1><p class="intro">Review what this app can do with your workspace.</p><div class="identity"><span>Signed in as</span><strong>{{.Identity}}</strong></div><section aria-labelledby="permissions"><h2 id="permissions">Requested permissions</h2><ul class="permissions">{{if .Read}}<li><span class="permission-icon" aria-hidden="true">↗</span><div><strong>Read workspace data</strong><p>View the Dayguild information your account can access.</p></div></li>{{end}}{{if .Write}}<li><span class="permission-icon" aria-hidden="true">✎</span><div><strong>Make changes in your workspace</strong><p>Create and update information within your account’s permissions.</p></div></li>{{end}}</ul></section><p class="trust">Your existing Dayguild permissions still apply. Only allow access if you trust this app.</p><form method="post" action="/oauth/authorize/resume"><input type="hidden" name="intent" value="{{.ID}}"><input type="hidden" name="csrf" value="{{.CSRF}}"><div class="actions"><button class="primary" name="approve" value="yes">Allow access</button><button name="approve" value="no">Decline</button></div></form><p class="footnote">You’ll return to {{.Client}} after choosing. To revoke access later, use the app’s disconnect option if available, or ask your Dayguild administrator.</p></main><footer>Dayguild · Your workspace, connected with care.</footer></body></html>`))
var oauthErrorTemplate = template.Must(template.New("oauth-error").Parse(oauthHead + `<p class="eyebrow">Connection interrupted</p><h1>{{.Title}}</h1><p class="intro">{{.Message}}</p><a class="recovery" href="/">Return to Dayguild</a><p class="footnote">No access was granted by this request.</p></main><footer>Dayguild · Secure app connections</footer></body></html>`))

func oauthBrowserFailure(w http.ResponseWriter, status int, code string) {
	title, message := "We couldn’t connect this app", "This request is invalid or has expired. Return to the app and start the connection again."
	if code == "temporarily_unavailable" {
		title, message = "Please try again shortly", "Dayguild can’t start this connection right now. Wait a moment, then return to the app and try again."
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; font-src 'self'; img-src 'self'; manifest-src 'self'; frame-ancestors 'none'; base-uri 'none'")
	w.WriteHeader(status)
	_ = oauthErrorTemplate.Execute(w, map[string]string{"Title": title, "Message": message})
}

// Reuse the browser binding so starting another authorization does not invalidate
// pending intents in other tabs. Only accept the random token format we issue.
func oauthBrowserBinding(r *http.Request) string {
	if c, err := r.Cookie("strata_oauth_intent"); err == nil {
		if b, err := base64.RawURLEncoding.DecodeString(c.Value); err == nil && len(b) == 32 && len(c.Value) == 43 {
			return c.Value
		}
	}
	return oauthRandom()
}
