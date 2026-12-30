import test from 'node:test';
import assert from 'node:assert/strict';
import {decisionEvidence} from '../public/assets/decision-evidence.js';
import {answerUpdate,readDecision} from '../public/assets/decisions.js';

const ctx={boot:{user:{role:'admin'},bases:[{id:'p'}]}};
const png='data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=';
const record={baseId:'p',key:'A-002',id:'review',parentId:'parent',version:7,kind:'decision',
    description:'Check the units.\n![Label with units](https://example.invalid/label.png)\n[Spec](https://example.invalid/spec?a=1&b=2)\nA. Yes\nB. No\nReply A or B. Only review the label.'};
const render=text=>decisionEvidence(ctx,record,text).html;

test('review context links to external evidence without loading remote pixels or changing the answer',()=>{
    const q=readDecision(record);
    const html=render(q.context);
    assert.match(html,/href="https:\/\/example.invalid\/spec\?a=1&amp;b=2">Spec/);
    assert.match(html,/target="_blank" rel="noopener noreferrer" href="https:\/\/example.invalid\/label.png"/);
    assert.match(html,/src="\/assets\/review-image.svg"[^>]+alt="Label with units"/);
    assert.doesNotMatch(html,/<img[^>]+src="https?:/);
    assert.match(html,/Open image .*example.invalid/);
    assert.match(html,/Only review the label\./);
    const saved=answerUpdate(record,'Yes');
    assert.equal(saved.parentId,record.parentId);
    assert.equal(readDecision(saved).context,q.context);
    assert.equal(render(readDecision(saved).context),html);
    assert.equal(readDecision({...record,fieldAccess:{hidden:['description'],writable:[]}}),undefined);
});

test('embedded raster bytes and static images render inline, with literal markup and quoted alt text',()=>{
    const html=render('<script>x</script>\n![A "unit" <b>]('+png+')\n![Screenshot](/assets/dawn-guide.webp)');
    assert.match(html,/&lt;script&gt;x&lt;\/script&gt;/);
    assert.match(html,/<img class="dg-evidence"[^>]+alt="A &quot;unit&quot; &lt;b&gt;" src="data:image\/png;base64,/);
    assert.match(html,/<img class="dg-evidence"[^>]+src="\/assets\/dawn-guide.webp"/);
    assert.doesNotMatch(html,/<script>|<b>/);
    assert.match(render('[<svg onload=x>](https://docs.example.invalid/reference)'),/&lt;svg onload=x&gt;/);
});

test('untrusted destinations, malformed input, and executable files cannot add controls or requests',()=>{
    for(const url of [
        'javascript:alert(1)','JaVaScRiPt:alert','blob:https://example.invalid/1','file:///etc/passwd','//example.invalid/track',
        'http://example.invalid/pixel','https://user:password@example.invalid/a','https://bad.invalid\\@safe.invalid/',
        '/guild/login','/assets/../guild/login','/assets/pic.svg','/assets/file.png?x=1',
        '/api/v1/assets/download?id=x&baseId=y','/api/v1/assets/download?id=../x',
        'data:image/svg+xml;base64,PHN2Zy8+','data:image/png;base64,PHN2ZyBvbmxvYWQ9IngiLz4=','data:text/html;base64,PHNjcmlwdD4=',
        'https://example.invalid/" onload="bad','https://example.invalid/with\nlinebreak',
    ]){
        assert.doesNotMatch(render('![Image]('+url+') [Text]('+url+')'),/<a\b|<img\b|<button\b/,url);
    }
    assert.doesNotMatch(render('[Click]('+png+')'),/<a\b/);
    const many=render('[Spec](https://example.invalid/) '.repeat(400)+'Keep the scope limit.');
    assert.equal(many.match(/<a\b/g).length,32);
    assert.ok(many.endsWith('Keep the scope limit.'));
});

test('only an explicit preview may read a currently authorized image revision from this project',async t=>{
    const source='![Label](/api/v1/assets/download?id=r1)';
    const file={id:'r1',kind:'assetRevision',baseId:'p',content:png};
    let response,reads=0;
    t.mock.method(globalThis,'fetch',async(path,init)=>{
        assert.equal(path,'/api/v1/commands/assets.get');
        assert.deepEqual(JSON.parse(init.body),{id:'r1'});
        reads++;
        return response;
    });
    const previous=globalThis.document;
    t.after(()=>{if(previous===undefined)delete globalThis.document;else globalThis.document=previous;});
    globalThis.document={createElement(tag){assert.equal(tag,'img');return {};}};
    const noAccess={boot:{...ctx.boot,access:{baseActions:{p:['records.read']}}}};
    for(const [context,card] of [[noAccess,record],[ctx,{...record,archived:true}],[{boot:{...ctx.boot,bases:[{id:'p',paused:true}]}},record]]){
        assert.doesNotMatch(decisionEvidence(context,card,source).html,/<img|<button|<a\b/);
    }
    for(const override of [null,{baseId:'other'},{id:'r2'},{kind:'comment'},{archived:true},{content:'data:image/svg+xml;base64,PHN2Zy8+'},{}]){
        let image;
        const button={isConnected:true,replaceWith(img){image=img;}};
        const evidence=decisionEvidence(ctx,record,source);
        assert.match(evidence.html,/<button type="button"[^>]+data-review-image/);
        assert.doesNotMatch(evidence.html,/<img|src=|href=/);
        const prior=reads;
        evidence.bind({querySelectorAll:()=>[button]});
        assert.equal(reads,prior);
        response=override?Response.json({...file,...override}):Response.json({error:'Private message'},{status:403});
        await button.onclick();
        assert.equal(reads,prior+1);
        if(override&&Object.keys(override).length===0){
            assert.equal(image.src,png);
            assert.equal(image.alt,'Label');
        }else{
            assert.equal(image,undefined);
            assert.equal(button.textContent,'Image unavailable · Label');
        }
    }
});
