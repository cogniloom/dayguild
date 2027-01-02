import {notificationFeed} from './guild-notifications.js';
import {attentionCall,mountAttention,updateAttention} from './attention.js';
import {mountProjectWorkspaces} from './project-workspaces.js';
import { mountHosts } from './guild-hosts.js';
import {activityPanel,mountWorkActivity,updateWorkStatus} from './work-activity.js';
import { mountDecisionInbox, decisionCount, updateDecisionBadges, rememberRecords, forgetDecision } from './decision-inbox.js';
import { mountDecisions, pendingDecisions } from './decisions.js';
import { activity, executionSettings, queueReason, recoveryHint, runLabel, runOverview, liveControls, livePayload, patchLive, runnerTools, usageWindows } from './guild-runs.js';
import { defaultsScope, delegationWarning } from './guild-runners.js';
import { activeChat, bindChat, dawnChat, updateChat } from './dawn-chat.js';
import { jobExpression, portrait } from './dawn.js';
import { approveConnect, clearConnect, connectPending, connectReview, connectSetup, platformSetup, standaloneDownloads, tokenSetup } from './guild-connect.js';
import { nativeAvailable, nativeEnabled, nativeRequest } from './guild-native.js';
import { command, request } from './api.js';
import { assignForm, homeQueue, newAssignment, previewAssignment, replyTarget, sendSuggestion } from './dawn-actions.js';
import { quickSetup, quickSetupPayload } from './guild-quick-setup.js';
import { $, esc, option, icon, dialog, confirmDialog, toast, errorMessage } from './ui.js';
import type { UIContext } from './types.js';
import { coordinationConfig, correctionForm, delegationConfig, delegationFields, feedbackPayload, lessonHistory, syncDelegation } from './guild-delegation.js';
import { resolveModel, runAgent, trustedUrl, visibleGuildWork, type Guild, type MemoryNote, type MemoryPreview, type Preference } from './guild-state.js';

// Keep the one-time exchange code and the staged note out of URLs, storage
// and HTML attributes. Mounting the same page again reuses the pending request.
interface NoteReview {
    guildId:string;
    userId:string;
    until:number;
    result:Promise<MemoryPreview|undefined>;
}
let noteCode:string|undefined;
let noteReview:NoteReview|undefined;
function discardNoteReview() {
    noteCode=undefined;
    noteReview=undefined;
}
export function captureMemoryImport() {
    const prefix='#memory-import=';
    if(!location.hash.startsWith(prefix)){
        if(location.hash!=='#guild')discardNoteReview();
        return;
    }
    const raw=location.hash.slice(prefix.length);
    history.replaceState(null,'','/#guild');
    noteReview=undefined;
    noteCode=/^[A-Za-z0-9_-]{43}$/.test(raw)?raw:'';
}
if(typeof window!=='undefined'){
    captureMemoryImport();
    window.addEventListener('hashchange',captureMemoryImport);
    window.addEventListener('session-expired',discardNoteReview);
    window.addEventListener('pagehide',discardNoteReview);
}

function stagedNote(g:Guild) {
    if(noteReview&&(noteReview.guildId!==g.id||noteReview.userId!==g.userId))discardNoteReview();
    if(noteCode!==undefined){
        const code=noteCode;
        noteCode=undefined;
        const result=code&&g.memoryChoice==='connected'?
            request<MemoryPreview>('/guild/memory-preview','POST',{code}).then(v=>{
                if(v.guildId!==g.id||typeof v.previewId!=='string'||!v.previewId||
                    typeof v.project!=='string'||typeof v.topic!=='string'||
                    typeof v.body!=='string'||!Number.isSafeInteger(v.revision))return;
                return v;
            }).catch(()=>undefined):Promise.resolve(undefined);
        noteReview={guildId:g.id,userId:g.userId,until:Date.now()+300000,result};
    }
    return noteReview;
}

export const guildPages = {
    attention:{name:'Needs you',icon:'flag',description:'See where your help is still needed.'},
    sources:{name:'Project workspaces',icon:'folder',description:'Choose the files your agents can work on.'},
    decisions:{name:'Decisions',icon:'decisions',description:'Answer agent questions and keep work moving.'},
    dawn:{name:'Dawn',icon:'dawn',description:'Live activity and assignments'},
    'dawn/chat':{name:'Dawn chat',icon:'chat',description:'Ask about a project or start a new one.'},
    account:{name:'Account security',icon:'lock',description:'Manage how you sign in to Dayguild.'},
    guild:{name:'Your guild',icon:'users',description:'Members, invitations, account security and optional memory.'},
    codex:{name:'Codex',icon:'bolt',description:'Connect a runner and choose how assignments start.'},
    hosts:{name:'Connected hosts',icon:'monitor',description:'Check Dayguild Connect 2 versions and get updates for each installation.'},
    specialists:{name:'Agent profiles',icon:'robot',description:'Set instructions and model preferences for each teammate.'},
    notifications:{name:'Notifications',icon:'bell',description:'Your decisions, next steps and completed work.'}
};
export let guild:Guild|undefined;
export let guildMode = false;

async function readGuild(signal?:AbortSignal):Promise<Guild|undefined> {
    const response = await fetch('/guild/me',{credentials:'same-origin',cache:'no-store',redirect:'error',signal});
    if (response.status === 404 && !guildMode) return;
    guildMode = true;
    if (response.status === 401) {
        discardNoteReview();
        if (guild) {
            guild=undefined;
            window.dispatchEvent(new CustomEvent('session-expired'));
        }
        return;
    }
    if (!response.ok) throw new Error('Unable to open Dayguild. Reload to try again.');
    const value:Guild = await response.json();
    if (!value.id || !value.userId) throw new Error('Invalid guild response.');
    if (guild && (guild.id !== value.id || guild.userId !== value.userId || guild.reviewerProjectId !== value.reviewerProjectId)) {
        discardNoteReview();
        history.replaceState(null,'','/');location.reload();
        return;
    }
    if (value.reviewerProjectId) return value;
    if (!value.assistant || !value.setup) throw new Error('Invalid guild response.');
    value.setup.answers ??= [];
    value.assistant.models ??= [];
    value.notifications ??= [];
    value.jobs ??= [];
    value.decisions=[...(value.decisions||[]),...(value.decisionFollowups||[])];
    delete value.decisionFollowups;
    value.guilds ??= [];
    value.members ??= [];
    value.profiles ??= [];
    return visibleGuildWork(value, pausedProjects);
}
export async function detectGuild() {
    guild = await readGuild();
    if (guildMode && 'serviceWorker' in navigator)
        void navigator.serviceWorker.register('/sw.js',{updateViaCache:'none'}).catch(() => {});
}

export function ssoEntry(root:HTMLElement) {
    root.innerHTML = `<main class="login-screen dawn-login"><section class="login-story">
        <div class="brand"><span class="brand-mark"><img src="/assets/dayguild-mark.svg" alt=""></span><span class="brand-name">Dayguild</span></div>
        <div class="login-message"><span class="login-kicker">WORK WITH DAWN</span><h1>One workspace<br>for people<br>and agents.</h1>
        <p>Start a project, build your guild and review the work together.</p>
        <div class="dawn-login-art">${portrait('welcome')}</div></div>
        </section><section class="login-form-wrap"><div class="login-box">
        <div class="login-mobile-brand"><img src="/assets/dayguild-mark.svg" alt=""> Dayguild</div>
        <h2>Welcome to Dayguild</h2><p class="login-subtitle">${connectPending()?'Sign in to compare your Dayguild Connect code. If you did not open the app, close this page.':'Sign in to your Dayguild account or create one to get started.'}</p>
        <div class="login-form"><a class="btn primary" href="/guild/login?mode=login">Sign in ${icon('arrow')}</a>
        <a class="btn" href="/guild/login?mode=signup">Sign up</a></div>
        </div><small class="login-privacy"><a href="/site">Explore Dayguild ↗</a> · <a href="/guild/ideas/dayguild">Feature requests</a> · <a href="https://dayguild.com/docs/">Docs</a> · <a href="https://dayguild.com/privacy/">Privacy</a> · <a href="https://dayguild.com/terms/">Terms</a> · <a href="https://dayguild.com/imprint/">Imprint</a></small></section></main>`;
}

const link = (label:string, href:string) => `<a class="btn" href="${esc(href)}">${esc(label)}</a>`;
const submit = (label:string) => `<button class="btn primary" type="submit">${esc(label)}</button>`;
const action = (label:string, op:string, id='') =>
    `<button type="button" class="btn" data-guild-action="${esc(op)}" data-id="${esc(id)}">${esc(label)}</button>`;
const field = (label:string,control:string) => `<label class="field"><span>${esc(label)}</span>${control}</label>`;
const check = (name:string, label:string, value:boolean) =>
    `<label class="g-check"><input type="checkbox" name="${name}" ${value?'checked':''}>${esc(label)}</label>`;
const when = (at:string) => esc(new Date(at).toLocaleString());
const empty:Preference = {model:'', effort:''};

