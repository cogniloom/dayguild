package guild

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const oauthApp = "https://app.example.test"
const oauthAccounts = "https://accounts.example.test"
const oauthLedger = "https://ledger.example.test"

var oauthPrincipal = Identity{Sub: strings.Repeat("x", 32), Email: "member@example.test", Name: "Member"}

type oauthRoundtrip func(*http.Request) (*http.Response, error)

func (rt oauthRoundtrip) RoundTrip(r *http.Request) (*http.Response, error) { return rt(r) }
func oauthFixture() *OAuth {
	return &OAuth{Origin: oauthApp, Accounts: oauthAccounts, Ledger: oauthLedger, Current: func(*http.Request) (Identity, error) { return oauthPrincipal, nil }}
}
func oauthCall(o *OAuth, path string, cookie *http.Cookie, form url.Values, auth string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", oauthApp+path, nil)
	if form != nil {
		r = httptest.NewRequest("POST", oauthApp+path, strings.NewReader(form.Encode()))
		r.Header.Set("Origin", oauthApp)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	if auth != "" {
		r.Header.Set("Authorization", "Bearer "+auth)
	}
	w := httptest.NewRecorder()
	o.Serve(w, r)
	return w
}
func oauthDestination(t *testing.T, w *httptest.ResponseRecorder, prefix string) url.Values {
	t.Helper()
	loc := w.Header().Get("Location")
	if w.Code != 303 || !strings.HasPrefix(loc, prefix+"?") || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("Unexpected handoff status %d", w.Code)
	}
	target, err := url.Parse(loc)
	if err != nil {
		t.Fatal(err)
	}
	return target.Query()
}
func TestOAuthClientInvite(t *testing.T) {
	t.Run("configured", func(t *testing.T) { checkOAuthClientInvite(t, oauthLedger) })
	t.Run("disabled", func(t *testing.T) { checkOAuthClientInvite(t, "") })
}

