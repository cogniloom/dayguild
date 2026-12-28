import { request } from './api.js';
import type { Guild } from './guild-state.js';
import { activeBase, can, type Base, type UIContext } from './types.js';
import { $, copy, dialog, errorMessage, esc, icon, option } from './ui.js';

interface Source {id:string;label:string}
interface Host {
    installationId:string;
    platform:string;
    seen:number;
    isolation?:boolean;
    sources:Source[];
    bound:{projectId:string;kind:'local'|'managed'|'folder';sourceId?:string}[];
    links:{projectId:string;sourceId:string;isolated?:boolean}[];
}
interface Inventory {guildId:string;userId:string;hosts:Host[]}
interface Choice {host:Host;source:Source}
interface Change extends Choice {project:Base}

const online=(h:Host)=>h.seen>=Math.floor(Date.now()/1000)-90;
const system=(h:Host)=>({linux:'Linux',darwin:'macOS',windows:'Windows'}[h.platform.split('-')[0]]||h.platform||'Computer');
const device=(h:Host)=>[system(h),h.installationId.slice(0,8)].join(' · ');
const key=({host,source}:Choice)=>JSON.stringify([host.installationId,source.id]);
const name=(value:string)=>value.trim().toLowerCase().replace(/[-_ ]+/g,'');
const mode=(isolated?:boolean)=>isolated?'Private copy per issue':'One project folder';

// A suggestion must be one-to-one in both directions. Never turn a project
// title into a shell command or treat a matching name as a grant.
export function projectFolders(bases:Base[],hosts:Host[]) {
    const projects=bases.filter(p=>p.kind==='project'&&activeBase(p));
    const catalog=hosts.flatMap(host=>(host.sources||[]).map(source=>({host,source})));
    const choices=catalog.filter(({host,source})=>online(host)&&
        !host.links?.some(l=>l.sourceId===source.id)&&!host.bound?.some(b=>b.sourceId===source.id));
    const rows=projects.map(project=>{
        const linked=hosts.find(h=>h.links?.some(l=>l.projectId===project.id));
        const linkedFolder=linked?.links.find(l=>l.projectId===project.id);
        const sourceId=linkedFolder?.sourceId;
        const source=linked?.sources?.find(s=>s.id===sourceId);
        const binding=hosts.find(h=>h.bound?.some(b=>b.projectId===project.id&&b.kind!=='folder'));
        const host=linked||binding;
        const bound=host?.bound?.find(b=>b.projectId===project.id);
        const modeChanged=!!linked&&!!linkedFolder?.isolated!==!!linked.isolation;
        const ready=!!(linked&&online(linked)&&source&&!modeChanged&&bound?.kind==='managed'&&bound.sourceId===source.id);
        const status=ready?'Ready':host&&!online(host)?'Computer offline':modeChanged?'Mode changed':linked?
            (source?'Waiting for Connect':'Folder unavailable'):bound?.kind==='local'?'Linked locally':
            bound?.kind==='managed'?'Waiting for Connect':'Default folder';
        const label=source?.label||(linked?'Previously linked folder':bound?.kind==='local'?'Set on this computer':'');
        const matches=catalog.filter(c=>name(c.source.label.split('/').at(-1)!)===name(project.name));
        const suggestion=!host&&matches.length===1&&choices.includes(matches[0])&&
            projects.filter(p=>name(p.name)===name(project.name)).length===1?matches[0]:undefined;
        return {project,host,ready,status,label,suggestion,isolated:!!linkedFolder?.isolated,
            link:linked&&sourceId?{host:linked,source:{id:sourceId,label},project}:undefined};
    });
    return {rows,choices};
}

const setup=`<details class="source-setup">
    <summary>${icon('plus')}Add folders or change isolation</summary>
    <p>Wait for active work to finish. On the paired computer, use the latest <a href="#hosts">Dayguild Connect</a> with <a href="#codex">agent execution</a> enabled. Replace the example names before running a command.</p>
    <div><h3>Set up several GitHub repositories at once</h3><p>Git creates a separate private checkout for each repository. For private repositories, configure Git access first.</p>
        <code>dayguild execution sources OWNER/REPO OWNER/ANOTHER</code><button class="btn small" data-copy type="button">${icon('copy')}Copy</button></div>
    <div><h3>Use an existing folder</h3><p>Open a terminal inside a trusted project folder. Use a short label matching your project name.</p>
        <code>dayguild execution source LABEL .</code><button class="btn small" data-copy type="button">${icon('copy')}Copy</button></div>
    <div><h3>Work on separate issues in parallel</h3>
        <p>Optional for all project links on this pairing. Start with Git installed and a clean Git repository. Each issue gets its own copy, shared with Dawn, QA and handoffs. Changes stay there until you merge them.</p>
        <code>dayguild execution isolation on</code><button class="btn small" data-copy type="button">${icon('copy')}Copy</button>
        <p>Use one folder per project by default. After changing mode, existing links wait until you restore their mode or unlink and link again.</p>
        <code>dayguild execution isolation off</code><button class="btn small" data-copy type="button">${icon('copy')}Copy</button></div>
    <p>Only folder labels appear here. Keep secrets and unrelated files outside these folders. Return here to review the matches.</p>
</details>`;