function modelFields(g:Guild, value:Preference=empty, profile='') {
    const models = g.assistant.models;
    const choices = models.map(m=>option(m.id,m.name||m.id,value.model)).join('');
    const stale = value.model && !models.some(m=>m.id===value.model) ? option(value.model,value.model+' (unavailable)',value.model) : '';
    return `<div class="g-model" data-profile="${esc(profile)}">
        ${field('Model',`<select name="model">${option('','Inherit',value.model)}${choices}${stale}</select>`)}
        ${field('Reasoning effort',`<select name="effort">${option(value.effort,value.effort,value.effort)}</select>`)}
        <small aria-live="polite"></small></div>`;
}
function updateModel(g:Guild, el:HTMLElement) {
    const id = el.dataset.profile;
    const inherited = id && g.profiles.find(p=>p.resourceId===id);
    const settings = [inherited||empty, id==='defaults'?empty:g.assistant];
    const model = $<HTMLSelectElement>('select[name=model]',el).value;
    const select = $<HTMLSelectElement>('select[name=effort]',el);
    const effort = select.value;
    const result = resolveModel(g.assistant.models,{model,effort},...settings);
    const efforts = result.model?.efforts || [];
    select.innerHTML = option('','Inherit',effort)+efforts.map(e=>option(e,e,effort)).join('')+
        (effort&&!efforts.includes(effort)?option(effort,effort+' (unavailable)',effort):'');
    $('small',el).textContent = result.unavailable ? 'This combination is unavailable. Choose a replacement.' :
        result.model ? [result.model.name||result.model.id,result.effort].filter(Boolean).join(' · ') : 'Runner defaults apply when available.';
    select.setCustomValidity(result.unavailable ? 'Select an available model and effort.' : '');
}

function setup(g:Guild) {
    const {step,answers,question}=g.setup;
    const labels=['Guild','Goal','Context','Project','Team','Acceptance criteria'];
    const review = step===6;
    return `<article class="g-card g-welcome">
        <div class="g-line dawn-progress"><strong>Set up with Dawn</strong><small>${step+1} of 7</small></div>
        <progress value="${step+1}" max="7"></progress>
        <div class="dawn-intro">
            <div class="dawn-art">${portrait(review?'review':step===0?'welcome':'question')}</div>
            <div><p>${review?'Here’s what I heard. You can still change any answer.':step===0?'Hi, I’m Dawn. Let’s set up your Guild together.':'A question from Dawn'}</p>
            <h2>${esc(step===4&&g.dawnCoordinates?'Which specialists should join your team? List roles with commas.':question)}</h2></div>
        </div>
        <form data-op="setup" autocomplete="off">
        ${review ? `<dl>${labels.map((l,i)=>`<dt>${l}</dt><dd>${esc(answers[i])}</dd>`).join('')}</dl>
            <p>Create this portfolio, project and team.${g.assistant.connected?'':' Connect a runner in Codex to start work.'}</p>` :
            field(labels[step]||'Answer',`<textarea required name="answer" rows="3" placeholder="${esc(['Your team name','Fix CSV exports','','CSV export',g.dawnCoordinates?'Developer, Reviewer':'Developer, Reviewer or Dawn only','Exported values with commas round-trip correctly.'][step])}">${esc(answers[step]??(step===0?g.name:''))}</textarea>`)}
        <div class="g-line">${step?action('Back','back'):''}${submit(review?'Create workspace':'Continue')}${link(g.assistant.connected?'Codex settings':'Connect Codex','#codex')}</div>
        <small>Each completed step is saved. Return to Dawn anytime.</small></form></article>`;
}

function projectLink(job:Guild['jobs'][number]){
    if(job.kind!=='chat'||!job.projectId||job.state!=='done')return '';
    return `<a class="btn primary" href="#base/${encodeURIComponent(job.projectId)}">${icon('folder')} Open ${esc(job.projectName||'project')}</a>`;
}

function runDecision(g:Guild,id:string) {
    return g.decisions?.find(d=>d.id===id)||g.decisionFollowups?.find(d=>d.id===id);
}
function jobCard(g:Guild, ctx:UIContext, job:Guild['jobs'][number]) {
    const agent = ctx.boot.resources.find(r=>r.id===job.agentId);
    const active = ['queued','running'].includes(job.state);
    const decision=runDecision(g,job.id);
    const recovering=job.recovery==='checking'||job.recovery==='waiting'||job.recovery==='held';
    const retry = !job.coordinationHeld&&!recovering&&!job.superseded&&!decision&&['failed','blocked','cancelled','uncertain'].includes(job.state);
    const thread=g.threads?.find(t=>t.id===job.conversationId);
    const reason=queueReason(g,job);
    const pickup=job.pickup;
    const stages=pickup?[['Claimed',pickup.claimedAt],['Worker received',pickup.receivedAt],['Worker ready',pickup.readyAt],['Codex started',pickup.turnStartedAt]]:[];
    return `<article class="g-card" data-run="${esc(job.id)}" tabindex="-1">
        <div class="g-line">${job.autonomyRole==='dawn'||!job.autonomyRole&&(job.agentId==='dawn'||job.kind==='chat')?portrait(jobExpression(job)):''}<strong>${esc(runAgent(job,agent?.name||job.kind))}</strong>
        ${thread?`<span class="g-tag">${esc(thread.name||'Untitled chat')}${thread.active?' · Current':''}</span>`:''}
        <span class="g-tag g-state-${esc(job.state)}">${esc(runLabel(job))}</span><small>Updated ${when(job.updatedAt||job.at)}</small></div>
        ${pickup?`<small>${stages.map(([label,at])=>at?`${label} <time datetime="${esc(at)}">${esc(new Date(at).toLocaleTimeString())}</time>`:'').filter(Boolean).join(' · ')}</small>`:''}
        ${job.model?`<small>${esc(job.model)}${job.effort?' · '+esc(job.effort)+' reasoning':''}</small>`:''}
        ${job.input&&!waiting(job)?`<p class="g-input">${esc(job.input)}</p>`:''}
        ${job.recoveryCount?`<small>Recovery attempt ${esc(job.recoveryCount)} of 3</small>`:''}
        ${job.recovery&&!job.coordinationHeld?`<p role="status">${esc(recoveryHint(job))}</p>`:''}
        ${recovering?action('Stop automatic recovery','cancel',job.id):''}
        ${reason?`<p role="status">${esc(reason)}</p>`:''}
        ${liveControls(job)}
        ${job.text&&!(job.question&&job.state==='running')?`<div class="g-text">${esc(job.text)}</div>`:''}
        ${activity(job)}
        <div class="g-line">${job.recordId?link('Open task','#record/'+encodeURIComponent(job.recordId)):''}
        ${job.waitingForBackground&&!job.coordinationHeld?link('Check Codex','#codex'):''}
        ${decision||job.question&&!job.question.approval&&!job.pending?link(decision?.followup||job.followup?'View follow-up':'Answer in Decisions','#decisions/'+encodeURIComponent(job.id)):''}
        ${projectLink(job)}
        ${active?action(job.interactive&&job.state==='running'?'Interrupt run':'Cancel','cancel',job.id):''}
        ${job.state==='review'&&!job.superseded?action('Approve','approve',job.id):''}</div>
        ${correctionForm(job)}
        ${retry&&job.kind==='task'?`<details><summary>Run settings & retry</summary>
          <form data-op="retry" data-id="${esc(job.id)}">${modelFields(g,empty,job.agentId)}${submit('Retry')}</form></details>`:''}
    </article>`;
}
const waiting=(job:Guild['jobs'][number])=>job.state==='running'&&!!job.question;
function questions(g:Guild,ctx:UIContext){
    return g.jobs.filter(j=>waiting(j)&&j.kind!=='chat').map(j=>j.followup?
        `<a class="btn" href="#decisions/${encodeURIComponent(j.id)}">View follow-up in Decisions</a>`:jobCard(g,ctx,j)).join('');
}
function runs(g:Guild,ctx:UIContext,page:string,expanded?:Set<string>){
    if(page!=='dawn'&&page!=='dawn/chat')return g.jobs.filter(j=>!waiting(j)&&!['chat','task'].includes(j.kind)).slice(0,6).map(j=>jobCard(g,ctx,j)).join('');
    const tasks=g.jobs.filter(j=>!waiting(j)&&j.kind==='task');
    const active=(job:Guild['jobs'][number])=>job.state==='running';
    const queue=(job:Guild['jobs'][number])=>job.state==='queued';
    const queuedTasks=tasks.filter(j=>queue(j)&&!j.coordinationHeld).sort((a,b)=>(a.queuePosition||0)-(b.queuePosition||0));
    const card=(j:Guild['jobs'][number])=>jobCard(g,ctx,j);
    const past=tasks.filter(j=>!active(j)&&!queue(j));
    const current=past.filter(j=>!j.superseded||runDecision(g,j.id));
    const recovering=current.filter(j=>j.recovery==='waiting'||j.recovery==='held'||j.recovery==='checking'||j.recovery==='limit');
    function group(name:string,heading:string,items:Guild['jobs']) {
        if(!items.length)return '';
        const rows=items.length<=2?items.map(card):items.map(job=>{
            const agent=runAgent(job,ctx.boot.resources.find(r=>r.id===job.agentId)?.name||'Agent');
            return `<details class="g-run-row" data-panel="job-${esc(job.id)}" data-expand-run="${esc(job.id)}">
              <summary><strong>${esc(job.input)}</strong>
              <small>${esc(agent)} · ${esc(runLabel(job))} · ${when(job.updatedAt||job.at)}</small></summary>
              ${expanded?.has(job.id)?card(job):''}</details>`;
        });
        return `<details class="g-history" data-panel="${name}"><summary>${heading}<span>${items.length}</span></summary>
            <div class="g-stack">${rows.join('')}</div></details>`;
    }
    if(page==='dawn/chat'){
        // Keep archived and unbound receipts outside the selected conversation.
        const available=new Set(g.threads?.filter(t=>!t.archived).map(t=>t.id));
        return group('previous','Earlier chats and receipts',g.jobs.filter(j=>j.kind==='chat'&&!available.has(j.conversationId||'')));
    }
    const totals=g.jobCounts?.task;
    const total=totals?Object.values(totals).reduce((a,b)=>a+b,0):tasks.length;
    return `<section class="g-stack" data-panel="assignments" tabindex="-1"><h2>Agent assignments</h2>
        ${tasks.length?'':'<p class="g-empty">Assign an open issue to an agent to follow its progress here.</p>'}
        ${total>tasks.length?`<small>Showing ${tasks.length} of ${total} task runs, including active work.</small>`:''}
        ${tasks.filter(active).map(card).join('')}
        ${group('queued','In the queue',queuedTasks)}
        ${group('held','Specialist needed',tasks.filter(j=>queue(j)&&j.coordinationHeld))}
        ${group('recovery','Automatic recovery',recovering)}
        ${group('review','Ready for review',current.filter(j=>j.state==='review'))}
        ${group('attention','Blocked',current.filter(j=>j.state==='blocked'&&!recovering.includes(j)))}
        ${group('issues','Failed or uncertain',current.filter(j=>['failed','uncertain'].includes(j.state)&&!recovering.includes(j)))}
        ${group('history','Past assignments',past.filter(j=>j.superseded&&!runDecision(g,j.id)||!['review','blocked','failed','uncertain'].includes(j.state)))}
        ${lessonHistory(g)}
        </section>`;
}
function dawn(g:Guild,ctx:UIContext,next:string) {
    const ready = g.assistant.connected && g.assistant.online;
    const showWork=g.setup.done||g.jobs.some(j=>j.kind==='task'||j.kind==='chat')||globalThis.location?.hash==='#dawn/activity';
    const onboarding=g.owner&&!g.setup.done&&!ctx.boot.bases.length;
    return `${onboarding?quickSetup(g,setup(g)):''}
        <p data-stale-runs role="alert" hidden>Live updates are interrupted. Reconnecting…</p>
        <div data-dawn-next>${next}</div>
        ${showWork?assignForm(g,ctx):''}
        ${showWork?activityPanel:''}
        <div class="g-stack g-dawn-main">
        ${g.assistant.delegated?'':`<a class="decision-call" href="#decisions" data-decision-call ${decisionCount(g)?'':'hidden'}>
            ${icon('decisions')}<strong>Decisions</strong><span data-decision-total>${decisionCount(g)}</span><span>Review questions</span>${icon('arrow')}</a>`}
        <div class="g-stack" data-questions>${questions(g,ctx)}</div>
        ${g.setup.done&&g.memoryChoice===''?memoryPanel(g,true):''}
        <div class="g-stack g-feed" data-runs>${runs(g,ctx,'dawn')}</div>
        </div><aside class="g-stack g-dawn-aside"><div data-decisions></div><article class="g-card g-overview" data-overview>${runOverview(g)}</article>
        ${ready?'':`<article class="g-card">${g.assistant.paired?deviceStatus(g)||'<p>Your runner is disconnected. Check its status in Codex.</p>':connectSetup(g)}${link('Open Codex','#codex')}</article>`}
        <article class="g-card"><h3>${esc(g.name)}</h3>
        <p>${ready?'Runner connected':g.assistant.paired?'Waiting for connection':'No runner paired'} · ${g.assistant.background?'Background work on':'Background work off'}</p>
        ${link('Your guild','#guild')}${link('Agent profiles','#specialists')}${link('Notifications','#notifications')}</article></aside>`;
}

