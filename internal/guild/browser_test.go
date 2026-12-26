package guild

import (
	"context"
	"crypto/rand"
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
func TestBrowserConnect(t *testing.T) { runBrowserFixture(t, "connect") }

func TestBrowserProjectPause(t *testing.T) { runBrowserFixture(t, "project-pause") }

func TestBrowserDecisions(t *testing.T) { runBrowserFixture(t, "decisions") }

func TestBrowserDecisionInbox(t *testing.T) { runBrowserFixture(t, "decision-inbox") }

func TestBrowserSpecialistHiring(t *testing.T) { runBrowserFixture(t, "specialist-hiring") }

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
			}
			listener := httptest.NewUnstartedServer(nil)
			origin := "http://" + listener.Listener.Addr().String()
			key := make([]byte, 32)
			if _, e := rand.Read(key); e != nil {
				t.Fatal(e)
			}
			server, e := New(Config{Data: home, Downloads: home, Origin: origin, Accounts: oauthAccounts, Ledger: oauthLedger, Assets: assets, Key: key})
			if e != nil {
				t.Fatal(e)
			}
			defer server.Close()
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
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "node", "-e", browserScript, module, origin, viewport, screenshots, flow)
			out, e := cmd.CombinedOutput()
			t.Logf("%s", out)
			if e != nil {
				t.Fatal(e)
			}
		})
	}
}

