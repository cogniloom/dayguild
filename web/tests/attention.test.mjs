import {test} from 'node:test';
import assert from 'node:assert/strict';
import {groups,attentionCount,attentionCall,nextStep,attentionSummary,exceptionDetail} from '../public/assets/attention.js';
import {nextDecisionKey} from '../public/assets/decision-inbox.js';
import {notificationFeed} from '../public/assets/guild-notifications.js';
import {suggestions} from '../public/assets/dawn-actions.js';

const row={state:'blocked',projectId:'one',projectName:'<b>Atlas</b>',awaitEvidence:true};
test('group by action and project ID, prioritizing shared fixes',()=>{
    const ready={...row,state:'review',awaitEvidence:false};
    const files={...row,needsSource:true};
    const other={...files,projectId:'two'};
    const attention=[row,ready,files,other,files];
    const g=groups(attention);
    assert.equal(g.length,4);
    assert.equal(g[0].kind,'files');
    assert.deepEqual(g[0].items,[files,files]);
    assert.equal(attentionSummary(attention),'4 blocked · 1 ready for approval');
    assert.doesNotMatch(attentionCall({attention}),/<b>Atlas/);
    assert.match(attentionCall({attention},'two'),/1 blocked/);
    assert.match(attentionCall({attention},'missing'),/hidden/);
});
test('held, uncertain and review results have separate actions',()=>{
    assert.equal(nextStep({...row,state:'uncertain'}),'uncertain');
    assert.equal(nextStep({...row,waitingForBackground:true}),'connection');
    assert.equal(nextStep({...row,workspaceWait:'Missing folder'}),'offline');
    assert.equal(nextStep({...row,state:'review'}),'review');
    assert.equal(nextStep(row),'evidence');
});

