import {test} from 'node:test';
import assert from 'node:assert/strict';
import {session} from '../public/assets/api.js';
import {fileRows,fileSize,mediaURL,timecode} from '../public/assets/result-media.js';
import {buildRows,listResults,playable,ready,resultRows,resultDetail} from '../public/assets/project-results.js';
import {issueRows} from '../public/assets/reviewer.js';

const at='2026-03-07T09:00:00Z';
const unsafe='<img onerror=alert()> & "';
const build={id:'b',kind:'build',verified:true,name:'Linux.zip',size:1024,sha256:'f'.repeat(64)};
const video={...build,id:'v',kind:'video',name:'demo.webm',label:unsafe};
const rev={
    id:'rev-1',recordId:'issue1',title:unsafe,createdAt:at,latest:true,canReview:true,
    files:[build,video],state:'ready',summary:unsafe,tests:unsafe,changes:[{status:'modified',path:unsafe}],
    feedback:[{author:unsafe,decision:'comment',body:unsafe,createdAt:at,fileId:'v',seconds:79.25}]
};

test('review controls follow the revision, approval and owner boundaries',()=>{
    assert.ok(ready(rev));
    assert.ok(playable(rev));
    assert.match(resultDetail(rev,false),/data-review="approve"/);
    assert.doesNotMatch(resultDetail(rev,true),/data-result-action="accept"/);
    const approved={...rev,state:'approved'};
    assert.match(resultDetail(approved,true),/data-result-action="accept"/);
    assert.doesNotMatch(resultDetail(approved,false),/data-result-action/);
    assert.doesNotMatch(resultDetail({...approved,canReview:false},false),/data-review=/);
    assert.doesNotMatch(resultDetail({...approved,files:[video]},true),/data-result-action="accept"/);
    for(const old of [{...rev,latest:false},{...rev,state:'accepted'}]){
        assert.ok(!ready(old));
        assert.doesNotMatch(resultDetail(old,true),/data-review="(approve|changes_requested)"|data-result-action="accept"/);
        assert.match(resultDetail(old,false),/data-review="comment"/);
    }
    const revoked={...rev,state:'revoked'};
    assert.ok(!playable(revoked));
    assert.doesNotMatch(resultDetail(revoked,true),/data-review=|data-open-file=|data-download=|data-result-action/);
});

test('latest accepted build follows acceptance time across issues regardless of source order',()=>{
    const older={...rev,id:'newer-source',state:'accepted',acceptedAt:'2026-03-10T12:30:01Z'};
    const latest={...rev,id:'older-source',state:'accepted',acceptedAt:'2026-03-10T12:30:05Z'};
    const html=buildRows([older,latest,rev]);
    assert.ok(html.includes('Latest accepted build'));
    assert.ok(html.indexOf('older-source')<html.indexOf('Other builds'));
    assert.ok(html.indexOf('newer-source')>html.indexOf('Other builds'));
    assert.equal((html.match(/data-result=/g)||[]).length,3);
});

test('file controls require verified builds and keep markup inert in reviews and timecodes',()=>{
    const unverified={...build,verified:false};
    assert.ok(!playable({...rev,files:[unverified]}));
    assert.doesNotMatch(fileRows([unverified]),/data-open-file=|data-download=/);
    assert.match(fileRows([build]),/data-download="b"/);
    assert.match(fileRows([build]),new RegExp(build.sha256));
    assert.equal(fileSize(build.size),'1 KiB');
    assert.equal(timecode(0),'0:00');
    assert.equal(timecode(79.25),'1:19');
    const html=resultRows([rev],'')+resultDetail(rev,false);
    assert.match(html,/data-open-file="v" data-seconds="79.25"/);
    assert.match(html,/&lt;img onerror=alert\(\)&gt;/);
    assert.doesNotMatch(html,/<img|https?:|file:/);
});

test('media links require an HTTPS project Worker and configuration accepts only an origin',()=>{
    const origin='https://media-1.account.workers.dev';
    const grant=origin+'/v1/file?t=temporary';
    assert.equal(mediaURL(grant),grant);
    assert.equal(mediaURL(origin+'/',true),origin);
    assert.throws(()=>mediaURL(grant,true));
    for(const url of [
        'http://media.account.workers.dev','https://user@media.account.workers.dev',
        'https://other.invalid','https://media.account.workers.dev.another.invalid',
        'file:///local/file','javascript:alert()','https://-media.account.workers.dev',
        'https://media.account-.workers.dev',origin+':8080',grant+'#fragment'
    ])assert.throws(()=>mediaURL(url));
});

test('list loads only metadata for the chosen issue and filters source files and linked review notes',async t=>{
    const source={...build,id:'src',kind:'source',name:'code.zip'};
    const diff={...build,id:'diff',kind:'diff',name:'file.diff'};
    const row={...rev,files:[video,source,diff],feedback:[...rev.feedback,{fileId:'diff',body:'code review'}]};
    const calls=[];
    let sourceAccess=false;
    const fetch=globalThis.fetch;
    t.after(()=>{globalThis.fetch=fetch;});
    globalThis.fetch=async(path,init)=>{
        if(path==='/api/auth/me')return Response.json({user:{id:'guest'},csrf:'token'});
        calls.push([path,init.method,init.headers['X-CSRF-Token'],JSON.parse(init.body)]);
        return Response.json({owner:false,sourceAccess,results:[row]});
    };
    await session();
    const signal=new AbortController().signal;
    const limited=await listResults('proj',signal,'issue1');
    assert.deepEqual(calls,[['/guild/results/list','POST','token',{projectId:'proj',recordId:'issue1'}]]);
    assert.deepEqual(limited.results[0].files,[video]);
    assert.deepEqual(limited.results[0].feedback,rev.feedback);
    sourceAccess=true;
    const full=await listResults('proj',signal);
    assert.deepEqual(full.results[0],row);
    assert.equal(calls.length,2);
});

test('issue search stays scoped to visible summaries and in-app preferences control mention badges',()=>{
    const issue={id:'issue1',key:'GAME-42',title:unsafe,status:'Active',updatedAt:at};
    const other={...issue,id:'issue2',key:'GAME-43',title:'Map',status:'Backlog'};
    const unread=new Set(['issue1']);
    const rows=preference=>issueRows([issue,other],{results:[rev],preference},'game-42',unread);
    assert.match(rows('all'),/data-mention/);
    assert.match(rows('all'),/Ready for review/);
    assert.doesNotMatch(rows('all'),/<img|issue2/);
    assert.doesNotMatch(rows('digest'),/data-mention/);
    assert.doesNotMatch(rows('mute'),/data-mention/);
    assert.match(issueRows([issue,other],undefined,'backlog'),/issue2/);
    assert.match(issueRows([issue,other],undefined,'not found'),/No issues match/);
});
