import { command } from './api.js';
import type { UIContext } from './types.js';
import { $, button, dateLabel, empty, errorMessage, esc, field, formDialog, icon, toast, value } from './ui.js';

interface Receipt {
    id: string;
    operation: string;
    completedAt: string;
    revision: number;
    resultAvailable: boolean;
    target?: { kind: string; id: string; baseId?: string };
}
interface ReceiptPage { receipts: Receipt[]; nextCursor: string; supportedOperations: string[] }
const names: Record<string,string> = {
    'bases.create': 'Workspace base created', 'bases.save': 'Base configuration saved',
    'records.save': 'Work item saved', 'records.batch': 'Bulk edit committed', 'records.archive': 'Archive state changed',
    'views.save': 'View saved', 'views.delete': 'View deleted', 'resources.save': 'Resource saved',
    'dependencies.save': 'Dependency saved', 'dependencies.delete': 'Dependency deleted',
    'times.save': 'Time entry saved', 'comments.create': 'Comment added', 'automations.save': 'Automation saved',
    'documents.save': 'Document saved', 'baselines.create': 'Baseline captured', 'pipelines.save': 'Pipeline saved',
    'pipelines.run': 'Pipeline queued', 'runs.approve': 'Deployment approved', 'runs.cancel': 'Cancellation requested',
};
function targetRoute(r: Receipt): string {
    const t=r.target;if(!t || !r.resultAvailable)return '';
    if(t.kind==='base')return '#base/'+encodeURIComponent(t.id);
    if(t.kind==='view')return '#base/'+encodeURIComponent(t.baseId || '')+'/'+encodeURIComponent(t.id);
    return ({resource:'#resources',time:'#time',document:'#documents',rule:'#automations',baseline:'#portfolio',pipeline:'#delivery',run:'#delivery'} as Record<string,string>)[t.kind] || '';
}
function row(r: Receipt): string {
    const route=targetRoute(r);
    const open=r.resultAvailable && r.target?.kind==='record'
        ? `<button class="btn small" data-request-record="${esc(r.target.id)}">${icon('external')}Open item</button>`
        : route ? `<a class="btn small" href="${esc(route)}">${icon('external')}Open current view</a>` : '';
    return `<tr data-receipt="${esc(r.id)}"><td><strong>${esc(names[r.operation] || r.operation)}</strong><small class="receipt-code">${esc(r.operation)}</small></td><td><span class="run-status passed">${icon('checkCircle')}Committed</span></td><td><time datetime="${esc(r.completedAt)}">${esc(dateLabel(r.completedAt,{dateStyle:'medium',timeStyle:'short'}))}</time><small class="receipt-code" title="Receipt ID">${esc(r.id)}</small></td><td>${r.resultAvailable ? open || '<span class="muted">No object to open</span>' : '<span class="receipt-restricted">Restricted or removed</span>'}</td></tr>`;
}
export async function mountOperations(ctx: UIContext,root: HTMLElement,signal: AbortSignal):Promise<void>{
    let cursor='';const previous:string[]=[];let page:ReceiptPage;
    const load=async()=>{
        page=await command<ReceiptPage>('requests.list',{cursor,limit:25},signal);
        if(signal.aborted)return;
        root.innerHTML=`<section class="operation-hero"><div class="operation-mark">${icon('checkCircle')}</div><div><span class="operation-kicker">DURABLE CHANGE TRACKING</span><h2>Know what was saved.</h2><p>Each supported change commits together with its receipt. Retries reuse the same request; they do not repeat the change.</p></div></section>
        <div class="operation-summary"><div><strong>${page.receipts.length}</strong><span>Receipts on this page</span></div><div><strong>${page.supportedOperations.length}</strong><span>Tracked command types</span></div><div><strong>Only yours</strong><span>${esc(ctx.boot.user.name)} · this workspace</span></div></div>
        <div class="page-toolbar operation-toolbar"><div><h3>Confirmed operations</h3><p class="muted">Newest first. Current permissions apply when opening results.</p></div><div class="button-group">${button('Check request','check-request','search')}${button('Refresh','refresh-operations','history')}</div></div>
        <div class="operation-table" aria-live="polite">${page.receipts.length?`<div class="table-scroll"><table class="run-table"><thead><tr><th>Change</th><th>Outcome</th><th>Confirmed at / receipt</th><th>Current result</th></tr></thead><tbody>${page.receipts.map(row).join('')}</tbody></table></div>`:empty('No tracked changes yet','Save a work item, add a comment or configure a base. Its receipt will appear here.')}</div>
        <div class="operation-pagination"><span class="muted">${previous.length?'Older receipts':'Latest receipts'} · up to 25 per page</span><div class="button-group">${button('Newer','receipts-newer','back',previous.length?'':'disabled')}${button('Older','receipts-older','arrow',page.nextCursor?'':'disabled')}</div></div>
        <div class="hint-box operation-note">${icon('shield')}<span>Receipts contain no submitted text or passwords. A replay returns current permitted values—not a copy of a past private response. Identity, GitHub and schedule commands retain their separate protocols.</span></div>`;
        ($('[data-action="receipts-newer"]',root) as HTMLButtonElement).disabled=previous.length===0;
        ($('[data-action="receipts-older"]',root) as HTMLButtonElement).disabled=!page.nextCursor;
    };
    await load();
    root.addEventListener('click',event=>{
        const el=(event.target as Element).closest<HTMLElement>('button');if(!el)return;
        const run=async()=>{
            if(el.dataset.requestRecord){await ctx.openRecord(el.dataset.requestRecord);return;}
            switch(el.dataset.action){
            case 'refresh-operations':await ctx.refresh(true);break;
            case 'receipts-older':if(page.nextCursor){previous.push(cursor);cursor=page.nextCursor;await load();}break;
            case 'receipts-newer':if(previous.length){cursor=previous.pop()!;await load();}break;
            case 'check-request':
                formDialog('Check a request',field('Request ID','<input name="requestId" required minlength="16" maxlength="128" autocomplete="off" placeholder="Paste the request ID from an interrupted change">','No receipt yet does not prove that an in-flight request will not commit. Reuse its original ID when retrying.'),async form=>{
                    const receipt=await command<Receipt>('requests.get',{requestId:value(form,'requestId')},signal);
                    toast(`${names[receipt.operation] || receipt.operation}: committed ${dateLabel(receipt.completedAt,{dateStyle:'medium',timeStyle:'short'})}.`);
                    cursor='';previous.length=0;await load();
                },{submit:'Check receipt'});break;
            }
        };
        void run().catch(e=>{if(!signal.aborted)toast(errorMessage(e),'error');});
    },{signal});
}
