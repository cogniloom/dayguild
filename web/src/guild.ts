import { mountDecisionInbox, decisionCount, updateDecisionBadges, rememberRecords, forgetDecision } from './decision-inbox.js';
import { mountDecisions, pendingDecisions } from './decisions.js';
import { activity, runLabel, chatTools, liveControls, livePayload, patchLive, runnerTools, usageWindows } from './guild-runs.js';
import { jobExpression, livePortrait, portrait } from './dawn.js';
import { approveConnect, clearConnect, connectPending, connectReview, connectSetup, downloads, hasWindows, windowsSetup } from './guild-connect.js';
import { nativeAvailable, nativeEnabled, nativeRequest } from './guild-native.js';
import { request } from './api.js';
import { $, esc, option, icon, dialog, confirmDialog, toast, errorMessage } from './ui.js';
import type { UIContext } from './types.js';
import { resolveModel, trustedUrl, visibleGuildWork, type Guild, type MemoryNote, type MemoryPreview, type Preference } from './guild-state.js';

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
    decisions:{name:'Decisions',icon:'decisions',description:'Answer agent questions and keep work moving.'},
    dawn:{name:'Dawn',icon:'dawn',description:'Your Guild guide'},
    guild:{name:'Your guild',icon:'users',description:'Members, invitations, account security and optional memory.'},
    codex:{name:'Codex',icon:'bolt',description:'Connect a runner and choose how assignments start.'},
    specialists:{name:'Agent profiles',icon:'robot',description:'Set instructions and model preferences for each teammate.'},
    notifications:{name:'Notifications',icon:'bell',description:'Updates and delivery preferences.'}
};
export let guild:Guild|undefined;
export let guildMode = false;
let pausedProjects:ReadonlySet<string> = new Set();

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
    if (!value.id || !value.assistant || !value.setup) throw new Error('Invalid guild response.');
    if (guild && (guild.id !== value.id || guild.userId !== value.userId)) {
        discardNoteReview();
        history.replaceState(null,'','/');location.reload();
        return;
    }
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
            <h2>${esc(question)}</h2></div>
        </div>
        <form data-op="setup" autocomplete="off">
        ${review ? `<dl>${labels.map((l,i)=>`<dt>${l}</dt><dd>${esc(answers[i])}</dd>`).join('')}</dl>
            <p>Create this portfolio, project and team.${g.assistant.connected?'':' Connect a runner in Codex to start work.'}</p>` :
            field(labels[step]||'Answer',`<textarea required name="answer" rows="3" placeholder="${esc(['Your team name','Fix CSV exports','','CSV export','Developer, Reviewer or Dawn only','Exported values with commas round-trip correctly.'][step])}">${esc(answers[step]??(step===0?g.name:''))}</textarea>`)}
        <div class="g-line">${step?action('Back','back'):''}${submit(review?'Create workspace':'Continue')}${link(g.assistant.connected?'Codex settings':'Connect Codex','#codex')}</div>
        <small>Each completed step is saved. Return to Dawn anytime.</small></form></article>`;
}

function jobCard(g:Guild, ctx:UIContext, job:Guild['jobs'][number]) {
    const agent = ctx.boot.resources.find(r=>r.id===job.agentId);
    const active = ['queued','running'].includes(job.state);
    const decision=g.decisions?.find(d=>d.id===job.id);
    const retry = !decision&&['failed','blocked','cancelled','uncertain'].includes(job.state);
    const thread=g.threads?.find(t=>t.id===job.conversationId);
    return `<article class="g-card" data-run="${esc(job.id)}" tabindex="-1">
        <div class="g-line">${job.agentId==='dawn'||job.kind==='chat'?portrait(jobExpression(job)):''}<strong>${esc(job.kind==='chat'?'Dawn':agent?.name||job.kind)}</strong>
        ${thread?`<span class="g-tag">${esc(thread.name||'Untitled chat')}${thread.active?' · Current':''}</span>`:''}
        <span class="g-tag">${esc(runLabel(job))}</span><small>${when(job.updatedAt||job.at)}</small></div>
        ${job.input?`<p class="g-input">${esc(job.input)}</p>`:''}
        ${job.followup&&job.question?"":liveControls(job)}
        ${job.text&&!(job.question&&job.state==='running')?`<div class="g-text">${esc(job.text)}</div>`:''}
        ${activity(job)}
        <div class="g-line">${job.recordId?link('Open task','#record/'+encodeURIComponent(job.recordId)):''}
        ${decision||job.question&&!job.pending?link(decision?.followup||job.followup?'View follow-up':'Answer in Decisions','#decisions/'+encodeURIComponent(job.id)):''}
        ${active?action(job.interactive&&job.state==='running'?'Interrupt run':'Cancel','cancel',job.id):''}
        ${job.state==='review'?action('Approve','approve',job.id):''}</div>
        ${retry&&['chat','task'].includes(job.kind)?`<details><summary>Run settings & retry</summary>
          <form data-op="retry" data-id="${esc(job.id)}">${modelFields(g,empty,job.kind==='chat'?'dawn':job.agentId)}${submit('Retry')}</form></details>`:''}
    </article>`;
}
function runs(g:Guild,ctx:UIContext,dawnPage:boolean){
    const jobs=g.jobs.filter(j=>['chat','task'].includes(j.kind)===dawnPage);
    const current=g.threads?.find(t=>t.active);
    const priority=(j:Guild['jobs'][number])=>j.question&&!j.pending&&j.state==='running'?0:
        ['running','queued','review'].includes(j.state)?1:
        current&&j.conversationId===current.id?2:3;
    if(dawnPage)jobs.sort((a,b)=>priority(a)-priority(b));
    return (dawnPage?jobs:jobs.slice(0,6)).map(j=>jobCard(g,ctx,j)).join('')||
        (dawnPage?'<p>Your first message or agent assignment will appear here.</p>':'');
}
function dawn(g:Guild,ctx:UIContext) {
    const ready = g.assistant.connected && g.assistant.online;
    return `<div class="g-stack">
        <a class="decision-call" href="#decisions" data-decision-call ${decisionCount(g)?'':'hidden'}>
            ${icon('decisions')}<strong>Decisions</strong><span data-decision-total>${decisionCount(g)}</span><span>Review questions</span>${icon('arrow')}</a>
        ${g.owner&&!g.setup.done?(ctx.boot.bases.length?
            '<article class="g-card"><h2>Welcome to your guild</h2><p>You already have a workspace. Continue with your existing projects or add a new base in the sidebar.</p><a class="btn" href="#portfolio">View projects</a></article>':setup(g)):''}
        ${g.setup.done&&g.memoryChoice===''?memoryPanel(g,true):''}
        <article class="g-card g-ask">${g.owner&&!g.setup.done?'<div class="g-line">'+icon('dawn')+'<h2>Ask Dawn</h2></div>':livePortrait(g)}
        ${ready?`<div class="g-stack" data-chats>${chatTools(g)}</div><form data-op="chat">
          ${field('What would you like to work on?', '<textarea name="text" required rows="3" placeholder="Help me plan the next milestone…"></textarea>')}
          <details><summary>Run settings</summary>${modelFields(g,empty,'dawn')}</details>
          <small>Your message goes to your runner and model provider. Keep secrets out of chat. Sending uses the connected account.</small>
          ${submit('Send to Dawn')}</form>`:
          `${g.assistant.paired?deviceStatus(g)||'<p>Your runner is disconnected. Check its status in Codex.</p>':connectSetup(g)}${link('Open Codex','#codex')}`}
        </article>
        <h2>Conversations & assignments</h2>
        <div class="g-stack" data-runs>${runs(g,ctx,true)}</div>
        </div><aside class="g-stack"><div data-decisions></div><article class="g-card"><h3>${esc(g.name)}</h3>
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
        <p>This plugin works in your own Codex app. Installing it doesn’t share notes with Dawn or your guild’s agents.</p>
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

