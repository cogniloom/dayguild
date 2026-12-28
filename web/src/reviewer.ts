import { ApiError, request } from './api.js';
import type { Guild } from './guild-state.js';
import { $, confirmDialog, dialog, errorMessage, esc, field, formDialog, icon, input, option, toast, value } from './ui.js';
import { buildRows, listResults, openRevision, ready, resultCall, resultRows, untilClosed, when, type Results } from './project-results.js';

interface Issue {
    id:string; key:string; title:string; status:string; description:string; updatedAt:string; latestMentionAt?:string;
    comments:{author:string; body:string; createdAt:string}[];
}
interface Issues {issues:Issue[]}
const tabs={issues:'Issues',ready:'Ready for review',builds:'Builds'};
type Tab=keyof typeof tabs;

export function issueRows(issues:Issue[],results:Results|undefined,search:string,mentions:ReadonlySet<string>=new Set()){
    const waiting=new Set(results?.results.filter(ready).map(r=>r.recordId));
    const query=search.trim().toLowerCase();
    return issues.filter(i=>[i.key,i.title,i.status].join(' ').toLowerCase().includes(query)).map(i=>
        `<button type="button" class="pr-row" data-issue="${esc(i.id)}">
            <span class="pr-key">${esc(i.key)}</span>
            <span class="pr-row-main"><strong>${esc(i.title||'Untitled issue')}</strong><small>${results?.preference==='all'&&mentions.has(i.id)?'<b data-mention>New mention</b> · ':''}${esc(when(i.updatedAt))}</small></span>
            <span class="pr-status">${waiting.has(i.id)?'<span class="pr-state" data-state="ready">Ready for review</span>':esc(i.status)}</span>${icon('chevron')}
        </button>`).join('') || `<p class="pr-empty">${query?'No issues match this search.':'No issues yet. Use New issue to file the first one.'}</p>`;
}

function issueDialog(projectId:string,id:string,refresh:()=>void,onRead:(issue:Issue)=>void){
    const d=dialog('Issue','',{wide:true,projectId});
    d.el.classList.add('pr-dialog');
    const signal=untilClosed(d);
    let version=0;
    async function load(){
        const ticket=++version;
        d.body.innerHTML='<p role="status">Loading issue…</p>';
        try{
            const [detail,results]=await Promise.all([
                request<Issues>('/guild/reviewer/issues?recordId='+encodeURIComponent(id),'GET',undefined,signal),
                listResults(projectId,signal,id).catch(()=>undefined),
            ]);
            if(signal.aborted||version!==ticket)return;
            const issue=detail.issues.find(i=>i.id===id);
            if(!issue)throw new Error('This issue is no longer available.');
            onRead(issue);
            $('h2',d.el).textContent=issue.key+' · '+(issue.title||'Untitled issue');
            d.body.innerHTML=`<article class="pr-stack pr-detail">
                <div class="pr-line"><strong>${esc(issue.status)}</strong><small>Updated ${esc(when(issue.updatedAt))}</small></div>
                <p>${esc(issue.description)}</p>
                <section><h3>Results</h3>${results?resultRows(results.results,'No media or builds have been shared yet.'):'<p class="muted">Results unavailable.</p>'}</section>
                <section><div class="pr-line"><h3>Comments</h3><button type="button" class="btn small" data-add-comment>Add comment</button></div>
                ${(issue.comments||[]).map(c=>`<article class="pr-note"><strong>${esc(c.author)}</strong> <small>${esc(when(c.createdAt))}</small><p>${esc(c.body)}</p></article>`).join('')}</section>
            </article>`;
            $('[data-add-comment]',d.body).onclick=()=>formDialog('Add a comment',field('Comment','<textarea name="body" rows="5" maxlength="10000" required></textarea>'),async form=>{
                const body=value(form,'body');
                if(!body)throw new Error('Enter a comment.');
                await request('/guild/reviewer/comment','POST',{recordId:id,body});
                if(!signal.aborted){toast('Comment posted.');void load();}
            },{projectId,subtitle:issue.key,submit:'Post comment'});
            for(const button of d.body.querySelectorAll<HTMLButtonElement>('[data-result]')){
                button.onclick=()=>results&&openRevision(projectId,results,button.dataset.result!,()=>{refresh();void load();});
            }
        } catch(e){
            if(signal.aborted||version!==ticket)return;
            d.body.innerHTML=`<p role="alert">${esc(errorMessage(e))}</p><button class="btn" type="button" data-retry>Try again</button>`;
            $('[data-retry]',d.body).onclick=load;
        }
    }
    void load();
}

// Remember only timestamps and IDs, scoped to this membership. A privacy
// mode that disables storage still gets deduplication while the page is open.
function reviewerAlerts(g:Guild) {
    const prefix='dayguild.review.'+[g.id,g.userId,g.reviewerProjectId].join('.')+'.';
    const fallback=new Map<string,string>();
    function read(key:string){
        try{return localStorage.getItem(prefix+key)??fallback.get(key);}
        catch{return fallback.get(key);}
    }
    function remember(key:string,stamp:string){
        fallback.set(key,stamp);
        try{localStorage.setItem(prefix+key,stamp);}catch{ /* Storage disabled. */ }
    }
    return {
        unread:(i:Issue)=>!!i.latestMentionAt&&read('mention.'+i.id)!==i.latestMentionAt,
        seen:(i:Issue)=>{if(i.latestMentionAt)remember('mention.'+i.id,i.latestMentionAt);},
        dailyDigest:()=>{
            const today=new Date().toDateString();
            if(read('digest')===today)return false;
            remember('digest',today);
            return true;
        }
    };
}

