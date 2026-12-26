import { ApiError, command } from './api.js';
import type { UIContext } from './types.js';
import { activeBase, can } from './types.js';
import { $, esc, icon, button, option, empty, field, input, formDialog, dialog, confirmDialog, value, toast, errorMessage, dateLabel } from './ui.js';

export interface BackgroundJob {
    id: string; version: number; operation: string; state: string; runAt: string;
    attempts: number; maxAttempts: number; lastCode: string; createdAt: string;
    completedAt?: string; receiptId?: string; canRetry: boolean;
    history?: {state:string; at:string; attempt:number; code?:string}[];
}
interface JobPage { jobs: BackgroundJob[]; counts: Record<string,number>; nextCursor: string; supportedOperations: string[] }
const labels: Record<string,string> = {queued:'Scheduled',running:'Running',retry_wait:'Retry scheduled',succeeded:'Completed',dead_letter:'Needs attention',cancelled:'Cancelled'};
const names: Record<string,string> = {'records.save':'Save work item','records.archive':'Archive / restore item','comments.create':'Add comment','times.save':'Save time entry','documents.save':'Save document'};
const reasons: Record<string,string> = {
    account_changed:'The account or credentials changed. Review the current work and schedule a new change.',
    permission_denied:'Access was revoked. No changes were made. Review your permissions before scheduling again.',
    item_unavailable:'The original item is no longer available. No changes were made.',
    version_conflict:'The item changed after scheduling. Read its current version; this job will not overwrite it.',
    invalid_command:'The saved command is no longer valid or its encrypted payload is unavailable. Schedule a new change.',
    temporarily_unavailable:'A temporary failure prevented the commit. Automatic retries use bounded backoff.',
    lease_expired:'The worker lease expired. No uncommitted changes were kept.',
    worker_stopped:'The worker stopped before commit. This job is scheduled to resume.',
    backup_restored:'Cancelled during backup restoration. Review current work and schedule again explicitly.',
};
const active = (state:string) => ['queued','running','retry_wait'].includes(state);
const label = (state:string) => labels[state] || 'Unknown';
const number = (n:number) => Number.isSafeInteger(n) && n>=0 ? String(n) : 'Unavailable';

