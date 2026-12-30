import {test,afterEach} from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {runInNewContext} from 'node:vm';
import {resolveModel,trustedUrl} from '../public/assets/guild-state.js';
import {nativeReady,nativeEnabled,nativeSignOut} from '../public/assets/guild-native.js';
import {session} from '../public/assets/api.js';
import {ssoEntry} from '../public/assets/guild.js';
import {chatFormat} from '../public/assets/chat-format.js';

const original={window:globalThis.window,document:globalThis.document,fetch:globalThis.fetch};
afterEach(()=>Object.assign(globalThis,original));
const models=[
    {id:'small',isDefault:true,defaultEffort:'low',efforts:['low','medium']},
    {id:'large',defaultEffort:'medium',efforts:['low','medium','high']}
];

test('task, profile, and workspace precedence resolve independently without replacing stale choices',()=>{
    const choices=[{model:'',effort:'high'},{model:'large',effort:''},{model:'small',effort:'low'}];
    assert.deepEqual(resolveModel(models,...choices),{model:models[1],effort:'high',unavailable:false});
    assert.equal(resolveModel(models,{model:'removed',effort:''}).unavailable,true);
    assert.equal(resolveModel(models,{model:'small',effort:'high'}).unavailable,true);
    assert.equal(resolveModel(models).effort,'low');
    assert.equal(resolveModel(models,{model:'large',effort:''}).effort,'medium');
    const custom=[{...models[0],defaultEffort:'high',efforts:['high','low','minimal']}];
    assert.equal(resolveModel(custom).effort,'high');
    assert.equal(resolveModel(custom,{model:'',effort:'minimal'}).effort,'minimal');
    assert.equal(resolveModel([{...custom[0],efforts:['low','none']}]).unavailable,true);
    assert.equal(resolveModel([{...models[0],efforts:['low','none']}]).effort,'low');
    assert.equal(resolveModel([]).unavailable,false);
});

test('public SSO has no credential form',()=>{
    const root={};
    ssoEntry(root);
    assert.match(root.innerHTML,/href="\/guild\/login\?mode=login"/);
    assert.match(root.innerHTML,/href="\/guild\/login\?mode=signup"/);
    assert.doesNotMatch(root.innerHTML,/<input|<form|Rembero/i);
});

test('runner cannot introduce executable or lookalike login URLs',()=>{
    for(const input of ['javascript:alert(1)','https://auth.openai.com.invalid','http://auth.openai.com','https://evil@auth.openai.com','https://auth.openai.com:8080']) {
        assert.equal(trustedUrl(input,true),'');
    }
    assert.equal(trustedUrl('https://auth.openai.com/device',true),'https://auth.openai.com/device');
    assert.equal(trustedUrl('data:text/html,test'),'');
    assert.equal(trustedUrl('http://localhost:9000'),'http://localhost:9000/');
});

test('native push is bound to the signed-in user and uses CSRF on removal',async()=>{
    const sent=[];
    globalThis.document=Object.assign(new EventTarget(),{querySelectorAll:()=>[],querySelector:()=>null});
    globalThis.window={DayguildPush:{postMessage:message=>{
        sent.push(message);
        if(message==='disable')void window.dayguildNativeToken('android','test-device',true,'member');
    }}};
    globalThis.fetch=async()=>Response.json({csrf:'test-csrf',user:{id:'member'}});
    await session();
    globalThis.fetch=async(url,init)=>{
        assert.equal(url,'/guild/native');
        assert.equal(init.headers['X-CSRF-Token'],'test-csrf');
        sent.push(JSON.parse(init.body).remove);
        return Response.json({ok:true});
    };
    nativeReady('member');
    assert.equal(await window.dayguildNativeToken('android','test-device',false,'other'),false);
    assert.equal(await window.dayguildNativeToken('android','test-device',false,'member'),true);
    assert.equal(nativeEnabled(),true);
    await nativeSignOut();
    assert.equal(nativeEnabled(),false);
    assert.deepEqual(sent,['ready:member',false,'disable',true]);
});

test('service worker skips all API, callback and asset requests and ignores notification payloads',async()=>{
    const handlers={};
    const origin='https://example.test';
    const self={location:{origin},addEventListener:(name,fn)=>handlers[name]=fn,
        registration:{showNotification:(title,options)=>({title,...options})},clients:{openWindow:path=>path}};
    runInNewContext(readFileSync(new URL('../public/sw.js',import.meta.url),'utf8'),{self,URL});
    for(const path of ['/guild/me','/api/auth/me','/guild/callback?code=test','/?code=test','/assets/app.js']){
        handlers.fetch({request:{mode:'navigate',method:'GET',url:origin+path},respondWith:()=>assert.fail()});
    }
    let notice;
    handlers.push({data:'sensitive',waitUntil:value=>notice=value});
    assert.doesNotMatch(JSON.stringify(notice),/sensitive/);
    handlers.notificationclick({notification:{close(){}},waitUntil:path=>assert.equal(path,'/#notifications')});
});

test('marketing entry links use the beta app without requiring JavaScript',()=>{
    const html=readFileSync(new URL('../../marketing/index.html',import.meta.url),'utf8');
    assert.match(html,/One public <br>beta plan/);
    assert.match(html,/A project manager<br>for <em>Codex agents/);
    assert.match(html,/href="#memory">super brain with Rembero/);
    assert.ok(html.includes('Connecting your account shares no notes'));
    assert.ok(html.includes('https://rembero.com/'));
    for(const mode of ['login','signup']) assert.ok(html.includes('https://app.dayguild.com/guild/login?mode='+mode));
});

