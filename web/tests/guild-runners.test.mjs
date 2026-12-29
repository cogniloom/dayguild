import {test} from 'node:test';
import assert from 'node:assert/strict';
import {defaultsScope,delegationWarning,toolInventory} from '../public/assets/guild-runners.js';
import {executionSettings,runnerTools,usageWindows} from '../public/assets/guild-runs.js';
import {delegationFields} from '../public/assets/guild-delegation.js';

const assistant={mode:'byos',paired:true,online:true,connected:true,delegated:true,
    autonomy:false,features:{version:'Old shared report',skills:['Stale skill']}};
const one={pairing:1,platform:'linux-amd64',version:'2.4.1',codexVersion:'0.180.0',installationHint:'abcd1234',
    online:true,connected:true,autonomy:true,parallelism:4,recovery:'ready'};
const two={...one,pairing:2,installationHint:'9876efab',platform:'windows-amd64',connected:false,parallelism:2};
const g={assistant,autonomousRunner:true,runnerReports:[one,two]};

test('defaults describe member-wide settings while each computer reports its own readiness',()=>{
    const scope=defaultsScope(g);
    assert.match(scope,/all your runners in this Guild/);
    assert.match(scope,/Runner 1 · Linux · x86-64 · abcd1234/);
    assert.match(scope,/Ready for delegation/);
    assert.match(scope,/Runner 2 · Windows · x64 · 9876efab/);
    assert.match(scope,/Online · Needs ChatGPT sign-in/);
    assert.match(scope,/href="#hosts"/);
    assert.equal(delegationWarning(g),'');
    assert.doesNotMatch(delegationFields(g),/autonomy off|needs sign-in/);
    const html=executionSettings(g);
    assert.match(html,/Dawn checks stalled tasks/);
    assert.match(html,/Up to 4 sessions/);
    assert.match(html,/Up to 2 sessions/);
    assert.match(html,/Other signed-in runners stay connected/);
    assert.doesNotMatch(html,/Disconnect|Autonomy off/);
});

test('delegation distinguishes offline, unsigned, damaged and autonomy-off runners',()=>{
    const paused=(...runnerReports)=>delegationWarning({...g,assistant:{...assistant,autonomy:true},autonomousRunner:false,runnerReports});
    assert.match(paused({...one,online:false},two),/Runner 1 has autonomy on but is offline/);
    assert.match(paused(two),/Runner 2 needs sign-in/);
    assert.match(paused({...one,recovery:'unavailable'}),/Repair/);
    assert.match(paused({...one,autonomy:false}),/needs autonomy/);
    assert.equal(delegationWarning({...g,autonomousRunner:undefined}),'');
    assert.doesNotMatch(executionSettings({...g,runnerReports:[two]}),/Automatic recovery ready/);
});

test('discovery never attributes legacy data to a pairing or exposes a signed-out inventory',()=>{
    const tools=runnerTools({...g,runnerReports:[one,{...two,features:assistant.features}]});
    assert.equal((tools.match(/data-guild-action="discover"/g)||[]).length,1);
    assert.match(tools,/Runner 1/);
    assert.match(tools,/Connect 2.4.1 · Codex 0.180.0/);
    assert.match(tools,/Tools unknown/);
    assert.match(tools,/Runner 2/);
    assert.match(tools,/Sign in to discover/);
    assert.doesNotMatch(tools,/Stale skill|Old shared report|0 enabled|0 listed/);
    const unavailable=runnerTools({...g,runnerReports:[two,{...one,online:false}]});
    assert.doesNotMatch(unavailable,/data-guild-action="discover"/);
    const pending=runnerTools({...g,runnerReports:[{...one,pending:true},two]});
    assert.match(pending,/data-guild-action="discover" aria-busy="true" disabled/);
    assert.match(pending,/Waiting for a new tool report/);
});

test('reported enabled and callable counts are independent of truncated names and discovery warnings',()=>{
    const features={countsReported:true,skills:['visible','disabled (off)'],enabledSkills:286,
        apps:['first','second (unavailable)'],callableApps:1,plugins:['old (off)'],
        warnings:['hooks/list unavailable'],hooks:[],mcp:null};
    const html=toolInventory(features);
    assert.match(html,/Skills · 286 enabled/);
    assert.match(html,/Only some names/);
    assert.match(html,/Apps · 1 callable/);
    assert.match(html,/Plugins · 0 enabled/);
    assert.match(html,/Hooks · Unknown/);
    assert.match(html,/Model Context Protocol servers · Unknown/);
    assert.doesNotMatch(html,/Hooks · 0|Apps · 2/);
    const old=toolInventory({...features,countsReported:false});
    assert.match(old,/Skills · 2 listed/);
    assert.match(old,/Apps · 2 listed/);
    assert.doesNotMatch(old,/enabled|callable/);
});

test('only scoped reports carry discovery times, and offline reports are historical',()=>{
    const features={version:'Connect 2.4.1 · Codex 0.180.0 · Codex profile',skills:['<img>']};
    const discoveredAt=Math.floor(Date.now()/1000)-130;
    const tools=runnerTools({...g,runnerReports:[{...one,online:false,discoveredAt,features},
        {...two,platform:'<svg>',connected:true,features:{version:'<script>',hooks:['<event>']}}]});
    assert.match(tools,/Last tool report · currently offline/);
    assert.match(tools,/Checked 2 min ago/);
    assert.match(tools,/Codex profile/);
    assert.match(tools,/&lt;img&gt;/);
    assert.match(tools,/&lt;event&gt;/);
    assert.doesNotMatch(tools,/<script>|<svg>|<img>|<event>|Old shared report/);
});

test('Codex usage drops only expired windows and asks for a refresh when all have expired',()=>{
    const now=Math.floor(Date.now()/1000);
    const primary={usedPercent:100,windowDurationMins:300,resetsAt:now-10};
    const secondary={usedPercent:24,windowDurationMins:10080,resetsAt:now+60};
    const usage=()=>usageWindows({assistant:{rateLimits:{primary,secondary}}});
    assert.doesNotMatch(usage(),/5h window|0% left/);
    assert.match(usage(),/7d window.*76% left/);
    secondary.resetsAt=now;
    assert.doesNotMatch(usage(),/Resets|left|<meter/);
    assert.match(usage(),/No current usage report.*Check connection/);
});
