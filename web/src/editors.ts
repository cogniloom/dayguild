import { bindFiles } from './task-files.js';
import type { TaskFile } from './task-files.js';
import { openDecision } from './decisions.js';
import { guild } from './guild.js';
import { guideCoordinator } from './guild-delegation.js';
import { addInactivityControl } from './guild-inactivity.js';
import { runLabel, queueReason } from './guild-runs.js';
import { coordinationHint, runAgent } from './guild-state.js';
import { command } from './api.js';
import { applyFieldControls, protectedEdit } from './field-access.js';
import type { UIContext, WorkRecord, ComputedRecord, Detail, Base, Field, SavedView, Filter, Resource, QueryResult, Schedule, Baseline, TimeEntry, Status } from './types.js';
import { activeBase, emptyMeta, isWriter, isAdmin, can, recordCan } from './types.js';
import { $, esc, icon, button, option, options, field, input, formDialog, dialog, confirmDialog, value, values, toast, errorMessage, plainRecord, hours, money, dateLabel, dayDiff, avatar, initials } from './ui.js';
import { columnNames, displayValue } from './views.js';
const clone = <T>(v: T): T => structuredClone(v);
const idFromName = (name: string): string => name.toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^_+|_+$/g, '').replace(/^[^a-z]+/, '').slice(0, 45) || 'field_' + Date.now().toString(36);
const bool = (f: HTMLFormElement, name: string): boolean => new FormData(f).has(name);
const comma = (s: string): string[] => [...new Set(s.split(',').map(v => v.trim()).filter(Boolean))];
const metaDefaults = { ...emptyMeta() };
function checked(label: string, name: string, on: boolean, extra = ''): string { return `<label class="check-row"><input type="checkbox" name="${esc(name)}" ${on ? 'checked' : ''} ${extra}><span>${esc(label)}</span></label>`; }
function baseSelect(ctx: UIContext, selected = '', required = false): string { return `<select name="baseId" ${required ? 'required' : ''}>${required ? '' : option('', 'Workspace-wide', selected)}${ctx.boot.bases.filter(activeBase).map(b => option(b.id, b.name, selected)).join('')}</select>`; }
function peopleChecks(ctx: UIContext, name: string, ids: string[]): string { return `<div class="check-grid people">${ctx.boot.resources.filter(r => !r.archived || ids.includes(r.id)).map(r => `<label class="check-row"><input type="checkbox" name="${name}" value="${r.id}" ${ids.includes(r.id) ? 'checked' : ''}>${avatar(r)}<span>${esc(r.name)}${r.archived ? ' (archived)' : ''}</span></label>`).join('') || '<p class="muted">Add resources before assigning work.</p>'}</div>`; }
/** Search-backed picker: large workspaces never render every record in a select. */
export async function pickRecords(ctx: UIContext, selected: string[] = [], opts: {
    single?: boolean;
    baseId?: string;
    exclude?: string;
    title?: string;
} = {}): Promise<ComputedRecord[] | null> {
    return new Promise(resolve => {
        const ids = new Set(selected), known = new Map(ctx.records.map(r => [r.id, r]));
        let requestNo = 0, settled = false, timer: ReturnType<typeof setTimeout> | undefined;
        const d = dialog(opts.title || 'Choose related work', `<div class="palette-search">${icon('search')}<input type="search" aria-label="Search work items" placeholder="Search by title, key or description" data-picker-search></div><div class="picker-selection muted" style="font-size:11px;margin:10px 0"></div><div class="palette-results" data-picker-results></div>`, { footer: `<button class="btn" type="button" data-picker-clear>Clear selection</button><button class="btn primary" type="button" data-picker-done>Use selection</button>` });
        const updateCount = () => { $('.picker-selection', d.el).textContent = `${ids.size} ${opts.single ? 'parent' : 'items'} selected${opts.single ? '' : ' · selections are kept while searching'}`; };
        const load = async () => { const seq = ++requestNo; try {
            const q = await command<QueryResult>('records.list', { baseId: opts.baseId || '', search: $<HTMLInputElement>('[data-picker-search]', d.el).value, limit: 70 });
            if (seq !== requestNo || !d.el.isConnected)
                return;
            for (const r of q.records)
                known.set(r.id, r);
            $('[data-picker-results]', d.el).innerHTML = q.records.filter(r => r.id !== opts.exclude).map(r => `<label class="palette-result"><input type="${opts.single ? 'radio' : 'checkbox'}" name="pick-record" value="${r.id}" ${ids.has(r.id) ? 'checked' : ''}><div><strong>${esc(r.title)}</strong><small>${esc(r.key)} · ${esc(ctx.boot.bases.find(b => b.id === r.baseId)?.name)}</small></div></label>`).join('') || '<p class="muted" style="padding:20px">No matching work items.</p>';
            if (q.total > 70)
                $('[data-picker-results]', d.el).insertAdjacentHTML('beforeend', '<p class="view-note">Showing the first 70 results. Refine your search to find another item.</p>');
        }
        catch (e) {
            $('[data-picker-results]', d.el).innerHTML = `<div class="form-error">${esc(errorMessage(e))}</div>`;
        } };
        d.el.addEventListener('change', e => { const target = e.target as HTMLInputElement; if (target.name !== 'pick-record')
            return; if (opts.single)
            ids.clear(); if (target.checked)
            ids.add(target.value);
        else
            ids.delete(target.value); updateCount(); });
        $('[data-picker-search]', d.el).addEventListener('input', () => { clearTimeout(timer); timer = setTimeout(() => { void load(); }, 150); });
        $('[data-picker-clear]', d.el).addEventListener('click', () => { ids.clear(); updateCount(); void load(); });
        $('[data-picker-done]', d.el).addEventListener('click', async () => { const btn = $<HTMLButtonElement>('[data-picker-done]', d.el); btn.disabled = true; try {
            const missing = [...ids].filter(id => !known.has(id));
            if (missing.length) {
                const q = await command<QueryResult>('records.list', { filters: [{ field: 'id', op: 'in', value: missing }], limit: 100 });
                for (const r of q.records)
                    known.set(r.id, r);
            }
            settled = true;
            resolve([...ids].map(id => known.get(id)).filter((r): r is ComputedRecord => !!r));
            d.close();
        }
        catch (e) {
            toast(errorMessage(e), 'error');
            btn.disabled = false;
        } });
        d.el.addEventListener('close', () => { requestNo++; clearTimeout(timer); if (!settled)
            resolve(null); }, { once: true });
        updateCount();
        void load();
        $<HTMLInputElement>('[data-picker-search]', d.el).focus();
    });
}
function customControl(f: Field, v: unknown, r: ComputedRecord | undefined, ctx: UIContext): string {
    const name = 'custom:' + f.id, required = f.required ? 'required' : '';
    if (f.type === 'formula' || f.type === 'rollup')
        return field(f.name, `<output class="calculated-output">${r ? displayValue(r, 'fields.' + f.id, ctx) : 'Calculated after saving'}</output>`, f.type === 'formula' ? f.formula : `${f.aggregate} of ${f.targetField || 'records'} through ${f.relationField}`);
    if (f.type === 'checkbox')
        return `<div class="field"><span>${esc(f.name)}</span>${checked('Enabled', name, v === true)}</div>`;
    if (f.type === 'select')
        return field(f.name, `<select name="${name}" ${required}>${option('', 'Not set', String(v || ''))}${(f.options || []).map(o => option(o, o, String(v || ''))).join('')}</select>`);
    if (f.type === 'multiselect') {
        const selected = Array.isArray(v) ? v : [];
        return `<div class="field"><span>${esc(f.name)}${f.required ? ' · required' : ''}</span><div class="check-grid">${(f.options || []).map(o => checked(o, name, selected.includes(o), `value="${esc(o)}"`)).join('')}</div></div>`;
    }
    if (f.type === 'relation') {
        const selected = Array.isArray(v) ? v.map(String) : [];
        return `<div class="field"><span>${esc(f.name)}</span><div data-relation-summary="${f.id}">${selected.map(id => `<span class="tag">${esc(ctx.records.find(r => r.id === id)?.key || id)}</span>`).join(' ') || '<span class="muted">No related work</span>'}</div><button class="btn" type="button" data-relation-edit="${f.id}">${icon('link')}Choose related work</button></div>`;
    }
    if (f.type === 'number')
        return field(f.name, input(name, v ?? '', 'number', `step="any" ${required}`));
    if (f.type === 'date' || f.type === 'url')
        return field(f.name, input(name, v ?? '', f.type, required));
    return field(f.name, `<textarea name="${name}" rows="2" style="min-height:69px" maxlength="10000" ${required}>${esc(v || '')}</textarea>`);
}
function collectCustom(form: HTMLFormElement, base: Base, relations: Record<string, string[]>): Record<string, unknown> { const out: Record<string, unknown> = {}; for (const f of base.fields || []) {
    const name = 'custom:' + f.id;
    if (f.type === 'formula' || f.type === 'rollup')
        continue;
    if (f.type === 'checkbox')
        out[f.id] = bool(form, name);
    else if (f.type === 'multiselect')
        out[f.id] = values(form, name);
    else if (f.type === 'relation')
        out[f.id] = relations[f.id] || [];
    else if (f.type === 'number') {
        const v = value(form, name);
        if (v !== '')
            out[f.id] = Number(v);
    }
    else {
        const v = value(form, name);
        if (v !== '')
            out[f.id] = v;
    }
} return out; }
export async function openRecordEditor(ctx: UIContext, id?: string, defaults: Partial<WorkRecord> = {}, detailsOnly = false): Promise<void> {
    let detail: (Detail & {files?: TaskFile[]}) | undefined;
    if (id)
        detail = await command<Detail>('records.get', { id });
    const base = ctx.boot.bases.find(b => b.id === (detail?.record.baseId || defaults.baseId || ctx.baseId));
    if (!base) {
        toast('Choose or create a base before adding work.', 'info');
        return;
    }
    if (base.paused) { toast('This project is paused.', 'info'); return; }
    if (guild && detail && !detailsOnly && !guild.decisions?.some(d=>d.recordId===id) && openDecision(ctx,detail,()=>void openRecordEditor(ctx,id,defaults,true).catch(e=>toast(errorMessage(e),'error')))) return;
    if (!detail && !can(ctx, 'records.write', base.id))
        return;
    const r: WorkRecord = detail ? plainRecord(detail.record) : { ...emptyMeta(), baseId: base.id, key: '', title: '', description: '', kind: base.types.includes('task') ? 'task' : base.types[0], status: base.statuses[0].id, priority: 'normal', parentId: '', assignees: [], estimate: 0, start: '', notBefore: '', due: '', deadline: '', progress: 0, fields: {}, tags: [], position: 0, archived: false, ...defaults };
    const relations: Record<string, string[]> = {};
    for (const f of base.fields || [])
        if (f.type === 'relation')
            relations[f.id] = Array.isArray(r.fields[f.id]) ? (r.fields[f.id] as unknown[]).map(String) : [];
    let parentName = ctx.records.find(x => x.id === r.parentId)?.title || r.parentId;
    const allowed = (action: string): boolean => detail ? recordCan(ctx, detail.record, action) : can(ctx, action, base.id);
    const readonly = !allowed('records.write') || r.archived;
    const html = `${detail?.record.fieldErrors?.length ? `<div class="hint-box warning">${icon('alert')}<span>${esc(detail.record.fieldErrors.join('; '))}</span></div>` : ''}${field('Title', input('title', r.title, 'text', 'required maxlength="240" class="record-title-input" placeholder="What needs to happen?"'))}<div class="form-grid three">${field('Type', `<select name="kind">${options(base.types, r.kind)}</select>`)}${field('Status', `<select name="status">${base.statuses.map(s => option(s.id, s.name, r.status)).join('')}</select>`)}${field('Priority', `<select name="priority">${options(['urgent', 'high', 'normal', 'low', 'none'], r.priority)}</select>`)}</div>${field('Description', `<textarea name="description" class="description-input" rows="5" maxlength="100000" placeholder="Context, acceptance criteria and useful details…">${esc(r.description)}</textarea>`)}<div class="field"><span>Assignees</span>${peopleChecks(ctx, 'assignees', r.assignees || [])}<small>Estimated effort is divided equally between assignees. Working calendars determine available time.</small>${guild?`<small>Adding an agent queues a run on your account. ${guild.assistant.background?'Background work can consume your usage.':'This assignment will wait until you connect a runner and enable background work.'} Review run settings and results in Dawn.</small>`:''}</div><div class="form-grid three">${field(detail?.record.childCount ? 'Effort · calculated from children' : 'Effort estimate (hours)', input('estimate', detail?.record.childCount ? detail.record.rollupEstimate : r.estimate, 'number', `step="0.25" min="0" max="1000000" ${detail?.record.childCount ? 'disabled' : ''}`), detail?.record.childCount ? 'Parent estimates are never added on top of child estimates.' : 'Estimate the whole task, not hours per assignee.')}${field('Progress (%)', input('progress', r.progress, 'number', `min="0" max="100" step="1" ${detail?.record.childCount ? 'disabled' : ''}`))}<div class="field"><span>Parent item</span><div class="parent-choice"><input name="parentId" type="hidden" value="${esc(r.parentId)}"><span data-parent-name>${esc(parentName || 'Top-level work')}</span></div><div class="button-group"><button class="btn small" type="button" data-parent-pick>${icon('folder')}Choose parent</button><button class="btn small ghost" type="button" data-parent-clear>Clear</button></div></div></div><div class="form-grid">${field('Planned start', input('start', r.start, 'date'), 'May be recalculated by Plan schedule.')}${field('Planned finish', input('due', r.due, 'date'))}${field('Do not start before', input('notBefore', r.notBefore || '', 'date'), 'A constraint: the scheduler will not bring work before this date.')}${field('Deadline', input('deadline', r.deadline, 'date'), 'A target, not a scheduling constraint. Late forecasts are flagged.')}</div>${field('Tags', input('tags', r.tags?.join(', ') || '', 'text', 'placeholder="Separate tags with commas"'))}${base.fields?.length ? `<h3 class="section-title">Custom fields <span class="muted">${base.fields.length} fields</span></h3><div class="form-grid">${base.fields.map(f => customControl(f, r.fields[f.id], detail?.record, ctx)).join('')}</div>` : ''}${detail ? `<div class="computed-fields"><div class="computed-stat"><span>Logged time</span><strong>${hours(detail.record.actualHours)}</strong></div><div class="computed-stat"><span>Actual labour cost</span><strong>${money(detail.record.cost, base.currency)}</strong></div><div class="computed-stat"><span>Forecast effort</span><strong>${hours(detail.record.rollupEstimate)}</strong></div></div>` : ''}`;
    const d = formDialog(detail ? r.key : 'New work item', html, async (form) => {
        const next = { ...r, title: value(form, 'title'), description: descriptionText(), kind: value(form, 'kind'), status: value(form, 'status'), priority: value(form, 'priority'), assignees: values(form, 'assignees'), estimate: detail?.record.childCount ? 0 : Number(value(form, 'estimate')), progress: detail?.record.childCount ? r.progress : Number(value(form, 'progress')), parentId: value(form, 'parentId'), start: value(form, 'start'), notBefore: value(form, 'notBefore'), due: value(form, 'due'), deadline: value(form, 'deadline'), tags: comma(value(form, 'tags')), fields: collectCustom(form, base, relations) };
        // The server compares legacy assignments in order. A metadata edit
        // should not reassign the task in the order shown by the picker.
        if (guild?.dawnCoordinates && r.assignees?.includes('dawn') && r.assignees.length === next.assignees.length &&
            r.assignees.every(id => next.assignees.includes(id))) next.assignees = r.assignees;
        const saved = await command<WorkRecord>('records.save', { ...protectedEdit(r, next, detail?.record.fieldAccess), uploads: uploads() });
        if(guild)window.dispatchEvent(new Event('guild-refresh-activity'));
        toast(`${saved.key} ${id ? 'updated' : 'created'}.`);
        await ctx.refresh(true);
    }, { panel: true, subtitle: `${base.name} · ${id ? (r.archived ? 'Archived work' : `Version ${r.version}`) : 'Changes are shared across every view'}`, submit: id ? 'Save changes' : 'Create work item' });
    const form = $<HTMLFormElement>('form', d.el);
    d.el.dataset.projectId = base.id;
    // An active project's unsaved form may contain labels from another project.
    // Keep the draft and the original relationship values, hide stale previews.
    d.el.addEventListener('project-visibility', e => {
        if (!(e as CustomEvent).detail.newPause) return;
        for (const summary of d.el.querySelectorAll<HTMLElement>('[data-relation-summary]:has(.tag)'))
            summary.textContent = 'Project visibility changed. Reopen the picker to see available items.';
    });
    applyFieldControls(form, detail?.record.fieldAccess);
    if (detail && !readonly && guild?.owner && base.statuses.some(s => s.id === r.status && s.category !== 'done'))
        addInactivityControl(form, r, ctx.boot.resources);
    if (!readonly && guild?.dawnCoordinates)
        guideCoordinator(form, !!detail && r.kind !== 'decision' && !!r.assignees?.includes('dawn'));
    if(detail && guild){
        // Keep private runner information out of the shared record and its form data.
        const panel=document.createElement('section');
        panel.className='record-agent-activity';
        panel.setAttribute('aria-label','Your agent activity');
        d.body.prepend(panel);
        const update=()=>{
            const current=guild;
            const decision=current?.decisions?.find(d=>d.recordId===r.id);
            const jobs=current?.jobs.filter(j=>j.kind==='task'&&j.recordId===r.id)??[];
            if(decision){
                panel.hidden=false;
                const body=`<strong>${esc(decision.agentName)} needs your input</strong><p>${esc(decision.question)}</p>
                    <a class="btn small" href="#decisions/${encodeURIComponent(decision.id)}" target="_blank" rel="noopener">Answer in Decisions ↗</a>`;
                if(panel.innerHTML!==body)panel.innerHTML=body;
                return;
            }
            const waiting=current?.attention?.find(j=>j.recordId===r.id);
            if(waiting&&!waiting.waitingForBackground){
                panel.hidden=false;
                const message=coordinationHint(waiting)||waiting.recommendation||waiting.text;
                const body=`<strong>${waiting.state==='review'?'Ready for approval':waiting.needsSource?'Project files needed':'Agent stopped'} · ${esc(runAgent(waiting,waiting.agentName))}</strong>
                    <p>${esc(message.slice(0,240))}${message.length>240?'…':''}</p>
                    <a class="btn small" href="#attention/${encodeURIComponent(waiting.id)}" target="_blank" rel="noopener">See next steps ↗</a>`;
                if(panel.innerHTML!==body)panel.innerHTML=body;
                return;
            }
            if(!current||!jobs.length){panel.hidden=true;panel.replaceChildren();return;}
            panel.hidden=false;
            const latest=jobs.find(j=>j.state==='running')||jobs[0];
            const name=runAgent(latest,ctx.boot.resources.find(a=>a.id===latest.agentId)?.name||'Agent');
            const clue=queueReason(current,latest)||latest.question?.questions[0]?.question||
                (latest.state==='running'&&latest.activity?.message)||latest.text;
            const body=`<strong>${esc(name)} · ${esc(runLabel(latest))}</strong>
                ${clue?`<p>${esc(clue.slice(0,240))}${clue.length>240?'…':''}</p>`:''}
                <small>Updated ${esc(new Date(latest.updatedAt||latest.at).toLocaleString())}</small>
                <a class="btn small" href="#dawn/run/${encodeURIComponent(latest.id)}" target="_blank" rel="noopener">View run in Dawn ↗</a>
                ${latest.canCorrect&&!latest.coordinationHeld&&latest.recordVersion===r.version?`<a class="btn small" href="#dawn/run/${encodeURIComponent(latest.id)}/correct" target="_blank" rel="noopener">Report a mistake ↗</a>`:''}`;
            if(panel.innerHTML!==body)panel.innerHTML=body;
        };
        update();
        window.addEventListener('guild-activity',update);
        window.dispatchEvent(new Event('guild-refresh-activity'));
        d.el.addEventListener('close',()=>window.removeEventListener('guild-activity',update),{once:true});
        if (base.kind==='project' && !base.archived && !r.archived) {
            const results=document.createElement('section');
            results.className='pr-issue-link';
            results.innerHTML=`<strong>Results</strong><button type="button" class="btn small" data-issue-results>${icon('play')} View media and builds</button>`;
            panel.after(results);
            $('button',results).addEventListener('click',async()=>{
                try {
                    const {openProjectResults}=await import('./project-results.js');
                    if (d.el.open) openProjectResults(base,r);
                } catch (e) { toast(errorMessage(e),'error'); }
            });
        }
    }
    const markDirty = () => form.dispatchEvent(new Event('input', { bubbles: true }));
    $('[data-parent-pick]', d.el).addEventListener('click', async () => { const picked = await pickRecords(ctx, r.parentId ? [r.parentId] : [], { single: true, baseId: base.id, exclude: r.id, title: 'Choose a parent item' }); if (picked !== null) {
        $<HTMLInputElement>('[name=parentId]', d.el).value = picked[0]?.id || '';
        parentName = picked[0]?.title || '';
        $('[data-parent-name]', d.el).textContent = parentName || 'Top-level work';
        markDirty();
    } });
    $('[data-parent-clear]', d.el).addEventListener('click', () => { $<HTMLInputElement>('[name=parentId]', d.el).value = ''; $('[data-parent-name]', d.el).textContent = 'Top-level work'; markDirty(); });
    for (const btn of d.el.querySelectorAll<HTMLButtonElement>('[data-relation-edit]'))
        btn.addEventListener('click', async () => { const fid = btn.dataset.relationEdit!; const selected = await pickRecords(ctx, relations[fid], { exclude: r.id, title: 'Choose ' + base.fields.find(f => f.id === fid)?.name }); if (selected) {
            relations[fid] = selected.map(r => r.id);
            $(`[data-relation-summary="${fid}"]`, d.el).innerHTML = selected.map(r => `<span class="tag">${esc(r.key)} · ${esc(r.title)}</span>`).join(' ') || '<span class="muted">No related work</span>';
            markDirty();
        } });
    if (readonly) {
        for (const el of form.querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement | HTMLButtonElement>('input,select,textarea,button'))
            el.disabled = true;
        $<HTMLButtonElement>('[data-save]', d.el).hidden = true;
        $('.save-state', d.el).textContent = r.archived ? 'Restore this item before editing.' : 'You have read-only access.';
        $('[data-cancel]', d.el).textContent = 'Close';
    }
    const description = $<HTMLTextAreaElement>('[name=description]', form);
    // Keep original line endings and whitespace on unrelated edits.
    const initialText = description.value;
    const descriptionText = () => description.value === initialText ? r.description : description.value;
    const uploads = bindFiles(description, detail?.files || [], async file => {
        const current = await command<{record:WorkRecord,data:string,files:TaskFile[]}>('records.get', {id,file});
        if (current.record.version !== r.version) throw Error('Task changed. Reopen to review its files.');
        return current;
    }, readonly);
    if (detail) {
        const extra = document.createElement('section');
        extra.className = 'record-extras';
        d.body.append(extra);
        let currentTab = 'activity';
        const dependencies = (detail: Detail) => {
            const notice = detail.record.pausedPrerequisite
                ? `<div class="hint-box">${icon('pause')}<span>A prerequisite is in a paused project. Its link is suspended until that project resumes. Check whether this item can proceed independently.</span></div>`
                : '';
            const rows = detail.dependencies.map(dep => { const predecessor = dep.to === r.id; const linked = ctx.records.find(x => x.id === (predecessor ? dep.from : dep.to)); return `<div class="dependency-row">${icon('link')}<span><strong>${predecessor ? 'Blocked by' : 'Blocks'} ${esc(linked?.key || 'record')}</strong><small>${esc(linked?.title || (predecessor ? dep.from : dep.to))} · ${dep.lag} day lag</small></span>${allowed('records.write') ? `<button class="icon-btn" type="button" aria-label="Remove dependency" data-dependency-remove="${dep.id}">${icon('trash')}</button>` : ''}</div>`; }).join('');
            return notice + rows || '<p class="muted">No dependencies. Add a predecessor to express the sequence of work.</p>';
        };
        const drawExtra = () => { if (!detail)
            return; extra.innerHTML = `<div class="detail-actions">${!r.archived ? `${allowed('comments.write') ? button('Add comment', 'extra-comment', 'file') : ''}${allowed('time.write') && !detail.record.childCount ? button('Log time', 'extra-time', 'clock') : ''}${allowed('records.write') ? button('Add dependency', 'extra-dependency', 'link') : ''}${can(ctx, 'records.write', base.id) ? button('Create child', 'extra-child', 'plus') : ''}` : ''}${button('Copy link', 'extra-copy', 'link')}${allowed('records.write') ? button(r.archived ? 'Restore' : 'Archive', 'extra-archive', 'archive', r.archived ? '' : 'ghost') : ''}</div><div class="detail-tabs"><button type="button" data-extra-tab="github" class="${currentTab === 'github' ? 'active' : ''}">GitHub</button><button type="button" data-extra-tab="activity" class="${currentTab === 'activity' ? 'active' : ''}">Activity (${detail.activity?.length || 0})</button><button type="button" data-extra-tab="comments" class="${currentTab === 'comments' ? 'active' : ''}">Comments (${detail.comments.length})</button><button type="button" data-extra-tab="dependencies" class="${currentTab === 'dependencies' ? 'active' : ''}">Dependencies (${detail.dependencies.length})</button><button type="button" data-extra-tab="time" class="${currentTab === 'time' ? 'active' : ''}">Time (${detail.timeEntries.length})</button></div><div data-extra-content>${currentTab === 'github' ? '<div data-record-github>Loading repository links…</div>' : currentTab === 'activity' ? `<div class="audit-list">${(detail.activity || []).map(a => `<div class="audit-entry">${icon('history')}<div><p><strong>${esc(a.actor)}</strong> · ${esc(a.action.replaceAll('.', ' '))}</p><small>${esc(dateLabel(a.at, { dateStyle: 'medium', timeStyle: 'short' }))}</small></div></div>`).join('') || '<p class="muted">No activity recorded.</p>'}</div>` : currentTab === 'comments' ? detail.comments.map(c => { const u = ctx.boot.users.find(u => u.id === c.authorId); return `<div class="comment"><div class="comment-avatar">${esc(initials(u?.name || 'User'))}</div><div class="comment-main"><header><strong>${esc(u?.name || 'User')}</strong><span>${esc(dateLabel(c.createdAt, { dateStyle: 'medium', timeStyle: 'short' }))}</span></header><p>${esc(c.body)}</p></div></div>`; }).join('') || '<p class="muted">No comments yet.</p>' : currentTab === 'dependencies' ? dependencies(detail) : detail.timeEntries.map(t => `<div class="time-row">${avatar(ctx.boot.resources.find(x => x.id === t.resourceId))}<span><strong>${hours(t.hours)} · ${esc(ctx.boot.resources.find(x => x.id === t.resourceId)?.name)}</strong><small>${esc(dateLabel(t.date))} · ${esc(t.note)}</small></span>${allowed('time.write') ? `<button class="icon-btn" type="button" data-time-edit="${t.id}" aria-label="Edit time entry">${icon('edit')}</button>` : ''}</div>`).join('') || '<p class="muted">No time logged yet.</p>'}</div>`; };
        const reloadExtra = async () => { detail = await command<Detail>('records.get', { id: r.id }); drawExtra(); await ctx.refresh(); };
        let linkRevision = 0;
        d.el.addEventListener('project-visibility', async () => {
            // Temporary suspension can change either end of a dependency.
            // Refresh only the linked data so an unrelated draft survives.
            const revision = ++linkRevision;
            detail!.dependencies = [];
            if (currentTab === 'dependencies') drawExtra();
            try {
                const next = await command<Detail>('records.get', { id: r.id });
                if (!d.el.open || revision !== linkRevision) return;
                detail!.dependencies = next.dependencies;
                detail!.record.pausedPrerequisite = next.record.pausedPrerequisite;
                if (currentTab !== 'github') drawExtra();
            } catch (e) {
                if (d.el.open && revision === linkRevision) toast(errorMessage(e), 'error');
            }
        });
        extra.addEventListener('click', async (e) => {
            const target = (e.target as Element).closest<HTMLElement>('button');
            if (!target)
                return;
            try {
                if (target.dataset.extraTab) {
                    currentTab = target.dataset.extraTab;
                    drawExtra();
                    if(currentTab==='github') { const target=extra.querySelector<HTMLElement>('[data-record-github]');if(target){const {mountRecordDevelopment}=await import('./github-details.js');await mountRecordDevelopment(ctx,target,r.id);} }
                    return;
                }
                if (target.dataset.dependencyRemove) {
                    const dep = detail!.dependencies.find(x => x.id === target.dataset.dependencyRemove)!;
                    if (await confirmDialog('Remove this dependency?', 'The records and their dates will remain unchanged.', 'Remove dependency')) {
                        await command('dependencies.delete', { id: dep.id, version: dep.version });
                        await reloadExtra();
                    }
                    return;
                }
                if (target.dataset.timeEdit) {
                    openTimeEditor(ctx, r, detail!.timeEntries.find(t => t.id === target.dataset.timeEdit), reloadExtra);
                    return;
                }
                switch (target.dataset.action) {
                    case 'extra-comment':
                        formDialog('Add a comment', field('Comment', `<textarea name="body" required maxlength="20000" rows="6" placeholder="Share context, a decision or an update…"></textarea>`), async (f) => { await command('comments.create', { recordId: r.id, body: value(f, 'body') }); currentTab = 'comments'; await reloadExtra(); }, { submit: 'Post comment' });
                        break;
                    case 'extra-time':
                        openTimeEditor(ctx, r, undefined, reloadExtra);
                        break;
                    case 'extra-dependency':
                        await openDependencyEditor(ctx, r, async () => { currentTab = 'dependencies'; await reloadExtra(); });
                        break;
                    case 'extra-copy':
                        await navigator.clipboard.writeText(location.origin + '/#record/' + r.id);
                        toast('Link copied.');
                        break;
                    case 'extra-archive':
                        if (await confirmDialog(r.archived ? 'Restore this item?' : 'Archive this item?', r.archived ? 'This item and its children will return to active views.' : 'This item and all its children will leave active views. Their data and activity are retained.', r.archived ? 'Restore' : 'Archive')) {
                            await command('records.archive', { id: r.id, version: r.version, archived: !r.archived });
                            d.close();
                            await ctx.refresh(true);
                            toast(r.archived ? 'Item restored.' : 'Item archived.');
                        }
                        break;
                    case 'extra-child':
                        if (await confirmDialog('Open a new child item?', 'The current editor will close. Save any changes first; unsaved edits here will be discarded.', 'Open child editor')) {
                            d.close();
                            await openRecordEditor(ctx, undefined, { baseId: base.id, parentId: r.id });
                        }
                        break;
                }
            }
            catch (err) {
                toast(errorMessage(err), 'error');
            }
        });
        drawExtra();
    }
    if (!readonly)
        $<HTMLInputElement>('[name=title]', d.el).focus();
}
export function openTimeEditor(ctx: UIContext, record: Pick<WorkRecord, 'id' | 'baseId'>, entry?: TimeEntry, done?: () => Promise<void>): void {
    const { id: recordId, baseId: projectId } = record;
    const resources = ctx.boot.resources.filter(r => !r.archived || r.id === entry?.resourceId);
    const chosen = entry?.resourceId || resources.find(r => r.userId === ctx.boot.user.id)?.id || resources[0]?.id || '';
    formDialog(entry ? 'Edit logged time' : 'Log time', `<div class="form-grid">${field('Resource', `<select name="resourceId" required>${resources.map(r => option(r.id, r.name, chosen)).join('')}</select>`)}${field('Date', input('date', entry?.date || ctx.boot.today, 'date', 'required'))}${field('Hours', input('hours', entry?.hours || 1, 'number', 'required min="0.01" max="24" step="0.01"'))}</div>${field('Note', `<textarea name="note" maxlength="2000" rows="3">${esc(entry?.note || '')}</textarea>`)}`, async (form) => { await command('times.save', { ...(entry || emptyMeta()), recordId, resourceId: value(form, 'resourceId'), date: value(form, 'date'), hours: Number(value(form, 'hours')), note: value(form, 'note') }); toast('Time entry saved.'); if (done)
        await done();
    else
        await ctx.refresh(); }, { projectId, submit: 'Save time entry' });
}
export async function openDependencyEditor(ctx: UIContext, r: WorkRecord, done?: () => Promise<void>): Promise<void> {
    const selected = await pickRecords(ctx, [], { single: true, exclude: r.id, title: 'Choose a predecessor' });
    if (!selected?.length)
        return;
    const from = selected[0];
    const d = formDialog('Add a dependency', `<div class="hint-box">${icon('link')}<span><strong>${esc(r.title)}</strong> can start after <strong>${esc(from.title)}</strong> finishes.</span></div>${field('Additional lag (calendar days)', input('lag', 0, 'number', 'min="0" max="3650" step="1"'), 'With zero lag, the successor starts on its next working day after the predecessor finishes. Summary links expand to their leaf tasks.')}`, async (f) => { await command('dependencies.save', { ...emptyMeta(), from: from.id, to: r.id, lag: Number(value(f, 'lag')) }); toast('Dependency added.'); if (done)
        await done();
    else
        await ctx.refresh(); }, { submit: 'Add dependency' });
    d.el.dataset.projectId = from.baseId;
}
export function createBase(ctx: UIContext, kind = 'project'): void {
    if (!isWriter(ctx))
        return;
    const choices = [['project', 'folder', 'Project', 'Tasks, dependencies, timelines and delivery.'], ['product', 'box', 'Product', 'Ideas, customer evidence and prioritisation.'], ['portfolio', 'grid', 'Portfolio', 'Connect initiatives and track the whole picture.'], ['custom', 'layers', 'Custom base', 'Your own record types, fields and workflows.']];
    const d = formDialog('Create a base', `<div class="choice-grid">${choices.map(([id, ico, title, desc]) => `<label class="choice"><input type="radio" name="kind" value="${id}" ${id === kind ? 'checked' : ''}><div><strong>${icon(ico)} ${title}</strong><small>${desc}</small></div></label>`).join('')}</div>${field('Name', input('name', '', 'text', 'required maxlength="120" placeholder="e.g. Customer platform"'))}<div class="form-grid">${field('Key prefix', input('prefix', '', 'text', 'required pattern="[A-Z][A-Z0-9]{1,7}" maxlength="8" placeholder="PLAT"'), '2–8 uppercase letters or numbers, starting with a letter.')}${field('Parent base', `<select name="parentId">${option('', 'Top level')}${ctx.boot.bases.filter(activeBase).map(b => option(b.id, b.name)).join('')}</select>`)}</div><div class="hint-box">${icon('layers')}<span>Every view uses the same records. You can change the schema, workflow and views after creating the base.</span></div>`, async (f) => { const base = await command<Base>('bases.create', { kind: value(f, 'kind'), name: value(f, 'name'), prefix: value(f, 'prefix').toUpperCase(), parentId: value(f, 'parentId') }); await ctx.refresh(true); location.hash = 'base/' + base.id; toast('Base created with saved views.'); }, { submit: 'Create base' });
    const name = $<HTMLInputElement>('[name=name]', d.el), prefix = $<HTMLInputElement>('[name=prefix]', d.el);
    let auto = true;
    prefix.addEventListener('input', () => { auto = false; prefix.value = prefix.value.toUpperCase(); });
    name.addEventListener('input', () => { if (auto)
        prefix.value = name.value.replace(/[^a-z]/gi, '').slice(0, 4).toUpperCase(); });
    name.focus();
}
function editField(existing: Field | undefined, fields: Field[], done: (field: Field) => void): void {
    const f = existing ? clone(existing) : { id: '', name: '', type: 'text', required: false, options: [], formula: '', relationField: 'children', targetField: 'estimate', aggregate: 'sum' } as Field;
    const d = formDialog(existing ? 'Configure field' : 'Add a custom field', `<div class="form-grid">${field('Display name', input('name', f.name, 'text', 'required maxlength="80"'))}${field('Stable field ID', input('id', f.id, 'text', `required pattern="[a-z][a-z0-9_]{0,47}" maxlength="48" ${existing ? 'readonly' : ''}`), 'Used in formulas and API calls. Cannot be renamed safely once used.')}${field('Type', `<select name="type">${options(['text', 'number', 'date', 'select', 'multiselect', 'checkbox', 'url', 'relation', 'formula', 'rollup'], f.type)}</select>`)}<div class="field"><span>Validation</span>${checked('Required', 'required', f.required)}</div></div><div data-field-options>${field('Options · one per line', `<textarea name="options" rows="5">${esc((f.options || []).join('\n'))}</textarea>`)}</div><div data-field-formula>${field('Arithmetic formula', input('formula', f.formula, 'text', 'placeholder="round(reach * impact * confidence / max(1, estimate))"'), 'Use field IDs, estimate, progress, actual_hours; + − * / and min, max, abs, round, ceil, floor. No executable code.')}</div><div data-field-rollup class="form-grid">${field('Related records', `<select name="relationField">${option('children', 'Child items', f.relationField)}${fields.filter(v => v.type === 'relation').map(v => option(v.id, v.name, f.relationField)).join('')}</select>`)}${field('Aggregation', `<select name="aggregate">${options(['sum', 'count', 'avg', 'min', 'max'], f.aggregate)}</select>`)}${field('Target field ID', input('targetField', f.targetField, 'text', 'placeholder="estimate"'), 'A numeric field on the related items. Ignored for count.')}</div>`, async (form) => { const next: Field = { id: value(form, 'id'), name: value(form, 'name'), type: value(form, 'type') as Field['type'], required: bool(form, 'required'), options: value(form, 'options').split('\n').map(s => s.trim()).filter(Boolean), formula: value(form, 'formula'), relationField: value(form, 'relationField'), targetField: value(form, 'targetField'), aggregate: value(form, 'aggregate') }; if (fields.some(x => x.id === next.id && x.id !== existing?.id))
        throw new Error('This field ID is already used.'); done(next); }, { submit: existing ? 'Update field' : 'Add field' });
    const type = $<HTMLSelectElement>('[name=type]', d.el);
    const update = () => { $<HTMLElement>('[data-field-options]', d.el).hidden = !['select', 'multiselect'].includes(type.value); $<HTMLElement>('[data-field-formula]', d.el).hidden = type.value !== 'formula'; $<HTMLElement>('[data-field-rollup]', d.el).hidden = type.value !== 'rollup'; };
    type.addEventListener('change', update);
    update();
    if (!existing) {
        let auto = true;
        const id = $<HTMLInputElement>('[name=id]', d.el);
        id.addEventListener('input', () => auto = false);
        $('[name=name]', d.el).addEventListener('input', e => { if (auto)
            id.value = idFromName((e.target as HTMLInputElement).value); });
    }
}
function transitionEditor(statuses: Status[], current: Record<string, string[]>, done: (rules: Record<string, string[]>) => void): void {
    const unrestricted = Object.keys(current || {}).length === 0;
    const html = `${checked('Allow any status transition', 'unrestricted', unrestricted)}<p class="muted" style="font-size:11px;line-height:1.8">Disable unrestricted movement to choose each allowed destination. Moving within the same status is always allowed. These rules apply to the interface, bulk edits, automations and MCP.</p><div class="table-scroll" data-transition-matrix><table class="work-table"><thead><tr><th>From ↓ / To →</th>${statuses.map(s => `<th>${esc(s.name)}</th>`).join('')}</tr></thead><tbody>${statuses.map(from => `<tr><td>${esc(from.name)}</td>${statuses.map(to => `<td><input type="checkbox" name="transition:${from.id}" value="${to.id}" aria-label="${esc(from.name)} to ${esc(to.name)}" ${from.id === to.id || !current[from.id] || current[from.id]?.includes(to.id) ? 'checked' : ''} ${from.id === to.id ? 'disabled' : ''}></td>`).join('')}</tr>`).join('')}</tbody></table></div>`;
    const d = formDialog('Allowed workflow transitions', html, async (f) => { const next: Record<string, string[]> = {}; if (!bool(f, 'unrestricted'))
        for (const status of statuses)
            next[status.id] = values(f, 'transition:' + status.id); done(next); }, { wide: true, submit: 'Use these rules' });
    const update = () => { $<HTMLElement>('[data-transition-matrix]', d.el).hidden = $<HTMLInputElement>('[name=unrestricted]', d.el).checked; };
    $('[name=unrestricted]', d.el).addEventListener('change', update);
    update();
}
export function configureBase(ctx: UIContext, base: Base): void {
    if (!isWriter(ctx))
        return;
    let fields = clone(base.fields || []), statuses = clone(base.statuses), transitions = clone(base.transitions || {});
    const statusRows = () => statuses.map(s => `<div class="schema-status" data-status-id="${s.id}">${field('Name', input('status-name:' + s.id, s.name, 'text', 'required maxlength="60"'))}${field('ID', input('status-id:' + s.id, s.id, 'text', 'required pattern="[a-z][a-z0-9_]{0,47}" readonly'))}${field('Category', `<select name="status-category:${s.id}">${options(['todo', 'active', 'done'], s.category)}</select>`)}${field('WIP limit', input('status-wip:' + s.id, s.wip, 'number', 'min="0" max="100000" step="1"'))}${field('Colour', input('status-color:' + s.id, s.color, 'color'))}<button class="icon-btn remove-status" type="button" aria-label="Remove ${esc(s.name)} status" data-remove-status="${s.id}">${icon('trash')}</button></div>`).join('');
    const d = formDialog('Configure ' + base.name, `<div class="form-grid">${field('Base name', input('name', base.name, 'text', 'required maxlength="120"'))}${field('Key prefix', input('prefix', base.prefix, 'text', 'required pattern="[A-Z][A-Z0-9]{1,7}" maxlength="8" readonly'), 'Stable once created.')}${field('Type', `<select name="kind">${options(['portfolio', 'project', 'product', 'custom'], base.kind)}</select>`)}${field('Parent', `<select name="parentId">${option('', 'Top level', base.parentId)}${ctx.boot.bases.filter(b => b.id !== base.id && (activeBase(b) || b.id === base.parentId)).map(b => option(b.id, b.name, base.parentId)).join('')}</select>`)}</div>${field('Description', `<textarea name="description" maxlength="10000" rows="3">${esc(base.description)}</textarea>`)}<div class="form-grid three">${field('Budget', input('budget', base.budget, 'number', 'min="0" step="0.01"'))}${field('Workspace currency', input('currency', base.currency, 'text', `required pattern="[A-Z]{3}" maxlength="3" ${ctx.boot.bases.length > 1 ? 'readonly' : ''}`), 'Resource rates and all base budgets use this currency; no FX conversion.')}${field('Base colour', input('color', base.color, 'color'))}</div>${field('Item types', input('types', base.types.join(', '), 'text', 'required'), 'Comma-separated stable IDs, e.g. task, epic, bug, milestone, risk, release.')}<h3 class="section-title">Workflow ${button('Add status', 'schema-add-status', 'plus', 'small')}</h3><div class="schema-rows" data-schema-statuses>${statusRows()}</div><div class="button-group">${button('Configure allowed transitions', 'schema-transitions', 'branch', 'small')}<span class="muted" data-transition-summary style="font-size:10px">${Object.keys(transitions).length ? 'Restricted workflow' : 'Any transition allowed'}</span></div><p class="view-note">WIP limit 0 means no limit. Categories control whether work is not started, active, or complete.</p><h3 class="section-title">Custom fields ${button('Add field', 'schema-add-field', 'plus', 'small')}</h3><div class="schema-rows" data-schema-fields></div>${checked('Archive this base (records are retained)', 'archived', base.archived)}`, async (form) => {
        captureStatuses();
        const next = { ...base, name: value(form, 'name'), kind: value(form, 'kind'), prefix: value(form, 'prefix'), parentId: value(form, 'parentId'), description: value(form, 'description'), budget: base.fieldAccess && !base.fieldAccess.writable.includes('budget') ? base.budget : Number(value(form, 'budget')), currency: value(form, 'currency'), color: value(form, 'color'), types: comma(value(form, 'types')), statuses, fields, transitions, archived: bool(form, 'archived') };
        delete next.canPause;
        delete next.fieldAccess;
        await command('bases.save', next);
        await ctx.refresh(true);
        toast('Base configuration saved.');
    }, { wide: true, subtitle: 'Changes are validated against existing data before anything is saved.' });
    const form = $<HTMLFormElement>('form', d.el);
    applyFieldControls(form, base.fieldAccess ? {hidden:base.fieldAccess.hidden,writable:[...base.fieldAccess.writable,'name','kind','description','color','currency','prefix','types']} : undefined);
    const dirty = () => form.dispatchEvent(new Event('input', { bubbles: true }));
    const captureStatuses = () => { statuses = statuses.map(s => ({ ...s, name: value(form, 'status-name:' + s.id), category: value(form, 'status-category:' + s.id) as Status['category'], wip: Number(value(form, 'status-wip:' + s.id)), color: value(form, 'status-color:' + s.id) })); };
    const drawFields = () => { $('[data-schema-fields]', d.el).innerHTML = fields.map(f => `<div class="schema-field-row"><div><strong>${esc(f.name)}${f.required ? ' *' : ''}</strong><small>${esc(f.id)}${f.type === 'formula' ? ' · ' + esc(f.formula) : ''}</small></div><span>${esc(f.type)}</span><div class="button-group"><button class="icon-btn" type="button" aria-label="Configure ${esc(f.name)}" data-edit-field="${f.id}">${icon('edit')}</button><button class="icon-btn" type="button" aria-label="Remove ${esc(f.name)}" data-remove-field="${f.id}">${icon('trash')}</button></div></div>`).join('') || '<p class="muted">No custom fields. Add a field to capture the information your team needs.</p>'; };
    drawFields();
    d.el.addEventListener('click', async (e) => {
        const target = (e.target as Element).closest<HTMLElement>('button');
        if (!target)
            return;
        if (target.dataset.editField) {
            const f = fields.find(f => f.id === target.dataset.editField)!;
            editField(f, fields, next => { fields = fields.map(v => v.id === f.id ? next : v); drawFields(); dirty(); });
        }
        if (target.dataset.removeField && await confirmDialog('Remove this field?', 'The server will reject removal if existing records still contain values. Clear those values first.', 'Remove field')) {
            fields = fields.filter(f => f.id !== target.dataset.removeField);
            drawFields();
            dirty();
        }
        if (target.dataset.removeStatus) {
            captureStatuses();
            statuses = statuses.filter(s => s.id !== target.dataset.removeStatus);
            $('[data-schema-statuses]', d.el).innerHTML = statusRows();
            dirty();
        }
        switch (target.dataset.action) {
            case 'schema-add-field':
                editField(undefined, fields, f => { fields.push(f); drawFields(); dirty(); });
                break;
            case 'schema-add-status':
                captureStatuses();
                statuses.push({ id: 'status_' + Date.now().toString(36), name: 'New status', category: 'todo', color: '#527de8', wip: 0 });
                $('[data-schema-statuses]', d.el).innerHTML = statusRows();
                dirty();
                break;
            case 'schema-transitions':
                captureStatuses();
                transitionEditor(statuses, transitions, rules => { transitions = rules; $('[data-transition-summary]', d.el).textContent = Object.keys(rules).length ? 'Restricted workflow' : 'Any transition allowed'; dirty(); });
                break;
        }
    });
}
const viewDescriptions: Record<string, string> = { table: 'Spreadsheet-like precision and inline status editing.', board: 'Move work through a workflow, with visible WIP limits.', list: 'A compact, grouped overview of your work.', gantt: 'Planned dates, summaries and milestones on a shared time axis.', timeline: 'A higher-level schedule for initiatives and releases.', calendar: 'Due dates in a month grid or mobile agenda.', workload: 'Resource availability, planned effort and capacity conflicts.', dashboard: 'Delivery, effort, costs and attention queues.', roadmap: 'Product horizons using the “horizon” select field.' };
export function configureView(ctx: UIContext, view: SavedView | undefined, done?: (v: SavedView) => void): void {
    const base = ctx.boot.bases.find(b => b.id === (view?.baseId || ctx.baseId));
    if (!base || !isWriter(ctx))
        return;
    const names = columnNames(base), v: SavedView = view ? clone(view) : { ...emptyMeta(), baseId: base.id, name: 'New view', type: 'table', columns: ['key', 'title', 'status', 'priority', 'assignees', 'estimate', 'due', 'completion'], filters: [], groupBy: '', sortBy: 'position', sortDir: 'asc', density: 'comfortable', includeChildren: base.kind === 'portfolio', showArchived: false, locked: false };
    const ordered = [...v.columns.filter(c => names[c]), ...Object.keys(names).filter(c => !v.columns.includes(c))];
    const d = formDialog(view ? 'Configure view' : 'Create a view', `<div class="form-grid">${field('View name', input('name', v.name, 'text', 'required maxlength="120"'))}${field('Perspective', `<select name="type">${Object.keys(viewDescriptions).map(t => option(t, t.charAt(0).toUpperCase() + t.slice(1), v.type)).join('')}</select>`)}</div><p class="hint-box" data-view-hint>${esc(viewDescriptions[v.type])}</p><div class="form-grid">${field('Group by', `<select name="groupBy">${option('', 'No grouping', v.groupBy)}${Object.entries(names).filter(([id]) => id !== 'title' && id !== 'key').map(([id, name]) => option(id, name, v.groupBy)).join('')}</select>`)}${field('Sort by', `<select name="sortBy">${option('position', 'Manual order', v.sortBy)}${Object.entries(names).map(([id, name]) => option(id, name, v.sortBy)).join('')}</select>`)}${field('Sort direction', `<select name="sortDir">${option('asc', 'Ascending', v.sortDir)}${option('desc', 'Descending', v.sortDir)}</select>`)}${field('Row density', `<select name="density">${options(['comfortable', 'compact'], v.density)}</select>`)}</div><div class="check-grid">${checked('Include child bases', 'includeChildren', v.includeChildren)}${checked('Show archived records only', 'showArchived', v.showArchived)}${isAdmin(ctx) ? checked('Lock view configuration', 'locked', v.locked) : ''}</div><h3 class="section-title">Columns & order</h3><div class="column-editor" data-column-editor>${ordered.map(c => `<div class="column-choice"><label class="check-row"><input type="checkbox" name="columns" value="${esc(c)}" ${v.columns.includes(c) || c === 'title' ? 'checked' : ''} ${c === 'title' ? 'disabled' : ''}><span>${esc(names[c])}</span></label><div><button type="button" class="icon-btn" aria-label="Move ${esc(names[c])} up" data-column-up>${icon('back')}</button><button type="button" class="icon-btn" aria-label="Move ${esc(names[c])} down" data-column-down>${icon('arrow')}</button></div></div>`).join('')}</div><p class="view-note">Table and list use grouping. Board uses workflow status. Roadmap uses the horizon field. Filters apply to every perspective.</p>`, async (f) => {
        const columns = [...d.el.querySelectorAll<HTMLInputElement>('input[name=columns]')].filter(i => i.checked).map(i => i.value);
        const saved = await command<SavedView>('views.save', { ...v, name: value(f, 'name'), type: value(f, 'type'), groupBy: value(f, 'groupBy'), sortBy: value(f, 'sortBy'), sortDir: value(f, 'sortDir'), density: value(f, 'density'), columns, includeChildren: bool(f, 'includeChildren'), showArchived: bool(f, 'showArchived'), locked: isAdmin(ctx) ? bool(f, 'locked') : v.locked });
        await ctx.refresh(true);
        done?.(saved);
        toast('View saved.');
    }, { wide: true, projectId: base.id, submit: view ? 'Save view' : 'Create view' });
    $('[name=type]', d.el).addEventListener('change', e => { $('[data-view-hint]', d.el).textContent = viewDescriptions[(e.target as HTMLSelectElement).value]; });
    d.el.addEventListener('click', e => { const target = (e.target as Element).closest<HTMLElement>('[data-column-up],[data-column-down]'); if (!target)
        return; const row = target.closest<HTMLElement>('.column-choice')!; if (target.hasAttribute('data-column-up') && row.previousElementSibling)
        row.parentNode!.insertBefore(row, row.previousElementSibling);
    else if (target.hasAttribute('data-column-down') && row.nextElementSibling)
        row.parentNode!.insertBefore(row.nextElementSibling, row); $<HTMLFormElement>('form', d.el).dispatchEvent(new Event('input', { bubbles: true })); });
}
export function filterEditor(ctx: UIContext, current: Filter[], done: (filters: Filter[]) => void): void {
    const base = ctx.boot.bases.find(b => b.id === ctx.baseId), names = { ...columnNames(base), overdue: 'Overdue', blocked: 'Blocked', parentId: 'Parent ID' };
    let filters = clone(current);
    let seq = filters.length;
    let items = filters.map((f, i) => ({ key: String(i), ...f }));
    const ops: Record<string, string> = { eq: 'is', ne: 'is not', contains: 'contains', in: 'is one of', gt: 'greater than', gte: 'at least', lt: 'less than', lte: 'at most', empty: 'is empty', not_empty: 'is not empty' };
    const rows = () => items.map(f => `<div class="filter-editor-row" data-filter-row="${f.key}"><select name="filter-field:${f.key}" aria-label="Filter field">${Object.entries(names).map(([id, name]) => option(id, name, f.field)).join('')}</select><select name="filter-op:${f.key}" aria-label="Filter operator">${Object.entries(ops).map(([id, name]) => option(id, name, f.op)).join('')}</select><input name="filter-value:${f.key}" aria-label="Filter value" value="${esc(Array.isArray(f.value) ? f.value.join(', ') : f.value ?? '')}" placeholder="Value or comma-separated values"><button class="icon-btn" type="button" data-remove-filter="${f.key}" aria-label="Remove filter">${icon('x')}</button></div>`).join('');
    const d = formDialog('Filter this view', `<p class="muted" style="font-size:12px">Show items that match <strong>all</strong> conditions. Numeric fields compare numbers; dates use YYYY-MM-DD. Status and type values use their stable IDs.</p>${base ? `<p class="view-note">Status IDs: ${base.statuses.map(s => `${esc(s.name)} = <code>${esc(s.id)}</code>`).join(' · ')}</p>` : ''}<div class="filter-editor" data-filters>${rows()}</div>${button('Add condition', 'filter-add', 'plus', 'small')}<div class="hint-box">${icon('filter')}<span>Filters affect the current view only. Use Save view in the toolbar to keep your changes for everyone.</span></div>`, async (f) => { capture(f); filters = items.map(({ field, op, value }) => ({ field, op, value })); done(filters); }, { wide: true, projectId: base?.id, submit: 'Apply filters' });
    const form = $<HTMLFormElement>('form', d.el);
    const capture = (form: HTMLFormElement) => { items = items.map(f => { const field = value(form, 'filter-field:' + f.key), op = value(form, 'filter-op:' + f.key), text = value(form, 'filter-value:' + f.key); const custom = base?.fields.find(f => 'fields.' + f.id === field); const numeric = ['estimate', 'actualHours', 'completion', 'cost', 'forecastCost'].includes(field) || custom?.type === 'number' || custom?.type === 'formula' || custom?.type === 'rollup'; let val: unknown = text; if (['blocked', 'overdue'].includes(field) || custom?.type === 'checkbox')
        val = text.toLowerCase() === 'true';
    else if (numeric && text !== '')
        val = Number(text); if (op === 'in')
        val = comma(text); return { key: f.key, field, op, value: val }; }); };
    d.el.addEventListener('click', e => { const target = (e.target as Element).closest<HTMLElement>('button'); if (!target)
        return; if (target.dataset.action === 'filter-add') {
        capture(form);
        items.push({ key: String(++seq), field: 'status', op: 'eq', value: '' });
        $('[data-filters]', d.el).innerHTML = rows();
    } if (target.dataset.removeFilter) {
        capture(form);
        items = items.filter(f => f.key !== target.dataset.removeFilter);
        $('[data-filters]', d.el).innerHTML = rows();
    } form.dispatchEvent(new Event('input', { bubbles: true })); });
}
export function resourceEditor(ctx: UIContext, existing?: Resource): void {
    if (!isAdmin(ctx)) {
        if (existing)
            dialog(existing.name, `<div class="computed-fields"><div class="computed-stat"><span>Capacity / working day</span><strong>${hours(existing.hoursPerDay)}</strong></div><div class="computed-stat"><span>Hourly rate</span><strong>${money(existing.rate, ctx.boot.bases[0]?.currency)}</strong></div></div><p class="muted">Only administrators can change availability and resource costs.</p>`);
        return;
    }
    const r: Resource = existing ? clone(existing) : { ...emptyMeta(), name: '', role: '', kind: 'person', userId: '', color: '#26735b', hoursPerDay: 8, weekdays: [1, 2, 3, 4, 5], rate: 0, skills: [], leave: [], archived: false };
    let leaves = clone(r.leave || []).map((l, i) => ({ ...l, key: String(i) })), seq = leaves.length;
    const leaveRows = () => leaves.map(l => `<div class="leave-row" data-leave="${l.key}">${field('From', input('leave-start:' + l.key, l.start, 'date', 'required'))}${field('Through', input('leave-end:' + l.key, l.end, 'date', 'required'))}${field('Reason', input('leave-note:' + l.key, l.note, 'text', 'maxlength="200"'))}<button class="icon-btn" type="button" data-leave-remove="${l.key}" aria-label="Remove time off">${icon('trash')}</button></div>`).join('');
    const d = formDialog(existing ? 'Edit resource' : 'Add resource', `<div class="form-grid">${field('Name', input('name', r.name, 'text', 'required maxlength="120"'))}${field('Role / specialism', input('role', r.role, 'text', 'maxlength="120"'))}${field('Resource type', `<select name="kind">${options(['person', 'agent', 'equipment'], r.kind)}</select>`)}${field('Linked user', `<select name="userId">${option('', 'No linked user', r.userId)}${ctx.boot.users.filter(u => !u.disabled).map(u => option(u.id, u.name, r.userId)).join('')}</select>`)}${field('Daily available hours', input('hoursPerDay', r.hoursPerDay, 'number', 'required min="0" max="24" step="0.25"'), 'Use realistic productive time, not necessarily office hours.')}${field(`Hourly cost (${ctx.boot.bases[0]?.currency || 'CHF'})`, input('rate', r.rate, 'number', 'required min="0" step="0.01"'), 'Historical time costs are displayed using the current resource rate.')}${field('Colour', input('color', r.color, 'color'))}${field('Skills', input('skills', r.skills?.join(', ') || '', 'text', 'placeholder="Go, Design, Security"'), 'Skills are descriptive; assignments are explicit, not automatically skill-matched.')}</div><div class="field"><span>Working days</span><div class="weekday-picker">${['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'].map((name, day) => ({ name, day })).sort((a, b) => (a.day + 6) % 7 - (b.day + 6) % 7).map(({ name, day }) => `<label><input type="checkbox" name="weekdays" value="${day}" ${r.weekdays.includes(day) ? 'checked' : ''}>${name.slice(0, 3)}</label>`).join('')}</div></div><h3 class="section-title">Time off ${button('Add time off', 'leave-add', 'plus', 'small')}</h3><div class="schema-rows" data-leaves>${leaveRows()}</div>${checked('Archive resource', 'archived', r.archived)}`, async (f) => { capture(); await command('resources.save', { ...r, name: value(f, 'name'), role: value(f, 'role'), kind: value(f, 'kind'), userId: value(f, 'userId'), color: value(f, 'color'), hoursPerDay: Number(value(f, 'hoursPerDay')), rate: r.fieldAccess && !r.fieldAccess.writable.includes('rate') ? r.rate : Number(value(f, 'rate')), weekdays: values(f, 'weekdays').map(Number), skills: comma(value(f, 'skills')), leave: leaves.map(({ start, end, note }) => ({ start, end, note })), archived: bool(f, 'archived') }); await ctx.refresh(true); toast('Resource calendar saved.'); }, { wide: true });
    const f = $<HTMLFormElement>('form', d.el);
    const capture = () => { leaves = leaves.map(l => ({ ...l, start: value(f, 'leave-start:' + l.key), end: value(f, 'leave-end:' + l.key), note: value(f, 'leave-note:' + l.key) })); };
    applyFieldControls($<HTMLFormElement>('form',d.el), r.fieldAccess ? {hidden:r.fieldAccess.hidden,writable:[...r.fieldAccess.writable,'name','role','kind','userId','color','hoursPerDay','weekdays','skills','archived']} : undefined);
    d.el.addEventListener('click', e => { const t = (e.target as Element).closest<HTMLElement>('button'); if (!t)
        return; if (t.dataset.action === 'leave-add') {
        capture();
        leaves.push({ key: String(++seq), start: ctx.boot.today, end: ctx.boot.today, note: '' });
        $('[data-leaves]', d.el).innerHTML = leaveRows();
        f.dispatchEvent(new Event('input', { bubbles: true }));
    } if (t.dataset.leaveRemove) {
        capture();
        leaves = leaves.filter(l => l.key !== t.dataset.leaveRemove);
        $('[data-leaves]', d.el).innerHTML = leaveRows();
        f.dispatchEvent(new Event('input', { bubbles: true }));
    } });
}
export async function scheduleEditor(ctx: UIContext): Promise<void> {
    if (!isWriter(ctx))
        return;
    const d = dialog('Plan a resource-aware schedule', `<div class="hint-box">${icon('gantt')}<span>This plans the <strong>whole workspace</strong> so shared resources cannot be double-booked between projects. Existing planned dates can move; “Do not start before” constraints and deadlines are retained.</span></div><div class="button-group" style="margin:18px 0;align-items:end">${field('Start planning from', input('scheduleStart', ctx.boot.today, 'date', 'required'))}<button type="button" class="btn primary" data-plan-preview>${icon('play')}Preview schedule</button></div><div data-plan-result></div>`, { wide: true, footer: '<button type="button" class="btn" data-plan-close>Close</button><button type="button" class="btn primary" data-plan-apply disabled>Apply workspace schedule</button>' });
    let plan: Schedule | undefined;
    const start = $<HTMLInputElement>('[name=scheduleStart]', d.el), preview = $<HTMLButtonElement>('[data-plan-preview]', d.el), apply = $<HTMLButtonElement>('[data-plan-apply]', d.el);
    start.addEventListener('input', () => { plan = undefined; apply.disabled = true; });
    $('[data-plan-close]', d.el).addEventListener('click', d.close);
    preview.addEventListener('click', async () => { if (!start.reportValidity())
        return; preview.disabled = true; apply.disabled = true; $('[data-plan-result]', d.el).innerHTML = '<div class="loading-state">Calculating working calendars, effort and dependencies…</div>'; try {
        const [result, records] = await Promise.all([command<Schedule>('schedule.preview', { start: start.value }), command<QueryResult>('records.list', { limit: 2000 })]);
        plan = result;
        const known = new Map(records.records.map(r => [r.id, r]));
        const entries = Object.values(plan.entries).sort((a, b) => a.start.localeCompare(b.start));
        $('[data-plan-result]', d.el).innerHTML = `<div class="schedule-summary"><div><span>Forecast finish</span><strong>${esc(dateLabel(plan.finish))}</strong></div><div><span>Scheduled items</span><strong>${entries.length}</strong></div><div><span>Unscheduled</span><strong>${plan.unscheduled.length}</strong></div><div><span>Allocation days</span><strong>${plan.allocations.length}</strong></div></div>${plan.unscheduled.length ? `<div class="hint-box warning">${icon('alert')}<span>${plan.unscheduled.length} items need an assignee or a positive estimate before the complete schedule can be applied. No partial schedule will be saved.</span></div>` : ''}${plan.warnings.length ? `<details class="details-block" open><summary>${plan.warnings.length} planning notes</summary><ul class="warnings-list">${plan.warnings.map(w => `<li>${esc(w)}</li>`).join('')}</ul></details>` : ''}<div class="table-scroll" style="margin-top:15px;max-height:320px"><table class="schedule-table"><thead><tr><th>Work item</th><th>Start</th><th>Finish</th><th>Change</th></tr></thead><tbody>${entries.map(e => { const r = known.get(e.id); const delta = r?.due && e.due ? dayDiff(r.due, e.due) : 0; return `<tr><td><strong>${esc(r?.key || e.id)}</strong><br><span class="muted">${esc(r?.title || '')}</span></td><td>${esc(dateLabel(e.start))}</td><td>${esc(dateLabel(e.due))}</td><td class="${delta > 0 ? 'text-danger' : 'muted'}">${delta ? `${delta > 0 ? '+' : ''}${delta} days` : '—'}</td></tr>`; }).join('')}</tbody></table></div><details class="details-block" style="margin-top:14px"><summary>Exact daily allocations (${plan.allocations.length})</summary><div class="table-scroll" style="max-height:260px"><table class="schedule-table"><thead><tr><th>Day</th><th>Resource</th><th>Item</th><th>Hours</th></tr></thead><tbody>${plan.allocations.slice(0, 2000).map(a => `<tr><td>${esc(dateLabel(a.date))}</td><td>${esc(ctx.boot.resources.find(r => r.id === a.resourceId)?.name || a.resourceId)}</td><td>${esc(known.get(a.recordId)?.key || a.recordId)}</td><td>${hours(a.hours)}</td></tr>`).join('')}</tbody></table></div>${plan.allocations.length > 2000 ? '<p class="view-note">The first 2,000 allocations are shown here; the API returns the complete plan.</p>' : ''}</details><p class="view-note">${esc(plan.algorithm)}. Equal effort shares per assignee; serial resource leveling, not an optimal or critical-path solver. Applying checks that no workspace data changed since this preview.</p>`;
        apply.disabled = plan.unscheduled.length > 0 || !entries.length;
    }
    catch (e) {
        plan = undefined;
        $('[data-plan-result]', d.el).innerHTML = `<div class="form-error">${esc(errorMessage(e))}</div>`;
    }
    finally {
        preview.disabled = false;
    } });
    apply.addEventListener('click', async () => { if (!plan)
        return; if (!await confirmDialog('Apply this workspace schedule?', 'All scheduled start and finish dates across every base will be updated. Save a baseline first to preserve the previous plan.', 'Apply schedule'))
        return; apply.disabled = true; try {
        await command('schedule.commit', { start: plan.start, revision: plan.revision });
        toast('Resource-aware schedule applied.');
        d.close();
        await ctx.refresh(true);
    }
    catch (e) {
        toast(errorMessage(e), 'error');
        plan = undefined;
        apply.disabled = true;
    } });
}
export async function baselineEditor(ctx: UIContext): Promise<void> {
    const baselines = await command<Baseline[]>('baselines.list', { baseId: ctx.baseId });
    const d = dialog('Schedule baselines', `<div class="hint-box">${icon('history')}<span>Save named snapshots of dates and estimates, then compare them with the current plan. A baseline never changes your live records.</span></div><div class="button-group" style="margin:17px 0">${isWriter(ctx) ? button('Save current plan', 'baseline-create', 'plus', 'primary') : ''}<select aria-label="Choose baseline" data-baseline-select style="max-width:310px">${option('', 'Select a baseline')}${baselines.map(b => option(b.id, b.name + ' · ' + dateLabel(b.createdAt))).join('')}</select></div><div data-baseline-result></div>`, { wide: true });
    const compare = async (id: string) => { const b = baselines.find(b => b.id === id); if (!b) {
        $('[data-baseline-result]', d.el).innerHTML = '';
        return;
    } const q = await command<QueryResult>('records.list', { baseId: ctx.baseId, limit: 2000, includeChildren: false }); $('[data-baseline-result]', d.el).innerHTML = `<div class="table-scroll"><table class="schedule-table"><thead><tr><th>Work item</th><th>Baseline finish</th><th>Current finish</th><th>Variance</th><th>Effort change</th></tr></thead><tbody>${q.records.map(r => { const old = b.records[r.id], delta = old?.due && r.due ? dayDiff(old.due, r.due) : 0; return `<tr><td>${esc(r.key)} · ${esc(r.title)}</td><td>${old?.due ? esc(dateLabel(old.due)) : 'Not in baseline'}</td><td>${esc(dateLabel(r.due))}</td><td class="${delta > 0 ? 'text-danger' : ''}">${old ? `${delta > 0 ? '+' : ''}${delta}d` : 'New'}</td><td>${old ? hours(r.estimate === null ? null : r.estimate - old.hours) : '—'}</td></tr>`; }).join('')}</tbody></table></div><p class="view-note">Comparison includes this base’s active records, up to 2,000 rows. Removed or archived records are retained in the baseline through the API.</p>`; };
    $('[data-baseline-select]', d.el).addEventListener('change', e => { void compare((e.target as HTMLSelectElement).value).catch(e => toast(errorMessage(e), 'error')); });
    d.el.querySelector('[data-action=baseline-create]')?.addEventListener('click', () => { formDialog('Save a baseline', field('Name', input('name', 'Plan · ' + dateLabel(ctx.boot.today), 'text', 'required maxlength="120"')), async (f) => { const b = await command<Baseline>('baselines.create', { name: value(f, 'name'), baseId: ctx.baseId }); baselines.push(b); $<HTMLSelectElement>('[data-baseline-select]', d.el).insertAdjacentHTML('beforeend', option(b.id, b.name)); $<HTMLSelectElement>('[data-baseline-select]', d.el).value = b.id; await compare(b.id); toast('Baseline saved.'); }, { submit: 'Save baseline' }); });
}
export { baseSelect, peopleChecks, checked, comma, bool, idFromName, metaDefaults, clone };