function external(origin:string, path:string, label:string, primary=false) {
    return origin?`<a class="btn${primary?' primary':''}" target="_blank" rel="noopener noreferrer" href="${esc(new URL(path,origin).href)}">${esc(label)} ↗</a>`:'';
}

function noteContents(note:MemoryNote) {
    return `<div class="g-note"><h3>${esc(note.topic)}</h3>
        <small>${esc(note.project)} · Revision ${esc(note.revision)}</small>
        <pre tabindex="0" aria-label="Note contents">${esc(note.body)}</pre></div>`;
}

function sharingNotice(g:Guild) {
    return `<p>Dayguild sends this snapshot to your model with your Dawn chats and agent tasks in <strong>${esc(g.name)}</strong>. Team members may see task results that include details from the note.</p>
        <small>You can share one note per guild. Changes in Rembero don’t sync automatically. Changing the shared note starts a fresh conversation list. Replacing or removing a note affects future turns only. Previous responses and task history remain.</small>`;
}

function reviewNote(g:Guild,note?:MemoryPreview) {
    if(!note)return `<article class="g-card"><h2>Note preview unavailable</h2>
        <p>This link may have expired or been used. Check your account and guild, then choose the note again.</p>
        ${action('Return to Your guild','memory-cancel')}</article>`;
    return `<article class="g-card g-memory">
        <h2>Share this note with Dawn in ${esc(g.name)}?</h2>
        <p>Review the full note before sharing. Leave out secrets and anything your team shouldn’t see.</p>
        ${noteContents(note)}
        ${g.memoryNote?`<p>This replaces your current snapshot of <strong>${esc(g.memoryNote.topic)}</strong>.</p>`:''}
        ${sharingNotice(g)}
        <div class="g-line"><button type="button" class="btn primary" data-guild-action="memory-save">${g.memoryNote?'Replace and share snapshot':'Share snapshot in this guild'}</button>
        ${action('Cancel','memory-cancel')}</div>
        <small>Preview expires in five minutes. Cancel to leave your current sharing unchanged.</small>
    </article>`;
}

function memoryPanel(g:Guild, invitation=false) {
    const ledger=trustedUrl(g.ledgerUrl);
    const connected=g.memoryChoice==='connected';
    const shared=g.memoryNote;
    const plugin=connected&&ledger?`<article class="g-card g-memory">
        <div class="g-line"><h2>Rembero for standalone Codex</h2><span class="g-tag">Account connected</span></div>
        <p>This plugin works in your own Codex app. With a matching Codex profile, your agents can also use its tools under your account permissions.</p>
        <ol><li>Download the plugin and extract the ZIP.</li>
        <li>In Codex, open Plugins, add the extracted folder as a local marketplace and install Rembero.</li>
        <li>Sign in with Dayguild when prompted. Review the project permissions, then start a new chat.</li></ol>
        <div class="g-line">${external(ledger,'/static/rembero.zip','Download plugin')}${external(ledger,'/app','Open Rembero')}</div>
        <details><summary>MCP endpoint</summary><code>${esc(new URL('/mcp',ledger).href)}</code></details>
        </article>`:'';
    if((connected&&ledger)||shared)return `<article class="g-card g-memory">
        <h2>Project memory for Dawn</h2>
        ${shared?`<details><summary>Sharing “${esc(shared.topic)}” · Revision ${esc(shared.revision)}</summary>${noteContents(shared)}</details>${sharingNotice(g)}`:
        '<p>Choose one Rembero note to help Dawn and your agents remember project decisions. You’ll review it here before sharing anything with your model.</p>'}
        <div class="g-line">${connected?external(ledger,'/dayguild/notes',shared?'Replace snapshot':'Choose a note for Dawn',true):''}
        ${shared?action('Stop sharing','memory-clear'):''}</div></article>${plugin}`;
    if(!ledger)return '';
    return `<article class="g-card g-memory" data-memory-invitation>
        <div class="dawn-intro">
            <div class="dawn-art"><img src="/assets/dawn-brain.png" width="160" height="160" alt=""></div>
            <div><small>Optional project memory</small>
            <h2>Want to give me and the others a super brain?</h2></div>
        </div>
        <p>Rembero keeps project notes. Choose one to share with me and your agents so we can remember a design decision or a fix that worked.</p>
        <p class="g-memory-privacy">If you approve, Dayguild shares your name, verified email and account ID with Rembero. Connecting your account alone shares no notes. You choose a note and review it here before sharing it with your model.</p>
        <p>New to Rembero or already linked? Connect with Dayguild. If you have a separate Rembero account, sign in there first and choose <strong>Settings → Link Dayguild</strong>. Both accounts need the same verified email. Connecting here won’t merge them.</p>
        <div class="g-line">${external(ledger,'/dayguild/connect','Connect Rembero',true)}
            ${external(ledger,'/settings','Link an existing account')}
            ${invitation?action('Not now','memory-skip'):''}</div>
        ${invitation?'<small>You can always connect later in Your guild.</small>':''}
    </article>`;
}

export function accountSecurity(g:Guild) {
    const accounts=trustedUrl(g.accounts||'');
    if(!accounts)return '<p>Dayguild Accounts is unavailable. Contact your administrator.</p>';
    return `<article class="g-card">
        <h3>Passkeys and two-factor authentication</h3>
        <p>Add a passkey to sign in with your device, or set up an authenticator app (TOTP) for a second step when you use your password.</p>
        <p>In Dayguild Accounts, enter your current password and choose <strong>Add passkey</strong> or <strong>Set up authenticator</strong>.</p>
        <div class="g-line">${external(accounts,'/settings','Open account security',true)}</div>
    </article>`;
}

