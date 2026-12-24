import test from 'node:test';
import assert from 'node:assert/strict';
import {protectedEdit,hiddenField,writableField} from '../../web/public/assets/field-access.js';
import {num,hours,money,percent,sumKnown,dateLabel} from '../../web/public/assets/ui.js';

test('restricted fields are distinct from empty fields and cannot become editable',()=>{
 const access={hidden:['fields.salary','rollupEstimate'],writable:['title','fields.score']};
 assert.equal(hiddenField(access,'fields.salary'),true);
 assert.equal(hiddenField(access,'estimate'),true);
 assert.equal(writableField(access,'fields.salary'),false);
 assert.equal(writableField(access,'title'),true);
 assert.equal(writableField(access,'status'),false);
});
test('protected edits preserve readable read-only values and emit only null for secrets',()=>{
 const access={hidden:['description','fields.salary'],writable:['title','fields.score']};
 const original={id:'r1',version:4,title:'Before',description:null,status:'review',fields:{salary:null,score:3,approved:true},fieldAccess:access};
 const changed={...original,version:999,title:'After',description:'guessed',status:'',fields:{salary:500,score:8}};
 const output=protectedEdit(original,changed,access);
 assert.deepEqual(output,{id:'r1',version:4,title:'After',description:null,status:'review',fields:{salary:null,score:8,approved:true}});
 assert.equal(original.fields.score,3);
 assert.equal(changed.fields.salary,500);
});
test('unavailable totals are never formatted or aggregated as false zeros',()=>{
 for(const fn of [num,hours,money,percent]) assert.equal(fn(null),'Restricted');
 assert.equal(dateLabel(null),'Restricted');
 assert.equal(sumKnown([1,null,3]),null);
 assert.equal(sumKnown([1,2,3]),6);
 assert.equal(hours(0),'0h');
 assert.equal(percent(0),'0%');
});

test('permitted hierarchy edits are not silently discarded', () => {
    const before={id:'task',version:4,parentId:'',position:1,archived:false,title:'A',fields:{}};
    const after={...before,id:'forged',version:99,parentId:'parent',position:2,title:'B'};
    const result=protectedEdit(before,after,{hidden:[],writable:['title']});
    assert.equal(result.parentId,'parent');assert.equal(result.position,2);
    assert.equal(result.id,'task');assert.equal(result.version,4);
});
