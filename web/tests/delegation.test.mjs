import {test} from 'node:test';
import assert from 'node:assert/strict';
import {coordinationConfig,guideCoordinator,delegationConfig,delegationFields,syncDelegation,feedbackPayload,correctionForm,lessonHistory} from '../public/assets/guild-delegation.js';
import {visibleGuildWork,recommendedChoice,runAgent} from '../public/assets/guild-state.js';
import {delegationNotice,groups,exceptionDetail,suggestedUpdate} from '../public/assets/attention.js';
import {composeAnswer,proposedAnswer} from '../public/assets/decision-inbox.js';
import {runnerTools} from '../public/assets/guild-runs.js';

const assistant={mode:'byos',paired:true,connected:true,autonomy:true};
const state={assistant,owner:true};
test('the owner changes task assignment independently against the displayed Guild version',()=>{
    const owner={...state,id:'workspace',userId:'owner'};
    const data=new FormData();
    data.set('enabled','on');
    assert.deepEqual(coordinationConfig(owner,owner,data),{enabled:true,version:0});
    const active={...owner,dawnCoordinates:true,coordinationVersion:5};
    data.delete('enabled');
    assert.deepEqual(coordinationConfig(active,active,data),{enabled:false,version:5});
    for (const change of [{owner:false},{id:'other'},{userId:'other'},{coordinationVersion:6}]) {
        assert.throws(()=>coordinationConfig(active,{...active,...change},data),/Refresh/);
        assert.throws(()=>coordinationConfig({...active,...change},active,data),/Refresh/);
    }
    assert.throws(()=>coordinationConfig(active,undefined,data),/Refresh/);
});

test('manual assignments permit decisions and preserve legacy and read-only assignments',t=>{
    const before=globalThis.document;
    t.after(()=>{globalThis.document=before});
    globalThis.document={createElement:()=>({})};
    const create=(legacy,checked,disabled=false)=>{
        const kind=Object.assign(new EventTarget(),{value:'task'});
        const dawn=Object.assign(new EventTarget(),{checked,disabled,closest:()=>null,setCustomValidity(message){this.error=message}});
        guideCoordinator({querySelector:key=>key==='[name=kind]'?kind:dawn},legacy);
        return {kind,dawn};
    };
    const {dawn,kind}=create(false,false);
    assert.ok(dawn.disabled);
    kind.value='decision';
    kind.dispatchEvent(new Event('change'));
    assert.equal(dawn.disabled,false);
    dawn.checked=true;
    kind.value='task';
    kind.dispatchEvent(new Event('change'));
    assert.equal(dawn.checked,true);
    assert.match(dawn.error,/Remove Dawn/);
    dawn.checked=false;
    dawn.dispatchEvent(new Event('change'));
    assert.equal(dawn.error,'');
    assert.ok(dawn.disabled);
    const prior=create(true,true);
    assert.equal(prior.dawn.checked,true);
    assert.equal(prior.dawn.disabled,false);
    assert.equal(prior.dawn.error,'');
    const locked=create(true,true,true);
    locked.kind.value='decision';
    locked.kind.dispatchEvent(new Event('change'));
    assert.ok(locked.dawn.disabled);
});

test('delegated reviews are opt-in, versioned and separate from legacy closure',()=>{
    const fields=delegationFields(state);
    assert.doesNotMatch(fields,/name="delegated"[^>]*(checked|disabled)/);
    assert.match(fields,/deploy after independent review/);
    assert.match(fields,/virtual hiring/);
    assert.match(fields,/Codex allowance/);
    const exempt={...state,limits:{unlimited:true}};
    assert.match(delegationFields(exempt),/one extra independent check per project.*16 checks total/);
    assert.doesNotMatch(fields+delegationFields({...exempt,owner:false}),/16 checks total/);
    assert.match(fields,/8 private checks every 24 hours.*12 related tasks in one project.*read-only/);
    assert.match(delegationNotice(state),/Let Dawn handle/);
    const on={...assistant,delegated:true,delegationVersion:3};
    const html=delegationFields({...state,assistant:on,hiringEnabled:true});
    assert.match(html,/name="delegated"[^>]*checked/);
    assert.match(html,/name="autoClose" disabled/);
    assert.match(html,/eligible pending proposals/);
    assert.match(delegationNotice({assistant:on}),/Delegated to Dawn/);
    const data=new FormData();
    data.set('autoClose','on');
    assert.deepEqual(delegationConfig(assistant,data),{background:false,delegated:false,delegationVersion:0,autoClose:true});
    data.set('delegated','on');
    assert.throws(()=>delegationConfig(assistant,data),/background/);
    data.set('background','on');
    assert.deepEqual(delegationConfig(on,data),{background:true,delegated:true,delegationVersion:3,autoClose:false});
    for(const unavailable of [{mode:'byok'},{paired:false},{connected:false}]){
        const a={...assistant,...unavailable};
        assert.match(delegationFields({assistant:a}),/name="delegated"[^>]*disabled/);
        assert.throws(()=>delegationConfig(a,data),/personal runner/);
    }
    const inputs={autoClose:{checked:true},background:{checked:false},delegated:{checked:true}};
    const form={elements:{namedItem:key=>inputs[key]}};
    syncDelegation(form,'delegated');
    assert.deepEqual(inputs.autoClose,{checked:false,disabled:true});
    assert.ok(inputs.background.checked);
    inputs.background.checked=false;
    syncDelegation(form,'background');
    assert.equal(inputs.delegated.checked,false);
    assert.deepEqual(inputs.autoClose,{checked:false,disabled:false});
});

