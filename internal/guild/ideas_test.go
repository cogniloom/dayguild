package guild

import (
	"bytes"
	"encoding/json"
	"github.com/cogniloom/dayguild/web"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func ideaCall(a *testMember, path string, form url.Values, origin string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", oauthApp+path, nil)
	if form != nil {
		r = httptest.NewRequest("POST", oauthApp+path, strings.NewReader(form.Encode()))
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for _, c := range a.cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	a.s.ServeHTTP(w, r)
	return w
}

func TestGatewayIdeas(t *testing.T) {
	home := t.TempDir()
	s := fixtureGateway(t, home)
	a := memberFixture(t, s, "a", "")
	b := memberFixture(t, s, "b", "")
	if a.p.TenantID == b.p.TenantID {
		t.Fatal("expected independent guilds")
	}
	const board = "/guild/ideas/dayguild"
	const other = "/guild/ideas/rembero"
	form := url.Values{"action": {"create"}, "title": {"  Show   all milestones "}, "detail": {"Add a cross-project report with a <strong>summary</strong>."}, "share": {"yes"}, "csrf": {a.csrf}}
	if w := ideaCall(a, board, form, oauthApp); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := ideaCall(a, board, form, oauthApp); w.Code != 400 {
		t.Fatal("duplicate")
	}
	idRows, e := s.rows("SELECT id FROM ideas")
	if e != nil || len(idRows) != 1 {
		t.Fatal(e)
	}
	id := idRows[0]["id"].(string)
	public := ideaCall(b, board, nil, "").Body.String()
	if !strings.Contains(public, "Show all milestones") || !strings.Contains(public, "&lt;strong&gt;") || strings.Contains(public, "a@example.test") || strings.Contains(public, a.p.TenantID) || strings.Contains(public, a.p.ID) || strings.Contains(public, "#ZgotmplZ") {
		t.Fatal("unexpected board projection")
	}
	guest := &testMember{s: s}
	for _, view := range []string{ideaCall(guest, board, nil, "").Body.String(), ideaCall(a, other, nil, "").Body.String(), ideaCall(b, board+"?filter=mine", nil, "").Body.String()} {
		if strings.Contains(view, "Show all milestones") {
			t.Fatal("unexpected visibility")
		}
	}
	vote := url.Values{"action": {"vote"}, "id": {id}, "csrf": {b.csrf}}
	if ideaCall(b, other, vote, oauthApp).Code != 404 || ideaCall(guest, board, vote, oauthApp).Code != 401 || ideaCall(b, board, vote, "").Code != 403 || ideaCall(a, board, vote, oauthApp).Code != 403 {
		t.Fatal("account and product scope")
	}
	for i := 0; i < 2; i++ {
		if ideaCall(b, board, vote, oauthApp).Code != 303 {
			t.Fatal("vote")
		}
	}
	page := ideaCall(b, board+"?filter=voted&q=MILESTONE", nil, "").Body.String()
	if !strings.Contains(page, "<strong>2</strong>") || !strings.Contains(page, "Remove vote for") {
		t.Fatal("vote count")
	}
	vote.Set("action", "unvote")
	if ideaCall(b, board, vote, oauthApp).Code != 303 {
		t.Fatal("unvote")
	}
	vote.Set("action", "withdraw")
	if ideaCall(b, board, vote, oauthApp).Code != 403 {
		t.Fatal("ownership")
	}
	s.Close()
	s = fixtureGateway(t, home)
	defer s.Close()
	a = memberFixture(t, s, "a", "")
	if !strings.Contains(ideaCall(a, board, nil, "").Body.String(), "<strong>1</strong>") {
		t.Fatal("persistence")
	}
	vote.Set("csrf", a.csrf)
	if ideaCall(a, board, vote, oauthApp).Code != 303 {
		t.Fatal("withdraw")
	}
	for _, q := range []string{"SELECT id FROM ideas", "SELECT idea FROM idea_votes"} {
		if rows, e := s.rows(q); len(rows) != 0 || e != nil {
			t.Fatal("withdrawal should remove votes", e)
		}
	}
	form.Set("csrf", a.csrf)
	form.Del("share")
	if ideaCall(a, other, form, oauthApp).Code != 400 {
		t.Fatal("explicit sharing required")
	}
	if ideaCall(a, "/guild/ideas/unknown", nil, "").Code != 404 {
		t.Fatal("unexpected product")
	}
}

func TestOAuthIdeas(t *testing.T) {
	for product := range ideaProducts {
		o := oauthFixture()
		start := oauthCall(o, "/guild/login?mode=login&ideas="+product, nil, nil, "")
		params := oauthDestination(t, start, oauthAccounts+"/dayguild/authorize")
		o.Client = &http.Client{Transport: oauthRoundtrip(func(_ *http.Request) (*http.Response, error) {
			data, _ := json.Marshal(oauthPrincipal)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(data)))}, nil
		})}
		o.Login = func(http.ResponseWriter, *http.Request, Identity, string) error { return nil }
		res := oauthCall(o, "/guild/callback?code="+oauthRandom()+"&state="+params.Get("state"), start.Result().Cookies()[0], nil, "")
		if res.Code != 303 || res.Header().Get("Location") != "/guild/ideas/"+product {
			t.Fatal("return destination lost")
		}
	}
	if oauthCall(oauthFixture(), "/guild/login?mode=login&ideas=other", nil, nil, "").Code != 400 {
		t.Fatal("expected a registered product")
	}
}

