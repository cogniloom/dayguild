import {request} from './api.js';
import {esc,icon} from './ui.js';

const labels={work:'Agent work',assignment:'Assignment',update:'Update',automation:'Automation'};
type ActivityEvent={
    id:string;at:string;kind:keyof typeof labels;actor:string;action:string;
    baseId?:string;project?:string;recordId?:string;key?:string;title?:string;
};
type Activity={at:string;events:ActivityEvent[];lastProgress?:string};
const validTime=(raw:string)=>typeof raw==='string'&&Number.isFinite(Date.parse(raw));
const initialRows=3;
const exactTime=new Intl.DateTimeFormat(undefined,{year:'numeric',month:'short',day:'numeric',
    hour:'numeric',minute:'2-digit',second:'2-digit',timeZoneName:'short'});

// Use the server clock. A newly assigned task or housekeeping event must
// never restart the age of the last substantive progress.
export function activityAge(at:string,now:string){
    const minutes=Math.floor((Date.parse(now)-Date.parse(at))/60000);
    if(minutes<1)return 'Just now';
    const [n,unit]=minutes<60?[minutes,'minute']:minutes<1440?[Math.floor(minutes/60),'hour']:[Math.floor(minutes/1440),'day'];
    return n+' '+unit+(n===1?'':'s')+' ago';
}

export function activitySnapshot(data:Activity){
    if(!validTime(data.at)||!Array.isArray(data.events)||data.lastProgress!=null&&!validTime(data.lastProgress))
        throw new Error('Invalid activity snapshot');
    const seen=new Set<string>();
    const events=data.events.slice().sort((a,b)=>Date.parse(b.at)-Date.parse(a.at)).filter(event=>{
        if(!event.id||!validTime(event.at)||!Object.hasOwn(labels,event.kind)||!event.actor||!event.action)
            throw new Error('Invalid activity event');
        if(seen.has(event.id))return false;
        seen.add(event.id);
        return true;
    });
    return {...data,events};
}

export function activityRow(e:ActivityEvent,now:string){
    const task=[e.key,e.title].filter(Boolean).join(' · ');
    const project=e.baseId?`<a href="#base/${encodeURIComponent(e.baseId)}">${esc(e.project||'Project')}</a>`:esc(e.project);
    const record=e.recordId?`<a href="#record/${encodeURIComponent(e.recordId)}">${esc(task||'Task')}</a>`:esc(task);
    return `<span class="oa-kind">${labels[e.kind]}</span>
        <div><strong>${esc(e.actor)}</strong> ${esc(e.action)}
            <div class="oa-links">${[project,record].filter(Boolean).join(' · ')}</div></div>
        <details><summary><time datetime="${esc(e.at)}" title="${esc(e.at)}">${activityAge(e.at,now)}</time></summary>
            <span data-exact>${esc(exactTime.format(new Date(e.at)))}</span></details>`;
}

export const activityFeed=`<section class="overview-activity" data-activity-feed data-state="loading" aria-label="Recent activity" aria-live="off">
    <header><div><h2>Recent activity</h2><span data-progress-age></span></div>
        <div><span data-activity-refreshed></span><button type="button" class="icon-btn" data-activity-refresh aria-label="Refresh recent activity">${icon('refresh')}</button></div></header>
    <p role="status" data-activity-status>Loading activity…</p>
    <ol></ol><button type="button" class="btn small" data-activity-more aria-expanded="false" hidden></button>
</section>`;

