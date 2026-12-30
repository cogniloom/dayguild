import {test} from 'node:test';
import assert from 'node:assert/strict';
import {assignForm,homeQueue,newAssignment,previewAssignment,replyTarget,sendSuggestion,suggestions} from '../public/assets/dawn-actions.js';

const assistant={delegated:true,delegationVersion:3,connected:true,paired:true,background:true,online:true,autonomy:true};
const empty={id:'guild',userId:'member',assistant,jobs:[],setup:{done:true}};
const choice={id:'pick',version:2,recordVersion:3,recordId:'issue',projectId:'atlas',projectName:'Atlas',title:'Which device?',question:'Pick one',
    recommendation:'Use the <test> phone.',suggestedReply:'Use my iPhone.'};
const issue={...choice,id:'confirm',recordId:'second',state:'blocked',text:'Next step: Check the lab.\nOnly you: Tap the phone.',
    awaitEvidence:true,suggestedReply:'Use my test device.'};
const both={...empty,decisions:[choice],attention:[issue]};
const key=html=>html.match(/data-op="suggestion" data-id="([^"]+)"/)[1].replaceAll('&quot;','"');

test('home pins an editable reply to its exact audience, membership, grant, job and record',()=>{
    const page=homeQueue();
    const html=page.render(both);
    assert.match(html,/Private answer/);
    assert.match(html,/Use the &lt;test&gt; phone/);
    assert.doesNotMatch(html,/Shared issue|<test>/);
    const id=key(html);
    assert.equal(replyTarget(both,id).kind,'answer');
    for(const delta of [{id:'other'},{userId:'other'},{assistant:{...assistant,delegated:false}},
        {assistant:{...assistant,delegationVersion:5}},...[
            {id:'replacement'},{projectId:'other'},{version:3},{recordId:'other'},{recordVersion:4},{answer:'done'}
        ].map(v=>({decisions:[{...choice,...v}]}))]){
        assert.throws(()=>sendSuggestion({...both,...delta},id,'hello'),/changed/);
    }
    assert.throws(()=>sendSuggestion(both,id,'  '),/reply/);
    assert.throws(()=>sendSuggestion(both,id,'x'.repeat(481)),/reply/);
    const extra={...choice,id:'new'};
    assert.equal(key(page.render({...both,decisions:[extra,choice]})),id);
    page.sent(id);
    const next=page.render({...both,decisions:[extra]});
    assert.match(next,/Shared issue comment/);
    assert.match(next,/Tap the phone/);
    assert.equal(replyTarget(both,key(next)).kind,'comment');
    page.sent(key(next));
    assert.doesNotMatch(page.render({...empty,decisions:[extra]}),/data-op="suggestion"/);
    const stale=homeQueue();
    const original=key(stale.render(both));
    stale.sent(original);
    assert.doesNotMatch(stale.render({...empty,attention:[{...issue,recordVersion:5}]}),/data-op="suggestion"/);
});

