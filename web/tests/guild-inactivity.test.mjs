import {test} from 'node:test';
import assert from 'node:assert/strict';
import {inactivityTargets,inactivityFields,inactivityChange} from '../public/assets/guild-inactivity.js';

test('only available specialists outside the ownership chain can take inactive work',()=>{
    const group=['dawn','owner','previous','available'].map(id=>({kind:'agent',id,name:'Writer <test>'}));
    group.push({id:'person',kind:'person'},{id:'former',archived:true,kind:'agent'},{id:'linked',userId:'member',kind:'agent'});
    const current={version:5,target:'available',count:12,unit:'hours',trail:['previous','owner']};
    const targets=inactivityTargets(group,{assignees:['owner']},current);
    assert.deepEqual(targets.map(r=>r.id),['available']);
    const html=inactivityFields(current,targets);
    assert.match(html,/value="available" selected>Writer &lt;test&gt;/);
    assert.match(html,/value="hours" selected/);
    assert.match(html,/value="12"/);
    assert.match(html,/Only unstarted/);
    assert.doesNotMatch(html,/<test>|previous|dawn/);
    assert.match(inactivityFields(current,[]),/Unavailable agent/);
    assert.throws(()=>inactivityChange(current,targets,'dawn',1,'hours'),/specialist/);
    for (const n of [0,1.5,-1,Number.NaN]) assert.throws(()=>inactivityChange(current,targets,'available',n,'hours'),/positive/);
    assert.throws(()=>inactivityChange(current,targets,'available',2,'weeks'),/unit/);
    assert.deepEqual(inactivityChange(current,targets,'available',2,'days'),{version:5,action:'arm',target:'available',count:2,unit:'days'});
    assert.deepEqual(inactivityChange(current,[], '',12,'hours'),{version:5,action:'disable'});
});
