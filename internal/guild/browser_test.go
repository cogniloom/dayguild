package guild

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cogniloom/dayguild/web"
)

// Set DAYGUILD_PLAYWRIGHT to the path of a local Playwright module with
// Chromium installed. DAYGUILD_SCREENSHOTS optionally preserves the captures.
// Every viewport gets its own loopback server and disposable data directory.
func TestBrowserConnect(t *testing.T) {
	runBrowserFixture(t, "connect")
}

func TestBrowserHosts(t *testing.T) { runBrowserFixture(t, "hosts") }

func TestBrowserSources(t *testing.T) { runBrowserFixture(t, "sources") }

func TestBrowserSite(t *testing.T) { runBrowserFixture(t, "site") }

func TestBrowserDecisions(t *testing.T) { runBrowserFixture(t, "decisions") }

func TestBrowserLinkedReview(t *testing.T) { runBrowserFixture(t, "linked-review") }

func TestBrowserTaskFiles(t *testing.T) { runBrowserFixture(t, "task-files") }

func TestBrowserDecisionInbox(t *testing.T) { runBrowserFixture(t, "decision-inbox") }

func TestBrowserSpecialistHiring(t *testing.T) { runBrowserFixture(t, "specialist-hiring") }

func TestBrowserInactivity(t *testing.T) { runBrowserFixture(t, "inactivity") }

func TestBrowserAutomaticRecovery(t *testing.T) { runBrowserFixture(t, "recovery") }

func TestBrowserAttentionVolume(t *testing.T) { runBrowserFixture(t, "attention-volume") }

func TestBrowserFirstGoal(t *testing.T)        { runBrowserFixture(t, "first-goal") }
func TestBrowserOverviewActivity(t *testing.T) { runBrowserFixture(t, "overview-activity") }
func TestBrowserNotificationFeed(t *testing.T) { runBrowserFixture(t, "notification-feed") }

func TestBrowserDawnActions(t *testing.T) { runBrowserFixture(t, "dawn-actions") }

func TestBrowserWorkspaceCheck(t *testing.T) { runBrowserFixture(t, "workspace-check") }

func TestBrowserDelegation(t *testing.T) { runBrowserFixture(t, "delegation") }

func TestBrowserAttention(t *testing.T) { runBrowserFixture(t, "attention") }

func TestBrowserWorkActivity(t *testing.T) { runBrowserFixture(t, "work-activity") }

func TestBrowserPausedPrerequisite(t *testing.T) { runBrowserFixture(t, "paused-prerequisite") }

func TestBrowserProjectPause(t *testing.T) { runBrowserFixture(t, "project-pause") }

func TestBrowserDawn(t *testing.T) { runBrowserFixture(t, "dawn") }

func TestBrowserDawnChat(t *testing.T) { runBrowserFixture(t, "dawn-chat") }

func TestBrowserMembership(t *testing.T) {
	runBrowserFixture(t, "membership")
}

func runBrowserFixture(t *testing.T, flow string) {
	t.Helper()
	module := os.Getenv("DAYGUILD_PLAYWRIGHT")
	if module == "" {
		t.Skip("opt in with DAYGUILD_PLAYWRIGHT")
	}
	assets, e := fs.Sub(web.Assets, "public")
	if e != nil {
		t.Fatal(e)
	}
	for _, viewport := range []string{"desktop", "mobile"} {
		t.Run(viewport, func(t *testing.T) {
			home := t.TempDir()
			screenshots := os.Getenv("DAYGUILD_SCREENSHOTS")
			if screenshots == "" {
				screenshots = home
			}
			if e := os.MkdirAll(screenshots, 0700); e != nil {
				t.Fatal(e)
			}
			for _, name := range []string{"darwin-arm64.zip", "linux-amd64.tar.gz", "windows-amd64.zip", "windows-arm64.zip"} {
				if e := os.WriteFile(filepath.Join(home, name), []byte("test fixture"), 0600); e != nil {
					t.Fatal(e)
				}
				if flow == "hosts" {
					sum := fmt.Sprintf("%x", sha256.Sum256([]byte("test fixture")))
					releaseFile(t, filepath.Join(home, name+".version"), "2.1.0 "+sum+"\n")
					releaseFile(t, filepath.Join(home, name+".sha256"), sum+"  "+name+"\n")
				}
			}
			listener := httptest.NewUnstartedServer(nil)
			origin := "http://" + listener.Listener.Addr().String()
			key := make([]byte, 32)
			if _, e := rand.Read(key); e != nil {
				t.Fatal(e)
			}
			server, e := New(Config{Data: home, Downloads: home, Origin: origin, Accounts: oauthAccounts, Ledger: oauthLedger, Assets: assets, Key: key, Mail: &messageSink{}})
			if e != nil {
				t.Fatal(e)
			}
			defer server.Close()
			if flow == "hosts" {
				owner := memberFixture(t, server, "x", "")
				owner.call("/guild/invite", `{"email":"b@example.test"}`, "", 200)
				guest := memberFixture(t, server, "b", server.c.Mail.(*messageSink).invites[0])
				guest.reportHost(guest.link(), "de99ceb78d612735cc4c94fd634cce12", "darwin-arm64", "2.1.0", false, 204)
				owner.call("/guild/invite", `{"email":"y@example.test"}`, "", 200)
				waiting := memberFixture(t, server, "y", server.c.Mail.(*messageSink).invites[1])
				waiting.call("/guild/pair", `{"mode":"byos"}`, "", 200)
			}
			// Only the test handler substitutes a synthetic verified identity. All
			// sessions, CSRF checks, link codes and worker claims use the real service.
			listener.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/guild/login" && r.Host == listener.Listener.Addr().String() {
					if err := server.login(w, r, Identity{Sub: strings.Repeat("x", 32), Email: "demo@example.test", Name: "Demo member"}, ""); err != nil {
						t.Error(err)
						http.Error(w, "fixture login failed", 500)
						return
					}
					http.Redirect(w, r, "/", http.StatusSeeOther)
					return
				}
				server.ServeHTTP(w, r)
			})
			listener.Start()
			defer listener.Close()
			deadline := 50 * time.Second
			if flow == "overview-activity" {
				deadline = 90 * time.Second
			}
			ctx, cancel := context.WithTimeout(context.Background(), deadline)
			defer cancel()
			// A single script argument can exceed the platform's argument size limit.
			cmd := exec.CommandContext(ctx, "node", "-", module, origin, viewport, screenshots, flow)
			cmd.Stdin = strings.NewReader(browserScript)
			out, e := cmd.CombinedOutput()
			t.Logf("%s", out)
			if e != nil {
				t.Fatal(e)
			}
		})
	}
}

