import {decisionExplanation} from './member-guidance.js';
import {command,request} from './api.js';
import {answerUpdate,eligible,pendingDecisions,readDecision} from './decisions.js';
import {decisionEvidence} from './decision-evidence.js';
import {portrait} from './dawn.js';
import {esc,icon,initials,errorMessage} from './ui.js';
import {recommendedChoice,runAgent,type Decision,type Guild,type Run} from './guild-state.js';
import type {ComputedRecord,UIContext} from './types.js';

type Option={label:string;description?:string;value:string};
type Entry=Decision & {live?:Run;record?:ComputedRecord};
type Draft={choice?:number;note:string};
type Receipt={jobId:string;state:string;waitingForBackground?:boolean};
type HireAction='approve'|'decline';
export const liveQuestions=(g:Guild)=>(g.jobs||[]).filter(j=>j.state==='running'&&j.interactive&&j.question?.questions.length&&j.turnRef&&!j.pending);
const account=(g:Guild)=>g.id+'/'+g.userId;
let legacy:{owner:string;ids:Set<string>;revision:number}|undefined;
export async function syncDecisionCount(g:Guild,ctx:UIContext,signal:AbortSignal){
    if(legacy?.owner===account(g)&&legacy.revision===ctx.boot.revision)return;
    const records=ctx.boot.bases.some(b=>!b.paused&&b.types?.includes('decision'))?await pendingDecisions(signal):[];
    if(!signal.aborted)rememberRecords(g,ctx,records);
}
export function rememberRecords(g:Guild,ctx:UIContext,records:ComputedRecord[]){
    legacy={owner:account(g),revision:ctx.boot.revision,ids:new Set(records.filter(r=>eligible(ctx,r)&&readDecision(r)?.answer==='').map(r=>r.id))};
    updateDecisionBadges(g);
}
export function decisionCount(g:Guild){
    return (g.decisions||[]).filter(d=>!d.followup).length+liveQuestions(g).filter(j=>!j.followup).length+
        (legacy?.owner===account(g)?legacy.ids.size:0);
}
export function updateDecisionBadges(g:Guild,n=decisionCount(g)){
    for(const attr of ['data-decision-count','data-decision-mobile','data-decision-total']){
        const node=document.querySelector<HTMLElement>('['+attr+']');
        if(node){node.hidden=!n;node.textContent=String(n);}
    }
    const call=document.querySelector<HTMLElement>('[data-decision-call]');
    if(call)call.hidden=!n;
}

export function forgetDecision(g:Guild,id:string){
    if(legacy?.owner===account(g))legacy.ids.delete(id);
    updateDecisionBadges(g);
}
function recordEntries(ctx:UIContext,records:ComputedRecord[],g:Guild):Entry[]{
    const entries:Entry[]=[];
    for(const record of records){
        const q=readDecision(record);
        if(!q||record.archived||!q.answer&&!eligible(ctx,record))continue;
        // Never repeat a decision already being handled by a running agent.
        if(!q.answer&&g.decisions?.some(d=>d.recordId===record.id))continue;
        const run=q.answer?g.jobs.find(j=>j.recordId===record.id&&j.agentId==='dawn'):undefined;
        entries.push({followupId:run?.id,followupState:run?.waitingForBackground?'waiting_for_background':run?.state,id:'record-'+record.id,version:record.version,recordVersion:record.version,recordId:record.id,
            projectId:record.baseId,projectName:ctx.boot.bases.find(b=>b.id===record.baseId)?.name||'',
            agentId:'dawn',agentName:'Dawn',key:record.key,title:record.title||record.key,question:record.title||record.key,at:record.updatedAt,
            ...q,record,answeredAt:q.answer?record.updatedAt:undefined});
    }
    return entries;
}
function liveEntries(ctx:UIContext,g:Guild):Entry[]{
    return liveQuestions(g).map(j=>{
        const q=j.question!.questions[0];
        const chat=j.kind==='chat';
        const [key,...title]=j.input.split(' · ');
        return {id:j.id,version:0,recordId:j.recordId,recordVersion:0,key:chat?'':key,title:j.input,projectId:j.projectId||'',
            projectName:chat?'Chat':title.join(' · '),agentId:j.agentId,
            agentName:runAgent(j,ctx.boot.resources.find(r=>r.id===j.agentId)?.name||'Agent'),
            at:j.updatedAt||j.at,question:q.question,context:chat?j.input:q.header,choices:[],live:j,followup:j.followup};
    });
}

