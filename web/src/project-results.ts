import { request } from './api.js';
import { $, confirmDialog, copy, dialog, errorMessage, esc, field, formDialog, icon, input, toast, value, type Dialog } from './ui.js';
import { fileRows, mediaURL, mountMedia, timecode, type PublishedFile } from './result-media.js';
import type { Base, WorkRecord } from './types.js';

type Decision='comment'|'approve'|'changes_requested';
interface Review {
    author:string; decision:Decision; body:string; createdAt:string; fileId?:string; seconds?:number;
}
export interface PublishedResult {
    id:string; version:number; recordId:string; key:string; issueTitle:string; title:string;
    summary?:string; snapshot?:string; engine?:string; platform?:string; tests?:string;
    createdAt:string; acceptedAt?:string; expiredAt?:string;
    state:'ready'|'changes_requested'|'approved'|'accepted'|'revoked'; latest:boolean;
    files:PublishedFile[];
    changes?:{path:string; status:'added'|'modified'|'removed'; summary?:string}[];
    feedback?:Review[]; canReview?:boolean;
}
export interface Results {
    owner:boolean; configured:boolean; endpoint?:string; version:number; sourceAccess:boolean;
    preference:'all'|'digest'|'mute'; results:PublishedResult[];
}
const states={ready:'Ready for review',changes_requested:'Changes requested',approved:'Approved',accepted:'Accepted build',revoked:'Revoked'};
const actions={comment:'Comment',approve:'Approve revision',changes_requested:'Request changes'};

export function resultCall<T=unknown>(op:string,args:object,signal?:AbortSignal):Promise<T> {
    return request<T>('/guild/results/'+op,'POST',args,signal);
}
export async function listResults(projectId:string,signal:AbortSignal,recordId?:string) {
    const data=await resultCall<Results>('list',{projectId,recordId},signal);
    data.results??=[];
    for(const result of data.results){
        result.files??=[];
        if(!data.owner&&!data.sourceAccess){
            result.files=result.files.filter(f=>f.kind!=='source'&&f.kind!=='diff');
            result.feedback=result.feedback?.filter(note=>!note.fileId||result.files.some(f=>f.id===note.fileId));
        }
    }
    return data;
}

export function when(raw:string) {
    const time=new Date(raw);
    return Number.isNaN(time.getTime())?'':time.toLocaleString(undefined,{dateStyle:'medium',timeStyle:'short'});
}
export function ready(r:PublishedResult){return r.latest && r.state==='ready';}
export function playable(r:PublishedResult){return r.state!=='revoked'&&r.files.some(f=>f.kind==='build'&&f.verified);}
export function buildRows(results:PublishedResult[]){
    const builds=results.filter(playable);
    const accepted=builds.filter(r=>r.state==='accepted')
        .sort((a,b)=>Date.parse(b.acceptedAt||b.createdAt)-Date.parse(a.acceptedAt||a.createdAt))[0];
    if(!accepted)return resultRows(builds,'No verified builds yet.');
    const other=builds.filter(r=>r!==accepted);
    return '<h3>Latest accepted build</h3>'+resultRows([accepted],'')+
        (other.length?'<h3>Other builds</h3>'+resultRows(other,''):'');
}
function label(r:PublishedResult){
    const text=r.expiredAt?'Expired':!r.latest&&r.state==='ready'?'Previous revision':states[r.state];
    return `<span class="pr-state" data-state="${esc(r.state)}">${esc(text)}</span>`;
}
export function resultRows(results:PublishedResult[],empty:string) {
    return results.map(r=>{
        const details=[r.key,r.platform,r.engine,r.snapshot?.slice(0,12),when(r.createdAt)].filter(Boolean);
        return `<button type="button" class="pr-row" data-result="${esc(r.id)}">
            <span class="pr-row-main"><strong>${esc(r.title)}</strong><small>${esc(details.join(' · '))}</small></span>
            ${label(r)}${icon('chevron')}
        </button>`;
    }).join('') || `<p class="pr-empty">${esc(empty)}</p>`;
}