test('guild startup distinguishes legacy, SSO, onboarding and guest runner access',async()=>{
    const api=await import('../public/assets/guild.js');
    const danger='<img src=x onerror=alert(1)>';
    let state=404;
    const value={
        id:'guild1',userId:'member',owner:true,name:danger,setup:{step:0,question:danger},
        downloads:['linux-amd64','darwin-arm64','linux-amd64.tar.gz','darwin-arm64.zip','windows-amd64.zip','windows-arm64.zip'],
        assistant:{paired:false,online:false},limits:{projects:1,portfolios:1,guests:1},
        notifications:[{id:'one',title:danger,body:danger,read:false,at:'2026-01-01'}],
        jobs:[{id:'job',kind:'task',agentId:'dawn',input:danger,text:danger,at:'2026-01-01',state:'blocked'}],
        members:[{id:'member',name:danger,role:'admin',email:'member@example.test'}],
        ledgerUrl:'javascript:alert(1)'
    };
    globalThis.document=Object.assign(new EventTarget(),{querySelectorAll:()=>[],querySelector:()=>null});
    globalThis.fetch=async(path,options)=>{
        assert.equal(path,'/guild/me');
        assert.equal(options.credentials,'same-origin');
        assert.equal(options.cache,'no-store');
        return Response.json(value,{status:state});
    };
    const previous=globalThis.location;
    globalThis.location={origin:'https://test.example'};
    try {
        await api.detectGuild();
        assert.equal(api.guildMode,false);
        state=401;
        await api.detectGuild();
        assert.equal(api.guildMode,true);
        assert.equal(api.guild,undefined);
        state=200;
        const root=Object.assign(new EventTarget(),{querySelectorAll:()=>[],querySelector:()=>null});
        const ctx={boot:{bases:[],resources:[]}};
        async function render(page) {
            const controller=new AbortController();
            await api.mountGuild(page,ctx,root,controller.signal);
            controller.abort();
            assert.doesNotMatch(root.innerHTML,/<img|javascript:/i);
            return root.innerHTML;
        }
        assert.match(await render('dawn'),/Set up with Dawn/);
        assert.match(await render('guild'),/Send invitation/);
        ctx.boot.resources=[{id:'reviewer',kind:'agent',name:'Rey',role:'QA & testing '+danger}];
        const profiles=await render('specialists');
        assert.match(profiles,/QA &amp; testing &lt;img/);
        assert.match(profiles,/Allow Dawn to propose virtual agents/);
        assert.match(profiles,/data-op="coordination"/);
        assert.match(profiles,/need a new assignee before the next run/);
        assert.doesNotMatch(profiles,/name="enabled" checked/);
        value.dawnCoordinates=true;
        const active=await render('specialists');
        assert.match(active,/data-op="coordination">\s*<label[^>]*><input[^>]* checked>/);
        assert.doesNotMatch(active,/data-op="hiring">\s*<label[^>]*><input[^>]* checked>/);
        const prior=value.setup;
        value.setup={step:4,answers:[],question:'Dawn only'};
        const wizard=await render('dawn');
        assert.match(wizard,/Which specialists should join/);
        assert.doesNotMatch(wizard,/Dawn only/);
        value.setup=prior;
        value.dawnCoordinates=false;
        value.hiringEnabled=true;
        assert.match(await render('specialists'),/name="enabled" checked/);
        value.owner=false;
        assert.doesNotMatch(await render('specialists'),/data-op="hiring"|Save hiring settings|data-op="coordination"|Save task assignment/);
        assert.doesNotMatch(await render('dawn'),/Set up with Dawn/);
        assert.match(await render('dawn'),/Run settings &amp; retry|Run settings & retry/);
        value.jobs[0].coordinationHeld=true;
        const held=await render('dawn');
        assert.doesNotMatch(held,/data-op="retry"/);
        assert.match(held,/Replace Dawn with a specialist/);
        value.jobs[0].state='queued';
        const delayed=await render('dawn');
        assert.match(delayed,/data-panel="held"><summary>Specialist needed/);
        assert.doesNotMatch(delayed,/data-panel="queued"/);
        value.jobs[0].state='blocked';
        delete value.jobs[0].coordinationHeld;
        assert.doesNotMatch(await render('guild'),/Send invitation|Rename guild|Remove/);
        assert.match(await render('codex'),/Run on Dayguild/);
        const downloads=await render('codex');
        assert.match(downloads,/Run on my machine/);
        assert.ok(downloads.includes('/guild/download/linux-amd64.tar.gz'));
        assert.ok(downloads.includes('/guild/download/darwin-arm64.zip'));
        assert.ok(downloads.indexOf('Download Dayguild Connect')<downloads.indexOf('Advanced'));
        assert.ok(downloads.includes('/guild/download/linux-amd64'));
        assert.ok(downloads.includes('/guild/download/darwin-arm64'));
        assert.ok(downloads.includes('./dayguild-worker pair https://test.example'));
        assert.ok(downloads.includes('&amp; ".\\Dayguild Connect.exe" pair https://test.example'));
        // Public releases publish archives only, without standalone Unix workers.
        value.downloads=value.downloads.filter(name=>name.includes('.'));
        globalThis.location={origin:'https://app.dayguild.com'};
        const publicPage=await render('codex');
        assert.match(publicPage,/background service/);
        assert.match(publicPage,/close the terminal or SSH session/);
        assert.doesNotMatch(publicPage,/Keep (?:this window|the app or terminal) open/);
        assert.ok(publicPage.includes('curl -fsS https://dayguild.com/install.sh'));
        assert.ok(publicPage.includes('bash install.sh &amp;&amp; "$HOME/.local/bin/dayguild" --headless'));
        assert.ok(publicPage.includes('"$HOME/.local/bin/dayguild" resume'));
        assert.ok(publicPage.includes('"./Dayguild Connect.app/Contents/MacOS/dayguild-worker" pair https://app.dayguild.com'));
        assert.ok(publicPage.includes('"./Dayguild Connect/dayguild-worker" pair https://app.dayguild.com'));
        assert.doesNotMatch(publicPage.split('Manual setup on a private VM')[0],/Codex CLI|chmod 700|go build/);
        assert.match(await render('dawn'),/dayguild.com\/install.sh/);
        value.assistant={paired:true,online:true,mode:'byos',device:{url:'https://auth.openai.com/codex/device',code:'test-code'}};
        const paired=await render('codex');
        assert.ok(paired.includes('href="https://auth.openai.com/codex/device"'));
        assert.ok(paired.includes('Sign in with ChatGPT'));
        assert.ok(paired.includes('test-code'));
        assert.ok(paired.includes('/guild/download/windows-arm64.zip'));
        assert.match(paired,/unsigned/);
        assert.ok(paired.includes('bash install.sh &amp;&amp; "$HOME/.local/bin/dayguild" resume'));
        assert.doesNotMatch(paired.split('Add another runner')[0],/--headless/);
        assert.match(paired,/Add another runner[\s\S]*--headless/);
        assert.match(paired,/name="addRunner"/);
        value.assistant.device.url='https://untrusted.example/';
        assert.doesNotMatch(await render('codex'),/untrusted.example|test-code/);
        assert.match(await render('specialists'),/Save profile/);
        assert.match(await render('notifications'),/Mark as read/);
        value.jobs=Array.from({length:77},(_,i)=>({...value.jobs[0],id:'job-'+i}));
        value.jobs.push({id:'receipt',kind:'chat',state:'done',projectId:'project1',projectName:danger,
            at:'2026-01-01',text:'Saved project',input:'New project'});
        const receipt=await render('dawn/chat');
        assert.ok(receipt.includes('href="#base/project1"'));
        assert.match(receipt,/data-op="chat"/);
        assert.doesNotMatch(receipt,/data-panel="assignments"|data-work-activity|data-overview/);
        const status=await render('dawn');
        assert.doesNotMatch(status,/data-run="receipt"|data-op="chat"|data-transcript/);
        assert.equal((status.match(/data-expand-run=/g)||[]).length,77);
        assert.match(status,/Task runs · 77/);
        const earlier={...value.jobs[0],id:'earlier',superseded:true};
        value.jobs=[earlier,{...earlier,id:'review',state:'review'},{...earlier,id:'pending'}];
        value.decisions=[{id:'pending'}];
        value.assignmentCounts={blocked:1};
        const history=await render('dawn');
        assert.match(history,/data-panel="attention"><summary>Blocked<span>1<\/span>/);
        assert.match(history,/href="#decisions\/pending"/);
        assert.match(history,/data-panel="history"><summary>Past assignments<span>2<\/span>/);
        assert.match(history,/data-run="earlier"/);
        assert.doesNotMatch(history,/data-op="retry"|data-guild-action="approve"|I have work ready/);
        assert.match(history,/Task runs · 3 total/);
    } finally {globalThis.location=previous;}
});