// A run may ask several different questions. Scope both the selection and
// any draft to the exact question, never to its position in the queue.
const draftKey=(d:Entry)=>JSON.stringify([d.id,d.version,d.recordVersion,d.live?.turnRef,d.live?.question,d.hire,d.recommendation,d.suggestedReply]);
export function nextDecisionKey(order:string[],answered:string,available:Set<string>){
    const index=order.indexOf(answered);
    if(index<0)return '';
    for(let offset=1;offset<order.length;offset++){
        const key=order[(index+offset)%order.length];
        if(key!==answered&&available.has(key))return key;
    }
    return '';
}
export function choicesFor(d:Entry,index=0):Option[]{
    if(d.hire)return [];
    if(d.live)return (d.live.question!.questions[index]?.options||[]).map(o=>({...o,value:o.label}));
    return (d.choices||[]).map(value=>{
        const split=value.match(/^(.{2,85}?)\s+[—–]\s+(.+)$/u);
        return {label:split?split[1]:value,description:split?.[2],value};
    });
}
export function proposedAnswer(d:Entry) {
    if(d.live||d.hire||d.record||d.answer)return '';
    const reply=d.suggestedReply?.trim()||'';
    return [...reply].length<=480?reply:'';
}

export function composeAnswer(d:Entry,drafts:Draft[]){
    if(d.hire)throw new Error('Review the proposed agent and choose Approve & assign or Decline.');
    return (d.live?.question?.questions||[null]).map((_,i)=>{
        const draft=drafts[i];
        const chosen=draft?.choice===undefined?'':choicesFor(d,i)[draft.choice]?.value;
        // A different choice replaces the proposed reply, including edits.
        const text=[chosen,chosen&&proposedAnswer(d)?'':draft?.note.trim()].filter(Boolean).join('\n\n');
        if(!text)throw new Error(drafts.length>1?'Answer each question before sending.':'Choose an option or write a reply first.');
        if(new TextEncoder().encode(text).length>(d.live?2048:4096))throw new Error('Please shorten your reply before sending.');
        return text;
    });
}
export function approvalCard(a:NonNullable<NonNullable<Run['question']>['approval']>){
    return `<section class="di-part">
        <h2 tabindex="-1">Allow this command once?</h2>
        <p class="di-help">Codex requires your approval. Check the full command and folder before allowing it to run with additional access.</p>
        <strong>Command</strong><pre dir="ltr" style="white-space:pre-wrap;overflow-wrap:anywhere">${esc(a.command)}</pre>
        <strong>Working folder</strong><pre dir="ltr" style="white-space:pre-wrap;overflow-wrap:anywhere">${esc(a.cwd)}</pre>
        ${a.environmentId?`<p>Environment · ${esc(a.environmentId)}</p>`:''}
        ${a.reason?`<p class="di-context">Reason from Codex · ${esc(a.reason)}</p>`:''}
        <p class="di-help">Only this request is covered. If the run expires, nothing is approved.</p>
        <div class="di-options">
          <button type="button" class="di-option" data-choice="0"><span>${icon('circle')}</span><strong>Decline</strong>${icon('arrow')}</button>
          <button type="button" class="di-option" data-choice="1"><span>${icon('checkCircle')}</span><strong>Approve once</strong>${icon('arrow')}</button>
        </div><p class="di-error" role="alert"></p></section>`;
}
export function hireCard(d:Entry,background:boolean,delegated=false){
    if(!d.hire||d.answer)return '';
    const {name,role,reason}=d.hire;
    return `<section class="di-part di-hire">
        <h2 tabindex="-1">Hire a virtual specialist?</h2>
        <p class="di-context"><strong>${esc(name)}</strong> · ${esc(role)}</p>
        ${d.title?`<p class="di-context">Task · ${esc(d.title)}</p>`:''}
        <p class="di-context">${esc(reason)}</p>
        <p class="di-help">${delegated?'Dawn could not hire automatically for this task. ':''}Approval creates one shared virtual agent and assigns this task to them. ${background?'Work can start using your connected account under your background settings.':'Work will wait until you enable background work.'} Declining leaves the task paused.</p>
        <div class="di-options">
          <button type="button" class="btn primary" data-hire="approve">Approve &amp; assign</button>
          <button type="button" class="btn" data-hire="decline">Decline</button>
        </div>
        <p class="di-error" role="alert"></p>
    </section>`;
}