const browserScript = `
const [mod,base,viewport,shots,flow]=process.argv.slice(1)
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
 const projectPause=async()=>{
   await page.goto(base+'/guild/login')
   await page.locator('[data-nav=dawn]').first().waitFor({state:'attached'})
   const {project,decision,dependent}=await page.evaluate(async()=>{
     const {request,command}=await import('/assets/api.js')
     for(const [step,answer] of ['Studio','Plan a product launch','Team brief','Atlas','Dawn only','Pilot plan','confirm'].entries()){
       await request('/guild/setup','POST',{step,answer})
     }
     await request('/guild/memory-skip','POST',{})
     const boot=await request('/api/v1/bootstrap')
     const {fieldAccess,canPause,...schema}=boot.bases.find(b=>b.name==='Atlas')
     const other=await command('bases.save',{...schema,id:'',version:0,name:'Logistics',prefix:'LOG'})
     const save=(baseId,title,kind='task')=>command('records.save',{baseId,title,kind,priority:'normal',status:kind==='decision'?'review':'backlog'})
     const task=await save(schema.id,'Review pilot schedule')
     const decision=await save(schema.id,'Choose a format','decision')
     const dependent=await save(other.id,'Prepare materials')
     await command('dependencies.save',{from:task.id,to:dependent.id})
     return {project:schema.id,decision:decision.id,dependent:dependent.id}
   })
   await page.reload()
   const sidebar=page.locator('.sidebar [data-nav="base/'+project+'"]')
   await sidebar.waitFor({state:'attached'})
   await page.goto(base+'/#base/'+project)
   const pause=page.getByRole('button',{name:'Pause project',exact:true})
   const resume=page.getByRole('button',{name:'Resume project',exact:true})
   const task=page.getByText('Review pilot schedule',{exact:true}).first()
   const question=page.getByText('Choose a format',{exact:true}).first()
   await task.waitFor()
   await question.waitFor()
   await snapshot('project-active')
   // A second tab has the decision open. A third has a draft in a
   // separate project with a dependency on Atlas.
   const decisionTab=await ctx.newPage(), activeTab=await ctx.newPage()
   for(const tab of [decisionTab,activeTab]){
     tab.setDefaultTimeout(7500)
     tab.on('pageerror',err=>errors.push(err.message))
   }
   await decisionTab.goto(base+'/#record/'+decision)
   const editor=decisionTab.locator('dialog[open] input[name=title]')
   await editor.waitFor()
   assert.equal(await editor.inputValue(),'Choose a format')
   await activeTab.goto(base+'/#record/'+dependent)
   const draft=activeTab.locator('dialog[open] input[name=title]')
   await draft.fill('Keep this draft')
   await activeTab.locator('[data-extra-tab=dependencies]').click()
   await activeTab.locator('.dependency-row').waitFor()
   await pause.click()
   await resume.waitFor()
   assert.match(await sidebar.textContent(),/Paused/)
   assert.doesNotMatch(await page.locator('body').innerText(),/Review pilot schedule|Choose a format/)
   await editor.waitFor({state:'detached'})
   await decisionTab.locator('[data-project-paused]').waitFor()
   await decisionTab.close()
   await activeTab.getByText('A prerequisite is in a paused project.',{exact:false}).waitFor()
   assert.equal(await activeTab.locator('.dependency-row').count(),0)
   assert.equal(await draft.inputValue(),'Keep this draft')
   await page.reload()
   await resume.waitFor()
   await snapshot('project-paused')
   const visible=await page.evaluate(async()=>(await import('/assets/api.js')).command('records.list',{}))
   assert.deepEqual(visible.records.map(r=>r.id),[dependent])
   await resume.click()
   await pause.waitFor()
   await task.waitFor()
   await question.waitFor()
   await activeTab.locator('.dependency-row').waitFor()
   assert.equal(await draft.inputValue(),'Keep this draft')
   await activeTab.close()
   await snapshot('project-resumed')
   assert.deepEqual(errors,[])
 }
 const connectStudio=async()=>{
   // Set up through the normal authenticated APIs. TestBrowserConnect exercises
   // the individual pairing and setup screens.
   const link=await post('link/start',{})
   await page.locator('[data-nav=dawn]').first().waitFor({state:'attached'})
   await page.evaluate(async id=>{
     const {request}=await import('/assets/api.js')
     await request('/guild/link/approve','POST',{id,consent:true})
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
   await post('worker/event',{id:login.id,lease:login.lease,type:'status',connected:true},token)
   await page.evaluate(async()=>{await (await import('/assets/api.js')).request('/guild/config','POST',{background:true})})
   const finish=({id,lease},outcome,text)=>post('worker/event',{id,lease,type:'result',outcome,text},token)
   return {token,state,claim,finish}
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
   assert.equal(await panel.locator('.di-context').innerText(),'Tried: '+cards[3][2]+' Only you: Your sign-off is required by the pilot agreement.')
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
   assert.deepEqual(errors,[])
 }
 try{
   if(flow==='project-pause')return await projectPause()
   if(flow!=='connect')await page.goto(base+'/guild/login')
   if(flow==='specialist-hiring')return await specialistHiring()
   if(flow==='decision-inbox')return await decisionInbox()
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
     // A previous manual reply with Dawn assigned stays visible. Opening it
     // never answers again or creates another assignment.
     const previous=await page.evaluate(async record=>{
        const {command}=await import('/assets/api.js')
        const old=await command('records.save',{...record,id:'',key:'',version:0,title:'Use a separate site?'})
        await command('comments.create',{recordId:old.id,body:'Keep setup on hold for now.'})
        return command('records.save',{...old,assignees:['dawn']})
     },decision)
     await page.locator('dialog [data-close]').click()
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
   for(const box of await form.getByRole('checkbox').all())await box.check()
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
   await page.locator('[data-op=chat]').waitFor()
   await page.locator('[data-guild-name]').getByText('Studio',{exact:true}).or(page.locator('[data-guild-name]').filter({hasText:'Studio'})).first().waitFor({state:'attached'})
   await page.locator('[data-live-dawn] [data-expression=celebrate]').waitFor()
   await page.getByText('Want to give me and the others a super brain?').waitFor()
   await page.locator('img[src="/assets/dawn-brain.png"]').evaluate(i=>i.decode())
   await snapshot('brain')
   if(!mobile)await figure('memory',page.getByRole('link',{name:'Connect Rembero'}).locator('xpath=ancestor::article[1]'))
   assert.equal(await page.getByRole('link',{name:'Connect Rembero'}).getAttribute('href'),'https://ledger.example.test/dayguild/connect')
   await page.getByRole('button',{name:'Not now'}).click()
   await page.getByText('Want to give me and the others a super brain?').waitFor({state:'detached'})
   await snapshot('ready')
   for(const [kind,state] of [['result','question'],['error','concern']]){
     const chat=page.locator('[data-op=chat]')
     await chat.locator('textarea').fill('Help me get started')
     const submitted=page.waitForResponse(r=>r.url()===base+'/guild/chat')
     await chat.getByRole('button',{name:'Send to Dawn'}).click()
     assert.equal((await submitted).status(),200)
     const turn=await post('worker/claim',{mode:'byos'},token)
     assert.equal(turn.kind,'chat')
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
   await send({id:discovery.id,lease:discovery.lease,type:'features',features:{version:'Connect 2 · Codex 0.179.0',skills:['Design'],profiles:['Read only'],features:['Interactive questions']}})
   await page.getByText('Runner · Connect 2').waitFor()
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
 }catch(error){
   console.error(errors)
   console.error((await page.locator('body').innerText()).slice(0,450))
   await page.screenshot({path:shots+'/'+viewport+'-failure.png'})
   throw error
 }finally{await api.dispose();await browser.close()}
})().catch(err=>{console.error(err.message);process.exitCode=1})
`