function members(g:Guild) {
    const accounts=trustedUrl(g.accounts||'');
    return `<div class="g-stack">
        <article class="g-card"><h2>${esc(g.name)}</h2>
        <p>Guild limits · ${esc(g.limits.portfolios)} portfolios · ${esc(g.limits.projects)} projects · ${esc(g.limits.guests)} guests</p>
        ${g.owner?`<form data-op="rename">${field('Guild name',`<input name="name" required value="${esc(g.name)}">`)}${submit('Rename guild')}</form>`:''}
        </article>
        <article class="g-card"><h2>Members</h2>
        ${g.members.map(m=>`<div class="g-line"><strong>${esc(m.name)}</strong> ${esc(m.email)}<small>${esc(m.role)}</small>
        ${g.owner&&m.id!==g.userId&&m.role!=='owner'?action('Remove','remove',m.id):''}</div>`).join('')}
        ${g.owner?`<form data-op="invite">${field('Guest email','<input required type="email" name="email">')}${submit('Send invitation')}</form>`:''}
        </article>
        ${memoryPanel(g)}</div>
        <aside class="g-stack"><article class="g-card"><h3>Feature requests</h3>
        <p>Suggest a feature or vote on an idea with your Dayguild account.</p>
        <a href="/guild/ideas/dayguild">Dayguild</a> · <a href="/guild/ideas/rembero">Rembero</a>
        </article><article class="g-card"><h3>Switch guilds</h3>
        ${g.guilds.map(item=>item.id===g.id?`<strong>${esc(item.name)} · Current</strong>`:action(item.name,'switch',item.id)).join('')}
        </article>
        ${accounts?`<article class="g-card"><h3>Dayguild account</h3>${external(accounts,'/settings','Account security')}</article>`:''}</aside>`;
}

