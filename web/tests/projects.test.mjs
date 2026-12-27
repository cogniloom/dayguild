import test from 'node:test';
import assert from 'node:assert/strict';
import {activeBase, canPauseProject, pauseChanged, projectPauseUpdate} from '../public/assets/types.js';
import {eligible} from '../public/assets/decisions.js';
import {visibleGuildWork} from '../public/assets/guild-state.js';
import {mountSharedWork} from '../public/assets/shared-work.js';

const project={id:'atlas',kind:'project',name:'Atlas',version:6,fields:[],budget:null,
    statuses:[{id:'review',category:'active'}]};
const paused={...project,paused:true};
const archived={...project,id:'archived',archived:true};
const other={...project,id:'other'};
const ctx={boot:{user:{role:'admin'},resources:[{id:'dawn',kind:'agent'}],bases:[paused,archived,other]}};

test('pause is project-scoped, respects current permissions, and uses the existing version',()=>{
    assert.equal(canPauseProject(ctx,project),true);
    assert.equal(canPauseProject(ctx,{...paused,canPause:false}),false);
    assert.equal(canPauseProject(ctx,{...paused,canPause:true}),true);
    assert.equal(canPauseProject(ctx,{...project,kind:'portfolio'}),false);
    assert.equal(canPauseProject(ctx,archived),false);
    const projected={...project,canPause:true,fieldAccess:{hidden:['budget'],writable:[]}};
    assert.deepEqual(projectPauseUpdate(projected,true),paused);
    assert.deepEqual(projectPauseUpdate({...paused,version:7},false),{...project,paused:false,version:7});
    assert.equal(projected.paused,undefined);
});

test('active workspace selection skips pauses, and changes are independent of order',()=>{
    assert.deepEqual(ctx.boot.bases.filter(activeBase),[other]);
    assert.ok(pauseChanged([project],[paused]));
    assert.ok(pauseChanged([paused],[project]));
    assert.ok(pauseChanged([paused,other],[project,{...other,paused:true}]));
    assert.equal(pauseChanged([paused,other],[{...other,version:20},paused]),false);
    assert.equal(pauseChanged([project],[{...project,paused:false}]),false);
});

test('a pause removes cached questions and notices while preserving active work and personal chats',()=>{
    const snapshot={
        jobs:[{id:'decision',projectId:'atlas',question:{requestId:'answer'}},{id:'active',projectId:'other'},{id:'chat'}],
        decisions:[{id:'hire',projectId:'atlas',hire:{role:'Auditor'}},{id:'active',projectId:'other'}],
        decisionFollowups:[{id:'followup',projectId:'atlas'}],
        answeredDecisions:[{id:'receipt',projectId:'atlas'},{id:'chat'}],
        notifications:[{id:'reminder',projectId:'atlas'},{id:'personal'}]
    };
    const filtered=visibleGuildWork(snapshot,new Set(['atlas']));
    assert.deepEqual(filtered.jobs.map(j=>j.id),['active','chat']);
    assert.deepEqual(filtered.decisions.map(d=>d.id),['active']);
    assert.deepEqual(filtered.decisionFollowups,[]);
    assert.deepEqual(filtered.answeredDecisions.map(d=>d.id),['chat']);
    assert.deepEqual(filtered.notifications.map(n=>n.id),['personal']);
    assert.equal(visibleGuildWork(snapshot,new Set()).jobs.length,3);
});

test('an imported decision cannot be answered while its project is paused',()=>{
    const decision={baseId:'atlas',status:'review',assignees:[],actions:['records.write']};
    assert.equal(eligible(ctx,decision),false);
    assert.equal(eligible(ctx,{...decision,baseId:'other'}),true);
});

test('paused project links never fall through to a different project or load its items',async t=>{
    const previous=globalThis.location;
    t.after(()=>{globalThis.location=previous;});
    const signal=new AbortController().signal;
    for (const page of ['project','agents','agent-runs','inbox','brands']){
        globalThis.location={hash:'#'+page+'/atlas'};
        const root={};
        await mountSharedWork(page,ctx,root,signal);
        assert.match(root.innerHTML,/Project paused/);
        assert.match(root.innerHTML,/href="#base\/atlas"/);
        globalThis.location={hash:'#'+page};
        await mountSharedWork(page,{boot:{bases:[paused]}},root,signal);
        assert.match(root.innerHTML,/No active bases/);
    }
});