function invitation(ctx:UIContext) {
    const projects=ctx.boot.bases.filter(b=>b.kind==='project'&&!b.paused&&!b.archived);
    const target=globalThis.location?.hash?.split('/')[1];
    // A stale project link must never turn into a full-Guild invitation.
    const scope=target||(projects.length===1?projects[0].id:'');
    const options=projects.map(p=>option(p.id,'Project reviewer · '+p.name,scope)).join('');
    return `<form data-op="invite" class="pr-invite">
        <h3>Invite a member</h3>
        ${field('Access',`<select name="projectId" required><option value="">Choose access</option>${options}${option('/','Guild editor',scope)}</select>`)}
        <div data-reviewer-scope>
            <p>Reviewers can file issues, comment, review media and download builds in this project. They can’t edit existing issues or start agents.</p>
            ${check('sourceAccess','Also allow published source files and code diffs',false)}
        </div>
        <p data-editor-scope>Editors can work across the Guild, subject to your access policy. Choose a project reviewer to limit access to one project.</p>
        ${field('Guest email','<input required type="email" name="email" autocomplete="off">')}${submit('Send invitation')}
    </form>`;
}
function syncInvitation(form:HTMLFormElement) {
    const scope=$<HTMLSelectElement>('select[name=projectId]',form).value;
    const reviewer=!!scope&&scope!=='/';
    $<HTMLElement>('[data-reviewer-scope]',form).hidden=!reviewer;
    $<HTMLElement>('[data-editor-scope]',form).hidden=scope!=='/';
    $<HTMLInputElement>('[name=sourceAccess]',form).checked=false;
}
function members(g:Guild,ctx:UIContext) {
    const role=(m:Guild['members'][number])=>g.owner&&m.reviewerProjectId?
        'Reviewer · '+(ctx.boot.bases.find(b=>b.id===m.reviewerProjectId)?.name||'Unavailable project')+(m.sourceAccess?' · Source files included':''):m.role;
    return `<div class="g-stack">
        <article class="g-card"><h2>${esc(g.name)}</h2>
        <p>${g.limits.unlimited?'No public beta plan limits':`Guild limits · ${esc(g.limits.portfolios)} portfolios · ${esc(g.limits.projects)} projects · ${esc(g.limits.guests)} guests`}</p>
        ${g.owner?`<form data-op="rename">${field('Guild name',`<input name="name" required value="${esc(g.name)}">`)}${submit('Rename guild')}</form>`:''}
        </article>
        <article class="g-card"><div class="g-line"><h2>Members</h2>${link('Connected hosts','#hosts')}</div>
        ${g.members.map(m=>`<div class="g-line"><strong>${esc(m.name)}</strong> ${esc(m.email)}<small>${esc(role(m))}</small>
        ${g.owner&&m.id!==g.userId&&m.role!=='owner'?action('Remove','remove',m.id):''}</div>`).join('')}
        ${g.owner?invitation(ctx):''}
        </article>
        ${memoryPanel(g)}</div>
        <aside class="g-stack">${accountSecurity(g)}<article class="g-card"><h3>Feature requests</h3>
        <p>Suggest a feature or vote on an idea with your Dayguild account.</p>
        <a href="/guild/ideas/dayguild">Dayguild</a> · <a href="/guild/ideas/rembero">Rembero</a>
        </article><article class="g-card"><h3>Switch guilds</h3>
        ${g.canCreateGuild?`<form data-op="create">${submit('Create another Guild')}</form>`:''}
        ${g.guilds.map(item=>item.id===g.id?`<strong>${esc(item.name)} · Current</strong>`:action(item.name,'switch',item.id)).join('')}
        </article></aside>`;
}

function runnerInstructions(g:Guild) {
    const links=standaloneDownloads(g);
    return `${tokenSetup(g)}
        ${links?`<details><summary>Standalone worker · macOS or Linux</summary>
        <p>For a standalone worker, first install Codex CLI 0.180.0.</p>
        <div class="g-line">${links}</div>
        <p>Open a terminal in the download folder. Run these commands, type yes and enter the token only at the hidden prompt.</p>
        <pre>chmod 700 ./dayguild-worker
./dayguild-worker pair ${esc(location.origin)}</pre>
        <p>When the background service starts, close the terminal and return here to sign in. To restart later, use <code>./dayguild-worker resume</code>.</p></details>`:''}
        <details><summary>Manual setup on a private VM</summary>
        <p>Use a dedicated non-root user and install Codex CLI 0.180.0. Run <code>go build -o dayguild-worker ./cmd/dayguild-worker</code> from the Dayguild source. Create an empty private state folder with mode 0700 and a token file with mode 0600. Configure these settings in your service manager and run <code>./dayguild-worker</code> as a persistent service.</p>
        <pre>DAYGUILD_URL=${esc(location.origin)}
DAYGUILD_TOKEN_FILE=/absolute/path/token
DAYGUILD_STATE=/absolute/path/state
DAYGUILD_MODE=byos
DAYGUILD_CONSENT=yes</pre></details>`;
}

function deviceStatus(g:Guild) {
    const a=g.assistant;
    const url=trustedUrl(a.device?.url||'',true);
    if(a.mode!=='byos')return '';
    const runner=g.runnerReports?.find(r=>r.signingIn);
    if(a.device&&url)return `<p>${runner?'Runner '+esc(runner.pairing)+' · ':''}Approve only a sign-in you requested. Enter this short-lived code at OpenAI.</p>
        <strong class="g-device-code">${esc(a.device.code)}</strong>
        <a class="btn primary" data-openai-device target="_blank" rel="noopener noreferrer" href="${esc(url)}">Sign in with ChatGPT ↗</a>`;
    if(a.device)return '<p role="alert">This verification URL is unavailable. Request another code when this one expires.</p>';
    if(!a.online)return '<p>Waiting for your computer. Open Dayguild Connect to start the background service. This page checks for updates automatically.</p>';
    if(g.jobs.some(j=>j.kind==='login'&&['queued','running'].includes(j.state)))return '<p>Waiting for the runner to sign in…</p>';
    if(a.connected&&g.runnerReports?.some(r=>!r.connected))
        return g.runnerReports.some(r=>r.loginTarget)
            ?'<p>Choose the runner to sign in. Other runners stay connected and keep their settings.</p>'
            :'<p>Open Dayguild Connect on the computer that needs sign-in. Its button will appear here when it checks in.</p>';
    if(a.connected)return '<p>ChatGPT connected. Keep a signed-in computer awake while using Dawn.</p>'+link('Return to Dawn','#dawn');
    return '<p>Disconnected or code expired. Choose Sign in with ChatGPT for a new code. Check your OpenAI account settings if device sign-in is unavailable.</p>';
}

function updatePairing(g:Guild) {
    const status=document.querySelector<HTMLElement>('[data-pairing-status]');
    if(status&&status.innerHTML!==deviceStatus(g))status.innerHTML=deviceStatus(g);
}
function pairingToken(token:string,g:Guild) {
    const d = dialog('Pair your runner',`<div class="g-stack"><strong>Save this token now. It appears only once.</strong>
        <input aria-label="Runner token" readonly type="password" autocomplete="off">
        <button type="button" class="btn">Reveal token</button>
        <div class="g-stack" data-pairing-status aria-live="polite">Waiting for your worker…</div>
        <details><summary>Download & setup instructions</summary>${runnerInstructions(g)}</details></div>`);
    const input = $<HTMLInputElement>('input',d.body);
    input.value = token;
    $('button',d.body).onclick = event => {
        input.type = input.type==='password'?'text':'password';
        (event.currentTarget as HTMLElement).textContent=input.type==='password'?'Reveal token':'Hide token';
        input.select();
    };
    d.el.addEventListener('close',()=>{input.value='';},{once:true});
}
function codexConnection(g:Guild) {
    const a=g.assistant,runners=g.runnerReports||[];
    const multiple=runners.length>1;
    const signingIn=g.jobs.some(j=>j.kind==='login'&&['queued','running'].includes(j.state));
    const login=!a.connected||a.pendingSignIn||runners.some(r=>!r.connected);
    const signIn=multiple&&a.connected?runners.filter(r=>!r.connected&&r.online&&r.loginTarget)
        .map(r=>action('Sign in with ChatGPT · Runner '+r.pairing+(r.installationHint?' · '+r.installationHint:''),'login',r.loginTarget)).join('')
        :action('Sign in with ChatGPT','login');
    const status=multiple?runners.filter(r=>r.online).length+' of '+runners.length+' online':a.paired?(a.online?'Online':'Offline'):'Unpaired';
    const account=multiple?runners.filter(r=>r.connected).length+' of '+runners.length+' runners signed in':
        (a.mode==='byok'?'Hosted runner':'Personal runner')+' · '+(a.connected?'Authorized':'Awaiting authorization');
    return `<div class="g-line"><h2>Connect Codex</h2><span class="g-tag">${status}</span>${link('Connected hosts','#hosts')}</div>
        ${a.paired?`<p>${account}</p>${deviceStatus(g)}
        <div class="g-line">${login&&!a.device&&!signingIn&&a.mode==='byos'?signIn:''}
        ${!signingIn&&!a.device?action('Check connection','status'):''}${a.connected||a.device?action(multiple?'Disconnect all':'Disconnect','disconnect'):''}${action(multiple?'Unpair all':'Unpair','unpair')}</div>`:''}`;
}