func checkOAuthClientInvite(t *testing.T, ledger string) {
	o := oauthFixture()
	o.Ledger = ledger
	invite := strings.Repeat("a", 64)
	w := oauthCall(o, "/guild/join?token="+invite, nil, nil, "")
	q := oauthDestination(t, w, oauthAccounts+"/dayguild/authorize")
	if len(q) != 3 || q.Get("mode") != "signup" || strings.Contains(w.Header().Get("Location"), invite) {
		t.Fatal("invitation leaked to issuer")
	}
	cookie := w.Result().Cookies()[0]
	if !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.Domain != "" || cookie.Name != oauthFlowCookie {
		t.Fatal("bad browser binding")
	}
	code := oauthRandom()
	callback := "/guild/callback?code=" + code + "&state=" + q.Get("state")
	exchanges, logins := 0, 0
	o.Client = &http.Client{Transport: oauthRoundtrip(func(r *http.Request) (*http.Response, error) {
		exchanges++
		if r.URL.String() != oauthAccounts+"/dayguild/exchange" || r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Cookie") != "" {
			t.Fatal("unexpected exchange")
		}
		var body map[string]string
		if json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 2 || body["code"] != code || oauthS256(body["code_verifier"]) != q.Get("code_challenge") {
			t.Fatal("bad verifier")
		}
		data, _ := json.Marshal(oauthPrincipal)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(data)))}, nil
	})}
	o.Login = func(w http.ResponseWriter, r *http.Request, i Identity, raw string) error {
		logins++
		if i != oauthPrincipal || raw != invite {
			t.Fatal("wrong identity or invitation")
		}
		return nil
	}
	for _, bad := range []*http.Cookie{nil, {Name: cookie.Name, Value: oauthRandom()}} {
		if oauthCall(o, callback, bad, nil, "").Code != 400 {
			t.Fatal("browser binding ignored")
		}
	}
	if oauthCall(o, callback+"&code="+code, cookie, nil, "").Code != 400 {
		t.Fatal("duplicate code accepted")
	}
	if oauthCall(o, callback+"x", cookie, nil, "").Code != 400 {
		t.Fatal("wrong state accepted")
	}
	res := oauthCall(o, callback, cookie, nil, "")
	if res.Code != 303 || res.Header().Get("Location") != "/" || res.Result().Cookies()[0].MaxAge != -1 {
		t.Fatal("session not established")
	}
	if oauthCall(o, callback, cookie, nil, "").Code != 400 || logins != 1 || exchanges != 1 {
		t.Fatal("callback reused")
	}
}
func TestOAuthClientNoRedirect(t *testing.T) {
	o := oauthFixture()
	login := oauthCall(o, "/guild/login?mode=login", nil, nil, "")
	p := oauthDestination(t, login, oauthAccounts+"/dayguild/authorize")
	attempts := 0
	o.Client = &http.Client{Transport: oauthRoundtrip(func(r *http.Request) (*http.Response, error) {
		attempts++
		return &http.Response{StatusCode: 307, Header: http.Header{"Location": {"https://different.example.test/"}}, Body: http.NoBody}, nil
	})}
	res := oauthCall(o, "/guild/callback?code="+oauthRandom()+"&state="+p.Get("state"), login.Result().Cookies()[0], nil, "")
	if attempts != 1 || res.Code != 403 {
		t.Fatal("exchange followed a redirect")
	}
}
func oauthRequest(verifier string) url.Values {
	return url.Values{"scope": {"identity"}, "client_id": {"rembero"}, "response_type": {"code"}, "code_challenge_method": {"S256"}, "code_challenge": {oauthS256(verifier)}, "redirect_uri": {oauthLedger + "/dayguild/callback"}, "state": {oauthRandom()}}
}
func oauthApprove(t *testing.T, o *OAuth, q url.Values) *httptest.ResponseRecorder {
	t.Helper()
	page := oauthCall(o, "/guild/authorize?"+q.Encode(), nil, nil, "")
	m := regexp.MustCompile(`name="approval" value="([a-zA-Z0-9_-]+)"`).FindStringSubmatch(page.Body.String())
	if len(m) != 2 || page.Code != 200 {
		t.Fatalf("approval unavailable %d", page.Code)
	}
	if !strings.Contains(page.Body.String(), "Authorize Rembero") || !strings.Contains(page.Body.String(), "shares no notes") {
		t.Fatal("missing identity consent disclosure")
	}
	// Chromium enforces these destinations when following the approval POST.
	want := "form-action 'self' " + oauthAccounts + "/dayguild/authorize " + oauthLedger + "/dayguild/callback"
	if policy := page.Header().Get("Content-Security-Policy"); !strings.HasSuffix(policy, want) {
		t.Fatalf("unexpected approval policy %q", policy)
	}
	cookie := page.Result().Cookies()[0]
	path := "/guild/approve"
	form := url.Values{"approval": {m[1]}}
	if oauthCall(o, "/guild/authorize?approval="+m[1], cookie, nil, "").Code != 400 {
		t.Fatal("GET approval allowed")
	}
	if cookie.SameSite != http.SameSiteStrictMode || oauthCall(o, path, nil, form, "").Code != 400 {
		t.Fatal("approval was not browser bound")
	}
	res := oauthCall(o, path, cookie, form, "")
	if oauthCall(o, path, cookie, form, "").Code != 400 {
		t.Fatal("approval reused")
	}
	return res
}
func oauthReverseForm(t *testing.T, o *OAuth) url.Values {
	t.Helper()
	verifier := oauthRandom()
	q := oauthRequest(verifier)
	res := oauthApprove(t, o, q)
	callback := oauthDestination(t, res, oauthLedger+"/dayguild/callback")
	if callback.Get("state") != q.Get("state") {
		t.Fatal("state was changed")
	}
	return url.Values{"grant_type": {"authorization_code"}, "client_id": {"rembero"}, "redirect_uri": {oauthLedger + "/dayguild/callback"}, "code": {callback.Get("code")}, "code_verifier": {verifier}}
}
func TestOAuthReverse(t *testing.T) {
	o := oauthFixture()
	form := oauthReverseForm(t, o)
	res := oauthCall(o, "/guild/token", nil, form, "")
	var token struct {
		Access string `json:"access_token"`
		Type   string `json:"token_type"`
	}
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &token) != nil || token.Type != "Bearer" || token.Access == "" {
		t.Fatal("missing bearer")
	}
	if oauthCall(o, "/guild/token", nil, form, "").Code != 400 {
		t.Fatal("grant reused")
	}
	if oauthCall(o, "/guild/userinfo", nil, nil, "").Code != 401 {
		t.Fatal("missing authentication")
	}
	info := oauthCall(o, "/guild/userinfo", nil, nil, token.Access)
	var identity struct {
		Identity
		Verified     bool   `json:"email_verified"`
		Confirmation string `json:"connection"`
	}
	if info.Code != 200 || json.Unmarshal(info.Body.Bytes(), &identity) != nil || identity.Identity != oauthPrincipal || !identity.Verified {
		t.Fatal("invalid identity")
	}
	if oauthCall(o, "/guild/userinfo", nil, nil, token.Access).Code != 401 {
		t.Fatal("bearer reused")
	}
	var linked string
	o.Connected = func(sub string) error { linked = sub; return nil }
	if oauthCall(o, "/guild/connected", nil, url.Values{}, token.Access).Code != 401 || linked != "" {
		t.Fatal("unconfirmed link")
	}
	if oauthCall(o, "/guild/connected", nil, url.Values{}, identity.Confirmation).Code != 204 || linked != oauthPrincipal.Sub {
		t.Fatal("confirmation failed")
	}
	if oauthCall(o, "/guild/connected", nil, url.Values{}, identity.Confirmation).Code != 401 {
		t.Fatal("replay")
	}
	form = oauthReverseForm(t, o)
	original := form.Get("code_verifier")
	form.Set("code_verifier", oauthRandom())
	if oauthCall(o, "/guild/token", nil, form, "").Code != 400 {
		t.Fatal("accepted wrong verifier")
	}
	form.Set("code_verifier", original)
	if oauthCall(o, "/guild/token", nil, form, "").Code != 400 {
		t.Fatal("failed verifier did not consume grant")
	}
}
func TestOAuthResume(t *testing.T) {
	o := oauthFixture()
	o.Current = func(*http.Request) (Identity, error) { return Identity{}, errors.New("no session") }
	q := oauthRequest(oauthRandom())
	login := oauthApprove(t, o, q)
	callback := oauthDestination(t, login, oauthAccounts+"/dayguild/authorize")
	if callback.Get("mode") != "login" || callback.Get("state") == q.Get("state") {
		t.Fatal("nested flow reused outer state")
	}
}
func TestRemberoGrantBinding(t *testing.T) {
	o := oauthFixture()
	for field, value := range map[string]string{"client_id": "loomledger", "redirect_uri": oauthLedger + "/dayguild/callback/"} {
		q := oauthRequest(oauthRandom())
		q.Set(field, value)
		if res := oauthCall(o, "/guild/authorize?"+q.Encode(), nil, nil, ""); res.Code != 400 {
			t.Fatalf("authorization accepted wrong %s", field)
		}
		form := oauthReverseForm(t, o)
		form.Set(field, value)
		if res := oauthCall(o, "/guild/token", nil, form, ""); res.Code != 400 {
			t.Fatalf("exchange accepted wrong %s", field)
		}
	}
}

