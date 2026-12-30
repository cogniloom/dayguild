import {request} from './api.js';
import {esc,icon,num,option} from './ui.js';
import {assignmentSummary,pickupWait,privateCheckStatus,runAgent,usageWait,type Guild} from './guild-state.js';
import type {UIContext} from './types.js';

type TaskCounts={created:number;worked:number;completed:number;asOf:string};
const windows=[5,15,30,60,180,360,1440];
export const validMinutes=(n:number)=>Number.isInteger(n)&&n>=1&&n<=1440;
const plural=(n:number,label:string)=>label+(n===1?'':'s');

export function liveWork(g:Guild){
    // The server checks the current lease and the worker's turn report.
    const runs=g.jobs.filter(j=>j.kind==='task'||j.kind==='chat');
    const active=runs.filter(j=>j.state==='running'&&j.working&&!j.question&&!pickupWait(j));
    const tasks=new Set(active.filter(j=>j.kind==='task'&&j.recordId).map(j=>j.recordId)).size;
    const queued=runs.filter(j=>j.state==='queued'&&!j.coordinationHeld).length;
    const waiting=runs.find(j=>j.state==='running'&&j.question);
    return {active,tasks,queued,waiting};
}

export function sessionLink(g:Guild){
    const n=liveWork(g).active.length;
    return `<a href="#dawn/activity" class="work-link" data-session-link data-busy="${n>0}" aria-label="${n} active Codex ${plural(n,'session')}. Show activity">
        ${icon('bolt')}<span data-session-count>${n}</span><span class="work-label">active</span></a>`;
}

export function updateWorkStatus(g?:Guild){
    const link=document.querySelector<HTMLElement>('[data-session-link]');
    if(link){
        const n=g?liveWork(g).active.length:undefined;
        const text=n===undefined?'—':String(n);
        const count=link.querySelector<HTMLElement>('[data-session-count]')!;
        if(count.textContent!==text)count.textContent=text;
        link.dataset.busy=String(!!n);
        const label=n===undefined?'Reconnecting to Codex activity':n+' active Codex '+plural(n,'session')+'. Show activity';
        link.setAttribute('aria-label',label);
        link.title=label;
    }
    const panel=document.querySelector('[data-work-activity]');
    if(panel)panel.dispatchEvent(new CustomEvent('work-status',{detail:g}));
}

export function nowMarkup(g:Guild,ctx:UIContext){
    const {active,tasks,queued,waiting}=liveWork(g);
    const n=active.length;
    const rows=active.map(j=>{
        const agent=runAgent(j,ctx.boot?.resources.find(r=>r.id===j.agentId)?.name||'Agent');
        const label=j.kind==='chat'?'Replying in chat':j.input;
        return `<a href="${j.kind==='chat'?'#dawn/chat':'#dawn/run/'+encodeURIComponent(j.id)}" data-active-run="${esc(j.id)}">
            <strong>${esc(agent)}</strong><span>${esc(label)}</span>${icon('arrow')}</a>`;
    });
    const current=g.jobs.find(j=>j.state==='running');
    const held=!current&&!queued&&g.jobs.find(j=>j.state==='queued'&&j.coordinationHeld);
    const summary=!current&&!g.jobs.some(j=>j.state==='queued')&&assignmentSummary(g);
    const checks=privateCheckStatus(g);
    let idle=checks||(g.attention?.length?'View stopped tasks and reviews':g.assignmentCounts?'No work queued':'No agents working right now');
    if(waiting)idle=waiting.pending?'Delivering your reply':'Waiting for your answer';
    else if(held)idle='A task needs a specialist';
    else if(!g.assistant.paired)idle='Connect Codex to start work';
    else if(!g.assistant.online)idle='Runner offline';
    else if(!g.assistant.connected)idle='Waiting for Codex sign-in';
    else if(current)idle=pickupWait(current)||'Waiting for the runner to confirm progress';
    else if(queued)idle=usageWait(g)||'Waiting for the runner to start';
    else if(g.assistant.background===false)idle='Background work is off in Codex settings';
    const target=waiting?(waiting.pending?'#dawn/run/':'#decisions/')+encodeURIComponent(waiting.id):held?'#dawn/run/'+encodeURIComponent(held.id):
        (!g.assistant.paired||!g.assistant.online||!g.assistant.connected)?'#codex':!current&&!queued&&g.assistant.background===false?'#codex/defaults':g.attention?.length&&!current&&!queued?'#attention':'';
    return `<div class="work-heading"><h2><i class="work-dot ${n?'on':''}"></i>Your Codex</h2>
            <span class="work-queue">${g.assistant.parallelism&&g.assistant.online?`Limit ${num(g.assistant.parallelism)} · `:''}${num(queued)} queued</span></div>
        <div class="work-numbers"><span><strong data-sessions>${n}</strong> active ${checks?'task or chat ':''}${plural(n,'session')}</span>
            <span><strong data-working-tasks>${tasks}</strong> ${plural(tasks,'task')} in progress</span></div>
        ${n?rows.join(''):target?`<a class="work-idle" href="${target}">${esc(idle)} ${icon('arrow')}</a>`:`<span class="work-idle">${esc(idle)}</span>`}
        ${summary?`<span class="work-idle">Current assignments · ${esc(summary)}</span>`:''}`;
}

