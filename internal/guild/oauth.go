package guild

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"github.com/cogniloom/dayguild/internal/core"
	"html/template"
	"io"
	"mime"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Identity contains the original immutable Dayguild Accounts subject and its verified
// address. The Dayguild workspace user ID is not a substitute for Sub.
type Identity struct {
	Sub   string `json:"sub"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

// OAuth uses Dayguild Accounts for login and issues identity grants to Rembero. Login installs a Dayguild
// session without writing a response body. Current reads an existing session.
type OAuth struct {
	Origin, Accounts, Ledger string
	Connected                func(string) error
	Client                   *http.Client
	Login                    func(http.ResponseWriter, *http.Request, Identity, string) error
	Current                  func(*http.Request) (Identity, error)

	mu      sync.Mutex
	records map[[32]byte]oauthRecord
}
type oauthRecord struct {
	until                     time.Time
	browser, verifier, invite string
	ideaBoard                 string
	// Set only for the reverse handoff, including a nested sign-in.
	challenge, returnState string
	identity               Identity
	memory                 *core.GuildMemory
}

const (
	oauthFlowCookie    = "__Host-dayguild-sso"
	oauthConsentCookie = "__Host-dayguild-approval"
	oauthLimit         = 4096
	oauthFlowTTL       = 15 * time.Minute
)

var (
	oauthOrigin   = regexp.MustCompile(`^https://[a-zA-Z0-9.-]+(:[0-9]{1,5})?$`)
	oauthToken    = regexp.MustCompile(`^[a-zA-Z0-9_-]{43}$`)
	oauthSubject  = regexp.MustCompile(`^[a-zA-Z0-9_-]{32}$`)
	oauthInvite   = regexp.MustCompile(`^[a-zA-Z0-9._~-]{16,512}$`)
	oauthVerifier = regexp.MustCompile(`^[a-zA-Z0-9._~-]{43,128}$`)
	oauthState    = regexp.MustCompile(`^[a-zA-Z0-9_-]{32,128}$`)
)

