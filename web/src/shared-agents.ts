import { command } from './api.js';
import { esc, errorMessage } from './ui.js';
import { isAdmin, can, type UIContext } from './types.js';
import type { SharedView, SharedOperation } from './shared-work-types.js';

export async function mountSharedAgents(ctx: UIContext, root: HTMLElement, signal: AbortSignal, runsOnly = false): Promise<void> {
    let runs: SharedView[] = [], roles: SharedView[] = [], connections: SharedView[] = [];
    const writable = can(ctx, 'documents.write', ctx.baseId);
    const field = (name: string, label: string, type = 'text') => `<label>${label}<input name="${name}" type="${type}" required></label>`;
    const changes = (operations: SharedOperation[]) => operations.length ? operations.map(operation => {
        const input = (operation.input || {}) as Record<string, unknown>;
        const label = operation.op === 'records.save' ? (input.id ? 'Update task' : 'Create task') : operation.op === 'documents.save' ? (input.id ? 'Update document' : 'Create document') : operation.op === 'records.schedule' ? 'Reschedule task' : operation.op;
        return `<article><h5>${esc(label)}: ${esc(input.title || input.id || 'New item')}</h5><p>Base ${esc(input.baseId || ctx.baseId)} · expected version ${esc(input.version ?? 0)}</p>${operation.op === 'records.schedule' ? `<p>Start ${esc(input.start || 'unscheduled')} → due ${esc(input.due || 'unscheduled')}</p>` : ''}${input.content || input.description ? `<pre>${esc(input.content || input.description)}</pre>` : ''}<details><summary>Exact proposed fields</summary><pre>${esc(JSON.stringify(operation,null,2))}</pre></details></article>`;
    }).join('') : '<p>No local changes proposed. Approval accepts the evidence only.</p>';
    const list = async (prefix: string) => (await command<{items: SharedView[]}>(`${prefix}.list`, {baseId: ctx.baseId}, signal)).items || [];
    const render = () => {
        const completed = runs.filter(r => r.payload.state === 'succeeded').length;
        root.innerHTML = `<section class="panel agents-workspace"><header class="agents-heading"><div><span class="agents-eyebrow">Workspace intelligence</span><h2>${runsOnly ? 'Execution history' : 'Agents & review'}</h2><p>Give agents a clear role. Review their evidence before changes reach your workspace.</p></div><span class="agents-human">Human review required</span></header><div role="status" aria-live="polite" data-status></div><button class="btn" data-refresh>Refresh status</button><div class="agents-metrics"><div><strong>${runs.length}</strong><span>Total runs</span></div><div><strong>${completed}</strong><span>Accepted</span></div><div><strong>${runs.filter(r => ['uncertain','awaiting_review','failed'].includes(r.payload.state)).length}</strong><span>Need attention</span></div><div><strong>${runs.filter(r=>Number.isFinite(r.payload.costMicros) && r.payload.costMicros >= 0).reduce((sum,r)=>sum+r.payload.costMicros,0)}</strong><span>Known cost · micros</span></div></div><p class="agents-note">Cost unavailable for ${runs.filter(r=>!Number.isFinite(r.payload.costMicros) || r.payload.costMicros < 0).length} runs. Accepted means evidence was approved by a person.</p>
        ${!runsOnly && writable ? `<div class="agents-guide"><strong>From setup to review</strong><span>1. Define a role</span><span>2. Enable a provider</span><span>3. Preview & start</span><span>4. Review evidence</span></div>` : ''}
        ${!runsOnly && writable ? `<details><summary><span class="agents-step">01</span> Create a role <small>Instructions & allowed changes</small></summary><form data-role>${field('name','Role name')}<label>Instructions<textarea name="instructions" required></textarea></label><label>Allowed commands (one per line)<textarea name="commands" placeholder="records.save&#10;records.schedule&#10;documents.save"></textarea></label><p>Supported commands: records.save (create/update tasks), records.schedule, documents.save (create/update documents). Enter only the commands this role needs.</p><label>Completion checklist<textarea name="checklist"></textarea></label><button class="btn">Save role</button></form></details>
        ${isAdmin(ctx) ? `<details><summary><span class="agents-step">02</span> Add provider connection <small>Endpoint, model & retention</small></summary><form data-connection>${field('name','Connection name')}<label>Adapter<select name="adapter"><option value="openai">OpenAI compatible</option><option value="http">Generic HTTP</option></select></label>${field('endpoint','HTTPS endpoint','url')}${field('model','Model')}${field('secret','Secret','password')}${field('retention','Provider retention policy')}<p>Connections begin disabled. Streaming, polling, remote cancellation and session continuation are unavailable.</p><button class="btn">Save disabled connection</button></form></details>` : ''}
        <details><summary><span class="agents-step">03</span> Prepare a run <small>Choose context & preview</small></summary><form data-run><label>Role<select name="roleId" required>${roles.filter(r=>r.payload.enabled !== false).map(r=>`<option value="${esc(r.id)}">${esc(r.payload.name)}</option>`).join('')}</select></label><label>Connection<select name="connectionId" required>${connections.filter(c=>c.payload.enabled !== false).map(c=>`<option value="${esc(c.id)}">${esc(c.payload.name)} · ${esc(c.payload.origin || (() => { try { return new URL(c.payload.endpoint).origin; } catch { return 'Destination unavailable'; } })())} · retention: ${esc(c.payload.retentionPolicy || 'unknown')}</option>`).join('')}</select></label><label>Task<select name="recordId"><option value="">Base work</option>${ctx.records.map(r=>`<option value="${esc(r.id)}">${esc(r.title)}</option>`).join('')}</select></label><label>Input sent to provider<textarea name="input" required></textarea></label><label>Deadline in seconds<input name="deadlineSeconds" type="number" min="1" max="3600" value="120" required></label><p>Your input and role context leave Dayguild for the selected endpoint. Provider copies cannot be retracted by local deletion.</p><button class="btn" name="intent" value="preview">Preview pinned context</button><button class="btn primary" name="intent" value="start">Start run</button></form></details>` : ''}
        ${isAdmin(ctx) && !runsOnly ? `<h3 class="agents-section-title">Provider connections</h3><p class="agents-note">Connections define where work runs. Enable a configured connection before starting.</p>${connections.map(c=>`<article><h4>${esc(c.payload.name)} · ${c.payload.enabled ? 'Enabled' : 'Disabled'}</h4><p>${esc(c.payload.endpoint)} · ${esc(c.payload.model)} · retention: ${esc(c.payload.retentionPolicy || 'unknown')}</p><button class="btn" data-toggle="${esc(c.id)}">${c.payload.enabled ? 'Disable' : 'Enable'} connection</button><button class="btn" data-edit="${esc(c.id)}">Edit configuration</button></article>`).join('') || '<p class="agents-empty">No provider connections yet. Add a connection above, then enable it when ready.</p>'}` : ''}${!runsOnly ? `<h3 class="agents-section-title">Roles</h3><p class="agents-note">Roles define instructions and the changes an agent may propose.</p>${roles.map(r=>`<article><h4>${esc(r.payload.name)} · ${r.payload.enabled === false ? 'Disabled' : 'Enabled'}</h4>${writable ? `<button class="btn" data-role-edit="${esc(r.id)}">Edit role & instructions</button><button class="btn" data-role-toggle="${esc(r.id)}">${r.payload.enabled === false ? 'Enable' : 'Disable'} role</button>` : ''}</article>`).join('') || '<p class="agents-empty">No roles yet. Create a role above to define instructions and allowed changes.</p>'}` : ''}<div data-preview></div><h3 class="agents-section-title">Run history</h3>${runs.length ? runs.map(r=>`<article class="panel agents-run"><div class="agents-run-heading"><h4>Run ${esc(r.id)}</h4><span class="agents-state" data-state="${esc(r.payload.state)}">${esc(String(r.payload.state).replace(/_/g, " "))}</span></div><p role="status">Progress: ${esc(({queued:'Waiting for dispatch',dispatching:'Dispatch reserved',running:'Provider request in progress',awaiting_review:'Result ready for human review',succeeded:'Evidence accepted and changes applied',uncertain:'Provider outcome requires reconciliation',failed:'Attempt failed',cancelled:'Cancellation recorded',rejected:'Result rejected'} as Record<string,string>)[r.payload.state] || r.payload.state)}.</p><p>Attempt ${esc(r.payload.attemptId || 'pending')} · deadline ${esc(r.payload.deadline || 'unknown')}</p>${r.payload.error ? `<p>${esc(r.payload.error)}</p>` : ''}<button class="btn" data-evidence="${esc(r.id)}">Review evidence & recovery</button><div data-detail="${esc(r.id)}"></div></article>`).join('') : '<p>No runs yet. Create a role and configure a connection to begin.</p>'}</section>`;
    };
    const status = (message: string) => { const el = root.querySelector('[data-status]'); if(el) el.textContent = message; };
    const load = async () => { runs = await list('agentRuns'); if(!runsOnly) { roles = await list('roles'); connections = await list('agentConnections'); } if(!signal.aborted) render(); };
    root.addEventListener('submit', async event => {
        const form = event.target as HTMLFormElement; if(!form.matches('form')) return; event.preventDefault();
        const f = new FormData(form), value = (key: string) => String(f.get(key) || '');
        const buttons = form.querySelectorAll<HTMLButtonElement>('button'); buttons.forEach(b=>b.disabled=true);
        try {
            if(form.dataset.reconcile) {
                const r = runs.find(r=>r.id===form.dataset.reconcile)!;
                await command('agentRuns.reconcile',{id:r.id,version:r.version,attemptId:r.payload.attemptId,outcome:value('outcome'),evidence:value('evidence')},signal);
            } else if(form.dataset.roleEdit) {
                const r = roles.find(r=>r.id===form.dataset.roleEdit)!;
                await command('roles.save',{id:r.id,baseId:r.baseId,version:r.version,payload:{...r.payload,name:value('name'),allowedCommands:value('commands').split('\n').filter(Boolean),checklist:value('checklist').split('\n').filter(Boolean)},content:value('instructions')},signal);
            } else if(form.dataset.editConnection) {
                const c = connections.find(c=>c.id===form.dataset.editConnection)!;
                await command('agentConnections.save',{id:c.id,baseId:c.baseId,version:c.version,payload:{...c.payload,name:value('name'),endpoint:value('endpoint'),model:value('model'),retentionPolicy:value('retentionPolicy')}},signal);
            }
            else if(form.hasAttribute('data-role')) await command('roles.save',{baseId:ctx.baseId,version:0,payload:{name:value('name'),allowedCommands:value('commands').split('\n').filter(Boolean),checklist:value('checklist').split('\n').filter(Boolean),sources:[]},content:value('instructions')},signal);
            else if(form.hasAttribute('data-connection')) await command('agentConnections.save',{baseId:ctx.baseId,version:0,payload:{name:value('name'),adapter:value('adapter'),endpoint:value('endpoint'),model:value('model'),retentionPolicy:value('retention'),enabled:false},content:value('secret')},signal);
            else if(form.hasAttribute('data-run')) {
                const intent = (event as SubmitEvent).submitter?.getAttribute('value') || 'preview';
                const result = await command(`agentRuns.${intent}`,{baseId:ctx.baseId,recordId:value('recordId'),roleId:value('roleId'),connectionId:value('connectionId'),sources:[],input:value('input'),deadlineSeconds:Number(value('deadlineSeconds'))},signal);
                if(intent==='preview') { root.querySelector('[data-preview]')!.innerHTML = `<h3>Run preview</h3><pre>${esc(JSON.stringify(result,null,2))}</pre>`; return; }
            }
            delete form.dataset.dirty; await load(); status('Saved.');
        } catch(e) { status(errorMessage(e)); } finally { buttons.forEach(b=>b.disabled=false); }
    }, {signal});
    root.addEventListener('click', async event => {
        const button = (event.target as HTMLElement).closest<HTMLButtonElement>('button'); if(!button) return;
        if(button.dataset.op) button.disabled = true;
        try {
            if(button.hasAttribute('data-refresh')) await load();
            const id = button.dataset.evidence;
            if(id) {
                const r = await command<SharedView>('agentRuns.get',{id},signal), p = r.payload;
                let output = r.content || 'No output available';
                try { const envelope = JSON.parse(output); if(typeof envelope.output === 'string') output = envelope.output; } catch { /* Legacy plain output remains readable. */ }
                const detail = Array.from(root.querySelectorAll<HTMLElement>('[data-detail]')).find(el=>el.dataset.detail===id)!;
                detail.innerHTML = `<h4>1. Read the result</h4><pre>${esc(output)}</pre><h4>2. Inspect proposed changes</h4>${changes(p.operations || [])}<label class="agents-confirm"><input type="checkbox" data-confirm-review> I reviewed the result and these exact proposed changes.</label><details open><summary>Persisted attempt history</summary><div data-attempts></div></details><details><summary>Attempt, digests and pinned configuration</summary><pre>${esc(JSON.stringify(p,null,2))}</pre></details><p>Approval pins this attempt, digests and exact operations. Changed evidence requires another review.</p>${writable ? `<button class="btn" data-op="cancel" data-id="${esc(id)}">Request cancellation</button>${p.state==='awaiting_review' ? `<button class="btn primary" data-op="approve" data-id="${esc(id)}">Accept evidence & apply changes</button><button class="btn" data-op="reject" data-id="${esc(id)}">Reject result</button>` : ''}${['failed','rejected','cancelled'].includes(p.state) ? `<button class="btn" data-op="retry" data-id="${esc(id)}">Create new attempt</button>` : ''}` : ''}${writable && p.state==='uncertain' ? `<form data-reconcile="${esc(id)}"><label>Provider outcome<select name="outcome"><option value="confirmed_failure">Confirmed failure</option>${p.resultDigest ? '<option value="confirmed_completion">Confirmed completion, send for review</option>' : ''}</select></label><label>Provider evidence<textarea name="evidence" required></textarea></label><p>Confirm failure only after verifying remote effects. A subsequent retry may duplicate external effects.</p><button class="btn">Record reconciliation</button></form>` : ''}<p>Uncertain dispatches need provider evidence before reconciliation. Remote execution may continue after cancellation.</p>`;
                runs = runs.map(old=>old.id===id?r:old);
                const history = detail.querySelector<HTMLElement>('[data-attempts]')!;
                history.textContent = 'Loading attempts…';
                try {
                    const attempts = await command<{items: SharedView[]}>('agentRuns.attempts',{id},signal);
                    history.innerHTML = attempts.items.length ? `<ul>${attempts.items.map(a=>`<li><strong>${esc(a.id)}</strong> · ${esc(a.payload.state)} · generation ${esc(a.payload.generation)} · cost ${Number.isFinite(a.payload.costMicros) && a.payload.costMicros >= 0 ? `${esc(a.payload.costMicros)} micros` : 'unknown'}${a.content ? `<p role="status">${esc(a.content)}</p>` : ''}${a.payload.error ? `<p>${esc(a.payload.error)}</p>` : ''}<details><summary>Dispatch evidence</summary><pre>${esc(JSON.stringify(a.payload,null,2))}</pre></details></li>`).join('')}</ul>` : '<p>No persisted attempts available.</p>';
                } catch(e) { history.textContent = errorMessage(e); }

            }
            if(button.dataset.roleEdit || button.dataset.roleToggle) {
                const r = roles.find(r=>r.id===(button.dataset.roleEdit || button.dataset.roleToggle))!;
                if(button.dataset.roleToggle) { await command('roles.save',{id:r.id,baseId:r.baseId,version:r.version,payload:{...r.payload,enabled:r.payload.enabled === false},content:(await command<SharedView>('roles.get',{id:r.id},signal)).content},signal); await load(); }
                else {
                    const full = await command<SharedView>('roles.get',{id:r.id},signal);
                    const form = document.createElement('form'); form.dataset.roleEdit=r.id;
                    form.innerHTML = `<label>Name<input name="name" value="${esc(r.payload.name)}" required></label><label>Instructions<textarea name="instructions" required>${esc(full.content)}</textarea></label><label>Allowed commands<textarea name="commands">${esc((r.payload.allowedCommands || []).join('\n'))}</textarea></label><p>Supported commands: records.save, records.schedule, documents.save. Allow only the changes this role needs.</p><label>Checklist<textarea name="checklist">${esc((r.payload.checklist || []).join('\n'))}</textarea></label><button class="btn">Save role revision</button>`;
                    button.parentElement!.append(form); button.disabled=true;
                }
            }
            if(button.dataset.toggle || button.dataset.edit) {
                const c = connections.find(c=>c.id===(button.dataset.toggle || button.dataset.edit))!;
                if(button.dataset.edit) {
                    const detail = document.createElement('form'); detail.dataset.editConnection = c.id;
                    detail.innerHTML = `<h4>Edit ${esc(c.payload.name)}</h4>${['name','endpoint','model','retentionPolicy'].map(key=>`<label>${esc(key)}<input name="${key}" value="${esc(c.payload[key])}" required></label>`).join('')}<button class="btn">Save configuration</button>`;
                    button.parentElement!.append(detail); button.disabled=true; return;
                }
                await command('agentConnections.save',{id:c.id,baseId:c.baseId,version:c.version,payload:{...c.payload,enabled:!c.payload.enabled}},signal); await load();
            }
            if(button.dataset.op) {
                const r = runs.find(r=>r.id===button.dataset.id)!; const p=r.payload;
                if(button.dataset.op==='approve' && !button.closest('article')?.querySelector<HTMLInputElement>('[data-confirm-review]')?.checked) { status('Review the evidence and confirm the proposed changes before approval.'); return; }
                await command(`agentRuns.${button.dataset.op}`,{id:r.id,version:r.version,...(button.dataset.op==='approve'?{attemptId:p.attemptId,inputDigest:p.inputDigest,resultDigest:p.resultDigest,operations:p.operations || []}:{})},signal); await load();
            }
        } catch(e) { status(errorMessage(e)); } finally { if(button.dataset.op) button.disabled = false; }
    },{signal});
    try {
        await load();
        const routeTarget = decodeURIComponent(location.hash.split('/')[2] || '');
        if(runsOnly && routeTarget) root.querySelector<HTMLButtonElement>(`[data-evidence="${CSS.escape(routeTarget)}"]`)?.click();
        else if(routeTarget) {
            const record = root.querySelector<HTMLSelectElement>('select[name="recordId"]');
            if(record && ctx.records.some(r=>r.id===routeTarget)) { record.value=routeTarget; record.closest('details')?.setAttribute('open',''); }
        }
    } catch(e) { root.innerHTML = `<p role="alert">${esc(errorMessage(e))}</p>`; }
}
