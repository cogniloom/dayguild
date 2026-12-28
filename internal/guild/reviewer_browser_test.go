package guild

import (
	"context"
	"crypto/rand"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/web"
)

// Use the same opt-in browser runner as TestBrowserMembership, with
// independent owner/reviewer browser contexts and a disposable Guild.
func TestBrowserProjectReviewer(t *testing.T) {
	module := os.Getenv("DAYGUILD_PLAYWRIGHT")
	if module == "" {
		t.Skip("opt in with DAYGUILD_PLAYWRIGHT")
	}
	assets, err := fs.Sub(web.Assets, "public")
	if err != nil {
		t.Fatal(err)
	}
	for _, viewport := range []string{"desktop", "mobile"} {
		t.Run(viewport, func(t *testing.T) {
			shots := os.Getenv("DAYGUILD_SCREENSHOTS")
			if shots == "" {
				shots = t.TempDir()
			}
			if err := os.MkdirAll(shots, 0700); err != nil {
				t.Fatal(err)
			}
			listener := httptest.NewUnstartedServer(nil)
			origin := "http://" + listener.Listener.Addr().String()
			key := make([]byte, 32)
			if _, err := rand.Read(key); err != nil {
				t.Fatal(err)
			}
			mail := make(reviewerBrowserMail, 1)
			s, err := New(Config{Data: t.TempDir(), Origin: origin, Accounts: oauthAccounts, Assets: assets, Key: key, Mail: mail})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			owner := memberFixture(t, s, "a", "")
			for step, answer := range []string{"Studio", "Develop a game", "Unreal Engine", "Station Drift", "Dawn only", "Playtest completed", "confirm"} {
				owner.call("/guild/setup", fmt.Sprintf(`{"step":%d,"answer":%q}`, step, answer), "", 200)
			}
			svc, other := reviewerBase(t, s, owner, "", "PRIVATE")
			boot, err := svc.Bootstrap(owner.p)
			if err != nil {
				t.Fatal(err)
			}
			var project string
			for _, b := range boot["bases"].([]*core.Base) {
				if b.Name == "Station Drift" {
					project = b.ID
				}
			}
			if project == "" {
				t.Fatal("missing test project")
			}
			issue := func(base, title, status string) *core.Record {
				return reviewerCmd(t, svc, owner, "records.save", core.Record{
					BaseID: base, Kind: "task", Status: status, Priority: "normal", Title: title,
				}).(*core.Record)
			}
			issue(other.ID, "Confidential roadmap", "backlog")
			issue(project, "Adjust controller sensitivity", "planned")
			issue(project, "Balance footsteps in the atrium", "active")
			issue(project, "Check subtitles during the opening scene", "backlog")
			target := issue(project, "Retune corridor lighting and ambience", "review")
			revision := seedReviewResults(t, s, owner, project, target.ID)

			// Substitute only verified identities and mail delivery. Both the
			// invitation and redemption use the actual registry and sessions.
			listener.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Host == listener.Listener.Addr().String() {
					switch r.URL.Path {
					case "/fixture/owner":
						for _, cookie := range owner.cookies {
							http.SetCookie(w, cookie)
						}
						http.Redirect(w, r, "/#base/"+project, http.StatusSeeOther)
						return
					case "/fixture/reviewer":
						select {
						case token := <-mail:
							id := Identity{Sub: strings.Repeat("b", 32), Email: "reviewer@example.test", Name: "Studio reviewer"}
							if err := s.login(w, r, id, token); err != nil {
								t.Error(err)
								http.Error(w, "login failed", 500)
								return
							}
							http.Redirect(w, r, "/", http.StatusSeeOther)
						default:
							http.Error(w, "missing invitation", 404)
						}
						return
					}
				}
				s.ServeHTTP(w, r)
			})
			listener.Start()
			defer listener.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "node", "-e", reviewerBrowserScript, module, origin, viewport, shots, project, target.ID, revision, owner.p.TenantID)
			out, err := cmd.CombinedOutput()
			t.Logf("%s", out)
			if err != nil {
				t.Fatal(err)
			}
			result := reviewerCmd(t, svc, owner, "records.get", map[string]string{"id": target.ID}).(map[string]any)["record"].(*core.Computed)
			if result.Status != "review" {
				t.Fatal("reviewer approval closed the issue")
			}
		})
	}
}

type reviewerBrowserMail chan string

func (m reviewerBrowserMail) Send(_ context.Context, email, _, body string) error {
	_, token, ok := strings.Cut(body, "/guild/join?token=")
	if !ok || email != "reviewer@example.test" || len(strings.Fields(token)) == 0 {
		return fmt.Errorf("unexpected invitation mail")
	}
	select {
	case m <- strings.Fields(token)[0]:
		return nil
	default:
		return fmt.Errorf("duplicate invitation")
	}
}