func TestBrowserIdeas(t *testing.T) {
	mod := os.Getenv("DAYGUILD_PLAYWRIGHT")
	if mod == "" {
		t.Skip("set DAYGUILD_PLAYWRIGHT for browser tests")
	}
	shots := os.Getenv("DAYGUILD_SCREENSHOTS")
	if shots == "" {
		shots = t.TempDir()
	}
	if e := os.MkdirAll(shots, 0700); e != nil {
		t.Fatal(e)
	}
	listener := httptest.NewUnstartedServer(nil)
	origin := "http://" + listener.Listener.Addr().String()
	assets, _ := fs.Sub(web.Assets, "public")
	s, e := New(Config{Data: t.TempDir(), Key: bytes.Repeat([]byte{7}, 32), Assets: assets, Origin: origin, Accounts: oauthAccounts, Ledger: oauthLedger})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	listener.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fixture/a" || r.URL.Path == "/fixture/b" {
			name := filepath.Base(r.URL.Path)
			if e := s.login(w, r, Identity{strings.Repeat(name, 32), name + "@example.test", "Person " + name}, ""); e != nil {
				t.Error(e)
			}
			http.Redirect(w, r, "/guild/ideas/dayguild", http.StatusSeeOther)
			return
		}
		s.ServeHTTP(w, r)
	})
	listener.Start()
	defer listener.Close()
	cmd := exec.Command("node", "-e", ideasBrowser, mod, origin, shots)
	if output, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("%v %s", e, output)
	}
}

const ideasBrowser = `
const [mod,base,shots]=process.argv.slice(1)
const assert=require('node:assert/strict')
;(async()=>{
 const b=await require(mod).chromium.launch({headless:true,args:['--disable-background-networking']})
 try {
 const errors=[]
 const page=async (name,width)=>{
  const p=await b.newPage({viewport:{width,height:890}})
  p.setDefaultTimeout(4500)
  p.on('response',resp=>{if(resp.status()>=400)errors.push(resp.status()+' '+resp.url())})
  p.on('pageerror',err=>errors.push(err.message))
  p.on('console',m=>{if(m.type()==='error')errors.push(m.text())})
  await p.goto(base+'/fixture/'+name)
  return p
 }
 const a=await page('a',1280)
 const c=await page('b',390)
 const shot=async(p,name)=>{
  await p.evaluate(()=>document.fonts.ready)
  await p.screenshot({path:shots+'/'+name+'.png'})
  assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth))
 }
 for(const product of ['dayguild','rembero']){
  const path=base+'/guild/ideas/'+product
  await a.goto(path)
  await a.locator('.composer summary').click()
  await a.locator('[name=title]').fill('Add a weekly digest')
  await a.locator('[name=detail]').fill('Send a short summary every Friday so I can catch up before the weekly planning meeting.')
  await a.locator('[name=share]').check()
  await a.locator('.composer button').click()
  await a.locator('article').waitFor()
  await shot(a,product+'-owner')
  await c.goto(path)
  await c.locator('.vote').click()
  await c.locator('.vote[aria-pressed=true]').waitFor()
  assert.equal(await c.locator('.vote strong').textContent(),'2')
  await shot(c,product+'-vote')
  await c.getByRole('link',{name:'My votes'}).click()
  await c.locator('[name=q]').fill('weekly')
  await c.getByRole('button',{name:'Search'}).click()
  await c.locator('.vote').click()
  await c.locator('.empty').waitFor()
  await a.reload()
  assert.equal(await a.locator('.vote strong').textContent(),'1')
  await a.locator('article summary').click()
  await a.locator('button[value=withdraw]').click()
  await a.locator('.empty').waitFor()
 }
 assert.deepEqual(errors,[])
 }finally{await b.close()}
})().catch(err=>{console.error(err);process.exitCode=1})
`
