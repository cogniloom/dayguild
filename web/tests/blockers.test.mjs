import {test} from 'node:test';
import assert from 'node:assert/strict';
import {attentionCount,attentionList,draftKey,exceptionDetail,groups,needsMember,pendingCheck,sharedActionKey,suggestedUpdate} from '../public/assets/attention.js';
import {dependencyFilters,dependencySections} from '../public/assets/blockers.js';
import {homeQueue} from '../public/assets/dawn-actions.js';
import {notificationFeed} from '../public/assets/guild-notifications.js';

const guild={owner:true,dawnCoordinates:true,jobs:[],notifications:[],
    assistant:{delegated:true,paired:true,online:true,background:true,connected:true,autonomy:true}};
const row=(key,blocker={},fields={})=>({
    kind:'task',key,title:'Review '+key,id:key+'/id',agentName:'Ava',projectId:'a',projectName:'Atlas',
    version:4,recordVersion:2,recordId:'r'+key,state:'blocked',text:'Next step: Supply the previous report.',
    blocker:{stage:'verification',kind:'access',state:'waiting',lead:'<Analyst>',next:'Locate the receipt.',
        trigger:'The receipt is readable.',group:'',human:false,...blocker},...fields
});
const main=(j,rows=[j])=>exceptionDetail(j,'',false,undefined,rows,true,guild).split('Full report')[0];
function sidebar(rows){
    const tasks=groups(rows,'',true,guild);
    const sections=dependencySections(tasks,b=>b.items[0]);
    return {sections,list:attentionList(sections,tasks[0].key,guild)};
}