export function mountReviewer(root:HTMLElement,g:Guild,signal:AbortSignal,signOut:()=>Promise<void>){
    const projectId=g.reviewerProjectId!;
    const alerts=reviewerAlerts(g);
    const guilds=g.guilds||[];
    let paused=g.reviewerPaused;
    let issues:Issue[]=[], results:Results|undefined;
    let tab:Tab='issues', ticket=0;
    let deepLink=location.hash.match(/^#record\/([a-zA-Z0-9_-]+)$/)?.[1];
    let search='';
    const title=g.reviewerProjectName||'Project';
    document.title=title+' · Dayguild';
    root.innerHTML=`<main class="pr-reviewer" data-reviewer>
        <div class="pr-shell">
            <header><div class="pr-brand"><img src="/assets/dayguild-mark.svg" width="30" height="30" alt="">Dayguild</div>
                <div class="button-group">
                ${guilds.length>1?`<select aria-label="Switch Guild" data-switch>${guilds.map(v=>option(v.id,v.name,g.id)).join('')}</select>`:''}
                <button type="button" class="btn ghost" data-sign-out>${icon('logout')}Sign out</button></div>
            </header>
            <div class="pr-heading"><h1>${esc(title)}</h1>
                <button class="btn primary" type="button" data-new-issue ${paused?'hidden':''}>${icon('plus')}New issue</button>
            </div>
            <div data-review-content></div>
        </div></main>`;
    const content=$('[data-review-content]',root);
    const newIssue=$('[data-new-issue]',root);

    function show(tabName:Tab){
        tab=tabName;
        newIssue.hidden=!!paused;
        if(paused){
            content.innerHTML='<p class="pr-empty">This project is currently unavailable. Check back after the owner resumes it.</p>';
            return;
        }
        const count=results?.results.filter(ready).length||0;
        content.innerHTML=`
            <nav class="pr-tabs" aria-label="Project">
                ${(Object.keys(tabs) as Tab[]).map(k=>`<button type="button" data-tab="${k}" aria-pressed="${tab===k}">
                    ${tabs[k]}${k==='ready'&&count&&results?.preference==='all'?`<span>${count}</span>`:''}</button>`).join('')}
            </nav>
            <div class="pr-line pr-toolbar">
                ${tab==='issues'?`<label class="pr-search">${icon('search')}<input type="search" aria-label="Search issues" placeholder="Search issues" value="${esc(search)}"></label>`:
                    `<strong>${tab==='ready'?'Latest revisions awaiting feedback':'Verified builds'}</strong>`}
                <button type="button" class="btn small" data-refresh>Refresh</button>
            </div>
            <div class="pr-list" data-list></div>
            ${results?`<label class="pr-pref">${icon('bell')}In-app review alerts
                <select data-pref>${[['all','Reviews and mentions'],['digest','Daily summary'],['mute','Muted']].map(([key,text])=>option(key,text,results?.preference)).join('')}</select>
            </label>`:''}`;
        renderRows();
        const filter=content.querySelector<HTMLInputElement>('[type=search]');
        if(filter)filter.oninput=()=>{search=filter.value;renderRows();};
        const pref=content.querySelector<HTMLSelectElement>('[data-pref]');
        if(pref)pref.onchange=async()=>{
            const preference=pref.value;
            pref.disabled=true;
            try {
                await resultCall('preferences',{projectId,preference});
                if(!signal.aborted){toast('Review alerts updated.');void refresh();}
            } catch(e){
                pref.value=results?.preference||'all';
                if(!signal.aborted)toast(errorMessage(e),'error');
            } finally {pref.disabled=false;}
        };
    }
    function renderRows(){
        const list=$('[data-list]',content);
        const mentions=results?.preference==='mute'?[]:issues.filter(alerts.unread);
        if(tab==='issues')list.innerHTML=issueRows(issues,results,search,new Set(mentions.map(i=>i.id)));
        else if(!results)list.innerHTML='<p class="pr-empty">Results are unavailable. Refresh to try again.</p>';
        else if(tab==='ready'){
            const rows=results.results.filter(ready);
            list.innerHTML=resultRows(rows,'No results need review.');
            if(results.preference==='digest'&&mentions.length)list.innerHTML+='<h3>New mentions</h3>'+issueRows(mentions,results,'');
        }else list.innerHTML=buildRows(results.results);
    }
    function openIssue(id:string){
        issueDialog(projectId,id,()=>void refresh(),issue=>{
            alerts.seen(issue);
            if(tab==='issues'&&content.querySelector('[data-list]'))renderRows();
        });
    }
    function clear(){
        for(const d of document.querySelectorAll<HTMLDialogElement>('#dialogs dialog[open]'))d.close();
        issues=[];results=undefined;
        content.replaceChildren();
    }
    async function refresh(poll=false,manual=false){
        const current=++ticket;
        try{
            if(poll||paused){
                const fresh=await request<Guild>('/guild/me','GET',undefined,signal);
                if(signal.aborted||current!==ticket)return;
                if(fresh.id!==g.id||fresh.userId!==g.userId||fresh.reviewerProjectId!==projectId||
                    fresh.sourceAccess!==g.sourceAccess||fresh.reviewerProjectName!==g.reviewerProjectName){
                    clear();
                    location.reload();
                    return;
                }
                paused=fresh.reviewerPaused;
            }
            if(paused){clear();show('issues');return;}
            const [records,response]=await Promise.all([
                request<Issues>('/guild/reviewer/issues','GET',undefined,signal),
                listResults(projectId,signal).catch(()=>undefined)
            ]);
            if(signal.aborted||current!==ticket)return;
            if(poll&&response?.preference==='all'&&results){
                const seen=new Set(results.results.map(r=>r.id));
                const count=response.results.filter(r=>ready(r)&&!seen.has(r.id)).length;
                if(count)toast(`${count} new ${count===1?'result':'results'} ready for review.`,'info');
                const previous=new Map(issues.map(i=>[i.id,i.latestMentionAt]));
                const mentions=(records.issues||[]).filter(i=>alerts.unread(i)&&previous.get(i.id)!==i.latestMentionAt);
                if(mentions.length)toast(mentions.length===1?'New mention in '+mentions[0].key+'.':`New mentions in ${mentions.length} issues.`,'info');
            }
            if(response?.preference==='digest'){
                const count=response.results.filter(ready).length;
                const mentioned=(records.issues||[]).filter(alerts.unread).length;
                if((count||mentioned)&&alerts.dailyDigest()){
                    toast(`Today’s summary · ${count} ready for review · ${mentioned} issues with new mentions.`,'info');
                }
            }
            if(poll&&JSON.stringify(issues)===JSON.stringify(records.issues)&&JSON.stringify(results)===JSON.stringify(response))return;
            issues=records.issues||[];results=response;
            const typing=content.querySelector<HTMLInputElement>('[type=search]:focus');
            show(tab);
            if(typing)content.querySelector<HTMLInputElement>('[type=search]')?.focus({preventScroll:true});
            if(deepLink){
                openIssue(deepLink);
                deepLink=undefined;
                history.replaceState(null,'','/');
            }
        }catch(e){
            if(signal.aborted||current!==ticket)return;
            if(e instanceof ApiError&&(e.status===403||e.status===404)){
                clear();
                newIssue.hidden=true;
            }else if(poll&&content.querySelector('[data-list]')){
                if(manual)toast(errorMessage(e),'error');
                return;
            }
            content.innerHTML=`<p role="alert">${esc(errorMessage(e))}</p><button type="button" class="btn" data-refresh>Try again</button>`;
        }
    }
    newIssue.onclick=()=>formDialog('New issue',field('Title',input('title','','text','required maxlength="240" autofocus'))+
        field('Description','<textarea name="description" rows="6" maxlength="20000"></textarea>','A maintainer will review and assign this issue.'),async form=>{
            const title=value(form,'title');
            if(!title)throw new Error('Enter an issue title.');
            const record=await request<{recordId:string}>('/guild/reviewer/create','POST',{title,description:value(form,'description')});
            if(signal.aborted)return;
            search='';
            tab='issues';
            void refresh();
            toast('Issue created.');
            openIssue(record.recordId);
        },{projectId,subtitle:title,submit:'Create issue'});

    $('[data-sign-out]',root).onclick=signOut;
    const switcher=root.querySelector<HTMLSelectElement>('[data-switch]');
    if(switcher)switcher.onchange=async()=>{
        const id=switcher.value;
        switcher.value=g.id;
        if(!await confirmDialog('Switch Guilds?','You’ll leave this project and open the selected Guild.','Switch'))return;
        switcher.disabled=true;
        try{
            await request('/guild/switch','POST',{id});
            clear();
            history.replaceState(null,'','/');
            location.reload();
        }catch(e){if(!signal.aborted)toast(errorMessage(e),'error');}
        finally{switcher.disabled=false;}
    };
    content.addEventListener('click',e=>{
        const button=(e.target as Element).closest('button');
        if(!button)return;
        const {tab,issue,result}=button.dataset;
        if(tab&&Object.hasOwn(tabs,tab))show(tab as Tab);
        if(issue)openIssue(issue);
        if(result&&results)openRevision(projectId,results,result,()=>void refresh());
        if(button.hasAttribute('data-refresh'))void refresh(true,true);
    },{signal});
    content.innerHTML='<p role="status">Loading project…</p>';
    void refresh();
    const poll=()=>{if(!document.hidden)void refresh(true);};
    document.addEventListener('visibilitychange',poll,{signal});
    const timer=window.setInterval(poll,45000);
    signal.addEventListener('abort',()=>{clearInterval(timer);clear();},{once:true});
}
