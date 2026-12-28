import {test} from 'node:test';
import assert from 'node:assert/strict';
import {groups,attentionCall,nextStep,attentionSummary} from '../public/assets/attention.js';

const row={state:'blocked',projectId:'one',projectName:'<b>Atlas</b>',awaitEvidence:true};
test('group by action and project ID, prioritizing shared fixes',()=>{
    const ready={...row,state:'review',awaitEvidence:false};
    const files={...row,needsSource:true};
    const other={...files,projectId:'two'};
    const attention=[row,ready,files,other,files];
    const g=groups(attention);
    assert.equal(g.length,4);
    assert.equal(g[0].kind,'files');
    assert.deepEqual(g[0].items,[files,files]);
    assert.equal(attentionSummary(attention),'4 blocked · 1 ready for approval');
    assert.doesNotMatch(attentionCall({attention}),/<b>Atlas/);
    assert.match(attentionCall({attention},'two'),/1 blocked/);
    assert.match(attentionCall({attention},'missing'),/hidden/);
});
test('held, uncertain and review results have separate actions',()=>{
    assert.equal(nextStep({...row,state:'uncertain'}),'uncertain');
    assert.equal(nextStep({...row,waitingForBackground:true}),'connection');
    assert.equal(nextStep({...row,workspaceWait:'Missing folder'}),'offline');
    assert.equal(nextStep({...row,state:'review'}),'review');
    assert.equal(nextStep(row),'evidence');
});

import {draftKey} from '../public/assets/attention.js';
import {replies,readyReply,replyType,reportStep} from '../public/assets/attention-guide.js';

test('lead request and prepared hint survive long reports without copying private text into a draft',()=>{
    const j={...row,text:'QA-012 remains in review. Obtain the integrated checkout and source manifest, or a CI receipt linking that source to a tested image digest.\n\nPrivate report. Run test results are ready.'};
    assert.equal(replyType(j),'source');
    assert.equal(reportStep(j).action,'Obtain the integrated checkout and source manifest, or a CI receipt linking that source to a tested image digest.');
    assert.doesNotMatch(replies[replyType(j)].draft,/QA-012|integrated|Private/);
    const later={...row,text:'Next step: Provide the preview link.\nSuggestion: Copy it from the preview build.\nChecked the test results.'};
    assert.deepEqual(reportStep(later),{action:'Provide the preview link.',suggestion:'Copy it from the preview build.'});
    assert.equal(replyType(later),'preview');
    assert.equal(replyType({...row,text:'Waiting for the reviewer.\nMissing preview URL has been resolved.'}),'other');
    assert.equal(replyType({...row,text:'A preview link was tested. All checks passed.'}),'other');
    assert.equal(replyType({...row,text:'Need repository access for the changes.'}),'access');
    assert.equal(replyType({...row,text:'Please send test results.'}),'test');
    assert.equal(replyType({...row,text:'Next step: Locate the CI receipt.'}),'build');
    assert.equal(replyType({...row,text:'Necesitamos una comprobación.'}),'other');
});

test('one project can share several distinct answers, with an explicit combined view',()=>{
    const preview={...row,text:'Please provide the staging URL.'};
    const second={...row,text:'Share the test link for this build.'};
    const ci={...row,text:'Missing CI receipt.'};
    const other={...row,projectId:'two',text:preview.text};
    const rows=[preview,second,ci,other,...Array(12).fill(row)];
    const guided=groups(rows);
    assert.equal(guided.length,4);
    assert.equal(guided[0].need,'preview');
    assert.deepEqual(guided[0].items,[preview,second]);
    assert.deepEqual(groups(rows,'one').map(b=>b.items.length),[15,1]);
    assert.ok(groups(rows,'one').every(b=>b.items.every(j=>j.projectId===b.items[0].projectId)));
});

test('no unchanged draft, empty slot or placeholder-only reply is sendable',()=>{
    for(const {draft} of Object.values(replies)){
        assert.equal(readyReply(draft),false);
        assert.equal(readyReply(draft+' more'),false);
        assert.equal(readyReply(draft.replace(/\[.*\]/,'   ')),false);
        assert.equal(readyReply(draft.replace(/\[.*\]/,'proof.example.test')),true);
    }
    assert.equal(readyReply('  '),false);
    assert.equal(readyReply('x'.repeat(481)),false);
    assert.equal(readyReply('My own update.'),true);
});

test('draft scope ignores order and brief polling but follows visible targets and both versions',()=>{
    const a={id:'a',version:2,recordVersion:1}, b={...a,id:'b'};
    assert.equal(draftKey([a,b]),draftKey([b,{...a,brief:{id:'b1',state:'done'}}]));
    for(const other of [[a],[b],[a,{...b,version:3}],[a,{...b,recordVersion:2}]]){
        assert.notEqual(draftKey([a,b]),draftKey(other));
    }
});
