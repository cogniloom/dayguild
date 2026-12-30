import test from 'node:test';
import assert from 'node:assert/strict';
import {answerUpdate,openDecision,readDecision} from '../public/assets/decisions.js';
import {liveControls,livePayload} from '../public/assets/guild-runs.js';

const record={id:'sample',key:'TEST-002',baseId:'project',parentId:'parent',version:7,kind:'decision',
    status:'review',tags:['decision'],assignees:['member'],fields:{team:'QA'},
    description:'Stop before any charge.\n\nA. Free setup\nB. Wait\n\nReply with TEST-001 and A or B in this chat, or write your own answer here.'};

test('one save preserves identity, version, context and limits, removes reply directions and routes the chosen answer',()=>{
    for(const [suffix,limit] of [
        ['Reply TEST-001 A or B. Nothing is published.','Nothing is published.'],
        ['Reply A or B in chat. No changes made.','No changes made.'],
        ['No restart or spending is included.','No restart or spending is included.']
    ]){
        const r={...record,description:record.description.replace(/Reply.*/,suffix)};
        const q=readDecision(r);
        assert.deepEqual(q.choices,['Free setup','Wait']);
        assert.equal(q.context,'Stop before any charge.\n'+limit);
        const saved=answerUpdate(r,q.choices[1]);
        assert.deepEqual(JSON.parse(JSON.stringify(saved)),{...r,assignees:['dawn'],description:'Decision recorded\nWait\n\n'+q.context});
        assert.equal(readDecision(saved).answer,'Wait');
        assert.throws(()=>answerUpdate(saved,'Free setup'));
    }
    assert.equal(readDecision(record).context,'Stop before any charge.');
    assert.deepEqual(record.assignees,['member']);
});
test('imported choices, multiline notes and recorded replies keep scope separate across line endings',()=>{
    for(const nl of ['\n','\r\n','\r']){
        const card={...record,description:['A. Free setup','B. Wait','Reply A or B. Only if free.'].join(nl)};
        const q=readDecision(card);
        assert.deepEqual(q.choices,['Free setup','Wait']);
        const saved=answerUpdate(card,[q.choices[0],'','B. Keep <units>.'].join(nl));
        assert.equal(saved.description,'Decision recorded\nFree setup\nB. Keep <units>.\n\nOnly if free.');
        const imported={...saved,description:saved.description.replaceAll('\n',nl)};
        assert.deepEqual(readDecision(imported),{answer:'Free setup\nB. Keep <units>.',context:'Only if free.',choices:[]});
        assert.throws(()=>answerUpdate(imported,'Wait'));
        const bare=answerUpdate({...record,description:'A. Yes'+nl+'B. No'},'Wait'+nl+'Check first');
        assert.deepEqual(readDecision(bare),{answer:'Wait\nCheck first',context:'',choices:[]});
    }
});
test('leave unrelated work and ambiguous option lists alone',()=>{
    assert.equal(readDecision({...record,kind:'task'}),undefined);
    for(const description of ['Decide tomorrow','A. Solo','A. Yes\nC. No','A. Yes\nB. Yes'])
        assert.equal(readDecision({...record,description}),undefined);
});
test('imported internal handoff requests have no question or valid answer submission',()=>{
    for(const [title,description] of [
        ['Do you approve the proposed handoff?','Verification remains open. No external actions taken.\nA. Approve handoff to Dawn (@17) (Recommended)\nB. Keep in review'],
        ['Coordinate verification','**Question:** Should we reassign TEST-002 to Dawn?\nA) Yes\nB) No'],
        ['Routing','Approve the internal reassignment?\nA. Confirm\nB. Wait'],
        ['Should I hand this off to @17?','A. Hand off to @17\nB. Keep the current assignee']
    ]){
        const card={...record,title,description};
        assert.equal(readDecision(card),undefined,title);
        assert.equal(openDecision({}, {record:card},assert.fail),false);
        assert.throws(()=>answerUpdate(card,'Yes'),/Review the current question/);
    }
});
test('keep recorded answers, substantive choices and non-agent handoffs',()=>{
    const title='Do you approve the proposed handoff?';
    const description='A. Yes\nB. No';
    assert.equal(readDecision({...record,title,description:'Decision recorded\nWait\n\nOriginal scope.'}).answer,'Wait');
    for(const card of [
        {title,description:'A. Approve handoff and publish the release\nB. Wait'},
        {title,description:'Question: Should we grant access?\n'+description},
        {title:'Approve production deployment',description:title+'\n'+description},
        {title:'Which launch date?',description:'The handoff to Dawn is complete.\n'+description},
        {title:'Do you approve the handoff to the customer?',description},
        {title:'Should I send the report to Dawn?',description}
    ])assert.equal(readDecision({...record,...card}).choices.length,2,card.title);
});
test('single choice posts the full label and binds the live request and turn',()=>{
    const job={id:'job',state:'running',turnRef:'turn',question:{requestId:'req',questions:[
        {id:'q',header:'Schedule',question:'When?',isOther:true,options:[{label:'Now <please>',description:'<img>'},{label:'Later'}]}
    ]}};
    const html=liveControls(job);
    assert.doesNotMatch(html,/type="radio"|Send answers|<img>/);
    assert.match(html,/name="choice0" value="Now &lt;please&gt;"/);
    assert.match(html,/Write a different answer/);
    const form=new FormData();
    form.set('choice0','Later');
    assert.deepEqual(livePayload(job,'answer',form,'req','turn').answers,{q:['Later']});
    assert.throws(()=>livePayload(job,'answer',form,'stale','turn'));
    assert.throws(()=>livePayload({...job,pending:'answer'},'answer',form,'req','turn'));
});

