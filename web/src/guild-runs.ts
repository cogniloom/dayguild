import { assignmentSummary, recommendedChoice, usageWait, type Guild, type Run } from './guild-state.js';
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
      ${u?`<details data-panel="usage"><summary>${u.total.toLocaleString()} tokens in this thread</summary>
        <dl>${[['Input',u.input],['Cached input',u.cached],['Output',u.output],['Context window',u.context]].map(([label,n])=>`<dt>${label}</dt><dd>${esc(n?.toLocaleString())}</dd>`).join('')}</dl></details>`:''}
    </section>`;
}

export function liveControls(job:Run){
    if(job.state!=='running')return '';
    if(job.pending==='approval')return '<p role="status">Decision sent. Waiting for Codex to confirm receipt.</p>';
    if(job.question?.approval)return `<a class="btn" href="#decisions/${encodeURIComponent(job.id)}">Review command in Decisions</a>`;
    if(job.pending)return `<p role="status">${job.pending==='answer'?'Answer':'Guidance'} queued. Waiting for the runner…</p>`;
    const q=job.question;
    const one=q?.questions.length===1?q.questions[0]:undefined;
    if(q&&one?.options?.length)return `<form class="g-question" data-op="answer" data-id="${esc(job.id)}" data-turn="${esc(job.turnRef)}" data-request="${esc(q.requestId)}">
        <fieldset><legend>${esc(one.header)}</legend><h2>${esc(one.question)}</h2>
        <div class="dg-options">${one.options.map((opt,n)=>`<button type="submit" class="dg-choice" ${recommendedChoice(opt.label,n)?'data-recommended':''} name="choice0" value="${esc(opt.label)}">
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
    const chats=(g.threads||[]).filter(t=>!t.archived);
    const list=chats.map(t=>{
        const title=esc(t.name||'Untitled chat');
        const date=new Date(t.updated);
        const stamp=Number.isFinite(+date)?esc(date.toLocaleDateString([],{month:'short',day:'numeric'})):'';
        const content=`<strong>${title}</strong><small>${t.active?'Current chat':stamp}</small>`;
        if(t.active)return `<div class="chat-row" aria-current="true">${content}</div>`;
        return `<button type="button" class="chat-row" data-guild-action="thread-resume" data-id="${esc(t.id)}">${content}</button>`;
    }).join('');
    return `<h3>Chats</h3>
        <div class="chat-rows">${list||'<p>Your chats will appear here after your first message.</p>'}</div>
        <div class="chat-links">
          ${management(g)?`<a href="#codex">${icon('settings')} Manage chats</a>`:g.assistant.mode==='byos'&&g.assistant.connected?
            '<a href="#codex">Discover runner tools in Codex</a>':''}
          <a href="#dawn">${icon('chart')} Dawn status</a>
        </div>`;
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
    const categories=['skills','hooks','plugins','apps','mcp','profiles','providers','features','warnings'] as const;
    const labels=['Skills','Hooks','Plugins','Apps','Model Context Protocol servers','Profiles','Model providers','Features','Warnings'];
    return `<article class="g-card"><h2>Runner tools</h2>
      <p>Discover what your ${a.mode==='byok'?'hosted':'personal'} runner reports. Listed tools may still need setup or authorization.</p>
      <p>Updated runners give Dawn, specialists and QA on-demand Dayguild access. ${a.mode==='byos'?'Every session can use the enabled tools, hooks, plugins and skills in your matching Codex profile, including background tasks and private briefs. Access depends on the session’s permissions.':'Hosted runners use the tools available to your API connection.'}</p>
      ${a.mode==='byos'?`<details data-panel="profile"><summary>Choose a Codex profile</summary>
       <p>Run <code>dayguild tools status</code> on this computer to check which profile is active. To use only your separate Connect profile, run <code>dayguild tools paired</code>. Restore the default with <code>dayguild tools profile</code>. Changing profiles restarts Connect. Wait until it is idle.</p></details>`:''}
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
        <div class="g-stack"><div class="g-line">${t.local?(t.active?'':button('Resume','thread-resume',t.id)):t.archived?button('Restore','thread-unarchive',t.id):
            (t.active?'':button('Resume','thread-resume',t.id))+button('Fork','thread-fork',t.id)+button('Compact context','thread-compact',t.id)+button('Archive','thread-archive',t.id)}</div>
        ${t.archived||t.local?'':`<form data-op="thread-rename" data-id="${esc(t.id)}"><label class="field">Conversation name<input required maxlength="96" name="text" value="${esc(t.name)}"></label><button class="btn">Rename</button></form>
        <form data-op="thread-goal" data-id="${esc(t.id)}"><label class="field">Conversation goal<textarea rows="2" required maxlength="2000" name="text">${esc(t.goal)}</textarea></label>
        <div class="g-line"><button class="btn">Save goal</button>${t.goal?button('Clear goal','thread-clearGoal',t.id):''}</div></form>`}</div>
      </details>`).join('')||'<a class="btn" href="#dawn/chat">Start with Dawn</a>'}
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

export function recoveryHint(job:Run){
    const time=job.recoverAt&&job.recoverAt*1000>Date.now()?new Date(job.recoverAt*1000).toLocaleTimeString():'';
    switch(job.recovery){
        case 'checking': return 'Connect is checking local records for tool activity before retrying.';
        case 'waiting': return 'No tool ran. Automatic retry '+((job.recoveryCount||0)+1)+' of 3 '+(time?'can start after '+time:'will start when a slot is free')+'.';
        case 'held': return 'Retry on hold. Connect must be online and healthy with background access, autonomy, capacity and an unchanged assignment.';
        case 'limit': return 'Automatic retries reached the limit. Check the worker and the previous attempts before restarting.';
        case 'unverified': return 'Automatic retry withheld. Verify whether the previous attempt took action before retrying.';
        case 'stopped': return 'Automatic recovery stopped by the owner.';
    }
    return '';
}

export function runLabel(job:Run) {
    if(job.recovery==='checking')return 'Checking run history';
    if(job.recovery==='waiting')return 'Retry scheduled';
    if(job.recovery==='held'||job.recovery==='limit')return 'Recovery paused';
    if(job.state==='running'&&job.question&&!job.pending)return 'Waiting for you';
    if(job.state==='running'&&job.question&&job.pending)return 'Delivering your reply';
    if(job.state==='running'&&job.working===false&&(job.kind==='task'||job.kind==='chat'))return 'Waiting for runner confirmation';
    if(job.waitingForBackground)return 'Waiting for connection';
    if(job.state==='handed_off'&&job.handoffName)return 'Handed off to '+job.handoffName;
    if(job.state==='queued'&&job.queuePosition)return 'Queued · #'+job.queuePosition;
    const labels:Record<string,string>={submitted:'Submitted for QA',queued:'Queued',running:'Running',review:'Ready for review',blocked:'Blocked',
        done:job.kind==='chat'&&!job.projectId?'Reply':'Done',handed_off:'Handed off',failed:'Failed',
        uncertain:'Outcome unknown',cancelled:'Cancelled',answered:'Answered',declined:'Hire declined'};
    return labels[job.state]||job.state;
}

export function queueReason(g:Guild,job:Run) {
    if(job.state!=='queued')return '';
    const wait=g.attention?.find(j=>j.id===job.id)?.workspaceWait;
    if(wait)return wait;
    if(g.assistant.recovery==='unavailable')return 'Connect detected a missing or changed executable. Reinstall Connect to resume the queue.';
    if(!g.assistant.online&&g.assistant.mode==='byok')return 'Waiting for the hosted runner to come online.';
    if(!g.assistant.online)return 'Waiting for the runner to come online. Open Dayguild Connect on your paired computer.';
    if(!g.assistant.connected)return 'Waiting for Codex sign-in. Check your connection in Codex.';
    const current=g.jobs.find(j=>j.state==='running');
    if(job.autonomyRole&&!(g.autonomousRunner??g.assistant.autonomy))return 'Dawn and independent QA are paused on this computer.';
    const capacity=g.assistant.parallelism||1;
    if(current&&capacity>1) {
        const busy=g.jobs.filter(j=>j.state==='running').length;
        if(busy>=capacity)return 'All '+capacity+' sessions are busy. This run will start when a compatible session is free.';
        return 'Waiting for a compatible session. Concurrent tasks in one project require separate issue folders.';
    }
    if(current?.question&&!current.pending)return 'The runner needs your answer on the current run before it can continue.';
    if(current)return 'The runner handles one request at a time. Another run is still in progress.';
    if(job.kind==='task'&&g.assistant.background===false)return 'Background work is off in Codex settings.';
    const limit=(job.kind==='task'||job.kind==='chat')&&usageWait(g);
    return limit||'Saved. Waiting for the runner to start.';
}

function idleHint(g:Guild) {
    const a=g.assistant;
    if(!a.paired)return 'Connect a runner in Codex to start work.';
    if(!a.online)return a.mode==='byok'?'The hosted runner is offline.':'Open Dayguild Connect on your paired computer.';
    if(!a.connected)return 'Finish signing in to Codex.';
    if(a.recovery==='unavailable')return 'Connect detected a missing or changed executable. Reinstall Connect to resume the queue.';
    if(!a.background)return 'Background work is off in Codex settings.';
    const recovery=g.jobs.find(j=>j.recovery==='waiting'||j.recovery==='checking')||g.jobs.find(j=>j.recovery&&j.recovery!=='stopped');
    if(recovery)return recoveryHint(recovery);
    const counts=g.assignmentCounts;
    if(!counts)return '';
    if(g.attention?.length)return 'Open Needs you to see what’s still missing.';
    if(a.delegated)return (g.autonomousRunner??a.autonomy)?'Dawn handles eligible blockers and independent reviews.':'Delegated reviews require autonomy on a connected runner.';
    if(counts.blocked)return 'If an agent needs evidence, add the missing details in a task comment.';
    if(counts.uncertain||counts.failed)return 'Check the last result before retrying a task.';
    if(counts.review)return 'Review the results under Agent assignments.';
    return 'No work is queued for your runner.';
}

export function executionSettings(g:Guild,projects:{name:string,id:string,paused?:boolean}[]=[]) {
    const a=g.assistant;
    if(a.mode!=='byos'||!a.paired)return '';
    const n=a.parallelism||0;
    return `<article class="g-card"><h3>Agent execution</h3>
        ${n?`<p><strong>Approve for me</strong> · ${n===1?'1 session':'Up to '+esc(n)+' sessions'}</p>
        <p>${a.autonomy?'Dawn checks stalled tasks. Independent QA verifies submissions before closure.':'Automatic coordination and independent QA are off.'}</p>
        ${a.online?'':'<p>Last reported by your offline computer.</p>'}`:'<p>This computer has not reported project execution. Agents can still use connected tools.</p>'}
        ${a.recovery==='ready'?'<p>Automatic recovery checks interrupted assignments and retries only verified failures before tool execution.</p>':a.recovery==='unavailable'?'<p role="alert">Connect needs repair. Reinstall the current version to resume work.</p>':''}
        <details><summary>Configure on this computer</summary>
        <p>Use an updated Dayguild Connect on your paired computer. This lets agents run commands, edit project files and search the web. Codex reviews requests for extra access. When Codex requires a human, open Decisions to approve the exact command once or decline it. Automated checks use your account allowance.</p>
        <pre>dayguild execution approve-for-me 4
dayguild execution status
dayguild execution off</pre>
        <p>The default is 4 sessions. Choose 1 to 4. Each project starts in a separate folder. <a href="#sources">Connect project workspaces</a> to use your repositories. To use an existing checkout, run <code>dayguild execution bind PROJECT_ID FOLDER</code> locally. Only bind folders you trust. Use the worker executable in place of <code>dayguild</code> for a manual installation.</p>
        ${projects.length?`<details><summary>Find a project folder</summary>
        <p>Run the command for your project on the paired computer. The folder is created on its first run.</p>
        ${projects.filter(p=>!p.paused&&/^[a-zA-Z0-9_-]{1,128}$/.test(p.id)).map(p=>`<p>${esc(p.name)}</p><pre>dayguild execution status ${esc(p.id)}</pre>`).join('')}</details>`:''}
        <p>To pause Dawn’s checks and QA while keeping tools, run <code>dayguild execution autonomy off</code>. Use <code>on</code> to resume. These commands restart Connect, so wait for active work to finish.</p></details></article>`;
}

export function runOverview(g:Guild){
    const tasks=g.jobs.filter(j=>j.kind==='task');
    const counts=g.jobCounts?.task;
    const total=(state:string)=>counts?.[state]??tasks.filter(j=>j.state===state).length;
    const queued=total('queued');
    const work=g.jobs.filter(j=>j.kind!=='chat');
    const current=work.find(j=>j.state==='running');
    const next=work.find(j=>j.queuePosition===1)||work.find(j=>j.state==='queued');
    const title=current?runLabel(current):next?'Waiting to start':'No active run';
    const item=current||next;
    const focus=item?.kind==='task';
    const text=focus?item.input:item?.kind;
    const hint=current?.activity?.message||current?.text||(current?'':next?queueReason(g,next):idleHint(g));
    const summary=!item&&assignmentSummary(g);
    const steps=current?.activity?.plan||[];
    const complete=steps.filter(step=>step.status==='completed').length;
    const stage=steps.find(step=>['inProgress','in_progress'].includes(step.status))?.step;
    const running=tasks.filter(j=>j.state==='running');
    const paused=running.filter(j=>j.question||j.working===false).length;
    const rows=[['Running',running.length-paused],['Queued',queued],['Waiting',paused],['For review',total('review')],['Blocked',total('blocked')],
        ['Uncertain',total('uncertain')],['Failed',total('failed')],['Submitted for QA',total('submitted')],['Handed off',total('handed_off')],['Cancelled',total('cancelled')],['Answered',total('answered')],['Hire declined',total('declined')],['Done',total('done')]];
    const count=counts?Object.values(counts).reduce((a,b)=>a+b,0):tasks.length;
    return `<div class="g-line"><h3>Runner activity</h3><span class="g-tag">${g.assistant.online?'Online':'Offline'}</span></div>
        <div class="g-now"><strong>${esc(title)}</strong>${text?`<p>${esc(text)}</p>`:''}
        ${summary?`<small>Current assignments · ${esc(summary)}</small>`:''}
        ${hint&&!current?.question?`<small>${esc(hint.slice(0,160))}${hint.length>160?'…':''}</small>`:''}
        ${steps.length?`<progress value="${complete}" max="${steps.length}" aria-label="Run progress"></progress>
            <small>${complete} of ${steps.length} steps complete${stage?' · '+esc(stage):''}</small>`:''}
        ${focus?`<button type="button" class="btn small" data-show-run="${esc(item.id)}">${current?.question&&!current.pending?'Answer question':'View run'} ${icon('arrow')}</button>`:''}</div>
        <div class="g-task-totals"><strong>Task runs · ${count} total</strong>
        ${rows.filter(([,n],index)=>n||index<2).map(([name,n])=>`<div><span>${name}</span><strong>${esc(n)}</strong></div>`).join('')}</div>
        ${tasks.length?'<button type="button" class="btn" data-show-run="">View assignments</button>':''}`;
}