function codex(g:Guild,ctx:UIContext) {
    const a = g.assistant;
    const release=a.paired&&a.mode==='byos'?platformSetup(g):'';
    return `<div class="g-stack">
        <article class="g-card"><div class="g-stack" data-codex-connection>${codexConnection(g)}</div>
        ${a.paired?`
            ${release?`<details><summary>Download Dayguild Connect 2 and Studio</summary>
            <p>Finish any active runs and quit Connect. Extract the new download into your private installation folder. Open Connect, then choose Check connection here. Your existing pairing stays on this computer. The updated runner lets agents use connected tools in the matching Codex profile, including for background work.</p>
            <div class="g-platforms">${release}</div></details>`:''}
            ${a.mode==='byos'?`<details><summary>Add another runner</summary>
            <p>Open Dayguild Connect on another computer you control and confirm its code. Existing runners stay paired. All runners share your background work setting.</p>
            <div class="g-platforms">${platformSetup(g,false)}</div>
            <details><summary>Advanced · Manual runner configuration</summary>${runnerInstructions(g)}
            <form data-op="pair" autocomplete="off">
            <input type="hidden" name="mode" value="byos">
            <input type="hidden" name="addRunner" value="yes">
            <label class="g-check"><input type="checkbox" required>I control this runner and authorize it to process my work.</label>
            ${submit('Create additional pairing token')}</form></details></details>`:''}
            <div data-codex-usage>${usageWindows(g)}</div>`:
            `<p>Each member connects their own account. Messages, task context and instructions go to your runner and OpenAI. Usage applies to the account you choose.</p>
            ${connectSetup(g)}
            <details class="g-method"><summary>Advanced · Run on my machine with a pairing token</summary>
            <p>Create a pairing token below if you prefer to pair manually. Use a computer or private VM you control. It stores your sign-in and thread history and must stay online for assignments.</p>
            ${runnerInstructions(g)}
            <form data-op="pair" autocomplete="off">
            <input type="hidden" name="mode" value="byos">
            ${check('pairBackground','Run new and existing open agent assignments using my ChatGPT allowance',g.pairBackground!==false)}
            <label class="g-check"><input type="checkbox" required>I control this runner and authorize it to process my work.</label>
            ${submit('Create pairing token')}</form></details>
            <details class="g-method"><summary>Run on Dayguild · API key</summary>
            <p>Dayguild hosts your runner. Your key is sent to Dayguild for runner use. OpenAI bills API usage separately from your ChatGPT subscription.</p>
            <form data-op="pair" autocomplete="off">
            <input type="hidden" name="mode" value="byok">
            ${field('OpenAI API key','<input type="password" name="apiKey" required autocomplete="off" spellcheck="false">')}
            ${check('pairBackground','Run new and existing open agent assignments using my paid API usage',g.pairBackground!==false)}
            <label class="g-check"><input type="checkbox" required>I authorize Dayguild to use my API key for this runner.</label>
            ${submit('Run on Dayguild')}</form></details>`}
        </article>
        <div class="g-stack" data-runner>${runnerTools(g)}${executionSettings(g,ctx.boot.bases)}</div>
        <article class="g-card"><h2>My Codex defaults</h2>
        <div data-runner-scope>${defaultsScope(g)}</div>
        <form data-op="config">
        ${modelFields(g,a,'defaults')}
        <p>With background work on, an eligible runner automatically starts new and waiting assignments. It receives task details and uses your connected account.</p>
        ${check('background','Allow background work on assignments',a.background)}
        ${delegationFields(g)}
        ${submit('Save defaults')}</form></article>
        </div><aside class="g-stack"><article class="g-card"><h3>Run preferences</h3>
        <p>A one-time setting overrides the agent profile. Unset fields inherit your Codex defaults. If reasoning is unset everywhere, Dayguild uses the selected model’s default.</p>
        ${link('Agent profiles','#specialists')}${a.connected&&a.online&&a.mode==='byos'?'':link('Return to Dawn','#dawn')}</article>
        <div class="g-stack" data-runs>${runs(g,ctx,'codex')}</div></aside>`;
}
function profiles(g:Guild,ctx:UIContext) {
    const agents=ctx.boot.resources.filter(r=>r.kind==='agent'&&!r.archived);
    const resources=[agents.find(r=>r.id==='dawn')||{id:'dawn',name:'Dawn',role:''},...agents.filter(r=>r.id!=='dawn')];
    const coordination=g.owner?`<article class="g-card"><h2>Task assignment</h2>
        <form data-op="coordination">
        ${check('enabled','Keep Dawn as coordinator only',g.dawnCoordinates===true)}
        <p>Specialists take new agent tasks across this Guild. Dawn still handles conversations and decisions.</p>
        <p>Existing assignments stay in place. Tasks assigned to Dawn will need a new assignee before the next run.</p>
        ${resources.length===1?'<p>Add a specialist in <a href="#resources">Resources</a> to take new tasks.</p>':''}
        ${submit('Save task assignment')}</form></article>`:'';
    const hiring=g.owner?`<article class="g-card"><h2>Virtual hiring</h2>
        <form data-op="hiring">
        ${check('enabled',g.assistant.delegated?'Allow Dawn to hire virtual agents automatically':'Allow Dawn to propose virtual agents',g.hiringEnabled===true)}
        <p>${g.assistant.delegated?'You delegated reviews to Dawn. When a role is missing, Dawn can create one shared specialist per eligible assignment, including current proposals, without asking you. Agents get no extra access.':'Dawn can propose a missing specialist in <a href="#decisions">Decisions</a>. Each hire needs your approval unless you also <a href="#codex/defaults">delegate reviews to Dawn</a>.'}</p>
        ${submit('Save hiring settings')}</form></article>`:'';
    return `<div class="g-stack">${coordination}${hiring}${resources.map(r=>{
        const profile = g.profiles.find(p=>p.resourceId===r.id);
        return `<article class="g-card"><div class="g-line">${r.id==='dawn'?portrait('welcome'):''}<h2>${esc(r.name)}</h2><span class="g-tag">${profile?'Configured':'Defaults'}</span></div>
        ${r.role?`<p>${esc(r.role)}</p>`:''}
        <form data-op="profile" data-id="${esc(r.id)}">
        ${field('Instructions',`<textarea rows="4" name="instructions">${esc(profile?.instructions)}</textarea>`)}
        ${modelFields(g,profile)}${submit('Save profile')}</form></article>`;
    }).join('')}</div>
    <aside class="g-card"><h3>Assign a specialist</h3><p>Create an agent in Resources, then save its profile here. Choose the agent in a task’s assignee field. Follow the run in Dawn.</p>
    ${link('Resources','#resources')}${link('Codex defaults','#codex')}${link('View work','#dawn')}</aside>`;
}

function notifications(g:Guild) {
    const available = !!g.pushKey && 'PushManager' in window && 'Notification' in window && 'serviceWorker' in navigator;
    return `<div class="g-stack" data-notification-feed>${notificationFeed(g)}</div><aside class="g-card"><h3>Delivery</h3><form data-op="preferences">
        ${check('emailEnabled','Email updates',g.emailEnabled)}${submit('Save preferences')}</form>
        <h3>Push notifications</h3><p>Only a generic activity alert appears on your lock screen. Use your browser’s install menu or Add to Home Screen on iPhone.</p>
        ${nativeAvailable()?action(nativeEnabled()?'Disable on this device':'Enable on this device','native'):available?`<div data-push>${action('Enable on this device','enable')}</div>`:'<small>Push is unavailable here. You can still read updates in Dayguild.</small>'}</aside>`;
}

async function pushSubscription(key:string,enable:boolean) {
    if(enable && await Notification.requestPermission()!=='granted') throw new Error('Allow notifications in browser settings to enable push.');
    const registration = await navigator.serviceWorker.getRegistration('/');
    if(!registration?.active) throw new Error('Service worker unavailable. Reload to try again.');
    const manager = registration.pushManager;
    const previous = await manager.getSubscription();
    if (!enable) {
        if(previous) {
            await request('/guild/push','POST',{endpoint:previous.endpoint,remove:true});
            await previous.unsubscribe();
        }
        return;
    }
    const sub = previous || await manager.subscribe({userVisibleOnly:true,applicationServerKey:key});
    const {endpoint,keys} = sub.toJSON();
    try { await request('/guild/push','POST',{endpoint,keys}); }
    catch (error) {
        if (!previous) await sub.unsubscribe();
        throw error;
    }
}

