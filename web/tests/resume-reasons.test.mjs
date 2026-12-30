import {test} from 'node:test';
import assert from 'node:assert/strict';
import {attentionCount, exceptionDetail, followUp, needsMember} from '../public/assets/attention.js';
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