func oauthValid(i Identity) bool {
	address, err := mail.ParseAddress(i.Email)
	return oauthSubject.MatchString(i.Sub) && err == nil && address.Address == i.Email && len(i.Email) <= 254 && strings.TrimSpace(i.Name) != "" && len(i.Name) <= 120
}
func oauthRandom() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("secure randomness unavailable")
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}
func oauthS256(verifier string) string {
	hash := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(hash[:])
}
func oauthEqual(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// Each grant type has its own key namespace. Unused entries are bounded even
// when clients never return. A restart invalidates all outstanding handoffs.
func (o *OAuth) issue(kind string, rec oauthRecord, ttl time.Duration) string {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.records == nil {
		o.records = make(map[[32]byte]oauthRecord)
	}
	now := time.Now()
	for k, r := range o.records {
		if !r.until.After(now) {
			delete(o.records, k)
		}
	}
	if len(o.records) >= oauthLimit {
		return ""
	}
	rec.until = now.Add(ttl)
	key := oauthRandom()
	o.records[sha256.Sum256([]byte(kind+":"+key))] = rec
	return key
}
func (o *OAuth) take(kind, key, browser string) (oauthRecord, bool) {
	if !oauthToken.MatchString(key) {
		return oauthRecord{}, false
	}
	hash := sha256.Sum256([]byte(kind + ":" + key))
	o.mu.Lock()
	defer o.mu.Unlock()
	rec, ok := o.records[hash]
	if !ok || !oauthEqual(rec.browser, browser) {
		return oauthRecord{}, false
	}
	delete(o.records, hash)
	if !rec.until.After(time.Now()) {
		return oauthRecord{}, false
	}
	return rec, true
}
func oauthCookie(w http.ResponseWriter, name, value string) {
	age := int(oauthFlowTTL.Seconds())
	if value == "" {
		age = -1
	}
	same := http.SameSiteStrictMode
	// Only the ephemeral binding must cross a top-level GET from another
	// site. Neither our session nor the provider approval cookie needs this.
	if name == oauthFlowCookie {
		same = http.SameSiteLaxMode
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: true, SameSite: same, MaxAge: age})
}
func oauthBinding(r *http.Request, name string) string {
	cookies := r.CookiesNamed(name)
	if len(cookies) != 1 || !oauthToken.MatchString(cookies[0].Value) {
		return ""
	}
	return oauthS256(cookies[0].Value)
}
func oauthJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}
func oauthFail(w http.ResponseWriter, status int) {
	code := "invalid_request"
	switch status {
	case 401:
		code = "invalid_token"
	case 403:
		code = "access_denied"
	case 503:
		code = "temporarily_unavailable"
	}
	oauthJSON(w, status, map[string]string{"error": code})
}
func oauthParams(v url.Values, names ...string) bool {
	if len(v) != len(names) {
		return false
	}
	for _, name := range names {
		if len(v[name]) != 1 || v.Get(name) == "" {
			return false
		}
	}
	return true
}
func (o *OAuth) Serve(w http.ResponseWriter, r *http.Request) bool {
	method := http.MethodGet
	ledgerOnly := false
	switch r.URL.Path {
	case "/guild/login", "/guild/join", "/guild/callback":
	case "/guild/authorize", "/guild/userinfo":
		ledgerOnly = true
	case "/guild/token", "/guild/connected", "/guild/approve":
		ledgerOnly = true
		method = http.MethodPost
	default:
		return false
	}
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	if !oauthOrigin.MatchString(o.Origin) || !oauthOrigin.MatchString(o.Accounts) || o.Accounts == o.Ledger || o.Accounts == o.Origin || (o.Ledger != "" && !oauthOrigin.MatchString(o.Ledger)) || !strings.EqualFold("https://"+r.Host, o.Origin) || r.URL.EscapedPath() != r.URL.Path {
		oauthFail(w, 400)
		return true
	}
	if ledgerOnly && o.Ledger == "" {
		oauthFail(w, http.StatusNotFound)
		return true
	}
	if r.Method != method {
		h.Set("Allow", method)
		oauthFail(w, 405)
		return true
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(r.URL.RawQuery) > 4096 {
		oauthFail(w, 400)
		return true
	}
	switch r.URL.Path {
	case "/guild/login":
		mode := q.Get("mode")
		board := q.Get("ideas")
		valid := oauthParams(q, "mode") || (oauthParams(q, "mode", "ideas") && ideaProducts[board] != "")
		if !valid || (mode != "login" && mode != "signup") {
			oauthFail(w, 400)
			break
		}
		o.begin(w, r, mode, oauthRecord{ideaBoard: board})
	case "/guild/join":
		if !oauthParams(q, "token") || !oauthInvite.MatchString(q.Get("token")) {
			oauthFail(w, 400)
			break
		}
		o.begin(w, r, "signup", oauthRecord{invite: q.Get("token")})
	case "/guild/callback":
		o.callback(w, r, q)
	case "/guild/approve":
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		if r.Header.Get("Origin") != o.Origin || r.URL.RawQuery != "" || r.ParseForm() != nil || !oauthParams(r.PostForm, "approval") {
			oauthFail(w, 400)
			return true
		}
		o.authorize(w, r, r.PostForm)
	case "/guild/authorize":
		if q.Has("approval") {
			oauthFail(w, 400)
			return true
		}
		o.authorize(w, r, q)
	case "/guild/connected":
		key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || len(r.Header.Values("Authorization")) != 1 || r.URL.RawQuery != "" || o.Connected == nil {
			oauthFail(w, 401)
			return true
		}
		rec, ok := o.take("connection", key, "")
		if !ok {
			oauthFail(w, 401)
			return true
		}
		if o.Connected(rec.identity.Sub) != nil {
			oauthFail(w, 503)
			return true
		}
		w.WriteHeader(http.StatusNoContent)
	case "/guild/token":
		o.token(w, r)
	case "/guild/userinfo":
		o.userinfo(w, r)
	}
	return true
}

func (o *OAuth) begin(w http.ResponseWriter, r *http.Request, mode string, rec oauthRecord) {
	browser := oauthRandom()
	rec.browser = oauthS256(browser)
	rec.verifier = oauthRandom()
	state := o.issue("login", rec, oauthFlowTTL)
	if state == "" {
		oauthFail(w, 503)
		return
	}
	oauthCookie(w, oauthFlowCookie, browser)
	params := url.Values{"mode": {mode}, "state": {state}, "code_challenge": {oauthS256(rec.verifier)}}
	http.Redirect(w, r, o.Accounts+"/dayguild/authorize?"+params.Encode(), http.StatusSeeOther)
}
func (o *OAuth) callback(w http.ResponseWriter, r *http.Request, q url.Values) {
	if !oauthParams(q, "code", "state") || !oauthToken.MatchString(q.Get("code")) {
		oauthFail(w, 400)
		return
	}
	rec, ok := o.take("login", q.Get("state"), oauthBinding(r, oauthFlowCookie))
	if !ok {
		oauthFail(w, 400)
		return
	}
	oauthCookie(w, oauthFlowCookie, "")
	body, _ := json.Marshal(map[string]string{"code": q.Get("code"), "code_verifier": rec.verifier})
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, o.Accounts+"/dayguild/exchange", bytes.NewReader(body))
	if err != nil {
		oauthFail(w, 503)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	// Preserve a caller-provided transport, never forward cookies or allow a
	// redirect to receive the verifier, even if the configured service redirects.
	client := http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if o.Client != nil {
		client.Transport = o.Client.Transport
		if t := o.Client.Timeout; t > 0 && t < client.Timeout {
			client.Timeout = t
		}
	}
	response, err := client.Do(req)
	if err != nil {
		oauthFail(w, 503)
		return
	}
	defer response.Body.Close()
	var i Identity
	data, err := io.ReadAll(io.LimitReader(response.Body, 4097))
	if err != nil || response.StatusCode != 200 || len(data) > 4096 || json.Unmarshal(data, &i) != nil || !oauthValid(i) || o.Login == nil || o.Login(w, r, i, rec.invite) != nil {
		oauthFail(w, 403)
		return
	}
	if rec.challenge != "" {
		o.approvalPage(w, oauthRecord{challenge: rec.challenge, returnState: rec.returnState})
		return
	}
	if ideaProducts[rec.ideaBoard] != "" {
		http.Redirect(w, r, "/guild/ideas/"+rec.ideaBoard, http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// Use an explicit same-origin navigation to obtain a Strict session cookie,
// and require an independent browser binding before issuing any reverse code.
var oauthPage = template.Must(template.New("approval").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Continue to Rembero · Dayguild</title><link rel="stylesheet" href="/oauth.css"></head>
<body><main class="oauth-card"><a class="oauth-brand" href="/"><img src="/assets/dayguild-mark.svg" alt="">Dayguild</a>
<h1>Connect Rembero?</h1><p class="intro">Rembero helps Codex remember project decisions and fixes between sessions.</p><p>Allow Dayguild to share your name, verified email and account ID to create or open your Rembero account?</p><p class="trust">This approval shares no notes or guild content. You choose project access separately in Codex. To link an existing Rembero account, start from Settings → Link Dayguild in Rembero.</p>
<form class="actions" method="post" action="/guild/approve"><input type="hidden" name="approval" value="{{.}}">
<button class="primary" type="submit">Authorize Rembero</button> <a class="recovery" href="/">Cancel</a></form></main></body></html>`))

func (o *OAuth) approvalPage(w http.ResponseWriter, rec oauthRecord) {
	browser := oauthRandom()
	rec.browser = oauthS256(browser)
	nonce := o.issue("approval", rec, oauthFlowTTL)
	if nonce == "" {
		oauthFail(w, 503)
		return
	}
	oauthCookie(w, oauthConsentCookie, browser)
	// Browsers check form-action on the 303 as well as the original POST.
	// An anonymous visitor goes to Accounts first. A signed-in member
	// returns to the fixed Rembero callback. Both origins were validated.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; font-src 'self'; img-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self' "+o.Accounts+"/dayguild/authorize "+o.Ledger+"/dayguild/callback")
	// Keep approval values out of the URL and preserve Origin on form POST.
	w.Header().Set("Referrer-Policy", "strict-origin")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = oauthPage.Execute(w, nonce)
}
func (o *OAuth) authorize(w http.ResponseWriter, r *http.Request, q url.Values) {
	if oauthParams(q, "approval") {
		rec, ok := o.take("approval", q.Get("approval"), oauthBinding(r, oauthConsentCookie))
		if !ok || o.Current == nil {
			oauthFail(w, 400)
			return
		}
		oauthCookie(w, oauthConsentCookie, "")
		identity, err := o.Current(r)
		if err != nil {
			o.begin(w, r, "login", oauthRecord{challenge: rec.challenge, returnState: rec.returnState})
			return
		}
		if !oauthValid(identity) {
			oauthFail(w, 403)
			return
		}
		code := o.issue("code", oauthRecord{challenge: rec.challenge, identity: identity}, time.Minute)
		if code == "" {
			oauthFail(w, 503)
			return
		}
		params := url.Values{"code": {code}, "state": {rec.returnState}}
		http.Redirect(w, r, o.Ledger+"/dayguild/callback?"+params.Encode(), http.StatusSeeOther)
		return
	}
	if !oauthParams(q, "response_type", "client_id", "redirect_uri", "scope", "state", "code_challenge", "code_challenge_method") ||
		q.Get("response_type") != "code" || q.Get("client_id") != "rembero" || q.Get("redirect_uri") != o.Ledger+"/dayguild/callback" ||
		q.Get("scope") != "identity" || !oauthState.MatchString(q.Get("state")) || !oauthToken.MatchString(q.Get("code_challenge")) || q.Get("code_challenge_method") != "S256" {
		oauthFail(w, 400)
		return
	}
	o.approvalPage(w, oauthRecord{challenge: q.Get("code_challenge"), returnState: q.Get("state")})
}
func (o *OAuth) token(w http.ResponseWriter, r *http.Request) {
	typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "application/x-www-form-urlencoded" || r.URL.RawQuery != "" {
		oauthFail(w, 400)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if r.ParseForm() != nil || !oauthParams(r.PostForm, "grant_type", "client_id", "redirect_uri", "code", "code_verifier") {
		oauthFail(w, 400)
		return
	}
	p := r.PostForm
	rec, ok := o.take("code", p.Get("code"), "")
	verifier := p.Get("code_verifier")
	if !ok || p.Get("client_id") != "rembero" || p.Get("grant_type") != "authorization_code" || p.Get("redirect_uri") != o.Ledger+"/dayguild/callback" ||
		!oauthVerifier.MatchString(verifier) || !oauthEqual(oauthS256(verifier), rec.challenge) {
		oauthJSON(w, 400, map[string]string{"error": "invalid_grant"})
		return
	}
	token := o.issue("bearer", oauthRecord{identity: rec.identity}, time.Minute)
	if token == "" {
		oauthFail(w, 503)
		return
	}
	oauthJSON(w, 200, map[string]any{"access_token": token, "expires_in": 60, "token_type": "Bearer", "scope": "identity"})
}
func (o *OAuth) userinfo(w http.ResponseWriter, r *http.Request) {
	auth := r.Header.Values("Authorization")
	if len(auth) == 1 && r.URL.RawQuery == "" {
		scheme, key, _ := strings.Cut(auth[0], " ")
		if strings.EqualFold(scheme, "Bearer") {
			if rec, ok := o.take("bearer", key, ""); ok {
				confirmation := o.issue("connection", oauthRecord{identity: rec.identity}, time.Minute)
				if confirmation == "" {
					oauthFail(w, 503)
					return
				}
				oauthJSON(w, 200, map[string]any{"connection": confirmation, "sub": rec.identity.Sub, "email": rec.identity.Email, "name": rec.identity.Name, "email_verified": true})
				return
			}
		}
	}
	w.Header().Set("WWW-Authenticate", `Bearer realm="Dayguild"`)
	oauthFail(w, 401)
}