test('a held Dawn task keeps its report but suppresses retry and resume in both inboxes',()=>{
    const held={...row,coordinationHeld:true,version:2,recordVersion:5,id:'old',recordId:'task1',title:'Fix dashboard',
        text:'Last attempt <stopped>',recommendation:'Resume now',suggestedReply:'The export is ready.'};
    const g={attention:[held],jobs:[],notifications:[],assistant:{delegated:true}};
    assert.equal(nextStep(held),'specialist');
    assert.deepEqual(suggestions(g),[]);
    assert.equal(suggestions({...g,attention:[{...held,coordinationHeld:false}]}).length,1);
    assert.match(notificationFeed(g),/Specialist needed/);
    assert.doesNotMatch(notificationFeed(g),/Review suggested reply/);
    for(const state of ['uncertain','blocked','failed','queued']){
        const html=exceptionDetail({...held,state},'',false,'stale draft',[],true);
        assert.match(html,/#record\/task1/);
        assert.match(html,/Last attempt &lt;stopped&gt;/);
        assert.match(html,state==='uncertain'?/Check what finished/:/Replace Dawn with a specialist/);
        assert.doesNotMatch(html,/data-run-op|data-explain|stale draft|<textarea|Resume now/);
    }
    assert.match(exceptionDetail({...held,state:'review'},'',false),/data-run-op="approve"/);
});

test('delegated requests prioritize concrete, sendable replies and keep every action individual',()=>{
    const task={...row,version:1,recordVersion:2,suggestedReply:'Use the backup lab.'};
    const rows=[{...task,id:'files',needsSource:true,suggestedReply:undefined},
        {...task,id:'disabled',workspaceWait:'Connect offline',awaitEvidence:false},
        {...task,id:'placeholder',suggestedReply:'Use [preview link]'},
        {...task,id:'first'},{...task,id:'second'}];
    const delegated=groups(rows,'',true);
    assert.deepEqual(delegated.map(b=>b.items[0].id),['first','second','disabled','files','placeholder']);
    assert.ok(delegated.every(b=>b.items.length===1));
    assert.equal(groups(rows)[0].kind,'offline');
    const html=exceptionDetail({...task,suggestedReply:undefined},'',false,'');
    assert.match(html,/id="needs-update"[\s\S]*Full report/);
    assert.doesNotMatch(html,/data-select-all|data-prepare/);
});

test('delegated navigation skips new arrivals, filtered items and changed job or issue versions',()=>{
    const task={...row,version:2,recordVersion:3,suggestedReply:'Use the test device.'};
    const [a,b,c,d,other]=['a','b','c','d','other'].map(id=>({...task,id}));
    const keys=rows=>groups(rows,'',true).map(b=>b.key);
    const order=keys([a,b,c,d]);
    const remaining=new Set(keys([other,{...b,version:3},{...c,recordVersion:4},d,a]));
    assert.equal(nextDecisionKey(order,order[0],remaining),order[3]);
    assert.equal(nextDecisionKey(order,order[3],remaining),order[0]);
    remaining.delete(order[0]);
    assert.equal(nextDecisionKey(order,order[3],remaining),'');
    assert.equal(nextDecisionKey(order,keys([other])[0],remaining),'');
});

import {draftKey} from '../public/assets/attention.js';
import {replies,readyReply,replyType,reportStep} from '../public/assets/attention-guide.js';

test('lead request and prepared hint survive long reports without copying private text into a draft',()=>{
    const j={...row,text:'QA-012 remains in review. Obtain the integrated checkout and source manifest, or a CI receipt linking that source to a tested image digest.\n\nPrivate report. Run test results are ready.'};
    assert.equal(replyType(j),'source');
    assert.equal(reportStep(j).action,'Obtain the integrated checkout and source manifest, or a CI receipt linking that source to a tested image digest.');
    assert.doesNotMatch(replies[replyType(j)].draft,/QA-012|integrated|Private/);
    const later={...row,text:'Next step: Provide the preview link.\nSuggestion: Copy it from the preview build.\nChecked the test results.'};
    assert.deepEqual(reportStep(later),{action:'Provide the preview link.',suggestion:'Copy it from the preview build.'});
    assert.equal(replyType(later),'preview');
    assert.equal(replyType({...row,text:'Waiting for the reviewer.\nMissing preview URL has been resolved.'}),'other');
    assert.equal(replyType({...row,text:'A preview link was tested. All checks passed.'}),'other');
    assert.equal(replyType({...row,text:'Need repository access for the changes.'}),'access');
    assert.equal(replyType({...row,text:'Please send test results.'}),'test');
    assert.equal(replyType({...row,text:'Next step: Locate the CI receipt.'}),'build');
    assert.equal(replyType({...row,text:'Necesitamos una comprobación.'}),'other');
});

test('one project can share several distinct answers, with an explicit combined view',()=>{
    const preview={...row,text:'Please provide the staging URL.'};
    const second={...row,text:'Share the test link for this build.'};
    const ci={...row,text:'Missing CI receipt.'};
    const other={...row,projectId:'two',text:preview.text};
    const rows=[preview,second,ci,other,...Array(12).fill(row)];
    const guided=groups(rows);
    assert.equal(guided.length,4);
    assert.equal(guided[0].need,'preview');
    assert.deepEqual(guided[0].items,[preview,second]);
    assert.deepEqual(groups(rows,'one').map(b=>b.items.length),[15,1]);
    assert.ok(groups(rows,'one').every(b=>b.items.every(j=>j.projectId===b.items[0].projectId)));
});

test('no unchanged draft, empty slot or placeholder-only reply is sendable',()=>{
    for(const {draft} of Object.values(replies)){
        assert.equal(readyReply(draft),false);
        assert.equal(readyReply(draft+' more'),false);
        assert.equal(readyReply(draft.replace(/\[.*\]/,'   ')),false);
        assert.equal(readyReply(draft.replace(/\[.*\]/,'proof.example.test')),true);
    }
    assert.equal(readyReply('  '),false);
    assert.equal(readyReply('x'.repeat(481)),false);
    assert.equal(readyReply('My own update.'),true);
});

test('draft scope ignores order and brief polling but follows visible targets and both versions',()=>{
    const a={id:'a',version:2,recordVersion:1}, b={...a,id:'b'};
    assert.equal(draftKey([a,b]),draftKey([b,{...a,brief:{id:'b1',state:'done'}}]));
    for(const other of [[a],[b],[a,{...b,version:3}],[a,{...b,recordVersion:2}]]){
        assert.notEqual(draftKey([a,b]),draftKey(other));
    }
});

test('a missing receipt explains uncertainty and the access boundary before opening the original report',()=>{
    const recommendation='Check `upload.sent` or `file.received` because task creation alone cannot confirm phone submission.';
    const j={...row,text:'Next step: Enable read-only support access to the original December 4 task’s event metadata.\nRecommendation: '+recommendation,recommendation};
    const html=exceptionDetail(j,'',false,'');
    const beforeReport=html.split('Full report')[0];
    assert.match(beforeReport,/phone sent the upload/);
    assert.match(beforeReport,/December 4 task/);
    assert.match(beforeReport,/can’t grant access/);
    assert.doesNotMatch(beforeReport,/upload.sent|metadata|Retry run|upload failed/);
    assert.match(html,/upload.sent/);
    assert.doesNotMatch(exceptionDetail({...j,recommendation:'Check the computer.'},'',false,''),/phone sent/);
});
test('new reports lead with purpose and consequences and retain the original action',()=>{
    const text='Next step: Choose the delivery address.\nContext: We need to send your order today.\nTried: Two addresses are listed.\nOnly you: We need your preference.\nRecommendation: Use <home>.';
    const html=exceptionDetail({...row,text,recommendation:'Use <home>.'},'',false,'');
    assert.ok(html.indexOf('send your order')<html.indexOf('Choose the delivery'));
    assert.match(html,/Two addresses/);
    assert.match(html,/Use &lt;home&gt;/);
    assert.doesNotMatch(html,/<home>/);
});

test('an uncertain outcome shows the whole private check while keeping retry behind the full report',()=>{
    const brief={id:'check',state:'done',text:'File <exists>. Delivery remains unknown.'};
    const pending={...row,id:'one',key:'ATL-1',state:'uncertain',awaitEvidence:false,brief};
    const others=[pending,{...row,id:'two',key:'ATL-2',brief},{...row,id:'three',key:'ATL-3'}];
    const html=exceptionDetail(pending,'',false,undefined,others,true);
    const [main,report]=html.split('Full report');
    assert.match(main,/ATL-1, ATL-2 · Private/);
    assert.match(main,/File &lt;exists&gt;/);
    assert.doesNotMatch(main,/ATL-3|<exists>|Retry|retry|data-explain|<textarea/);
    assert.match(report,/data-run-op="retry"/);
    const taking={...pending,brief:{...brief,state:'running',text:'Partial output'}};
    assert.match(exceptionDetail(taking,'',false),/Dawn is checking/);
    assert.doesNotMatch(exceptionDetail(taking,'',false),/Partial output/);
    assert.match(exceptionDetail({...pending,brief:undefined},'',false,undefined,[],true),/data-explain/);
    const suggested={...row,brief,suggestedReply:'Use the lab phone.'};
    const detail=exceptionDetail(suggested,'',false,suggested.suggestedReply);
    assert.match(detail,/File &lt;exists&gt;/);
    assert.match(detail,/<textarea[^>]*>Use the lab phone\.<\/textarea>/);
});

test('latest independent findings precede old advice and never populate an issue comment',()=>{
    const item={...row,id:'one',key:'ATL-1',title:'Confirm delivery',text:'Next step: Check the package.',
        recommendation:'Old recommendation.',brief:{id:'check',state:'done',text:'Old report.'},
        verification:{state:'waiting',text:'The <receipt> is missing.',action:'Restore the <archive>.'}};
    const [main,details]=exceptionDetail(item,'',false,'').split('Full report');
    assert.match(main,/Waiting for evidence/);
    assert.match(main,/Restore the &lt;archive&gt;/);
    assert.match(main,/The &lt;receipt&gt;/);
    assert.match(main,/<textarea[^>]*><\/textarea>/);
    assert.doesNotMatch(main,/Old report|Old recommendation|Check the package|<archive>|Retry run/);
    assert.match(details,/Old report/);
    assert.match(details,/Old recommendation/);
    assert.match(details,/data-run-op="retry"/);
    const checking={...item,verification:{state:'running',text:'Unfinished finding',action:'Ignore'}};
    assert.doesNotMatch(exceptionDetail(checking,'',false),/Unfinished finding|Ignore/);
    assert.match(exceptionDetail({...item,brief:undefined},'',false,'My draft',[],true),/data-explain/);
    assert.match(exceptionDetail({...item,brief:undefined},'',false,'My draft',[],true),/>My draft<\/textarea>/);
});

test('the badge counts shared actions once and keeps every task available',()=>{
    const check=(id,action,projectId='one')=>({...row,id,version:1,recordVersion:1,projectId,verification:{state:'waiting',action}});
    const batch=[check('a','Collect report'),check('b',' Collect  report '),check('c','Collect report','two'),check('d','')];
    assert.equal(attentionCount(batch),2);
    const all=groups(batch,'',true);
    assert.equal(all.length,4);
    assert.equal(all[3].items[0].id,'d');
    assert.equal(attentionCount([{...batch[3],state:'uncertain'},{...batch[3],state:'review'},row]),3);
    assert.equal(attentionCount([{...row,verification:{state:'running'}}]),0);
});

test('exhaustion and stale evidence explain a wait without implying a new question',()=>{
    const stale={...row,id:'stale',title:'Delivery',text:'Next step: Restore the old workspace.',reviewStale:true,needsSource:true};
    const exhausted={...row,id:'limit',reviewTurnsRemaining:0,suggestedReply:'Do this again.',title:'Delivery'};
    assert.equal(attentionCount([stale,exhausted]),0);
    const [main,report]=exceptionDetail(stale,'Set up workspace',false,'').split('Full report');
    assert.match(main,/Evidence changed/);
    assert.doesNotMatch(main,/old workspace|Set up workspace/);
    assert.match(report,/old workspace/);
    const stopped=exceptionDetail(exhausted,'',false,'Old draft');
    assert.match(stopped,/No review turns left/);
    const detail=exceptionDetail({...exhausted,assignmentTurns:6,additionalChecks:2},'',false);
    assert.match(detail,/6 assignment turns \+ 2 additional checks/);
    assert.match(detail,/timed-out turn/);
    assert.doesNotMatch(exceptionDetail({...row,assignmentTurns:2,reviewTurnsRemaining:6},'',false),/timed-out turn/);
    assert.doesNotMatch(stopped,/textarea|Share &amp; resume|Old draft/);
    assert.match(stopped,/data-run-op="retry"/);
    const manual={...exhausted,verification:{state:'waiting',action:'Confirm the branch.'}};
    assert.equal(attentionCount([manual,{...stale,state:'uncertain'},{...stale,state:'review'},{...stale,recovery:'unverified'}]),4);
    assert.match(exceptionDetail(manual,'',false),/Confirm the branch/);
});

test('a corrected artifact can be checked once without replaying an interrupted task',()=>{
    const item={...row,state:'uncertain',recovery:'unverified',assignmentTurns:6,additionalChecks:2,
        artifactRecheck:true,reviewTurnsRemaining:0,verification:{state:'waiting',text:'Tests must precede deployment.'}};
    assert.equal(attentionCount([item]),0);
    const html=exceptionDetail(item,'',false,'stale draft',[],true);
    assert.match(html,/QA can check corrected evidence once/);
    assert.match(html,/original outcome is unconfirmed/);
    assert.match(html,/Tests must precede deployment/);
    assert.doesNotMatch(html,/data-run-op="retry"|data-explain|trying again|stale draft|No review turns left/);
    const live={...item,artifactRecheck:false,additionalChecks:3,verification:{state:'running'}};
    assert.equal(attentionCount([live]),0);
    const checking=exceptionDetail(live,'',false);
    assert.match(checking,/Final review in progress/);
    assert.doesNotMatch(checking,/data-run-op="retry"|corrected evidence once/);
    assert.equal(attentionCount([{...item,artifactRecheck:false}]),1);
    assert.equal(attentionCount([{...item,verification:{state:'waiting',action:'Approve access.'}}]),1);
});

test('specialist waits keep the current report visible without implying QA reviewed the repair',()=>{
    const item={...row,specialistWaiting:true,text:'The <build> is still unavailable.'};
    assert.equal(attentionCount([item]),0);
    const [main]=exceptionDetail(item,'',false,'').split('Full report');
    assert.match(main,/Specialist waiting for evidence/);
    assert.match(main,/The &lt;build&gt; is still unavailable/);
    assert.doesNotMatch(main,/Independent QA|<build>|Retry run/);
    const followup={...item,verification:{state:'waiting',action:'Authorize access.',text:'Current QA report.'}};
    assert.equal(attentionCount([followup]),1);
    const [fresh]=exceptionDetail(followup,'',false).split('Full report');
    assert.match(fresh,/Authorize access/);
    assert.doesNotMatch(fresh,/Specialist waiting|still unavailable/);
});

test('only coordinated delegation separates team follow-up from member requests',async()=>{
    const {needsMember,inboxName}=await import('../public/assets/attention.js');
    const {homeQueue}=await import('../public/assets/dawn-actions.js');
    const stopped={...row,kind:'task',agentName:'<Leo>',title:'Prepare draft',text:'Checks stopped.',id:'draft',recordId:'r',version:1,recordVersion:2};
    const unknown={...stopped,id:'unknown',state:'uncertain',recovery:'unverified',text:'Private result <missing>.'};
    const attention=[stopped,unknown,{...stopped,id:'limit',reviewTurnsRemaining:0}];
    const g={assistant:{delegated:true,paired:true,online:true,background:true,connected:true,autonomy:true},dawnCoordinates:true,
        attention,jobs:[],notifications:[{id:'notice',jobId:'unknown',title:'Result',body:'Old notice.'}]};
    for(const mode of [{...g,dawnCoordinates:false},{...g,assistant:{delegated:false}}]){
        assert.equal(attentionCount(attention,mode),2);
        assert.equal(inboxName(mode),'Needs you');
        assert.doesNotMatch(notificationFeed(mode),/Team follow-up/);
    }
    assert.equal(inboxName(g),'Task inbox');
    assert.equal(attentionCount(attention,g),0);
    assert.ok(attention.every(j=>!needsMember(j,g)));
    assert.match(attentionCall(g),/Team follow-up.*unknown outcome/);
    const feed=notificationFeed(g);
    assert.match(feed,/Team follow-up · 3/);
    assert.match(feed,/Result unconfirmed.*&lt;Leo&gt;/);
    assert.match(feed,/Mark all as read \(1\)/);
    assert.doesNotMatch(feed,/Waiting for you|<Leo>|Old notice|automatic retry|will retry/i);
    assert.match(homeQueue().render(g),/Team follow-up/);
    for(const j of attention)assert.equal(feed.split('#attention/'+j.id).length,2);
    const detail=exceptionDetail(unknown,'',false,undefined,attention,true,g);
    assert.match(detail,/Team follow-up · &lt;Leo&gt;/);
    assert.match(detail,/Result unconfirmed/);
    assert.match(detail,/Full report[\s\S]*Private result &lt;missing&gt;/);
    assert.match(detail,/Full report[\s\S]*data-run-op="retry"/);
});

test('team inbox keeps current evidence, access, decision, connection and approval requests actionable',async()=>{
    const {needsMember}=await import('../public/assets/attention.js');
    const base={...row,kind:'task',id:'base',title:'Draft',agentName:'Leo',text:'Stopped',version:1,recordVersion:2};
    const g={assistant:{delegated:true},dawnCoordinates:true,jobs:[],notifications:[]};
    const required=[{coordinationHeld:true},{recovery:'held'},{workspaceWait:'Missing workspace.'},{waitingForBackground:true},
        {needsSource:true},{state:'review'},{text:'Next step: Grant access.'},{text:'Context: missing files.\nOnly you: Approve the grant.'},
        {text:'Please provide the release receipt.'},{suggestedReply:'Use the first build.'}];
    for(const extra of required)assert.ok(needsMember({...base,...extra},g),JSON.stringify(extra));
    const action={state:'waiting',action:'Provide the build receipt.'};
    const rows=[base,{...base,id:'a',verification:action},{...base,id:'b',state:'uncertain',verification:action},
        {...base,id:'old',reviewStale:true,verification:action},{...base,id:'busy',verification:{state:'running'}}];
    assert.equal(attentionCount(rows,g),1);
    assert.equal(groups(rows,'',true,g)[0].items[0].id,'a');
    const feed=notificationFeed({...g,attention:rows,decisions:[{...base,id:'decision',question:'Which revision?'}],
        jobs:[{...base,id:'permit',state:'running',turnRef:'run',interactive:true,question:{approval:{command:'private'},questions:[{}]}}]});
    assert.match(feed,/3 items to review/);
    assert.match(feed,/#decisions\/decision/);
    assert.match(feed,/#decisions\/permit/);
    assert.equal(feed.match(/Provide the build receipt/g).length,1);
    assert.match(feed,/Team follow-up · 3/);
});

test('passive next steps stay with the team while explicit approvals and sign-in stay in the member inbox',async()=>{
    const {needsMember}=await import('../public/assets/attention.js');
    const {homeQueue}=await import('../public/assets/dawn-actions.js');
    const g={assistant:{delegated:true},dawnCoordinates:true,jobs:[],notifications:[]};
    const waits=['Wait for the participant’s clarification in conversation 42.','Wait until tomorrow.','Please await QA.',
        'On hold pending external approval.','Hold until the timer expires.','Waiting for a supplier.'];
    const attention=waits.flatMap((step,i)=>[
        {...row,id:'task'+i,text:'Next step: '+step},
        {...row,id:'qa'+i,verification:{state:'waiting',action:step}}]);
    assert.equal(attentionCount(attention,g),0);
    assert.doesNotMatch(notificationFeed({...g,attention}),/Waiting for you|items to review/);
    assert.doesNotMatch(homeQueue().render({...g,attention}),/aria-label="Next steps"/);
    for(const step of ['Sign in to Codex.','Approve the command.','Waiting for your approval.','Wait until you sign in.\nOnly you: Sign in.']){
        assert.ok(needsMember({...row,text:'Next step: '+step},g),step);
    }
});