test('commands, recruitment, follow-ups, access requests and uncertain outcomes keep dedicated controls',()=>{
    for(const v of [{hire:{name:'Alice'}},{followup:true},{suggestedReply:''},{recommendation:''},{answer:'sent'}]){
        assert.deepEqual(suggestions({...empty,decisions:[{...choice,...v}]}),[]);
    }
    for(const v of [{recovery:'unverified'},{state:'review'},{needsSource:true},{workspaceWait:'offline'},{waitingForBackground:true},{awaitEvidence:false}]){
        assert.deepEqual(suggestions({...empty,attention:[{...issue,...v}]}),[]);
    }
    const jobs=[{id:'one/two',interactive:true,state:'running',turnRef:'turn',question:{approval:{command:'private'},questions:[{}]}}];
    const page=homeQueue();
    const urgent=page.render({...both,jobs});
    assert.match(urgent,/#decisions\/one%2Ftwo/);
    assert.doesNotMatch(urgent,/data-op="suggestion"|private/);
    const old=key(page.render(both));
    assert.equal(key(page.render({...both,jobs})),old);
    assert.match(page.render({...both,jobs}),/Review command/);
    assert.match(page.render({...empty,decisions:[{...choice,followup:true}]}),/View follow-up/);
    assert.match(page.render({...empty,assistant:{...assistant,autonomy:false},autonomousRunner:true}),/Nothing needs your attention/);
    assert.match(page.render({...empty,autonomousRunner:false}),/Delegated work is paused/);
});

const atlas={id:'atlas',kind:'project',name:'Atlas',types:['task'],statuses:[{category:'todo',id:'ready'}],fieldAccess:{hidden:[],writable:['budget']}};
const ctx={boot:{user:{role:'admin'},resources:[{id:'dawn',kind:'agent'}],bases:[atlas]}};
test('assigning a goal uses a writable project without guessing among multiple choices',()=>{
    assert.match(assignForm(empty,ctx),/type="hidden" name="project" value="atlas"/);
    const many={boot:{...ctx.boot,bases:[atlas,{...atlas,id:'other',name:'New project'}]}};
    assert.match(assignForm(empty,many),/<select name="project" required/);
    assert.throws(()=>newAssignment(empty,many,'','task'),/active project/);
    assert.deepEqual(newAssignment(empty,ctx,'atlas','  Check CSV  '),{baseId:'atlas',title:'Check CSV',description:'',kind:'task',status:'ready',priority:'normal',assignees:['dawn']});
    const text='📱'.repeat(130)+'\nKeep every detail.';
    const saved=newAssignment(empty,ctx,'atlas',text);
    assert.equal(saved.description,text);
    assert.equal(saved.title,'📱'.repeat(60));
    for(const diff of [{paused:true},{archived:true},{kind:'product'},{fields:[{required:true}]},{statuses:[]},{types:['risk']}]){
        const blocked={boot:{...ctx.boot,bases:[{...atlas,...diff}]}};
        assert.equal(assignForm(empty,blocked),'');
        assert.throws(()=>newAssignment(empty,blocked,'atlas','task'),/active project/);
    }
    assert.equal(assignForm(empty,{boot:{...ctx.boot,user:{role:'viewer'}}}),'');
    assert.equal(assignForm({...empty,assistant:{...assistant,background:false}},ctx),'');
});

test('Dawn groups private checks by project and brief without proposing replies or counting old runs',()=>{
    const row={...issue,title:'Check build',suggestedReply:'',key:'ATL-1',brief:{id:'b1',state:'done',text:'Checked <build>. No receipt.'}};
    const live={...row,id:'other',key:'ATL-2',state:'uncertain',awaitEvidence:false};
    const running={...row,id:'third',key:'ATL-3',brief:{id:'b2',state:'running',text:'hidden partial'}};
    const waiting={...row,id:'x/4',key:'ABC-1',projectName:'<Harbor>',projectId:'two',brief:{id:'b3',state:'queued',text:'not started'}};
    const review={...row,id:'five',key:'ATL-5',state:'review',brief:undefined};
    const g={...empty,attention:[row,live,running,waiting,review],jobCounts:{task:{blocked:78}}};
    const page=homeQueue();
    const html=page.render(g);
    assert.match(html,/5 tasks across 2 projects/);
    assert.match(html,/3 blocked · 1 unknown outcome · 1 ready for approval/);
    assert.match(html,/Dawn’s private checks/);
    assert.equal(html.split('Checked &lt;build&gt;. No receipt.').length,2);
    assert.equal(html.split('data-panel="project-atlas"').length,2);
    assert.match(html,/3 tasks · 1 check ready · 1 check in progress/);
    assert.match(html,/&lt;Harbor&gt;.*1 task · Check queued/);
    for(const j of [row,live,running,waiting])assert.ok(html.includes('href="#attention/'+encodeURIComponent(j.id)+'">'+j.key));
    assert.doesNotMatch(html,/78 blocked|hidden partial|not started|<Harbor>|data-op="suggestion"|data-run-op|Retry run/);
    assert.doesNotMatch(page.render({...g,attention:[live,running,waiting].slice(1)}),/Checked|ATL-1|ATL-2/);
    assert.equal(page.render({...g,assistant:{...assistant,delegated:false}}),'');
});

test('a live private check refresh preserves reply identity and decision priority',()=>{
    const page=homeQueue();
    const before=key(page.render(both));
    const updated={...both,attention:[{...issue,brief:{id:'b1',state:'done',text:'Read-only findings'}}]};
    const html=page.render(updated);
    assert.equal(key(html),before);
    assert.match(html,/Read-only findings/);
    assert.doesNotMatch(html.match(/<form[^]*?<\/form>/)[0],/Read-only findings/);
    const urgent={id:'urgent',interactive:true,state:'running',turnRef:'turn',question:{approval:{command:'do not render'},questions:[{}]}};
    const initial=homeQueue().render({...updated,jobs:[urgent]});
    assert.ok(initial.indexOf('A command needs approval')<initial.indexOf('Read-only findings'));
    assert.doesNotMatch(initial,/data-op="suggestion"|do not render/);
});

test('activity shows private checks without counting them as task runs or chat sessions',async()=>{
    const {nowMarkup,liveWork}=await import('../public/assets/work-activity.js');
    const {runOverview}=await import('../public/assets/guild-runs.js');
    for(const state of ['running','queued']){
        const row={...issue,brief:{id:'b1',state,text:'Private text'}};
        const g={...empty,attention:[row,{...row,id:'two'}]};
        assert.deepEqual(liveWork(g).active,[]);
        for(const html of [runOverview(g),nowMarkup(g,{})]){
            assert.match(html,state==='running'?/Dawn is checking reports privately/:/A private check is queued/);
            assert.doesNotMatch(html,/Waiting for you|No active run|Private text/);
        }
    }
});

test('independent QA combines only matching waiting steps within a project, without turning checks into messages',()=>{
    const check={...issue,awaitEvidence:false,suggestedReply:'',id:'item/1',key:'A1',
        brief:{id:'b1',state:'done',text:'Previous investigation.'},
        verification:{state:'waiting',action:'Connect <Atlas> safely.',text:'Private evidence.'}};
    const pair={...check,id:'two',key:'A2',verification:{...check.verification,action:' Connect  <Atlas> safely. '}};
    const elsewhere={...check,id:'three',key:'B1',projectId:'two',projectName:'<Harbor>',brief:undefined};
    const other={...check,id:'four',key:'A4',verification:{state:'waiting',action:'Confirm the branch.'}};
    const without=[...['running','failed','verified'].map(state=>({...check,id:state,key:state,
        verification:{state,text:'Other evidence',action:'Ignore this action.'}})),
        {...check,id:'blank',key:'A5',verification:{state:'waiting',text:'No obvious action.'}}];
    const g={...empty,attention:[elsewhere,other,check,pair,...without]};
    const page=homeQueue();
    const html=page.render(g);
    assert.equal(html.split('data-panel="step-').length-1,3);
    assert.match(html,/Connect &lt;Atlas&gt; safely\.<small>Atlas · 2 tasks/);
    assert.match(html,/Connect &lt;Atlas&gt; safely\.<small>&lt;Harbor&gt; · 1 task/);
    assert.match(html,/5 waiting.*1 in progress.*1 inconclusive.*1 verified/);
    assert.match(html,/1 more step/);
    assert.ok(html.indexOf('Atlas · 2 tasks')<html.indexOf('Confirm the branch.'));
    assert.ok(html.indexOf('Independent QA')<html.indexOf('Previous investigation.'));
    assert.match(html,/<details data-panel="prior-reports">/);
    assert.match(html,/#attention\/item%2F1/);
    assert.doesNotMatch(html,/<Atlas>|<Harbor>|Private evidence|Ignore this action|<textarea|data-op=|data-run-op|complete|closed/i);
    assert.deepEqual(suggestions(g),[]);
    assert.doesNotMatch(page.render({...g,attention:without}),/data-panel="step-|Connect &lt;Atlas&gt;|Ignore this action/);
});

test('a verification update cannot replace a decision draft or mark an uncertain task done',async()=>{
    const {nowMarkup}=await import('../public/assets/work-activity.js');
    const page=homeQueue();
    const id=key(page.render(both));
    const checking={...both,attention:[{...issue,state:'uncertain',awaitEvidence:false,verification:{state:'running'}}]};
    const html=page.render(checking);
    assert.equal(key(html),id);
    assert.ok(html.indexOf('Private answer')<html.indexOf('Independent QA'));
    assert.match(nowMarkup(checking,{}),/Independent QA is checking/);
    const verified={...checking,attention:[{...checking.attention[0],verification:{state:'verified',action:'Untrusted reply'}}]};
    assert.match(page.render(verified),/1 verified/);
    assert.deepEqual(suggestions(verified),suggestions(checking));
    assert.doesNotMatch(page.render(verified),/Untrusted reply|task closed|task complete/i);
});

test('changed evidence and spent review turns stay visible without becoming new asks',()=>{
    const page=homeQueue();
    const before=key(page.render({...empty,attention:[issue]}));
    const exhausted={...issue,reviewTurnsRemaining:0,key:'A-1',verification:{state:'waiting'}};
    const stale={...issue,id:'stale',suggestedReply:'',reviewStale:true,key:'A-2'};
    const g={...empty,attention:[exhausted,stale]};
    const html=page.render(g);
    assert.match(html,/No reply needed/);
    assert.match(html,/No review turns left/);
    assert.match(html,/Evidence changed/);
    assert.match(html,/#attention\/confirm/);
    assert.match(html,/#attention\/stale/);
    assert.doesNotMatch(html,/data-op="suggestion"|Tap the phone|to review/);
    assert.throws(()=>sendSuggestion(g,before,'Ready'),/changed/);
    const uncertain={...exhausted,state:'uncertain'};
    assert.match(page.render({...g,attention:[uncertain,stale]}),/1 item to review/);
    const running={...exhausted,verification:{state:'running'}};
    const checking=page.render({...empty,attention:[running]});
    assert.match(checking,/in progress/);
    assert.doesNotMatch(checking,/No review turns left/);
});

test('the goal goes straight to one matching teammate, with a visible and overridable choice',()=>{
    const team=[{id:'one',name:'Scout',role:'Project specialist',kind:'agent'},
        {id:'two',name:'Pat',role:'Editor',kind:'agent',skills:['CSV','Proofreading']},
        {id:'person',name:'Member',kind:'person',skills:['CSV']},
        {id:'old',name:'Old',kind:'agent',skills:['CSV'],archived:true}];
    const make=rs=>({boot:{...ctx.boot,resources:[...ctx.boot.resources,...rs]}});
    const group=make(team);
    const html=assignForm(empty,group);
    assert.match(html,/name="teammate"/);
    assert.match(html,/Assign to Scout/);
    assert.doesNotMatch(html,/Member|Old/);
    const assign=(goal,choice='',context=group)=>newAssignment(empty,context,'atlas',goal,choice).assignees;
    assert.deepEqual(assign('Test a CSV export'),['two']);
    assert.deepEqual(assign('Fix a csvx export'),['one']);
    assert.deepEqual(assign('Proofreading needed','one'),['one']);
    assert.deepEqual(assign('CSV data','dawn'),['dawn']);
    for(const id of ['old','person','removed'])assert.throws(()=>assign('Check this',id),/agent/i);
    assert.deepEqual(assign('CSV notes','',make([team[1],{id:'other',kind:'agent',skills:['csv']}])),['dawn']);
    assert.deepEqual(assign('Need an editor'),['two']);
    assert.throws(()=>newAssignment(empty,group,'atlas','Test CSV','','one'),/changed/);
    assert.deepEqual(newAssignment({...empty,assistant:{...assistant,delegated:false}},group,'atlas','CSV').assignees,['dawn']);
});

test('coordinating Dawn routes goals to specialists without falling back to Dawn',t=>{
    const g={...empty,dawnCoordinates:true,assistant:{...assistant,delegated:false}};
    const one={id:'a',kind:'agent',name:'Ari',role:'Editor',skills:['CSV']};
    const two={id:'b',kind:'agent',name:'Scout',role:'Project specialist',skills:['CSV']};
    const team=(...members)=>({boot:{...ctx.boot,resources:[...ctx.boot.resources,...members]}});
    const without=team({...one,archived:true},{...two,kind:'person'});
    assert.doesNotMatch(assignForm(g,without),/<form|Assign to Dawn/);
    assert.match(assignForm({...g,owner:true},without),/#resources/);
    assert.throws(()=>newAssignment(g,without,'atlas','CSV','dawn'),/unavailable/);
    assert.match(assignForm(g,team(one)),/Assign to Ari/);
    assert.deepEqual(newAssignment(g,team(one),'atlas','Fix this').assignees,['a']);
    const both=team(one,two);
    const html=assignForm(g,both);
    assert.doesNotMatch(html,/value="dawn"|Assign to Dawn/);
    assert.match(html,/name="teammate"[^>]+required/);
    assert.match(html,/Choose a specialist/);
    for (const goal of ['Improve exports','CSV data']){
        assert.throws(()=>newAssignment(g,both,'atlas',goal),/Choose a specialist/);
        assert.deepEqual(newAssignment(g,both,'atlas',goal,'b','b').assignees,['b']);
    }
    assert.deepEqual(newAssignment(g,both,'atlas','Need an editor').assignees,['a']);
    assert.throws(()=>newAssignment(g,both,'atlas','Editor','','dawn'),/changed/);
    assert.throws(()=>newAssignment(g,both,'atlas','Editor','',''),/changed/);
    assert.throws(()=>newAssignment(g,both,'atlas','Editor','dawn','dawn'),/unavailable/);
    const data=new FormData();
    const before=globalThis.FormData;
    t.after(()=>{globalThis.FormData=before});
    globalThis.FormData=class {constructor(){return data}};
    const button={},select={},hint={};
    const form={dataset:{},querySelector:key=>key.includes('button')?button:key.includes('teammate')?select:hint};
    for(const [goal,choice,id] of [['Editor','','a'],['CSV','',''],['CSV','b','b']]){
        data.set('goal',goal);
        data.set('teammate',choice);
        previewAssignment(form,g,both);
        assert.equal(form.dataset.agent,id);
        assert.equal(select.required,!id);
        assert.equal(!!hint.textContent,!id);
        assert.equal(button.textContent,id==='a'?'Assign to Ari':id?'Assign to Scout':'Choose a specialist');
    }
});

test('Dawn distinguishes a possible evidence recheck from a task retry or a decision',()=>{
    const item={...issue,key:'A-1',state:'uncertain',artifactRecheck:true,reviewTurnsRemaining:0,
        verification:{state:'waiting',text:'No matching receipt.'}};
    const html=homeQueue().render({...empty,attention:[item]});
    assert.match(html,/No reply needed/);
    assert.match(html,/QA can check corrected evidence once/);
    assert.match(html,/1 unknown outcome/);
    assert.match(html,/#attention\/confirm/);
    assert.doesNotMatch(html,/data-op="suggestion"|No review turns left|to review/);
});
