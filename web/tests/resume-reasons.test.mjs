import {test} from 'node:test';
import assert from 'node:assert/strict';
import {attentionCount, exceptionDetail, followUp, needsMember, pendingCheck, reviewStatus} from '../public/assets/attention.js';
import {notificationFeed} from '../public/assets/guild-notifications.js';
import {homeQueue} from '../public/assets/dawn-actions.js';
import {privateCheckStatus} from '../public/assets/guild-state.js';

const row={id:'a',kind:'task',key:'A-1',title:'Verify draft',recordId:'record',version:6,recordVersion:2,
    state:'blocked',projectId:'p',agentName:'<Lou>',autonomyRole:'dawn',text:'Checks stopped.'};
const guild={assistant:{delegated:true,paired:true,online:true,background:true,connected:true,autonomy:true},
    dawnCoordinates:true,jobs:[],notifications:[]};
const detail=j=>exceptionDetail(j,'',false,undefined,[j],true,guild).split('Full report')[0];

test('the assignee, most recent finding and how to resume remain visible after a private consultation',()=>{
    for(const resumeReason of ['transfer','specialist']){
        const j={...row,resumeReason,awaitEvidence:true,text:'Next step: Send <outdated> evidence.',
            verification:{state:'waiting',text:'The <current> package is missing.'}};
        const html=detail(j);
        assert.match(html,/Team follow-up · &lt;Lou&gt;/);
        assert.match(html,/&lt;current&gt;.*missing/);
        assert.match(html,/No follow-up queued/);
        assert.match(html,/finding shared through the task inbox/);
        assert.match(html,resumeReason==='specialist'?/specialist finished/:/handoff kept/);
        assert.doesNotMatch(html,/outdated|<current>|<Lou>|Retry run|approve/);
        const g={...guild,attention:[j]};
        assert.equal(attentionCount(g.attention,g),0);
        const feed=notificationFeed(g);
        assert.match(feed,/&lt;Lou&gt;/);
        assert.doesNotMatch(feed,/package is missing|outdated|Waiting for you/);
        assert.match(homeQueue().render(g),/No check queued/);
    }
});

test('unknown effects keep a separate explanation and never imply a scheduled restart',()=>{
    for(const resumeReason of ['internal','legacy','interrupted']){
        const j={...row,state:'uncertain',recovery:'unverified',resumeReason};
        assert.equal(needsMember(j,guild),false);
        const html=detail(j);
        assert.match(html,/verify what already happened/);
        assert.match(html,/No follow-up queued/);
        if(resumeReason==='internal')assert.match(html,/internal request was interrupted/);
        if(resumeReason==='legacy')assert.match(html,/predates delegation/);
        assert.doesNotMatch(html,/data-run-op|No review turns|Sign in|will resume/);
        const action={...j,verification:{state:'waiting',action:'Provide the original receipt.'}};
        assert.equal(needsMember(action,guild),true);
        assert.match(detail(action),/Provide the original receipt/);
    }
});

test('file additions and pending reviews show different states and no automatic restart promises',()=>{
    const j={...row,resumeReason:'upload',text:'Files added.'};
    assert.match(detail(j),/QA can check this version/);
    assert.match(detail({...j,resumeReason:'uploadStopped'}),/check the current task and permissions/);
    assert.match(detail({...j,reviewTurnsRemaining:0}),/No review turns left/);
    const checking={...j,verification:{state:'running',text:'Unfinished finding'}};
    const g={...guild,attention:[checking]};
    assert.match(detail(checking),/Independent check pending/);
    assert.doesNotMatch(detail(checking),/Unfinished|No follow-up queued|in progress|Retry run/);
    assert.equal(privateCheckStatus(g),'Independent check pending');
    assert.match(homeQueue().render(g),/1 task pending a check/);
    assert.equal(followUp({...j,state:'queued'}),'');
    assert.match(followUp({...row,brief:{state:'queued'}}),/private check/);
    assert.match(followUp({...row,needsSource:true,awaitEvidence:true}),/confirm the link/);
});

