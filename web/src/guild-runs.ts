import type { Guild, Run } from './guild-state.js';
import { esc, icon } from './ui.js';

const status=(name:string)=>esc(name.replace(/([a-z])([A-Z])/g,'$1 $2').replaceAll('_',' ').toLowerCase());
const button=(label:string,action:string,id='')=>`<button type="button" class="btn" data-guild-action="${esc(action)}" data-id="${esc(id)}">${esc(label)}</button>`;

export function activity(job:Run) {
    const a=job.activity;
    if(!a)return '';
    const u=a.usage;
    const steps=a.plan||[];
    const state=job.question?'':status(a.status||'');
    return `<section class="g-activity">
      ${state||a.message?`<div role="status">${state?`<strong>${state}</strong> `:''}${esc(a.message===job.text?'':a.message)}</div>`:''}
      ${steps.length?`<h3>Plan · ${steps.filter(s=>s.status==='completed').length} of ${steps.length} complete</h3>
        <ol>${steps.map(s=>`<li data-stage="${esc(s.status)}">${icon(s.status==='completed'?'checkCircle':s.status==='pending'?'circle':'clock')}<span>${esc(s.step)}</span><small>${status(s.status)}</small></li>`).join('')}</ol>`:''}
      ${a.items?.length?`<details data-panel="events"><summary>Activity · ${a.items.length}</summary>
        <ol>${a.items.map(i=>`<li><span><small>${status(i.type)}</small> ${esc(i.label)}</span><small>${status(i.status)}</small></li>`).join('')}</ol></details>`:''}
      ${a.diff?`<details data-panel="diff"><summary>Review changes</summary><pre tabindex="0">${a.diff.split('\n').map(l=>`<span class="${l.startsWith('+')?'g-added':l.startsWith('-')?'g-removed':''}">${esc(l)}</span>`).join('\n')}</pre></details>`:''}
      ${u?`<details data-panel="usage"><summary>${u.total.toLocaleString()} tokens used</summary>
        <dl>${[['Input',u.input],['Cached input',u.cached],['Output',u.output],['Context window',u.context]].map(([label,n])=>`<dt>${label}</dt><dd>${esc(n?.toLocaleString())}</dd>`).join('')}</dl></details>`:''}
    </section>`;
}

export function liveControls(job:Run){
    if(job.state!=='running')return '';
    if(job.pending)return `<p role="status">${job.pending==='answer'?'Answer':'Guidance'} queued. Waiting for the runner…</p>`;
    const q=job.question;
    const one=q?.questions.length===1?q.questions[0]:undefined;
    if(q&&one?.options?.length)return `<form class="g-question" data-op="answer" data-id="${esc(job.id)}" data-turn="${esc(job.turnRef)}" data-request="${esc(q.requestId)}">
        <fieldset><legend>${esc(one.header)}</legend><h2>${esc(one.question)}</h2>
        <div class="dg-options">${one.options.map(opt=>`<button type="submit" class="dg-choice" name="choice0" value="${esc(opt.label)}">
            <span><strong>${esc(opt.label)}</strong>${opt.description?`<small>${esc(opt.description)}</small>`:''}</span>${icon('arrow')}</button>`).join('')}</div>
        <small>Choose once to send your answer to the runner and model.</small>
        <details><summary>Write a different answer or add a note</summary><label class="field">Your answer<textarea rows="2" name="answer0"></textarea></label>
        <button class="btn primary" type="submit">Send answer</button></details></fieldset></form>`;
    if(q?.questions.length)return `<form class="g-question" data-op="answer" data-id="${esc(job.id)}" data-turn="${esc(job.turnRef)}" data-request="${esc(q.requestId)}">
        <h3>Waiting for your input</h3><small>Your answers go to the runner and model. Keep passwords and private keys out of replies.</small>
        ${q.questions.map((item,i)=>`<fieldset><legend>${esc(item.header)}</legend><p>${esc(item.question)}</p>
          ${item.options?.map(opt=>`<label class="g-check"><input type="radio" name="choice${i}" value="${esc(opt.label)}" ${item.isOther?'':'required'}><span>${esc(opt.label)} <small>${esc(opt.description)}</small></span></label>`).join('')||''}
          ${item.isOther||!item.options?.length?`<label class="field">${item.options?.length?'Or write your own answer':'Your answer'}<textarea rows="2" name="answer${i}" ${item.options?.length?'':'required'}></textarea></label>`:''}
        </fieldset>`).join('')}<button class="btn primary">Send answers</button></form>`;
    if(!job.interactive)return '';
    return `<details data-panel="steer"><summary>Guide this run</summary>
      <form data-op="steer" data-id="${esc(job.id)}" data-turn="${esc(job.turnRef)}"><label class="field">What should change while work continues?
      <textarea name="text" rows="2" required placeholder="Focus on the failing test first…"></textarea></label>
      <button class="btn primary">Send guidance</button></form></details>`;
}