function feedback(r:PublishedResult) {
    return (r.feedback||[]).map(note=>{
        const f=r.files.find(file=>file.id===note.fileId);
        const point=f?esc(f.label||f.name)+(note.seconds==null?'':' · '+timecode(note.seconds)):'';
        const jump=f&&r.state!=='revoked'&&f.kind!=='source'&&f.kind!=='build';
        return `<article class="pr-note">
            <strong>${esc(note.author)}</strong> · ${esc(({comment:'Commented',approve:'Approved',changes_requested:'Requested changes'})[note.decision])}
            <small>${esc(when(note.createdAt))}</small>
            ${jump?`<button class="btn small" type="button" data-open-file="${esc(f.id)}" data-seconds="${esc(note.seconds||0)}">${point}</button>`:point}
            <p>${esc(note.body)}</p>
        </article>`;
    }).join('');
}
export function resultDetail(r:PublishedResult,owner:boolean) {
    const current=r.latest&&r.state!=='accepted'&&r.state!=='revoked';
    const facts=[r.engine,r.platform].filter(Boolean).join(' · ');
    const changeRows=(r.changes||[]).map(c=>`<li><strong>${esc(c.status)}</strong> <code>${esc(c.path)}</code> ${esc(c.summary)}</li>`).join('');
    return `<div class="pr-stack pr-detail">
        <div class="pr-line">${label(r)}<small>Revision ${esc(r.id.slice(-8))} · ${esc(when(r.createdAt))}</small></div>
        ${facts||r.snapshot?`<div class="pr-line muted">${esc(facts)}
            ${r.snapshot?`<details><summary>Snapshot ${esc(r.snapshot.slice(0,12))}</summary><code>${esc(r.snapshot)}</code></details>`:''}</div>`:''}
        ${r.acceptedAt?`<small>Accepted ${esc(when(r.acceptedAt))}</small>`:''}
        ${r.summary?`<p>${esc(r.summary)}</p>`:''}
        ${r.tests?`<div><h3>Test notes</h3><p>${esc(r.tests)}</p></div>`:''}
        ${changeRows?`<details class="pr-changes"><summary>Changed files (${r.changes!.length})</summary><ul>${changeRows}</ul></details>`:''}
        ${r.state==='revoked'?`<p>${r.expiredAt?'Files expired on '+esc(when(r.expiredAt))+'.':'Access to this revision was revoked.'}</p>`:`
            <section aria-label="Media preview" data-preview hidden></section>
            <div class="pr-files">${fileRows(r.files)||'<p class="pr-empty">No files are available to this account.</p>'}</div>
            <div class="button-group pr-review-actions">
                ${r.canReview!==false&&current?`<button type="button" class="btn primary" data-review="approve">Approve revision</button>
                <button type="button" class="btn" data-review="changes_requested">Request changes</button>`:''}
                ${r.canReview===false?'':'<button type="button" class="btn" data-review="comment">Comment</button>'}
                ${owner&&current&&r.state==='approved'&&playable(r)?'<button type="button" class="btn" data-result-action="accept">Accept build</button>':''}
                ${owner?'<button type="button" class="btn danger" data-result-action="revoke">Revoke access</button>':''}
            </div>`}
        ${r.feedback?.length?`<section><h3>Review history</h3>${feedback(r)}</section>`:''}
    </div>`;
}

export function untilClosed(d:Dialog) {
    const lifetime=new AbortController();
    d.el.addEventListener('close',()=>lifetime.abort(),{once:true});
    return lifetime.signal;
}