import {choicesFor,composeAnswer,decisionCount,hireCard,nextDecisionKey,respondToHire} from '../public/assets/decision-inbox.js';

test('virtual hires require a dedicated decision and send only a versioned action',async t=>{
    const ref={id:'run',version:9,recordVersion:2};
    const proposal={...ref,title:'Verify imports',question:'Add a reviewer?',choices:['Yes'],hire:{
        name:'Rey <QA>',role:'Quality & testing',reason:'Review <img> imports.'
    }};
    const html=hireCard(proposal,false);
    assert.match(html,/Rey &lt;QA&gt;.*Quality &amp; testing/);
    assert.match(html,/Review &lt;img&gt; imports/);
    assert.match(html,/Verify imports/);
    assert.match(html,/creates one shared virtual agent/);
    assert.match(html,/wait until you enable background work/);
    assert.match(html,/data-hire="approve">Approve &amp; assign/);
    assert.match(html,/data-hire="decline">Decline/);
    assert.doesNotMatch(html,/<img|textarea|data-choice|<form/);
    assert.equal(hireCard({...proposal,answer:'Declined'},true),'');
    assert.deepEqual(choicesFor(proposal),[]);
    assert.throws(()=>composeAnswer(proposal,[{note:'Yes'}]),/Approve & assign/);
    const calls=[];
    t.mock.method(globalThis,'fetch',async(path,init)=>{
        const body=JSON.parse(init.body);
        calls.push({path,method:init.method,body});
        return Response.json({jobId:ref.id,state:body.action==='approve'?'handed_off':'declined'});
    });
    await assert.rejects(respondToHire(proposal,'yes'));
    await assert.rejects(respondToHire(ref,'approve'));
    await assert.rejects(respondToHire({...proposal,answer:'Declined'},'approve'));
    assert.equal(calls.length,0);
    for(const [action,answer] of [['approve','Approved and assigned'],['decline','Declined']]){
        assert.equal((await respondToHire(proposal,action)).answer,answer);
        assert.deepEqual(calls.shift(),{path:'/guild/hire',method:'POST',body:{...ref,action}});
    }
});

test('one answer advances through the visible queue and skips new or replaced questions',()=>{
    const order=['first','second','third-v1','last'];
    const available=new Set(['new','last','third-v2','first']);
    assert.equal(nextDecisionKey(order,'second',available),'last');
    assert.equal(nextDecisionKey(order,'last',available),'first');
    assert.equal(nextDecisionKey(order,'first',new Set(['first','new','third-v2'])),'');
    assert.equal(nextDecisionKey(order,'missing',available),'');
    assert.equal(nextDecisionKey(['only'],'only',new Set(['new'])),'');
});

test('inbox sends the exact offer and note or the full custom answer',()=>{
    const d={choices:['Friday — Pilot only, no publication','Monday']};
    assert.equal(choicesFor(d)[0].description,'Pilot only, no publication');
    assert.deepEqual(composeAnswer(d,[{choice:0,note:'  Only the trial group.  '}]),[d.choices[0]+'\n\nOnly the trial group.']);
    assert.deepEqual(composeAnswer(d,[{choice:1,note:''}]),['Monday']);
    assert.deepEqual(composeAnswer(d,[{note:'Tuesday instead.\nNo announcements.'}]),['Tuesday instead.\nNo announcements.']);
    assert.throws(()=>composeAnswer(d,[{note:'   '}]),/write a reply/);
    assert.throws(()=>composeAnswer(d,[{note:'€'.repeat(1400)}]),/shorten/);
});
test('only agent-supplied choices are offered and free replies stay available',()=>{
    const d={choices:[]};
    assert.deepEqual(choicesFor(d),[]);
    assert.deepEqual(composeAnswer(d,[{note:'I can send the brief on Friday.'}]),['I can send the brief on Friday.']);
    d.detail='Dawn needs a decision on the proposed handoff. The current assignee needs help.';
    assert.deepEqual(choicesFor(d),[]);
    assert.throws(()=>composeAnswer(d,[{choice:0,note:''}]),/write a reply/);
    const live={state:'running',interactive:true,turnRef:'t',question:{questions:[{options:[{label:'Short'}]},{id:'free'}]}};
    assert.deepEqual(choicesFor({live},1),[]);
    assert.deepEqual(composeAnswer({live},[{note:'5 lines',choice:0},{note:'Wednesday'}]),['Short\n\n5 lines','Wednesday']);
    assert.throws(()=>composeAnswer({live},[{note:'',choice:0},{note:''}]),/each question/);
    assert.throws(()=>composeAnswer({live},[{note:'🌅'.repeat(513)},{note:'Yes'}]),/shorten/);
    assert.equal(decisionCount({jobs:[live,{...live,pending:'answer'},{...live,state:'cancelled'}],decisions:[d]}),2);
    assert.equal(decisionCount({jobs:[{...live,followup:true}],decisions:[{...d,followup:true}]}),0);
});

test('native approval shows the exact command as text, with no free reply or permanent grant',async()=>{
    const {approvalCard}=await import('../public/assets/decision-inbox.js');
    const approval={command:'echo "<script>"\nnext',cwd:'/work/<folder>',reason:'<img onerror=alert()>'};
    const html=approvalCard(approval);
    assert.match(html,/Approve once/);
    assert.match(html,/Decline/);
    assert.match(html,/&lt;script&gt;/);
    assert.doesNotMatch(html,/<script>|<img|textarea|session/i);
    assert.match(liveControls({state:'running',id:'job',question:{approval}}),/#decisions\/job/);
});