export function jobRunAt(local:string):string {
    if (!local) return '';
    if (!/^\d{4}-\d\d-\d\dT\d\d:\d\d$/.test(local)) throw new Error('Choose a valid local date and time.');
    const date=new Date(local);
    const pad=(v:number)=>String(v).padStart(2,'0');
    const roundtrip=`${date.getFullYear()}-${pad(date.getMonth()+1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
    if (!Number.isFinite(date.getTime()) || roundtrip!==local) throw new Error('This local time does not exist. Choose another time.');
    return date.toISOString();
}
export function renderJobRow(job:BackgroundJob):string {
    const state=Object.hasOwn(labels,job.state)?job.state:'unknown';
    const actions=`${button('Details','job-details','history')}${['queued','retry_wait'].includes(state)?button('Run now','job-now','play'):''}${job.canRetry?button('Retry','job-retry','history'):''}${active(state)||state==='dead_letter'?button('Cancel','job-cancel','stop'):''}`;
    return `<tr data-job-id="${esc(job.id)}"><td><strong>${esc(names[job.operation] || job.operation)}</strong><small class="receipt-code" title="${esc(job.id)}">${esc(job.id.slice(0,12))}</small></td><td><span class="job-state job-${state}">${icon(state==='succeeded'?'checkCircle':state==='dead_letter'?'alert':state==='running'?'play':'clock')}${label(state)}</span>${job.lastCode?`<small class="job-reason">${esc(reasons[job.lastCode]||'Open details to review the outcome.')}</small>`:''}</td><td><time datetime="${esc(job.completedAt || job.runAt)}">${esc(dateLabel(job.completedAt || job.runAt,{dateStyle:'medium',timeStyle:'short'}))}</time><small class="receipt-code">${job.completedAt?'Finished':'Next attempt'}</small></td><td>${number(job.attempts)} / ${number(job.maxAttempts)}</td><td><div class="job-actions">${actions}</div></td></tr>`;
}
export async function mountJobs(ctx:UIContext,root:HTMLElement,signal:AbortSignal):Promise<void> {
    const bases=ctx.boot.bases.filter(b=>activeBase(b)&&can(ctx,'records.write',b.id));
    let cursor='',state='',busy=false,paused=false,reloadRequested=false,page:JobPage;
    const previous:string[]=[];
    root.innerHTML=`<section class="operation-hero"><div class="operation-mark">${icon('clock')}</div><div><span class="operation-kicker">SCHEDULE · VERIFY · RECOVER</span><h2>Work continues on schedule.</h2><p>Queue local changes with current-permission checks, bounded retries and a durable outcome. Only your jobs are shown.</p></div></section>
    <div class="job-metrics" aria-label="Your job counts"></div>
    <div class="page-toolbar job-toolbar"><div><h3>Background jobs</h3><p class="muted">Refreshes every 5 seconds while this page is active.</p></div><div class="button-group"><label class="job-filter">Status <select aria-label="Filter jobs by status">${option('','All statuses')}${Object.entries(labels).map(([k,v])=>option(k,v)).join('')}</select></label>${button('Refresh','jobs-refresh','history')}${bases.length?button('Schedule task','jobs-schedule','plus','primary'):''}</div></div>
    <p class="job-load-error" role="status" hidden></p><div class="jobs-content"></div>
    <div class="operation-pagination"><span class="job-page-label muted"></span><div class="button-group">${button('Newer','jobs-newer','back')}${button('Older','jobs-older','arrow')}</div></div>
    <div class="hint-box operation-note">${icon('shield')}<span>Submitted content is encrypted and never shown in job history. Execution rechecks your account, token and permissions. Successful cancellation prevents the local change; completed work cannot be cancelled. External builds and email use separate delivery protocols.</span></div>`;
    const load=async()=>{
        if (signal.aborted) return;
        if (busy) {reloadRequested=true;return;}
        const requestedCursor=cursor,requestedState=state;
        busy=true;
        try {
            const result=await command<JobPage>('jobs.list',{cursor,state,limit:25},signal);
            if(signal.aborted||cursor!==requestedCursor||state!==requestedState)return;
            page=result;paused=false;
            $('.job-load-error',root).hidden=true;
            const c=page.counts;
            $('.job-metrics',root).innerHTML=[['Waiting',(c.queued||0)+(c.retry_wait||0),'clock'],['Running',c.running||0,'play'],['Completed',c.succeeded||0,'checkCircle'],['Needs attention',c.dead_letter||0,'alert']].map(([title,count,mark])=>`<div><span>${icon(String(mark))}${title}</span><strong>${number(Number(count))}</strong></div>`).join('');
            $('.jobs-content',root).innerHTML=page.jobs.length?`<div class="table-scroll job-table"><table class="run-table"><thead><tr><th>Change / job</th><th>Status</th><th>When</th><th>Attempts</th><th>Actions</th></tr></thead><tbody>${page.jobs.map(renderJobRow).join('')}</tbody></table></div>`:empty('No jobs in this view',state?'Choose another status or schedule work.':'Schedule a task now or for later. Its outcome will appear here.');
            $('.job-page-label',root).textContent=`${page.jobs.length} jobs on this page · ${previous.length?'Older jobs':'Newest first'}`;
            $<HTMLButtonElement>('[data-action="jobs-newer"]',root).disabled=!previous.length;
            $<HTMLButtonElement>('[data-action="jobs-older"]',root).disabled=!page.nextCursor;
        } catch(e) {
            if(!signal.aborted){paused=true;const notice=$('.job-load-error',root);notice.textContent=`Could not refresh: ${errorMessage(e)} Use Refresh to try again.`;notice.hidden=false;}
        } finally {busy=false;if(reloadRequested&&!signal.aborted){reloadRequested=false;void load();}}
    };
    await load();
    if(signal.aborted)return;
    const timer=window.setInterval(()=>{if(!paused&&!document.hidden&&!document.querySelector('dialog[open]')&&!root.querySelector('.jobs-content')?.contains(document.activeElement))void load();},5000);
    signal.addEventListener('abort',()=>clearInterval(timer),{once:true});
    $<HTMLSelectElement>('select[aria-label="Filter jobs by status"]',root).addEventListener('change',e=>{state=(e.target as HTMLSelectElement).value;cursor='';previous.length=0;void load();},{signal});
    root.addEventListener('click',event=>{
        const buttonEl=(event.target as Element).closest<HTMLButtonElement>('button');if(!buttonEl)return;
        const action=buttonEl.dataset.action;
        const run=async()=>{
            if(action==='jobs-refresh'){await load();return;}
            if(action==='jobs-newer'){if(previous.length){cursor=previous.pop()!;await load();}return;}
            if(action==='jobs-older'){if(page?.nextCursor){previous.push(cursor);cursor=page.nextCursor;await load();}return;}
            if(action==='jobs-schedule'){
                const requestId=crypto.randomUUID();let frozen='';
                const zone=Intl.DateTimeFormat().resolvedOptions().timeZone;
                const d=formDialog('Schedule a task',field('Project',`<select name="baseId" required>${bases.map(b=>option(b.id,b.name)).join('')}</select>`)+field('Task title',input('title','','text','required maxlength="500" placeholder="What needs to happen?"'))+field('Run at',input('runAt','','datetime-local'),`Optional. Empty means as soon as possible. Local timezone: ${zone}.`)+`<p class="job-time-preview muted" role="status">Run as soon as possible.</p><div class="hint-box">The task will be created in the selected project's first status. Your current permissions are checked again when it runs. Password or account changes invalidate pending jobs.</div>`,async form=>{
                    const b=bases.find(b=>b.id===value(form,'baseId'));if(!b)throw new Error('Select an available project.');
                    const args={requestId,operation:'records.save',runAt:jobRunAt(value(form,'runAt')),arguments:{baseId:b.id,title:value(form,'title').trim(),kind:b.types.find(t=>t==='task')||b.types[0],status:b.statuses[0]?.id,priority:'normal'}};
                    const body=JSON.stringify(args);
                    if(frozen && frozen!==body)throw new Error('The previous submission may have been accepted. Check Background jobs before changing this request. An unchanged retry is safe.');
                    frozen=body;
                    try{await command<BackgroundJob>('jobs.enqueue',args,signal);}catch(e){if(e instanceof ApiError&&e.status>=400&&e.status!==409)frozen='';throw e;}
                    cursor='';previous.length=0;state='';$<HTMLSelectElement>('select[aria-label="Filter jobs by status"]',root).value='';await load();toast('Task scheduled. Track its outcome in Background jobs.');
                },{submit:'Schedule task'});
                $<HTMLInputElement>('[name="runAt"]',d.el).addEventListener('input',e=>{
                    const text=(e.target as HTMLInputElement).value;
                    try{const utc=jobRunAt(text);$('.job-time-preview',d.el).textContent=utc?`Execution time: ${new Date(utc).toLocaleString(undefined,{dateStyle:'full',timeStyle:'long'})}`:'Run as soon as possible.';}catch(e){$('.job-time-preview',d.el).textContent=errorMessage(e);}
                });return;
            }
            const id=buttonEl.closest<HTMLElement>('[data-job-id]')?.dataset.jobId;
            const job=page?.jobs.find(j=>j.id===id);if(!job)return;
            if(action==='job-details'){
                const current=await command<BackgroundJob>('jobs.get',{id:job.id},signal);
                if(signal.aborted)return;
                dialog('Job details',`<p><strong>${esc(names[current.operation]||current.operation)}</strong> · ${esc(label(current.state))}</p><p class="receipt-code">${esc(current.id)}</p>${current.lastCode?`<p>${esc(reasons[current.lastCode]||'Unknown failure. Review before retrying.')}</p>`:''}<h3>Transition history</h3><ol class="job-history">${(current.history||[]).map(h=>`<li><strong>${esc(label(h.state))}</strong><span>${esc(dateLabel(h.at,{dateStyle:'medium',timeStyle:'medium'}))} · attempt ${number(h.attempt)}</span>${h.code?`<small>${esc(reasons[h.code]||'Outcome recorded.')}</small>`:''}</li>`).join('')}</ol>${current.receiptId?'<p>The committed change also has a durable receipt in <a href="#operations" data-job-history-link>Operation history</a>.</p>':''}`).el.querySelector('[data-job-history-link]')?.addEventListener('click',e=>(e.target as HTMLElement).closest<HTMLDialogElement>('dialog')?.close());return;
            }
            const op=({'job-now':'jobs.runNow','job-cancel':'jobs.cancel','job-retry':'jobs.retry'} as Record<string,string>)[action||''];if(!op)return;
            const confirmed=await confirmDialog(op==='jobs.cancel'?'Cancel this job?':op==='jobs.retry'?'Retry this job?':'Run this job now?',op==='jobs.cancel'?'A successful cancellation prevents this queued change. If it already committed, you will receive a conflict instead.':'The original command and item version are unchanged. Current authorization is checked again.',op==='jobs.cancel'?'Cancel job':op==='jobs.retry'?'Retry job':'Run now');
            if(!confirmed||signal.aborted)return;
            await command(op,{id:job.id,version:job.version},signal);await load();
        };
        if(buttonEl.disabled)return;buttonEl.disabled=true;
        void run().catch(e=>{if(!signal.aborted)toast(errorMessage(e),'error');}).finally(()=>{if(buttonEl.isConnected)buttonEl.disabled=action==='jobs-older'?!page?.nextCursor:action==='jobs-newer'?!previous.length:false;});
    },{signal});
}
