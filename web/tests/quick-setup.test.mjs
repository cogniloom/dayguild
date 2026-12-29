import {test} from 'node:test';
import assert from 'node:assert/strict';
import {quickSetup,quickSetupPayload} from '../public/assets/guild-quick-setup.js';

const first={id:'studio',name:'Studio <b>One</b>',owner:true,assistant:{},
    setup:{step:0,version:3,done:false,answers:[]}};
function form(){
    const data=new FormData();
    data.set('guildId',first.id);
    data.set('version','3');
    data.set('goal',' Repair export\nCheck quoted commas. ');
    return data;
}

test('first goal assigns Scout with Dawn coordinating and preserves execution settings',()=>{
    const detailed='<form data-op="setup"></form>';
    const html=quickSetup(first,detailed);
    assert.match(html,/Studio &lt;b&gt;One&lt;\/b&gt;/);
    assert.match(html,/data-op="quick-setup"/);
    assert.match(html,/name="version" value="3"/);
    assert.match(html,/name="guildId" value="studio"/);
    assert.match(html,/required name="goal"/);
    assert.match(html,/Scout, a virtual project specialist/);
    assert.match(html,/Dawn coordinates/);
    assert.match(html,/Create project and assign to Scout/);
    assert.match(html,/wait until you connect Codex and allow background work/);
    assert.match(html,/data-detailed-setup/);
    assert.ok(html.includes(detailed));
    assert.doesNotMatch(html,/name="(?:background|delegated|autoClose)"/);
    const connected={connected:true,paired:true};
    assert.match(quickSetup({...first,assistant:connected},detailed),/wait until you allow background work/);
    assert.match(quickSetup({...first,assistant:{background:true}},detailed),/wait until you connect Codex\./);
    assert.match(quickSetup({...first,assistant:{...connected,background:true}},detailed),/Codex allowance/);
    for(const g of [{...first,owner:false}, ...[{step:1},{done:true},{answers:['Saved']},{version:0}].map(s=>({...first,setup:{...first.setup,...s}}))]){
        assert.equal(quickSetup(g,detailed),detailed);
        assert.throws(()=>quickSetupPayload(g,form()),/Setup changed/);
    }
});

test('first goal binds the Guild and draft, trims fields, validates encoded limits',()=>{
    const data=form();
    const quick={guildId:first.id,version:3,goal:'Repair export\nCheck quoted commas.',projectName:'',team:true};
    assert.deepEqual(quickSetupPayload(first,data),{quick});
    data.set('projectName','  Files  ');
    assert.deepEqual(quickSetupPayload(first,data),{quick:{...quick,projectName:'Files'}});
    for(const [key,value] of [['guildId','other'],['version','4'],['goal',' '],['goal','ü'.repeat(901)],
        ['goal','A\0B'],['projectName','a\nb'],['projectName','🧭'.repeat(31)]]){
        const invalid=form();
        invalid.set(key,value);
        assert.throws(()=>quickSetupPayload(first,invalid));
    }
});