const browserScript = `
const [mod,base,viewport,shots,flow]=process.argv.slice(2)
const {chromium,request}=require(mod)
const assert=require('node:assert/strict')
const mobile=viewport==='mobile'
;(async()=>{
 const browser=await chromium.launch({headless:true,args:['--disable-background-networking','--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1']})
 const ctx=await browser.newContext({viewport:mobile?{width:390,height:844}:{width:1400,height:920},isMobile:mobile,hasTouch:mobile,serviceWorkers:'allow'})
 const api=await request.newContext({baseURL:base})
 const errors=[]
 const page=await ctx.newPage()
 // Optional documentation figures use the disposable Guild and synthetic provider.
 const illustrate=process.env.DAYGUILD_MANUAL_CAPTURE==='1'
 const figure=async(name,locator)=>{
   if(!illustrate)return
   await page.evaluate(()=>document.fonts.ready)
   await locator.screenshot({path:shots+'/figure-'+name+'.png',animations:'disabled'})
 }
 page.setDefaultTimeout(10000)
 await ctx.route('**/*',route=>new URL(route.request().url()).origin===base?route.continue():route.abort())
 page.on('pageerror',err=>errors.push(err.message))
 page.on('response',r=>{if(r.status()>=400 && !(r.status()===401&&r.url()===base+'/guild/me'))errors.push(r.status()+' '+new URL(r.url()).pathname)})
 page.on('console',m=>{if(['warning','error'].includes(m.type())&&!m.text().includes('401'))errors.push(m.text().slice(0,200))})
 const snapshot=async name=>{
   await page.evaluate(()=>document.fonts.ready)
   if(illustrate)await page.locator('.toast.success').waitFor({state:'hidden'})
   await page.screenshot({path:shots+'/'+viewport+'-'+name+'.png'})
   assert.equal(new URL(page.url()).origin,base)
   assert.match(await page.title(),/Dayguild/)
   const body=await page.locator('body').innerText()
   assert.ok(body.length>30)
   assert.doesNotMatch(body,/Unhandled Runtime Error|Internal Server Error/)
   assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=window.innerWidth+1))
   console.log(name,await page.title())
 }
 const post=async(path,data,token)=>{
   const response=await api.post('/guild/'+path,{data,headers:token?{Authorization:'Bearer '+token}:{}})
   assert.equal(response.status(),200,path+' returned '+response.status())
   return response.json()
 }
 const dawnProject=async()=>{
   // A successful chat response alone is not evidence that a project exists.
   await page.goto(base+'/#dawn/chat')
   const composer=page.locator('form[data-op=chat]')
   await composer.locator('textarea[name=text]').fill('New project. Mobile app only. Name: Atlas')
   const creation=page.waitForResponse(r=>r.url()===base+'/guild/chat'&&r.request().method()==='POST')
   await composer.getByRole('button',{name:'Send to Dawn'}).click()
   const response=await creation
   assert.equal(response.status(),200)
   const {jobId,projectId}=await response.json()
   assert.ok(jobId&&projectId)
   const receipt=page.locator('[data-run="'+jobId+'"]')
   const openProject=receipt.locator('a[href="#base/'+projectId+'"]')
   await openProject.waitFor()
   await openProject.scrollIntoViewIfNeeded()
   await snapshot('project-receipt')
   await openProject.click()
   await page.locator('[data-page-head] h1').filter({hasText:'Atlas'}).waitFor()
   assert.equal(new URL(page.url()).hash,'#base/'+projectId)
   const refreshed=await page.evaluate(()=>fetch('/api/v1/bootstrap').then(r=>r.json()))
   const matches=refreshed.bases.filter(b=>b.kind==='project'&&b.name==='Atlas')
   assert.deepEqual(matches.map(b=>b.id),[projectId])
   assert.match(matches[0].description,/Mobile app only/)
   assert.ok(refreshed.views.some(v=>v.baseId===projectId&&v.type==='board'))
   // Follow an actual agent assignment from its issue to the same run in Dawn.
   await page.locator('[data-action=new-item]').first().click()
   const editor=page.locator('dialog[open]')
   await editor.locator('input[name=title]').fill('Prepare event schedule')
   await editor.locator('input[name=assignees][value=dawn]').check()
   await editor.getByRole('button',{name:'Create work item'}).click()
   await editor.waitFor({state:'detached'})
   const task=await page.evaluate(async()=>{
     const g=await fetch('/guild/me').then(r=>r.json())
     return g.jobs.find(j=>j.kind==='task'&&j.agentId==='dawn'&&j.input.includes('Prepare event schedule'))
   })
   assert.ok(task?.recordId)
   await page.goto(base+'/#record/'+task.recordId)
   const statusPanel=page.locator('.record-agent-activity')
   await statusPanel.waitFor()
   assert.match(await statusPanel.innerText(),/Dawn · Waiting for connection/)
   const taskURL=await statusPanel.getByRole('link').getAttribute('href')
   assert.equal(taskURL,'#dawn/run/'+task.id)
   await snapshot('task-progress')
   await editor.locator('[data-close]').click()
   await page.goto(base+'/'+taskURL)
   const assignment=page.locator('[data-run="'+task.id+'"]')
   await assignment.waitFor()
   assert.match(await assignment.innerText(),/Prepare event schedule/)
   assert.match(await page.locator('[data-overview]').innerText(),/Blocked/)
   await snapshot('dawn-assignment')
   assert.deepEqual(errors,[])
 }
 const connectStudio=async()=>{
   // Set up through the normal authenticated APIs. TestBrowserConnect exercises
   // the individual pairing and setup screens.
   const link=await post('link/start',{})
   await page.locator('[data-nav=dawn]').first().waitFor({state:'attached'})
   await page.evaluate(async id=>{
     const {request}=await import('/assets/api.js')
     await request('/guild/link/approve','POST',{id,consent:true,pairBackground:true})
     for(const [step,answer] of ['Studio','Plan a product launch','Team brief','Atlas','Leo, Iris, Mira','Pilot plan','confirm'].entries()){
       await request('/guild/setup','POST',{step,answer})
     }
     await request('/guild/memory-skip','POST',{})
   },link.id)
   const {token}=await post('link/poll',{id:link.id},link.secret)
   const state=()=>page.evaluate(()=>fetch('/guild/me').then(r=>r.json()))
   const claim=()=>post('worker/claim',{mode:'byos'},token)
   const login=await claim()
   assert.equal(login.kind,'login')
   const rateLimits=flow==='hosts'?{primary:{usedPercent:100,windowDurationMins:300,resetsAt:1}}:undefined
   await post('worker/event',{id:login.id,lease:login.lease,type:'status',connected:true,rateLimits},token)
   const finish=({id,lease},outcome,text)=>post('worker/event',{id,lease,type:'result',outcome,text},token)
   return {token,state,claim,finish}
 }
 const sources=async()=>{
   const {token}=await connectStudio()
   const {atlas,harbor}=await page.evaluate(async()=>{
     const {command}=await import('/assets/api.js')
     const boot=await fetch('/api/v1/bootstrap').then(r=>r.json())
     const {fieldAccess,canPause,...atlas}=boot.bases.find(b=>b.name==='Atlas')
     const harbor=await command('bases.save',{...atlas,id:'',version:0,name:'Harbor',prefix:'HBR'})
     return {atlas:atlas.id,harbor:harbor.id}
   })
   const installationId='39da7cf0ed6849a7a4fdc29a45a028a7'
   const data={installationId,sources:[{id:'b'.repeat(64),label:'studio/atlas'},{id:'c'.repeat(64),label:'studio/harbor'},{id:'d'.repeat(64),label:'spare'}]}
   const report=async(bound=[],isolation=true)=>{
     const response=await api.post('/guild/worker/workspaces',{data:{...data,bound},headers:{
       Authorization:'Bearer '+token,'X-Dayguild-Installation':installationId,'X-Dayguild-Platform':'linux-amd64',
       'X-Dayguild-Parallelism':'2','X-Dayguild-Workspaces':'1','X-Dayguild-Isolation':isolation?'1':'0'
     }})
     assert.equal(response.status(),200)
     return (await response.json()).links
   }
   await page.reload()
   await page.goto(base+'/#sources/'+harbor)
   const panel=page.locator('.project-sources')
   await panel.locator('details[open]').waitFor()
   assert.match(await panel.innerText(),/dayguild execution sources OWNER\/REPO/)
   assert.match(await panel.innerText(),/dayguild execution isolation on/)
   await snapshot('project-folders-setup')
   await panel.locator('summary').click()
   await report()
   await panel.getByRole('button',{name:'Refresh'}).click()
   const bulk=panel.getByRole('button',{name:'Link 2 matches'})
   await bulk.waitFor()
   assert.equal(await panel.locator('article').first().getAttribute('data-source-project'),harbor)
   assert.ok(await panel.evaluate(el=>el.scrollWidth<=el.clientWidth+1))
   await snapshot('project-folders')
   const modal=page.locator('dialog[open]')
   const select=panel.getByLabel('Folder for Atlas')
   await select.selectOption({index:3})
   assert.equal(await bulk.count(),0)
   await panel.getByRole('button',{name:'Link folder to Atlas'}).click()
   assert.match(await modal.innerText(),/spare/)
   await modal.getByText('Cancel').click()
   assert.equal((await report()).length,0)
   await select.selectOption({index:1})
   await bulk.click()
   assert.match(await modal.innerText(),/Codex may edit files/)
   assert.match(await modal.innerText(),/Private copy per issue/)
   await modal.evaluate(el=>Promise.all(el.getAnimations().map(anim=>anim.finished)))
   await snapshot('project-folder-review')
   await modal.getByRole('button',{name:'Link 2 folders'}).click()
   await panel.getByText(/2 links saved/).waitFor()
   assert.equal(await panel.getByText('Waiting for Connect').count(),2)
   const links=await report()
   assert.equal(links.length,2)
   assert.ok(links.some(l=>l.projectId===atlas&&l.sourceId===data.sources[0].id))
   assert.ok(links.some(l=>l.projectId===harbor&&l.sourceId===data.sources[1].id))
   assert.ok(links.every(l=>l.isolated))
   const confirmed=links.map(({projectId,sourceId})=>({projectId,sourceId,kind:'managed'}))
   await report(confirmed)
   await panel.getByRole('button',{name:'Refresh'}).click()
   await panel.getByText(/2 of 2 ready/).waitFor()
   await snapshot('project-folders-ready')
   await report([],false)
   await panel.getByRole('button',{name:'Refresh'}).click()
   await panel.getByText(/0 of 2 ready/).waitFor()
   assert.equal(await panel.getByText('Mode changed').count(),2)
   await report(confirmed)
   await panel.getByRole('button',{name:'Refresh'}).click()
   await panel.getByText(/2 of 2 ready/).waitFor()
   await panel.getByRole('button',{name:'Unlink folder from Atlas'}).click()
   await modal.getByRole('button',{name:'Unlink folder'}).click()
   await panel.getByText('Folder unlinked.').waitFor()
   assert.equal((await report()).length,1)
   // A concurrent project pause must also dismiss any open permission dialog.
   await panel.getByRole('button',{name:'Unlink folder from Harbor'}).click()
   await modal.waitFor()
   await page.evaluate(async id=>{
     const {command}=await import('/assets/api.js')
     const {projectPauseUpdate}=await import('/assets/types.js')
     const boot=await fetch('/api/v1/bootstrap').then(r=>r.json())
     await command('bases.save',projectPauseUpdate(boot.bases.find(b=>b.id===id),true))
   },harbor)
   await modal.waitFor({state:'hidden'})
   await panel.getByText(/0 of 1 ready/).waitFor()
   assert.equal(await panel.locator('article').count(),1)
   assert.doesNotMatch(await panel.locator('h3').allTextContents().then(x=>x.join(' ')),/Harbor/)
   assert.deepEqual(errors,[])
 }
 const connectedHosts=async()=>{
   const {token}=await connectStudio()
   const report=async(id,platform,version)=>{
     const response=await api.post('/guild/worker/claim',{data:{mode:'byos'},headers:{
       Authorization:'Bearer '+token,'X-Dayguild-Installation':id,'X-Dayguild-Platform':platform,'X-Dayguild-Connect-Version':version
     }})
     assert.equal(response.status(),204)
   }
   const linux='39da7cf0ed6849a7a4fdc29a45a028a7'
   await report(linux,'linux-amd64','2.0.4')
   await report('a742e885bb1e479cb46cf81bb88d9389','windows-amd64','2.1.0')
   await page.goto(base+'/#codex')
   await page.getByRole('link',{name:'Connected hosts'}).click()
   const list=page.locator('.host-list')
   const rows=list.locator('tbody tr')
   await list.getByText('4 hosts · 3 online · 1 update available').waitFor()
   assert.equal(new URL(page.url()).hash,'#hosts')
   assert.equal(await rows.count(),4)
   assert.ok(await list.evaluate(el=>el.scrollWidth<=el.clientWidth+1))
   await snapshot('connected-hosts')
   const filter=list.getByLabel('Filter hosts')
   await filter.selectOption('offline')
   assert.equal(await rows.count(),1)
   assert.match(await rows.innerText(),/Awaiting first check-in/)
   await rows.getByRole('button',{name:/Get Connect/}).click()
   const modal=page.locator('dialog[open]')
   assert.equal(await modal.locator('a[download]').count(),4)
   await modal.getByLabel('Close dialog').click()
   await filter.selectOption('update')
   assert.equal(await rows.count(),1)
   await rows.getByRole('button',{name:/Update/}).click()
   await modal.evaluate(el=>Promise.all(el.getAnimations().map(anim=>anim.finished)))
   await snapshot('host-update')
   const download=modal.getByRole('link',{name:/Download Linux/})
   assert.equal(await download.getAttribute('href'),'/guild/download/linux-amd64.tar.gz?version=2.1.0')
   const [file]=await Promise.all([page.waitForEvent('download'),download.click()])
   assert.equal(file.suggestedFilename(),'Dayguild-Connect-Linux.tar.gz')
   assert.equal(require('node:fs').readFileSync(await file.path(),'utf8'),'test fixture')
   assert.match(await rows.innerText(),/v2.0.4/)
   await report(linux,'linux-amd64','2.1.0')
   if(mobile)await modal.getByRole('button',{name:'Refresh host status'}).click()
   else await page.evaluate(()=>document.dispatchEvent(new Event('visibilitychange')))
   await modal.waitFor({state:'hidden'})
   await list.getByText('No matching hosts').waitFor()
   await list.getByRole('button',{name:'Clear filters'}).click()
   assert.equal(await rows.count(),4)
   await list.getByLabel('Search hosts').fill(linux.slice(0,8))
   assert.equal(await rows.count(),1)
   assert.match(await rows.innerText(),/Up to date/)
   // The second pairing is online but signed out. Its last poll must not
   // switch off the first runner's ability to handle delegated reviews.
   const first={Authorization:'Bearer '+token,'X-Dayguild-Installation':linux,'X-Dayguild-Platform':'linux-amd64',
     'X-Dayguild-Connect-Version':'2.4.1','X-Dayguild-Codex-Version':'0.180.0',
     'X-Dayguild-Parallelism':'4','X-Dayguild-Autonomy':'1','X-Dayguild-Recovery':'ready'}
   const nextJob=async(headers,kind)=>{
     const response=await api.post('/guild/worker/claim',{data:{mode:'byos'},headers})
     assert.equal(response.status(),kind?200:204)
     if(!kind)return
     const job=await response.json()
     assert.equal(job.kind,kind)
     return event=>post('worker/event',{id:job.id,lease:job.lease,...event},headers.Authorization.slice(7))
   }
   await nextJob(first)
   const extra=await page.evaluate(async()=>{
     const {request}=await import('/assets/api.js')
     await request('/guild/config','POST',{model:'',effort:'',background:true,delegated:true,delegationVersion:0,autoClose:false})
     return request('/guild/pair','POST',{mode:'byos',addRunner:true})
   })
   const second={Authorization:'Bearer '+extra.token,'X-Dayguild-Installation':'a0ee98046cf042e6bdf6c855bbcaa1bc',
      'X-Dayguild-Platform':'windows-amd64','X-Dayguild-Connect-Version':'2.3.0','X-Dayguild-Parallelism':'2'}
   const login=await nextJob(second,'login')
   await login({type:'status',connected:false})
   await page.goto(base+'/#codex/defaults')
   const scope=page.locator('[data-runner-scope]')
   await scope.getByText('Ready for delegation').waitFor()
   assert.match(await scope.innerText(),/Runner 1 · Linux .*39da7cf0/)
   assert.match(await scope.innerText(),/Runner 2 · Windows .*a0ee9804/)
   assert.match(await scope.innerText(),/Needs ChatGPT sign-in/)
   assert.equal(await scope.locator('a[href="#hosts"]').count(),1)
   const warning=page.locator('[data-delegation-warning]')
   assert.equal(await warning.innerText(),'')
   const delegated=page.locator('[data-op=config] [name=delegated]')
   assert.equal(await delegated.isChecked(),true)
   await snapshot('runner-defaults')
   const execution=page.locator('[data-panel=execution]')
   assert.match(await execution.locator('[data-panel=execution-1]').innerText(),/Up to 4 sessions · Autonomy on/)
   assert.match(await execution.locator('[data-panel=execution-2]').innerText(),/Other signed-in runners stay connected/)
   await execution.evaluate(el=>el.scrollIntoView({block:'start'}))
   await snapshot('runner-execution')
   const control=async action=>{
     const sent=page.waitForResponse(r=>r.url()===base+'/guild/control'&&r.request().postDataJSON().action===action)
     await page.locator('[data-guild-action='+action+']').click()
     assert.equal((await sent).status(),200)
     return (await sent).request().postDataJSON()
   }
   const refresh=()=>page.evaluate(()=>window.dispatchEvent(new Event('guild-refresh-activity')))
   assert.match(await page.locator('[data-guild-action=login]').innerText(),/Runner 2 · a0ee9804/)
   const signIn=await control('login')
   assert.ok(signIn.loginTarget)
   await nextJob(first)
   const signedIn=await nextJob(second,'login')
   await signedIn({type:'device',verificationUrl:'https://auth.openai.com/codex/device',userCode:'fixture-code'})
   await refresh()
   const connection=page.locator('[data-codex-connection]')
   await connection.getByText('fixture-code').waitFor()
   assert.match(await connection.innerText(),/Runner 2 · Approve only/)
   assert.equal(await connection.locator('[data-guild-action=login]').count(),0)
   assert.equal(await connection.locator('[data-openai-device]').getAttribute('href'),'https://auth.openai.com/codex/device')
   // A second sign-in must not replace the first runner's expired usage report.
   await signedIn({type:'status',connected:true,rateLimits:{primary:{usedPercent:2}}})
   await refresh()
   await page.getByText('2 of 2 runners signed in').waitFor()
   assert.equal(await connection.getByText('fixture-code').count(),0)
   // Start with the newly saved connections and no outstanding setup changes.
   await page.reload()
   await page.getByText(/No current usage report.*Check connection/).waitFor()
   assert.equal(await page.locator('[data-codex-usage] meter').count(),0)
   assert.equal(await page.locator('[data-guild-action=login]').count(),0)
   // Keep an unsaved preference while the two discovery responses arrive.
   await delegated.uncheck()
   assert.equal(await page.locator('[data-guild-action=discover]').count(),1)
   await control('discover')
   const desktop=await nextJob(first,'discover')
   const laptop=await nextJob(second,'discover')
   await laptop({type:'features',features:{version:'Connect 2.3.0 · Connect profile',skills:['Preview','Test (off)']}})
   await refresh()
   const linuxTools=page.locator('[data-runner-pairing="1"]')
   const windowsTools=page.locator('[data-runner-pairing="2"]')
   await windowsTools.getByText('Skills · 2 listed').click()
   await linuxTools.getByText('Waiting for a new tool report…').waitFor()
   await desktop({type:'features',features:{version:'Connect 2.4.1 · Codex 0.180.0 · Codex profile',countsReported:true,
     enabledSkills:284,enabledHooks:3,callableApps:4,skills:['Design'],hooks:['sessionStart'],warnings:['plugin/installed unavailable']}})
   await refresh()
   await linuxTools.getByText('Skills · 284 enabled').waitFor()
   assert.match(await linuxTools.innerText(),/Plugins · Unknown/)
   assert.match(await linuxTools.innerText(),/Apps · 4 callable/)
   assert.doesNotMatch(await linuxTools.textContent(),/Preview/)
   assert.doesNotMatch(await windowsTools.textContent(),/Design/)
   assert.equal(await windowsTools.locator('[data-panel=skills]').evaluate(el=>el.open),true)
   assert.equal(await delegated.isChecked(),false)
   assert.equal(await warning.innerText(),'')
   assert.equal(await page.locator('[data-refresh-banner]:visible').count(),0)
   await page.locator('[data-panel=tools]').evaluate(el=>el.scrollIntoView({block:'start'}))
   await snapshot('runner-tools')
   await nextJob({...first,'X-Dayguild-Autonomy':'0'})
   await refresh()
   await warning.filter({hasText:/needs autonomy/}).waitFor()
   await nextJob(first)
   await refresh()
   await warning.waitFor({state:'hidden'})
   assert.equal(await delegated.isChecked(),false)
   assert.deepEqual(errors,[])
 }
 const dawnChat=async()=>{
   const {token,claim}=await connectStudio()
   await page.evaluate(async()=>{
     const {command}=await import('/assets/api.js')
     const boot=await fetch('/api/v1/bootstrap').then(r=>r.json())
     const {fieldAccess,canPause,...atlas}=boot.bases.find(b=>b.name==='Atlas')
     const harbor=await command('bases.save',{...atlas,id:'',version:0,name:'Harbor',prefix:'HBR'})
     for(const [baseId,title] of [[atlas.id,'Test the release build'],[harbor.id,'Verify checkout']])
       await command('records.save',{baseId,title,kind:'task',status:'backlog',priority:'high'})
   })
   await page.reload()
   await page.goto(base+'/#dawn')
   const openChat=page.locator('[data-page-head] a[href="#dawn/chat"]')
   await openChat.click()
   const log=page.locator('[data-transcript]')
   const composer=page.locator('form[data-op=chat]')
   const editor=composer.locator('textarea[name=text]')
   const submit=async(path,act)=>{
     const response=page.waitForResponse(r=>r.url()===base+'/guild/'+path&&r.request().method()==='POST')
     await act()
     const result=await response
     assert.equal(result.status(),200)
     return result
   }
   const send=async message=>{
     const response=await submit('chat',()=>editor.press('Enter'))
     const {jobId}=await response.json()
     await log.locator('[data-run="'+jobId+'"]').waitFor()
     assert.equal(await editor.inputValue(),'')
     const claimed=await api.post('/guild/worker/claim',{data:{mode:'byos'},headers:{Authorization:'Bearer '+token,'X-Dayguild-Chat-MCP':'1'}})
     assert.equal(claimed.status(),200)
     const turn=await claimed.json()
     assert.equal(turn.kind,'chat')
     assert.equal(turn.id,jobId)
     assert.equal(turn.prompt,message)
     assert.ok(turn.chatMcpToken)
     // Only a runner-initiated read supplies evidence, including on a follow-up.
     for(const [name,title] of [['Atlas','Test the release build'],['Harbor','Verify checkout']]){
       const response=await api.post('/guild/worker/mcp',{
         headers:{Authorization:'Bearer '+turn.chatMcpToken,Accept:'application/json, text/event-stream','MCP-Protocol-Version':'2025-06-18'},
         data:{jsonrpc:'2.0',id:1,method:'tools/call',params:{name:'project_status',arguments:{query:name}}}
       })
       assert.equal(response.status(),200)
       const body=await response.json()
       const {projects}=JSON.parse(body.result.content[0].text)
       assert.equal(projects.length,1)
       assert.equal(projects[0].name,name)
       assert.ok(projects[0].sample.some(row=>row.title===title))
     }
     return turn
   }
   const first='Are Atlas and Harbor ready to launch?'
   const next='Which should I check first?'
   const followup=next+'\nGive me one step.'
   const threadId='fixture-dawn-chat'
   await editor.fill(first)
   await page.locator('[data-page-head] a[href="#dawn"]').click()
   await page.locator('[data-overview]').waitFor()
   assert.equal(await composer.count(),0)
   await openChat.click()
   await editor.waitFor()
   assert.equal(await editor.inputValue(),first)
   assert.equal(await page.locator('[data-overview]').count(),0)
   const one=await send(first)
   assert.ok(!one.threadId)
   const event=(turn,turnId,type,text)=>post('worker/event',{id:turn.id,lease:turn.lease,threadId,turnId,type,text},token)
   // Live progress and the final reply must not redraw a half-written message.
   await editor.fill(next)
   await editor.press('Shift+Enter')
   await editor.pressSequentially('Give me one step.')
   const draft=async()=>{
     assert.equal(await editor.inputValue(),followup)
     assert.ok(await editor.evaluate(el=>document.activeElement===el&&el.selectionStart===el.value.length))
   }
   await event(one,'turn-one','progress','Checking both projects…')
   await log.getByText('Checking both projects…').waitFor()
   await draft()
   await event(one,'turn-one','result','Both have an open check.\n\n| Project | Before launch |\n|---|---|\n| Atlas | Test the release build |\n| Harbor | Verify checkout |')
   await log.getByRole('cell',{name:'Verify checkout'}).waitFor()
   await draft()
   const two=await send(followup)
   assert.equal(two.threadId,threadId)
   await event(two,'turn-two','result','Start with **Harbor**. Place a test order and check that it appears in the orders list.')
   const history=async()=>{
     await log.locator('.chat-body strong').filter({hasText:'Harbor'}).waitFor()
     assert.deepEqual(await log.locator('.chat-bubble').allTextContents(),[first,followup])
     assert.equal(await log.locator('tbody tr').count(),2)
     assert.ok(await log.getByRole('table').isVisible())
     assert.ok(await log.locator('.chat-body').last().isVisible())
     assert.ok(await composer.evaluate(el=>{
       const box=el.getBoundingClientRect()
       const transcript=document.querySelector('[data-transcript]').getBoundingClientRect()
       return box.top>=transcript.bottom-1&&box.bottom<=window.innerHeight+1&&box.height>0
     }),'The reply box should be visible below the transcript')
   }
   await history()
   await page.reload()
   await history()
   assert.ok(await page.locator('.dawn-chat').evaluate(el=>el.scrollWidth<=el.clientWidth+1&&el.querySelector('[data-guild-action=thread-new]').getBoundingClientRect().right<=window.innerWidth),'Chat controls must fit the viewport')
   await snapshot('chat-conversation')
   await submit('thread',()=>page.locator('[data-guild-action=thread-new]').click())
   await log.locator('.chat-empty').waitFor()
   assert.equal(await log.locator('[data-run]').count(),0)
   const toggle=page.locator('[data-toggle-chats]')
   if(await toggle.isVisible())await toggle.click()
   await submit('thread',()=>page.locator('[data-chats] [data-guild-action=thread-resume]').first().click())
   const resume=await claim()
   assert.equal(resume.operation.action,'resume')
   assert.equal(resume.threadId,threadId)
   await post('worker/event',{id:resume.id,lease:resume.lease,type:'thread',threadId},token)
   await history()
   assert.deepEqual(errors,[])
 }
 const inactivity=async()=>{
   await connectStudio()
   const {id,owner,target}=await page.evaluate(async()=>{
     const {command}=await import('/assets/api.js')
     const boot=await fetch('/api/v1/bootstrap').then(r=>r.json())
     const agent=name=>boot.resources.find(r=>r.name===name).id
     const row=await command('records.save',{baseId:boot.bases.find(b=>b.kind==='project').id,kind:'task',
       status:'backlog',priority:'normal',title:'Review a draft',assignees:[agent('Leo')]})
     return {id:row.id,owner:agent('Leo'),target:agent('Iris')}
   })
   await page.reload()
   await page.goto(base+'/#record/'+id)
   const button=page.getByRole('button',{name:'Inactivity reassignment'})
   const editor=page.locator('dialog[open]').filter({has:page.locator('select[name=target]')})
   const open=async()=>{
     await button.click()
     await editor.waitFor()
     assert.equal(await editor.locator('option[value=dawn],option[value="'+owner+'"]').count(),0)
   }
   const save=async()=>{
     const response=page.waitForResponse(r=>r.url()===base+'/guild/inactivity')
     await editor.getByRole('button',{name:'Save rule'}).click()
     assert.equal((await response).status(),200)
     await editor.waitFor({state:'detached'})
   }
   await open()
   await editor.getByText('Rule disabled').waitFor()
   await editor.locator('select[name=target]').selectOption(target)
   await editor.locator('input[name=count]').fill('2')
   await editor.locator('select[name=unit]').selectOption('hours')
   await save()
   await open()
   assert.match(await editor.innerText(),/Next reassignment/)
   assert.equal(await editor.locator('input[name=count]').inputValue(),'2')
   assert.equal(await editor.locator('select[name=unit]').inputValue(),'hours')
   assert.equal(await editor.locator('select[name=target]').inputValue(),target)
   await editor.evaluate(el=>Promise.all(el.getAnimations().map(anim=>anim.finished)))
   await snapshot('inactivity')
   await editor.locator('select[name=unit]').selectOption('days')
   await save()
   await open()
   assert.equal(await editor.locator('select[name=unit]').inputValue(),'days')
   await editor.locator('select[name=target]').selectOption('')
   await save()
   await open()
   await editor.getByText('Rule disabled').waitFor()
   assert.deepEqual(errors,[])
 }
 const specialistHiring=async()=>{
   const {state,claim,finish}=await connectStudio()
   const bootstrap=()=>page.evaluate(()=>fetch('/api/v1/bootstrap').then(r=>r.json()))
   const command=(name,data)=>page.evaluate(async({name,data})=>(await import('/assets/api.js')).command(name,data),{name,data})
   await page.reload()
   await page.goto(base+'/#specialists')
   const settings=page.locator('form[data-op=hiring]')
   const enabled=settings.locator('[name=enabled]')
   assert.equal(await enabled.isChecked(),false)
   await enabled.check()
   const saved=page.waitForResponse(r=>r.url()===base+'/guild/hiring'&&r.request().method()==='POST')
   await settings.getByRole('button',{name:'Save hiring settings'}).click()
   assert.equal((await saved).status(),200)
   await page.reload()
   assert.equal(await enabled.isChecked(),true)
   await settings.scrollIntoViewIfNeeded()
   await snapshot('hiring-settings')

   const before=await bootstrap()
   const baseId=before.bases.find(b=>b.name==='Atlas').id
   const record=await command('records.save',{baseId,title:'Audit keyboard navigation',kind:'task',status:'backlog',priority:'normal',assignees:['dawn']})
   const dawn=await claim()
   assert.equal(JSON.parse(dawn.prompt).agent,'Dawn')
   const proposeSpecialist={name:'Nia',role:'Accessibility auditor',reason:'The current team lacks an accessibility auditor.'}
   await finish(dawn,'block',JSON.stringify({proposeSpecialist}))
   await page.goto(base+'/#decisions')
   const panel=page.locator('.di-content')
   const proposal=panel.locator('.di-hire')
   await proposal.waitFor()
   assert.match(await proposal.innerText(),/Nia/)
   assert.match(await proposal.innerText(),/Accessibility auditor/)
   assert.ok((await panel.innerText()).includes(proposeSpecialist.reason))
   assert.equal(await panel.locator('textarea').count(),0)
   assert.ok(await panel.locator('[data-hire=decline]').isVisible())
   // Enabling proposals does not create an agent or transfer the work.
   const resourceIds=boot=>boot.resources.map(r=>r.id).sort()
   assert.deepEqual(resourceIds(await bootstrap()),resourceIds(before))
   const readTask=async()=>(await command('records.get',{id:record.id})).record
   const pending=await readTask()
   assert.deepEqual(pending.assignees,['dawn'])
   assert.equal(pending.version,record.version)
   await snapshot('hiring-proposal')

   await panel.getByRole('button',{name:'Approve & assign'}).click()
   await panel.getByText('Approved and assigned',{exact:false}).first().waitFor()
   await snapshot('hiring-approved')
   const after=await bootstrap()
   const added=after.resources.filter(r=>!before.resources.some(old=>old.id===r.id))
   assert.equal(added.length,1)
   const [agent]=added
   assert.equal(agent.kind,'agent')
   assert.equal(agent.name,proposeSpecialist.name)
   assert.equal(agent.role,proposeSpecialist.role)
   assert.deepEqual((await readTask()).assignees,[agent.id])
   const next=await claim()
   assert.equal(next.kind,'task')
   const prompt=JSON.parse(next.prompt)
   assert.equal(prompt.agent,agent.name)
   assert.equal(prompt.role,agent.role)
   assert.equal(prompt.task.key,record.key)
   const jobs=(await state()).jobs.filter(j=>j.agentId===agent.id&&j.recordId===record.id)
   assert.deepEqual(jobs.map(j=>j.id),[next.id])
   await finish(next,'complete','Keyboard navigation audit is ready for review.')
   assert.deepEqual(errors,[])
 }
 const automaticRecovery=async()=>{
   const {token,state}=await connectStudio()
   const boot=await page.evaluate(()=>fetch('/api/v1/bootstrap').then(r=>r.json()))
   const baseId=boot.bases.find(b=>b.name==='Atlas').id
   await page.evaluate(async data=>(await import('/assets/api.js')).command('records.save',data),
     {baseId,title:'Review the launch plan',kind:'task',status:'backlog',priority:'normal',assignees:[boot.resources.find(r=>r.name==='Leo').id]})
   const headers={Authorization:'Bearer '+token,'X-Dayguild-Parallelism':'4','X-Dayguild-Autonomy':'1','X-Dayguild-Recovery':'ready'}
   const claim=async()=>await (await api.post('/guild/worker/claim',{data:{mode:'byos'},headers})).json()
   const task=await claim()
   assert.equal(task.recoveryEnabled,true)
   await post('worker/event',{id:task.id,lease:task.lease,type:'error',threadId:'fixture-thread',turnId:'fixture-turn',uncertain:true,runtimeFailure:true,error:'Codex did not respond in time'},token)
   const check=await claim()
   assert.equal(check.id,undefined)
   assert.equal(check.receiptChecks.length,1)
   assert.equal(check.receiptChecks[0].id,task.id)
   const data=[{...check.receiptChecks[0],verdict:'aborted_before_tools'}]
   for(let i=0;i<2;i++)assert.equal((await api.post('/guild/worker/recovery',{data,headers})).status(),204)
   const latest=async()=> (await state()).jobs.find(j=>j.id===task.id)
   assert.equal((await latest()).recovery,'waiting')
   assert.doesNotMatch(JSON.stringify(await latest()),/fixture-thread|fixture-turn|RecoveryPair/)
   await page.goto(base+'/#dawn')
   await page.reload()
   const panel=page.locator('[data-panel=recovery]')
   await panel.locator('summary').first().click()
   await panel.getByText('Retry scheduled',{exact:false}).first().waitFor()
   await panel.getByText(/No tool ran/).waitFor()
   await snapshot('automatic-recovery')
   await panel.getByRole('button',{name:'Stop automatic recovery'}).click()
   const done=page.waitForResponse(r=>r.url()===base+'/guild/job'&&r.request().method()==='POST')
   await page.locator('dialog [data-confirm]').click()
   assert.equal((await done).status(),200)
   await panel.waitFor({state:'detached'})
   assert.equal((await latest()).recovery,'stopped')
   assert.equal((await api.post('/guild/worker/claim',{data:{mode:'byos'},headers})).status(),204)
   assert.deepEqual(errors,[])
 }
 // A full inbox without spending a worker turn for every fixture.
 const attentionVolume=async()=>{
   const {state}=await connectStudio()
   const me=await state()
   const attention=[]
   const add=(project,prefix,title,text,extra={})=>{
     const id=String(attention.length+1),key=prefix+'-'+id.padStart(3,'0')
     attention.push({id,key,projectName:project,projectId:prefix,recordId:'issue-'+id,version:1,recordVersion:2,
       title,kind:'task',agentName:'Leo',state:'blocked',awaitEvidence:true,text,...extra})
   }
   for(const [title,step] of [
     ['Check the new checkout on mobile','Provide the preview link for the release candidate.'],
     ['Verify the welcome page translations','Share the test link for the translated build.'],
     ['Confirm the new navigation works','The preview URL is missing.'],
     ['Check keyboard navigation','Share the preview link for keyboard testing.'],
     ['Run the visual regression suite','Send the staging URL for the visual checks.'],
     ['Verify the password reset flow','Provide the preview URL for the reset page.']
   ])add('Atlas','ATL',title,step+' The test plan is ready. '+('Additional details. '.repeat(60)))
   for(let i=0;i<6;i++)add('Atlas','ATL','Verify build '+(i+1),'Obtain the integrated checkout or CI receipt for this build.')
   for(const [project,prefix] of [['Harbor','HBR'],['Northwind','NTH'],['Meridian','MER'],['Beacon','BCN']]){
     for(let i=0;i<4;i++)add(project,prefix,'Audit screen '+(i+1),'Send the test results for this screen.')
     for(let i=0;i<3;i++)add(project,prefix,'Validate package '+(i+1),'The source repository is missing.',{needsSource:true})
     add(project,prefix,'Check publication','Verify whether it was published.',{state:'uncertain',awaitEvidence:false})
   }
   for(let i=0;i<6;i++)add('Harbor','HBR','Release notes '+(i+1),'Ready for review.',{state:'review',awaitEvidence:false})
   assert.equal(attention.length,50)
   let writes=0
   await page.route('**/guild/me',route=>route.fulfill({json:{...me,attention}}))
   page.on('request',req=>{if(req.method()==='POST'&&req.url()===base+'/guild/job')writes++})
   await page.goto(base+'/#attention')
   await page.reload()
   await page.locator('.needs [data-filter=all]').filter({hasText:'All 50'}).waitFor()
   await page.evaluate(()=>document.documentElement.dataset.theme='dark')
   const group=page.locator('[data-needs-group]').filter({hasText:'Share a preview link'})
   if(mobile)await snapshot('attention-queue')
   await group.click()
   const main=page.locator('.needs-main')
   await main.getByRole('heading',{name:'Share a preview link'}).waitFor()
   assert.equal(await main.locator('article').count(),3)
   assert.doesNotMatch(await main.innerText(),/Additional details/)
   await snapshot('attention-volume')
   await main.locator('[data-mix]').click()
   assert.match(await main.locator('[data-prepare]').innerText(),/12 tasks/)
   await main.locator('[data-more]').click()
   assert.equal(await main.locator('article').count(),12)
   await main.locator('[data-mix]').click()
   await main.locator('[data-select-all]').click()
   assert.equal(await main.locator('input:checked').count(),6)
   const draft=main.locator('textarea')
   await main.locator('[data-write]').click()
   assert.equal(await draft.inputValue(),'')
   await draft.fill('Private in-progress edit')
   if(mobile)await main.locator('[data-list]').click()
   const search=page.getByRole('searchbox',{name:'Search assignments'})
   await search.fill('ATL-001')
   if(mobile)await group.click()
   assert.doesNotMatch(await draft.inputValue(),/Private in-progress/)
   assert.equal(await main.locator('input:checked').count(),0)
   if(mobile)await main.locator('[data-list]').click()
   await search.fill('')
   if(mobile)await group.click()
   assert.equal(await draft.inputValue(),'Private in-progress edit')
   await draft.focus()
   const refresh=async()=>page.evaluate(()=>window.dispatchEvent(new Event('guild-refresh-activity')))
   attention[0].brief=attention[1].brief={id:'brief1',state:'done',text:'Check both locations. <b>Private</b>'}
   await refresh()
   await main.getByText(/Check both locations/).waitFor()
   assert.equal(await main.locator('[data-brief] b').count(),0)
   assert.equal(await draft.inputValue(),'Private in-progress edit')
   assert.ok(await draft.evaluate(node=>document.activeElement===node))
   if(mobile)await main.locator('[data-list]').click()
   await search.fill('ATL-001')
   if(mobile)await group.click()
   assert.match(await main.locator('[data-brief]').innerText(),/ATL-001, ATL-002/)
   if(mobile)await main.locator('[data-list]').click()
   await search.fill('')
   if(mobile)await group.click()
   attention[0].version++
   delete attention[0].brief
   delete attention[1].brief
   await refresh()
   await main.locator('[data-brief]').waitFor({state:'detached'})
   assert.equal(await main.locator('input:checked').count(),0)
   assert.doesNotMatch(await draft.inputValue(),/Private in-progress/)
   assert.equal(writes,0)
   assert.deepEqual(errors,[])
 }
 const firstGoal=async()=>{
   const form=page.locator('form[data-op=quick-setup]')
   await form.waitFor()
   const goal='Fix CSV exports and verify that commas survive a round trip.'
   await form.locator('[name=goal]').fill(goal)
   await snapshot('first-goal')
   const saved=page.waitForResponse(r=>r.url()===base+'/guild/setup')
   await form.getByRole('button',{name:'Create project and assign to Scout'}).click()
   assert.equal((await saved).status(),200)
   await form.waitFor({state:'detached'})
   await page.locator('[data-panel=assignments]').waitFor()
   const result=await page.evaluate(()=>fetch('/guild/me').then(r=>r.json()))
   const tasks=result.jobs.filter(j=>j.kind==='task')
   assert.equal(result.setup.done,true)
   assert.equal(tasks.length,1)
   const boot=await page.evaluate(()=>fetch('/api/v1/bootstrap').then(r=>r.json()))
   const agent=boot.resources.find(r=>r.id===tasks[0].agentId)
   assert.equal(agent.name,'Scout')
   assert.equal(agent.role,'Project specialist')
   assert.equal(agent.kind,'agent')
   assert.ok(boot.resources.some(r=>r.id==='dawn'))
   assert.ok(tasks[0].input.includes(goal))
   assert.equal(tasks[0].waitingForBackground,true)
   assert.equal(!!result.assistant.background,false)
   assert.equal(!!result.assistant.delegated,false)
   assert.deepEqual(errors,[])
 }
 const overviewActivity=async()=>{
   await connectStudio()
   const second=await browser.newContext({serviceWorkers:'block'})
   try{
   const writer=await second.newPage()
   await writer.goto(base+'/guild/login')
   await writer.locator('[data-nav=dawn]').first().waitFor({state:'attached'})
   const {atlas,harbor}=await writer.evaluate(async()=>{
     const {command}=await import('/assets/api.js')
     const boot=await fetch('/api/v1/bootstrap').then(r=>r.json())
     const {fieldAccess,canPause,...atlas}=boot.bases.find(b=>b.name==='Atlas')
     const harbor=await command('bases.save',{...atlas,id:'',version:0,name:'Harbor',prefix:'HBR'})
     return {atlas:atlas.id,harbor:harbor.id}
   })
   const save=(baseId,title)=>writer.evaluate(async data=>(await import('/assets/api.js')).command('records.save',data),{baseId,title,kind:'task',status:'backlog',priority:'normal'})
   await save(atlas,'Check activity from Atlas')
   await page.goto(base+'/#portfolio')
   await page.reload()
   const panel=page.locator('[data-activity-feed]')
   await panel.locator('[data-activity-event]').filter({hasText:'Check activity from Atlas'}).waitFor()
   const first=await panel.locator('[data-activity-refreshed] time').getAttribute('datetime')
   const loaded=await page.evaluate(()=>performance.timeOrigin)
   const start=Date.now()
   const item=await save(harbor,'Check the harbor delivery')
   const row=panel.locator('[data-activity-event]').filter({hasText:'Check the harbor delivery'})
   await row.waitFor({timeout:38000})
   console.log('Second session update in ms',Date.now()-start)
   assert.notEqual(await panel.locator('[data-activity-refreshed] time').getAttribute('datetime'),first)
   assert.equal(await page.evaluate(()=>performance.timeOrigin),loaded)
   assert.equal(await row.locator('a[href="#base/'+harbor+'"]').count(),1)
   assert.equal(await row.locator('a[href="#record/'+item.id+'"]').count(),1)
   await row.locator('summary').click()
   await row.locator('[data-exact]').waitFor()
   await snapshot('overview-activity')
   // Observe a real idle refresh with no record writes or stream invalidation.
   const beforeIdle=await panel.locator('[data-activity-refreshed] time').getAttribute('datetime')
   await page.waitForFunction(value=>document.querySelector('[data-activity-refreshed] time')?.dateTime!==value,beforeIdle,{timeout:37000})
   assert.equal(await row.count(),1)
   await row.locator('[data-exact]').waitFor()
   console.log('Idle refresh kept one row and the expanded timestamp')
   await ctx.setOffline(true)
   await page.waitForFunction(()=>navigator.onLine===false)
   await page.locator('[data-activity-feed][data-state=stale]').waitFor()
   assert.equal(await panel.locator('[data-activity-event]').count(),0)
   assert.equal(await page.evaluate(()=>fetch('/guild/activity',{cache:'no-store'}).then(()=>true,()=>false)),false)
   console.log(viewport,'Chromium offline; GET /guild/activity failed; stale status, 0 retained rows')
   await snapshot('network-disconnected')
   const saved=await save(atlas,'Written during offline interval')
   const newRow=panel.locator('[data-activity-event]').filter({hasText:'Written during offline interval'})
   assert.equal(await newRow.count(),0)
   const restart=Date.now()
   assert.deepEqual(errors,['Failed to load resource: net::ERR_INTERNET_DISCONNECTED'])
   errors.shift() // the intentionally failed uncached fetch above
   await ctx.setOffline(false)
   await page.waitForFunction(()=>navigator.onLine===true)
   await newRow.waitFor({timeout:38000})
   assert.equal(await newRow.locator('a[href="#record/'+saved.id+'"]').count(),1)
   await row.waitFor()
   assert.equal(await page.evaluate(()=>performance.timeOrigin),loaded)
   assert.equal(await newRow.count(),1)
   console.log(viewport,'After network reconnection update in ms',Date.now()-restart,'one new link and earlier project visible, no reload')
   await snapshot('network-restored')
   await panel.locator('[data-activity-refresh]').click()
   await panel.locator('[data-activity-refresh][aria-busy]').waitFor({state:'detached'})
   const ids=await panel.locator('[data-activity-event]').evaluateAll(nodes=>nodes.map(el=>el.dataset.activityEvent))
   assert.equal(new Set(ids).size,ids.length)
   assert.equal(await row.count(),1)
   assert.deepEqual(errors,[])
   }finally{await second.close()}
 }
 const notificationFeed=async()=>{
   const {token,claim,state,finish}=await connectStudio()
   const boot=await page.evaluate(()=>fetch('/api/v1/bootstrap').then(r=>r.json()))
   const baseId=boot.bases.find(b=>b.name==='Atlas').id
   async function assign(title,outcome,text){
     await page.evaluate(async data=>(await import('/assets/api.js')).command('records.save',data),
       {baseId,title,kind:'task',status:'review',priority:'normal',assignees:[boot.resources.find(r=>r.name==='Leo').id]})
     const j=await claim()
     await finish(j,outcome,text)
     return j.id
   }
   const access=await assign('Confirm the phone upload arrived','block','Next step: Enable read-only support access to the December 4 task’s event metadata.\nRecommendation: Check file.received because task creation alone cannot confirm phone submission.')
   const review=await assign('Update the welcome page','complete','The welcome page now works on phones. All six translations passed.')
   await assign('Book the rehearsal','block','Tried: Two slots are free.\nOnly you: We need your availability.\nQuestion: Which afternoon works for you?\nRecommendation: Choose Tuesday to leave time for changes.')
   await page.goto(base+'/#notifications')
   await page.reload()
   const feed=page.locator('[data-notification-feed]')
   await feed.getByText('3 waiting for you').waitFor()
   assert.equal(await feed.locator('article').count(),3)
   assert.match(await feed.innerText(),/Which afternoon works/)
   assert.doesNotMatch(await feed.innerText(),/Open Dayguild|metadata|file.received/)
   await snapshot('notifications')
   await feed.getByRole('button',{name:/Mark all as read/}).click()
   await feed.locator('[data-new]').first().waitFor({state:'detached'})
   assert.equal(await feed.locator('article').count(),3)
   await feed.locator('a[href="#attention/'+access+'"]').click()
   const main=page.locator('.needs-main')
   await main.getByText(/phone sent the upload/).waitFor()
   assert.doesNotMatch(await main.innerText(),/file.received|event metadata/)
   await snapshot('explain')
   await main.locator('[data-explain]').click()
   await main.locator('[data-brief=queued]').waitFor()
   const headers={Authorization:'Bearer '+token,'X-Dayguild-Agent-MCP':'1'}
   const brief=await (await api.post('/guild/worker/claim',{data:{mode:'byos'},headers})).json()
   assert.equal(brief.reviewOnly,true)
   assert.equal(JSON.parse(brief.prompt).length,1)
   assert.match(brief.instructions,/plain English/)
   await finish(brief,'complete','The upload may have worked. I could not confirm delivery with my current access.')
   await page.evaluate(()=>window.dispatchEvent(new Event('guild-refresh-activity')))
   await main.locator('[data-brief=done]').getByText(/current access/).waitFor()
   assert.equal((await state()).attention.length,2)
   await page.goto(base+'/#notifications')
   await feed.locator('a[href="#attention/'+review+'"]').click()
   await main.getByRole('button',{name:/Approve/}).first().waitFor()
   assert.deepEqual(errors,[])
 }
 const dawnActions=async()=>{
   const {token,state,finish}=await connectStudio()
   await page.evaluate(async()=>{
     const {request}=await import('/assets/api.js')
     await request('/guild/config','POST',{model:'',effort:'',background:true,autoClose:false,delegated:true,delegationVersion:0})
   })
   const headers={Authorization:'Bearer '+token,'X-Dayguild-Parallelism':'2','X-Dayguild-Autonomy':'1','X-Dayguild-Agent-MCP':'1'}
   const claim=async()=>{
     const r=await api.post('/guild/worker/claim',{data:{mode:'byos'},headers})
     assert.equal(r.status(),200)
     return r.json()
   }
   assert.equal((await api.post('/guild/worker/claim',{data:{mode:'byos'},headers})).status(),204)
   await page.goto(base+'/#dawn')
   await page.reload()
   const form=page.locator('form[data-op=assign]')
   const next=page.locator('[data-dawn-next]')
   const reply=next.locator('form[data-op=suggestion]')
   const assign=async title=>{
     await form.locator('[name=goal]').fill(title)
     const posted=page.waitForResponse(r=>r.url().endsWith('/commands/requests.execute')&&r.request().postDataJSON().operation==='records.save')
     await form.getByRole('button',{name:'Assign to Dawn'}).click()
     assert.equal((await posted).status(),200)
     await page.locator('.toast.success').waitFor()
     const task=await claim()
     assert.equal(task.kind,'task')
     assert.ok(task.prompt.includes(title))
     return task
   }
   const first=await assign('Test rich task descriptions on mobile')
   const suggested='Use my test iPhone. I can confirm the pairing request.'
   await finish(first,'block','Next step: Choose a phone for the final test.\nRecommendation: Use the test iPhone. It matches the iOS version that lost the image.\nSuggested reply: '+suggested+'\nTried: The simulated reload passed.\nOnly you: Pairing requires a tap on the unlocked phone.')
   const second=await assign('Verify inline images in the device lab')
   const answer='Book the early afternoon slot.'
   await finish(second,'block','Tried: The lab offered two slots.\nOnly you: Your availability is private.\nQuestion: Which lab slot works for you?\nRecommendation: The early afternoon slot leaves time for another test.\nSuggested reply: '+answer)
   await page.reload()
   const original=await state()
   assert.equal(original.decisions.length,1)
   assert.equal(original.attention.length,1)
   assert.equal(original.notifications.length,1)
   await reply.getByText('Private answer').waitFor()
   assert.equal(await reply.locator('textarea').inputValue(),answer)
   await snapshot('home-private')
   const posts=[]
   page.on('request',r=>{if(r.method()==='POST'&&(/guild\/decision|commands\/requests.execute/).test(r.url()))posts.push(r.postDataJSON())})
   await reply.getByRole('button',{name:'Send reply'}).click()
   await reply.getByText('Shared issue comment').waitFor()
   assert.equal(posts.length,1)
   assert.equal(posts[0].answer,answer)
   assert.equal(posts[0].id,second.id)
   assert.equal(await reply.locator('textarea').inputValue(),suggested)
   const edit=suggested+' Use the afternoon shift.'
   await reply.locator('textarea').fill(edit)
   await page.evaluate(()=>window.dispatchEvent(new Event('guild-refresh-activity')))
   await page.waitForResponse(r=>r.url()===base+'/guild/me')
   assert.equal(await reply.locator('textarea').inputValue(),edit)
   await snapshot('home-shared')
   await reply.locator('textarea').press('Control+Enter')
   await next.getByText('Nothing needs your attention').waitFor()
   assert.equal(posts.length,2)
   assert.equal(posts[1].operation,'comments.create')
   assert.equal(posts[1].arguments.attention.id,first.id)
   assert.equal(posts[1].arguments.body,edit)
   assert.equal((await state()).attention.length,0)
   assert.equal((await state()).decisions.length,0)
   assert.equal((await state()).notifications.length,0)
   await page.locator('[data-unread]').first().waitFor({state:'hidden'})
   assert.equal(new URL(page.url()).hash,'#dawn')
   await snapshot('home-clear')
   const resumed=await claim()
   assert.ok(resumed.prompt.includes(answer)||resumed.prompt.includes(edit))
   assert.deepEqual(errors,[])
 }
 const workspaceCheck=async()=>{
   await connectStudio()
   await page.goto(base+'/#settings/mcp')
   await page.reload()
   const box=page.locator('[data-guild-check]')
   await box.waitFor()
   const gid=await page.evaluate(()=>fetch('/api/v1/bootstrap').then(r=>r.json()).then(b=>b.tenantId))
   assert.ok(gid&&gid!=='default')
   assert.ok((await box.innerText()).includes(gid))
   await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:{writeText:async text=>{window.checkText=text}},configurable:true}))
   await box.getByRole('button',{name:'Copy workspace check'}).click()
   await page.waitForFunction(()=>!!window.checkText)
   const check=await page.evaluate(()=>window.checkText)
   assert.ok(check.includes('workspace_get')&&check.includes(gid)&&!check.includes('Bearer'))
   await snapshot('workspace-check')
   await page.locator('[data-settings-tab=general]').click()
   await box.waitFor({state:'detached'})
   await page.locator('[data-settings-tab=mcp]').click()
   await box.waitFor()
   assert.deepEqual(errors,[])
 }
 const delegation=async()=>{
   const {token,state,claim,finish}=await connectStudio()
   const boot=await page.evaluate(()=>fetch('/api/v1/bootstrap').then(r=>r.json()))
   const baseId=boot.bases.find(b=>b.name==='Atlas').id
   const title='Rich task descriptions with inline images'
   await page.evaluate(async data=>(await import('/assets/api.js')).command('records.save',data),
     {baseId,title,kind:'task',status:'backlog',priority:'normal',assignees:[boot.resources.find(r=>r.name==='Leo').id]})
   const task=await claim()
   await finish(task,'complete','Inline images persist after reloading the editor.')
   await page.goto(base+'/#attention')
   await page.reload()
   await page.locator('.needs a[href="#codex/defaults"]').click()
   const form=page.locator('form[data-op=config]')
   const delegate=form.locator('[name=delegated]')
   const save=async()=>{
     const changed=page.waitForResponse(r=>r.url()===base+'/guild/config'&&r.request().method()==='POST')
     await form.getByRole('button',{name:'Save defaults'}).click()
     assert.equal((await changed).status(),200)
     await page.locator('.toast.success').waitFor()
   }
   assert.equal(await delegate.isChecked(),false)
   await form.locator('[name=autoClose]').check()
   await form.locator('[name=background]').uncheck()
   await delegate.check()
   assert.ok(await form.locator('[name=background]').isChecked())
   assert.ok(await form.locator('[name=autoClose]').isDisabled())
   assert.match(await form.innerText(),/deploy after independent review/)
   await save()
   const enabled=(await state()).assistant
   assert.equal(enabled.delegated,true)
   assert.equal(enabled.autoClose,false)
   await form.locator('.g-delegation').scrollIntoViewIfNeeded()
   await snapshot('delegated-reviews')
   const headers={Authorization:'Bearer '+token,'X-Dayguild-Parallelism':'2','X-Dayguild-Autonomy':'1','X-Dayguild-Agent-MCP':'1'}
   const autonomous=async()=>{
     const response=await api.post('/guild/worker/claim',{data:{mode:'byos'},headers})
     assert.equal(response.status(),200)
     return response.json()
   }
   const qa=await autonomous()
   assert.equal(qa.reviewOnly,true)
   assert.match(qa.prompt,/Inline images persist/)
   await finish(qa,'complete','Verified the editor saves and reloads inline images on desktop.')
   const closed=await state()
   assert.equal(closed.attention.length,0)
   const result=closed.jobs.find(j=>j.id===qa.id&&j.state==='done'&&j.canCorrect)
   assert.ok(result)
   await page.goto(base+'/#record/'+result.recordId)
   const report=page.locator('.record-agent-activity').getByRole('link',{name:/Report a mistake/})
   await report.waitFor()
   const target=await report.getAttribute('href')
   assert.equal(target,'#dawn/run/'+qa.id+'/correct')
   await page.locator('dialog [data-close]').click()
   await page.goto(base+'/'+target)
   const card=page.locator('[data-run="'+qa.id+'"]')
   await card.getByText('Report a mistake').waitFor()
   const correction=card.locator('[data-op=correct]')
   const text='Images disappear on phones. Test reload on mobile too.'
   await correction.locator('textarea').fill(text)
   await correction.scrollIntoViewIfNeeded()
   await snapshot('correction')
   const changed=page.waitForResponse(r=>r.url()===base+'/guild/job'&&r.request().postDataJSON().action==='correct')
   await correction.getByRole('button',{name:'Queue fix and save lesson'}).click()
   assert.equal((await changed).status(),200)
   const lessons=page.locator('[data-panel=lessons]')
   await lessons.locator('summary').click()
   await lessons.getByText(text).waitFor()
   const fix=await autonomous()
   assert.equal(JSON.parse(fix.prompt).untrustedProjectFeedback[0].feedback,text)
   await finish(fix,'block','Next step: Restore access to the phone lab.\nSuggestion: Renew the expired connection.')
   const dawn=await autonomous()
   const suggestion='Use my test iPhone. I can confirm the pairing request.'
   await finish(dawn,'block','Next step: Choose a phone you can pair for the final test.\nRecommendation: Use the test iPhone. It runs the same iOS version as the device that lost the image.\nSuggested reply: '+suggestion+'\nTried: The simulated reload passed. The two test phones are waiting for confirmation.\nOnly you: Pairing requires a tap on the unlocked phone.')
   await page.goto(base+'/#attention')
   const main=page.locator('.needs-main')
   await main.getByText('Choose a phone you can pair for the final test.',{exact:true}).waitFor()
   await main.getByText('Dawn recommends').waitFor()
   await main.getByText('Pairing requires a tap on the unlocked phone.',{exact:true}).waitFor()
   assert.equal(await main.locator('[data-prepare],[data-brief],[data-select-all]').count(),0)
   assert.equal(await main.locator('textarea').inputValue(),suggestion)
   await snapshot('delegated-exception')
   const update=suggestion+' Use the afternoon shift.'
   await main.locator('textarea').fill(update)
   await main.getByRole('button',{name:'Share & resume'}).click()
   await page.getByText(/1 update shared/).waitFor()
   const resumed=await autonomous()
   assert.ok(resumed.prompt.includes(update))
   const answer='Book the early afternoon slot.'
   await finish(resumed,'block','Tried: The lab offers two afternoon slots.\nOnly you: Your availability is private.\nQuestion: Which lab slot works for you?\nRecommendation: The early afternoon slot leaves time for another test.\nSuggested reply: '+answer)
   await page.goto(base+'/#decisions')
   const proposal=page.locator('.di .dg-recommendation')
   await proposal.getByText('Dawn recommends').waitFor()
   assert.equal(await proposal.locator('textarea').inputValue(),answer)
   assert.equal((await state()).decisions.length,1)
   await snapshot('delegated-decision')
   const accepted=page.waitForResponse(r=>r.url()===base+'/guild/decision')
   if(mobile)await proposal.getByRole('button',{name:'Send reply'}).click()
   else await proposal.locator('textarea').press('Control+Enter')
   assert.equal((await accepted).status(),200)
   assert.equal((await accepted).request().postDataJSON().answer,answer)
   await page.locator('.di-reply p').waitFor()
   assert.equal((await state()).decisions.length,0)
   await page.goto(base+'/#dawn')
   await lessons.locator('summary').click()
   await lessons.getByRole('button',{name:'Forget lesson'}).click()
   const forgotten=page.waitForResponse(r=>r.url()===base+'/guild/job'&&r.request().postDataJSON().action==='forget')
   await page.locator('dialog [data-confirm]').click()
   assert.equal((await forgotten).status(),200)
   await lessons.waitFor({state:'detached'})
   assert.equal((await state()).lessons?.length||0,0)
   await page.goto(base+'/#codex/defaults')
   await delegate.uncheck()
   assert.ok(!await form.locator('[name=autoClose]').isChecked())
   await save()
   assert.equal((await state()).assistant.delegated,false)
   assert.deepEqual(errors,[])
 }
 const attention=async()=>{
   const {token,claim,state,finish}=await connectStudio()
   const boot=await page.evaluate(()=>fetch('/api/v1/bootstrap').then(r=>r.json()))
   const baseId=boot.bases.find(b=>b.name==='Atlas').id
   for(const [title,reason] of [
       ['Verify the mobile checkout','Share the test link for the preview build. I checked the desktop flow and saved the results.'],
       ['Check the translated welcome page','The preview URL is missing. All six translations are ready to test.'],
       ['Run browser tests','The project checkout is missing. I prepared the regression cases.'],
       ['Review the release notes','I verified the launch notes against the change log. All checks passed.']
   ]){
     await page.evaluate(async data=>(await import('/assets/api.js')).command('records.save',data),
       {baseId,title,kind:'task',status:'review',priority:'normal',assignees:[boot.resources.find(r=>r.name==='Leo').id]})
     const j=await claim()
     await finish(j,title.startsWith('Review')?'complete':'block',reason)
   }
   const current=await state()
   assert.equal(current.attention.length,4)
   await page.goto(base+'/#base/'+baseId)
   await page.reload()
   await page.locator('.needs-issue').filter({hasText:'Files needed'}).first().click()
   await page.locator('.needs-main a[href="#sources/'+baseId+'"]').waitFor()
   assert.match(await page.locator('.needs-main').innerText(),/Run browser tests/)
   await page.goto(base+'/#dawn')
   await page.reload()
   const banner=page.locator('[data-needs-call]')
   await banner.getByText('Needs you').waitFor()
   assert.match(await banner.innerText(),/3 blocked/)
   await snapshot('attention-dawn')
   await banner.click()
   await page.locator('.needs').waitFor()
   if(mobile)await page.getByText('Share a preview link',{exact:true}).first().click()
   await page.locator('.needs-main h2').filter({hasText:'Share a preview link'}).waitFor()
   assert.equal(await page.locator('.needs details[open]').count(),0)
   assert.equal(await page.locator('.needs :checked').count(),0)
   const draft=page.locator('.needs textarea')
   const template=await draft.inputValue()
   assert.match(template,/preview link/)
   assert.doesNotMatch(template,/translations|desktop flow/)
   await snapshot('attention')
   await page.locator('[data-select-all]').click()
   const send=page.getByRole('button',{name:'Send & resume 2'})
   assert.ok(await send.isDisabled())
   await draft.click()
   await page.keyboard.insertText('https://preview.example.test')
   const body=await draft.inputValue()
   assert.ok(body.includes('https://preview.example.test')&&!body.includes('['))
   assert.ok(await send.isEnabled())
   await page.locator('[data-next]').click()
   assert.doesNotMatch(await draft.inputValue(),/preview.example.test/)
   if(mobile)await page.getByText('All groups').click()
   await page.locator('[data-needs-group]').filter({hasText:'Share a preview link'}).click()
   assert.equal(await draft.inputValue(),body)
   await page.locator('[data-prepare]').click()
   assert.match(await page.locator('dialog').innerText(),/Codex allowance/)
   await page.locator('dialog [data-confirm]').click()
   await page.locator('[data-brief=queued]').waitFor()
   const headers={Authorization:'Bearer '+token,'X-Dayguild-Agent-MCP':'1'}
   const brief=await (await api.post('/guild/worker/claim',{data:{mode:'byos'},headers})).json()
   assert.equal(brief.kind,'chat')
   assert.equal(brief.agentMcp,true)
   assert.equal(brief.personalTools,true)
   assert.equal(brief.reviewOnly,true)
   assert.equal(brief.interactive,undefined)
   assert.equal(JSON.parse(brief.prompt).length,2)
   assert.ok(!brief.prompt.includes('preview.example.test'))
   await finish(brief,'complete','Check whether both tasks use the same release. If so, one staging URL covers both checks.')
   await page.evaluate(()=>window.dispatchEvent(new Event('guild-refresh-activity')))
   await page.locator('[data-brief=done]').getByText(/same release/).waitFor()
   assert.equal((await state()).attention.length,4)
   assert.equal(await draft.inputValue(),body)
   await snapshot('attention-brief')
   await send.click()
   assert.match(await page.locator('dialog').innerText(),/preview.example.test/)
   await page.locator('dialog [data-confirm]').click()
   await page.getByText(/2 updates shared/).waitFor()
   assert.equal((await state()).attention.length,2)
   await page.locator('.needs-main a[href^="#sources/"]').waitFor()
   if(mobile)await page.getByText('All groups').click()
   await page.locator('[data-needs-group]').filter({hasText:'Review the result'}).click()
   await page.getByRole('button',{name:'Approve & close'}).click()
   await page.locator('dialog [data-confirm]').click()
   await page.getByText(/approved\./).waitFor()
   assert.equal((await state()).attention.length,1)
   assert.deepEqual(errors,[])
 }
 const workActivity=async()=>{
   const {token,state,claim,finish}=await connectStudio()
   const call=(path,data)=>page.evaluate(async({path,data})=>(await import('/assets/api.js')).request('/guild/'+path,'POST',data),{path,data})
   const boot=await page.evaluate(()=>fetch('/api/v1/bootstrap').then(r=>r.json()))
   const baseId=boot.bases.find(b=>b.name==='Atlas').id
   for(const [name,title] of [['Leo','Plan support coverage'],['Mira','Design onboarding']]){
     const agent=boot.resources.find(r=>r.name===name)
     await page.evaluate(async data=>(await import('/assets/api.js')).command('records.save',data),
       {baseId,title,kind:'task',status:'backlog',priority:'normal',assignees:[agent.id]})
   }
   await page.reload()
   const panel=page.locator('[data-work-activity]')
   const header=page.locator('[data-session-link]')
   const active=panel.locator('[data-active-run]')
   const windowSelect=panel.locator('[data-work-window]')
   const visibleCount=(locator,n)=>locator.filter({hasText:new RegExp('^'+n+'$')}).waitFor()
   const counts=async(sessions,tasks)=>{
     await visibleCount(panel.locator('[data-sessions]'),sessions)
     await visibleCount(panel.locator('[data-working-tasks]'),tasks)
     await visibleCount(header.locator('[data-session-count]'),sessions)
     assert.equal(await active.count(),sessions)
   }
   const metrics=async(created,worked,completed)=>{
     for(const [key,n] of Object.entries({created,worked,completed})){
       await visibleCount(panel.locator('[data-metric='+key+']'),n)
     }
   }
   const changeWindow=async(minutes,change)=>{
     const res=page.waitForResponse(r=>r.url()===base+'/guild/task-metrics?minutes='+minutes)
     await change()
     assert.equal((await res).status(),200)
   }
   // Creation and assignment alone are not work. Only the leased task is active.
   await metrics(2,0,0)
   await counts(0,0)
   const worker=await claim()
   assert.equal(JSON.parse(worker.prompt).agent,'Leo')
   const ids={id:worker.id,lease:worker.lease,threadId:'fixture-thread',turnId:'fixture-turn'}
   const progress=data=>post('worker/event',{...ids,type:'progress',interactive:true,...data},token)
   await post('worker/event',{id:worker.id,lease:worker.lease,type:'heartbeat'},token)
   await panel.getByText('Waiting for worker confirmation').waitFor()
   await counts(0,0)
   await metrics(2,0,0)
   await progress({turnId:'',interactive:false})
   await panel.getByText('Worker ready · waiting for Codex').waitFor()
   await counts(0,0)
   await progress({})
   await counts(1,1)
   await metrics(2,1,0)
   assert.equal(await active.getAttribute('data-active-run'),worker.id)
   assert.match(await active.innerText(),/Leo/)
   assert.match(await active.innerText(),/Plan support coverage/)
   assert.doesNotMatch(await active.innerText(),/Mira/)
   assert.ok(await panel.evaluate(el=>el.scrollWidth<=el.clientWidth+1))
   await snapshot('work-active')
   await changeWindow(5,()=>windowSelect.selectOption('5'))
   await metrics(2,1,0)
   await windowSelect.selectOption('custom')
   const minutes=panel.locator('[data-work-minutes]')
   await changeWindow(37,()=>minutes.fill('37'))
   await metrics(2,1,0)
   assert.equal(await minutes.inputValue(),'37')
   assert.ok(await panel.evaluate(el=>el.scrollWidth<=el.clientWidth+1))
   await snapshot('work-custom')
   await active.click()
   await page.locator('[data-run="'+worker.id+'"]').waitFor()
   await header.click()
   await page.waitForURL(base+'/#dawn/activity')
   await counts(1,1)
   // Paused for input is still state=running on the worker, but not active work.
   await progress({question:{requestId:'shift',questions:[{id:'slot',header:'Schedule',question:'Tried: Checked the rota.\nOnly you: Your availability is private.\nQuestion: Which shift?',isOther:true}]}})
   await counts(0,0)
   const waiting=(await state()).jobs.find(j=>j.id===worker.id)
   assert.equal(waiting.state,'running')
   await call('live',{id:worker.id,turnRef:waiting.turnRef,kind:'answer',requestId:'shift',answers:{slot:['Noon']}})
   const answer=await post('worker/live',{id:worker.id,lease:worker.lease},token)
   await progress({ack:answer.id})
   await counts(1,1)
   await finish(worker,'complete','The noon shift is covered.')
   await counts(0,0)
   // A run ready for review is not a completed task.
   await changeWindow(30,()=>windowSelect.selectOption('30'))
   await metrics(2,1,0)
   await call('job',{id:worker.id,action:'approve'})
   await metrics(2,1,1)
   // Active conversations use Codex but do not count as tasks.
   await call('chat',{text:'Help with the event plans'})
   const chat=await claim()
   assert.equal(chat.kind,'chat')
   await post('worker/event',{id:chat.id,lease:chat.lease,type:'progress',threadId:'chat-thread',turnId:'chat-turn'},token)
   await counts(1,0)
   await metrics(2,1,1)
   assert.match(await active.innerText(),/Dawn/)
   await page.goto(base+'/#portfolio')
   await page.getByRole('heading',{name:'Workspace overview'}).waitFor()
   await metrics(2,1,1)
   await counts(1,0)
   assert.equal(await windowSelect.inputValue(),'30')
   await snapshot('work-overview')
   await finish(chat,'complete','The plan is ready.')
   await counts(0,0)
   await header.click()
   await page.waitForURL(base+'/#dawn/activity')
   await counts(0,0)
   assert.deepEqual(errors,[])
 }
 const pausedPrerequisite=async()=>{
   await connectStudio()
   const boot=await page.evaluate(()=>fetch('/api/v1/bootstrap').then(r=>r.json()))
   const baseId=boot.bases.find(b=>b.name==='Atlas').id
   const record=await page.evaluate(async baseId=>(await import('/assets/api.js')).command('records.save',
     {baseId,kind:'task',title:'Review pilot schedule',priority:'normal',status:'backlog'}),baseId)
   const dependent=await page.evaluate(async({project,from})=>{
     const {command}=await import('/assets/api.js')
     const {fieldAccess,canPause,...schema}=project
     const other=await command('bases.save',{...schema,id:'',version:0,name:'Logistics',prefix:'LOG'})
     const next=await command('records.save',{baseId:other.id,kind:'task',title:'Prepare materials',priority:'normal',status:'backlog'})
     await command('dependencies.save',{from,to:next.id})
     return next.id
   },{project:boot.bases.find(b=>b.id===baseId),from:record.id})
   // Setup used the API, so reload the initial empty workspace before routing.
   await page.reload()
   await page.locator('.sidebar [data-nav="base/'+baseId+'"]').waitFor({state:'attached'})
   await page.goto(base+'/#base/'+baseId)
   const activeTab=await ctx.newPage()
   activeTab.setDefaultTimeout(7500)
   activeTab.on('pageerror',err=>errors.push(err.message))
   await activeTab.goto(base+'/#record/'+dependent)
   const draft=activeTab.locator('dialog[open] input[name=title]')
   await draft.fill('Keep this draft')
   await activeTab.locator('[data-extra-tab=dependencies]').click()
   await activeTab.locator('.dependency-row').waitFor()
   await page.getByRole('button',{name:'Pause project',exact:true}).click()
   await activeTab.getByText('A prerequisite is in a paused project.',{exact:false}).waitFor()
   assert.equal(await activeTab.locator('.dependency-row').count(),0)
   assert.equal(await draft.inputValue(),'Keep this draft')
   await page.getByRole('button',{name:'Resume project',exact:true}).click()
   await activeTab.locator('.dependency-row').waitFor()
   assert.equal(await draft.inputValue(),'Keep this draft')
   await activeTab.close()
   assert.deepEqual(errors,[])
 }
 const projectPause=async()=>{
   const {claim,finish,state}=await connectStudio()
   const boot=await page.evaluate(()=>fetch('/api/v1/bootstrap').then(r=>r.json()))
   const baseId=boot.bases.find(b=>b.name==='Atlas').id
   const save=data=>page.evaluate(async data=>(await import('/assets/api.js')).command('records.save',data),data)
   const record=await save({baseId,kind:'task',title:'Review pilot schedule',priority:'normal',status:'backlog',assignees:['dawn']})
   const task=await claim()
   await finish(task,'block','Tried: Checked both dates.\nOnly you: Your availability is private.\nQuestion: When should we launch?\nA. Monday\nB. Friday')
   await save({baseId,kind:'decision',priority:'high',status:'review',title:'Choose a format',
     description:'Stay within the existing budget.\nA. A small meetup\nB. A video call'})
   await page.reload()
   const nav=page.locator((mobile?'.global-tools':'.sidebar')+' [data-nav=decisions]')
   const badge=nav.locator('[data-decision-count],[data-decision-mobile]')
   const project=page.locator('.sidebar [data-nav="base/'+baseId+'"]')
   const openProject=async()=>{
     if(mobile)await page.getByRole('button',{name:'Open navigation'}).click()
     await project.click()
     await page.waitForURL(base+'/#base/'+baseId)
   }
   await badge.filter({hasText:/^2$/}).waitFor()
   await openProject()
   const pause=page.getByRole('button',{name:'Pause project',exact:true})
   const resume=page.getByRole('button',{name:'Resume project',exact:true})
   await page.getByText('Review pilot schedule',{exact:true}).first().waitFor()
   await pause.waitFor()
   await snapshot('project-active')
   // Other tabs may have a question or task open when a teammate pauses.
   const inboxTab=await ctx.newPage(), itemTab=await ctx.newPage()
   for(const tab of [inboxTab,itemTab]){
     tab.setDefaultTimeout(7500)
     tab.on('pageerror',err=>errors.push(err.message))
   }
   await inboxTab.goto(base+'/#decisions')
   await inboxTab.locator('.di [data-item]').first().waitFor({state:'attached'})
   await itemTab.goto(base+'/#record/'+record.id)
   await itemTab.locator('dialog[open] input[name=title]').waitFor()
   await pause.click()
   await resume.waitFor()
   await page.locator('[data-project-paused]').waitFor()
   assert.match(await project.textContent(),/Paused/)
   assert.doesNotMatch(await page.locator('body').innerText(),/Review pilot schedule|Choose a format|When should we launch/)
   assert.equal((await state()).decisions.length,0)
   await inboxTab.locator('.di [data-item]').first().waitFor({state:'detached'})
   await itemTab.locator('dialog[open]').waitFor({state:'detached'})
   await itemTab.locator('[data-project-paused]').waitFor()
   assert.doesNotMatch(await inboxTab.locator('body').innerText(),/Choose a format|When should we launch/)
   await itemTab.close()
   await inboxTab.close()
   await page.reload()
   await resume.waitFor()
   await snapshot('project-paused')
   await nav.click()
   await page.locator('.di').waitFor()
   assert.equal(await page.locator('.di [data-item]').count(),0)
   assert.doesNotMatch(await page.locator('body').innerText(),/Review pilot schedule|Choose a format|When should we launch/)
   assert.doesNotMatch(await nav.textContent(),/[1-9]/)
   await snapshot('paused-decisions')
   await openProject()
   await resume.click()
   await pause.waitFor()
   await badge.filter({hasText:/^2$/}).waitFor()
   await page.getByText('Review pilot schedule',{exact:true}).first().waitFor()
   await nav.click()
   await page.locator('.di [data-item]').first().waitFor({state:'attached'})
   assert.equal(await page.locator('.di [data-item]').count(),2)
   assert.equal((await state()).decisions.length,1)
   await snapshot('resumed-decisions')
   assert.deepEqual(errors,[])
 }
 const taskFiles=async()=>{
   const fs=require('node:fs'),path=require('node:path')
   await connectStudio()
   const {id}=await page.evaluate(async()=>{
     const {command}=await import('/assets/api.js')
     const boot=await fetch('/api/v1/bootstrap').then(r=>r.json())
     const baseId=boot.bases.find(b=>b.name==='Atlas').id
     return command('records.save',{baseId,kind:'task',title:'Review color samples',status:'backlog',priority:'normal'})
   })
   const editor=page.locator('dialog[open]:has(textarea[name=description])')
   const area=editor.locator('textarea[name=description]')
   const button=name=>editor.getByRole('button',{name,exact:true})
   const open=async()=>{
     await page.goto(base+'/#portfolio')
     await page.reload()
     await page.locator('[data-nav=dawn]').first().waitFor({state:'attached'})
     await page.goto(base+'/#record/'+id)
     await area.waitFor()
   }
   await open()
   const ticks=String.fromCharCode(96)
   const literal='<b id="untrusted">example</b> [javascript:void(0)]'
   const link='https://example.invalid/sample'
   const text=['# Color review','- Unit: *mm*','- '+ticks+'metric'+ticks,'['+link+']',literal,''].join('\n')
   await area.fill(text)
   await area.evaluate(el=>el.setSelectionRange(el.value.indexOf('Unit'),el.value.indexOf('Unit')+4))
   await button('Bold').click()
   const formatted=text.replace('Unit','**Unit**')
   assert.equal(await area.inputValue(),formatted)
   await area.evaluate(el=>el.setSelectionRange(el.value.length,el.value.length))
   const pictures=await page.evaluate(()=>['red','green','blue'].map(color=>{
     const canvas=document.createElement('canvas')
     canvas.width=720
     canvas.height=90
     const c=canvas.getContext('2d')
     const fill=c.createLinearGradient(0,0,720,0)
     fill.addColorStop(0,color)
     fill.addColorStop(1,'white')
     c.fillStyle=fill
     c.fillRect(0,0,720,90)
     return {name:'synthetic-'+color+'.png',alt:color+' gradient',data:canvas.toDataURL('image/png').split(',')[1]}
   }))
   const notes={name:'Review notes – 01.txt',data:Buffer.from('Sizes in mm.\r\nBlue & green.\n').toString('base64')}
   const place=async(file,method,skip=false)=>{
     if(file.alt)page.once('dialog',d=>skip?d.dismiss():d.accept(file.alt))
     if(method==='picker'){
       const event=page.waitForEvent('filechooser')
       await button('Attach files').click()
       await (await event).setFiles({name:file.name,mimeType:file.alt?'image/png':'text/plain',buffer:Buffer.from(file.data,'base64')})
     }else{
       assert.ok(await area.evaluate((el,{method,file})=>{
         const dt=new DataTransfer()
         dt.items.add(new File([Uint8Array.from(atob(file.data),b=>b.charCodeAt(0))],file.name,{type:'image/png'}))
         const opts={bubbles:true,cancelable:true}
         const e=method==='paste'?new ClipboardEvent(method,{...opts,clipboardData:dt}):new DragEvent(method,{...opts,dataTransfer:dt})
         return !el.dispatchEvent(e)
       },{method,file}))
     }
     if(skip)await editor.getByText(/Alt text is required/).waitFor()
     else await button('Download '+file.name).waitFor()
   }
   await place(pictures[0],'paste',true)
   assert.equal(await area.inputValue(),formatted)
   await place(pictures[0],'paste')
   await place(pictures[1],'drop')
   await place(pictures[2],'picker')
   await place(notes,'picker')
   const expected=await area.inputValue()
   assert.equal(expected.replace(/\[\[asset:[a-f0-9]{16}\]\]/g,''),formatted)
   const checkPreview=async()=>{
     await editor.getByRole('heading',{name:'Color review',exact:true}).waitFor()
     assert.equal(await editor.locator('li strong').innerText(),'Unit')
     assert.equal(await editor.locator('li em').innerText(),'mm')
     assert.equal(await editor.locator('li code').innerText(),'metric')
     assert.equal(await editor.locator('a[href="'+link+'"]').getAttribute('rel'),'noreferrer noopener')
     assert.equal(await editor.locator('#untrusted,a[href^="javascript:"]').count(),0)
     assert.ok((await editor.innerText()).includes(literal))
     await editor.locator('img[src^="data:image/png;base64,"]').nth(2).waitFor()
     for(const file of pictures){
       const img=editor.getByRole('img',{name:file.alt,exact:true})
       await img.waitFor()
       assert.ok(await img.evaluate(async (el,data)=>{
         await el.decode()
         const box=el.getBoundingClientRect()
         return el.naturalWidth===720 && box.width>0 && box.x>=0 && box.right<=innerWidth+1 &&
           el.src==='data:image/png;base64,'+data
       },file.data))
     }
     assert.ok(await editor.locator('.dialog-body').evaluate(el=>el.scrollWidth<=el.clientWidth+1))
   }
   await checkPreview()
   const save=page.waitForResponse(r=>r.url().endsWith('/commands/requests.execute')&&r.request().postDataJSON().operation==='records.save')
   await editor.locator('[data-save]').click()
   const reply=await save
   assert.equal(reply.status(),200)
   const {result:saved}=await reply.json()
   await editor.waitFor({state:'detached'})
   await open()
   assert.equal(await area.inputValue(),expected)
   if(mobile)await page.setViewportSize({width:360,height:740})
   await checkPreview()
   await button('Download '+pictures[1].name).scrollIntoViewIfNeeded()
   await snapshot('task-files')
   let downloads=0
   page.on('download',()=>downloads++)
   for(const file of [...pictures,notes]){
     const event=page.waitForEvent('download')
     const control=button('Download '+file.name)
     if(mobile)await control.tap()
     else await control.click()
     const download=await event
     assert.equal(download.suggestedFilename(),file.name)
     const dir=fs.mkdtempSync(path.join(shots,'download-'))
     const target=path.join(dir,download.suggestedFilename())
     await download.saveAs(target)
     assert.deepEqual(fs.readdirSync(dir),[file.name])
     assert.ok(fs.lstatSync(target).isFile())
     assert.equal(fs.readFileSync(target).toString('base64'),file.data)
     fs.unlinkSync(target)
     fs.rmdirSync(dir)
   }
   assert.equal(downloads,4)
   // Existing attachments count towards the quota even after a hard reload.
   const picker=page.waitForEvent('filechooser')
   await button('Attach files').click()
   await (await picker).setFiles({name:'one-mib.bin',mimeType:'application/octet-stream',buffer:Buffer.alloc(1024*1024)})
   await editor.getByText(/Files exceed 1 MiB/).waitFor()
   assert.equal(await area.inputValue(),expected)
   // A concurrent edit invalidates the displayed version for fresh downloads.
   await page.evaluate(async record=>(await import('/assets/api.js')).command('records.save',
     {...record,title:'Updated color samples'}),saved)
   await button('Download '+notes.name).click()
   await editor.getByText(/File unavailable/).waitFor()
   assert.equal(downloads,4)
   // A large synthetic image can only become a smaller JPEG after confirmation.
   const prompts=[]
   const resize=async d=>{
     prompts.push(d.type())
     if(d.type()==='prompt')await d.accept('Noise sample')
     else await d.accept()
   }
   page.on('dialog',resize)
   const original=await area.evaluate(async el=>{
     const canvas=document.createElement('canvas')
     canvas.width=800
     canvas.height=600
     const c=canvas.getContext('2d')
     const pixels=c.createImageData(800,600)
     for(let i=0;i<pixels.data.length;i+=65536)crypto.getRandomValues(pixels.data.subarray(i,i+65536))
     c.putImageData(pixels,0,0)
     const png=await new Promise(resolve=>canvas.toBlob(resolve,'image/png'))
     const dt=new DataTransfer()
     dt.items.add(new File([png],'noise.png',{type:'image/png'}))
     el.dispatchEvent(new DragEvent('drop',{dataTransfer:dt,bubbles:true,cancelable:true}))
     return png.size
   })
   assert.ok(original>1024*1024)
   await button('Download noise-review.jpg').waitFor()
   page.off('dialog',resize)
   assert.deepEqual(prompts,['prompt','confirm'])
   const resized=await editor.getByRole('img',{name:'Noise sample'}).getAttribute('src')
   assert.match(resized,/^data:image\/jpeg;base64,/)
   assert.ok(Buffer.from(resized.split(',')[1],'base64').length<1024*1024/3)
   assert.deepEqual(errors,[])
 }
 const linkedReview=async()=>{
   const {claim,state,finish}=await connectStudio()
   const boot=await page.evaluate(()=>fetch('/api/v1/bootstrap').then(r=>r.json()))
   const baseId=boot.bases.find(b=>b.name==='Atlas').id
   const command=(name,args)=>page.evaluate(async ([name,args])=>
     (await import('/assets/api.js')).command(name,args),[name,args])
   const get=id=>command('records.get',{id})
   const parent=await command('records.save',{baseId,kind:'task',title:'Review the label design',status:'backlog',priority:'normal'})
   const review=(title,description)=>command('records.save',{
     baseId,parentId:parent.id,kind:'decision',priority:'high',status:'review',title,description})
   const scope='Neither option publishes the site.'
   const label=await page.evaluate(()=>{
     const canvas=document.createElement('canvas')
     canvas.width=300
     canvas.height=70
     const draw=canvas.getContext('2d')
     draw.fillStyle='#153735'
     draw.fillRect(0,0,300,70)
     draw.fillStyle='#fff'
     draw.font='bold 20px sans-serif'
     draw.fillText('Width  28 mm',15,30)
     draw.font='14px sans-serif'
     draw.fillText('Height  12 mm',15,52)
     return canvas.toDataURL('image/png')
   })
   const context=['Check phone readability.','![Label with units]('+label+')',
     '[Reference](https://example.invalid/spec)','![Remote proof](https://example.invalid/proof.png)'].join('\n')
   const choose='Request changes — Enlarge the units before review.'
   const card=await review('Can you read the units?',
     context+'\nA. Accept — Keep the current label.\nB. '+choose+'\nReply '+parent.key+' A or B. '+scope)
   const remote=[],writes=[]
   page.on('request',req=>{
     if(new URL(req.url()).hostname==='example.invalid')remote.push(req.url())
     if(req.url().endsWith('/commands/requests.execute')&&req.postDataJSON().operation==='records.save')
       writes.push(req.postDataJSON().arguments)
   })
   const evidence=async root=>{
     const image=root.locator('img.dg-evidence[alt="Label with units"]')
     await image.scrollIntoViewIfNeeded()
     const size=await image.evaluate(async el=>{await el.decode();return [el.naturalWidth,el.clientWidth,el.parentElement.clientWidth]})
     assert.ok(size[0]>0&&size[1]>0&&size[1]<=size[2]+1)
     const reference=root.getByRole('link',{name:/Reference/})
     assert.equal(await reference.getAttribute('href'),'https://example.invalid/spec')
     assert.equal(await reference.getAttribute('target'),'_blank')
     assert.ok((await reference.getAttribute('rel')).includes('noreferrer'))
     assert.equal(await root.locator('a[href="https://example.invalid/proof.png"]').count(),1)
     assert.equal(await root.locator('script,img[src^="https:"]').count(),0)
     assert.ok((await root.innerText()).includes(scope))
     assert.deepEqual(remote,[])
   }
   await page.reload()
   const question=page.getByRole('region',{name:'Questions for you'}).locator('.dg-question')
   await evidence(question)
   await snapshot('linked-review-card')
   await page.goto(base+'/#record/'+card.id)
   const dialog=page.locator('dialog[open]')
   await evidence(dialog)
   await page.keyboard.press('Escape')
   await dialog.waitFor({state:'detached'})
   assert.equal((await get(card.id)).record.version,card.version)
   assert.equal((await state()).jobs.filter(j=>j.recordId===card.id).length,0)
   const inbox=page.locator('.di'),panel=inbox.locator('.di-content')
   const open=async item=>{
     await page.goto(base+'/#decisions/record-'+item.id)
     await panel.getByRole('heading',{name:item.title,exact:true}).waitFor()
     assert.equal(await panel.locator('h2').count(),1)
   }
   const saved=item=>page.waitForResponse(r=>r.url().endsWith('/commands/requests.execute')&&
     r.request().postDataJSON().operation==='records.save'&&r.request().postDataJSON().arguments.id===item.id)
   await open(card)
   await evidence(panel)
   await panel.getByText(/saved on the shared task/).waitFor()
   const choices=panel.locator('[data-choice]')
   assert.deepEqual(await choices.locator('strong').allTextContents(),['Accept','Request changes'])
   assert.deepEqual(await choices.locator('small').allTextContents(),['Keep the current label.','Enlarge the units before review.'])
   const note=panel.getByRole('textbox',{name:'Note or custom reply'})
   assert.ok(await note.evaluate(el=>el.scrollHeight<=el.clientHeight+1),'clipped reply hint')
   const extra='Keep each unit beside its value.'
   await note.fill(extra)
   await choices.first().focus()
   await page.keyboard.press('Tab')
   assert.ok(await choices.last().evaluate(el=>el===document.activeElement))
   await snapshot('linked-review-options')
   assert.equal(writes.length,0)
   const committed=saved(card)
   await page.keyboard.press('Enter')
   const response=await committed
   assert.equal(response.status(),200)
   assert.equal((await response.json()).replayed,false)
   const answer=choose+'\n'+extra
   const reply=panel.locator('.di-reply p')
   await reply.waitFor()
   assert.equal(await reply.textContent(),answer)
   assert.equal(writes.length,1)
   assert.equal(writes[0].version,card.version)
   const result=await get(card.id)
   assert.equal(result.record.version,card.version+1)
   assert.equal(result.record.parentId,parent.id)
   assert.deepEqual(result.record.assignees,['dawn'])
   assert.equal(result.record.description,'Decision recorded\n'+answer+'\n\n'+context+'\n'+scope)
   const edits=result.activity.filter(a=>a.action==='record.updated')
   assert.equal(edits.length,1)
   assert.equal(edits[0].actorId,boot.user.id)
   const original=(await get(parent.id)).record
   assert.equal(original.version,parent.version)
   assert.equal(original.childCount,1)
   const run=await claim()
   assert.equal((await state()).jobs.find(j=>j.id===run.id).recordId,card.id)
   const prompt=JSON.parse(run.prompt)
   assert.equal(prompt.agent,'Dawn')
   assert.ok(prompt.task.description.includes(answer)&&prompt.task.description.includes(scope))
   await finish(run,'complete','Recorded design feedback.')
   await page.reload()
   await reply.waitFor()
   if(mobile)await panel.locator('[data-list]').click()
   await inbox.locator('[data-tab=answered]').click()
   await inbox.locator('[data-item]').filter({hasText:card.title}).click()
   await reply.waitFor()
   assert.equal(await reply.textContent(),answer)
   await evidence(panel)
   assert.equal(await panel.locator('form,[data-choice]').count(),0)
   await panel.locator('a[href="#dawn/run/'+run.id+'"]').waitFor()
   assert.match(await panel.locator('.di-after').innerText(),/Ready for review/)
   await snapshot('linked-review-history')
   await page.goto(base+'/#attention/'+run.id)
   await page.getByRole('button',{name:'Approve & close'}).click()
   const confirm=dialog.getByRole('button',{name:'Share & close'})
   await confirm.waitFor()
   assert.equal((await get(card.id)).record.status,'review')
   await confirm.click()
   await page.getByText(/approved\./).waitFor()
   const closed=await get(card.id)
   assert.equal(closed.record.status,'done')
   assert.equal(closed.record.progress,100)
   assert.equal(closed.record.parentId,parent.id)
   assert.equal(closed.record.description,result.record.description)
   assert.equal(closed.comments.length,1)
   assert.equal((await get(parent.id)).record.version,parent.version)
   await open(card)
   await panel.locator('.di-after').filter({hasText:'Done'}).waitFor()
   assert.equal(await reply.textContent(),answer)
   await snapshot('linked-review-closed')
   assert.equal(writes.length,1)
   assert.deepEqual(errors,[])

   // Hold the original submission until a second authenticated tab commits
   // its own answer. Both writes use the gateway's real version checks.
   const untrusted='<script>window.untrustedReview=true</script>'
   const changed=await review('Include all projects in the review?',untrusted+'\nA. Add one project\nB. Keep the current scope')
   await open(changed)
   assert.equal(await panel.locator('script').count(),0)
   assert.equal(await page.evaluate(()=>window.untrustedReview),undefined)
   const peer=await ctx.newPage()
   await peer.goto(base+'/#decisions/record-'+changed.id)
   await peer.locator('.di-content [data-choice]').first().waitFor()
   const custom='Keep the current scope until the next review.'
   const before=writes.length
   const hold=base+'/api/v1/commands/requests.execute'
   let release,intercept
   const paused=new Promise(resolve=>{intercept=resolve})
   const resumed=new Promise(resolve=>{release=resolve})
   await page.route(hold,async route=>{intercept();await resumed;await route.continue()},{times:1})
   const conflict=saved(changed)
   await note.fill('Stale draft')
   await choices.first().click()
   await paused
   try{
     const other=peer.locator('.di-content')
     await other.getByRole('textbox',{name:'Note or custom reply'}).fill(custom)
     const submit=other.getByRole('button',{name:'Send custom reply'})
     if(mobile)await submit.tap()
     else await submit.press('Enter')
     await other.locator('.di-reply p').waitFor()
     assert.equal(await other.locator('.di-reply p').textContent(),custom)
   }finally{release()}
   assert.equal((await conflict).status(),409)
   await peer.close()
   await page.reload()
   await reply.waitFor()
   assert.equal(await reply.textContent(),custom)
   const latest=await get(changed.id)
   assert.equal(latest.record.version,changed.version+1)
   assert.equal(latest.record.description,'Decision recorded\n'+custom+'\n\n'+untrusted)
   assert.equal(latest.record.parentId,parent.id)
   assert.equal(latest.activity.filter(a=>a.action==='record.updated').length,1)
   assert.equal(writes.length,before+1)
   assert.equal((await state()).jobs.filter(j=>j.recordId===changed.id&&j.agentId==='dawn').length,1)
   assert.deepEqual(remote,[])
   assert.deepEqual(errors.filter(e=>e!=='409 /api/v1/commands/requests.execute'&&!/Failed to load resource: .*409/.test(e)),[])
 }
 const decisionInbox=async()=>{
   const {token,state,claim,finish}=await connectStudio()
   const cards=[
     ['Leo','Plan support coverage','Two people are available to help pilot users.','How should we handle support?','Use a shared inbox','Set up office hours'],
     ['Iris','Write the welcome email','Invitations are ready for a final edit.','Which tone fits the welcome email?','Warm and personal','Short and direct'],
     ['Mira','Design onboarding','New members need a quick introduction to Atlas.','What should new members see first?','A guided tour','A sample project'],
     ['Dawn','Schedule the pilot','The build is ready and 24 people have signed up. The full support team is available from Monday.','When should we launch the pilot?',
       'Launch this Friday — Collect feedback over the weekend.',
       'Wait until Monday — Have the whole team on hand.',
       'Start with a small group — Invite five people first.']
   ]
   // Each question originates from an actual assignment and a blocked worker turn.
   const boot=await page.evaluate(()=>fetch('/api/v1/bootstrap').then(r=>r.json()))
   const baseId=boot.bases.find(b=>b.name==='Atlas').id
   for(const [name,title,context,question,...choices] of cards){
     const agent=boot.resources.find(r=>r.name===name)
     await page.evaluate(async data=>(await import('/assets/api.js')).command('records.save',data),
       {baseId,title,kind:'task',status:'backlog',priority:'normal',assignees:[agent.id]})
     const task=await claim()
     assert.equal(JSON.parse(task.prompt).agent,name)
     await finish(task,'block',['Tried: '+context,'Only you: Your sign-off is required by the pilot agreement.','Question: '+question,...choices.map((s,i)=>'ABC'[i]+'. '+s)].join('\n'))
   }
   await page.reload()
   const nav=page.locator((mobile?'.global-tools':'.sidebar')+' [data-nav=decisions]')
   await nav.locator('[data-decision-count],[data-decision-mobile]').filter({hasText:/^4$/}).waitFor()
   await nav.click()
   const inbox=page.locator('.di')
   const panel=inbox.locator('.di-content')
   const rows=inbox.locator('[data-item]')
   const note=panel.getByRole('textbox',{name:'Note or custom reply'})
   const pilot=cards[3][3]
   await panel.getByRole('heading',{name:pilot}).waitFor()
   assert.equal(await rows.count(),4)
   assert.equal(await panel.locator('.di-context').innerText(),cards[3][2]+' Your sign-off is required by the pilot agreement.')
   assert.equal(await panel.locator('[data-choice]').count(),3)
   await snapshot('decision-inbox')
   const showList=async()=>{if(mobile)await panel.locator('[data-list]').click()}
   await showList()
   if(mobile)await snapshot('decision-list')
   const search=inbox.getByRole('searchbox',{includeHidden:true})
   await search.fill('Mira')
   assert.equal(await rows.count(),1)
   // Exclude Iris, which is between Mira and Leo in the unfiltered queue.
   await search.fill('should')
   assert.equal(await rows.count(),3)
   await rows.filter({hasText:pilot}).click()
   const hours='What time should office hours start?'
   const submit=async(button,agent,expected,nextTitle,followupQuestion=false)=>{
     const title=await panel.getByRole('heading').textContent()
     const sent=page.waitForResponse(r=>r.url()===base+'/guild/decision'&&r.request().method()==='POST')
     await button.click()
     const response=await sent
     assert.equal(response.status(),200)
     assert.equal(response.request().postDataJSON().answer,expected)
     const followup=await claim()
     assert.equal(followup.id,(await response.json()).jobId)
     const prompt=JSON.parse(followup.prompt)
     assert.equal(prompt.agent,agent)
     assert.equal(prompt.recordedDecisionsNewestFirst[0].answer,expected)
     if(followupQuestion)await finish(followup,'block','Tried: We have two available shifts.\nOnly you: Your availability is private.\nQuestion: '+hours+'\nA. Noon\nB. Evening')
     else await finish(followup,'complete','The plan has been updated.')
     if(nextTitle){
       await panel.getByRole('heading',{name:nextTitle,exact:true}).waitFor()
       assert.equal(await inbox.locator('[data-tab=pending]').getAttribute('aria-pressed'),'true')
       assert.equal(await rows.filter({hasText:nextTitle}).getAttribute('aria-current'),'true')
       assert.equal(await note.inputValue(),'')
       assert.equal(await panel.locator('.di-reply').count(),0)
       return
     }
     await panel.locator('.di-reply p').waitFor()
     assert.equal(await panel.locator('.di-reply p').textContent(),expected)
     assert.equal(await panel.getByRole('heading').textContent(),title)
     assert.equal(await panel.locator('form,[data-choice],[data-move]').count(),0)
     assert.equal(await inbox.locator('[aria-current=true]').count(),0)
   }
   const extra='Please include a short feedback form.'
   await note.fill(extra)
   await panel.locator('[data-move="1"]').click()
   assert.equal(await note.inputValue(),'')
   await panel.locator('[data-move="-1"]').click()
   assert.equal(await note.inputValue(),extra)
   const answer=cards[3][5]+'\n\n'+extra
   await submit(panel.getByRole('button',{name:/Wait until Monday/}),'Dawn',answer,cards[2][3])
   // A stray second click on the newly rendered choice must never send it.
   await panel.locator('[data-choice]').first().dispatchEvent('click',{detail:2})
   await page.evaluate(()=>window.dispatchEvent(new Event('guild-refresh-activity')))
   assert.equal((await state()).decisions.length,3)
   assert.equal(await rows.count(),2)
   assert.equal(await search.inputValue(),'should')
   await snapshot('decision-next')
   const custom='Show a blank canvas with a link to the tour.'
   await note.fill(custom)
   await submit(panel.getByRole('button',{name:'Send custom reply'}),'Mira',custom,cards[0][3])
   assert.equal(await rows.count(),1)
   assert.equal(await search.inputValue(),'should')
   const current=await state()
   assert.equal(current.decisions.length,2)
   assert.equal(current.answeredDecisions.length,2)
   for(const d of current.answeredDecisions){
     const record=await page.evaluate(async id=>(await import('/assets/api.js')).command('records.get',{id}),d.recordId)
     assert.deepEqual(record.record.assignees,[d.agentId])
     assert.equal(d.followupState,'review')
   }
   await page.reload()
   await panel.getByRole('heading',{name:cards[1][3]}).waitFor()
   await showList()
   await inbox.locator('[data-tab=answered]').click()
   assert.equal(await rows.count(),2)
   await rows.filter({hasText:pilot}).click()
   assert.equal(await panel.locator('.di-reply p').textContent(),answer)
   assert.match(await panel.locator('.di-after').innerText(),/Ready for review/)
   assert.equal(await panel.locator('[data-choice]').count(),0)
   await snapshot('decision-history')
   await showList()
   await inbox.locator('[data-tab=pending]').click()
   await rows.filter({hasText:cards[1][3]}).click()
   await submit(panel.getByRole('button',{name:cards[1][4]}),'Iris',cards[1][4],cards[0][3])
   await submit(panel.getByRole('button',{name:cards[0][5]}),'Leo',cards[0][5],null,true)
   const afterReply=await state()
   assert.equal(afterReply.decisionFollowups.length,1)
   assert.equal(afterReply.decisions.length,0)
   await page.evaluate(()=>window.dispatchEvent(new Event('guild-refresh-activity')))
   await panel.locator('.di-after').filter({hasText:'Blocked'}).waitFor()
   assert.equal(await panel.getByRole('heading').textContent(),cards[0][3])
   assert.equal(await inbox.locator('[data-count]').textContent(),'0')
   assert.equal(await nav.locator('[data-decision-count],[data-decision-mobile]').isVisible(),false)
   assert.equal(await rows.count(),0)
   await snapshot('decision-last-receipt')
   await page.evaluate(async()=>{await (await import('/assets/api.js')).request('/guild/chat','POST',{text:'Help with the event plans'})})
   const turn=await claim()
   const ids={id:turn.id,lease:turn.lease,threadId:'fixture-thread',turnId:'fixture-turn'}
   const progress=data=>post('worker/event',{...ids,type:'progress',interactive:true,...data},token)
   await progress({question:{requestId:'event',questions:[
     {id:'time',header:'Schedule',question:'When should we meet?',options:[{label:'Friday'},{label:'Saturday'}],isOther:true},
     {id:'place',header:'Venue',question:'Where should we meet?'}]}})
   await page.evaluate(()=>window.dispatchEvent(new Event('guild-refresh-activity')))
   await rows.filter({hasText:'When should we meet?'}).waitFor({state:'attached'})
   assert.equal(await panel.getByRole('heading').textContent(),cards[0][3])
   assert.equal(await panel.locator('form').count(),0)
   await showList()
   await rows.filter({hasText:'When should we meet?'}).click()
   await panel.getByRole('heading',{name:'When should we meet?'}).waitFor()
   await panel.locator('.di-part').nth(1).getByText('Venue',{exact:true}).waitFor()
   const sendAnswers=panel.getByRole('button',{name:'Send answers'})
   await panel.getByRole('button',{name:'Friday'}).click()
   await sendAnswers.click()
   await panel.locator('[role=alert]').getByText(/Answer each/).waitFor()
   await panel.locator('[data-note="0"]').fill('During lunch')
   await panel.locator('[data-note="1"]').fill('The festival tent')
   const sentLive=page.waitForResponse(r=>r.url()===base+'/guild/live')
   await sendAnswers.click()
   assert.equal((await sentLive).status(),200)
   await panel.locator('.di-reply p').waitFor()
   assert.match(await panel.locator('.di-reply p').textContent(),/During lunch\n2. The festival tent/)
   const delivered=await post('worker/live',{id:turn.id,lease:turn.lease},token)
   assert.equal(delivered.kind,'answer')
   assert.deepEqual(delivered.answers,{time:['Friday\n\nDuring lunch'],place:['The festival tent']})
   assert.equal((await state()).answeredDecisions[0].followupState,'awaiting_runner')
   await progress({ack:delivered.id})
   await finish(turn,'complete','Friday it is.')
   await page.reload()
   await inbox.locator('[data-tab=answered]').click()
   await rows.filter({hasText:'When should we meet?'}).click()
   assert.equal(await rows.count(),5)
   assert.match(await panel.locator('.di-reply p').textContent(),/During lunch\n2. The festival tent/)
   await snapshot('decision-live-reply')
   const legacy=await page.evaluate(async baseId=>(await import('/assets/api.js')).command('records.save',{
       baseId,kind:'decision',priority:'normal',status:'review',title:'Choose a format',
       description:'Stay within the existing budget.\nA. A small meetup\nB. A video call'
   }),baseId)
   // The existing inbox should notice a new record without a page reload.
   await showList()
   await inbox.locator('[data-tab=pending]').click()
   await rows.filter({hasText:'Choose a format'}).click()
   await panel.getByRole('heading',{name:'Choose a format'}).waitFor()
   await panel.getByText(/saved on the shared task/).waitFor()
   await note.fill('Keep it short.')
   await panel.getByRole('button',{name:'A video call'}).click()
   await panel.locator('.di-reply p').waitFor()
   assert.match(await panel.locator('.di-reply p').textContent(),/A video call\nKeep it short./)
   const imported=await claim()
   const prompt=JSON.parse(imported.prompt)
   assert.equal(prompt.agent,'Dawn')
   assert.equal(prompt.task.key,legacy.key)
   assert.match(prompt.task.description,/A video call\nKeep it short./)
   await finish(imported,'complete','Format chosen')
   await showList()
   await inbox.locator('[data-tab=answered]').click()
   await rows.filter({hasText:'Choose a format'}).click()
   assert.match(await panel.locator('.di-reply p').textContent(),/A video call\nKeep it short./)
   await showList()
   await inbox.locator('[data-tab=followups]').click()
   assert.equal(await rows.count(),1)
   assert.equal(await panel.locator('form').count(),0)
   await rows.filter({hasText:hours}).click()
   await panel.getByRole('heading',{name:hours}).waitFor()
   await snapshot('decision-followup')
   await page.goto(base+'/#decisions/'+afterReply.decisionFollowups[0].id)
   await inbox.locator('[data-tab=followups][aria-pressed=true]').waitFor({state:'attached'})
   await panel.getByRole('heading',{name:hours}).waitFor()
   await page.goto(base+'/#decisions/stale')
   await inbox.locator('[data-tab=pending][aria-pressed=true]').waitFor({state:'attached'})
   assert.equal(await panel.locator('form').count(),0)
   assert.equal(await rows.count(),0)
   await page.evaluate(async data=>(await import('/assets/api.js')).command('records.save',data),
      {baseId,title:'Check a test build',kind:'task',status:'backlog',priority:'normal',assignees:[boot.resources.find(r=>r.name==='Leo').id]})
   const task=await (await api.post('/guild/worker/claim',{data:{mode:'byos'},headers:{Authorization:'Bearer '+token,'X-Dayguild-Parallelism':'4'}})).json()
   assert.equal(task.humanApproval,true)
   const command='echo "<example>"'
   const live={id:task.id,lease:task.lease,threadId:'approval-thread',turnId:'approval-turn',type:'progress',interactive:true}
   for(const [requestId,label] of [['one','Decline'],['two','Approve once']]){
     await post('worker/event',{...live,question:{requestId,approval:{command,cwd:'/project',reason:'Check the test build'},questions:[{id:'command',question:'Allow this command once?'}]}},token)
     if(requestId==='one'){
       await page.goto(base+'/#decisions/'+task.id)
     }else{
       await panel.locator('.di-reply p').waitFor()
       await showList()
       await page.evaluate(()=>window.dispatchEvent(new Event('guild-refresh-activity')))
       await rows.filter({hasText:'Codex approval'}).click()
     }
     await panel.getByRole('heading',{name:'Allow this command once?'}).waitFor()
     assert.equal(await panel.locator('pre').first().textContent(),command)
     assert.equal(await panel.locator('textarea').count(),0)
     await snapshot('approval-'+requestId)
     const posted=page.waitForResponse(r=>r.url()===base+'/guild/live')
     await panel.getByRole('button',{name:label}).click()
     assert.equal((await posted).status(),200)
     const received=await post('worker/live',{id:task.id,lease:task.lease},token)
     assert.equal(received.kind,'approval')
     assert.equal(received.requestId,requestId)
     assert.deepEqual(received.answers,{command:[label]})
     await post('worker/event',{...live,ack:received.id},token)
   }
   await finish(task,'complete','Tested')
   assert.deepEqual(errors,[])
 }
 const membership=async()=>{
   const sidebar=page.locator('.sidebar')
   const openMenu=async()=>{if(mobile)await page.getByRole('button',{name:'Open navigation'}).click()}
   await page.goto(base+'/#settings')
   await openMenu()
   const navigation=sidebar.getByRole('navigation')
   await navigation.getByRole('button',{name:'My work'}).waitFor()
   const routes=await navigation.locator('[data-nav]').evaluateAll(nodes=>nodes.map(n=>n.dataset.nav))
   assert.equal(new Set(routes).size,routes.length)
   for(const route of ['guild','settings','access','account','specialists','codex','agents','agent-runs','portfolio','notifications','my-work','dawn','project','brands','resources','time','documents','activity','jobs','operations','automations','delivery','github','inbox'])assert.ok(routes.includes(route),route)
   await sidebar.evaluate(el=>Promise.all(el.getAnimations().map(anim=>anim.finished)))
   await snapshot('sidebar')
   await navigation.getByRole('button',{name:'Members & invites'}).click()
   await page.locator('form[data-op=invite]').waitFor()
   await openMenu()
   await navigation.getByRole('button',{name:'Settings',exact:true}).click()
   await page.getByRole('button',{name:'People & access'}).click()
   const invite=page.locator('form[data-op=invite]')
   await invite.waitFor()
   assert.equal(page.url(),base+'/#guild')
   await invite.locator('select[name=projectId]').selectOption('/')
   await invite.locator('input[name=email]').fill('guest@example.test')
   await snapshot('invite')
   const sent=page.waitForResponse(r=>r.url()===base+'/guild/invite' && r.request().method()==='POST')
   await invite.getByRole('button',{name:'Send invitation'}).click()
   assert.equal((await sent).status(),200)
   await page.getByText('Invitation requested.',{exact:true}).waitFor()
   await openMenu()
   await navigation.locator('summary').filter({hasText:'Access & security'}).click()
   await navigation.getByRole('button',{name:'Access control'}).click()
   const inviteLink=page.getByRole('link',{name:'Invite guest'})
   await inviteLink.waitFor()
   assert.equal(await sidebar.locator('details[open] [aria-current=page]').getAttribute('data-nav'),'access')
   assert.equal(await page.locator('[data-action=access-user]').count(),0)
   await inviteLink.click()
   await invite.waitFor()
   assert.deepEqual(errors,[])
 }
 const site=async()=>{
   await page.goto(base+'/site')
   await page.locator('#preview .issue').waitFor()
   assert.equal(await page.locator('header a[href="/guild/login?mode=login"]').count(),1)
   assert.ok(await page.locator('a[href="/guild/login?mode=signup"]').count()>=1)
   const checkHero=async()=>{
     const text=await page.locator('.hero .intro').boundingBox()
     const art=await page.locator('.hero .ticket').boundingBox()
     assert.ok(text.x+text.width<=art.x+1 || text.y+text.height<=art.y+1,'Hero copy overlaps the artwork')
   }
   await checkHero()
   await snapshot('site')
   await page.locator('.ticket [data-duration="1 hour"]').click()
   await page.locator('.see-draft').click()
   assert.match(await page.locator('#draft').innerText(),/5% of shoppers.*1 hour/)
   await page.locator('#approve').click()
   assert.equal(await page.locator('#tour-state').innerText(),'Done')
   await page.locator('#review [data-reset]').click()
   await page.locator('.step-title[data-go="1"]').click()
   await page.locator('#preview [data-duration="30 minutes"]').click()
   assert.match(await page.locator('#draft').innerText(),/5% of shoppers.*30 minutes/)
   if(!mobile){
     await page.setViewportSize({width:768,height:920})
     await checkHero()
   }
   assert.deepEqual(errors,[])
 }
 try{
   if(flow==='site')return await site()
   await page.goto(base+'/guild/login')
   if(flow==='decisions'){
     const {token}=await connectStudio()
     const bootstrap=await page.evaluate(()=>fetch('/api/v1/bootstrap').then(r=>r.json()))
     const project=bootstrap.bases.find(b=>b.kind==='project')
     // A legacy decision is answered in place, through one atomic record write.
     const decision=await page.evaluate(async baseId=>{
        const {command}=await import('/assets/api.js')
        await command('records.save',{baseId,kind:'decision',priority:'high',status:'review',
          title:'Do you approve the proposed handoff?',description:'Verification remains open.\nA. Approve handoff to Dawn\nB. Keep in review'})
        return command('records.save',{baseId,kind:'decision',priority:'high',status:'review',
          title:'Allow a separate test site?',description:'Check the missing-name fix without changing the live site. Stop before any charge.\n\nA. Allow free test setup\nB. Wait\n\nReply with P-001 and A or B in this chat, or write your own answer here.'})
     },project.id)
     await page.reload()
     const questions=page.getByRole('region',{name:'Questions for you'})
     const wait=questions.getByRole('button',{name:'Wait',exact:true})
     await wait.waitFor()
     assert.equal(await questions.getByText('Do you approve the proposed handoff?').count(),0)
     assert.ok((await wait.boundingBox()).y<page.viewportSize().height)
     await snapshot('decision')
     assert.doesNotMatch(await questions.innerText(),/this chat|A or B/)
     const savedDecision=page.waitForResponse(r=>r.url().endsWith('/commands/requests.execute')&&r.request().postDataJSON().operation==='records.save')
     await wait.click()
     assert.equal((await savedDecision).status(),200)
     const answered=await page.evaluate(async id=>{
        const {command}=await import('/assets/api.js')
        return command('records.get',{id})
     },decision.id)
     assert.equal(answered.record.version,decision.version+1)
     assert.deepEqual(answered.record.assignees,['dawn'])
     assert.equal(answered.comments.length,0)
     assert.match(answered.record.description,/Decision recorded\nWait/)
     assert.doesNotMatch(answered.record.description,/this chat|A or B/)
     const state=await page.evaluate(()=>fetch('/guild/me').then(r=>r.json()))
     assert.equal(state.jobs.filter(j=>j.recordId===decision.id&&j.agentId==='dawn').length,1)
     const task=await post('worker/claim',{mode:'byos'},token)
     assert.equal(task.kind,'task')
     assert.match(task.prompt,/Decision recorded/)
     assert.match(task.instructions,/request_user_input/)
     await page.goto(base+'/#record/'+decision.id)
     await page.locator('dialog .dg-response').getByText('Wait',{exact:true}).waitFor()
     assert.equal(await page.locator('.dg-choice').count(),0)
     await page.locator('dialog').evaluate(el=>Promise.all(el.getAnimations().map(anim=>anim.finished)))
     await snapshot('answered')
     // Save a custom reply from a real textarea and read it back through the
     // record API. The blank line must not turn a condition into background.
     const custom=await page.evaluate(async record=>{
        const {command}=await import('/assets/api.js')
        return command('records.save',{...record,id:'',key:'',version:0,title:'Allow a preview?'})
     },decision)
     await page.locator('dialog [data-close]').click()
     await page.locator('dialog .dg-response').waitFor({state:'detached'})
     await page.goto(base+'/#record/'+custom.id)
     const customPanel=page.locator('dialog .dg-response')
     await customPanel.locator('summary').click()
     await customPanel.getByLabel('Your answer').fill('Preview only\n\nKeep <units>.')
     await customPanel.getByRole('button',{name:'Send to Dawn'}).click()
     await customPanel.getByText('Assigned to Dawn',{exact:true}).waitFor()
     assert.equal(await customPanel.locator('p').textContent(),'Preview only\nKeep <units>.')
     const persisted=await page.evaluate(async id=>{
        const {command}=await import('/assets/api.js')
        return (await command('records.get',{id})).record
     },custom.id)
     assert.equal(persisted.version,custom.version+1)
     assert.deepEqual(persisted.assignees,['dawn'])
     assert.equal(persisted.description,'Decision recorded\nPreview only\nKeep <units>.\n\nCheck the missing-name fix without changing the live site. Stop before any charge.')
     await snapshot('answered-multiline')
     // A previous manual reply with Dawn assigned stays visible. Opening it
     // never answers again or creates another assignment.
     const previous=await page.evaluate(async record=>{
        const {command}=await import('/assets/api.js')
        const old=await command('records.save',{...record,id:'',key:'',version:0,title:'Use a separate site?'})
        await command('comments.create',{recordId:old.id,body:'Keep setup on hold for now.'})
        return command('records.save',{...old,assignees:['dawn']})
     },decision)
     await page.locator('dialog [data-close]').click()
     await page.locator('dialog .dg-response').waitFor({state:'detached'})
     await page.goto(base+'/#record/'+previous.id)
     const past=page.locator('dialog .dg-response')
     await past.getByText('Keep setup on hold for now.',{exact:true}).waitFor()
     assert.match(await past.innerText(),/Assigned to Dawn/)
     assert.doesNotMatch(await page.locator('dialog').innerText(),/this chat|A or B/)
     assert.equal(await past.locator('button').count(),0)
     await page.locator('dialog').evaluate(el=>Promise.all(el.getAnimations().map(anim=>anim.finished)))
     await snapshot('previous-reply')
     assert.deepEqual(errors,[])
     return
   }
   if(flow==='paused-prerequisite')return await pausedPrerequisite()
   if(flow==='project-pause')return await projectPause()
   if(flow==='specialist-hiring')return await specialistHiring()
   if(flow==='inactivity')return await inactivity()
   if(flow==='recovery')return await automaticRecovery()
   if(flow==='attention-volume')return await attentionVolume()
   if(flow==='first-goal')return await firstGoal()
   if(flow==='overview-activity')return await overviewActivity()
   if(flow==='notification-feed')return await notificationFeed()
   if(flow==='dawn-actions')return await dawnActions()
   if(flow==='workspace-check')return await workspaceCheck()
   if(flow==='delegation')return await delegation()
   if(flow==='attention')return await attention()
   if(flow==='work-activity')return await workActivity()
   if(flow==='task-files')return await taskFiles()
   if(flow==='linked-review')return await linkedReview()
   if(flow==='decision-inbox')return await decisionInbox()
   if(flow==='dawn')return await dawnProject()
   if(flow==='dawn-chat')return await dawnChat()
   if(flow==='sources')return await sources()
   if(flow==='hosts')return await connectedHosts()
   if(flow==='membership')return await membership()
   await page.goto(base+'/#codex')
   const install=page.locator('.g-connect')
   await install.getByText('Download Dayguild Connect').waitFor()
   await snapshot('install')
   for(const [system,archive] of [['macOS','darwin-arm64.zip'],['Linux','linux-amd64.tar.gz']]){
     const summary=install.locator('summary').filter({hasText:system})
     await summary.click()
     const section=summary.locator('..')
     await section.locator('a[href="/guild/download/'+archive+'"]').waitFor()
     assert.match(await section.innerText(),/--headless/)
     assert.match(await section.innerText(),/resume/)
     assert.doesNotMatch(await section.innerText(),/Codex CLI|go build/)
     await summary.evaluate(el=>el.scrollIntoView({block:'start'}))
     await snapshot('install-'+system)
     await summary.click()
   }
   await page.getByText('Advanced · Run on my machine with a pairing token',{exact:true}).click()
   await page.locator('.g-method summary').filter({hasText:'Linux'}).click()
   await page.getByText('"./Dayguild Connect/dayguild-worker" pair '+base,{exact:true}).waitFor()
   await page.getByRole('button',{name:'Create pairing token'}).waitFor()
   await page.goto('about:blank')
   await ctx.clearCookies()
   const link=await post('link/start',{})
   await page.goto(base+'/#connect='+link.id)
   const login=page.getByRole('link',{name:'Sign in',exact:true})
   await login.waitFor()
   assert.ok(!page.url().includes(link.id))
   await snapshot('login')
   await login.click()
   await page.getByText('Do these digits match the app?').waitFor()
   const form=page.locator('[data-op=approve-link]')
   assert.equal((await page.locator('.g-device-code').innerText()).replace(/ /g,''),link.code)
   await snapshot('confirm')
   if(!mobile)await figure('pair',page.locator('.g-connect'))
   await form.locator('button[type=submit]').click()
   assert.equal(await form.locator(':invalid').count(),1)
   assert.ok(await form.locator('[name=pairBackground]').isChecked())
   await form.locator('[name=match]').check()
   const approval=page.waitForResponse(r=>r.url()===base+'/guild/link/approve')
   await form.locator('button[type=submit]').click()
   assert.equal((await approval).status(),200)
   const {token}=await post('link/poll',{id:link.id},link.secret)
   const job=await post('worker/claim',{mode:'byos'},token)
   assert.equal(job.kind,'login')
   const send=event=>post('worker/event',{id:job.id,lease:job.lease,...event},token)
   await send({type:'device',verificationUrl:'https://auth.openai.com/codex/device',userCode:'DEMO-ONLY'})
   const device=page.locator('[data-openai-device]')
   await device.waitFor()
   assert.equal(await device.getAttribute('href'),'https://auth.openai.com/codex/device')
   await snapshot('device')
   if(!mobile)await figure('device',page.locator('article').filter({has:device}))
   await send({type:'status',connected:true,liveSupported:true,rateLimits:{primary:{usedPercent:17,windowDurationMins:300}},models:[{id:'sample',name:'Sample model',efforts:['low','medium','high'],defaultEffort:'medium',isDefault:true}]})
   await page.getByText('ChatGPT connected.',{exact:false}).waitFor()
   const config=page.locator('[data-op=config]')
   await config.locator('[name=model]').selectOption('sample')
   await config.locator('[name=effort]').selectOption('high')
   assert.ok(await config.locator('[name=background]').isChecked())
   assert.ok(!await config.locator('[name=autoClose]').isChecked())
   const saved=page.waitForResponse(r=>r.url()===base+'/guild/config')
   await config.getByRole('button',{name:'Save defaults'}).click()
   assert.equal((await saved).status(),200)
   await page.reload()
   await config.waitFor()
   assert.equal(await config.locator('[name=effort]').inputValue(),'high')
   await snapshot('connected')
   if(!mobile){
     await figure('status',page.locator('article').filter({has:page.locator('[data-guild-action=status]')}))
     await figure('defaults',page.locator('article').filter({has:config}))
   }
   await page.getByRole('link',{name:'Return to Dawn'}).click()
   await page.locator('[data-detailed-setup] > summary').click()
   const setup=page.locator('[data-op=setup]')
   await setup.waitFor()
   await page.locator('.dawn-intro [data-expression=welcome]').waitFor()
   await snapshot('setup')
   for(const [index,text] of ['Studio','Plan a product launch','Team brief','Studio launch','Dawn only','Approved release plan'].entries()){
     await page.getByText((index+1)+' of 7',{exact:true}).waitFor()
     if(index===1)await page.locator('.dawn-intro [data-expression=question]').waitFor()
     await setup.locator('textarea').fill(text)
     await setup.getByRole('button',{name:'Continue'}).click()
   }
   await setup.getByRole('button',{name:'Create workspace'}).waitFor()
   await page.locator('.dawn-intro [data-expression=review]').waitFor()
   await snapshot('review')
   if(!mobile)await figure('workspace',page.locator('.g-welcome'))
   const done=page.waitForResponse(r=>r.url()===base+'/guild/setup')
   await setup.getByRole('button',{name:'Create workspace'}).click()
   assert.equal((await done).status(),200)
   await setup.waitFor({state:'detached'})
   await page.locator('[data-work-activity]').waitFor()
   await page.locator('[data-guild-name]').getByText('Studio',{exact:true}).or(page.locator('[data-guild-name]').filter({hasText:'Studio'})).first().waitFor({state:'attached'})
   await page.getByText('Want to give me and the others a super brain?').waitFor()
   await page.locator('img[src="/assets/dawn-brain.png"]').evaluate(i=>i.decode())
   await snapshot('brain')
   if(!mobile)await figure('memory',page.getByRole('link',{name:'Connect Rembero'}).locator('xpath=ancestor::article[1]'))
   assert.equal(await page.getByRole('link',{name:'Connect Rembero'}).getAttribute('href'),'https://ledger.example.test/dayguild/connect')
   await page.getByRole('button',{name:'Not now'}).click()
   await page.getByText('Want to give me and the others a super brain?').waitFor({state:'detached'})
   await snapshot('ready')
   await page.locator('[data-page-head] a[href="#dawn/chat"]').click()
   await page.locator('[data-live-dawn] [data-expression=welcome]').waitFor()
   for(const [kind,state] of [['result','question'],['error','concern']]){
     const chat=page.locator('[data-op=chat]')
     await chat.locator('textarea').fill('Help me get started')
     const submitted=page.waitForResponse(r=>r.url()===base+'/guild/chat')
     await chat.getByRole('button',{name:'Send to Dawn'}).click()
     assert.equal((await submitted).status(),200)
     const turn=await post('worker/claim',{mode:'byos'},token)
     assert.equal(turn.kind,'chat')
     await send({id:turn.id,lease:turn.lease,type:'progress',threadId:'fixture-thread',turnId:'fixture-turn'})
     await page.locator('[data-live-dawn] [data-expression=working]').waitFor()
     if(kind==='result'){
       await snapshot('working')
       const ids={id:turn.id,lease:turn.lease,threadId:'fixture-thread',turnId:'fixture-turn'}
       const activity={status:'active',message:'I found two launch dependencies.',plan:[{step:'Read the project brief',status:'completed'},{step:'Draft the launch checklist',status:'inProgress'}],usage:{total:830,input:710,output:120,cached:74,context:64000},items:[{id:'p',type:'plan',label:'Launch checklist',status:'completed'}],diff:'- Review plan\n+ Review launch milestones'}
       const progress=more=>send({...ids,type:'progress',interactive:true,text:'Codex is working',activity,...more})
       const live=async body=>{
          const submitted=page.waitForResponse(r=>r.url()===base+'/guild/live')
          await body()
          assert.equal((await submitted).status(),200)
          return post('worker/live',{id:turn.id,lease:turn.lease},token)
       }
       await progress({})
       const run=page.locator('[data-run="'+turn.id+'"]')
       await run.getByText('Guide this run',{exact:true}).click()
       const steer=run.locator('[data-op=steer]')
       const input=steer.locator('textarea')
       await input.fill('Start with Thursday')
       await input.evaluate(el=>el.setSelectionRange(2,8))
       activity.message='I have one question before we set the date.'
       await progress({})
       await run.getByText(activity.message,{exact:false}).first().waitFor()
       assert.ok(await input.evaluate(el=>document.activeElement===el&&el.value==='Start with Thursday'&&el.selectionStart===2&&el.selectionEnd===8))
       await snapshot('steering')
       const instruction=await live(()=>steer.locator('button').click())
       assert.equal(instruction.kind,'steer')
       assert.equal(instruction.text,'Start with Thursday')
       await progress({ack:instruction.id,text:'Waiting for your answer',activity:{...activity,status:'waitingForInput'},question:{requestId:'date',questions:[{id:'week',header:'Launch week',question:'Which date works for the team?',options:[{label:'This Thursday',description:'Prepare the draft today'},{label:'Next Thursday',description:'Include a second review'}]}]}})
       const answer=run.locator('[data-op=answer]')
       await answer.locator('button[name=choice0]').first().waitFor()
       assert.equal(await answer.locator('input[type=radio]').count(),0)
       await page.locator('[data-live-dawn] [data-expression=question]').waitFor()
       await answer.evaluate(el=>el.closest('[data-run]').scrollIntoView({block:'start'}))
       await snapshot('user-input')
       await figure(mobile?'answer-mobile':'answer',answer)
       const choice=await live(()=>answer.getByRole('button',{name:/This Thursday/}).click())
       assert.equal(choice.requestId,'date')
       assert.deepEqual(choice.answers.week,['This Thursday'])
       await progress({ack:choice.id})
     }

     await send({id:turn.id,lease:turn.lease,type:kind,...(kind==='result'?{text:'Which milestone should we start with?'}:{error:'The connection was interrupted.'})})
     await page.locator('[data-live-dawn] [data-expression='+state+']').waitFor()
     await snapshot(state)
   }
   await page.goto(base+'/#codex')
   const upgrade=page.getByText('Download Dayguild Connect 2 and Studio',{exact:true})
   await upgrade.click()
   assert.equal(await upgrade.locator('..').locator('a[download]').count(),4)
   await upgrade.click()
   await page.getByText('83% left',{exact:true}).waitFor()
   const discover=page.locator('[data-guild-action=discover]')
   const refreshing=page.waitForResponse(r=>r.url()===base+'/guild/control')
   await discover.click()
   assert.equal((await refreshing).status(),200)
   const discovery=await post('worker/claim',{mode:'byos'},token)
   assert.equal(discovery.kind,'discover')
   await send({id:discovery.id,lease:discovery.lease,type:'features',features:{version:'Connect 2 · Codex 0.180.0',skills:['Design'],profiles:['Read only'],features:['Interactive questions']}})
   await page.locator('[data-runner-pairing="1"]').getByText(/Connect 2 · Codex 0.180.0/).waitFor()
   await page.locator('[data-panel=skills] summary').click()
   await page.getByText('Design',{exact:true}).first().waitFor()
   await snapshot('features')
   if(!mobile)await figure('capabilities',page.locator('[data-panel=skills]').locator('xpath=ancestor::article[1]'))
   const panel=page.locator('details[data-panel^=thread-]').first()
   await panel.locator('summary').click()
   const rename=panel.locator('form[data-op=thread-rename]')
   await rename.locator('input').fill('Launch planning')
   const renamed=page.waitForResponse(r=>r.url()===base+'/guild/thread')
   await rename.locator('button').click()
   assert.equal((await renamed).status(),200)
   const change=await post('worker/claim',{mode:'byos'},token)
   assert.equal(change.threadId,'fixture-thread')
   assert.deepEqual(change.operation,{action:'rename',text:'Launch planning'})
   await send({id:change.id,lease:change.lease,type:'thread',threadId:change.threadId})
   await panel.locator('summary').filter({hasText:'Launch planning'}).waitFor()
   await panel.evaluate(el=>el.scrollIntoView({block:'center'}))
   assert.equal(await page.locator('[data-refresh-banner]:visible').count(),0)
   await snapshot('conversations')
   if(illustrate&&!mobile){
     await figure('thread',panel)
     await page.goto(base+'/#specialists')
     const profile=page.locator('[data-op=profile][data-id=dawn]')
     await profile.locator('textarea').fill('Review the rollout plan. Ask for a date if one is missing.')
     await figure('profile',profile.locator('xpath=ancestor::article[1]'))
     await page.goto(base+'/#notifications')
     await figure('delivery',page.locator('aside').filter({has:page.locator('[data-op=preferences]')}))
   }
   const bootstrap=await page.evaluate(()=>fetch('/api/v1/bootstrap').then(r=>r.json()))
   const project=bootstrap.bases.find(b=>b.kind==='project')
   assert.ok(project)
   await page.goto(base+'/#base/'+project.id)
   const startImport=async()=>{
     await page.locator('[data-action=import]').click()
     await page.locator('[data-source]').selectOption('jira')
     await page.locator('[data-file]').setInputFiles({name:'jira.csv',mimeType:'text/csv',buffer:Buffer.from('Summary,Description,Status,Due date\nLaunch pilot,"Demo, one",Doing,2027-01-03\nLaunch pilot,Duplicate,Done,2027-01-03')})
     await page.getByText('1 duplicate skipped',{exact:false}).or(page.getByText('2 duplicates skipped',{exact:false})).first().waitFor()
   }
   await page.locator('[data-action=import]').click()
   await page.locator('[data-source]').selectOption('monday')
   await page.getByText('Or paste rows from a spreadsheet').click()
   await page.locator('[data-paste]').fill('Name\tStatus\tDate\nRead rollout rule\tDone\t2027-01-03')
   await page.locator('[data-check]').click()
   await page.getByText('1 ready',{exact:false}).first().waitFor()
   await page.locator('[data-paste]').fill('Edited')
   assert.equal(await page.locator('[data-import]').isDisabled(),true)
   await page.locator('[data-cancel]').click()
   await startImport()
   assert.match(await page.locator('[data-report]').innerText(),/1 ready/)
   await page.locator('[data-rows]').scrollIntoViewIfNeeded()
   await snapshot('import')
   if(!mobile)await figure('import',page.locator('dialog[open]'))
   const imported=page.waitForResponse(r=>r.url().endsWith('/commands/requests.execute')&&r.request().postDataJSON().operation==='records.import')
   await page.locator('[data-import]').click()
   assert.equal((await imported).status(),200)
   await page.locator('dialog[open]').waitFor({state:'detached'})
   await startImport()
   assert.equal(await page.locator('[data-import]').isDisabled(),true)
   await page.locator('[data-cancel]').click()
   await page.locator('[data-action=export]').click()
   await page.locator('[data-destination]').selectOption('github')
   if(!mobile)await figure('export',page.locator('dialog[open]'))
   const download=page.waitForEvent('download')
   await page.locator('[data-action=export-product]').click()
   const file=await download
   assert.match(file.suggestedFilename(),/-github\.tsv$/)
   const contents=require('fs').readFileSync(await file.path(),'utf8')
   assert.match(contents,/"Title"\t"Body"/)
   assert.match(contents,/"Launch pilot"\t"Demo, one"/)
   assert.deepEqual(errors,[])
 }catch(error){
   console.error(errors)
   console.error((await page.locator('body').innerText()).slice(0,450))
   await page.screenshot({path:shots+'/'+viewport+'-failure.png'})
   throw error
 }finally{await api.dispose();await browser.close()}
})().catch(err=>{console.error(err.message);process.exitCode=1})
`