let refreshCurrent:(()=>void)|undefined;
let version = 0;
let busy = false;
let pausedProjects:ReadonlySet<string> = new Set();
let resumePolling:((immediate?:boolean)=>void)|undefined;
function updateBadge(g:Guild) {
    updateAttention(g);
    updateWorkStatus(g);
    updateDecisionBadges(g);
    const count = g.notifications.filter(n=>!n.read).length;
    const badge = document.querySelector<HTMLElement>('[data-unread]');
    if (badge) {
        badge.textContent = count?String(count):'';
        badge.hidden = !count;
    }
}
export function refreshProjectVisibility(paused:ReadonlySet<string>) {
    if (!guild) return;
    pausedProjects = paused;
    version++;
    // Drop cached tasks synchronously, including any open live forms. Do not
    // blank unrelated chat drafts while waiting for the next private snapshot.
    const hidden = new Set(guild.jobs.filter(j=>paused.has(j.projectId||'')).map(j=>j.id));
    for (const row of document.querySelectorAll<HTMLElement>('[data-run], [data-expand-run]')) {
        if (hidden.has(row.dataset.run || row.dataset.expandRun || '')) row.remove();
    }
    guild = {...visibleGuildWork(guild, paused), assignmentCounts:undefined};
    updateBadge(guild);
    refreshCurrent?.();
    resumePolling?.(true);
    window.dispatchEvent(new Event('guild-refresh-activity'));
}
export function watchGuild() {
    if (!guild) return;
    updateBadge(guild);
    window.addEventListener('legacy-decision-saved',e=>{
        if(guild)forgetDecision(guild,(e as CustomEvent<string>).detail);
    });
    let timer:number;
    async function poll() {
        const ticket = version;
        try {
            if (document.hidden || busy || !guild) return;
            const next = await readGuild();
            if (!next || ticket!==version) return;
            const warning=document.querySelector<HTMLElement>('[data-stale-runs]');
            if(warning)warning.hidden=true;
            updateBadge(next);
            updatePairing(next);
            if (JSON.stringify(guild)!==JSON.stringify(next)) {
                guild = next;
                window.dispatchEvent(new Event('guild-activity'));
                refreshCurrent?.();
            }else if(document.querySelector('[data-codex-usage]'))refreshCurrent?.(); // Report ages and usage windows change with time.
        } catch {
            const warning=document.querySelector<HTMLElement>('[data-stale-runs]');
            if(warning&&ticket===version)warning.hidden=false;
            if(ticket===version)updateWorkStatus();
        }
        finally {
            const pending = guild?.jobs.some(j=>['running','queued'].includes(j.state)) || guild?.assistant.device ||
                guild?.runnerReports?.some(r=>r.pending&&r.online) ||
                (location.hash==='#codex'&&guild?.assistant.paired&&!guild.assistant.online);
            if(guild&&ticket===version)timer=window.setTimeout(poll,pending?1800:document.querySelector('[data-work-activity], .needs, [data-codex-usage]')?5000:30000);
        }
    }
    resumePolling=(immediate=false)=>{clearTimeout(timer);timer=window.setTimeout(poll,immediate?0:guild?.jobs.some(j=>j.state==='running'||j.state==='queued')?1200:5000);};
    window.addEventListener('guild-refresh-activity',()=>{
        if(!guild||busy||document.hidden)return;
        version++;
        clearTimeout(timer);
        timer=window.setTimeout(poll,100);
    });
    document.addEventListener('visibilitychange',()=>{
        if (!document.hidden && guild && !busy) {
            version++;
            clearTimeout(timer);
            void poll();
        }
    });
    resumePolling();
}