test('Connect only exposes enabled bundles with fixed local paths',async()=>{
    const api=await import('../public/assets/guild-connect.js');
    const g={downloads:['darwin-arm64.zip','linux-amd64','https://other.invalid/app','../bad']};
    const primary=api.connectSetup(g);
    assert.ok(primary.includes('href="/guild/download/darwin-arm64.zip"'));
    assert.doesNotMatch(primary,/linux-amd64|other.invalid|bad|chmod/);
    const advanced=api.standaloneDownloads(g);
    assert.ok(advanced.includes('href="/guild/download/linux-amd64"'));
    assert.doesNotMatch(advanced,/darwin/);
    assert.doesNotMatch(api.connectSetup({}),/href=/);
});

test('Connect shows terminal steps only for the available platform on a private site',async()=>{
    const api=await import('../public/assets/guild-connect.js');
    const previous=globalThis.location;
    globalThis.location={origin:'https://test.example'};
    try{
        const mac=api.connectSetup({downloads:['darwin-arm64.zip']});
        assert.match(mac,/Finder or Terminal/);
        assert.ok(mac.includes('ditto -x -k Dayguild-Connect-macOS.zip'));
        assert.ok(mac.includes('"./Dayguild Connect.app/Contents/MacOS/dayguild-worker" connect https://test.example --headless'));
        assert.doesNotMatch(mac,/Linux|Windows|install.sh|chmod/);
        const linux=api.connectSetup({downloads:['linux-amd64.tar.gz']});
        assert.ok(linux.includes('tar -xzf Dayguild-Connect-Linux.tar.gz'));
        assert.ok(linux.includes('"./Dayguild Connect/dayguild-worker" connect https://test.example --headless'));
        assert.ok(linux.includes('"./Dayguild Connect/dayguild-worker" resume'));
        assert.doesNotMatch(linux,/macOS|Windows|install.sh|chmod/);
    }finally{globalThis.location=previous;}
});