export function livePayload(job:Run|undefined,kind:string,data:FormData,requestId?:string,turnRef?:string){
    if(!job||turnRef!==job.turnRef||job.state!=='running'||job.pending)throw new Error('This run is no longer accepting input.');
    if(kind==='steer'&&job.interactive&&!job.question){
        const text=String(data.get('text')||'').trim();
        if(!text)throw new Error('Write guidance before sending.');
        if(new TextEncoder().encode(text).length>8192)throw new Error('Shorten guidance to 8,192 bytes or fewer.');
        return {id:job.id,...(turnRef?{turnRef}:{}),kind,text};
    }
    const q=job.question;
    if(kind!=='answer'||!q||q.requestId!==requestId)throw new Error('The question changed. Review the current request.');
    let customDecision=false;
    const answers=Object.fromEntries(q.questions.map((item,i)=>{
        const custom=String(data.get('answer'+i)||'').trim();
        const choice=String(data.get('choice'+i)||'');
        if(!custom&&!choice)throw new Error('Answer each question before sending.');
        if(item.options?.length&&!item.isOther&&!item.options.some(o=>o.label===(custom||choice)))
            if(custom&&q.questions.length===1)customDecision=true;
            else throw new Error('Choose a listed answer.');
        if(new TextEncoder().encode(custom||choice).length>2048)throw new Error('Shorten each answer to 2,048 bytes or fewer.');
        return [item.id,[custom||choice]];
    }));
    return {id:job.id,...(turnRef?{turnRef}:{}),kind:customDecision?'decision':kind,requestId,answers};
}

function management(g:Guild){
    return g.assistant.mode==='byos'&&g.assistant.connected&&(g.assistant.liveSupported||g.assistant.features?.version);
}

export function chatTools(g:Guild){
    if(!management(g))return g.assistant.mode==='byos'&&g.assistant.connected?
        '<small><a href="#codex">Discover runner tools in Codex</a> to manage conversations with Dawn.</small>':'';
    const operation=g.jobs?.find(j=>j.kind==='thread'&&['running','queued'].includes(j.state));
    const threads=g.threads||[];
    const active=threads.find(t=>t.active);
    const others=threads.filter(t=>!t.active&&!t.archived);
    return `<div class="g-stack"><div class="g-line"><strong>${esc(active?.name||'New conversation')}</strong>
        ${button('New chat','thread-new')}<a href="#codex" class="btn">Manage chats</a></div>
        ${operation?`<p role="status">Updating conversations · ${esc(operation.input)} · ${esc(operation.state)}</p>`:''}
        ${active?.goal?`<p>Goal · ${esc(active.goal)}</p>`:''}
        ${others.length?`<details data-panel="chats"><summary>Switch conversation</summary><div class="g-line">
        ${others.map(t=>button(t.name||'Untitled chat','thread-resume',t.id)).join('')}</div></details>`:''}</div>`;
}

