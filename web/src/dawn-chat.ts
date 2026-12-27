import {chatFormat} from './chat-format.js';
import {jobExpression, portrait, presence} from './dawn.js';
import {activity, chatTools, liveControls, patchLive, queueReason, runLabel} from './guild-runs.js';
import type {Guild, Run} from './guild-state.js';
import {esc, icon} from './ui.js';

export const activeChat=(g:Guild)=>g.threads?.find(t=>t.active);
const switching=(g:Guild)=>g.jobs.find(j=>j.kind==='thread'&&['running','queued'].includes(j.state));
function chatJobs(g:Guild){
    const id=activeChat(g)?.id;
    return id?g.jobs.filter(j=>j.kind==='chat'&&j.conversationId===id):[];
}

function heading(g:Guild) {
    const active=activeChat(g);
    const jobs=chatJobs(g);
    const [expression]=presence({...g,jobs});
    const pending=switching(g);
    const connected=g.assistant.connected;
    const state=pending?'Updating chats…':!connected?'Connect Codex to chat':!g.assistant.online?'Runner offline':
        jobs.some(j=>j.state==='running'&&j.question&&!j.pending)?'Waiting for your answer':
        jobs.some(j=>j.state==='running')?'Replying…':jobs.some(j=>j.state==='queued')?'Waiting for the runner':'Connected';
    return `<span data-live-dawn>${portrait(expression)}</span>
        <div class="chat-title"><h2 title="${esc(active?.name)}">${esc(active?.name||'Chat with Dawn')}</h2>
        <span role="status" class="chat-status${connected&&g.assistant.online?' online':''}">${esc(state)}</span></div>
        <button type="button" class="btn chat-toggle" data-toggle-chats aria-controls="chat-list" aria-expanded="false">${icon('history')} Chats</button>
        ${connected?`<button type="button" class="btn" data-guild-action="thread-new">${icon('plus')} New chat</button>`:''}`;
}

function exchange(g:Guild,j:Run,modelFields:string){
    const live=j.state==='running'||j.state==='queued';
    const retry=['failed','blocked','cancelled','uncertain'].includes(j.state);
    const time=new Date(j.at);
    const stamp=Number.isFinite(+time)?`<time datetime="${esc(j.at)}" title="${esc(time.toLocaleString())}">${esc(time.toLocaleTimeString([],{hour:'2-digit',minute:'2-digit'}))}</time>`:'';
    const reason=queueReason(g,j);
    const saved=j.state==='done'&&j.projectId;
    const message=j.state==='running'?(j.question?'':j.activity?.message||j.text):j.text;
    const detail=j.model||j.activity;
    return `<article data-run="${esc(j.id)}" tabindex="-1" class="chat-exchange">
        <div class="chat-you"><div class="chat-author">You ${stamp}</div><div class="chat-bubble">${esc(j.input)}</div></div>
        <div class="chat-reply">${portrait(jobExpression(j))}
          <div class="chat-response">
            <div class="chat-author">Dawn ${j.state==='done'?'':`<span role="status">${esc(j.state==='running'&&!j.question&&j.working?'Replying…':runLabel(j))}</span>`}</div>
            ${reason?`<p class="muted">${esc(reason)}</p>`:''}
            ${message?`<div class="chat-body">${saved?'<p>'+esc(message)+'</p>':chatFormat(message)}</div>`:''}
            ${saved?`<a class="btn" href="#base/${encodeURIComponent(j.projectId!)}">${icon('folder')} Open ${esc(j.projectName||'project')}</a>`:''}
            ${liveControls(j)}
            ${live?`<button type="button" class="btn small" data-guild-action="cancel" data-id="${esc(j.id)}">${j.state==='running'?'Stop reply':'Cancel'}</button>`:''}
            ${retry?`<details data-panel="retry"><summary>Run settings &amp; retry</summary>
              <form data-op="retry" data-id="${esc(j.id)}">${modelFields}<button class="btn" type="submit">Retry</button></form></details>`:''}
            ${detail?`<details class="chat-detail" data-panel="details"><summary>Details</summary>
              <small>${esc([j.model,j.effort&&j.effort+' reasoning',runLabel(j)].filter(Boolean).join(' · '))}</small>
              ${activity(j)}</details>`:''}
          </div>
        </div></article>`;
}

function transcript(g:Guild,modelFields:string){
    const jobs=chatJobs(g).reverse();
    const goal=activeChat(g)?.goal;
    const intro=goal?`<small>Goal · ${esc(goal)}</small>`:'';
    if(!jobs.length)return intro+`<div class="chat-empty"><div class="dawn-art">${portrait('welcome')}</div>
        <h3>${activeChat(g)?'Continue this conversation':'What are we working on?'}</h3>
        <p>${g.assistant.connected?'Ask about a project, a blocker or what to do next.':'Connect Codex to talk with Dawn, or create a project here.'}</p>
        <small>Try “Create a project called Atlas”.</small></div>`;
    return intro+(jobs.length>=50?'<small>Showing the latest 50 exchanges in this chat.</small>':'')+
        jobs.map(j=>exchange(g,j,modelFields)).join('');
}