test('Connect resumes after SSO, strips fragments, requests consent and posts no comparison code',async()=>{
    const api=await import('../public/assets/guild-connect.js');
    const previous={location:globalThis.location,history:globalThis.history,sessionStorage:globalThis.sessionStorage};
    const id='a'.repeat(32);
    const storage=new Map();
    const g={name:'<test>',assistant:{paired:false}};
    const signal=new AbortController().signal;
    try{
        globalThis.location={hash:'#connect='+id};
        globalThis.history={replaceState:(_,__,url)=>{
            assert.equal(url,'/#codex');
            location.hash='#codex';
        }};
        globalThis.sessionStorage={setItem:(k,v)=>storage.set(k,v),getItem:k=>storage.get(k),removeItem:k=>storage.delete(k)};
        assert.equal(api.captureConnect(),true);
        assert.equal(location.hash,'#codex');
        assert.deepEqual([...storage.values()],[id]);
        location.hash='';
        const resumed=await import('../public/assets/guild-connect.js?after-login');
        resumed.resumeConnect();
        assert.equal(storage.size,0);
        assert.equal(location.hash,'#codex');
        let requests=0;
        globalThis.fetch=async(path,init)=>{
            requests++;
            if(init.method==='GET'){
                assert.equal(path,'/guild/link/info?id='+id);
                return Response.json({code:'01234567'});
            }
            assert.equal(path,'/guild/link/approve');
            assert.equal(init.headers['X-CSRF-Token'],'csrf-for-test');
            assert.deepEqual(JSON.parse(init.body),{id,consent:true,pairBackground:false});
            return Response.json({ok:true});
        };
        const fetchLink=globalThis.fetch;
        globalThis.fetch=async()=>Response.json({csrf:'csrf-for-test',user:{id:'member'}});
        await session();
        globalThis.fetch=fetchLink;
        const html=await resumed.connectReview(g,'person@example.test',signal);
        assert.match(html,/0123 4567/);
        assert.match(html,/person@example.test/);
        assert.doesNotMatch(html,/<test>/);
        const data=new FormData();
        assert.match(html,/name="pairBackground" type="checkbox" checked/);
        assert.equal((html.match(/type="checkbox"/g)||[]).length,2);
        await assert.rejects(resumed.approveConnect(data));
        assert.equal(requests,1);
        data.set('match','on');
        await resumed.approveConnect(data);
        assert.equal(requests,2);
        assert.equal(resumed.connectPending(),false);
        await assert.rejects(resumed.approveConnect(data));
        for(const malformed of ['A'.repeat(32),'../bad',id+'&next=https://other.invalid',id+'#']){
            location.hash='#connect='+malformed;
            resumed.captureConnect();
            assert.match(await resumed.connectReview(g,'member',signal),/expired/);
            assert.equal(storage.size,0);
        }
        assert.equal(requests,2);
        location.hash='#connect='+id;
        resumed.captureConnect();
        const extra=await resumed.connectReview({...g,assistant:{paired:true,mode:'byos'}},'member',signal);
        assert.match(extra,/0123 4567/);
        assert.match(extra,/approve-link/);
        assert.doesNotMatch(extra,/name="pairBackground"/);
        assert.doesNotMatch(await resumed.connectReview({...g,assistant:{paired:true,mode:'byok'}},'member',signal),/approve-link/);
        globalThis.fetch=async()=>Response.json({code:'<img>'});
        assert.match(await resumed.connectReview(g,'member',signal),/expired/);
        globalThis.fetch=async()=>Response.json({}, {status:410});
        assert.doesNotMatch(await resumed.connectReview(g,'member',signal),/approve-link/);
    }finally{
        api.clearConnect();
        Object.assign(globalThis,previous);
    }
});

test('Dawn reacts to her own work, questions, offline status and review requests',async()=>{
    const {presence,jobExpression,portrait}=await import('../public/assets/dawn.js');
    const g={jobs:[],assistant:{connected:true,paired:true,online:true},setup:{done:true},notifications:[]};
    const expression=()=>presence(g)[0];
    assert.equal(expression(),'welcome');
    const job={kind:'task',agentId:'other',state:'running',text:''};
    g.jobs.push(job);
    assert.equal(expression(),'welcome');
    job.agentId='dawn';
    assert.equal(expression(),'working');
    g.assistant.online=false;
    assert.equal(expression(),'concern');
    g.assistant.online=true;
    job.id='routing';job.state='blocked';job.text='Do you approve the proposed handoff?';
    assert.equal(expression(),'welcome');
    assert.equal(jobExpression(job),'welcome');
    job.text='Which venue?';g.decisions=[{id:job.id}];
    assert.equal(expression(),'question');
    g.decisions=[];
    job.state='review';
    assert.equal(expression(),'review');
    job.state='done';
    assert.equal(expression(),'celebrate');
    job.kind='chat';job.text='What should I prioritize?';
    assert.equal(expression(),'question');
    job.text='I can do that.';
    assert.equal(expression(),'welcome');
    job.state='uncertain';
    assert.equal(expression(),'concern');
    assert.match(portrait(jobExpression(job)),/data-expression="concern"/);
});

