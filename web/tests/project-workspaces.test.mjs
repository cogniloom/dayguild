import { test } from 'node:test';
import assert from 'node:assert/strict';
import { projectFolders, folderConfirmation } from '../public/assets/project-workspaces.js';

const project={kind:'project',id:'a',name:'Atlas'};
const source={id:'one',label:'studio/atlas'};
const host={installationId:'machine',platform:'linux-amd64',seen:Math.floor(Date.now()/1000),sources:[source],bound:[],links:[]};
const link={sourceId:source.id,projectId:project.id};
const bound={...link,kind:'managed'};
const row=(hosts,projects=[project])=>projectFolders(projects,hosts).rows[0];

test('only exact and unambiguous project names offer a shortcut',()=>{
    assert.equal(row([host]).suggestion.source,source);
    const open={...host,sources:[{id:'one',label:'studio/open_pyx'}]};
    assert.equal(row([open],[{...project,name:'OpenPyx'}]).suggestion.source.id,'one');
    assert.equal(row([open],[{...project,name:'Open Pyx'},{...project,id:'b',name:'Open-Pyx'}]).suggestion,undefined);
    assert.equal(row([host],[{...project,name:'Atlas app'}]).suggestion,undefined);
    assert.equal(row([host],[project,{...project,id:'b'}]).suggestion,undefined);
    assert.equal(row([host,{...host,installationId:'other'}]).suggestion,undefined);
    assert.equal(row([{...host,sources:[source,{id:'two',label:'archive/Atlas'}]}]).suggestion,undefined);
    assert.equal(row([{...host,seen:0}]).suggestion,undefined);
    assert.equal(row([{...host,bound:[{projectId:'a',kind:'local'}]}]).suggestion,undefined);
    assert.equal(projectFolders([project],[{...host,links:[{projectId:'b',sourceId:'one'}]}]).choices.length,0);
    assert.equal(projectFolders([{...project,kind:'portfolio'},{...project,paused:true},{...project,archived:true}],[host]).rows.length,0);
});

test('ready requires an available and acknowledged folder on the chosen computer',()=>{
    const linked={...host,links:[link]};
    const active={...linked,bound:[bound]};
    assert.equal(row([active]).ready,true);
    const isolated={...active,isolation:true,links:[{...link,isolated:true}]};
    assert.equal(row([isolated]).ready,true);
    assert.equal(row([{...isolated,isolation:false}]).status,'Mode changed');
    assert.equal(row([{...active,isolation:true}]).ready,false);
    assert.equal(row([linked]).status,'Waiting for Connect');
    assert.equal(row([{...active,sources:[]}]).status,'Folder unavailable');
    assert.equal(row([{...active,seen:0}]).status,'Computer offline');
    assert.equal(row([{...active,bound:[{...bound,sourceId:'other'}]}]).ready,false);
    assert.equal(row([linked,{...host,installationId:'other',bound:[bound]}]).ready,false);
    assert.equal(row([active]).suggestion,undefined);
    assert.equal(row([{...active,seen:0}]).link.source.id,source.id);
});

test('confirmation shows the project, host and scope of access as plain text',()=>{
    const changes=[{project:{...project,name:'<img src=x>'},host,source}];
    const html=folderConfirmation(changes,false);
    assert.doesNotMatch(html,/<img/);
    assert.match(html,/&lt;img src=x&gt;/);
    assert.match(html,/studio\/atlas/);
    assert.match(html,/machine/);
    assert.match(html,/Codex may edit files/);
    assert.match(html,/allowance/);
    assert.match(html,/One project folder/);
    assert.match(folderConfirmation([{...changes[0],host:{...host,isolation:true}}],false),/Private copy per issue/);
    assert.match(folderConfirmation(changes,true),/files stay/);
});