export function dawnChat(g:Guild,modelFields:string){
    return `<section class="g-card dawn-chat" aria-label="Chat with Dawn">
      <div class="chat-main">
        <header class="chat-head" data-chat-head>${heading(g)}</header>
        <p data-stale-runs role="alert" hidden>Live updates are interrupted. Reconnecting…</p>
        <div class="chat-scroll" data-transcript role="log" aria-label="Conversation with Dawn" tabindex="0">${transcript(g,modelFields)}</div>
        <div class="chat-bottom">
          <button type="button" class="btn small chat-latest" data-latest hidden>Latest ${icon('down')}</button>
          <div class="chat-feedback" data-receipt role="status"></div>
          <form data-op="chat">
            <textarea name="text" aria-label="Message Dawn" rows="1" required placeholder="Message Dawn…" enterkeyhint="send"></textarea>
            <div class="chat-actions">
              ${g.assistant.connected?`<details data-settings><summary>${icon('settings')} Settings</summary>
                <div>${modelFields}<small>Dawn can use Dayguild and your connected tools when needed. Keep secrets out of messages.</small></div>
              </details><small>Shift + Enter for a new line</small>`:'<a href="#codex">Connect Codex</a>'}
              <button class="btn primary" aria-label="Send to Dawn" type="submit">Send ${icon('arrow')}</button>
            </div>
          </form>
        </div>
      </div>
      <nav class="chat-list" id="chat-list" aria-label="Dawn chats" data-chats>${chatTools(g)}</nav>
    </section>`;
}

function atEnd(log:HTMLElement){
    return log.scrollHeight-log.scrollTop-log.clientHeight<48;
}
function latest(root:HTMLElement,log:HTMLElement){
    const jump=root.querySelector<HTMLButtonElement>('[data-latest]');
    if(jump)jump.hidden=atEnd(log);
}

// Keep the composer mounted through worker updates. Do not pull a reader
// away from earlier messages when a reply or another job changes.
export function updateChat(root:HTMLElement,g:Guild,modelFields:string,follow=false) {
    const log=root.querySelector<HTMLElement>('[data-transcript]');
    if(!log)return;
    const end=follow||atEnd(log);
    const head=root.querySelector<HTMLElement>('[data-chat-head]')!;
    const toggle=head.querySelector('[data-toggle-chats]')!;
    const open=toggle.getAttribute('aria-expanded')==='true';
    patchLive(head,heading(g));
    head.querySelector('[data-toggle-chats]')!.setAttribute('aria-expanded',String(open));
    patchLive(root.querySelector<HTMLElement>('[data-chats]')!,chatTools(g));
    patchLive(log,transcript(g,modelFields));
    if(end)log.scrollTop=log.scrollHeight;
    latest(root,log);
}

// One in-memory draft survives a visit to Status. Keep its original thread
// for the existing conversation-change confirmation, even across live updates.
let draft:{guild:string;user:string;thread:string;text:string}|undefined;
export function bindChat(root:HTMLElement,signal:AbortSignal,g:Guild){
    const log=root.querySelector<HTMLElement>('[data-transcript]');
    if(!log)return;
    const editor=root.querySelector<HTMLTextAreaElement>('[data-op=chat] textarea[name=text]')!;
    if(draft&&draft.guild===g.id&&draft.user===g.userId){
        editor.value=draft.text;
        editor.form!.dataset.draftThread=draft.thread;
        editor.form!.dataset.dirty='true';
        editor.style.height=editor.scrollHeight+'px';
    }
    draft=undefined;
    signal.addEventListener('abort',()=>{
        if(editor.value)draft={guild:g.id,user:g.userId,thread:editor.form!.dataset.draftThread??activeChat(g)?.id??'',text:editor.value};
    },{once:true});
    const goToEnd=()=>{log.scrollTop=log.scrollHeight;latest(root,log);};
    goToEnd();
    log.addEventListener('scroll',()=>latest(root,log),{signal,passive:true});
    root.querySelector('[data-latest]')!.addEventListener('click',goToEnd,{signal});
    editor.addEventListener('keydown',event=>{
        if(event.key!=='Enter'||event.shiftKey||event.isComposing||event.keyCode===229)return;
        event.preventDefault();
        if(!event.repeat&&editor.value.trim())editor.form!.requestSubmit();
    },{signal});
    editor.addEventListener('input',()=>{
        const end=atEnd(log);
        editor.style.height='auto';
        editor.style.height=editor.scrollHeight+'px';
        if(end)goToEnd();
    },{signal});
    editor.form!.addEventListener('reset',()=>{
        editor.style.removeProperty('height');
        const settings=editor.form!.querySelector('details');
        if(settings)settings.open=false;
    },{signal});
    const toggle=()=>root.querySelector<HTMLButtonElement>('[data-toggle-chats]')!;
    const main=log.closest<HTMLElement>('.dawn-chat')!;
    const closeList=()=>toggle().setAttribute('aria-expanded','false');
    main.addEventListener('click',event=>{
        const target=event.target as Element;
        if(target.closest('[data-toggle-chats]')){
            toggle().setAttribute('aria-expanded',String(toggle().getAttribute('aria-expanded')!=='true'));
        }else closeList();
        const settings=main.querySelector<HTMLDetailsElement>('[data-settings]');
        if(settings&&!settings.contains(target))settings.open=false;
    },{signal});
    main.addEventListener('keydown',event=>{
        if(event.key!=='Escape')return;
        if(toggle().getAttribute('aria-expanded')==='true'){closeList();toggle().focus();}
        const settings=main.querySelector<HTMLDetailsElement>('[data-settings]');
        if(settings?.open){settings.open=false;editor.focus();}
    },{signal});
}