const checkout={...row,assignmentTurns:7,additionalChecks:1,reviewTurnsRemaining:0,
    text:'Next step: Provide the old file.',brief:{id:'early',state:'done',text:'Previous advice.'},
    verification:{state:'waiting',text:'Failed validation of <code>.'}};

test('only an explicit local correction survives the turn limit, without promising pickup',()=>{
    const j={...checkout,checkoutCycle:'eligible'};
    const g={...guild,attention:[j]};
    const html=detail(j);
    assert.match(html,/one local correction.*recheck it once.*usual turn limit/);
    assert.match(html,/No agent has picked up the correction/);
    assert.match(html,/7 assignment turns \+ 1 follow-up turn.*Earlier turns still count/);
    assert.match(html,/Original finding.*Failed validation of &lt;code&gt;/s);
    assert.equal(pendingCheck(j),false);
    assert.equal(attentionCount([j],g),0);
    const feed=notificationFeed(g);
    assert.match(feed,/Local correction available/);
    assert.match(feed,/existing hold still applies/);
    assert.doesNotMatch(feed,/Failed validation/);
    const [summary,history]=homeQueue().render(g).split('data-panel="prior-reports"');
    assert.match(history,/Previous advice/);
    for(const text of [html,feed,summary]){
        assert.doesNotMatch(text,/No review turns|used this assignment|in progress|will recheck|timed-out|old file|Previous advice/);
    }
    assert.match(detail(checkout),/No review turns left/);
    assert.doesNotMatch(detail(checkout),/Local correction/);
});

test('a local correction, its submission and a claimed QA recheck have distinct statuses',()=>{
    for(const [checkoutCycle,status,verification] of [
        ['correcting','Local correction in progress',checkout.verification],
        ['submitted','Local correction submitted',undefined],
        ['verifying','QA recheck in progress',{state:'running',text:'Unfinished finding'}]
    ]){
        const j={...checkout,checkoutCycle,verification,reviewTurnsRemaining:2,awaitEvidence:true,suggestedReply:'Try the old file.'};
        const html=exceptionDetail(j,'',false,'stale draft',[j],true,guild);
        assert.equal(needsMember(j,guild),false);
        assert.equal(pendingCheck(j),checkoutCycle==='verifying');
        assert.equal(reviewStatus(j),status);
        assert.equal(html.split(status).length,2);
        assert.match(html,/existing hold still applies/);
        assert.doesNotMatch(html,/Unfinished|No follow-up queued|data-run-op|data-explain|stale draft|<textarea/);
        if(checkoutCycle==='submitted')assert.match(html,/QA has yet to pick it up/);
        assert.doesNotMatch(html.split('Full report')[0],/old file|Previous advice/);
    }
});

test('failed attempts and a waiting recheck keep their own outcomes and the existing hold',()=>{
    const stopped={...checkout,checkoutCycle:'stopped',additionalChecks:2};
    assert.match(detail(stopped),/correction or its recheck did not finish successfully/);
    assert.match(detail(stopped),/Original finding/);
    const waiting={...checkout,checkoutCycle:'waiting',additionalChecks:3,
        verification:{state:'waiting',text:'Missing <receipt>.'}};
    const html=detail(waiting);
    assert.match(html,/7 assignment turns \+ 3 follow-up turns/);
    assert.match(html,/Recheck finding.*Missing &lt;receipt&gt;/s);
    assert.doesNotMatch(html,/Original finding|No review turns|correction available/);
    for(const j of [stopped,waiting]){
        assert.equal(needsMember(j,guild),false);
        assert.equal(needsMember({...j,reviewTurnsRemaining:2,awaitEvidence:true,suggestedReply:'Try the old file.'},guild),false);
        assert.match(followUp(j),/No further .*scheduled.*hold still applies/);
    }
    const request={...waiting,verification:{...waiting.verification,action:'Authorize access.'}};
    assert.equal(needsMember(request,guild),true);
    assert.match(detail(request),/Authorize access/);
});