export const activityPanel='<section class="work-activity" data-work-activity tabindex="-1" aria-label="Codex and task activity"></section>';

export function mountWorkActivity(root:HTMLElement,g:Guild,ctx:UIContext,signal:AbortSignal){
    const panel=root.querySelector<HTMLElement>('[data-work-activity]');
    if(!panel)return;
    const pref='dayguild.task-window.'+g.id+'.'+g.userId;
    let minutes=15;
    try{
        const saved=Number(localStorage.getItem(pref));
        if(validMinutes(saved))minutes=saved;
    }catch{/* Preferences are optional. */}
    const preset=windows.includes(minutes);
    const labels=['5 min','15 min','30 min','1 hour','3 hours','6 hours','24 hours'];
    panel.innerHTML=`<div class="work-now" data-work-now></div>
      <div class="work-recent">
        <div class="work-heading"><h2>Task activity</h2>
          <div class="work-filter"><select aria-label="Task activity window" data-work-window>
            ${windows.map((w,i)=>option(String(w),'Last '+labels[i],String(minutes))).join('')}
            ${option('custom','Custom',preset?'':'custom')}</select>
            <label ${preset?'hidden':''}><input aria-label="Last number of minutes" type="number" inputmode="numeric" min="1" max="1440" step="1" required value="${minutes}" data-work-minutes>min</label>
          </div>
        </div>
        <div class="work-totals">${[['created','Created'],['worked','Worked on'],['completed','Completed']].map(([key,title])=>
            `<span><strong data-metric="${key}">—</strong>${title}</span>`).join('')}</div>
        <small data-work-note></small>
      </div>`;
    const now=panel.querySelector<HTMLElement>('[data-work-now]')!;
    const select=panel.querySelector<HTMLSelectElement>('[data-work-window]')!;
    const input=panel.querySelector<HTMLInputElement>('[data-work-minutes]')!;
    const note=panel.querySelector<HTMLElement>('[data-work-note]')!;
    const keys=['created','worked','completed'] as const;
    let timer:number,requesting:AbortController|undefined;
    let previous='',states='',lastRead=0;
    const stop=()=>{clearTimeout(timer);requesting?.abort();};
    signal.addEventListener('abort',stop,{once:true});
    function setCounts(counts?:TaskCounts){
        for(const key of keys){
            const field=panel!.querySelector<HTMLElement>('[data-metric='+key+']')!;
            const value=counts?num(counts[key]):'—';
            if(field.textContent!==value)field.textContent=value;
        }
    }
    function schedule(delay:number){
        clearTimeout(timer);
        timer=window.setTimeout(read,delay);
    }
    async function read(){
        if(signal.aborted||document.hidden||!panel!.isConnected||!validMinutes(minutes))return;
        requesting?.abort();
        const controller=requesting=new AbortController();
        lastRead=Date.now();
        try{
            const data=await request<TaskCounts>('/guild/task-metrics?minutes='+minutes,'GET',undefined,controller.signal);
            if(controller.signal.aborted)return;
            if(!keys.every(k=>Number.isSafeInteger(data[k])&&data[k]>=0))throw new Error();
            setCounts(data);
            const hint='“Worked on” counts tasks your Codex handled. Other counts cover visible tasks.';
            if(note.textContent!==hint)note.textContent=hint;
            note.title='Updated '+new Date(data.asOf).toLocaleTimeString();
        }catch{
            if(controller.signal.aborted)return;
            setCounts();
            note.textContent='Task counts unavailable. Retrying…';
            note.removeAttribute('title');
        }finally{
            if(!controller.signal.aborted)schedule(15000);
        }
    }
    function changeWindow(){
        stop();
        minutes=select.value==='custom'?input.valueAsNumber:Number(select.value);
        setCounts();
        note.removeAttribute('title');
        if(!validMinutes(minutes)){
            note.textContent='Enter 1 to 1,440 whole minutes.';
            return;
        }
        try{localStorage.setItem(pref,String(minutes));}catch{/* Keep the in-page selection. */}
        note.textContent='Updating task counts…';
        schedule(select.value==='custom'?300:0);
    }
    select.addEventListener('change',()=>{
        const custom=select.value==='custom';
        input.parentElement!.hidden=!custom;
        if(custom){input.value=String(minutes);input.focus();input.select();}
        else changeWindow();
    });
    input.addEventListener('input',changeWindow);
    function refresh(current?:Guild){
        const markup=current?nowMarkup(current,ctx):'<h2>Your Codex</h2><span class="work-idle">Reconnecting to your runner…</span>';
        if(markup!==previous){now.innerHTML=markup;previous=markup;}
        if(!current)return;
        // A confirmed start changes the worked total without changing the
        // running count. Ignore heartbeats and changes in display order.
        const starts=current.jobs.filter(j=>j.kind==='task'&&j.state==='running'&&j.pickup?.turnStartedAt)
            .map(j=>j.pickup!.turnStartedAt).sort();
        const next=JSON.stringify([current.jobCounts?.task,starts]);
        if(states&&states!==next)schedule(Math.max(0,lastRead+1000-Date.now()));
        states=next;
    }
    panel.addEventListener('work-status',e=>refresh((e as CustomEvent<Guild>).detail));
    document.addEventListener('visibilitychange',()=>{
        if(document.hidden)stop();
        else void read();
    },{signal});
    refresh(g);
    void read();
}