export async function mountGuild(page:string,ctx:UIContext,root:HTMLElement,signal:AbortSignal) {
    version++;
    resumePolling?.();
    const current = await readGuild(signal);
    if (!current || signal.aborted) return;
    guild = current;
    if(page==='sources'){
        updateBadge(current);
        await mountProjectWorkspaces(root,ctx,current,signal);
        return;
    }
    if(page==='attention'){
        updateBadge(current);
        const refresh=mountAttention(root,current,signal);
        refreshCurrent=()=>{if(guild&&!signal.aborted)refresh(guild);};
        signal.addEventListener('abort',()=>{refreshCurrent=undefined;},{once:true});
        return;
    }
    if(page==='hosts'){
        updateBadge(current);
        mountHosts(root,current,signal);
        return;
    }
    let review = page==='codex'&&connectPending()?await connectReview(current,ctx.boot.user.email,signal):'';
    const stage=page==='guild'?stagedNote(current):undefined;
    const note=await stage?.result;
    if(signal.aborted)return;
    let expiry:number|undefined;
    if(stage&&stage===noteReview){
        review=reviewNote(current,stage.until>Date.now()?note:undefined);
        if(note&&stage.until>Date.now()){
            expiry=window.setTimeout(()=>{
                if(!signal.aborted&&noteReview===stage){
                    discardNoteReview();
                    review=reviewNote(current);
                    draw(current);
                }
            },stage.until-Date.now());
            signal.addEventListener('abort',()=>clearTimeout(expiry),{once:true});
        }
    }
    const decisions=(page==='dawn'||page==='decisions')&&ctx.boot.bases.some(b=>!b.paused&&b.types?.includes('decision'))?await pendingDecisions(signal,page==='decisions').catch(error=>{
        if(!signal.aborted)toast(errorMessage(error),'error');
        return [];
    }):[];
    if(signal.aborted)return;
    if(page==='dawn'||page==='decisions')rememberRecords(current,ctx,decisions);
    if(page==='decisions'){
        updateBadge(current);
        const refresh=mountDecisionInbox(root,ctx,current,decisions,signal);
        refreshCurrent=()=>{if(guild&&!signal.aborted)refresh(guild);};
        signal.addEventListener('abort',()=>{refreshCurrent=undefined;},{once:true});
        return;
    }
    let shown = current;
    const queue=homeQueue();
    const nextAction=(g:Guild)=>g.assistant.delegated?queue.render(g):attentionCall(g);
    const expanded=new Set<string>();
    let sentId='';
    function clearSentNotice(g:Guild){
        if(sentId&&g.jobs.some(j=>j.id===sentId)){
            root.querySelector('[data-receipt]')?.replaceChildren();
            sentId='';
        }
    }
    function returnToChat(){
        root.querySelector('.dawn-chat')?.scrollIntoView({block:'start'});
    }
    function draw(g:Guild) {
        shown = g;
        updateBadge(g);
        const body = review || (page==='account'?accountSecurity(g):page==='guild'?members(g,ctx):page==='notifications'?notifications(g):
            page==='dawn'?dawn(g,ctx,nextAction(g)):
            page==='dawn/chat'?`${dawnChat(g,modelFields(g,empty,'dawn'))}<div class="g-stack g-feed" data-runs>${runs(g,ctx,page)}</div>`:
            page==='codex'?codex(g,ctx):profiles(g,ctx));
        const activity=root.querySelector<HTMLElement>('[data-work-activity]');
        root.innerHTML = `<section class="guild-ui${page==='dawn/chat'?' dawn-page':page==='dawn'?' dawn-status':''}">${body}</section>`;
        const invite=root.querySelector<HTMLFormElement>('form[data-op=invite]');
        if(invite)syncInvitation(invite);
        if(page==='dawn/chat')bindChat(root,signal,g);
        if(page==='dawn'&&!activity&&globalThis.location?.hash==='#dawn')root.scrollTop=0;
        if(activity)root.querySelector('[data-work-activity]')?.replaceWith(activity);
        else if(page==='dawn')mountWorkActivity(root,g,ctx,signal);
        const box=root.querySelector<HTMLElement>('[data-decisions]');
        if(box){
            mountDecisions(box,ctx,decisions);
        }
        clearSentNotice(g);
        root.querySelectorAll<HTMLElement>('.g-model').forEach(el=>updateModel(g,el));
        const container = root.querySelector<HTMLElement>('[data-push]');
        if (container && g.pushEnabled) {
            void navigator.serviceWorker.getRegistration('/').then(reg=>reg?.pushManager.getSubscription())
                .then(sub=>{if(sub) container.innerHTML=action('Disable on this device','disable');}).catch(()=>{});
        }
    }
    draw(current);
    if(page==='codex'&&globalThis.location?.hash==='#codex/defaults')root.querySelector('[data-op=config]')?.closest('article')?.scrollIntoView({block:'start'});
    if(page==='guild'&&globalThis.location?.hash?.startsWith('#guild/'))root.querySelector<HTMLInputElement>('form[data-op=invite] [name=email]')?.focus();
    refreshCurrent = ()=>{
        if(guild && !signal.aborted){
            updateDecisionBadges(guild);
            const feed=root.querySelector<HTMLElement>('[data-notification-feed]');
            if(feed&&guild.userId===shown.userId&&guild.id===shown.id){
                const html=notificationFeed(guild);
                if(html!==notificationFeed(shown)){
                    const more=feed.querySelector('details[open]');
                    feed.innerHTML=html;
                    if(more)feed.querySelector('details')?.setAttribute('open','');
                }
                shown=guild;
                return;
            }
            const list=root.querySelector<HTMLElement>('[data-runs]');
            if(list&&guild.userId===shown.userId&&guild.id===shown.id){
                const next=root.querySelector<HTMLElement>('[data-dawn-next]');
                if(next){
                    const current=next.querySelector<HTMLFormElement>('form[data-op=suggestion]');
                    const key=current?.dataset.id;
                    const html=nextAction(guild);
                    // A paused or inaccessible project must disappear immediately.
                    if(key&&!replyTarget(guild,key))next.innerHTML=html;
                    else patchLive(next,html);
                }
                const prompts=root.querySelector<HTMLElement>('[data-questions]');
                if(prompts)patchLive(prompts,questions(guild,ctx));
                patchLive(list,runs(guild,ctx,page,expanded));
                const overview=root.querySelector<HTMLElement>('[data-overview]');
                if(overview)patchLive(overview,runOverview(guild));
                if(page==='dawn/chat'){
                    updateChat(root,guild,modelFields(guild,empty,'dawn'),
                        !!sentId||activeChat(guild)?.id!==activeChat(shown)?.id);
                    clearSentNotice(guild);
                }
                if(page==='codex'){
                    // Keep the user's edited defaults intact as runners come and go.
                    const patch=(selector:string,html:string)=>{
                        const region=root.querySelector<HTMLElement>(selector);
                        if(region)patchLive(region,html);
                    };
                    patch('[data-codex-connection]',codexConnection(guild));
                    patch('[data-codex-usage]',usageWindows(guild));
                    patch('[data-runner]',runnerTools(guild)+executionSettings(guild,ctx.boot.bases));
                    patch('[data-runner-scope]',defaultsScope(guild));
                    const warning=root.querySelector<HTMLElement>('[data-delegation-warning]');
                    const message=delegationWarning(guild);
                    if(warning&&warning.textContent!==message)warning.textContent=message;
                }
                const currentGuild=guild;
                root.querySelectorAll<HTMLElement>(':is([data-runs],[data-transcript]) .g-model').forEach(el=>{
                    if(!el.closest('form[data-dirty=true],form:focus-within'))updateModel(currentGuild,el);
                });
                const stable=(g:Guild)=>JSON.stringify({...g,jobs:[],attention:undefined,jobCounts:undefined,assignmentCounts:undefined,threads:[],notifications:[],
                    runnerReports:undefined,assistant:{...g.assistant,features:null}});
                if(stable(shown)===stable(guild)){shown=guild;return;}
            }
        }
        if (review || !guild || signal.aborted || root.querySelector('form[data-dirty=true],details[open]') ||
            (root.contains(document.activeElement) && !document.activeElement?.matches('[data-openai-device]')) ||
            document.querySelector('dialog[open]')) return;
        draw(guild);
    };
    signal.addEventListener('abort',()=>{refreshCurrent=undefined;},{once:true});
    document.addEventListener('close',()=>{if(shown!==guild)refreshCurrent?.();},{signal,capture:true});
    root.addEventListener('focusout',()=>{
        if (shown!==guild) window.setTimeout(()=>{if(!signal.aborted)refreshCurrent?.();},0);
    },{signal});
    root.addEventListener('input',event=>{
        const el=event.target as HTMLInputElement;
        if(el.form?.dataset.op==='assign')previewAssignment(el.form,shown,ctx);
        if(el.form?.dataset.op==='chat'&&el.name==='text'){
            if(el.value.trim())el.form.dataset.draftThread??=guild?.threads?.find(t=>t.active)?.id||'';
            else delete el.form.dataset.draftThread;
        }
        if(!el.closest('form[data-op=answer]'))return;
        const group=el.closest('fieldset');
        if(el.type==='radio'){
            const text=group?.querySelector('textarea');
            if(text)text.value='';
        }else if(el.value.trim()){
            const choice=group?.querySelector<HTMLInputElement>('input:checked');
            if(choice)choice.checked=false;
        }
    },{signal});
    root.addEventListener('change',event=>{
        const target = event.target as HTMLInputElement;
        if(target.name==='projectId'&&target.form?.dataset.op==='invite')syncInvitation(target.form);
        if(target.form?.dataset.op==='config'&&['background','delegated'].includes(target.name))syncDelegation(target.form,target.name);
        const el = target.closest<HTMLElement>('.g-model');
        if(el) updateModel(shown,el);
    },{signal});

    async function execute(op:string,id:string,form?:HTMLFormElement,submitter?:HTMLElement|null) {
        if(busy) return;
        busy=true;
        version++;
        const g=shown;
        const data = form?new FormData(form):new FormData();
        const draftAnswer=data.get('answer0');
        if(op==='answer'&&submitter instanceof HTMLButtonElement&&submitter.name==='choice0'){
            const note=String(data.get('answer0')||'').trim();
            if(note)data.set('answer0',submitter.value+'\n\n'+note);
            else data.delete('answer0');
            data.set('choice0',submitter.value);
        }
        const get = (name:string)=>String(data.get(name)??'').trim();
        const preference = {model:get('model'),effort:get('effort')};
        const post = (path:string,body:object)=>request<{token?:string}>('/guild/'+path,'POST',body);
        const controls = Array.from(root.querySelectorAll<HTMLButtonElement>('button:not(:disabled)'));
        controls.forEach(button=>button.disabled=true);
        let committed=false;
        try {
            if(op==='memory-cancel'){
                clearTimeout(expiry);
                discardNoteReview();
                review='';
                draw(guild||g);
                return;
            }
            if(op==='dismiss-link'){
                clearConnect();
                review='';
                draw(guild||g);
                return;
            }
            if(op==='memory-skip'){
                await post(op,{});
                if(!signal.aborted){
                    root.querySelector('[data-memory-invitation]')?.remove();
                }
                const next=await readGuild();
                if(next){guild=next;updateBadge(next);}
                return;
            }
            if (op==='native') {nativeRequest(!nativeEnabled());return;}
            const warnings:Record<string,string> = {
                forget:'Forget this project lesson for future work? Past runs will remain.',
                'memory-clear':'Stop sending this note with future chats and tasks? Previous responses and task history will remain.',
                remove:'Remove this member’s access to the guild?',disconnect:'Disconnect Codex on all runners and stop new work?',
                unpair:'Unpair all runners? Each computer will need to be paired again.',approve:'Approve this result after reviewing the work?',
                retry:'Retry this run? Check for previous effects first. This consumes additional usage.',
                switch:'Switch guilds and leave this workspace?',cancel:g.jobs.some(j=>j.id===id&&j.recovery)?'Stop automatic recovery for this assignment?':'Cancel this run?'
            };
            const drafts = Array.from(root.querySelectorAll('form[data-dirty=true]')).filter(item=>item!==form);
            if(op==='retry'&&guild?.jobs.some(j=>j.id===id&&j.coordinationHeld))
                throw new Error('Dawn is coordinating. Choose a specialist on the task.');
            const incremental=['read','assign','suggestion','correct','forget','steer','answer','discover','cancel','approve','retry','chat','login'].includes(op)||op.startsWith('thread-');
            if(!incremental&&drafts.length && !await confirmDialog('Discard other unsaved changes?', 'This action refreshes the page. Other unsaved entries on this page will be lost.', 'Discard'))return;
            if(op==='thread-archive')warnings[op]='Archive this conversation? You can restore it later.';
            if(op==='thread-compact')warnings[op]='Summarize earlier context? This uses your connected account’s allowance and may omit details.';
            if(warnings[op]&&!await confirmDialog('Confirm change',warnings[op])) return;
            if(signal.aborted) return;
            const step=g.setup.step;
            if(op.startsWith('thread-')){
                const action=op.slice(7);
                const text=get('text');
                if(action==='goal'||action==='rename'){
                    const limit=action==='goal'?2000:96;
                    if(!text||new TextEncoder().encode(text).length>limit)throw new Error(`Enter between 1 and ${limit} bytes.`);
                }
                await post('thread',{action,id:id||undefined,text:text||undefined});
            }else switch(op) {
                case 'discover':await post('control',{action:op});break;
                case 'answer':case 'steer':
                    await post('live',livePayload(guild?.jobs.find(j=>j.id===id),op,data,form?.dataset.request,form?.dataset.turn));
                    break;
                case 'memory-save':
                    if(!stage||!note||noteReview!==stage||stage.until<=Date.now()||
                       guild?.id!==stage.guildId||guild.userId!==stage.userId||guild.memoryChoice!=='connected'){
                        throw new Error('This preview is no longer valid. Choose the note again.');
                    }
                    await post(op,{guildId:g.id,previewId:note.previewId});
                    clearTimeout(expiry);
                    if(noteReview===stage)discardNoteReview();
                    review='';
                    break;
                case 'memory-clear':
                    if(!g.memoryNote||guild?.id!==g.id||guild.userId!==g.userId)return;
                    await post(op,{guildId:g.id});
                    break;
                case 'approve-link':
                    if(!review || !form)return;
                    await approveConnect(data);
                    review='';
                    break;
                case 'quick-setup':await post('setup',quickSetupPayload(g,data));break;
                case 'suggestion':
                    if(!guild||!form)throw new Error('Refresh to see the current request.');
                    await sendSuggestion(guild,id,get('reply'));
                    break;
                case 'assign':
                    if(!guild||!form||guild.id!==g.id||guild.userId!==g.userId||pausedProjects.has(get('project')))throw new Error('This project is unavailable.');
                    await command('records.save',newAssignment(guild,ctx,get('project'),get('goal'),get('teammate'),form.dataset.agent));
                    break;
                case 'setup':case 'back':
                    await post('setup',{step,answer:op==='back'?'':step===6?'confirm':get('answer'),back:op==='back'});
                    break;
                case 'chat':{
                    const thread=guild&&activeChat(guild);
                    if(form?.dataset.draftThread!==undefined&&form.dataset.draftThread!==(thread?.id||'')&&
                        !await confirmDialog('Conversation changed',`Send your draft to ${thread?.name||'a new conversation'}?`,'Send'))return;
                    const message=get('text');
                    if(!message)throw new Error('Write a message before sending.');
                    const feedback=root.querySelector<HTMLElement>('[data-receipt]');
                    sentId='';
                    if(feedback)feedback.textContent='Sending to Dawn…';
                    const result=await request<{jobId:string;projectId?:string}>('/guild/chat','POST',{text:message,conversationId:thread?.id||'',...preference});
                    committed=true;
                    sentId=result.jobId;
                    if(feedback)feedback.textContent='Message sent.';
                    if(result.projectId&&!signal.aborted)await ctx.refreshNavigation?.();

                    break;
                }
                case 'coordination':
                    if(!form)return;
                    await post(op,coordinationConfig(g,guild,data));
                    break;
                case 'hiring':
                    if(!g.owner||!form)return;
                    await post(op,{enabled:data.has('enabled'),version:g.hiringVersion||0});
                    break;
                case 'profile':await post(op,{resourceId:id,instructions:get('instructions'),...preference});break;
                case 'config':await post(op,{...preference,...delegationConfig(g.assistant,data)});break;
                case 'correct':case 'forget':await post('job',feedbackPayload(guild,op,id,data));break;
                case 'invite':{
                    const projectId=get('projectId');
                    if(!projectId)throw new Error('Choose a project or a Guild editor invitation.');
                    await post(op,{email:get('email'),...(projectId==='/'?{}:{projectId,sourceAccess:data.has('sourceAccess')})});
                    break;
                }
                case 'create':await post(op,{});break;
                case 'rename':await post(op,{name:get('name')});break;
                case 'switch':case 'remove':case 'read':await post(op,{id});break;
                case 'login':await post('control',{action:op,loginTarget:id||undefined});break;
                case 'status':case 'disconnect':case 'unpair':await post('control',{action:op});break;
                case 'cancel':case 'approve':case 'retry':await post('job',{id,action:op,...(op==='retry'?preference:{})});break;
                case 'pair':{
                    const mode=get('mode');
                    const key=get('apiKey');
                    data.delete('apiKey');
                    if(mode==='byok')$<HTMLInputElement>('[name=apiKey]',form).value='';
                    const result=await post(op,{mode,...(data.has("addRunner")?{addRunner:true}:{pairBackground:data.has('pairBackground')}),...(mode==='byok'?{apiKey:key}:{})});
                    if(result.token && guild)pairingToken(result.token,g);
                    break;
                }
                case 'preferences':await post(op,{emailEnabled:data.has('emailEnabled')});break;
                case 'enable':case 'disable':await pushSubscription(g.pushKey,op==='enable');break;
                default:return;
            }
            committed=true;
            if(op==='approve-link'&&!signal.aborted)root.innerHTML='<div class="loading-state" role="status">Computer confirmed. Checking ChatGPT sign-in…</div>';
            if(form){
                const unchanged=!Array.from(new FormData(form)).some(([name,value])=>value!==(name==='answer0'?draftAnswer:data.get(name)));
                if(!incremental||unchanged){
                    form.removeAttribute('data-dirty');
                    if(op==='assign'){
                        form.querySelector<HTMLTextAreaElement>('[name=goal]')!.value='';
                        previewAssignment(form,g,ctx);
                    }
                    if(op==='chat'||op==='steer'||op==='answer'||op==='correct')form.reset();
                    if(op==='chat'){
                        delete form.dataset.draftThread;
                        form.querySelectorAll<HTMLElement>('.g-model').forEach(el=>{
                            $<HTMLSelectElement>('select[name=effort]',el).value='';
                            updateModel(g,el);
                        });
                    }
                }
            }
            if(signal.aborted)return;
            if(op==='create'||op==='switch'||op==='quick-setup'||(op==='setup'&&step===6)) {discardNoteReview();history.replaceState(null,'','/');location.reload();return;}
            if(op==='suggestion'){
                queue.sent(id);
                form?.closest('[data-dawn-next]')?.replaceChildren();
            }
            const next=await readGuild();
            if(!next)return;
            guild=next;
            updateBadge(next);
            if(!signal.aborted){
                const posted=sentId;
                if(incremental)refreshCurrent?.();
                else draw(next);
                if(op==='assign')toast('Task assigned. Follow progress in Dawn.');
                if(op==='suggestion')toast('Reply sent. You can follow the work in Dawn.');
                if(op==='correct')toast('Fix queued. Lesson saved under My project lessons.');
                if(op==='forget')toast('Lesson removed from future work.');
                if(page==='dawn/chat'&&(op==='chat'||op==='thread-new'||op==='thread-resume')){
                    const editor=root.querySelector<HTMLTextAreaElement>('[data-op=chat] textarea[name=text]');
                    // A follow-up already being typed belongs to the chat just created.
                    if(op==='chat'&&editor?.value&&next.jobs.some(j=>j.id===posted&&j.conversationId===activeChat(next)?.id))
                        editor.form!.dataset.draftThread=activeChat(next)?.id||'';
                    returnToChat();
                    editor?.focus({preventScroll:true});
                }
                updatePairing(next);
                if(op==='rename') document.querySelectorAll('[data-guild-name]').forEach(n=>n.textContent=next.name);
                if(op==='setup'||op==='back')root.querySelector('textarea')?.focus();
            }
            if(!incremental)toast(op==='memory-save'?'Snapshot shared in this guild.':op==='memory-clear'?'Sharing stopped for future chats and tasks.':op==='approve-link'?'Computer confirmed. Waiting for ChatGPT sign-in.':op==='invite'?'Invitation requested.':'Updated.');
        } catch(error) {
            if(op==='approve-link'&&!committed&&!signal.aborted&&guild){
                clearConnect();
                review='';
                draw(guild);
                toast('Unable to confirm this request. Check Codex for an existing connection or reopen Dayguild Connect for a fresh code.', 'error');
                return;
            }
            if(op==='approve-link'&&committed&&!signal.aborted)root.innerHTML='<p>Computer confirmed. <button class="btn" data-action="refresh">Check the connection</button></p>';
            const feedback=op==='chat'&&root.querySelector<HTMLElement>('[data-receipt]');
            if(feedback&&!signal.aborted)feedback.textContent=committed?'Message received. Refresh to check the result before sending again.':errorMessage(error);
            else toast(committed?'Change saved. Refresh to see the latest state.':errorMessage(error),'error');
        } finally {
            busy=false;
            resumePolling?.();
            controls.forEach(button=>button.disabled=!!button.closest('[data-ended]')&&!button.hasAttribute('data-discard-ended'));
        }
    }
    // Keep long assignment histories lightweight. Mount settings and live
    // controls only for rows that the user actually opens.
    function showRun(id:string){
        if(id&&guild?.jobs.some(j=>j.id===id&&j.kind==='chat')){
            location.hash='dawn/chat';
            return;
        }
        const row=id?root.querySelector<HTMLDetailsElement>(`[data-expand-run="${CSS.escape(id)}"]`):null;
        if(row){row.open=true;expandRow(row);}
        const target=id?root.querySelector<HTMLElement>(`[data-run="${CSS.escape(id)}"]`):root.querySelector<HTMLElement>('[data-panel=assignments]');
        if(!target){toast('This run is no longer in your recent activity.', 'info');return;}
        const group=target.closest<HTMLDetailsElement>('.g-history');
        if(group)group.open=true;
        target.focus({preventScroll:true});
        target.scrollIntoView({block:'start'});
    }
    function expandRow(row:HTMLDetailsElement) {
        const id=row.dataset.expandRun;
        const job=guild?.jobs.find(j=>j.id===id);
        if(!id||!job||!guild||row.querySelector('[data-run]'))return;
        expanded.add(id);
        row.insertAdjacentHTML('beforeend',jobCard(guild,ctx,job));
        const latest=guild;
        row.querySelectorAll<HTMLElement>('.g-model').forEach(el=>updateModel(latest,el));
    }
    root.addEventListener('toggle',event=>{
        const row=event.target;
        if(row instanceof HTMLDetailsElement&&row.open&&row.dataset.expandRun)expandRow(row);
    },{signal,capture:true});
    let lastAction=0;
    root.addEventListener('click',e=>{
        if(!((e.target as Element).closest('[data-dawn-next] button[type=submit]')))return;
        if(e.detail>1||lastAction>0&&e.timeStamp-lastAction<400)e.preventDefault();
        lastAction=e.timeStamp;
    },{signal,capture:true});
    root.addEventListener('keydown',e=>{
        if(e.isComposing||e.repeat||e.shiftKey||e.altKey||e.key!=='Enter'||!(e.ctrlKey||e.metaKey))return;
        const field=e.target;
        if(!(field instanceof HTMLTextAreaElement)||!field.form||!['suggestion','assign','quick-setup','correct'].includes(field.form.dataset.op||''))return;
        e.preventDefault();
        field.form.requestSubmit();
    },{signal});
    root.addEventListener('submit',event=>{
        const form=event.target as HTMLFormElement;
        if(!form.dataset.op)return;
        event.preventDefault();
        if(form.closest('[data-ended]'))return;
        void execute(form.dataset.op,form.dataset.id||'',form,event.submitter);
    },{signal});
    root.addEventListener('click',event=>{
        const discard=event.target as Element;
        const active=discard.closest<HTMLElement>('[data-active-run]');
        if(page==='dawn'&&active&&!event.metaKey&&!event.ctrlKey&&!event.shiftKey&&!event.altKey){
            event.preventDefault();
            showRun(active.dataset.activeRun!);
            return;
        }
        const jump=page==='dawn'&&discard.closest<HTMLElement>('[data-show-run]');
        if(jump){
            showRun(jump.dataset.showRun||'');
            return;
        }
        if(discard.matches?.('[data-discard-ended]')){discard.closest('[data-ended]')?.remove();return;}
        const target=(event.target as Element).closest<HTMLElement>('[data-guild-action]');
        if(target)void execute(target.dataset.guildAction!,target.dataset.id||'');
    },{signal});
    if(page==='dawn' && typeof location!=='undefined'){
        const run=/^#dawn\/run\/([a-z0-9_-]+)(\/correct)?$/i.exec(location.hash);
        if(run){
            showRun(run[1]);
            if(run[2]){
                const field=root.querySelector<HTMLTextAreaElement>(`[data-run="${CSS.escape(run[1])}"] [data-op=correct] textarea`);
                if(field){
                    field.closest('details')!.open=true;
                    field.focus({preventScroll:true});
                    field.form?.scrollIntoView({block:'center'});
                }
            }
        }
        if(location.hash==='#dawn/activity')root.querySelector<HTMLElement>('[data-work-activity]')?.scrollIntoView({block:'start'});
    }
}