export function openRevision(projectId:string,data:Results,id:string,refresh:()=>void) {
    const r=data.results.find(x=>x.id===id);
    if(!r)return;
    const d=dialog(r.title,resultDetail(r,data.owner),{wide:true,projectId,subtitle:[r.key,r.issueTitle].filter(Boolean).join(' · ')});
    d.el.classList.add('pr-dialog');
    const signal=untilClosed(d);
    if(r.state==='revoked')return;
    const position=mountMedia(d.body,r.id,r.files,signal);
    const finish=(message:string)=>{
        if(signal.aborted)return;
        d.close();
        toast(message);
        refresh();
    };
    for(const button of d.body.querySelectorAll<HTMLButtonElement>('[data-review]')){
        button.onclick=()=>{
            const decision=button.dataset.review as Decision;
            const {file,seconds}=position();
            d.body.querySelector<HTMLMediaElement>('video,audio')?.pause();
            const fileLabel=file?`<label class="g-check"><input type="checkbox" name="pin" checked>Attach to ${esc(file.label||file.name)}${seconds==null?'':' at '+timecode(seconds)}</label>`:'';
            const approve=decision==='approve';
            formDialog(actions[decision],`${approve?'<p>Approve these files only. The issue stays open and the build is not released.</p>':''}
                ${field(approve?'Review note (optional)':'Feedback',`<textarea name="body" rows="4" maxlength="2000" ${approve?'':'required'}></textarea>`)}
                ${fileLabel}`,async form=>{
                    const body=value(form,'body');
                    if(!approve&&!body)throw new Error('Write your feedback before submitting.');
                    const pin=file&&new FormData(form).has('pin')?{fileId:file.id,seconds}:{};
                    await resultCall('review',{id:r.id,version:r.version,decision,body,...pin});
                    finish('Feedback saved for this revision.');
                },{projectId,subtitle:r.title+' · '+r.id.slice(-8),submit:decision==='comment'?'Post comment':actions[decision]});
        };
    }
    for(const button of d.body.querySelectorAll<HTMLButtonElement>('[data-result-action]')){
        button.onclick=async()=>{
            const op=button.dataset.resultAction!;
            const revoke=op==='revoke';
            if(!await confirmDialog(revoke?'Revoke file access?':'Accept this build?',
                revoke?'New access links will stop. Copies already downloaded remain available to their recipients.':
                    'Make this the accepted build for the project. This does not close the issue or deploy the game.',revoke?'Revoke access':'Accept build')||signal.aborted)return;
            button.disabled=true;
            try{
                await resultCall(op,{id:r.id,version:r.version});
                finish(revoke?'Access revoked.':'Build accepted.');
            }catch(e){if(!signal.aborted)toast(errorMessage(e),'error');}
            finally{button.disabled=false;}
        };
    }
}

const setupGuide=`<details class="pr-guide"><summary>Storage setup guide</summary>
    <ol>
        <li>Create a private R2 bucket for this project in your Cloudflare account. Leave public access off.</li>
        <li>Deploy <code>storage/gateway.mjs</code> from the Dayguild release as a dedicated Worker. Bind the bucket as <code>RESULTS</code> and keep request URL logging off.</li>
        <li>Generate a fresh key with <code>openssl rand -hex 32</code>. Set the Worker secret <code>RESULTS_SIGNING_KEY</code> and enter the same value below.</li>
        <li>For a custom Dayguild deployment set <code>DAYGUILD_ORIGIN</code> on the Worker to your public HTTPS origin.</li>
        <li>Save the Worker address and secret, then follow the publishing steps in Results.</li>
    </ol></details>`;
function storageSetup(project:Base,data:Results,refresh:()=>void) {
    const d=formDialog(data.configured?'Manage storage':'Connect storage',`
        <p>Use your own private Cloudflare R2 bucket and a dedicated Worker. Connect uploads files directly to your storage. Dayguild keeps review details and signs temporary links.</p>
        ${setupGuide}
        ${field('Worker address',input('endpoint',data.endpoint||'','url','required placeholder="https://review.example.workers.dev" autocomplete="off"'))}
        ${field('Worker signing secret','<input type="password" name="secret" required pattern="[0-9a-f]{64}" autocomplete="new-password" spellcheck="false">','Use the same 64 lowercase hex characters as your Worker. Never enter Cloudflare account credentials.')}
        ${data.configured?`<p>Connecting a different address hides files from the previous store. Changing the signing secret at the same address keeps the files available when both settings match.</p>
            <button type="button" class="btn danger" data-disconnect>Disconnect storage</button>`:''}`,
    async form=>{
        const endpoint=mediaURL(value(form,'endpoint'),true);
        await resultCall('configure',{projectId:project.id,version:data.version,endpoint,secret:value(form,'secret')});
        toast('Storage settings saved.');
        refresh();
    },{subtitle:project.name,projectId:project.id,submit:'Save storage'});
    const disconnect=d.body.querySelector<HTMLButtonElement>('[data-disconnect]');
    if(disconnect)disconnect.onclick=async()=>{
        if(!await confirmDialog('Disconnect storage?','Reviews lose file access until you reconnect this store. Files stay in your bucket.','Disconnect'))return;
        disconnect.disabled=true;
        try{
            await resultCall('configure',{projectId:project.id,version:data.version,endpoint:'',secret:''});
            d.close();
            refresh();
        }catch(e){toast(errorMessage(e),'error');}
        finally{disconnect.disabled=false;}
    };
}

