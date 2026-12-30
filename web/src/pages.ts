import { accountSecurity, guild } from './guild.js';
import { connectSetup } from './guild-connect.js';
import { command } from './api.js';
import type { UIContext, Pipeline, Run, Resource, Rule, Document as WorkspaceDocument, User, Token, Audit, QueryResult, TimeEntry } from './types.js';
import { activeBase, emptyMeta, isWriter, isAdmin, can, canAny, recordCan } from './types.js';
import { $, esc, icon, button, option, options, avatar, hours, money, dateLabel, empty, field, input, formDialog, dialog, confirmDialog, value, toast, errorMessage, markdown, copy, initials, num } from './ui.js';
import { resourceEditor, baseSelect, peopleChecks, checked, bool, comma, clone, filterEditor, pickRecords, configureBase, openTimeEditor } from './editors.js';
export const pageTitles: Record<string, {
    name: string;
    icon: string;
    description: string;
}> = { brands:{name:'Brands & attention',icon:'layers',description:'Brands and connected work.'}, inbox:{name:'Inbox',icon:'file',description:'Incoming sources and decisions.'}, project:{name:'Project',icon:'folder',description:'Shared assets and planning.'}, agents:{name:'Agents',icon:'users',description:'Roles, connections and skills.'}, 'agent-runs':{name:'Agent runs',icon:'play',description:'Durable execution and human review.'}, jobs:{name:'Background jobs',icon:'clock',description:'Scheduled changes, durable execution and your retry history.'}, operations:{name:'Operation history',icon:'checkCircle',description:'Your confirmed changes, durable receipts and safe request lookup.'}, workspaces:{name:'Workspaces',icon:'layers',description:'Verified identity links, isolated work and controlled workspace creation.'}, people:{name:'People & onboarding',icon:'users',description:'Scoped invitations, delegated managers and membership lifecycles.'}, access:{name:'Access control',icon:'shield',description:'Tenant-local roles, groups and attribute policies. Explicit access, inspectable decisions.'}, account:{name:'Account security',icon:'lock',description:'Your password, authenticator and active sessions.'}, github: {name: 'GitHub', icon: 'code', description: 'Repository activity, code review and delivery. Connected to the work behind it.'}, resources: { name: 'Resources', icon: 'users', description: 'People, agents and equipment. Real calendars, realistic capacity.' }, delivery: { name: 'Delivery', icon: 'branch', description: 'From a commit to a verified release. CI, security and deployment in one place.' }, automations: { name: 'Automations', icon: 'bolt', description: 'Make repeatable work happen consistently, with explicit rules and a complete audit trail.' }, documents: { name: 'Documents', icon: 'file', description: 'Keep context, decisions and delivery connected.' }, settings: { name: 'Settings', icon: 'settings', description: 'Your workspace, your rules. No paid feature switches.' }, activity: { name: 'Activity', icon: 'history', description: 'A shared history of changes, decisions and delivery.' }, time: { name: 'Time & costs', icon: 'clock', description: 'Actual effort, resource costs and the work they belong to.' } };
const state = { deliveryTab: 'pipelines', settingsTab: 'general', resourceArchived: false, timeMonth: '', timeResource: '' };
const safe = (fn: () => Promise<void>) => { void fn().catch(e => toast(errorMessage(e), 'error')); };
function status(status: string): string { return `<span class="run-status ${esc(status)}">${icon(status === 'passed' ? 'checkCircle' : status === 'failed' ? 'alert' : status === 'running' ? 'play' : status === 'approval' ? 'lock' : status === 'cancelled' ? 'stop' : 'clock')}${esc(status)}</span>`; }
function intro(title: string, text: string, action = ''): string { return `<div class="page-intro"><div><h2>${esc(title)}</h2><p>${esc(text)}</p></div>${action}</div>`; }
export async function mountPage(name: string, ctx: UIContext, root: HTMLElement, signal: AbortSignal): Promise<void> {
    if(['brands','inbox','project','agents','agent-runs'].includes(name)){const {mountSharedWork}=await import('./shared-work.js');await mountSharedWork(name,ctx,root,signal);return;}
    if(name==='jobs'){const {mountJobs}=await import('./jobs.js');await mountJobs(ctx,root,signal);return;}
    if(name==='operations'){const {mountOperations}=await import('./operations.js');await mountOperations(ctx,root,signal);return;}
    if(name==='workspaces'){const {mountWorkspaces}=await import('./workspaces.js');await mountWorkspaces(ctx,root,signal);return;}
    if(name==='people'){const {mountIdentity}=await import('./identity.js');await mountIdentity(ctx,root,signal);return;}
    if(name==='access'){const {mountAccess}=await import('./access.js');await mountAccess(ctx,root,signal);return;}
    if(name==='account'){const {mountAccount}=await import('./account.js');await mountAccount(ctx,root,signal);return;}
    if (name === 'github') { const {mountGitHub}=await import('./github.js'); await mountGitHub(ctx,root,signal); return; }
    if (name === 'resources') {
        mountResources(ctx, root, signal);
        return;
    }
    if (name === 'delivery') {
        await mountDelivery(ctx, root, signal);
        return;
    }
    if (name === 'automations') {
        await mountAutomations(ctx, root, signal);
        return;
    }
    if (name === 'documents') {
        await mountDocuments(ctx, root, signal);
        return;
    }
    if (name === 'settings') {
        await mountSettings(ctx, root, signal);
        return;
    }
    if (name === 'activity') {
        await mountActivity(ctx, root, signal);
        return;
    }
    if (name === 'time') {
        await mountTime(ctx, root, signal);
        return;
    }
    root.innerHTML = empty('This page does not exist', 'Choose a page from the sidebar.');
}
function mountResources(ctx: UIContext, root: HTMLElement, signal: AbortSignal): void {
    const draw = () => { const people = ctx.boot.resources.filter(r => r.archived === state.resourceArchived); root.innerHTML = `${intro('Plan with the capacity you actually have.', 'Working days and time off feed the workspace scheduler. People, equipment and agent-assisted capacity share the same model.', isAdmin(ctx) ? button('Add resource', 'page-resource-add', 'plus', 'primary') : '')}<div class="page-toolbar"><div class="segment"><button data-resource-set="active" class="${!state.resourceArchived ? 'active' : ''}">Active resources</button><button data-resource-set="archived" class="${state.resourceArchived ? 'active' : ''}">Archived</button></div><span class="muted" style="font-size:11px;margin-left:auto">${people.length} resources · ${hours(people.reduce((s, r) => s + r.hoursPerDay * r.weekdays.length, 0))} weekly capacity</span></div><div class="resource-cards">${people.map(r => resourceCard(ctx, r)).join('')}</div>${!people.length ? empty('No resources here', 'Add your team and set their working calendars before scheduling work.') : ''}<p class="view-note">Availability is date-based. Estimates are hours of work, including agent-assisted work when assigned to an agent resource. Skill tags do not automatically assign tasks.</p>`; };
    draw();
    root.addEventListener('click', e => { const t = (e.target as Element).closest<HTMLElement>('button'); if (!t)
        return; if (t.dataset.resourceSet) {
        state.resourceArchived = t.dataset.resourceSet === 'archived';
        draw();
    }
    else if (t.dataset.action === 'page-resource-add')
        resourceEditor(ctx);
    else if (t.dataset.pageResource)
        resourceEditor(ctx, ctx.boot.resources.find(r => r.id === t.dataset.pageResource)); }, { signal });
}
function resourceCard(ctx: UIContext, r: Resource): string { return `<article class="resource-card"><header>${avatar(r, 'large')}<div><h3>${esc(r.name)}</h3><small>${esc(r.role || r.kind)} · ${esc(r.kind)}</small></div>${isAdmin(ctx) ? `<button class="icon-btn" data-page-resource="${r.id}" aria-label="Edit ${esc(r.name)}">${icon('edit')}</button>` : ''}</header><div class="resource-details"><div><span>Daily capacity</span><strong>${hours(r.hoursPerDay)}</strong></div><div><span>Hourly rate</span><strong>${money(r.rate, ctx.boot.bases[0]?.currency)}</strong></div></div><div class="resource-calendar">${[1, 2, 3, 4, 5, 6, 0].map(day => `<span class="${r.weekdays.includes(day) ? 'working' : ''}" title="${['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'][day]}">${['S', 'M', 'T', 'W', 'T', 'F', 'S'][day]}</span>`).join('')}</div><div>${(r.skills || []).map(s => `<span class="tag">${esc(s)}</span>`).join(' ')}</div><footer><span>${r.leave?.length || 0} time-off periods</span><span>${r.userId ? 'Linked to user' : 'Independent resource'}</span></footer></article>`; }
async function mountDelivery(ctx: UIContext, root: HTMLElement, signal: AbortSignal): Promise<void> {
    const [pipelines, runs] = await Promise.all([command<Pipeline[]>('pipelines.list', {}, signal), command<Run[]>('runs.list', {}, signal)]);
    if (signal.aborted)
        return;
    const draw = () => { root.innerHTML = `${intro('Ship with evidence, not crossed fingers.', 'Versioned pipeline definitions, isolated runner processes, visible checks and explicit deployment approval.', isAdmin(ctx) ? button('Create pipeline', 'page-pipeline-add', 'plus', 'primary') : '')}<div class="page-toolbar"><div class="segment"><button data-delivery-tab="pipelines" class="${state.deliveryTab === 'pipelines' ? 'active' : ''}">Pipelines (${pipelines.length})</button><button data-delivery-tab="runs" class="${state.deliveryTab === 'runs' ? 'active' : ''}">Run history (${runs.length})</button></div><span class="muted" style="font-size:10px;margin-left:auto">${runs.filter(r => r.status === 'running').length} running · ${runs.filter(r => r.status === 'approval').length} awaiting approval</span></div>${state.deliveryTab === 'pipelines' ? `<div class="pipeline-list">${pipelines.map(p => { const latest = runs.find(r => r.pipelineId === p.id); return `<article class="pipeline-card"><header><span class="pipeline-symbol">${icon('branch')}</span><div><h3>${esc(p.name)}</h3><p>${p.repository ? esc(p.repository.replace(/^https:\/\//, '')) : 'Inline commands · no repository'} · ${esc(p.ref)}${p.environment ? ' · ' + esc(p.environment) : ''}</p></div><div class="button-group">${latest ? `<button class="btn ghost small" data-page-run="${latest.id}">${status(latest.status)}</button>` : ''}${isAdmin(ctx) ? `<button class="btn small" data-page-pipeline="${p.id}">${icon('settings')}Configure</button><button class="btn primary small" data-pipeline-run="${p.id}" ${!p.enabled ? 'disabled' : ''}>${icon('play')}Run pipeline</button>` : ''}</div></header><div class="pipeline-stages">${p.steps.map((s, i) => `${i ? '<span class="stage-connector"></span>' : ''}<span class="stage-node">${icon(s.stage === 'security' ? 'shield' : s.stage === 'deploy' ? 'rocket' : 'checkCircle')}${esc(s.name)}<small>${esc(s.stage)}</small></span>`).join('')}</div><footer><span>${p.enabled ? 'Enabled' : 'Disabled'}</span><span>${esc(ctx.boot.bases.find(b => b.id === p.baseId)?.name || 'Workspace')}</span><span>${p.steps.some(s => s.stage === 'deploy') ? 'Deployment approval required' : 'CI / verification only'}</span><span>${p.webhookEnabled ? 'Signed push webhook enabled' : 'Manual trigger'}</span></footer></article>`; }).join('') || empty('Your delivery workflow belongs here', 'Create a pipeline with CI, security checks and optional deployment stages.')}</div>` : runs.length ? `<div class="table-scroll"><table class="run-table"><thead><tr><th>Pipeline</th><th>Result</th><th>Commit / reference</th><th>Environment</th><th>Started</th><th>Runner</th></tr></thead><tbody>${runs.map(r => `<tr><td><button class="record-link" data-page-run="${r.id}">${esc(r.pipeline.name)}</button><small class="muted" style="display:block;margin-top:5px">${esc(r.id.slice(0, 10))}</small></td><td>${status(r.status)}</td><td><code>${esc(r.commit ? r.commit.slice(0, 12) : r.pipeline.ref)}</code></td><td>${esc(r.pipeline.environment || '—')}</td><td>${esc(dateLabel(r.startedAt || r.createdAt, { dateStyle: 'medium', timeStyle: 'short' }))}</td><td>${esc(r.worker || 'Not assigned')}</td></tr>`).join('')}</tbody></table></div>` : empty('No runs yet', 'Run a configured pipeline to see real execution results and logs here.')}<div class="hint-box warning" style="margin-top:22px">${icon('shield')}<span>The runner executes trusted administrator-authored commands. It is separate from the web process, but it is <strong>not a hostile-code sandbox</strong>. Never give untrusted repositories access to deployment credentials.</span></div>`; };
    draw();
    root.addEventListener('click', e => { const t = (e.target as Element).closest<HTMLElement>('button'); if (!t)
        return; if (t.dataset.deliveryTab) {
        state.deliveryTab = t.dataset.deliveryTab;
        draw();
    }
    else if (t.dataset.action === 'page-pipeline-add')
        pipelineEditor(ctx);
    else if (t.dataset.pagePipeline)
        pipelineEditor(ctx, pipelines.find(p => p.id === t.dataset.pagePipeline));
    else if (t.dataset.pipelineRun) {
        const p = pipelines.find(p => p.id === t.dataset.pipelineRun)!;
        safe(() => queuePipeline(ctx, p));
    }
    else if (t.dataset.pageRun)
        safe(() => runInspector(ctx, t.dataset.pageRun!)); }, { signal });
}
export function pipelineEditor(ctx: UIContext, existing?: Pipeline): void {
    if (!isAdmin(ctx))
        return;
    const p: Pipeline = existing ? clone(existing) : { ...emptyMeta(), name: '', baseId: ctx.baseId || '', repository: '', ref: 'main', environment: 'verification', enabled: true, webhookEnabled: false, steps: [{ id: 'tests', name: 'Test suite', stage: 'ci', command: 'go test ./...', timeout: 300 }, { id: 'security', name: 'Dependency scan', stage: 'security', command: 'govulncheck ./...', timeout: 300 }] };
    let steps = clone(p.steps);
    const rows = () => steps.map((s, i) => `<section class="step-editor" data-step="${s.id}"><header><span class="step-index">${i + 1}</span><strong>${esc(s.name || 'Pipeline step')}</strong><button type="button" class="icon-btn" data-step-up="${s.id}" aria-label="Move step up" ${i === 0 ? 'disabled' : ''}>${icon('back')}</button><button type="button" class="icon-btn" data-step-down="${s.id}" aria-label="Move step down" ${i === steps.length - 1 ? 'disabled' : ''}>${icon('arrow')}</button><button type="button" class="icon-btn" data-step-remove="${s.id}" aria-label="Remove step">${icon('trash')}</button></header><div class="form-grid three">${field('Step name', input('step-name:' + s.id, s.name, 'text', 'required maxlength="120"'))}${field('Stage', `<select name="step-stage:${s.id}">${option('ci', 'Continuous integration', s.stage)}${option('security', 'Continuous security', s.stage)}${option('deploy', 'Deployment', s.stage)}</select>`)}${field('Timeout (seconds)', input('step-timeout:' + s.id, s.timeout, 'number', 'required min="1" max="1800" step="1"'))}</div><div style="margin-top:12px">${field('Shell command', `<textarea name="step-command:${s.id}" class="code-input" required maxlength="10000" rows="4" spellcheck="false">${esc(s.command)}</textarea>`)}</div></section>`).join('');
    const d = formDialog(existing ? 'Configure pipeline' : 'Create pipeline', `${field('Pipeline name', input('name', p.name, 'text', 'required maxlength="120" placeholder="e.g. Platform · production"'))}<div class="form-grid">${field('Linked base', baseSelect(ctx, p.baseId))}${field('Environment label', input('environment', p.environment, 'text', 'maxlength="120" placeholder="staging"'))}</div>${field('Repository URL', input('repository', p.repository, 'url', 'placeholder="https://github.com/your-org/your-repo.git"'), 'HTTPS only. The runner allows configured hosts; redirects and embedded credentials are rejected. Leave empty for inline verification commands.')}<div class="form-grid">${field('Git branch or tag', input('ref', p.ref, 'text', 'required maxlength="200"'))}<div class="field"><span>Triggers</span>${checked('Pipeline enabled', 'enabled', p.enabled)}${checked('Accept signed push webhooks', 'webhookEnabled', p.webhookEnabled)}</div></div><div class="hint-box warning">${icon('shield')}<span>Only trusted code belongs on this runner. Commands share a temporary checkout and run in order. A failing check stops the pipeline. Deployment must follow CI and security gates. Store secrets in the runner’s secret file, never in commands.</span></div><h3 class="section-title">Execution steps ${button('Add step', 'pipeline-add-step', 'plus', 'small')}</h3><div class="steps-editor" data-steps>${rows()}</div>${existing ? `<details class="details-block"><summary>Connect a GitHub push webhook</summary><div><p>Use the application/json content type and the deployment’s STRATA_WEBHOOK_SECRET. Only signed push events matching the repository and branch are accepted. Delivery IDs are deduplicated.</p><pre>${esc(location.origin + '/api/hooks/' + p.id)}</pre><p>The secret is configured by the operator; it is never exposed by the browser.</p></div></details>` : ''}`, async (f) => { capture(); await command('pipelines.save', { ...p, name: value(f, 'name'), baseId: value(f, 'baseId'), environment: value(f, 'environment'), repository: value(f, 'repository'), ref: value(f, 'ref'), enabled: bool(f, 'enabled'), webhookEnabled: bool(f, 'webhookEnabled'), steps }); await ctx.refresh(true); toast('Pipeline saved.'); }, { wide: true, projectId: p.baseId, submit: 'Save pipeline' });
    const form = $<HTMLFormElement>('form', d.el);
    const capture = () => steps = steps.map(s => ({ ...s, name: value(form, 'step-name:' + s.id), stage: value(form, 'step-stage:' + s.id), timeout: Number(value(form, 'step-timeout:' + s.id)), command: value(form, 'step-command:' + s.id) }));
    d.el.addEventListener('click', e => { const t = (e.target as Element).closest<HTMLElement>('button'); if (!t)
        return; let changed = false; if (t.dataset.action === 'pipeline-add-step') {
        capture();
        steps.push({ id: 'step_' + Date.now().toString(36), name: 'New step', stage: 'ci', command: '', timeout: 300 });
        changed = true;
    } if (t.dataset.stepRemove) {
        capture();
        steps = steps.filter(s => s.id !== t.dataset.stepRemove);
        changed = true;
    } if (t.dataset.stepUp || t.dataset.stepDown) {
        capture();
        const i = steps.findIndex(s => s.id === (t.dataset.stepUp || t.dataset.stepDown)), to = i + (t.dataset.stepUp ? -1 : 1);
        if (to >= 0 && to < steps.length)
            [steps[i], steps[to]] = [steps[to], steps[i]];
        changed = true;
    } if (changed) {
        $('[data-steps]', d.el).innerHTML = rows();
        form.dispatchEvent(new Event('input', { bubbles: true }));
    } });
}
export async function queuePipeline(ctx: UIContext, p: Pipeline): Promise<void> {
    if (!isAdmin(ctx))
        return;
    let selected = '';
    const d = formDialog('Run ' + p.name, `<div class="hint-box">${icon('branch')}<span>The pipeline definition is snapshotted for this run. ${p.steps.some(s => s.stage === 'deploy') ? 'CI and security run first. The runner then pauses for approval of the tested commit before any deployment.' : 'A failed step prevents subsequent steps from running.'}</span></div>${p.repository ? field('Pin a commit (optional)', input('commit', '', 'text', 'pattern="([a-f0-9]{40}|[a-f0-9]{64})" placeholder="Full commit SHA"'), 'Otherwise the runner resolves the configured reference, tests it and pins that exact commit before requesting approval.') : ''}${field('Linked work item', `<input type="hidden" name="recordId" value=""><div class="button-group"><button type="button" class="btn" data-run-work>${icon('link')}Choose work item</button><span class="muted" data-run-work-label style="font-size:11px">Optional</span></div>`)}<div class="run-overview"><div><span>Reference</span><strong>${esc(p.ref)}</strong></div><div><span>Environment</span><strong>${esc(p.environment || 'Not set')}</strong></div><div><span>Checks</span><strong>${p.steps.length} sequential steps</strong></div></div>`, async (f) => { const run = await command<Run>('pipelines.run', { id: p.id, recordId: selected, commit: value(f, 'commit') }); toast(run.status === 'approval' ? 'Run created. Approval is required.' : 'Pipeline queued.'); await ctx.refresh(); await runInspector(ctx, run.id); }, { submit: 'Queue run' });
    d.el.dataset.projectId = p.baseId;
    $('[data-run-work]', d.el).addEventListener('click', async () => { const picked = await pickRecords(ctx, selected ? [selected] : [], { single: true, baseId: p.baseId, title: 'Link this run to work' }); if (picked !== null) {
        selected = picked[0]?.id || '';
        d.el.dataset.projectId = picked[0]?.baseId || p.baseId;
        $('[data-run-work-label]', d.el).textContent = picked[0] ? picked[0].key + ' · ' + picked[0].title : 'Optional';
    } });
}
export async function runInspector(ctx: UIContext, id: string): Promise<void> {
    let run = await command<Run>('runs.get', { id });
    let busy = false, closed = false;
    const d = dialog(run.pipeline.name, '', { wide: true, subtitle: 'Run ' + run.id.slice(0, 12), footer: '<button type="button" class="btn" data-run-close>Close</button>' });
    d.el.dataset.projectId = run.pipeline.baseId;
    let lastVersion = 0;
    const draw = () => { const open = new Set([...d.body.querySelectorAll<HTMLDetailsElement>('details[open][data-step-log]')].map(el => el.dataset.stepLog)); const scroll = d.body.scrollTop; d.body.innerHTML = `<div style="display:flex;align-items:center;gap:12px">${status(run.status)}<span class="muted" style="font-size:11px">${esc(run.message || (run.status === 'queued' ? 'Waiting for an available runner.' : run.status === 'approval' ? 'CI and security passed. Review the tested commit, environment and commands before approving deployment.' : ''))}</span></div><div class="run-overview"><div><span>Source</span><strong>${esc(run.pipeline.repository || 'Inline commands')}</strong></div><div><span>Commit / reference</span><strong><code>${esc(run.commit || run.pipeline.ref)}</code></strong></div><div><span>Environment</span><strong>${esc(run.pipeline.environment || 'Not set')}</strong></div><div><span>Runner</span><strong>${esc(run.worker || 'Not assigned')}</strong></div><div><span>Created</span><strong>${esc(dateLabel(run.createdAt, { dateStyle: 'medium', timeStyle: 'short' }))}</strong></div><div><span>Approved by</span><strong>${esc(ctx.boot.users.find(u => u.id === run.approvedBy)?.name || 'Not approved')}</strong></div></div>${run.recordId ? `<button class="btn small" data-open-linked>${icon('link')}Open linked work item</button>` : ''}<div class="button-group" style="margin:18px 0">${isAdmin(ctx) && run.status === 'approval' ? button('Approve deployment run', 'run-approve', 'shield', 'primary') : ''}${isAdmin(ctx) && !['passed', 'failed', 'cancelled'].includes(run.status) ? button(run.cancelRequested ? 'Cancellation requested' : 'Cancel run', 'run-cancel', 'stop', 'danger', run.cancelRequested ? 'disabled' : '') : ''}${button('Refresh', 'run-refresh', 'refresh', 'small')}</div>${run.pipeline.steps.map((step, i) => { const result = run.results?.find(r => r.id === step.id); const opened = open.has(step.id) || lastVersion === 0 && (result?.status === 'running' || result?.status === 'failed' || i === 0); return `<details class="run-step" data-step-log="${step.id}" ${opened ? 'open' : ''}><summary>${icon(step.stage === 'security' ? 'shield' : step.stage === 'deploy' ? 'rocket' : 'checkCircle')}<strong>${esc(step.name)}</strong><small class="muted">${esc(step.stage)}</small>${status(result?.status || 'waiting')}</summary><pre class="run-log">${esc(result?.log || 'No output yet.')}</pre>${result?.finishedAt ? `<p class="view-note" style="margin:9px 13px">Exit code ${result.exitCode} · ${esc(dateLabel(result.finishedAt, { dateStyle: 'medium', timeStyle: 'short' }))}</p>` : ''}</details>`; }).join('')}<details class="details-block"><summary>Immutable pipeline snapshot</summary><div><p>This run keeps its original definition even when the pipeline is edited later.</p><pre>${esc(JSON.stringify(run.pipeline, null, 2))}</pre></div></details>`; lastVersion = run.version; d.body.scrollTop = scroll; };
    draw();
    const refresh = async () => { if (busy || closed)
        return; busy = true; try {
        const next = await command<Run>('runs.get', { id });
        if (closed)
            return;
        run = next;
        if (run.version !== lastVersion && !(window.getSelection()?.toString()))
            draw();
    }
    catch (e) {
        if (!closed)
            toast(errorMessage(e), 'error');
    }
    finally {
        busy = false;
    } };
    const timer = setInterval(() => { if (!document.hidden && !['passed', 'failed', 'cancelled'].includes(run.status))
        void refresh(); }, 3000);
    d.el.addEventListener('close', () => { closed = true; clearInterval(timer); }, { once: true });
    $('[data-run-close]', d.el).addEventListener('click', d.close);
    d.el.addEventListener('click', e => { const t = (e.target as Element).closest<HTMLElement>('button'); if (!t)
        return; safe(async () => { if (t.hasAttribute('data-open-linked')) {
        await ctx.openRecord(run.recordId);
        return;
    } switch (t.dataset.action) {
        case 'run-refresh':
            await refresh();
            break;
        case 'run-approve':
            if (await confirmDialog('Approve this deployment run?', 'CI and security have passed for the displayed commit. Approval releases the deployment commands in this immutable snapshot. Review the environment and commands before proceeding.', 'Approve run')) {
                run = await command<Run>('runs.approve', { id: run.id, version: run.version });
                draw();
                await ctx.refresh();
                toast('Run approved.');
            }
            break;
        case 'run-cancel':
            if (await confirmDialog('Cancel this run?', 'Running commands will be terminated when the runner receives the cancellation. External effects already performed are not automatically reversed.', 'Request cancellation')) {
                run = await command<Run>('runs.cancel', { id: run.id, version: run.version });
                draw();
                await ctx.refresh();
            }
            break;
    } }); });
}
async function mountAutomations(ctx: UIContext, root: HTMLElement, signal: AbortSignal): Promise<void> {
    const rules = await command<Rule[]>('automations.list', {}, signal);
    if (signal.aborted)
        return;
    root.innerHTML = `${intro('Less repetitive work. More predictable outcomes.', 'Rules run once per triggering change. All conditions must match; actions are validated and audited in the same transaction.', canAny(ctx, 'automations.write') ? button('Create automation', 'page-rule-add', 'plus', 'primary') : '')}<div class="rule-list">${rules.map(r => `<article class="rule-card">${icon('bolt')}<div><h3>${esc(r.name)}</h3><p>When <strong>${r.trigger === 'record.created' ? 'an item is created' : 'status changes'}</strong>${r.conditions?.length ? ` and ${r.conditions.length} condition${r.conditions.length > 1 ? 's' : ''} match` : ''}, set <strong>${esc(r.actionField)}</strong> to <strong>${esc(Array.isArray(r.actionValue) ? r.actionValue.join(', ') : r.actionValue)}</strong>.</p><small>${esc(ctx.boot.bases.find(b => b.id === r.baseId)?.name)} · ${r.enabled ? 'Enabled' : 'Disabled'}</small></div>${can(ctx, 'automations.write', r.baseId) ? `<button class="btn small" data-rule-edit="${r.id}">${icon('edit')}Edit</button><button class="btn small ${r.enabled ? 'ghost' : ''}" data-rule-toggle="${r.id}">${r.enabled ? 'Disable' : 'Enable'}</button>` : ''}</article>`).join('') || empty('Start with one useful rule', 'For example: when a critical bug is created, set its priority to urgent.')}</div><div class="hint-box" style="margin-top:22px">${icon('shield')}<span>Automation actions do not recursively trigger other rules. This avoids loops and runaway updates. Invalid transitions or missing required fields reject the entire change instead of leaving partially updated work.</span></div>`;
    root.addEventListener('click', e => { const t = (e.target as Element).closest<HTMLElement>('button'); if (!t)
        return; if (t.dataset.action === 'page-rule-add')
        ruleEditor(ctx); if (t.dataset.ruleEdit)
        ruleEditor(ctx, rules.find(r => r.id === t.dataset.ruleEdit)); if (t.dataset.ruleToggle)
        safe(async () => { const r = rules.find(r => r.id === t.dataset.ruleToggle)!; await command('automations.save', { ...r, enabled: !r.enabled }); await ctx.refresh(true); toast(r.enabled ? 'Automation disabled.' : 'Automation enabled.'); }); }, { signal });
}
function ruleEditor(ctx: UIContext, existing?: Rule): void {
    if (!isWriter(ctx))
        return;
    const available = ctx.boot.bases.find(activeBase);
    if (!available) {
        toast('Create or resume a project first.', 'info');
        return;
    }
    const r: Rule = existing ? clone(existing) : { ...emptyMeta(), baseId: ctx.baseId || available.id, name: '', enabled: true, trigger: 'record.created', conditions: [], actionField: 'priority', actionValue: 'high' };
    let conditions = clone(r.conditions || []), actionValue = r.actionValue;
    const d = formDialog(existing ? 'Edit automation' : 'Create automation', `${field('Rule name', input('name', r.name, 'text', 'required maxlength="120" placeholder="e.g. Escalate critical bugs"'))}<div class="form-grid">${field('Base', baseSelect(ctx, r.baseId, true))}${field('When', `<select name="trigger">${option('record.created', 'An item is created', r.trigger)}${option('status.changed', 'An item changes status', r.trigger)}</select>`)}</div><h3 class="section-title">Conditions ${button('Configure conditions', 'rule-conditions', 'filter', 'small')}</h3><div data-rule-conditions></div><div class="form-grid">${field('Then set', `<select name="actionField"></select>`)}<div data-rule-action></div></div>${checked('Rule enabled', 'enabled', r.enabled)}<div class="hint-box">${icon('bolt')}<span>All conditions are evaluated against the triggering change before any rule actions. Rules do not recurse. Custom fields are referenced by their stable ID.</span></div>`, async (f) => { const base = ctx.boot.bases.find(b => b.id === value(f, 'baseId'))!, fieldID = value(f, 'actionField'), custom = base.fields.find(f => 'fields.' + f.id === fieldID); let val: unknown = value(f, 'actionValue'); if (fieldID === 'assignees')
        val = new FormData(f).getAll('actionAssignees').map(String);
    else if (custom?.type === 'checkbox')
        val = bool(f, 'actionValue');
    else if (custom?.type === 'number')
        val = Number(val);
    else if (custom?.type === 'multiselect' || custom?.type === 'relation')
        val = comma(String(val)); await command('automations.save', { ...r, name: value(f, 'name'), baseId: base.id, trigger: value(f, 'trigger'), enabled: bool(f, 'enabled'), conditions, actionField: fieldID, actionValue: val }); await ctx.refresh(true); toast('Automation saved.'); }, { projectId: r.baseId, wide: true });
    const form = $<HTMLFormElement>('form', d.el), baseInput = $<HTMLSelectElement>('[name=baseId]', d.el), fieldInput = $<HTMLSelectElement>('[name=actionField]', d.el);
    const renderConditions = () => { $('[data-rule-conditions]', d.el).innerHTML = conditions.length ? conditions.map(c => `<span class="filter-chip" style="display:inline-flex;margin:0 6px 6px 0">${esc(c.field)} ${esc(c.op)} ${esc(Array.isArray(c.value) ? c.value.join(', ') : c.value)}</span>`).join('') : '<p class="muted" style="font-size:11px">No conditions · runs for every matching event.</p>'; };
    const renderAction = () => { const base = ctx.boot.bases.find(b => b.id === baseInput.value)!, id = fieldInput.value, f = base.fields.find(f => 'fields.' + f.id === id); let control = ''; if (id === 'status')
        control = `<select name="actionValue">${base.statuses.map(s => option(s.id, s.name, String(actionValue))).join('')}</select>`;
    else if (id === 'priority')
        control = `<select name="actionValue">${options(['urgent', 'high', 'normal', 'low', 'none'], String(actionValue))}</select>`;
    else if (id === 'assignees')
        control = peopleChecks(ctx, 'actionAssignees', Array.isArray(actionValue) ? actionValue.map(String) : []);
    else if (f?.type === 'select')
        control = `<select name="actionValue">${(f.options || []).map(o => option(o, o, String(actionValue))).join('')}</select>`;
    else if (f?.type === 'checkbox')
        control = checked('Enabled', 'actionValue', actionValue === true);
    else
        control = input('actionValue', Array.isArray(actionValue) ? actionValue.join(', ') : actionValue ?? '', f?.type === 'number' ? 'number' : f?.type === 'date' ? 'date' : 'text', f?.type === 'number' ? 'step="any"' : ''); $('[data-rule-action]', d.el).innerHTML = id === 'assignees' ? `<div class="field"><span>Assign to</span>${control}</div>` : field('Value', control, f?.type === 'relation' ? 'Comma-separated record IDs.' : f?.type === 'multiselect' ? 'Comma-separated option values.' : ''); };
    const renderFields = () => { const base = ctx.boot.bases.find(b => b.id === baseInput.value)!; fieldInput.innerHTML = option('priority', 'Priority', r.actionField) + option('status', 'Status', r.actionField) + option('assignees', 'Assignees', r.actionField) + base.fields.filter(f => f.type !== 'formula' && f.type !== 'rollup').map(f => option('fields.' + f.id, f.name, r.actionField)).join(''); renderAction(); };
    renderConditions();
    renderFields();
    fieldInput.addEventListener('change', () => { actionValue = ''; renderAction(); });
    baseInput.addEventListener('change', () => { actionValue = ''; conditions = []; renderConditions(); renderFields(); });
    $('[data-action=rule-conditions]', d.el).addEventListener('click', () => filterEditor({ ...ctx, baseId: baseInput.value }, conditions, next => { conditions = next; renderConditions(); form.dispatchEvent(new Event('input', { bubbles: true })); }));
}
async function mountDocuments(ctx: UIContext, root: HTMLElement, signal: AbortSignal): Promise<void> {
    const docs = await command<WorkspaceDocument[]>('documents.list', {}, signal);
    if (signal.aborted)
        return;
    docs.sort((a, b) => b.updatedAt.localeCompare(a.updatedAt));
    root.innerHTML = `${intro('Context should travel with the work.', 'Write decisions, product briefs and working agreements next to the projects they support.', canAny(ctx, 'documents.write') ? button('New document', 'page-document-add', 'plus', 'primary') : '')}<div class="document-list">${docs.map(d => `<button class="document-card" data-document="${d.id}">${icon('file')}<h3>${esc(d.title)}</h3><p>${esc(d.body.replace(/[#*`]/g, '').slice(0, 250))}</p><small>${esc(ctx.boot.bases.find(b => b.id === d.baseId)?.name || 'Workspace')} · Updated ${esc(dateLabel(d.updatedAt))}</small></button>`).join('') || empty('Keep the first decision here', 'Create a brief, a decision log or a delivery guide.')}</div>`;
    root.addEventListener('click', e => { const t = (e.target as Element).closest<HTMLElement>('button'); if (!t)
        return; if (t.dataset.action === 'page-document-add')
        documentEditor(ctx);
    else if (t.dataset.document)
        documentViewer(ctx, docs.find(d => d.id === t.dataset.document)!); }, { signal });
}
function documentViewer(ctx: UIContext, doc: WorkspaceDocument): void { const d = dialog(doc.title, `<article class="markdown">${markdown(doc.body)}</article>`, { wide: true, subtitle: ctx.boot.bases.find(b => b.id === doc.baseId)?.name || 'Workspace', footer: `${can(ctx, 'documents.write', doc.baseId) ? button('Edit document', 'document-edit', 'edit', 'primary') : ''}${button('Export Markdown', 'document-export', 'download')}` }); d.el.dataset.projectId = doc.baseId;
    d.el.addEventListener('click', e => { const t = (e.target as Element).closest<HTMLElement>('button'); if (t?.dataset.action === 'document-edit') {
    d.close();
    documentEditor(ctx, doc);
} if (t?.dataset.action === 'document-export')
    download(doc.title.replace(/[^a-z0-9 -]/gi, '') + '.md', doc.body, 'text/markdown'); }); }
function documentEditor(ctx: UIContext, existing?: WorkspaceDocument): void { if (!isWriter(ctx))
    return; const doc = existing || { ...emptyMeta(), baseId: ctx.baseId || '', title: '', body: '' }; const d = formDialog(existing ? 'Edit document' : 'New document', `${field('Title', input('title', doc.title, 'text', 'required maxlength="240"'))}${field('Linked base', baseSelect(ctx, doc.baseId))}<div class="button-group">${button('Write', 'document-write', 'edit', 'small')}${button('Preview', 'document-preview', 'eye', 'small')}</div><div data-document-input>${field('Markdown', `<textarea name="body" class="code-input" rows="18" style="min-height:360px" maxlength="200000" placeholder="# A decision worth keeping\n\nContext, options and the chosen direction…">${esc(doc.body)}</textarea>`)}</div><article class="markdown" data-document-preview hidden></article>`, async (f) => { await command('documents.save', { ...doc, title: value(f, 'title'), baseId: value(f, 'baseId'), body: String(new FormData(f).get('body') || '') }); await ctx.refresh(true); toast('Document saved.'); }, { wide: true, submit: 'Save document' }); d.el.dataset.projectId = doc.baseId;
    d.el.addEventListener('click', e => { const action = (e.target as Element).closest<HTMLElement>('button')?.dataset.action; if (action === 'document-preview') {
    $('[data-document-preview]', d.el).innerHTML = markdown($<HTMLTextAreaElement>('[name=body]', d.el).value);
    $<HTMLElement>('[data-document-preview]', d.el).hidden = false;
    $<HTMLElement>('[data-document-input]', d.el).hidden = true;
} if (action === 'document-write') {
    $<HTMLElement>('[data-document-preview]', d.el).hidden = true;
    $<HTMLElement>('[data-document-input]', d.el).hidden = false;
} }); }
export function download(filename: string, contents: string, type = 'text/plain'): void { const blob = new Blob([contents], { type: type + ';charset=utf-8' }), url = URL.createObjectURL(blob), a = document.createElement('a'); a.href = url; a.download = filename; document.body.append(a); a.click(); a.remove(); setTimeout(() => URL.revokeObjectURL(url), 3000); }
async function mountSettings(ctx: UIContext, root: HTMLElement, signal: AbortSignal): Promise<void> {
    const tab = location.hash === '#settings/mcp' ? 'mcp' : state.settingsTab;
    let tokens: Token[] = [];
    if (isAdmin(ctx) && tab === 'mcp')
        tokens = await command<Token[]>('tokens.list', {}, signal);
    if (signal.aborted)
        return;
    const sections = [['general', 'settings', 'Workspace'], ['people', 'users', 'People & access'], ['mcp', 'code', 'API & MCP'], ['security', 'shield', 'Security'], ['appearance', 'eye', 'Appearance']];
    const content = tab === 'general' ? `${guild?`<article class="g-card g-settings">${guild.assistant.paired?'<h3>Dayguild Connect</h3>':connectSetup(guild)}<a class="btn" href="#codex">Manage Codex</a></article>`:''}<h3>Workspace configuration</h3><p>Bases are configurable containers for portfolio, project, product or any other structured work.</p><div class="settings-box"><h3>Your bases</h3>${ctx.boot.bases.map(b => `<div class="settings-row"><div><strong>${esc(b.name)}</strong><small>${esc(b.kind)} · ${b.fields?.length || 0} fields · ${b.statuses.length} statuses${b.archived ? ' · Archived' : b.paused ? ' · Paused' : ''}</small></div>${can(ctx, 'bases.write', b.id) ? `<button class="btn small" data-settings-base="${b.id}">Configure</button>` : ''}</div>`).join('') || '<p>Create a base from the sidebar to start working.</p>'}</div><div class="settings-box"><h3>Deployment</h3><div class="settings-row"><div><strong>Dayguild ${esc(ctx.boot.version)}</strong><small>${esc(ctx.boot.deployment)}</small></div><span class="tag">Self-hosted</span></div><p>Tenant stores, keys and accounts are isolated. Use Access control for project grants and attribute policies. Field-level permissions are still pending.</p></div>` :
        tab === 'people' ? `<h3>People & access</h3><p>Administrators configure resources, users and delivery. Editors manage work, schemas and automations. Viewers can read the workspace.</p><div class="settings-box">${isAdmin(ctx) ? `<div class="button-group" style="margin-bottom:12px">${button('Add user', 'settings-user-add', 'plus', 'primary')}</div>` : ''}${ctx.boot.users.map(u => `<div class="settings-row"><div style="display:flex;gap:10px;align-items:center"><span class="comment-avatar">${esc(initials(u.name))}</span><div><strong>${esc(u.name)}${u.id === ctx.boot.user.id ? ' (you)' : ''}</strong><small>${esc(u.email)} · ${esc(u.role)}${u.disabled ? ' · Disabled' : ''}</small></div></div>${isAdmin(ctx) ? `<button class="btn small" data-user-edit="${u.id}">Manage</button>` : ''}</div>`).join('')}</div><div class="hint-box">${icon('users')}<span>Resources represent capacity; user accounts represent access. Link a resource to a user to enable their My work view. Creating a user does not send an email; share credentials through a secure channel.</span></div>` :
            tab === 'mcp' ? (guild ? `<div class="settings-box" data-guild-check>
            <h3>Connect to this Guild</h3>
            <p>Use the endpoint below and a token created in this Guild. Start with read-only access for status checks. Keep the token in the connector’s protected credential field.</p>
            <p>Check that <code>workspace_get</code> returns this <code>tenantId</code> before using the connector. A previous workspace can show the same task keys with older results.</p>
            <div class="button-group"><code style="overflow-wrap:anywhere">${esc(guild.id)}</code>${button('Copy workspace check','copy-guild-check','copy','small')}</div>
        </div>` : '') + mcpSettings(ctx, tokens) :
                tab === 'security' ? guild ? accountSecurity(guild) : `<h3>Security & operating boundaries</h3><p>Controls are enforced on the server. This round adds tenant-isolated stores, local project/record policies, authenticator MFA and persistent sessions. Release qualification is not complete.</p><div class="settings-box"><h3>Application controls</h3><div class="status-list"><div>${icon('checkCircle')}Server-side sessions and CSRF protection</div><div>${icon('checkCircle')}PBKDF2-HMAC-SHA256 password hashing</div><div>${icon('checkCircle')}Scoped, expiring, hashed API tokens</div><div>${icon('checkCircle')}Version checks and transactional writes</div><div>${icon('checkCircle')}CSP, origin checks and login throttling</div><div>${icon('checkCircle')}Audit events for changes and delivery</div></div></div><div class="settings-box"><h3>Operator requirements</h3><p>Put the app behind HTTPS. Keep its data volume on local storage. Do not run multiple app replicas against the same SQLite file.</p><p>The runner executes trusted code only. Do not expose the runner token, mount the Docker socket in the app, or share deployment secrets with untrusted repositories.</p><p>Use the supplied backup command for a consistent SQLite snapshot. A live copy of the main database file alone can omit WAL transactions.</p><p>Manage your authenticator and sessions under Account security. SSO, field-level permissions, OAuth-based MCP discovery, end-to-end encryption and multi-region high availability are not included.</p></div>` :
                    `<h3>Appearance</h3><p>Preferences are stored only in this browser. Work and shared view configuration remain on the server.</p><div class="settings-box"><div class="settings-row"><div><strong>Colour theme</strong><small>A light workspace, a dark workspace, or your system preference.</small></div><select aria-label="Colour theme" data-theme-choice>${option('system', 'Use system', readPreference('theme', 'system'))}${option('light', 'Light', readPreference('theme', 'system'))}${option('dark', 'Dark', readPreference('theme', 'system'))}</select></div><div class="settings-row"><div><strong>Keyboard shortcuts</strong><small>Visible actions remain available without shortcuts.</small></div><button class="btn small" data-action="shortcuts">View shortcuts</button></div></div>`;
    root.innerHTML = `<div class="settings-layout"><nav class="settings-nav" aria-label="Settings sections">${sections.map(([id, ico, name]) => `<button data-settings-tab="${id}" class="${id === tab ? 'active' : ''}">${icon(ico)}${name}</button>`).join('')}</nav><section class="settings-section">${content}</section></div>`;
    root.addEventListener('click', e => { const t = (e.target as Element).closest<HTMLElement>('button'); if (!t)
        return; if (t.dataset.settingsTab) {
        if (guild && t.dataset.settingsTab === 'people') {
            location.hash = 'guild';
            return;
        }
        if (t.dataset.settingsTab === 'mcp') {
            location.hash = 'settings/mcp';
            return;
        }
        state.settingsTab = t.dataset.settingsTab;
        if (location.hash === '#settings/mcp') {
            location.hash = 'settings';
            return;
        }
        safe(() => ctx.refresh());
        return;
    } if (t.dataset.settingsBase)
        configureBase(ctx, ctx.boot.bases.find(b => b.id === t.dataset.settingsBase)!); if (t.dataset.action === 'settings-user-add')
        userEditor(ctx); if (t.dataset.userEdit)
        userEditor(ctx, ctx.boot.users.find(u => u.id === t.dataset.userEdit)); if (t.dataset.action === 'settings-token-add')
        tokenEditor(ctx); if (t.dataset.tokenRevoke)
        safe(async () => { const tok = tokens.find(x => x.id === t.dataset.tokenRevoke)!; if (await confirmDialog('Revoke this token?', 'Clients using this token will immediately lose API and MCP access.', 'Revoke token')) {
            await command('tokens.delete', { id: tok.id, version: tok.version });
            await ctx.refresh();
            toast('Token revoked.');
        } }); if (t.dataset.action === 'copy-guild-check' && guild?.id) {
        const id=guild.id;
        safe(() => copy(`Call workspace_get on the Dayguild connector. Confirm tenantId equals ${id} before using task data. If it differs, stop and report a workspace mismatch. Do not write anything.`));
    }
    if (t.dataset.action === 'copy-mcp-url')
        safe(() => copy(location.origin + '/mcp')); }, { signal });
    root.addEventListener('change', e => { const t = e.target as HTMLSelectElement; if (t.hasAttribute('data-theme-choice')) {
        writePreference('theme', t.value);
        applyTheme();
    } }, { signal });
}
function mcpSettings(ctx: UIContext, tokens: Token[]): string { return `<h3>One API for people and agents.</h3><p>The MCP endpoint uses the same domain commands, validation and permissions as the interface. Tokens are shown once, hashed at rest and scoped at every request.</p><div class="settings-box"><h3>Streamable HTTP endpoint</h3><div class="button-group"><code style="font-size:12px;padding:8px">${esc(location.origin + '/mcp')}</code>${button('Copy endpoint', 'copy-mcp-url', 'copy', 'small')}</div><p>Protocol versions: 2026-07-28, 2025-11-25, 2025-06-18 and 2025-03-26. Stateless JSON response mode; no legacy SSE or stdio transport. Use a client that supports a Bearer Authorization header.</p><pre>${esc(JSON.stringify({ url: location.origin + '/mcp', headers: { Authorization: 'Bearer <your-token>' } }, null, 2))}</pre><p>This is connection information, not a client-specific configuration file. Store your token in the client’s secret configuration, not a repository.</p></div><div class="settings-box"><h3>API tokens</h3>${isAdmin(ctx) ? `${button('Create token', 'settings-token-add', 'plus', 'primary', 'style="margin-bottom:13px"')}${tokens.map(t => `<div class="settings-row"><div><strong>${esc(t.name)}</strong><small>${esc(t.scope)} scope · Expires ${esc(dateLabel(t.expiresAt))}</small></div><button class="btn small danger" data-token-revoke="${t.id}">Revoke</button></div>`).join('') || '<p>No API tokens created.</p>'}` : '<p>Ask a workspace administrator to provision a scoped token for your integration.</p>'}</div><div class="settings-box"><h3>Tools, resources & prompts</h3><p>Query and edit records, bases, fields and views; manage dependencies, schedules, time, documents and automations; inspect pipelines and run logs. Administrator-scoped tokens can configure and queue delivery.</p><p>The server also exposes workspace and document resources, plus planning and release-review prompts. Tool annotations distinguish read, write and destructive operations. Remote client approval settings remain your responsibility.</p><p>REST commands: <code>POST /api/v1/commands/{command}</code>. The machine-readable tool schemas are available at <code>GET /api/v1/schema</code>.</p></div>`; }
export function userEditor(ctx: UIContext, existing?: User): void {
    if (guild || !isAdmin(ctx))
        return;
    const u = existing || { ...emptyMeta(), name: '', email: '', role: 'member', disabled: false };
    const d = formDialog(existing ? 'Manage ' + u.name : 'Add a user', `${field('Name', input('name', u.name, 'text', 'required maxlength="120"'))}${field('Email', input('email', u.email, 'email', 'required maxlength="254" autocomplete="off"'))}<div class="form-grid">${field('Role', `<select name="role">${option('member','Member · explicit grants only',u.role)}${option('viewer', 'Viewer · legacy workspace read', u.role)}${option('editor', 'Editor · manage work', u.role)}${option('admin', 'Administrator · full access', u.role)}</select>`)}<div class="field"><span>Account status</span>${checked('Disable this account', 'disabled', u.disabled)}</div></div>${field(existing ? 'New password · optional' : 'Initial password', input('password', '', 'password', `${existing ? '' : 'required'} minlength="16" maxlength="1024" autocomplete="new-password"`), 'At least 16 characters. Existing sessions are invalidated when this account changes.')}<div class="button-group">${button('Generate password', 'user-generate-password', 'lock', 'small')}${button('Show password', 'user-show-password', 'eye', 'small')}</div><div class="hint-box">${icon('shield')}<span>Members require explicit grants in Access control. Legacy editor/viewer roles follow the migration policy. The last active administrator cannot be disabled or demoted. Credentials are not emailed automatically.</span></div>`, async (f) => { await command('users.save', { id: u.id, version: u.version, name: value(f, 'name'), email: value(f, 'email'), role: value(f, 'role'), disabled: bool(f, 'disabled'), password: String(new FormData(f).get('password') || '') }); if (u.id === ctx.boot.user.id) {
        toast('Account updated. Sign in again to continue.', 'info');
        window.dispatchEvent(new CustomEvent('session-expired'));
    }
    else {
        await ctx.refresh(true);
        toast('User saved.');
    } }, { submit: existing ? 'Save account' : 'Create account' });
    d.el.addEventListener('click', e => { const t = (e.target as Element).closest<HTMLElement>('button'); if (!t)
        return; const pw = $<HTMLInputElement>('[name=password]', d.el); if (t.dataset.action === 'user-generate-password') {
        const bytes = crypto.getRandomValues(new Uint8Array(24)), alphabet = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789!@#$%';
        pw.value = [...bytes].map(b => alphabet[b % alphabet.length]).join('');
        pw.type = 'text';
        pw.dispatchEvent(new Event('input', { bubbles: true }));
        t.nextElementSibling!.textContent = 'Hide password';
    } if (t.dataset.action === 'user-show-password') {
        pw.type = pw.type === 'password' ? 'text' : 'password';
        t.innerHTML = `${icon('eye')}${pw.type === 'password' ? 'Show password' : 'Hide password'}`;
    } });
}
function tokenEditor(ctx: UIContext): void { if (!isAdmin(ctx))
    return; formDialog('Create an API token', `${field('Token name', input('name', '', 'text', 'required maxlength="120" placeholder="e.g. Planning assistant"'))}<div class="form-grid">${field('Permission scope', `<select name="scope">${option('read', 'Read only')}${option('write', 'Read and edit work')}${option('admin', 'Administrator · includes delivery')}</select>`)}${field('Expires in (days)', input('days', 30, 'number', 'required min="1" max="365" step="1"'))}</div><div class="hint-box warning">${icon('lock')}<span>Administrator tokens can configure and execute trusted-code pipelines. Use read or write scope unless the integration genuinely needs delivery administration.</span></div>`, async (f) => { const result = await command<{
    token: Token;
    secret: string;
}>('tokens.create', { name: value(f, 'name'), scope: value(f, 'scope'), days: Number(value(f, 'days')) }); await ctx.refresh(); const secretDialog = dialog('Copy your token now', `<div class="hint-box warning">${icon('lock')}<span>This secret will not be shown again. Store it in a password manager or your client’s secret store.</span></div><code class="token-output">${esc(result.secret)}</code><p class="muted" style="font-size:11px">${esc(result.token.scope)} scope · Expires ${esc(dateLabel(result.token.expiresAt))}</p>`, { footer: '<button class="btn primary" type="button" data-copy-secret>Copy token</button>' }); $('[data-copy-secret]', secretDialog.el).addEventListener('click', () => safe(() => copy(result.secret))); }, { submit: 'Create token' }); }
export function readPreference(key: string, fallback: string): string { try {
    const v = JSON.parse(localStorage.getItem('strata.ui.v1') || '{}');
    return typeof v[key] === 'string' ? v[key] : fallback;
}
catch {
    return fallback;
} }
export function writePreference(key: string, value: string): void { try {
    const old = JSON.parse(localStorage.getItem('strata.ui.v1') || '{}');
    localStorage.setItem('strata.ui.v1', JSON.stringify({ ...old, [key]: value }));
}
catch {
    toast('Browser preferences could not be saved.', 'info');
} }
export function applyTheme(): void { const preference = readPreference('theme', 'system'); document.documentElement.dataset.theme = preference === 'dark' || preference === 'system' && matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'; }
async function mountActivity(ctx: UIContext, root: HTMLElement, signal: AbortSignal): Promise<void> { const events = await command<Audit[]>('audit.list', { limit: 200 }, signal); if (signal.aborted)
    return; root.innerHTML = `${intro('The story behind every change.', 'The latest 200 audit events across the workspace. Record-level activity is available in each item.')}<div class="settings-box"><div class="audit-list">${events.map(a => `<div class="audit-entry">${icon(a.action.startsWith('pipeline') || a.action.startsWith('run') ? 'branch' : a.action.startsWith('automation') ? 'bolt' : 'history')}<div><p><strong>${esc(a.actor)}</strong> · ${esc(a.action.replaceAll('.', ' '))}</p><p class="muted">${esc(a.name)}</p><small>${esc(dateLabel(a.at, { dateStyle: 'medium', timeStyle: 'short' }))}</small></div>${a.details ? `<button class="btn small ghost" data-audit="${a.id}">Details</button>` : ''}</div>`).join('') || '<p class="muted">No changes recorded yet.</p>'}</div></div>`; root.addEventListener('click', e => { const id = (e.target as Element).closest<HTMLElement>('[data-audit]')?.dataset.audit; if (!id)
    return; const a = events.find(a => a.id === id)!; dialog(a.action, `<pre data-audit-detail>${esc(JSON.stringify(a.details, null, 2))}</pre>`, { wide: true, subtitle: a.actor + ' · ' + dateLabel(a.at, { dateStyle: 'medium', timeStyle: 'short' }) }); }, { signal }); void ctx; }
async function mountTime(ctx: UIContext, root: HTMLElement, signal: AbortSignal): Promise<void> {
    const [times, records] = await Promise.all([command<TimeEntry[]>('times.list', {}, signal), command<QueryResult>('records.list', { limit: 2000 }, signal)]);
    if (signal.aborted)
        return;
    const byId = new Map(records.records.map(r => [r.id, r]));
    if (!state.timeMonth)
        state.timeMonth = ctx.boot.today.slice(0, 7);
    const draw = () => { const visible = times.filter(t => t.date.startsWith(state.timeMonth) && (!state.timeResource || t.resourceId === state.timeResource)).sort((a, b) => b.date.localeCompare(a.date)); const total = visible.reduce((s, t) => s + t.hours, 0), cost = visible.some(t=>ctx.boot.resources.find(r=>r.id===t.resourceId)?.rate == null) ? null : visible.reduce((s, t) => s + t.hours * (ctx.boot.resources.find(r => r.id === t.resourceId)?.rate || 0), 0); root.innerHTML = `${intro('Actual effort, connected to outcomes.', 'Time entries belong to leaf tasks. Costs use the current resource rates; currencies are not converted.', canAny(ctx, 'time.write') ? button('Log time', 'page-time-add', 'plus', 'primary') : '')}<div class="page-toolbar"><label class="field"><span>Month</span><input type="month" data-time-month value="${esc(state.timeMonth)}"></label><label class="field"><span>Resource</span><select data-time-resource>${option('', 'All resources', state.timeResource)}${ctx.boot.resources.map(r => option(r.id, r.name, state.timeResource)).join('')}</select></label><div style="margin-left:auto;display:flex;gap:25px"><div><span class="muted" style="font-size:10px">Logged effort</span><strong style="display:block;font-size:24px;margin-top:7px">${hours(total)}</strong></div><div><span class="muted" style="font-size:10px">Labour cost</span><strong style="display:block;font-size:24px;margin-top:7px">${money(cost, ctx.boot.bases[0]?.currency)}</strong></div></div></div><div class="table-scroll"><table class="run-table"><thead><tr><th>Date</th><th>Resource</th><th>Work item</th><th>Hours</th><th>Cost</th><th>Note</th>${isWriter(ctx) ? '<th></th>' : ''}</tr></thead><tbody>${visible.map(t => `<tr><td>${esc(dateLabel(t.date))}</td><td><span style="display:flex;gap:7px;align-items:center">${avatar(ctx.boot.resources.find(r => r.id === t.resourceId))}${esc(ctx.boot.resources.find(r => r.id === t.resourceId)?.name || t.resourceId)}</span></td><td><button class="record-link" data-record="${t.recordId}">${esc(byId.get(t.recordId)?.key || 'Open item')} · ${esc(byId.get(t.recordId)?.title || '')}</button></td><td>${num(t.hours)}</td><td>${money(ctx.boot.resources.find(r=>r.id===t.resourceId)?.rate == null ? null : t.hours * (ctx.boot.resources.find(r => r.id === t.resourceId)?.rate || 0), ctx.boot.bases[0]?.currency)}</td><td>${esc(t.note)}</td>${byId.has(t.recordId) && recordCan(ctx, byId.get(t.recordId)!, 'time.write') ? `<td><button class="icon-btn" data-edit-time="${t.id}" aria-label="Edit time entry">${icon('edit')}</button></td>` : ''}</tr>`).join('') || `<tr><td colspan="7">${empty('No time logged in this period', 'Choose another month or log time against a work item.')}</td></tr>`}</tbody></table></div>`; };
    draw();
    root.addEventListener('change', e => { const t = e.target as HTMLInputElement; if (t.hasAttribute('data-time-month')) {
        state.timeMonth = t.value;
        draw();
    } if (t.hasAttribute('data-time-resource')) {
        state.timeResource = t.value;
        draw();
    } }, { signal });
    root.addEventListener('click', e => { const t = (e.target as Element).closest<HTMLElement>('button'); if (t?.dataset.editTime) {
        const entry = times.find(x => x.id === t.dataset.editTime)!;
        const record = byId.get(entry.recordId);
        if (record) openTimeEditor(ctx, record, entry);
    } if (t?.dataset.action === 'page-time-add')
        safe(async () => { const picked = await pickRecords(ctx, [], { single: true, title: 'Choose work to log time against' }); if (picked?.length)
            openTimeEditor(ctx, picked[0]); }); }, { signal });
}