// Only send the versioned proposal reference and the member's explicit action.
// The server owns the proposed profile and rechecks the task before assignment.
export async function respondToHire(d:Entry,action:HireAction){
    if(!d.hire||d.answer||d.live||d.record||(action!=='approve'&&action!=='decline'))throw new Error('Review the current hiring proposal.');
    const {id,version,recordVersion}=d;
    const result=await request<{jobId:string;state:'declined'|'handed_off';resourceId?:string}>('/guild/hire','POST',{id,version,recordVersion,action});
    if(result.state!==(action==='approve'?'handed_off':'declined'))throw new Error('Check the latest hiring decision before trying again.');
    return {...result,answer:result.state==='handed_off'?'Approved and assigned':'Declined'};
}

function stamp(at:string){
    const mins=Math.floor((Date.now()-Date.parse(at))/60000);
    if(!Number.isFinite(mins))return '';
    if(mins<1)return 'Just now';
    if(mins<60)return mins+'m ago';
    if(mins<1440)return Math.floor(mins/60)+'h ago';
    if(mins<10080)return Math.floor(mins/1440)+'d ago';
    return new Date(at).toLocaleDateString(undefined,{month:'short',day:'numeric'});
}
function face(d:Entry){
    const tone=Array.from(d.agentName).reduce((a,c)=>a+c.charCodeAt(0),0)%5;
    return d.agentId==='dawn'||d.live?.autonomyRole==='dawn'?portrait('welcome'):`<span aria-hidden="true" class="di-avatar tone-${tone}">${esc(initials(d.agentName))}</span>`;
}
const join=(...parts:string[])=>parts.filter(Boolean).join(' · ');
const nextState:Record<string,string>={awaiting_runner:'Waiting for runner confirmation',unconfirmed:'Delivery unconfirmed. Check the original run.',waiting_for_background:'Waiting for background access',queued:'Queued',running:'Running',review:'Ready for review',blocked:'Blocked',done:'Done',failed:'Failed',uncertain:'Outcome unknown',cancelled:'Cancelled',answered:'Answered',handed_off:'Handed off'};

