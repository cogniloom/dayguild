import {resolveObjectURL} from 'node:buffer';
import test from 'node:test';
import assert from 'node:assert/strict';
import {bindFiles, parts, pending} from '../src/task-files.ts';

test('literal HTML, unsafe URLs and credentials never create active elements',()=>{
    const literal='<img onerror=alert(1)> [javascript:alert(1)] [data:text/html,test] [https://user@example.com]';
    const nodes=parts(literal);
    assert.ok(nodes.every(n=>n.tag==='span'));
    assert.equal(nodes.map(n=>n.value).join(''),literal);
    assert.deepEqual(parts('**bold** *em* `code` [https://example.test]').filter(n=>n.tag!=='span').map(n=>n.tag),['strong','em','code','a']);
});
test('drafts stay local until referenced, limited to 1 MiB per save',()=>{
    const draft={size:1048577,token:'1234567890abcdef'};
    assert.deepEqual(pending('',[draft]),[]);
    assert.throws(()=>pending('[[asset:1234567890abcdef]]',[draft]),/1 MiB/);
});

// A DOM double exercises event wiring only. Device layout and browser
// download behavior require separate browser coverage.
class Element extends EventTarget {
    children=[];style={};value='';selectionStart=0;selectionEnd=0;
    constructor(tag){super();this.tag=tag;}
    append(...items){this.children.push(...items);}
    replaceChildren(){this.children=[];}
    setAttribute(k,v){this[k]=v;}
    closest(){return this;}
    after(status,preview){Object.assign(this,{status,preview});}
    before(bar){this.bar=bar;}
    setRangeText(text,start,end){
        this.value=this.value.slice(0,start)+text+this.value.slice(end);
        this.selectionStart=this.selectionEnd=start+text.length;
    }
}
test('paste, drop, picker, preview and reader reload',async t=>{
    let picker,download;
    globalThis.document={createElement(tag){
        const el=new Element(tag);
        if(tag==='input')picker=el;
        if(tag==='a')el.click=()=>{download={name:el.download,blob:resolveObjectURL(el.href)};};
        return el;
    }};
    globalThis.window={prompt:()=>'<red & blue>'};
    t.after(()=>{delete globalThis.document;delete globalThis.window;});
    const area=new Element('textarea');
    area.value='# Header\n- Item\n<script>alert(1)</script>';
    area.selectionEnd=area.selectionStart=area.value.length;
    const save=bindFiles(area,[],()=>assert.fail('premature request'),false);
    const image=new File(['synthetic UI bytes'],'test.png',{type:'image/png'});
    const notes=new File(['hello'],'Review – notes.txt');
    let prevented=0;
    const wait=()=>new Promise(resolve=>setImmediate(resolve));
    area.onpaste({clipboardData:{files:[image]},preventDefault(){prevented++;}});
    assert.throws(save,/Wait/);
    await wait();
    area.ondrop({dataTransfer:{files:[notes]},preventDefault(){prevented++;}});
    await wait();
    picker.files=[notes];picker.onchange();
    await wait();
    const uploads=save();
    assert.equal(prevented,2);
    assert.equal(uploads.length,3);
    assert.equal(uploads[0].alt,'<red & blue>');
    assert.equal(uploads[1].name,notes.name);
    assert.equal(atob(uploads[1].data),'hello');
    const reader=new Element('textarea');
    reader.value=area.value;
    const files=uploads.map(f=>({...f,media:f.alt?'image/png':'application/octet-stream'}));
    let calls=0;
    bindFiles(reader,files,async token=>{
        calls++;
        return {files,data:files.find(f=>f.token===token).data};
    },true);
    await wait();
    const rows=reader.preview.children;
    assert.deepEqual(rows.map(n=>n.tag),['h3','ul','div']);
    const nodes=rows[2].children;
    assert.ok(!nodes.some(n=>n.tag==='script'));
    assert.equal(nodes.find(n=>n.tag==='img').alt,'<red & blue>');
    assert.equal(nodes.filter(n=>n.tag==='button').length,3);
    assert.equal(calls,1);
    const button=nodes.filter(n=>n.tag==='button')[1];
    const timer=globalThis.setTimeout;
    try {
        globalThis.setTimeout=fn=>fn();
        await button.onclick();
    } finally { globalThis.setTimeout=timer; }
    assert.equal(calls,2);
    assert.equal(download.name,notes.name);
    assert.equal(await download.blob.text(),'hello');
    assert.equal(download.blob.type,'application/octet-stream');
    area.value='';
    assert.deepEqual(save(),[]);
});

test('retained attachments count toward limits and can be replaced atomically',()=>{
    const saved={size:1048576,pixels:12000000,token:'1234567890abcdef'};
    const draft={size:1,pixels:1,token:'abcdef0123456789'};
    const a='[[asset:'+saved.token+']]';
    const b='[[asset:'+draft.token+']]';
    assert.throws(()=>pending(a+a,[],[saved]),/one marker/);
    assert.throws(()=>pending(a+b,[draft],[saved]),/1 MiB/);
    assert.throws(()=>pending(a+b,[draft],[{...saved,size:1}]),/megapixels/);
    assert.equal(pending(b,[draft],[saved]).length,1);
});