export function usageWindows(g:Guild){
    const limits=g.assistant.rateLimits;
    if(!limits)return '';
    const rows=(['primary','secondary'] as const).map(key=>{
        const w=limits[key];
        if(!w||!Number.isFinite(w.usedPercent))return '';
        const minutes=w.windowDurationMins||0;
        const title=minutes>0?(minutes%1440===0?minutes/1440+'d':minutes%60===0?minutes/60+'h':minutes+' min'):(key==='primary'?'Primary':'Secondary');
        const reset=w.resetsAt?new Date(w.resetsAt*1000):undefined;
        const remaining=Math.max(0,Math.min(100,Math.round(100-w.usedPercent)));
        return `<div class="g-usage"><div class="g-line"><strong>${esc(title)} window</strong><span>${remaining}% left</span></div>
        <meter aria-label="${esc(title)} allowance remaining" min="0" max="100" value="${remaining}"></meter>
        ${reset&&Number.isFinite(+reset)?`<small>Resets ${esc(reset.toLocaleString())}</small>`:''}</div>`;
    }).join('');
    return rows?`<section class="g-stack"><h3>Codex usage</h3>${rows}<small>Use Check connection to refresh these limits.</small></section>`:'';
}

export function runnerTools(g:Guild){
    const a=g.assistant;
    if(!a.paired)return '';
    const f=a.features;
    const categories=['skills','plugins','apps','mcp','profiles','providers','features','warnings'] as const;
    const labels=['Skills','Plugins','Apps','Model Context Protocol servers','Profiles','Model providers','Features','Warnings'];
    return `<article class="g-card"><h2>Runner tools</h2>
      <p>Discover what your ${a.mode==='byok'?'hosted':'personal'} runner reports. Listed tools may still need setup or authorization.</p>
      ${a.online&&a.connected?button('Discover runner tools','discover'):'<small>Connect your runner to discover tools.</small>'}
      ${f?.version?`<h3>Runner · ${esc(f.version)}</h3>
      ${categories.map((k,i)=>`<details data-panel="${k}"><summary>${labels[i]} · ${f[k]?.length||0}</summary>
      ${f[k]?.length?`<ul>${f[k].map(name=>`<li>${esc(name)}</li>`).join('')}</ul>`:'<p>None reported.</p>'}</details>`).join('')}`:''}
      ${a.mode==='byos'?`<details data-panel="studio"><summary>Local tools in Dayguild Studio</summary>
      <p>On your computer, choose <strong>Open Dayguild Studio</strong> in Dayguild Connect or run <code>dayguild-worker studio</code> in a terminal. Studio uses a separate private profile. Its projects, approvals and chats stay separate from Guild assignments.</p>
      <ol><li>Enter <code>login</code> and follow the device sign-in steps.</li>
      <li>Use <code>models</code> to see available choices. Choose <code>model &lt;id&gt;</code> and <code>effort &lt;level&gt;</code>.</li>
      <li>Choose <code>project /path/to/project</code> for read-only access. Enter <code>new</code>, then <code>send Summarize this project</code>.</li>
      <li>Use <code>review</code> for uncommitted changes or <code>pending</code> to review an approval.</li></ol>
      <p>Explore commands with <code>palette</code> or try <code>find goal</code>. Availability depends on your platform, account and permissions.</p></details>`:''}
    </article>${management(g)?`<article class="g-card"><div class="g-line"><h2>Dawn conversations</h2>${button('New chat','thread-new')}</div>
      <p>A new chat starts with your next message. Resume an earlier chat or fork it to continue in a separate conversation. Changing your shared memory note starts a fresh conversation list.</p><p>Goals stay paused until you send Dawn a message. Saving a goal won’t start work or spend your allowance.</p>
      ${g.threads?.map(t=>`<details data-panel="thread-${esc(t.id)}"><summary>${esc(t.name||'Untitled chat')} ${t.active?'· Current':t.archived?'· Archived':''}</summary>
        <div class="g-stack"><div class="g-line">${t.archived?button('Restore','thread-unarchive',t.id):
            (t.active?'':button('Resume','thread-resume',t.id))+button('Fork','thread-fork',t.id)+button('Compact context','thread-compact',t.id)+button('Archive','thread-archive',t.id)}</div>
        ${t.archived?'':`<form data-op="thread-rename" data-id="${esc(t.id)}"><label class="field">Conversation name<input required maxlength="96" name="text" value="${esc(t.name)}"></label><button class="btn">Rename</button></form>
        <form data-op="thread-goal" data-id="${esc(t.id)}"><label class="field">Conversation goal<textarea rows="2" required maxlength="2000" name="text">${esc(t.goal)}</textarea></label>
        <div class="g-line"><button class="btn">Save goal</button>${t.goal?button('Clear goal','thread-clearGoal',t.id):''}</div></form>`}</div>
      </details>`).join('')||'<a class="btn" href="#dawn">Start with Dawn</a>'}
    </article>`:''}`;
}