export function mountOverviewActivity(root:HTMLElement,signal:AbortSignal){
    const panel=root.querySelector<HTMLElement>('[data-activity-feed]')!;
    const progress=panel.querySelector<HTMLElement>('[data-progress-age]')!;
    const refreshed=panel.querySelector<HTMLElement>('[data-activity-refreshed]')!;
    const status=panel.querySelector<HTMLElement>('[data-activity-status]')!;
    const list=panel.querySelector('ol')!;
    const more=panel.querySelector<HTMLButtonElement>('[data-activity-more]')!;
    const refresh=panel.querySelector<HTMLButtonElement>('[data-activity-refresh]')!;
    let expanded=false,lastRead=0,timer:number,active:AbortController|undefined;
    let rows=new Map<string,{signature:string;el:HTMLLIElement}>();

    function showRows(){
        const n=list.children.length;
        more.hidden=n<=initialRows;
        more.textContent=more.hidden?'':expanded?'Show fewer':'Show '+(n-initialRows)+' more';
        more.setAttribute('aria-expanded',String(expanded));
        Array.from(list.children).forEach((el,i)=>(el as HTMLElement).hidden=!expanded&&i>=initialRows);
    }
    function display({events,at,lastProgress}:Activity){
        panel.dataset.state=events.length?'ready':'empty';
        status.textContent=events.length?'':'No recent activity in your visible projects.';
        refreshed.innerHTML=`Updated <time datetime="${esc(at)}" title="${esc(at)}">${esc(new Date(at).toLocaleTimeString())}</time>`;
        progress.innerHTML=lastProgress?`Last agent progress <time datetime="${esc(lastProgress)}" title="${esc(lastProgress)}">${activityAge(lastProgress,at).toLowerCase()}</time>`:'No agent progress recorded yet';
        // Keep focused links and expanded timestamps intact on idle polls.
        const next=new Map<string,{signature:string;el:HTMLLIElement}>();
        for(const e of events){
            const signature=JSON.stringify(e);
            let row=rows.get(e.id);
            if(row?.signature!==signature){
                const el=document.createElement('li');
                el.dataset.activityEvent=e.id;
                el.dataset.kind=e.kind;
                el.innerHTML=activityRow(e,at);
                row={signature,el};
            }else row.el.querySelector('time')!.textContent=activityAge(e.at,at);
            if(list.children[next.size]!==row.el)list.insertBefore(row.el,list.children[next.size]||null);
            next.set(e.id,row);
        }
        for(const [id,row] of rows)if(next.get(id)!==row)row.el.remove();
        rows=next;
        showRows();
    }
    function stop(){
        clearTimeout(timer);
        active?.abort();
        refresh.removeAttribute('aria-busy');
    }
    function unavailable(){
        // Do not retain potentially revoked rows or progress after a failed read.
        rows.clear();
        list.replaceChildren();
        more.hidden=true;
        progress.textContent='';
        panel.dataset.state=lastRead?'stale':'error';
        status.textContent=lastRead?'Activity is out of date. Retrying…':'Activity unavailable. Retrying…';
    }
    async function read(){
        stop();
        if(signal.aborted||document.hidden||!panel.isConnected)return;
        if(lastRead&&Date.now()-lastRead>=60000)unavailable();
        const controller=active=new AbortController();
        refresh.setAttribute('aria-busy','true');
        timer=window.setTimeout(()=>controller.abort(),12000);
        try{
            const result=await request<Activity>('/guild/activity','GET',undefined,controller.signal);
            if(controller.signal.aborted||!panel.isConnected)return;
            display(activitySnapshot(result));
            lastRead=Date.now();
        }catch{
            if(controller===active&&!signal.aborted&&!document.hidden)unavailable();
        }finally{
            if(controller===active&&!signal.aborted&&!document.hidden&&panel.isConnected){
                clearTimeout(timer);
                refresh.removeAttribute('aria-busy');
                timer=window.setTimeout(read,30000);
            }
        }
    }
    more.addEventListener('click',()=>{expanded=!expanded;showRows();},{signal});
    refresh.addEventListener('click',read,{signal});
    document.addEventListener('visibilitychange',read,{signal});
    window.addEventListener('online',read,{signal});
    window.addEventListener('offline',()=>{stop();unavailable();},{signal});
    signal.addEventListener('abort',stop,{once:true});
    void read();
}