function storageInfo(project:Base,data:Results) {
    if(!data.owner)return '';
    const endpoint=data.configured&&data.endpoint?mediaURL(data.endpoint,true):'';
    const command=endpoint&&/^[a-zA-Z0-9_-]+$/.test(project.id)?'dayguild execution publish '+project.id+' '+endpoint:'';
    return `<div class="pr-setup">
        <div class="pr-line"><strong>${data.configured?'Project storage':'Keep files in your own storage'}</strong>
        <button type="button" class="btn small" data-storage>${data.configured?'Manage storage':'Connect storage'}</button></div>
        ${command?`<details><summary>Set up publishing on the connected computer</summary>
            <p>Link a trusted source in Project workspaces. When Connect is idle, run this command on the owner’s paired computer to enable publishing for this project.</p>
            <code data-command>${esc(command)}</code><button class="btn small" type="button" data-copy-command>Copy command</button>
            <p>Connect uploads only exports named in the run’s manifest. For builds, append the absolute path to a trusted packager. See <code>docs/publisher.md</code> in the Dayguild release.</p>
            <p>Add <code>--source</code> only to publish source files and code diffs. Reviewers also need the source access option on their invitation.</p>
            <p>To stop publishing, run <code>dayguild execution unpublish ${esc(project.id)}</code>.</p>
            </details>`:'<p>Connect a private R2 bucket to share media and builds. Reviewers need only a browser.</p>'}
        <small>Project ID <code>${esc(project.id)}</code> <button class="btn ghost small" type="button" data-copy-project>Copy ID</button></small>
        <small>Mention <strong>@reviewers</strong> or <strong>@Full Name</strong> in an issue comment to alert reviewers.</small>
    </div>`;
}

export function openProjectResults(project:Base,issue?:WorkRecord) {
    const d=dialog('Results','',{wide:true,projectId:project.id,subtitle:issue?issue.key+' · '+issue.title:project.name});
    d.el.classList.add('pr-dialog');
    const signal=untilClosed(d);
    let tab='all';
    let data:Results|undefined;
    let latest=0;
    async function refresh(){
        const ticket=++latest;
        d.body.innerHTML='<p role="status">Loading results…</p>';
        try{
            const next=await listResults(project.id,signal,issue?.id);
            if(signal.aborted||ticket!==latest)return;
            data=next;
            draw();
        }catch(e){
            if(!signal.aborted&&ticket===latest)d.body.innerHTML=`<p role="alert">${esc(errorMessage(e))}</p><button class="btn" data-reload>Try again</button>`;
        }
    }
    function draw(){
        if(!data)return;
        const rows=tab==='builds'?buildRows(data.results):tab==='ready'?resultRows(data.results.filter(ready),'No results need review.'):resultRows(data.results,'No published results yet.');
        d.body.innerHTML=`<div class="pr-stack">${storageInfo(project,data)}
            <div class="pr-line"><nav class="pr-tabs" aria-label="Result views">
                ${[['all','History'],['ready','Ready for review'],['builds','Builds']].map(([key,title])=>
                `<button type="button" data-result-tab="${key}" aria-pressed="${tab===key}">${title}</button>`).join('')}
            </nav><button type="button" class="btn small" data-reload>Refresh</button></div>
            <div>${rows}</div></div>`;
    }
    d.body.addEventListener('click',event=>{
        const button=(event.target as Element).closest('button');
        if(!button)return;
        const {dataset}=button;
        if(button.hasAttribute('data-reload'))void refresh();
        if(button.hasAttribute('data-copy-command'))void copy($('[data-command]',d.body).textContent||'');
        if(button.hasAttribute('data-copy-project'))void copy(project.id);
        if(data&&button.hasAttribute('data-storage'))storageSetup(project,data,refresh);
        if(dataset.resultTab){tab=dataset.resultTab;draw();}
        if(data&&dataset.result)openRevision(project.id,data,dataset.result,refresh);
    },{signal});
    void refresh();
}