// Reconcile only live regions. Preserve keyed form nodes in place so selection,
// composition, focus, and drafts survive an arriving update.
function key(node:Element) {
    const d=(node as HTMLElement).dataset;
    return JSON.stringify([node.tagName,d.run,d.panel,d.op,d.turn,d.request,d.id,d.guildAction,node.getAttribute('class')]);
}

export function patchLive(root:HTMLElement,html:string){
    const template=document.createElement('template');
    template.innerHTML=html;
    function merge(parent:Element,source:Element|DocumentFragment){
        const children=Array.from(parent.children);
        let cursor=parent.firstElementChild;
        for(const next of Array.from(source.children)){
            const node=children.find(n=>key(n)===key(next));
            if(!node){
                parent.insertBefore(next,cursor);
                continue;
            }
            children.splice(children.indexOf(node),1);
            // Moving a focused subtree with insertBefore would blur its editor.
            if(node!==cursor&&!node.contains(document.activeElement))parent.insertBefore(node,cursor);
            cursor=node.nextElementSibling;
            if(node.hasAttribute('data-ended')){
                node.removeAttribute('data-ended');
                node.querySelector('[data-ended-notice]')?.remove();
                node.querySelectorAll('button').forEach(button=>button.disabled=false);
            }
            if(node instanceof HTMLFormElement&&(node.dataset.dirty||node.contains(document.activeElement)))continue;
            if(node instanceof HTMLDetailsElement) (next as HTMLDetailsElement).open=node.open;
            if(node.isEqualNode(next))continue;
            if(node.matches('form,summary,button,a,svg,pre,[role=status]')||!next.childElementCount||
               Array.from(next.childNodes).some(n=>n.nodeType===3&&n.textContent?.trim())){
                if(node.matches('pre,.g-text,[role=status]')){
                    const el=node as HTMLElement;
                    const bottom=el.scrollHeight-el.scrollTop-el.clientHeight<8;
                    el.innerHTML=next.innerHTML;
                    if(bottom&&!el.matches('pre'))el.scrollTop=el.scrollHeight;
                }else node.replaceWith(next);
            }else merge(node,next);
        }
        for(const old of children){
            const draft=old.matches('form[data-dirty=true]')?old:old.querySelector('form[data-dirty=true]');
            if(draft){
                if(!old.hasAttribute('data-ended')){
                    old.setAttribute('data-ended','');
                    draft.querySelectorAll('button').forEach(b=>b.disabled=true);
                    draft.insertAdjacentHTML('beforeend','<div data-ended-notice class="g-line"><small>This request ended. Copy any unsent text before leaving.</small><button type="button" class="btn" data-discard-ended>Discard draft</button></div>');
                }
            }else old.remove();
        }
    }
    merge(root,template.content);
}

export function runLabel(job:Run) {
    if(job.state==='running'&&job.question&&!job.pending)return 'Waiting for you';
    if(job.state==='running'&&job.question&&job.pending)return 'Delivering your reply';
    if(job.state==='running'&&job.working===false&&(job.kind==='task'||job.kind==='chat'))return 'Waiting for runner confirmation';
    if(job.waitingForBackground)return 'Waiting for connection';
    if(job.state==='handed_off'&&job.handoffName)return 'Handed off to '+job.handoffName;
    if(job.state==='queued'&&job.queuePosition)return 'Queued · #'+job.queuePosition;
    const labels:Record<string,string>={queued:'Queued',running:'Running',review:'Ready for review',blocked:'Blocked',
        done:'Done',handed_off:'Handed off',failed:'Failed',
        uncertain:'Outcome unknown',cancelled:'Cancelled',answered:'Answered',declined:'Hire declined'};
    return labels[job.state]||job.state;
}