test('Dayguild security is independent of optional project memory and the plugin grant',async()=>{
    const api=await import('../public/assets/guild.js');
    const data={id:'guild1',userId:'member',owner:true,name:'Demo team',
        assistant:{paired:true,online:true,connected:true},setup:{step:0,done:false},
        accounts:'https://account.example.test',ledgerUrl:'https://notes.example.test',
        limits:{portfolios:1,projects:5,guests:3},memoryChoice:''};
    const ctx={boot:{bases:[],resources:[]}};
    globalThis.document=Object.assign(new EventTarget(),{querySelectorAll:()=>[],querySelector:()=>null});
    globalThis.fetch=async(path,init)=>{
        assert.equal(path,'/guild/me','opening the offer must not contact a third party');
        assert.equal(init.credentials,'same-origin');
        return Response.json(data);
    };
    async function render(page){
        const root=Object.assign(new EventTarget(),{querySelectorAll:()=>[],querySelector:()=>null});
        const controller=new AbortController();
        await api.mountGuild(page,ctx,root,controller.signal);
        controller.abort();
        return root.innerHTML;
    }
    assert.doesNotMatch(await render('dawn'),/super brain/);
    data.setup.done=true;
    const invitation=await render('dawn');
    assert.ok(invitation.includes('Want to give me and the others a super brain?'));
    assert.ok(invitation.includes('/assets/dawn-brain.png'));
    assert.ok(invitation.includes('href="https://notes.example.test/dayguild/connect"'));
    assert.ok(invitation.includes('data-guild-action="memory-skip"'));
    assert.ok(invitation.includes('Not now'));
    assert.ok(invitation.includes('Settings → Link Dayguild'));
    assert.ok(invitation.includes('href="https://notes.example.test/settings"'));
    assert.ok(invitation.includes('Connecting your account alone shares no notes'));
    assert.doesNotMatch(invitation,/data-op="chat"/);
    assert.doesNotMatch(invitation,/Download plugin/);
    data.memoryChoice='skipped';
    assert.doesNotMatch(await render('dawn'),/super brain/);
    data.owner=false;
    const security=await render('account');
    assert.match(security,/Passkeys and two-factor authentication/);
    assert.match(security,/Set up authenticator/);
    assert.match(security,/href="https:\/\/account\.example\.test\/settings"[^>]*>Open account security/);
    assert.doesNotMatch(security,/notes\.example|type="password"/);
    const later=await render('guild');
    assert.ok(later.includes('href="https://account.example.test/settings"'));
    assert.ok(later.includes('href="https://notes.example.test/dayguild/connect"'));
    assert.match(later,/href="https:\/\/notes\.example\.test\/settings"[^>]*>Link an existing account/);
    assert.doesNotMatch(later,/Download plugin|Not now/);
    data.memoryChoice='connected';
    const connected=await render('guild');
    assert.ok(connected.includes('href="https://notes.example.test/static/rembero.zip"'));
    assert.ok(connected.includes('https://notes.example.test/mcp'));
    assert.doesNotMatch(connected,/dayguild\/connect|Not now/);
    assert.doesNotMatch(await render('dawn'),/super brain/);
    data.ledgerUrl='javascript:alert(1)';
    assert.ok((await render('guild')).includes('href="https://account.example.test/settings"'));
    data.accounts='data:text/plain,redirect';
    assert.doesNotMatch(await render('account'),/href=|data:text/);
    assert.doesNotMatch(await render('guild'),/javascript:|data:text|Account security/);
});

test('memory import strips its fragment, previews only once, and requires guild-bound acceptance',async()=>{
    const api=await import('../public/assets/guild.js');
    const originalLocation=globalThis.location, originalHistory=globalThis.history;
    const code='X'.repeat(43);
    const sent=[];
    const data={id:'guild1',userId:'member',owner:true,name:'Design',
        assistant:{paired:true,online:true,connected:true},setup:{step:0,done:true},
        accounts:'https://account.example.test',ledgerUrl:'https://notes.example.test',
        limits:{portfolios:1,projects:5,guests:3},memoryChoice:'connected'};
    const note={topic:'Design <rules>',project:'Studio',revision:3,body:'<script>bad()</script>\nRemember this.'};
    let stagedGuild='guild1';
    const ctx={boot:{bases:[],resources:[]}};
    globalThis.document=Object.assign(new EventTarget(),{querySelectorAll:()=>[],querySelector:q=>q==='#toasts'?{append(){}}:null,createElement:()=>({remove(){}})});
    globalThis.window={setTimeout:(fn,delay)=>setTimeout(fn,delay).unref()};
    globalThis.location={hash:''};
    globalThis.history={replaceState:(_,__,path)=>{
        assert.equal(path,'/#guild');
        location.hash='#guild';
    }};
    globalThis.fetch=async(path,init)=>{
        if(path==='/api/auth/me')return Response.json({csrf:'note-csrf',user:{id:data.userId}});
        if(path==='/guild/me')return Response.json(data);
        assert.equal(location.hash,'#guild');
        assert.equal(init.method,'POST');
        assert.equal(init.headers['X-CSRF-Token'],'note-csrf');
        sent.push([path,JSON.parse(init.body)]);
        if(path==='/guild/memory-preview')return Response.json({...note,previewId:'staged-only',guildId:stagedGuild});
        assert.equal(path,'/guild/memory-save');
        data.memoryNote=note;
        return Response.json({ok:true});
    };
    const root=Object.assign(new EventTarget(),{
        querySelectorAll:()=>[],querySelector:()=>null,
        closest:()=>({dataset:{guildAction:root.action}})
    });
    let local;
    async function render(){
        local?.abort();
        local=new AbortController();
        await api.mountGuild('guild',ctx,root,local.signal);
        return root.innerHTML;
    }
    function capture(fragment){
        location.hash='#memory-import='+fragment;
        api.captureMemoryImport();
        assert.equal(location.hash,'#guild');
    }
    async function click(action){
        root.action=action;
        root.dispatchEvent(new Event('click'));
        await new Promise(resolve=>setImmediate(resolve));
    }
    try{
        await session();
        assert.ok((await render()).includes('https://notes.example.test/dayguild/notes'));
        capture('../bad');
        assert.match(await render(),/preview unavailable/);
        assert.equal(sent.length,0);
        capture(code);
        const html=await render();
        assert.match(html,/Review the full note/);
        assert.ok(html.includes('Design &lt;rules&gt;'));
        assert.ok(html.includes('&lt;script&gt;bad()&lt;/script&gt;'));
        assert.ok(!html.includes(code)&&!html.includes('staged-only'));
        await render();
        assert.deepEqual(sent,[['/guild/memory-preview',{code}]]);
        await click('memory-cancel');
        assert.equal(sent.length,1);
        assert.doesNotMatch(root.innerHTML,/Remember this/);
        stagedGuild='other';
        capture('Y'.repeat(43));
        assert.doesNotMatch(await render(),/memory-save|Remember this/);
        stagedGuild='guild1';
        capture('Z'.repeat(43));
        await render();
        await click('memory-save');
        assert.deepEqual(sent.at(-1),['/guild/memory-save',{guildId:'guild1',previewId:'staged-only'}]);
        assert.match(root.innerHTML,/Stop sharing/);
        assert.match(root.innerHTML,/Replace snapshot/);
        assert.match(root.innerHTML,/future turns only/);
    }finally{
        local?.abort();
        location.hash='#dawn';
        api.captureMemoryImport();
        globalThis.location=originalLocation;
        globalThis.history=originalHistory;
    }
});