test('each exception has its own proposed reply, rendered as inert text',()=>{
    const task={id:'a',kind:'task',state:'blocked',projectId:'one',projectName:'Atlas',title:'Images <script>',
        awaitEvidence:true,text:'Next step: Select a phone lab.',recommendation:'Use the available <b>lab</b>.',
        suggestedReply:'Use the backup lab.',agentName:'Dawn',brief:{state:'done',text:'Send [digest]'}};
    const other={...task,id:'b',suggestedReply:'Switch to the device farm.'};
    const items=[task,other];
    for(const mode of [true,false]){
        const rows=groups(items,'one',mode);
        assert.equal(rows.length,2);
        assert.ok(rows.every(group=>group.items.length===1));
    }
    const legacy={...task,recommendation:undefined,suggestedReply:undefined};
    assert.equal(groups([legacy,{...legacy,id:'b'}]).length,1);
    assert.equal(groups([legacy,{...legacy,id:'b'}],'',true).length,2);
    assert.equal(suggestedUpdate(task),task.suggestedReply);
    assert.equal(suggestedUpdate({...task,awaitEvidence:false}),'');
    const detail=exceptionDetail(task,'',false,suggestedUpdate(task));
    assert.match(detail,/Dawn recommends/);
    assert.match(detail,/Use the available &lt;b&gt;lab/);
    assert.match(detail,/Use the backup lab/);
    assert.doesNotMatch(detail,/<script>|<b>|\[digest\]|data-prepare|data-run-op="retry"/);
    assert.match(exceptionDetail(task,'',false,'custom</textarea>'),/custom&lt;\/textarea&gt;/);
});

test('a recommended answer can be sent, edited or replaced without joining conflicting choices',()=>{
    const card={recommendation:'The first slot leaves time to retest.',suggestedReply:'Take the first slot.',choices:['First','Second']};
    const note=proposedAnswer(card);
    assert.deepEqual(composeAnswer(card,[{note}]),[card.suggestedReply]);
    assert.deepEqual(composeAnswer(card,[{note:'Third'}]),['Third']);
    assert.deepEqual(composeAnswer(card,[{choice:1,note}]),['Second']);
    for(const guarded of [{hire:{}},{live:{}},{record:{}},{answer:'done'},{suggestedReply:'x'.repeat(481)}])
        assert.equal(proposedAnswer({...card,...guarded}),'');
    assert.equal(recommendedChoice('Monday',0),false);
    assert.equal(recommendedChoice('Monday (recommended)',0),true);
    assert.equal(recommendedChoice('Monday (recommended)',1),false);
});

test('corrections require both original versions and lessons follow project visibility',()=>{
    const job={id:'a',kind:'task',state:'done',canCorrect:true,version:3,recordVersion:2,superseded:true,projectId:'one'};
    const lesson={id:'a',version:3,projectId:'one',key:'A-1',projectName:'<name>',text:'<img> Check mobile reload.'};
    const g={jobs:[job],lessons:[lesson],notifications:[]};
    assert.match(correctionForm(job),/Report a mistake/);
    assert.equal(correctionForm({...job,canCorrect:false}),'');
    const form=new FormData();
    form.set('version','3');
    form.set('recordVersion','2');
    form.set('text',' Check mobile reload. ');
    assert.deepEqual(feedbackPayload(g,'correct','a',form),{id:'a',action:'correct',version:3,recordVersion:2,text:'Check mobile reload.'});
    assert.deepEqual(feedbackPayload(g,'forget','a',form),{id:'a',action:'forget',version:3});
    assert.doesNotMatch(lessonHistory(g),/<img>|<name>/);
    assert.equal(lessonHistory(visibleGuildWork(g,new Set(['one']))),'');
    for(const changed of [{version:4},{recordVersion:3},{canCorrect:false},{state:'queued'},{id:'b'}])
        assert.throws(()=>feedbackPayload({jobs:[{...job,...changed}]},'correct','a',form),/changed/);
    for(const text of ['  ','x'.repeat(1001)]){
        form.set('text',text);
        assert.throws(()=>feedbackPayload(g,'correct','a',form),/mistake/);
    }
    form.set('version','4');
    assert.throws(()=>feedbackPayload(g,'forget','a',form),/changed/);
});

test('release roles and the runner hook inventory stay distinct and escaped',()=>{
    assert.equal(runAgent({autonomyRole:'releaseReview'},'A'),'Release review');
    assert.equal(runAgent({autonomyRole:'release'},'A'),'Release');
    const tools=runnerTools({assistant:{...assistant,features:{hooks:['<before> (off)'],version:'1'}}});
    assert.match(tools,/Hooks · 1/);
    assert.match(tools,/&lt;before&gt; \(off\)/);
    assert.doesNotMatch(tools,/<before>/);
});
