import test from 'node:test';
import assert from 'node:assert/strict';
import {mountDecisions,readDecision} from '../public/assets/decisions.js';

test('legacy custom reply preserves lines and submits the reviewed version once',async t=>{
    const record={id:'q',kind:'decision',status:'review',version:7,baseId:'p',
        actions:['records.write'],description:'Scope only.\nA. Yes\nB. No'};
    const ctx={boot:{user:{role:'admin'},resources:[{id:'dawn',kind:'agent'}],
        bases:[{id:'p',statuses:[{id:'review',category:'active'}]}]}};
    const form={}, field={value:'Revise\n\nKeep the units.'};
    const panel={querySelector:s=>s==='textarea'?field:form,querySelectorAll:()=>[],
        setAttribute(){},removeAttribute(){}};
    const previous=globalThis.document;
    t.after(()=>{if(previous===undefined)delete globalThis.document;else globalThis.document=previous;});
    globalThis.document={createElement:()=>({dataset:{},querySelector:()=>panel,setAttribute(){},append(){}})};
    const writes=[];
    t.mock.method(globalThis,'fetch',async (_,init)=>{
        writes.push(JSON.parse(init.body));
        return new Response('{}',{status:409});
    });
    mountDecisions({prepend(){}},ctx,[record]);
    assert.equal(writes.length,0);
    for(let i=0;i<2;i++)form.onsubmit({preventDefault(){}});
    await new Promise(resolve=>setImmediate(resolve));
    assert.equal(writes.length,1);
    const {operation,arguments:saved}=writes[0];
    assert.equal(operation,'records.save');
    assert.equal(saved.version,7);
    assert.deepEqual(readDecision(saved),{answer:'Revise\nKeep the units.',context:'Scope only.',choices:[]});
    assert.equal(readDecision(record).answer,'');
    assert.equal(field.value,'Revise\n\nKeep the units.');
});