import {activity,chatTools,liveControls,livePayload,runnerTools,usageWindows} from '../public/assets/guild-runs.js';

test('live status, plan, transcript, usage and diffs are rendered as text',()=>{
    const result=activity({activity:{
        status:'inProgress',message:'<script>snippet</script>',
        plan:[{step:'<draft>',status:'completed'},{step:'review',status:'pending'}],
        items:[{id:'a',type:'fileChange',status:'completed',label:'<file>'}],
        diff:'-<old>\n+<new>',usage:{input:80,output:12,cached:40,total:92,context:600}
    }});
    assert.match(result,/1 of 2 complete/);
    assert.match(result,/file change/);
    assert.match(result,/g-added">\+&lt;new&gt;/);
    assert.match(result,/92 tokens in this thread/);
    assert.doesNotMatch(result,/<script>|<file>|<draft>|<old>/);
});

test('guidance and answers are bound to an active run and the current request',()=>{
    const job={id:'a',state:'running',interactive:true};
    const data=new FormData();
    data.set('text','  Please check tests. ');
    assert.match(liveControls(job),/data-op="steer"/);
    assert.throws(()=>livePayload({...job,turnRef:'next'},'steer',data,undefined,'old'));
    assert.equal(livePayload({...job,turnRef:'now'},'steer',data,undefined,'now').turnRef,'now');
    assert.deepEqual(livePayload(job,'steer',data),{id:'a',kind:'steer',text:'Please check tests.'});
    data.set('text','🍎'.repeat(2049));
    assert.throws(()=>livePayload(job,'steer',data));
    for(const disabled of [{state:'done'},{pending:'steer'},{interactive:false}]){
        const inactive={...job,...disabled};
        assert.doesNotMatch(liveControls(inactive),/data-op/);
        assert.throws(()=>livePayload(inactive,'steer',new FormData()));
    }
    const question={requestId:'q',questions:[
        {id:'name',header:'Name',question:'<name>',options:[{label:'yes',description:'Go'}]},
        {id:'__proto__',header:'Other',question:'Why?',isOther:true}
    ]};
    job.question=question;
    assert.doesNotMatch(liveControls(job),/<name>|data-op="steer"/);
    assert.match(liveControls(job),/data-op="answer"/);
    data.set('choice0','yes');
    assert.throws(()=>livePayload(job,'answer',data,'q'));
    data.set('answer1','  Ready  ');
    assert.throws(()=>livePayload(job,'answer',data,'stale'));
    assert.deepEqual(livePayload(job,'answer',data,'q'),{
        id:'a',kind:'answer',requestId:'q',answers:{name:['yes'],['__proto__']:['Ready']}
    });
    data.set('choice0','invalid');
    assert.throws(()=>livePayload(job,'answer',data,'q'));
    data.set('choice0','yes');
    data.set('answer1','🍎'.repeat(513));
    assert.throws(()=>livePayload(job,'answer',data,'q'));
});

test('personal runner discovery gates conversation controls and escapes every label',()=>{
    const g={assistant:{paired:true,online:true,connected:true,mode:'byos'},
        threads:[{id:'a',name:'<one>',active:true,goal:'<goal>'},{id:'b',name:'<two>'},{id:'c',name:'<three>',archived:true}]};
    assert.match(chatTools(g),/Discover runner tools in Codex/);
    assert.match(runnerTools(g),/Discover runner tools/);
    g.assistant.features={version:'1',skills:['<skill>'],mcp:null};
    const html=runnerTools(g);
    assert.doesNotMatch(html,/<skill>|<one>|<goal>/);
    assert.match(html,/Open Dayguild Studio/);
    assert.match(html,/thread-unarchive/);
    assert.match(html,/thread-compact/);
    assert.match(chatTools(g),/thread-resume/);
    assert.doesNotMatch(chatTools(g),/three/);
    g.assistant.mode='byok';
    assert.match(chatTools(g),/thread-resume/);
    assert.doesNotMatch(chatTools(g),/Manage chats|three/);
    assert.doesNotMatch(runnerTools(g),/thread-fork|Open Dayguild Studio/);
    assert.match(runnerTools(g),/hosted runner/);
    g.assistant.rateLimits={primary:{usedPercent:41,windowDurationMins:300},secondary:{usedPercent:100,windowDurationMins:10080}};
    assert.match(usageWindows(g),/5h window.*59% left/);
    assert.match(usageWindows(g),/7d window.*0% left/);
});

test('Connect offers each available Windows ZIP and never a standalone Windows worker',async()=>{
    const api=await import('../public/assets/guild-connect.js');
    for(const [arch,label] of [['amd64','x64'],['arm64','ARM64']]){
        const file='windows-'+arch+'.zip';
        const g={downloads:[file,'windows-amd64','windows-arm64','windows-x86.zip']};
        const html=api.connectSetup(g);
        assert.deepEqual([...html.matchAll(/href="([^"]+)"/g)].map(m=>m[1]),['/guild/download/'+file]);
        assert.ok(html.includes('Windows · '+label));
        assert.match(html,/Extract All.*Dayguild Connect\.exe/);
        assert.match(html,/unsigned/);
        assert.equal(api.standaloneDownloads(g),'');
    }
    assert.doesNotMatch(api.connectSetup({downloads:['darwin-arm64.zip']}),/Windows/);
});


test('Runner activity explains queue position, input, handoffs and totals independently of history length',async()=>{
    const {queueReason,runLabel,runOverview}=await import('../public/assets/guild-runs.js');
    const running={id:'a',kind:'task',input:'<script>title</script>',state:'running',question:{questions:[]}};
    const queued={id:'b',kind:'chat',state:'queued',queuePosition:2};
    const g={jobs:[running,queued],assistant:{connected:true,online:true},jobCounts:{task:{running:1,blocked:46,handed_off:27,review:2,uncertain:2}}};
    assert.equal(runLabel(queued),'Queued · #2');
    assert.equal(runLabel({kind:'chat',state:'done'}),'Reply');
    assert.match(queueReason(g,queued),/needs your answer/);
    const html=runOverview(g);
    assert.match(html,/Task runs · 78/);
    assert.match(html,/Answer question/);
    assert.doesNotMatch(html,/<script>/);
    assert.equal(runLabel({state:'handed_off',handoffName:'Research'}),'Handed off to Research');
    delete running.question;
    assert.match(queueReason(g,queued),/in progress/);
    g.assistant.online=false;
    assert.match(queueReason(g,queued),/come online/);
});

test('held assignments never promise a runner slot or block eligible work',async()=>{
    const {queueReason,runLabel,runOverview}=await import('../public/assets/guild-runs.js');
    const {nowMarkup}=await import('../public/assets/work-activity.js');
    const job={id:'a',kind:'task',agentId:'dawn',state:'queued',coordinationHeld:true};
    const g={jobs:[job],assistant:{connected:true,online:true,paired:true}};
    assert.equal(runLabel(job),'Specialist needed');
    assert.match(queueReason(g,job),/Replace Dawn with a specialist/);
    for (const html of [runOverview(g),nowMarkup(g,{})]){
        assert.match(html,/specialist/i);
        assert.doesNotMatch(html,/Waiting for the runner|Waiting to start/);
    }
    g.jobs.push({...job,id:'b',agentId:'editor',input:'Edit the post',coordinationHeld:false});
    assert.match(runOverview(g),/Edit the post/);
    assert.match(nowMarkup(g,{}),/1 queued/);
});

test('idle activity separates current assignments from historical attempts',async()=>{
    const {runOverview}=await import('../public/assets/guild-runs.js');
    const {nowMarkup}=await import('../public/assets/work-activity.js');
    const g={jobs:[],assistant:{paired:true,online:true,connected:true,background:true},
        assignmentCounts:{blocked:3,review:2,uncertain:1},jobCounts:{task:{blocked:52,review:4,uncertain:3}}};
    for(const html of [runOverview(g),nowMarkup(g,{})]){
        assert.match(html,/Current assignments · 3 blocked · 2 awaiting review · 1 uncertain/);
        assert.doesNotMatch(html,/52 blocked/);
    }
    assert.match(runOverview(g),/task comment/);
    assert.match(runOverview(g),/Task runs · 59 total/);
    g.assistant.background=false;
    assert.match(nowMarkup(g,{}),/Background work is off/);
    assert.match(runOverview(g),/Background work is off/);
    delete g.assignmentCounts;
    assert.doesNotMatch(runOverview(g),/Current assignments/);
});

test('queued tasks explain exhausted usage windows and ignore expired limits',async()=>{
    const {queueReason,runOverview}=await import('../public/assets/guild-runs.js');
    const {nowMarkup}=await import('../public/assets/work-activity.js');
    const queued={id:'a',kind:'task',state:'queued',queuePosition:1};
    const g={jobs:[queued],assignmentCounts:{blocked:4},assistant:{paired:true,online:true,connected:true,background:true}};
    const now=Math.floor(Date.now()/1000);
    const limits=g.assistant.rateLimits={primary:{usedPercent:100,resetsAt:now-120},secondary:{usedPercent:100,resetsAt:now+3600}};
    for(const html of [runOverview(g),nowMarkup(g,{}),queueReason(g,queued)]){
        assert.match(html,/Waiting for reset/);
        assert.doesNotMatch(html,/Current assignments/);
    }
    delete limits.secondary.resetsAt;
    assert.match(queueReason(g,queued),/Check connection/);
    assert.doesNotMatch(queueReason(g,queued),/Invalid Date|Waiting for reset/);
    limits.secondary.usedPercent=40;
    assert.doesNotMatch(runOverview(g),/usage limit/);
});

test('a reservation and a ready thread are separate from a confirmed turn',async()=>{
    const {nowMarkup,liveWork}=await import('../public/assets/work-activity.js');
    const {runLabel}=await import('../public/assets/guild-runs.js');
    const {presence}=await import('../public/assets/dawn.js');
    const run={kind:'task',agentId:'dawn',id:'one',recordId:'task',state:'running',working:false,input:'Check dates',
        pickup:{claimedAt:'2026-01-02T03:04:05Z'}};
    const g={jobs:[run],assistant:{paired:true,online:true,connected:true}};
    for(const label of ['Waiting for worker confirmation','Worker ready · waiting for Codex']){
        assert.equal(runLabel(run),label);
        assert.equal(liveWork(g).active.length,0);
        assert.ok(nowMarkup(g,{}).includes(label));
        assert.equal(presence(g)[0],'welcome');
        run.pickup.readyAt='2026-01-02T03:04:06Z';
    }
    run.pickup.turnStartedAt='2026-01-02T03:04:07Z';
    run.working=true;
    assert.equal(liveWork(g).active.length,1);
    assert.equal(runLabel(run),'Running');
    assert.equal(presence(g)[0],'working');
    run.working=false;
    assert.equal(presence(g)[0],'welcome');
    delete run.pickup;
    assert.equal(liveWork(g).active.length,0);
    assert.equal(presence(g)[0],'welcome');
    assert.equal(runLabel(run),'Waiting for runner confirmation');
});

test('live activity separates sessions, distinct tasks, chats, waits and queued runs',async()=>{
    const {liveWork,nowMarkup,validMinutes}=await import('../public/assets/work-activity.js');
    const task={id:'a',kind:'task',agentId:'agent',recordId:'record',input:'<script>title</script>',working:true,state:'running'};
    const waiting={...task,id:'ask',question:{requestId:'q'},working:false};
    const g={jobs:[task,{...task,id:'other'},waiting,{...task,id:'expired',working:false},
        {...task,id:'maintenance',kind:'login'},{...task,id:'chat',kind:'chat',input:'private chat text'},
        {...task,state:'queued',working:false},{...task,state:'review',working:false}],assistant:{}};
    const summary=liveWork(g);
    assert.equal(summary.tasks,1);
    assert.deepEqual(summary.active.map(j=>j.id),['a','other','chat']);
    assert.equal(summary.queued,1);
    assert.equal(summary.waiting,waiting);
    const markup=nowMarkup(g,{boot:{resources:[{id:'agent',name:'A & B'}]}});
    assert.match(markup,/A &amp; B/);
    assert.match(markup,/Dawn/);
    assert.doesNotMatch(markup,/private chat text|<script>/);
    assert.match(markup,/&lt;script&gt;/);
    for(const n of [1,37,1440])assert.equal(validMinutes(n),true);
    for(const n of [0,1.5,NaN,1441,Infinity])assert.equal(validMinutes(n),false);
});

test('Connect reports local execution, parallel capacity and assigned review roles',async()=>{
    const {queueReason,executionSettings,runLabel}=await import('../public/assets/guild-runs.js');
    const {nowMarkup}=await import('../public/assets/work-activity.js');
    const assistant={connected:true,paired:true,online:true,mode:'byos',background:true,parallelism:2,autonomy:true};
    const run={kind:'task',agentId:'agent',working:true,state:'running',input:'Example'};
    const g={jobs:[{...run,id:'one',autonomyRole:'qa'},{...run,id:'two',autonomyRole:'dawn'}],assistant};
    const panel=executionSettings(g);
    assert.match(panel,/Approve for me/);
    assert.match(panel,/Up to 2 sessions/);
    assert.match(panel,/Dawn checks stalled tasks/);
    assert.match(nowMarkup(g,{}),/Independent QA/);
    assert.match(nowMarkup(g,{}),/Dawn/);
    assert.match(queueReason(g,{kind:'task',state:'queued'}),/All 2 sessions are busy/);
    assert.equal(runLabel({state:'submitted'}),'Submitted for QA');
    assistant.autonomy=false;
    assert.match(queueReason(g,{kind:'task',state:'queued',autonomyRole:'qa'}),/paused/);
    assistant.mode='byok';
    assert.equal(executionSettings(g),'');
});

test('Dawn explains automatic recovery, damaged installs and inconclusive receipts',async()=>{
 const {runOverview,runLabel,recoveryHint,queueReason}=await import('../public/assets/guild-runs.js');
 const j={id:'a',kind:'task',state:'uncertain',recovery:'waiting',recoveryCount:1};
 const g={jobs:[j],assignmentCounts:{uncertain:1},assistant:{mode:'byos',recovery:'ready',background:true,online:true,connected:true,paired:true}};
 assert.equal(runLabel(j),'Retry scheduled');
 assert.match(runOverview(g),/Automatic retry 2 of 3/);
 assert.match(recoveryHint({...j,recovery:'unverified'}),/withheld/);
 assert.match(recoveryHint({...j,recovery:'limit'}),/reached the limit/);
 g.assistant.recovery='unavailable';
 assert.match(runOverview(g),/Reinstall Connect/);
 assert.match(queueReason(g,{...j,state:'queued'}),/Reinstall Connect/);
});

test('Dawn formats project comparisons, next steps and follow-up questions',()=>{
    const body=chatFormat([
        '# Progress','Here are the open checks.','Two items need evidence.','',
        '| Project | Priority | Status |','|---|:---|---:|',
        '| **Atlas** | Release | Check `PLAY-8` |',
        '| Harbor | Sales | Orders \\| returns |',
        '3. Check receipts','4. Verify the release','- Keep the owner updated','',
        '**Which should we do first?**'
    ].join('\r\n'));
    assert.match(body,/<h3>Progress<\/h3><p>Here are the open checks\.<br>Two items need evidence\.<\/p>/);
    assert.match(body,/<table><thead><tr><th scope="col">Project<\/th>/);
    assert.match(body,/<tbody><tr><td><strong>Atlas<\/strong><\/td><td>Release<\/td><td>Check <code>PLAY-8<\/code><\/td>/);
    assert.ok(body.includes('<td>Orders | returns</td></tr></tbody></table>'));
    assert.ok(body.includes('<ol start="3"><li>Check receipts</li><li>Verify the release</li></ol><ul><li>Keep the owner updated</li></ul>'));
    assert.ok(body.endsWith('<p><strong>Which should we do first?</strong></p>'));
});

test('Dawn leaves HTML, links and code inert and preserves malformed and large input',()=>{
    const html=chatFormat([
        '**<script>alert(1)</script>** [tap](javascript:alert(1)) ![x](https://example.test/)',
        'Project | <img src=x onerror=alert()>','--- | ---','<svg> | `**literal**`',
        'extra | cells | here','```html','  </code><a href="x">','a | b','--- | ---'
    ].join('\n'));
    assert.doesNotMatch(html,/<(?:script|svg|img|a)\b|href="|javascript:"/i);
    assert.ok(html.includes('<strong>&lt;script&gt;alert(1)&lt;/script&gt;</strong>'));
    assert.ok(html.includes('<code>**literal**</code>'));
    assert.ok(html.includes('<p>extra | cells | here</p>'));
    assert.ok(html.endsWith('<code>  &lt;/code&gt;&lt;a href=&quot;x&quot;&gt;\na | b\n--- | ---</code></pre>'));
    assert.equal(chatFormat('a | b\n--- | x'),'<p>a | b<br>--- | x</p>');
    for(const text of ['**x**'.repeat(500),'x'.repeat(34000)])
        assert.equal(chatFormat(text+'<script>'),'<pre tabindex="0">'+text+'&lt;script&gt;</pre>');
});
