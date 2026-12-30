import {test} from 'node:test';
import assert from 'node:assert/strict';
import {notificationFeed} from '../public/assets/guild-notifications.js';

const task={id:'a/b',title:'Fix <photos>',projectName:'Atlas',key:'AT-4',agentName:'Leo',at:'2026-03-19T13:21:48Z'};
const update={id:'new',state:'review',jobId:task.id,title:'Ready for review',body:'Photos now survive a reload.',at:task.at};
test('each current action appears once, with its own deep link and the result in plain text',()=>{
    const feed=notificationFeed({attention:[{...task,state:'review'}],notifications:[update]});
    assert.equal(feed.match(/<article/g).length,1);
    assert.match(feed,/#attention\/a%2Fb/);
    assert.match(feed,/Fix &lt;photos&gt;/);
    assert.match(feed,/Atlas · AT-4 · Leo/);
    assert.match(feed,/Photos now survive/);
    assert.match(feed,/Mark all as read/);
    assert.doesNotMatch(feed,/Open Dayguild/);
});
test('marking notices read keeps the decision distinct from the quiet completed task',()=>{
    const feed=notificationFeed({decisions:[{...task,question:'Which phone?'}],notifications:[
        {...update,state:'question',read:true},
        {...update,state:'done',title:'Task completed',taskTitle:'Restore images',jobId:undefined,read:true,recordId:'i/d'}]});
    assert.match(feed,/1 waiting for you/);
    assert.match(feed,/#decisions\/a%2Fb/);
    assert.match(feed,/Which phone/);
    assert.match(feed,/Recent updates/);
    assert.match(feed,/Restore images/);
    assert.match(feed,/#record\/i%2Fd/);
    assert.doesNotMatch(feed,/data-guild-action/);
});

test('waiting and changed checks stay accessible without asking for old evidence',()=>{
    const row={...task,state:'blocked',projectId:'atlas',text:'Next step: Supply outdated data.'};
    const attention=[{...row,verification:{state:'waiting',text:'Private finding'}},
        {...row,id:'stale',reviewStale:true,needsSource:true},
        {...row,id:'final',reviewTurnsRemaining:0},
        {...row,id:'checking',reviewTurnsRemaining:0,verification:{state:'running',text:'Partial output'}}];
    const feed=notificationFeed({attention,notifications:[update]});
    assert.match(feed,/You’re all caught up/);
    assert.match(feed,/Recent updates/);
    assert.match(feed,/Evidence changed/);
    assert.match(feed,/No review turns left/);
    assert.match(feed,/Final review in progress/);
    assert.match(feed,/Mark as read/);
    for(const j of attention)assert.ok(feed.includes('#attention/'+encodeURIComponent(j.id)));
    assert.doesNotMatch(feed,/waiting for you|outdated|Private finding|Partial output|project files|next step/i);
});

test('one project step keeps every link and read control, including interrupted runs',()=>{
    const row={...task,state:'blocked',projectId:'atlas',text:'Next step: Outdated advice.',
        verification:{state:'waiting',action:'Restore <source>.'}};
    const feed=notificationFeed({assistant:{delegated:true},attention:[row,
        {...row,id:'second',state:'uncertain',verification:{state:'waiting',action:' Restore   <source>. '}},
        {...row,id:'another',projectId:'harbor'},{...row,id:'last',state:'uncertain',reviewTurnsRemaining:0,verification:{state:'waiting'}}],
        notifications:[update,{...update,id:'other',jobId:'second'}]});
    assert.match(feed,/3 items to review/);
    assert.equal(feed.match(/Restore &lt;source&gt;\./g).length,2);
    assert.equal(feed.match(/Result unconfirmed/g).length,2);
    assert.equal(feed.match(/aria-label="Mark as read/g).length,2);
    for(const id of ['a%2Fb','second','another','last'])assert.ok(feed.includes('#attention/'+id));
    assert.match(feed,/No review turns left/);
    assert.doesNotMatch(feed,/<source>|Outdated/);
});

test('a command, decision, review and suggested reply each remain actionable',()=>{
    const jobs=[{...task,id:'command',state:'running',turnRef:'run',interactive:true,
        question:{approval:{command:'private command'},questions:[{}]}}];
    const attention=[{...task,state:'review'},{...task,id:'reply',state:'blocked',awaitEvidence:true,suggestedReply:'Use this device.'}];
    const feed=notificationFeed({jobs,attention,decisions:[{...task,id:'choose',question:'Which one?'}],notifications:[]});
    assert.match(feed,/4 waiting for you/);
    for(const target of ['decisions/command','decisions/choose','attention/a%2Fb','attention/reply'])assert.ok(feed.includes('#'+target));
    assert.match(feed,/Review suggested reply/);
    assert.doesNotMatch(feed,/private command/);
});

test('corrected evidence and running QA do not ask for a retry of an interrupted action',()=>{
    const row={...task,state:'uncertain',recovery:'unverified',reviewTurnsRemaining:0};
    const feed=notificationFeed({assistant:{delegated:true},attention:[
        {...row,artifactRecheck:true,verification:{state:'waiting'}},
        {...row,id:'in-progress',verification:{state:'running'}}
    ],notifications:[update]});
    assert.match(feed,/You’re all caught up/);
    assert.match(feed,/QA can check corrected evidence once/);
    assert.match(feed,/Final review in progress/);
    assert.doesNotMatch(feed,/trying again|No review turns left|to review/);
});