func TestOAuthRequestValidation(t *testing.T) {
	o := oauthFixture()
	for name, value := range map[string]string{"redirect_uri": oauthLedger + "/dayguild/callback?other=1", "scope": "admin", "response_type": "token", "code_challenge_method": "plain", "client_id": "unknown", "code_challenge": "bad", "state": "bad", "unknown": "other"} {
		q := oauthRequest(oauthRandom())
		q.Set(name, value)
		w := oauthCall(o, "/guild/authorize?"+q.Encode(), nil, nil, "")
		if w.Code != 400 || w.Header().Get("Location") != "" {
			t.Fatal(name)
		}
	}
	wrong := httptest.NewRequest("GET", "https://wrong.example.test/guild/login?mode=login", nil)
	w := httptest.NewRecorder()
	if !o.Serve(w, wrong) || w.Code != 400 {
		t.Fatal("unexpected host accepted")
	}
	if o.Serve(httptest.NewRecorder(), httptest.NewRequest("GET", oauthApp+"/guild/me", nil)) {
		t.Fatal("unknown route handled")
	}
	if oauthCall(o, "/guild/token", nil, nil, "").Code != 405 {
		t.Fatal("method check missing")
	}
}
func TestOAuthRecords(t *testing.T) {
	o := oauthFixture()
	stale := o.issue("code", oauthRecord{}, -time.Second)
	if _, ok := o.take("code", stale, ""); ok {
		t.Fatal("expired grant accepted")
	}
	key := o.issue("code", oauthRecord{}, time.Minute)
	if _, ok := o.take("bearer", key, ""); ok {
		t.Fatal("wrong grant type")
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, ok := o.take("code", key, ""); ok {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal("grant redeemed concurrently")
	}
	for i := range oauthLimit {
		o.records[[32]byte{byte(i), byte(i >> 8)}] = oauthRecord{until: time.Now().Add(time.Minute)}
	}
	if o.issue("code", oauthRecord{}, time.Minute) != "" {
		t.Fatal("record capacity exceeded")
	}
}

func TestOAuthWithoutLedger(t *testing.T) {
	o := oauthFixture()
	o.Ledger = ""
	for _, mode := range []string{"login", "signup"} {
		w := oauthCall(o, "/guild/login?mode="+mode, nil, nil, "")
		if oauthDestination(t, w, oauthAccounts+"/dayguild/authorize").Get("mode") != mode {
			t.Fatal(mode)
		}
	}
	for path, form := range map[string]url.Values{"authorize": nil, "userinfo": nil, "approve": {}, "connected": {}, "token": {}} {
		if w := oauthCall(o, "/guild/"+path, nil, form, ""); w.Code != 404 {
			t.Errorf("%s returned %d", path, w.Code)
		}
	}
}