export function folderConfirmation(changes:Change[],unlink:boolean) {
    return `<div class="source-confirm"><p>${unlink?
        'This removes the project link. Your files stay on the computer.':
        'On each listed computer, agents for the linked project can use the folder and Codex may edit files. Dawn can resume eligible tasks waiting on project files using your allowance.'}</p>
        <ul>${changes.map(c=>`<li><strong>${esc(c.project.name)}</strong><span>${esc(c.source.label)}</span>
        <small title="${esc(c.host.installationId)}">${esc(device(c.host))}${unlink?'':' · '+mode(c.host.isolation)}</small></li>`).join('')}</ul></div>`;
}

export function mountProjectWorkspaces(root:HTMLElement,ctx:UIContext,g:Guild,signal:AbortSignal) {
    const focus=location.hash.slice('#sources/'.length);
    root.innerHTML=`<section class="project-sources" aria-label="Project folders">
        <header><div><h2>Project folders</h2><p data-summary role="status">Checking your computers…</p></div>
        <div class="button-group"><button class="btn" type="button" data-refresh>${icon('refresh')}Refresh</button>
        <button class="btn primary" type="button" data-bulk hidden></button></div></header>
        <p data-result role="status" hidden></p><p role="alert" hidden></p>
        ${setup}
        <div data-projects></div>
        <footer><span>Ready means Connect has confirmed the folder for this project.</span>
        <a href="#attention${focus?'/'+encodeURIComponent(focus):''}">Back to issues ${icon('arrow')}</a></footer>
    </section>`;
    const panel=$('.project-sources',root);
    const list=$('[data-projects]',panel);
    const summary=$('[data-summary]',panel);
    const bulk=$<HTMLButtonElement>('[data-bulk]',panel);
    const refresh=$<HTMLButtonElement>('[data-refresh]',panel);
    const alert=$('[role=alert]',panel);
    const result=$('[data-result]',panel);
    const instructions=$<HTMLDetailsElement>('details',panel);
    let hosts:Host[]=[];
    let first=true,reading=false,saving=false,revision=0;
    let modal:ReturnType<typeof dialog>|undefined;
    const picked=new Map<string,string>();
    let selections=new Map<string,Change>(),links=new Map<string,Change>();
    let suggestions:Change[]=[];
    let previous='';
    function render() {
        const {rows,choices}=projectFolders(ctx.boot.bases,hosts);
        const count=rows.filter(r=>r.ready).length;
        const active=hosts.filter(online);
        const connected=active.length===1?device(active[0])+' online':active.length+' computers online';
        summary.textContent=`${count} of ${rows.length} ready · ${connected}`;
        if(first)instructions.open=!choices.length&&!rows.some(r=>r.link||r.host);
        first=false;
        suggestions=[];
        selections=new Map();
        links=new Map();
        rows.sort((a,b)=>Number(b.project.id===focus)-Number(a.project.id===focus)||
            Number(a.ready)-Number(b.ready)||a.project.name.localeCompare(b.project.name));
        const reserved=new Set(picked.values());
        const markup=rows.map(({project,host,status,label,suggestion,link,ready,isolated})=>{
            const id=project.id;
            const selected=picked.has(id)?choices.find(c=>key(c)===picked.get(id)):
                suggestion&&!reserved.has(key(suggestion))?suggestion:undefined;
            const writable=can(ctx,'bases.write',id);
            let action='';
            if(!writable)action='<span class="muted">Read only</span>';
            else if(link){
                links.set(id,link);
                action=`<button class="btn" type="button" data-unlink aria-label="Unlink folder from ${esc(project.name)}">Unlink</button>`;
            }else if(!host&&choices.length){
                if(selected){
                    const change={...selected,project};
                    selections.set(id,change);
                    if(selected===suggestion)suggestions.push(change);
                }
                action=`<select aria-label="Folder for ${esc(project.name)}"><option value="">Choose a folder</option>
                    ${choices.map(c=>option(key(c),active.length===1?c.source.label:c.source.label+' · '+device(c.host),selected&&key(selected))).join('')}</select>
                    <button class="btn" type="button" data-link ${selected?'':'disabled'} aria-label="Link folder to ${esc(project.name)}">${icon('link')}Link</button>`;
            }else if(!host)action='<button class="btn" type="button" data-add>Add folders</button>';
            const hint=status==='Mode changed'?`<p>Restore <code>dayguild execution isolation ${isolated?'on':'off'}</code> to keep using the same files, or unlink and link again to switch folders.</p>`:'';
            const selectedMode=!host&&selected&&writable?' · '+mode(selected.host.isolation):'';
            return `<article data-source-project="${esc(id)}" ${id===focus?'class="highlight"':''}>
                <div><h3>${esc(project.name)}</h3><small class="${ready?'ready':selected&&selected===suggestion?'match':''}">
                    ${ready?icon('checkCircle'):''}${selected&&selected===suggestion&&!host&&writable?'Name match':esc(status)}${selectedMode}</small></div>
                <div class="source-choice">${host?`<div><strong>${esc(label)}</strong><small>${esc(device(host))}${link?' · '+mode(isolated):''}</small>${hint}</div>`:''}${action}</div></article>`;
        }).join('')||'<p class="muted">No active projects to link.</p>';
        bulk.hidden=suggestions.length<2;
        bulk.textContent=`Link ${suggestions.length} matches`;
        if(markup!==previous){
            list.innerHTML=markup;
            previous=markup;
        }
    }

    function accept(data:Inventory){
        if(data.guildId!==g.id||data.userId!==g.userId){
            location.reload();
            throw new Error('Your workspace changed. Reload before continuing.');
        }
        hosts=data.hosts||[];
    }
    function warn(e:unknown) {
        alert.textContent=errorMessage(e);
        alert.hidden=false;
    }
    async function read() {
        if(signal.aborted||document.hidden||reading||saving||modal?.el.open)return;
        const ticket=revision;
        reading=refresh.disabled=true;
        try{
            const data=await request<Inventory>('/guild/workspaces','GET',undefined,signal);
            if(signal.aborted||ticket!==revision||modal?.el.open)return;
            accept(data);
            render();
            alert.hidden=true;
            list.inert=bulk.disabled=false;
        }catch(e){
            if(signal.aborted||ticket!==revision)return;
            warn(e);
            list.inert=bulk.disabled=true;
            summary.textContent='Folder status unavailable';
        }finally{
            reading=false;
            refresh.disabled=saving;
        }
    }

    async function apply(changes:Change[],unlink:boolean) {
        revision++;
        saving=refresh.disabled=list.inert=bulk.disabled=true;
        alert.hidden=true;
        let done=0;
        try{
            for(const {project,host,source} of changes){
                const data=await request<Inventory>('/guild/workspaces','POST',{
                    installationId:host.installationId,projectId:project.id,sourceId:unlink?'':source.id,
                    ...(unlink?{expectedSourceId:source.id}:{expectedIsolation:host.isolation})
                },signal);
                if(signal.aborted)return;
                accept(data);
                picked.delete(project.id);
                done++;
            }
        }catch(e){
            if(!signal.aborted)warn(e);
        }finally{
            if(!signal.aborted){
                result.hidden=false;
                result.textContent=unlink&&done?'Folder unlinked.':done===changes.length?
                    `${done} ${done===1?'link':'links'} saved.`:
                    `${done} of ${changes.length} changes confirmed. Check the current links before continuing.`;
                render();
                saving=refresh.disabled=false;
                list.inert=bulk.disabled=done!==changes.length;
                window.dispatchEvent(new CustomEvent('guild-refresh-activity'));
            }
        }
    }
    function review(changes:Change[],unlink=false){
        if(!changes.length||saving||modal?.el.open)return;
        const label=unlink?'Unlink folder':changes.length===1?'Link folder':`Link ${changes.length} folders`;
        const d=dialog(unlink?'Unlink this folder?':'Review folder access',folderConfirmation(changes,unlink),{
            footer:`<button class="btn" type="button" data-cancel>Cancel</button><button class="btn primary" type="button" data-confirm>${label}</button>`
        });
        modal=d;
        d.el.addEventListener('project-visibility',()=>d.close(),{once:true});
        $('[data-cancel]',d.footer).onclick=d.close;
        $('[data-confirm]',d.footer).onclick=()=>{d.close();void apply(changes,unlink);};
    }
    refresh.onclick=()=>void read();
    bulk.onclick=()=>review(suggestions);
    list.onchange=e=>{
        const select=e.target as HTMLSelectElement;
        const id=select.closest('article')?.dataset.sourceProject;
        if(!id)return;
        picked.set(id,select.value);
        render();
        Array.from(list.querySelectorAll('article')).find(a=>a.dataset.sourceProject===id)?.querySelector('select')?.focus({preventScroll:true});
    };
    panel.addEventListener('click',e=>{
        const btn=(e.target as Element).closest('button');
        if(!btn)return;
        const id=btn.closest('article')?.dataset.sourceProject||'';
        if(btn.hasAttribute('data-add')){
            instructions.open=true;
            $('summary',instructions).focus();
        }
        if(btn.hasAttribute('data-copy'))void copy(btn.previousElementSibling!.textContent!);
        if(btn.hasAttribute('data-link')&&selections.has(id))review([selections.get(id)!]);
        if(btn.hasAttribute('data-unlink')&&links.has(id))review([links.get(id)!],true);
    },{signal});
    window.addEventListener('guild-refresh-activity',()=>{
        if(!first&&!saving)render();
    },{signal});
    document.addEventListener('visibilitychange',read,{signal});
    const timer=window.setInterval(()=>void read(),8000);
    signal.addEventListener('abort',()=>{clearInterval(timer);modal?.close();},{once:true});
    void read();
}