function runnerInstructions(g:Guild) {
    const links=downloads(g,true);
    return `${hasWindows(g)?`<p>On Windows, use the extracted Connect bundle. Open PowerShell in its folder and enter your token only at the hidden prompt.</p>
        <pre>&amp; ".\\Dayguild Connect.exe" pair ${esc(location.origin)}</pre>
        <p>Keep this window open and return here to sign in. To resume, reopen Dayguild Connect.exe.</p>`:''}
        <p>For macOS, Linux or a private VM, install Codex CLI 0.179.0 on a computer you control.</p>
        ${links?`<div class="g-line">${links}</div>
        <p>Open a terminal in the download folder. Run these commands, then enter your pairing token only at the hidden prompt.</p>
        <pre>chmod 700 ./dayguild-worker
./dayguild-worker pair ${esc(location.origin)}</pre>
        <p>Leave the worker running and return here to sign in. To restart later, use <code>./dayguild-worker resume</code>.</p>`:''}
        <details><summary>Manual setup on a private VM</summary>
        <p>Use a dedicated non-root user. Run <code>go build -o dayguild-worker ./cmd/dayguild-worker</code> from the Dayguild source. Create an empty private state folder with mode 0700 and a token file with mode 0600. Export these settings and start <code>./dayguild-worker</code>.</p>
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
    if(a.device&&url)return `<p>Approve only a sign-in you requested. Enter this short-lived code at OpenAI.</p>
        <strong class="g-device-code">${esc(a.device.code)}</strong>
        <a class="btn primary" data-openai-device target="_blank" rel="noopener noreferrer" href="${esc(url)}">Sign in with ChatGPT ↗</a>`;
    if(a.device)return '<p role="alert">This verification URL is unavailable. Disconnect and start a new sign-in.</p>';
    if(!a.online)return '<p>Waiting for your computer. Open Dayguild Connect and keep it running. This page checks for updates automatically.</p>';
    if(a.connected)return '<p>ChatGPT connected. Keep Dayguild Connect open while using Dawn. Wrong ChatGPT account? Disconnect here before signing in again.</p>'+link('Return to Dawn','#dawn');
    return g.jobs.some(j=>j.kind==='login'&&['queued','running'].includes(j.state))?
        '<p>Waiting for OpenAI to provide a device code…</p>':'<p>Disconnected or code expired. Choose Sign in with ChatGPT for a new code. Check your OpenAI account settings if device sign-in is unavailable.</p>';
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
function codex(g:Guild,ctx:UIContext) {
    const a = g.assistant;
    const release=a.paired&&a.mode==='byos'?downloads(g):'';
    const signingIn = g.jobs.some(j=>j.kind==='login'&&['queued','running'].includes(j.state));
    return `<div class="g-stack">
        <article class="g-card"><div class="g-line"><h2>Connect Codex</h2>
        <span class="g-tag">${a.paired?(a.online?'Online':'Offline'):'Unpaired'}</span></div>
        ${a.paired?`<p>${esc(a.mode.toUpperCase())} · ${a.connected?'Authorized':'Awaiting authorization'}</p>
            ${deviceStatus(g)}
            <div class="g-line">${!a.connected&&!a.device&&!signingIn&&a.mode==='byos'?action('Sign in with ChatGPT','login'):''}
            ${action('Check connection','status')}${a.connected||a.device?action('Disconnect','disconnect'):''}${action('Unpair','unpair')}</div>
            ${release?`<details><summary>Download Dayguild Connect 2 and Studio</summary>
            <p>Finish any active runs and quit Connect. Extract the new download into your private installation folder. Open Connect, then choose Check connection here. Your existing pairing stays on this computer.</p>
            <div class="g-line">${release}</div>${windowsSetup(g)}</details>`:''}
            ${a.mode==='byos'?`<details><summary>Advanced · Manual runner configuration</summary>${runnerInstructions(g)}</details>`:''}
            ${usageWindows(g)}`:
            `<p>Each member connects their own account. Messages, task context and instructions go to your runner and OpenAI. Usage applies to the account you choose.</p>
            ${connectSetup(g)}
            <details class="g-method"><summary>Advanced · Run on my machine from a terminal</summary>
            <p>Use your own machine or private VM. Keep it online for assignments. Codex stores your sign-in and thread history on that machine.</p>
            ${runnerInstructions(g)}
            <form data-op="pair" autocomplete="off">
            <input type="hidden" name="mode" value="byos">
            <label class="g-check"><input type="checkbox" required>I control this runner and authorize it to process my work.</label>
            ${submit('Create pairing token')}</form></details>
            <details class="g-method"><summary>Run on Dayguild · API key</summary>
            <p>Dayguild hosts your runner. Your key is sent to Dayguild for runner use. OpenAI bills API usage separately from your ChatGPT subscription.</p>
            <form data-op="pair" autocomplete="off">
            <input type="hidden" name="mode" value="byok">
            ${field('OpenAI API key','<input type="password" name="apiKey" required autocomplete="off" spellcheck="false">')}
            <label class="g-check"><input type="checkbox" required>I authorize Dayguild to use my API key for this runner.</label>
            ${submit('Run on Dayguild')}</form></details>`}
        </article>
        <div class="g-stack" data-runner>${runnerTools(g)}</div>
        <article class="g-card"><h2>My Codex defaults</h2><form data-op="config">
        ${modelFields(g,a,'defaults')}
        <p>Background assignments send task details to the runner and consume the connected account’s usage. Turn this off to pause automatic starts.</p>
        ${check('background','Allow background work on assignments',a.background)}
        ${check('autoClose','Allow eligible tasks to close without my review',a.autoClose)}
        ${submit('Save defaults')}</form></article>
        </div><aside class="g-stack"><article class="g-card"><h3>Run preferences</h3>
        <p>A one-time setting overrides the agent profile. Unset fields inherit your Codex defaults.</p>
        ${link('Agent profiles','#specialists')}${a.connected&&a.online&&a.mode==='byos'?'':link('Return to Dawn','#dawn')}</article>
        <div class="g-stack" data-runs>${runs(g,ctx,false)}</div></aside>`;
}
function profiles(g:Guild,ctx:UIContext) {
    const agents=ctx.boot.resources.filter(r=>r.kind==='agent'&&!r.archived);
    const resources=[agents.find(r=>r.id==='dawn')||{id:'dawn',name:'Dawn',role:''},...agents.filter(r=>r.id!=='dawn')];
    const hiring=g.owner?`<article class="g-card"><h2>Virtual hiring</h2>
        <form data-op="hiring">
        ${check('enabled','Allow Dawn to propose virtual agents',g.hiringEnabled===true)}
        <p>When a task needs a role your guild lacks, Dawn can propose a specialist in <a href="#decisions">Decisions</a>. Each hire needs your approval before Dayguild creates a shared agent and assigns the task.</p>
        ${submit('Save hiring settings')}</form></article>`:'';
    return `<div class="g-stack">${hiring}${resources.map(r=>{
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
    return `<div class="g-stack">${g.notifications.some(n=>!n.read)?action('Mark all as read','read'):''}
        ${g.notifications.map(n=>`<article class="g-card"><div class="g-line"><strong>${esc(n.title)}</strong><small>${when(n.at)}</small></div>
        <p class="g-text">${esc(n.body)}</p>${['Decision needed','Codex has a question'].includes(n.title)?link('Open Decisions','#decisions'):''}${n.read?'':action('Mark as read','read',n.id)}</article>`).join('')||'<p>No notifications yet.</p>'}
        </div><aside class="g-card"><h3>Delivery</h3><form data-op="preferences">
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
let resumePolling:((immediate?:boolean)=>void)|undefined;
function updateBadge(g:Guild) {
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
    // A live form can be dirty, which normally protects it from replacement.
    // Remove it explicitly when its task is hidden, preserving other drafts.
    const hidden = new Set(guild.jobs.filter(j=>j.projectId && paused.has(j.projectId)).map(j=>j.id));
    for (const row of document.querySelectorAll<HTMLElement>('.guild-ui [data-run]')) {
        if (hidden.has(row.dataset.run || '')) row.remove();
    }
    guild = visibleGuildWork(guild, paused);
    updateBadge(guild);
    refreshCurrent?.();
    resumePolling?.(true);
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
                refreshCurrent?.();
            }
        } catch {
            const warning=document.querySelector<HTMLElement>('[data-stale-runs]');
            if(warning&&ticket===version)warning.hidden=false;
        }
        finally {
            const pending = guild?.jobs.some(j=>['running','queued'].includes(j.state)) || guild?.assistant.device ||
                (location.hash==='#codex'&&guild?.assistant.paired&&!guild.assistant.online);
            if(guild&&ticket===version)timer=window.setTimeout(poll,pending?1800:30000);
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
    function draw(g:Guild) {
        shown = g;
        updateBadge(g);
        const body = review || (page==='guild'?members(g):page==='notifications'?notifications(g):
            page==='dawn'?dawn(g,ctx):
            page==='codex'?codex(g,ctx):profiles(g,ctx));
        root.innerHTML = `<section class="guild-ui">${body}</section>`;
        const box=root.querySelector<HTMLElement>('[data-decisions]');
        if(box)mountDecisions(box,ctx,decisions);
        root.querySelectorAll<HTMLElement>('.g-model').forEach(el=>updateModel(g,el));
        const container = root.querySelector<HTMLElement>('[data-push]');
        if (container && g.pushEnabled) {
            void navigator.serviceWorker.getRegistration('/').then(reg=>reg?.pushManager.getSubscription())
                .then(sub=>{if(sub) container.innerHTML=action('Disable on this device','disable');}).catch(()=>{});
        }
    }
    draw(current);
    refreshCurrent = ()=>{
        if(guild && !signal.aborted){
            const live = root.querySelector<HTMLElement>('[data-live-dawn]');
            if(live) live.outerHTML = livePortrait(guild);
            const list=root.querySelector<HTMLElement>('[data-runs]');
            if(list&&guild.userId===shown.userId&&guild.id===shown.id){
                patchLive(list,runs(guild,ctx,page==='dawn'));
                const tools=root.querySelector<HTMLElement>('[data-runner]');
                if(tools)patchLive(tools,runnerTools(guild));
                const chats=root.querySelector<HTMLElement>('[data-chats]');
                if(chats)patchLive(chats,chatTools(guild));
                const currentGuild=guild;
                list.querySelectorAll<HTMLElement>('.g-model').forEach(el=>{
                    if(!el.closest('form[data-dirty=true],form:focus-within'))updateModel(currentGuild,el);
                });
                const stable=(g:Guild)=>JSON.stringify({...g,jobs:[],threads:[],notifications:[],assistant:{...g.assistant,features:null}});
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
                // Keep drafts in the composer intact when dismissing the invitation.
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
                'memory-clear':'Stop sending this note with future chats and tasks? Previous responses and task history will remain.',
                remove:'Remove this member’s access to the guild?',disconnect:'Disconnect Codex and stop new work?',
                unpair:'Revoke runner access? You will need a new pairing token.',approve:'Approve this result after reviewing the work?',
                retry:'Retry this run? Check for previous effects first. This consumes additional usage.',
                switch:'Switch guilds and leave this workspace?',cancel:'Cancel this run?'
            };
            const drafts = Array.from(root.querySelectorAll('form[data-dirty=true]')).filter(item=>item!==form);
            const incremental=['steer','answer','discover','cancel','approve','retry','chat'].includes(op)||op.startsWith('thread-');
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
                case 'setup':case 'back':
                    await post('setup',{step,answer:op==='back'?'':step===6?'confirm':get('answer'),back:op==='back'});
                    break;
                case 'chat':{
                    const thread=guild?.threads?.find(t=>t.active);
                    if(form?.dataset.draftThread!==undefined&&form.dataset.draftThread!==(thread?.id||'')&&
                        !await confirmDialog('Conversation changed',`Send your draft to ${thread?.name||'a new conversation'}?`,'Send'))return;
                    await post(op,{text:get('text'),...preference});
                    break;
                }
                case 'hiring':
                    if(!g.owner||!form)return;
                    await post(op,{enabled:data.has('enabled'),version:g.hiringVersion||0});
                    break;
                case 'profile':await post(op,{resourceId:id,instructions:get('instructions'),...preference});break;
                case 'config':await post(op,{...preference,background:data.has('background'),autoClose:data.has('autoClose')});break;
                case 'invite':await post(op,{email:get('email')});break;
                case 'rename':await post(op,{name:get('name')});break;
                case 'switch':case 'remove':case 'read':await post(op,{id});break;
                case 'login':case 'status':case 'disconnect':case 'unpair':await post('control',{action:op});break;
                case 'cancel':case 'approve':case 'retry':await post('job',{id,action:op,...(op==='retry'?preference:{})});break;
                case 'pair':{
                    const mode=get('mode');
                    const key=get('apiKey');
                    data.delete('apiKey');
                    if(mode==='byok')$<HTMLInputElement>('[name=apiKey]',form).value='';
                    const result=await post(op,mode==='byok'?{mode,apiKey:key}:{mode});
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
                    if(op==='chat'||op==='steer'||op==='answer')form.reset();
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
            if(op==='switch'||(op==='setup'&&step===6)) {discardNoteReview();history.replaceState(null,'','/');location.reload();return;}
            const next=await readGuild();
            if(!next)return;
            guild=next;
            updateBadge(next);
            if(!signal.aborted){
                if(incremental)refreshCurrent?.();
                else draw(next);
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
            toast(committed?'Change saved. Refresh to see the latest state.':errorMessage(error),'error');
        } finally {
            busy=false;
            resumePolling?.();
            controls.forEach(button=>button.disabled=!!button.closest('[data-ended]')&&!button.hasAttribute('data-discard-ended'));
        }
    }
    root.addEventListener('submit',event=>{
        const form=event.target as HTMLFormElement;
        if(!form.dataset.op)return;
        event.preventDefault();
        if(form.closest('[data-ended]'))return;
        void execute(form.dataset.op,form.dataset.id||'',form,event.submitter);
    },{signal});
    root.addEventListener('click',event=>{
        const discard=event.target as Element;
        if(discard.matches?.('[data-discard-ended]')){discard.closest('[data-ended]')?.remove();return;}
        const target=(event.target as Element).closest<HTMLElement>('[data-guild-action]');
        if(target)void execute(target.dataset.guildAction!,target.dataset.id||'');
    },{signal});
    if(page==='dawn' && typeof location!=='undefined'){
        const run=/^#dawn\/run\/([a-z0-9_-]+)$/i.exec(location.hash)?.[1];
        if(run){
            const target=root.querySelector<HTMLElement>(`[data-run="${run}"]`);
            target?.focus({preventScroll:true});
            target?.scrollIntoView({block:'start'});
        }
    }
}