test('the same owner dependency can cross projects without pooling replies, actions or versions',()=>{
    const shared={human:true,group:'opaque-private-id',trigger:'Sign in to the reporting account.'};
    const a=row('AT-1',shared,{awaitEvidence:true});
    const b=row('BT-1',shared,{awaitEvidence:true,projectId:'b',projectName:'Bay'});
    const separate=row('AT-2',{...shared,group:'another'});
    const {sections,list}=sidebar([a,separate,b]);
    assert.deepEqual(sections.map(s=>s.length),[2,1]);
    assert.ok(sections.flat().every(g=>g.items.length===1));
    assert.equal(attentionCount([a,b,separate],guild),2);
    assert.equal(sharedActionKey(a),sharedActionKey(b));
    assert.notEqual(draftKey([a]),draftKey([b]));
    assert.notEqual(draftKey([a]),draftKey([{...a,recordVersion:3}]));
    assert.equal(list.match(/Shared dependency · 2 tasks/g).length,1);
    assert.equal(list.match(/data-needs-group=/g).length,3);
    assert.equal(list.match(/aria-current="true"/g).length,1);
    assert.doesNotMatch(list,/opaque-private-id|<Analyst>|data-select-all/);
    const html=exceptionDetail(a,'',false,'My draft',[a,b,separate],true,guild);
    assert.match(html,/Same dependency.*#attention\/BT-1%2Fid/);
    assert.match(html,/Posts to AT-1/);
    assert.doesNotMatch(html,/AT-2|data-select-all|Posts to BT-1|opaque-private-id/);
    const g={...guild,attention:[a,b]};
    for(const text of [notificationFeed(g),homeQueue().render(g)]){
        assert.equal(text.match(/Sign in to the reporting account/g).length,1);
        assert.match(text,/#attention\/AT-1%2Fid/);
        assert.match(text,/#attention\/BT-1%2Fid/);
        assert.doesNotMatch(text,/opaque-private-id|previous report|Independent QA ·/);
    }
});

test('quiet team follow-up stays visible and identical wording does not invent a shared dependency',()=>{
    const old={awaitEvidence:true,suggestedReply:'Use yesterday’s receipt.',recommendation:'Old advice',
        verification:{state:'waiting',action:'Find the receipt.',text:'Previous finding.'}};
    const a=row('AT-1',{group:'one',finding:'A <receipt> is missing.'},old);
    const b=row('AT-2',{group:'one'},old);
    const c=row('AT-3',{},old);
    const d=row('AT-4',{},old);
    const rows=[a,b,c,d],g={...guild,attention:rows};
    assert.equal(attentionCount(rows,g),0);
    assert.equal(suggestedUpdate(a),'');
    assert.deepEqual(sidebar(rows).sections.map(s=>s.length),[2,1,1]);
    assert.equal(sharedActionKey(c),'');
    const html=main(a,rows);
    assert.match(html,/Team follow-up · &lt;Analyst&gt;/);
    assert.match(html,/Verification · Waiting/);
    assert.match(html,/A &lt;receipt&gt; is missing/);
    assert.match(html,/Locate the receipt/);
    assert.match(html,/The receipt is readable/);
    assert.doesNotMatch(html,/yesterday|Old advice|<receipt>|Previous finding|Retry run|data-explain|For you/);
    assert.doesNotMatch(notificationFeed(g),/Waiting for you|Find the receipt|items to review/);
    assert.doesNotMatch(homeQueue().render(g),/aria-label="Next steps"|yesterday/);
});

test('release and local findings never imply approval, a completed task or a scheduled attempt',()=>{
    const release=row('AT-1',{stage:'release',state:'checked',finding:'Local save passed. Hosted migration is missing.',
        next:'Review the migration record.',trigger:'The operator provides a receipt.'});
    const html=main(release);
    assert.match(html,/Release · Checked, still open/);
    assert.match(html,/Local save passed.*Hosted migration is missing/);
    assert.doesNotMatch(html,/approved|verified|will resume|queued|Approve &amp; close/i);
    const eligible=row('AT-2',{kind:'implementation',stage:'implementation',state:'eligible'},
        {checkoutCycle:'eligible',reviewTurnsRemaining:0,assignmentTurns:7,additionalChecks:1});
    assert.match(main(eligible),/Implementation · Ready for pickup/);
    assert.match(main(eligible),/one local correction.*usual turn limit/);
    assert.doesNotMatch(main(eligible),/No review turns|in progress|will recheck/);
    assert.equal(pendingCheck(eligible),false);
    const checking=row('AT-3',{state:'checking'},{awaitEvidence:true});
    assert.equal(pendingCheck(checking),true);
    assert.doesNotMatch(exceptionDetail(checking,'',false,'old draft',[],true,guild),/Retry run|old draft|<textarea|data-explain/);
});

test('an interrupted attempt, external hold and real decisions retain their own safeguards',()=>{
    const stopped=row('AT-1',{kind:'interrupted',state:'stopped',finding:'Outdated finding.'},
        {state:'uncertain',recovery:'unverified',reviewStale:true});
    assert.match(main(stopped),/interrupted.*outcome is unconfirmed/);
    assert.match(main(stopped),/Evidence changed/);
    assert.doesNotMatch(main(stopped),/Outdated finding|Retry run/);
    const hold=row('AT-2',{kind:'external',state:'held'},{awaitEvidence:true});
    assert.equal(needsMember(hold,guild),false);
    assert.match(main(hold),/On hold/);
    assert.doesNotMatch(exceptionDetail(hold,'',false,'stale draft',[],true,guild),/data-run-op|stale draft|<textarea|data-explain/);
    const decision=row('AT-3',{kind:'decision',human:true,group:'one'});
    assert.equal(sharedActionKey(decision),'');
    assert.equal(needsMember(decision,guild),true);
    for(const flags of [{question:{}},{state:'review'},{coordinationHeld:true},{recovery:'held'}]){
        assert.ok(needsMember({...hold,...flags},guild));
    }
    assert.match(exceptionDetail({...hold,state:'review'},'',false),/data-run-op="approve"/);
});

test('visible issue links use projected IDs and member requests survive a blank QA action',()=>{
    const a=row('AT-1',{human:true,trigger:'Confirm <device> access.',related:['AT-1','BT-2','BT-2','<unlinked>']},
        {verification:{state:'waiting',action:''}});
    const b=row('BT-2');
    assert.equal(attentionCount([a,b],guild),1);
    const html=main(a,[a,b]);
    assert.match(html,/Confirm &lt;device&gt; access/);
    assert.match(html,/Related.*#attention\/BT-2%2Fid.*&lt;unlinked&gt;/);
    assert.doesNotMatch(html,/<device>|<unlinked>|#attention\/AT-1|#attention\/%3C/);
    assert.equal(html.match(/Confirm &lt;device&gt;/g).length,1);
    const feed=notificationFeed({...guild,attention:[a]});
    assert.match(feed,/Confirm &lt;device&gt;/);
    assert.doesNotMatch(feed,/Supply the previous report/);
});

test('waiting and shared filters are scoped to current visible tasks and keep active work distinct',()=>{
    const a=row('AT-1',{group:'shared'});
    const b=row('BT-1',{group:'shared',state:'checking'},{projectId:'b'});
    const hold=row('AT-3',{state:'held',kind:'external'});
    const human=row('AT-4',{human:true});
    const {shared,waiting}=dependencyFilters([a,b,hold,human]);
    assert.equal(shared.size,1);
    assert.deepEqual([...waiting],[a,hold]);
    assert.equal(dependencyFilters([a,hold,human]).shared.size,0);
    assert.doesNotMatch(sidebar([a,hold,human]).list,/Shared dependency/);
});
