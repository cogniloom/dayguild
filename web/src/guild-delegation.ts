import {esc} from './ui.js';
import type {Guild,Run} from './guild-state.js';
import {delegationWarning} from './guild-runners.js';

export function delegationFields(g:Guild) {
    const a=g.assistant;
    const available=a.mode==='byos'&&a.paired&&a.connected;
    const hiring=!g.owner?'':g.hiringEnabled?
        '<p><a href="#specialists">Virtual hiring</a> is on. Dawn can add one shared specialist per assignment without asking, including eligible pending proposals. No extra access is granted.</p>':
        '<p>Enable <a href="#specialists">virtual hiring</a> separately to let Dawn add a missing specialist automatically.</p>';
    return `<div class="g-delegation">
        <label class="g-check"><input type="checkbox" name="delegated" aria-describedby="delegation-scope" ${a.delegated?'checked':available?'':'disabled'}><strong>Let Dawn handle reviews and fixes</strong></label>
        <div id="delegation-scope">
            <p>Dawn resolves blockers on new and existing single-agent tasks. Independent QA verifies results, shares them and closes eligible tasks.</p>
            <p>Agents may deploy after independent review when the task explicitly requests it. Existing access limits, command approvals and external release rules still apply.</p>
            ${hiring}
            ${g.owner?'<p>Set <a href="#specialists">who takes new tasks</a> for the whole Guild.</p>':''}
            <p>Enables background work using your Codex allowance. Requires autonomy in Dayguild Connect.</p>
            <p>When idle, Dawn can run up to 8 private checks every 24 hours. Each uses your Codex allowance to investigate up to 12 related tasks in one project. Dayguild grants read-only access for these checks. Dawn is instructed to inspect existing evidence without repeating actions. Connected services keep their own permissions.</p>
            <p>Independent QA may use one additional Codex turn per group to check the work. There are 8 independent checks per rolling 24 hours.${g.owner&&g.limits?.unlimited?' This owner account can also use one extra independent check per project, up to 16 checks total.':''} QA can close only eligible tasks with verified results. These checks never repeat interrupted operations. A report grants no permission and never counts as your reply.</p>
            <strong data-delegation-warning role="status">${esc(delegationWarning(g))}</strong>
        </div></div>
        <label class="g-check"><input type="checkbox" name="autoClose" ${a.delegated?'disabled':a.autoClose?'checked':''}>Allow eligible tasks to close without my review</label>`;
}

export function coordinationConfig(shown:Guild,current:Guild|undefined,data:FormData) {
    const version=shown.coordinationVersion||0;
    if(!shown.owner||!current?.owner||shown.id!==current.id||shown.userId!==current.userId||
        version!==(current.coordinationVersion||0))
        throw new Error('Task assignment settings changed. Refresh before saving.');
    return {enabled:data.has('enabled'),version};
}

// Never silently drop a checked assignment when a decision changes type.
export function guideCoordinator(form:HTMLFormElement,legacy:boolean) {
    const dawn=form.querySelector<HTMLInputElement>('[name=assignees][value=dawn]');
    const kind=form.querySelector<HTMLSelectElement>('[name=kind]');
    if(!dawn||dawn.disabled||!kind)return;
    const note=document.createElement('small');
    dawn.closest('.check-grid')?.after(note);
    const update=()=>{
        const restricted=kind.value!=='decision';
        const conflict=restricted&&dawn.checked&&!legacy;
        dawn.disabled=restricted&&!legacy&&!dawn.checked;
        note.hidden=!restricted;
        note.textContent=conflict?'Remove Dawn from this task before saving.':
            legacy&&dawn.checked?'Replace Dawn with a specialist to continue work.':'Dawn coordinates the team. Choose a specialist for agent work.';
        dawn.setCustomValidity(conflict?note.textContent:'');
    };
    kind.addEventListener('change',update);
    dawn.addEventListener('change',update);
    update();
}

export function syncDelegation(form:HTMLFormElement,changed:string) {
    const field=(name:string)=>form.elements.namedItem(name) as HTMLInputElement;
    const delegated=field('delegated'),background=field('background'),autoClose=field('autoClose');
    if(changed==='background'&&!background.checked)delegated.checked=false;
    if(delegated.checked){
        background.checked=true;
        autoClose.checked=false;
    }
    autoClose.disabled=delegated.checked;
}

export function delegationConfig(a:Guild['assistant'],data:FormData) {
    const delegated=data.has('delegated'),background=data.has('background');
    if(delegated&&(!background||a.mode!=='byos'||!a.paired||!a.connected))
        throw new Error('Connect a personal runner and allow background work to delegate reviews.');
    return {delegated,delegationVersion:a.delegationVersion??0,background,autoClose:!delegated&&data.has('autoClose')};
}

export function correctionForm(job:Run) {
    if(job.coordinationHeld||!job.canCorrect||job.kind!=='task'||job.state!=='done'||!job.version||!job.recordVersion)return '';
    return `<details data-panel="correct-${esc(job.id)}"><summary>Report a mistake</summary>
        <form data-op="correct" data-id="${esc(job.id)}">
            <input type="hidden" name="version" value="${esc(job.version)}">
            <input type="hidden" name="recordVersion" value="${esc(job.recordVersion)}">
            <label class="field">What went wrong and what should the agent check next time?
                <textarea required name="text" maxlength="1000" rows="3" placeholder="Images disappear after reload. Check that they persist on mobile."></textarea>
            </label>
            <small>Reopens the task and queues a fix using your Codex allowance. Dayguild saves a private lesson for your agents in this project. Results may be shared with the team. Keep secrets out.</small>
            <button type="submit" class="btn primary">Queue fix and save lesson</button>
        </form></details>`;
}

export function lessonHistory(g:Guild) {
    if(!g.lessons?.length)return '';
    return `<details class="g-history" data-panel="lessons"><summary>My project lessons<span>${g.lessons.length}</span></summary>
        <div class="g-stack">
        <article class="g-card"><p>Your agents use recent lessons on tasks in the same project. Forgetting a lesson stops including it in future prompts. Past runs stay in history.</p></article>
        ${g.lessons.map(l=>`<article class="g-card" data-panel="lesson-${esc(l.id)}">
            <strong>${esc(l.projectName)} · ${esc(l.key)}</strong>
            <div class="g-text">${esc(l.text)}</div>
            <form data-op="forget" data-id="${esc(l.id)}">
                <input type="hidden" name="version" value="${esc(l.version)}">
                <button class="btn small" type="submit">Forget lesson</button>
            </form></article>`).join('')}</div></details>`;
}

// Bind a draft to the exact versions the member saw, including across live updates.
export function feedbackPayload(g:Guild|undefined,action:'correct'|'forget',id:string,data:FormData) {
    const version=Number(data.get('version'));
    if(action==='forget'){
        if(!g?.lessons?.some(l=>l.id===id&&l.version===version))throw new Error('This lesson changed. Check your current lessons.');
        return {action,id,version};
    }
    const job=g?.jobs.find(j=>j.id===id);
    const recordVersion=Number(data.get('recordVersion'));
    if(!job?.canCorrect||job.coordinationHeld||job.state!=='done'||job.version!==version||job.recordVersion!==recordVersion)
        throw new Error('This task changed. Check the latest result before reporting a mistake.');
    const text=String(data.get('text')||'').trim();
    if(!text||[...text].length>1000)throw new Error('Describe the mistake in 1 to 1,000 characters.');
    return {action,id,version,recordVersion,text};
}
