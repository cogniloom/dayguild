import {test} from 'node:test';
import assert from 'node:assert/strict';
import {assignForm,homeQueue,newAssignment,replyTarget,sendSuggestion,suggestions} from '../public/assets/dawn-actions.js';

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