const reviewerBrowserScript = `
const [mod,base,viewport,shots,project,issue,revision,guild]=process.argv.slice(1)
const {chromium,request}=require(mod)
const assert=require('node:assert/strict')
const mobile=viewport==='mobile'
;(async()=>{
 const browser=await chromium.launch({headless:true,args:['--disable-background-networking','--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1']})
 const errors=[]
 const opts={viewport:mobile?{width:390,height:844}:{width:1400,height:920},isMobile:mobile,hasTouch:mobile,serviceWorkers:'block'}
 const owner=await browser.newContext(opts),guest=await browser.newContext(opts)
 const admin=await owner.newPage(),page=await guest.newPage()
 const fileCheck=await request.newContext({baseURL:base})
 for(const p of [admin,page]){
  p.setDefaultTimeout(8000)
  p.on('pageerror',err=>errors.push(err.message))
  p.on('response',r=>{if(r.status()>=400)errors.push(r.status()+' '+new URL(r.url()).pathname)})
  p.on('console',m=>{if(['warning','error'].includes(m.type())&&!m.text().includes('Service Worker registration blocked'))errors.push(m.text().slice(0,200))})
  await p.context().route('**/*',async route=>{
   const url=new URL(route.request().url())
   if(url.origin===base)return route.continue()
   // Intercept the simulated storage origin locally. The real app still
   // has to issue a valid read capability and pass the server callback.
   if(url.hostname.endsWith('.workers.dev') && url.pathname==='/v1/file'){
    const check=await fileCheck.post('/guild/results/verify',{data:{guildId:guild,token:url.searchParams.get('t')}})
    if(check.status()!==204){errors.push('read verification failed');return route.abort()}
    if(route.request().resourceType()==='image'){
     return route.fulfill({contentType:'image/png',body:Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=','base64')})
    }
    return route.fulfill({contentType:'application/octet-stream',headers:{'Content-Disposition':'attachment; filename="playtest.zip"'},body:'local build fixture'})
   }
   errors.push('unexpected external request '+url.hostname)
   await route.abort()
  })
 }
 const snapshot=async(p,name)=>{
  await p.evaluate(()=>document.fonts.ready)
  await p.screenshot({path:shots+'/'+viewport+'-'+name+'.png',animations:'disabled'})
  assert.equal(new URL(p.url()).origin,base)
  assert.match(await p.title(),/Dayguild/)
  const body=await p.locator('body').innerText()
  assert.ok(body.length>30)
  assert.doesNotMatch(body,/Unhandled Runtime Error|Internal Server Error|Unable to open the workspace/)
  assert.ok(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1),'horizontal overflow in '+name)
  if(p===page){
   assert.doesNotMatch(body,/Project PRIVATE|Confidential roadmap|Connected hosts|Manual agents|Project Portfolio|Dawn|Members & invites|a@example.test/)
   assert.equal(await p.locator('[data-nav],[data-result-action],[data-storage]').count(),0)
  }
  console.log(name,await p.title())
 }
 const top=page.locator('dialog[open]').last()
 const expectResponse=(p,path)=>p.waitForResponse(r=>new URL(r.url()).pathname===path&&r.request().method()==='POST')
 const unrelated=[]
 page.on('request',req=>{
  const path=new URL(req.url()).pathname
  if(path.startsWith('/api/v1/')||path.startsWith('/guild/')&&!/^\/guild\/(me$|reviewer\/|results\/)/.test(path))unrelated.push(path)
 })
 try{
  await admin.goto(base+'/fixture/owner')
  await admin.locator('[data-action=invite-reviewer]').click()
  const form=admin.locator('form[data-op=invite]')
  const scope=form.locator('select[name=projectId]'),source=form.locator('input[name=sourceAccess]')
  await form.waitFor()
  assert.equal(await scope.inputValue(),project)
  assert.ok(!await source.isChecked())
  await source.check()
  await scope.selectOption('/')
  assert.ok(await source.isHidden())
  await scope.selectOption(project)
  assert.ok(!await source.isChecked())
  await form.locator('input[name=email]').fill('reviewer@example.test')
  await form.evaluate(el=>el.scrollIntoView({block:'center'}))
  await snapshot(admin,'invite')
  const invited=expectResponse(admin,'/guild/invite')
  await form.getByRole('button',{name:'Send invitation'}).click()
  const response=await invited
  assert.equal(response.status(),200)
  assert.deepEqual(response.request().postDataJSON(),{email:'reviewer@example.test',projectId:project,sourceAccess:false})
  await page.goto(base+'/fixture/reviewer')
  const root=page.locator('[data-reviewer]')
  await root.locator('[data-issue="'+issue+'"]').waitFor()
  assert.equal(await root.locator('h1').innerText(),'Station Drift')
  assert.equal(await root.locator('[data-issue]').count(),4)
  await snapshot(page,'issues')
  await admin.evaluate(async recordId=>{
   const {command}=await import('/assets/api.js')
   await command('comments.create',{recordId,body:'@reviewers Check the exit lighting.'})
  },issue)
  await root.locator('[data-refresh]').click()
  await root.locator('[data-mention]').waitFor()
  const search=root.getByRole('searchbox')
  await search.fill('Confidential')
  assert.equal(await root.locator('[data-issue]').count(),0)
  await search.fill('corridor')
  assert.equal(await root.locator('[data-issue]').count(),1)
  await root.locator('[data-issue]').click()
  await top.locator('[data-result="'+revision+'"]').waitFor()
  await top.getByText('@reviewers Check the exit lighting.').waitFor()
  await top.locator('[data-close]').click()
  await root.locator('[data-mention]').waitFor({state:'hidden'})

  await root.locator('[data-new-issue]').click()
  await top.locator('[name=title]').fill('Door sound cuts out on entry')
  await top.locator('[name=description]').fill('Walk into the west corridor from the atrium.')
  const created=expectResponse(page,'/guild/reviewer/create')
  await top.locator('[data-save]').click()
  const {recordId}=await (await created).json()
  assert.ok(recordId)
  await top.locator('[data-add-comment]').click()
  await top.locator('textarea[name=body]').fill('Also happens on the return trip.')
  await top.locator('[data-save]').click()
  await top.getByText('Also happens on the return trip.').waitFor()
  await snapshot(page,'comment')
  await top.locator('[data-close]').click()
  await page.reload()
  await root.locator('[data-issue="'+recordId+'"]').click()
  await top.getByText('Also happens on the return trip.').waitFor()
  await top.locator('[data-close]').click()

  await root.locator('[data-tab=ready]').click()
  const result=root.locator('[data-result="'+revision+'"]')
  await result.click()
  await top.locator('[data-review=approve]').waitFor()
  assert.equal(await top.locator('[data-result-action]').count(),0)
  assert.doesNotMatch(await top.locator('.pr-files').innerText(),/Source files|\.diff\b/)
  await snapshot(page,'revision')
  const image=top.locator('.pr-file').filter({hasText:/image ·/}).first()
  await image.locator('[data-open-file]').click()
  await page.waitForFunction(()=>document.querySelector('[data-primary] img')?.naturalWidth>0)
  await top.locator('[data-compare]').selectOption({index:1})
  await page.waitForFunction(()=>document.querySelector('[data-compare-view] img')?.naturalWidth>0)
  assert.equal(await top.locator('[data-preview] img').count(),2)
  await top.locator('[data-review=comment]').click()
  assert.ok(await top.locator('[name=pin]').isChecked())
  await top.locator('textarea[name=body]').fill('The exit is visible now.')
  const feedback=expectResponse(page,'/guild/results/review')
  await top.locator('[data-save]').click()
  const posted=await feedback
  assert.equal(posted.status(),200)
  assert.ok(posted.request().postDataJSON().fileId)
  await page.locator('dialog[open]').waitFor({state:'hidden'})
  await page.reload()
  await root.locator('[data-tab=ready]').click()
  await result.click()
  await top.getByText('The exit is visible now.').waitFor()
  await top.locator('[data-review=approve]').click()
  const approved=expectResponse(page,'/guild/results/review')
  await top.locator('[data-save]').click()
  assert.equal((await approved).status(),200)
  await result.waitFor({state:'hidden'})
  await root.locator('[data-tab=builds]').click()
  await result.locator('[data-state=approved]').waitFor()
  await snapshot(page,'builds')
  await result.click()
  const build=top.locator('.pr-file').filter({hasText:'Verified build'}).first()
  const downloading=page.waitForEvent('download')
  await build.locator('[data-download]').click()
  const download=await downloading
  assert.equal(await download.failure(),null)
  assert.equal(download.suggestedFilename(),'playtest.zip')
  await top.locator('[data-close]').click()
  await root.locator('[data-tab=issues]').click()
  await root.locator('[data-issue="'+issue+'"]').waitFor()
  assert.equal(await root.locator('[data-issue]').count(),5)
  const preference=expectResponse(page,'/guild/results/preferences')
  await root.locator('[data-pref]').selectOption('mute')
  assert.equal((await preference).status(),200)
  await page.reload()
  await root.locator('[data-pref]').waitFor()
  assert.equal(await root.locator('[data-pref]').inputValue(),'mute')
  assert.deepEqual(unrelated,[])
  assert.deepEqual(errors,[])
 }catch(err){
  console.error(errors)
  for(const [p,label] of [[admin,'owner'],[page,'guest']]){
   await p.screenshot({path:shots+'/'+viewport+'-'+label+'-error.png'}).catch(()=>{})
   console.log(label,(await p.locator('body').innerText()).slice(-900))
  }
  throw err
 }finally{await fileCheck.dispose();await browser.close()}
})().catch(err=>{console.error(err);process.exit(1)})
`