export function mountDecisionInbox(root:HTMLElement,ctx:UIContext,initial:Guild,records:ComputedRecord[],signal:AbortSignal){
    let g=initial, tab='pending', sending=false, listOpen=false, selection='', lastRender='', previousRows='-', generation=0;
    let active:Entry|undefined, completed:Entry|undefined, items:Entry[]=[];
    let lastTap:{key:string;time:number;x:number;y:number}|undefined;
    const requested=decodeURIComponent(location.hash.slice('#decisions/'.length));
    const drafts=new Map<string,Draft[]>();
    const sent=new Map<string,Entry>();
    const getDrafts=(d:Entry)=>{
        const key=draftKey(d);
        if(!drafts.has(key))drafts.set(key,Array.from({length:d.live?.question?.questions.length||1},()=>({note:proposedAnswer(d)})));
        return drafts.get(key)!;
    };
    root.innerHTML=`<section class="di" aria-label="Decisions">
        <aside class="di-queue" aria-label="Decision list">
          <div class="di-controls"><div class="di-tabs">
            <button type="button" data-tab="pending">Pending <span data-count></span></button>
            <button type="button" data-tab="followups">Follow-ups</button>
            <button type="button" data-tab="answered">Answered</button></div>
          <label class="di-search">${icon('search')}<input type="search" autocomplete="off" placeholder="Search questions" aria-label="Search questions"></label></div>
          <div class="di-list"></div></aside>
        <section class="di-detail" aria-label="Selected decision">
          <div class="di-message" role="status"></div>
          <p data-stale-runs role="alert" hidden>Live updates are interrupted. Trying to reconnect…</p>
          <div class="di-content"></div>
        </section></section>`;
    const box=root.querySelector<HTMLElement>('.di')!;
    const list=box.querySelector<HTMLElement>('.di-list')!;
    const pane=box.querySelector<HTMLElement>('.di-content')!;
    const search=box.querySelector<HTMLInputElement>('.di-search input')!;
    const message=box.querySelector<HTMLElement>('.di-message')!;
    const details=box.querySelector<HTMLElement>('.di-detail')!;
    function collect(){
        // A receipt can outlive its run in this tab. The project still governs
        // its visibility, including during a remote pause and inbox refresh.
        const paused=new Set(ctx.boot.bases.filter(b=>b.paused).map(b=>b.id));
        if(completed&&paused.has(completed.projectId)){
            completed=undefined;
            message.textContent='';
        }
        const legacyItems=recordEntries(ctx,records,g);
        const live=liveEntries(ctx,g);
        const old=[...(g.answeredDecisions||[]),...legacyItems.filter(x=>x.answer)].filter(d=>!paused.has(d.projectId));
        for(const [key,d] of sent){
            if(paused.has(d.projectId)||old.some(o=>o.id===d.id))sent.delete(key);
            else old.push(d);
        }
        const blocked=[...legacyItems.filter(x=>!x.answer),...(g.decisions||[])];
        blocked.sort((a,b)=>Number(!!b.choices?.length)-Number(!!a.choices?.length)||b.at.localeCompare(a.at));
        const open=[...live,...blocked].filter(d=>!paused.has(d.projectId)&&!sent.has(draftKey(d)));
        old.sort((a,b)=>(b.answeredAt||'').localeCompare(a.answeredAt||''));
        return {pending:open.filter(d=>!d.followup),followups:open.filter(d=>d.followup),old};
    }
    const back=`<button type="button" class="di-back" data-list>${icon('back')}All questions</button>`;
    function render(reveal=false,advanceFrom?:string[]){
        if(signal.aborted||sending)return;
        const {pending,followups,old}=collect();
        const answered=tab==='answered', followup=tab==='followups';
        const query=search.value.trim().toLocaleLowerCase();
        items=(answered?old:followup?followups:pending).filter(d=>!query||[d.question,d.context,d.agentName,d.projectName,d.title,d.key,d.answer,d.hire?.name,d.hire?.role,d.hire?.reason,...(d.choices||[])].join(' ').toLocaleLowerCase().includes(query));
        if(advanceFrom){
            selection=nextDecisionKey(advanceFrom,selection,new Set(items.map(draftKey)));
            if(selection)completed=undefined;
        }
        const index=items.findIndex(d=>draftKey(d)===selection);
        active=items[index];
        if(!active)selection='';
        if(completed){
            // A live answer receives a separate history ID after delivery.
            const receipt=completed;
            const current=old.find(o=>o.answer===receipt.answer&&(o.id===receipt.id||
                receipt.live&&o.followupId===receipt.id&&o.question===receipt.question));
            if(current)completed={...receipt,followupState:current.followupState,followupId:current.followupId};
        }
        box.classList.toggle('listing',listOpen||!active&&!completed);
        box.querySelector('[data-count]')!.textContent=String(pending.length);
        updateDecisionBadges(g,pending.length);
        for(const el of box.querySelectorAll<HTMLElement>('[data-tab]'))el.setAttribute('aria-pressed',String(el.dataset.tab===tab));
        const rows=items.map(d=>`<button type="button" class="di-row" data-item="${esc(d.id)}" aria-current="${d===active}">
                ${face(d)}<span class="di-row-copy"><span><b>${esc(d.agentName)}</b> · ${esc(stamp(d.answeredAt||d.at))}</span>
                <strong>${esc(d.question)}</strong><small>${d.live?.question?.approval?'<b>Codex approval · </b>':d.hire?'<b>Virtual hire · </b>':d.live&&!answered?'<b>Live · </b>':!answered&&!d.choices?.length?'<b>Input needed · </b>':''}${esc(join(d.projectName,d.key))}</small></span></button>`).join('');
        const listContent=rows||`<p class="di-none">${query?'No matching questions.':answered?'Your recent replies will appear here.':followup?'No follow-ups.':'You’re all caught up.'}</p>`;
        if(previousRows!==listContent){
            previousRows=listContent;
            list.innerHTML=listContent;
        }
        if(reveal){
            const row=list.querySelector<HTMLElement>('[aria-current=true]');
            if(row){const offset=row.getBoundingClientRect().top-list.getBoundingClientRect().top;
            if(offset<0||offset+row.offsetHeight>list.clientHeight)list.scrollTop+=offset;}
        }
        const d=completed||active;
        const focused=document.activeElement;
        const cursor=d&&focused instanceof HTMLTextAreaElement&&pane.contains(focused)&&pane.dataset.current===draftKey(d)?
            {key:focused.dataset.note,start:focused.selectionStart,end:focused.selectionEnd,scroll:details.scrollTop}:null;
        const signature=d?JSON.stringify([draftKey(d),d.answer,d.followupId,d.followupState,g.assistant.background,g.assistant.delegated,tab,completed?null:items.length,index,d.question,d.context]):JSON.stringify([tab,query,items.length]);
        if(lastRender===signature)return;
        lastRender=signature;
        pane.dataset.current=d?draftKey(d):'';
        if(!d){
            if(items.length){
                pane.innerHTML=`<div class="di-empty">${portrait('question')}
                  <h2>${answered?'Choose a reply':followup?'Review a follow-up':'Choose a question'}</h2>
                  <p>${answered?'Select an answer to see the follow-up.':followup?'These questions concern tasks you’ve already answered.':'Select a question from the list when you’re ready.'}</p></div>`;
                return;
            }
            pane.innerHTML=back+`<div class="di-empty">${portrait(query?'question':'celebrate')}
                <h2>${query?'No matching decisions':answered?'No replies yet':followup?'No follow-ups':'You’re all caught up'}</h2>
                <p>${query?'Try a different task or agent.':answered?'Your recent answers and follow-up status will appear here.':followup?'Further questions on answered tasks will appear here.':'New questions from your agents will appear here.'}</p>
                ${query?'<button type="button" class="btn" data-clear>Clear search</button>':'<a class="btn" href="#dawn">Open Dawn</a>'}</div>`;
            return;
        }
        const source=`${esc(d.projectName)}${d.key&&d.projectName?' · ':''}${d.recordId?`<a href="#record/${encodeURIComponent(d.recordId)}" target="_blank" rel="noopener">${esc(d.key||'Open task')}</a>`:''}`;
        const controls=completed?'':`<div class="di-paging"><span>${index+1} of ${items.length}</span>
          <button type="button" data-move="-1" aria-label="Previous decision" ${index?'':'disabled'}>${icon('chevron')}</button>
          <button type="button" data-move="1" aria-label="Next decision" ${index+1<items.length?'':'disabled'}>${icon('chevron')}</button></div>`;
        const explanation=decisionExplanation(d.context);
        const evidence=d.record&&d.context!==d.question?decisionEvidence(ctx,d.record,explanation):undefined;
        const context=d.context&&d.context!==d.question?`<p class="di-context">${evidence?.html??esc(explanation)}</p>`:'';
        const detail=d.detail&&d.detail!==d.context&&!d.live?`<details class="di-source"><summary>Original agent message</summary><p>${esc(d.detail)}</p></details>`:'';
        const delivery=d.followupState==='declined'?'No agent created':d.followupState?nextState[d.followupState]||d.followupState:d.record?'Saved on task':'Reply saved';
        const heading=`<div class="di-top">${back}<div class="di-by">${face(d)}<div><strong>${esc(d.agentName)}</strong><span>${source}</span></div></div>${controls}</div>`;
        if(answered||completed){
            pane.innerHTML=heading+`<h2 tabindex="-1">${esc(d.question)}</h2>${context}${detail}
            <article class="di-reply"><strong>${icon('checkCircle')} ${d.record?'Reply on shared task':'Your reply'}</strong><p>${esc(d.answer)}</p>
            <small>${esc(d.answeredAt?new Date(d.answeredAt).toLocaleString():'')}</small></article>
            <div class="di-after">${esc(delivery)}
            ${d.followupId&&g.jobs.some(j=>j.id===d.followupId)?`<a href="#dawn/run/${encodeURIComponent(d.followupId)}">View run in Dawn ${icon('arrow')}</a>`:''}</div>`;
        }else if(d.live?.question?.approval){
            pane.innerHTML=heading+approvalCard(d.live.question.approval);
        }else if(d.hire){
            pane.innerHTML=heading+hireCard(d,g.assistant.background,g.assistant.delegated);
        }else{
            const edits=getDrafts(d);
            const multi=edits.length>1;
            const form=edits.map((edit,i)=>{
                const part=d.live?.question?.questions[i];
                const opts=choicesFor(d,i),title=part?.question||d.question;
                const proposal=proposedAnswer(d);
                const recommendation=!d.live&&!d.record&&d.recommendation?.trim();
                const suggested=recommendation||proposal;
                const choices=opts.map((opt,n)=>`<button type="button" data-choice="${n}" data-part="${i}" class="di-option" ${recommendedChoice(opt.label,n)?'data-recommended':''} ${multi?`aria-pressed="${edit.choice===n}"`:''}>
                    <span class="di-letter" aria-hidden="true">${opts.length>26?n+1:String.fromCharCode(65+n)}</span>
                    <span><strong>${esc(opt.label)}</strong>${opt.description?`<small>${esc(opt.description)}</small>`:''}</span>
                    ${icon(multi?edit.choice===n?'checkCircle':'circle':'arrow')}</button>`).join('');
                return `<section class="di-part"><h2 tabindex="-1">${esc(title)}</h2>
                  ${i===0?context:part?.header?`<p class="di-context">${esc(decisionExplanation(part.header))}</p>`:''}
                  ${suggested?`<div class="dg-recommendation">
                    <strong>Dawn recommends</strong>${recommendation?`<p>${esc(recommendation)}</p>`:''}
                    ${proposal?`<label>Suggested reply<textarea data-note="0" rows="2" maxlength="4096" required>${esc(edit.note)}</textarea></label>
                        <small>Send this reply to ${esc(d.agentName)} as written or edit it first.</small>
                        <button class="btn primary" type="submit">Send reply</button>`:''}</div>`:''}
                  ${!multi&&opts.length?`<p class="di-help">${proposal?'Choose an option to send it instead of the reply above.':'Choose to send now, or add a note below first.'}</p>`:''}
                  ${d.record?`<p class="di-help">Your reply will be saved on the shared task and assigned to Dawn.</p>`:''}
                  ${choices?`<div class="di-options">${choices}</div>`:''}
                  ${proposal?'':`<div class="di-write"><label>${icon('edit')}
                    <textarea data-note="${i}" rows="1" maxlength="${d.live?2048:4096}" aria-label="Note or custom reply${multi?' '+(i+1):''}" placeholder="${opts.length?'Add a note or write your own reply…':'Write your reply…'}">${esc(edit.note)}</textarea></label>
                    ${multi?'':'<button class="btn" type="submit">'+icon('arrow')+'Send custom reply</button>'}</div>`}</section>`;
            }).join('');
            const guidance=proposedAnswer(d)?'Track the follow-up in Answered.':multi?'Choose an option or type an answer for each question. Tap a selected option to clear it.':
                'Your answer goes to '+d.agentName+'. You can track the follow-up in Answered.';
            pane.innerHTML=heading+`<form>${form}
                ${multi?'<button class="btn primary" type="submit">Send answers</button>':''}
                <p class="di-error" role="alert"></p>
                <div class="di-foot">${icon('info')}<span>${esc(guidance)} ${!g.assistant.background&&!d.live?'Work will wait for background access. ':''}Keep secrets out of replies.</span></div>${detail}</form>`;
        }
        evidence?.bind(pane,signal);
        details.scrollTop=0;
        pane.querySelectorAll('textarea').forEach(adjust);
        if(cursor){
            const field=pane.querySelector<HTMLTextAreaElement>('[data-note="'+cursor.key+'"]');
            field?.focus({preventScroll:true});
            field?.setSelectionRange(cursor.start,cursor.end);
            details.scrollTop=cursor.scroll;
        }
    }
    function adjust(area:HTMLTextAreaElement){
        area.style.height='auto';
        area.style.height=Math.min(180,area.scrollHeight)+'px';
    }
    function select(d:Entry|undefined){
        if(!d)return;
        selection=draftKey(d);completed=undefined;listOpen=false;message.textContent='';details.scrollTop=0;
        render(true);
        pane.querySelector<HTMLElement>('h2')?.focus({preventScroll:true});
    }
    async function send(choice?:number|HireAction){
        const d=active;
        if(!d||sending||tab==='answered'||!!d.hire!==(typeof choice==='string'))return;
        const error=pane.querySelector<HTMLElement>('.di-error')!;
        const fields=box.querySelectorAll<HTMLButtonElement|HTMLTextAreaElement|HTMLInputElement>('button:enabled,textarea,input');
        try {
            // Only advance through questions already visible in this tab and search.
            // A refresh during submission can remove or replace a question.
            const order=items.map(draftKey);
            sending=true;
            fields.forEach(el=>el.disabled=true);
            box.setAttribute('aria-busy','true');
            error.textContent='';
            let receipt:Receipt|undefined;
            let answers:string[];
            let refreshFailed=false;
            if(typeof choice==='string'){
                const hire=await respondToHire(d,choice);
                receipt=hire;
                answers=[hire.answer];
                if(hire.state==='handed_off'&&!signal.aborted){
                    // Refresh shared resources without remounting this inbox or losing drafts.
                    try{await ctx.refreshNavigation?.();}catch{refreshFailed=true;}
                }
            }else{
                const edits=getDrafts(d);
                answers=composeAnswer(d,edits.map(e=>edits.length===1?{...e,choice}:e));
                if(d.live){
                    const {turnRef,id,question}=d.live;
                    await request('/guild/live','POST',{id,turnRef,kind:question?.approval?'approval':'decision',requestId:question!.requestId,
                        answers:Object.fromEntries(question!.questions.map((q,i)=>[q.id,[answers[i]]]))});
                }else if(d.record){
                    const saved=await command<ComputedRecord>('records.save',answerUpdate(d.record,answers[0]));
                    Object.assign(d.record,saved);
                }else{
                    receipt=await request<Receipt>('/guild/decision','POST',{id:d.id,version:d.version,recordVersion:d.recordVersion,answer:answers[0]});
                }
            }
            if(signal.aborted)return;
            drafts.delete(draftKey(d));
            const joinAnswers=(parts:string[])=>parts.length>1?parts.map((v,i)=>(i+1)+'. '+v).join('\n'):parts[0];
            completed={...d,question:d.live?joinAnswers(d.live.question!.questions.map(q=>q.question)):d.question,
                context:d.live?.kind==='task'?joinAnswers(d.live.question!.questions.map(q=>q.header)):d.context,
                answer:d.record?readDecision(d.record)?.answer:joinAnswers(answers),answeredAt:new Date().toISOString(),followupId:receipt?.jobId||d.live?.id,
                followupState:d.live?'awaiting_runner':receipt?.waitingForBackground?'waiting_for_background':receipt?.state};
            if(!d.record)sent.set(draftKey(d),completed);
            if(d.record){
                generation++;
                records=records.map(record=>record.id===d.record!.id?d.record!:record);
                rememberRecords(g,ctx,records);
            }
            message.textContent=d.live?.question?.approval?'Decision queued for Codex.':d.hire?answers[0]+(refreshFailed?'. Refresh to see the new agent.':'.'):
                receipt?.waitingForBackground?'Answer saved. Waiting for background access.':
                d.live?'Reply queued for '+d.agentName+'.':d.record?'Answer saved and assigned to Dawn.':'Answer saved for '+d.agentName+'.';
            sending=false;
            render(true,order);
            pane.querySelector<HTMLElement>('h2')?.focus({preventScroll:true});
            window.dispatchEvent(new Event('guild-refresh-activity'));
        }catch(e){
            if(!signal.aborted){
                error.textContent=errorMessage(e);
                if(choice===undefined&&!getDrafts(d)[0]?.note.trim())pane.querySelector('textarea')?.focus();
            }
        }finally{
            sending=false;
            fields.forEach(el=>el.disabled=false);
            box.removeAttribute('aria-busy');
        }
    }
    box.addEventListener('input',e=>{
        const el=e.target as HTMLInputElement|HTMLTextAreaElement;
        if(el===search){selection='';render();list.scrollTop=0;return;}
        if(active&&el instanceof HTMLTextAreaElement){getDrafts(active)[Number(el.dataset.note)].note=el.value;adjust(el);}
    },{signal});
    box.addEventListener('click',e=>{
        const btn=(e.target as Element).closest('button');
        if(!btn||sending)return;
        const data=btn.dataset;
        const instant=data.choice!==undefined||data.hire!==undefined||!!btn.closest('.dg-recommendation');
        if(active&&e.detail>0&&(instant||btn.type==='submit')){
            // Touch browsers can restart the click count when a card is replaced.
            const repeat=lastTap&&lastTap.key!==selection&&e.timeStamp-lastTap.time<300&&
                Math.hypot(e.clientX-lastTap.x,e.clientY-lastTap.y)<10;
            if(repeat||e.detail>1&&instant){e.preventDefault();return;}
            lastTap={key:selection,time:e.timeStamp,x:e.clientX,y:e.clientY};
        }
        if(data.tab){listOpen=true;tab=data.tab;completed=undefined;selection='';search.value='';message.textContent='';render();list.scrollTop=0;}
        else if(data.item)select(items.find(d=>d.id===data.item));
        else if('list' in data){listOpen=true;render(true);}
        else if('clear' in data){search.value='';render();}
        else if(data.move&&active)select(items[items.indexOf(active)+Number(data.move)]);
        else if(data.hire==='approve'||data.hire==='decline')void send(data.hire);
        else if(data.choice!==undefined&&active){
            const edits=getDrafts(active);
            if(edits.length===1){void send(Number(data.choice));return;}
            const edit=edits[Number(data.part)],n=Number(data.choice);
            edit.choice=edit.choice===n?undefined:n;
            for(const sibling of btn.closest('.di-options')!.querySelectorAll('button')){
                const selected=Number(sibling.dataset.choice)===edit.choice;
                sibling.setAttribute('aria-pressed',String(selected));
                sibling.querySelector('svg')!.outerHTML=icon(selected?'checkCircle':'circle');
            }
        }
    },{signal});
    box.addEventListener('keydown',e=>{
        if(e.key!=='Enter'||!(e.ctrlKey||e.metaKey)||e.isComposing||e.repeat||e.altKey||e.shiftKey||sending)return;
        if(!active||active.hire||active.live||!(e.target instanceof HTMLTextAreaElement))return;
        e.preventDefault();
        e.target.form?.requestSubmit();
    },{signal});
    box.addEventListener('submit',e=>{e.preventDefault();void send();},{signal});
    window.addEventListener('decision-records-changed',async()=>{
        const ticket=++generation;
        render();
        try{
            const rows=await pendingDecisions(signal,true);
            if(!signal.aborted&&ticket===generation){records=rows;rememberRecords(g,ctx,rows);render();}
        }catch(e){if(!signal.aborted)message.textContent=errorMessage(e);}
    },{signal});
    const {pending,followups,old}=collect();
    // Choose a default only on entry. Refreshes can update the list but
    // cannot open a newly arrived question or replace one that went stale.
    const first=requested?[...pending,...followups,...old].find(d=>d.id===requested):pending[0];
    if(first){
        tab=first.answer?'answered':first.followup?'followups':'pending';
        selection=draftKey(first);
    }else if(requested)message.textContent='That question is no longer available.';
    render(true);
    return (updated:Guild)=>{
        if(account(updated)!==account(g)||signal.aborted)return;
        g=updated;
        // A live request can be answered several times on one run. Its server
        // receipt has a different ID from the next question on that run.
        for(const [key,d] of sent){
            if(d.live&&!liveQuestions(g).some(j=>j.id===d.id&&j.question?.requestId===d.live?.question?.requestId))sent.delete(key);
            else if(!d.live&&!g.decisions?.some(p=>p.id===d.id))sent.delete(key);
        }
        render();
    };
}
