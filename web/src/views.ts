import { can, recordCan } from './types.js';
import { hiddenField, writableField } from './field-access.js';
import type { UIContext, ComputedRecord, QueryResult, SavedView, Base, Resource } from './types.js';
import { esc, icon, button, statusPill, avatars, hours, num, money, dateLabel, localDate, dateISO, addDays, dayDiff, monday, progress, empty, avatar, percent, sumKnown } from './ui.js';
export interface ViewOptions {
    month: string;
    selected: Set<string>;
    collapsed: Set<string>;
}
export const standardColumns: Record<string, string> = { key: 'Key', title: 'Work item', kind: 'Type', status: 'Status', priority: 'Priority', assignees: 'Owner', estimate: 'Estimate', actualHours: 'Logged', due: 'Due date', start: 'Start', deadline: 'Deadline', completion: 'Progress', cost: 'Actual cost', forecastCost: 'Forecast cost', tags: 'Tags', baseId: 'Base', blocked: 'Dependencies' };
export function columnNames(base: Base | undefined): Record<string, string> { return { ...standardColumns, ...Object.fromEntries((base?.fields || []).map(f => ['fields.' + f.id, f.name])) }; }
export function rawValue(r: ComputedRecord, key: string): unknown { if (key === 'estimate')
    return r.rollupEstimate; if (key.startsWith('fields.')) {
    const id = key.slice(7);
    return r.computed?.[id] ?? r.fields?.[id];
} return (r as unknown as Record<string, unknown>)[key]; }
export function displayValue(r: ComputedRecord, key: string, ctx: UIContext): string {
    if (hiddenField(r.fieldAccess,key)) return `<span class="field-restricted">${icon("lock")}Restricted</span>`;
    const b = ctx.boot.bases.find(b => b.id === r.baseId);
    const val = rawValue(r, key);
    if (key === 'status')
        return statusPill(b?.statuses.find(s => s.id === r.status));
    if (key === 'assignees')
        return avatars(r.assignees, ctx.boot.resources);
    if (key === 'priority')
        return `<span class="priority ${esc(r.priority)}">${icon(r.priority === 'urgent' ? 'alert' : 'flag')}${esc(r.priority)}</span>`;
    if (key === 'estimate' || key === 'actualHours')
        return `<span class="numeric">${hours(Number(val))}</span>${r.childCount > 0 && key === 'estimate' ? '<span class="sum-mark" title="Sum of child estimates">Σ</span>' : ''}`;
    if (key === 'cost' || key === 'forecastCost')
        return `<span class="numeric">${money(Number(val), b?.currency)}</span>`;
    if (['start', 'due', 'deadline'].includes(key))
        return `<span class="${key === 'due' && r.overdue ? 'text-danger' : ''}">${val ? esc(dateLabel(String(val))) : '<span class="muted">—</span>'}</span>`;
    if (key === 'completion')
        return `<span class="progress-cell">${progress(r.completion)}<span>${percent(r.completion)}</span></span>`;
    if (key === 'baseId')
        return `<span class="base-tag"><i style="background:${esc(b?.color)}"></i>${esc(b?.name || '')}</span>`;
    if (key === 'blocked')
        return r.blocked ? `<span class="warning-text">${icon('link')}Blocked</span>` : '<span class="muted">Clear</span>';
    if (key === 'kind')
        return `<span class="kind-label">${icon(r.kind === 'milestone' ? 'flag' : r.kind === 'bug' ? 'alert' : r.childCount ? 'folder' : 'circle')}${esc(r.kind)}</span>`;
    if (key === 'tags')
        return (r.tags || []).map(t => `<span class="tag">${esc(t)}</span>`).join(' ');
    if (key === 'key')
        return `<span class="record-key">${esc(r.key)}</span>`;
    if (Array.isArray(val))
        return val.map(v => { const rel = ctx.records.find(x => x.id === v); return `<span class="tag">${esc(rel?.key || v)}</span>`; }).join(' ');
    if (typeof val === 'boolean')
        return val ? icon('check') : '<span class="muted">—</span>';
    if (typeof val === 'number')
        return `<span class="numeric">${num(val)}</span>`;
    return val === undefined || val === null || val === '' ? '<span class="muted">—</span>' : esc(val);
}
function titleCell(r: ComputedRecord, opts: ViewOptions): string { return `<div class="title-cell" style="--depth:${Math.min(r.depth, 5)}">${r.childCount ? `<button class="tree-toggle" aria-label="${opts.collapsed.has(r.id) ? 'Expand' : 'Collapse'} ${esc(r.title || "Restricted item")}" aria-expanded="${!opts.collapsed.has(r.id)}" data-collapse="${r.id}">${icon(opts.collapsed.has(r.id) ? 'chevron' : 'down')}</button>` : `<span class="item-symbol ${r.completion === 100 ? 'done' : ''}">${icon(r.kind === 'milestone' ? 'flag' : r.kind === 'bug' ? 'alert' : r.completion === 100 ? 'checkCircle' : 'circle')}</span>`}<button class="record-link" data-record="${r.id}">${esc(r.title || "Restricted item")}</button>${r.blocked ? `<span class="blocked-mark" title="Waiting for a predecessor">${icon('link')}</span>` : ''}${r.fieldErrors?.length ? `<span class="text-danger" title="${esc(r.fieldErrors.join('; '))}">${icon('alert')}</span>` : ''}</div>`; }
function table(ctx: UIContext, q: QueryResult, view: SavedView, opts: ViewOptions): string {
    const base = ctx.boot.bases.find(b => b.id === ctx.baseId);
    const labels = columnNames(base);
    const cols = (view.columns?.length ? view.columns : ['key', 'title', 'status', 'priority', 'assignees', 'estimate', 'due', 'completion']).filter(c => c !== 'title' && labels[c]);
    cols.splice(cols[0] === 'key' ? 1 : 0, 0, 'title');
    const byId = new Map(q.records.map(r => [r.id, r]));
    const shown = q.records.filter(r => { let p = r.parentId; const seen = new Set<string>(); while (p && !seen.has(p)) {
        if (opts.collapsed.has(p))
            return false;
        seen.add(p);
        p = byId.get(p)?.parentId || '';
    } return true; });
    const groups = groupRecords(shown, view.groupBy, ctx);
    const groupRows = groups.map(([name, records]) => `${view.groupBy ? `<tr class="group-row"><td colspan="${cols.length + 1}"><strong>${esc(name)}</strong><span>${records.length}</span></td></tr>` : ''}${records.map(r => `<tr class="${r.childCount ? 'summary-row ' : ''}${opts.selected.has(r.id) ? 'selected' : ''}" data-row="${r.id}"><td class="select-col"><input type="checkbox" aria-label="Select ${esc(r.title || "Restricted item")}" data-select="${r.id}" ${opts.selected.has(r.id) ? 'checked' : ''}></td>${cols.map(c => `<td class="col-${c.replaceAll('.', '-')}">${c === 'title' ? titleCell(r, opts) : c === 'status' && recordCan(ctx, r, 'records.write') && writableField(r.fieldAccess,'status') ? `<select class="inline-status" aria-label="Status for ${esc(r.title || "Restricted item")}" data-inline-status="${r.id}" style="--status:${esc(ctx.boot.bases.find(b => b.id === r.baseId)?.statuses.find(s => s.id === r.status)?.color)}">${ctx.boot.bases.find(b => b.id === r.baseId)?.statuses.map(s => `<option value="${s.id}" ${s.id === r.status ? 'selected' : ''}>${esc(s.name)}</option>`).join('')}</select>` : displayValue(r, c, ctx)}</td>`).join('')}</tr>`).join('')}`).join('');
    return `<div class="table-scroll"><table class="work-table ${view.density === 'compact' ? 'compact' : ''}"><thead><tr><th class="select-col"><input type="checkbox" aria-label="Select visible work items" data-select-all ${shown.length > 0 && shown.every(r => opts.selected.has(r.id)) ? 'checked' : ''}></th>${cols.map(c => `<th class="col-${c.replaceAll('.', '-')}"><button data-sort="${esc(c)}">${esc(labels[c] || c)}${view.sortBy === c ? icon('sort') : ''}</button></th>`).join('')}</tr></thead><tbody>${groupRows || `<tr><td colspan="${cols.length + 1}">${empty('No matching work', 'Adjust your filters or create a work item.')}</td></tr>`}</tbody></table></div>`;
}
export function groupRecords(records: ComputedRecord[], key: string, ctx: UIContext): [
    string,
    ComputedRecord[]
][] { if (!key)
    return [['', records]]; const groups = new Map<string, ComputedRecord[]>(); for (const r of records) {
    let val = rawValue(r, key);
    if (key === 'status')
        val = ctx.boot.bases.find(b => b.id === r.baseId)?.statuses.find(s => s.id === r.status)?.name || r.status;
    if (key === 'baseId')
        val = ctx.boot.bases.find(b => b.id === r.baseId)?.name;
    if (key === 'assignees')
        val = (r.assignees || []).map(id => ctx.boot.resources.find(p => p.id === id)?.name).join(', ');
    const k = hiddenField(r.fieldAccess,key) ? 'Restricted' : Array.isArray(val) ? val.join(', ') : String(val || 'Unspecified');
    if (!groups.has(k))
        groups.set(k, []);
    groups.get(k)!.push(r);
} return [...groups]; }
function card(r: ComputedRecord, ctx: UIContext, draggable = true): string { const base = ctx.boot.bases.find(b => b.id === r.baseId); return `<article class="work-card" ${draggable && recordCan(ctx, r, 'records.write') ? 'draggable="true"' : ''} data-drag-record="${r.id}"><div class="card-top"><span class="record-key">${esc(r.key)}</span><span class="priority ${r.priority}" title="${r.priority} priority">${icon('flag')}</span></div><button class="record-link card-title" data-record="${r.id}">${esc(r.title || "Restricted item")}</button>${r.childCount ? `<div class="card-progress">${progress(r.completion)}<span>${r.childCount} children</span></div>` : ''}${r.fields?.area ? `<span class="tag">${esc(r.fields.area)}</span>` : ''}<div class="card-bottom">${avatars(r.assignees, ctx.boot.resources)}<div>${r.blocked ? `<span class="warning-text" title="Blocked by a predecessor">${icon('link')}</span>` : ''}<span class="muted">${hours(r.rollupEstimate)}</span>${r.due ? `<span class="card-date ${r.overdue ? 'text-danger' : ''}">${icon('calendar')}${esc(dateLabel(r.due))}</span>` : ''}</div></div><label class="card-status sr-touch"><span class="sr-only">Status for ${esc(r.title || "Restricted item")}</span><select data-inline-status="${r.id}" ${!recordCan(ctx, r, 'records.write') ? 'disabled' : ''}>${base?.statuses.map(s => `<option value="${s.id}" ${s.id === r.status ? 'selected' : ''}>${esc(s.name)}</option>`).join('')}</select></label></article>`; }
function board(ctx: UIContext, q: QueryResult, roadmap = false): string { const base = ctx.boot.bases.find(b => b.id === ctx.baseId); if (!base)
    return empty('Choose a base', 'Boards use the workflow of one base.'); const horizon = base.fields.find(f => f.id === 'horizon' && f.type === 'select'); if (roadmap && !horizon)
    return empty('Set up your roadmap', 'Add a select field with ID “horizon” and options Now, Next, Later in Configure base.'); const columns = roadmap ? [{ id: '', name: 'Unspecified', color: '#8a9691', wip: 0 }, ...(horizon!.options || []).map((name, i) => ({ id: name, name, color: ['#26735b', '#3f73ac', '#8a69a8'][i % 3], wip: 0 }))] : base.statuses; const records = q.records.filter(r => r.baseId === base.id); return `<div class="board-scroll"><div class="kanban-board">${columns.map(s => { const rs = records.filter(r => roadmap ? String(r.fields.horizon || '') === s.id : r.status === s.id); return `<section class="board-column" data-drop-status="${esc(s.id)}" data-drop-field="${roadmap ? 'fields.horizon' : 'status'}"><header><div><i class="status-dot" style="background:${s.color}"></i><h3>${esc(s.name)}</h3><span class="count">${rs.length}${s.wip ? ` / ${s.wip}` : ''}</span></div>${can(ctx, 'records.write', base.id) ? `<button class="icon-btn" aria-label="Add item to ${esc(s.name)}" data-new-status="${esc(s.id)}" data-new-field="${roadmap ? 'horizon' : 'status'}">${icon('plus')}</button>` : ''}</header><div class="board-cards">${rs.map(r => card(r, ctx)).join('') || '<p class="column-empty">No items here</p>'}</div><footer>${hours(sumKnown(rs.filter(r => !r.childCount).map(r=>r.estimate)))} planned</footer></section>`; }).join('')}</div></div>${q.records.some(r => r.baseId !== base.id) ? '<p class="view-note">The board shows this base’s workflow. Use Table, Timeline or Dashboard for cross-base work.</p>' : ''}`; }
function list(ctx: UIContext, q: QueryResult, view: SavedView, opts: ViewOptions): string { return `<div class="list-view">${groupRecords(q.records, view.groupBy || 'status', ctx).map(([name, rows]) => `<section><h3 class="list-group">${esc(name)}<span>${rows.length}</span></h3>${rows.map(r => `<div class="list-row"><div class="list-main">${titleCell(r, opts)}<span class="record-key">${esc(r.key)} · ${esc(r.kind)}</span></div><div class="list-meta">${displayValue(r, 'status', ctx)}${avatars(r.assignees, ctx.boot.resources)}<span>${hours(r.rollupEstimate)}</span><span class="${r.overdue ? 'text-danger' : ''}">${esc(dateLabel(r.due))}</span></div></div>`).join('')}</section>`).join('') || empty('No matching work', 'Change your filters or add a work item.')}</div>`; }
function gantt(ctx: UIContext, q: QueryResult, timeline = false): string {
    let rows = q.records;
    if (timeline) {
        const parents = rows.filter(r => r.childCount > 0 || ['milestone', 'release', 'objective'].includes(r.kind || ''));
        rows = parents.length ? parents : rows;
    }
    const starts = rows.map(r => r.start || r.due).filter((value): value is string => !!value).sort();
    if (!starts.length)
        return empty('Build a realistic schedule', 'Assign resources and estimates, then use Plan schedule to calculate dates.', can(ctx, 'schedule.manage') ? button('Plan schedule', 'schedule', 'gantt', 'primary') : '');
    const first = monday(starts[0]), latest = rows.map(r => r.due || r.start).filter((value): value is string => !!value).sort().at(-1)!;
    const days = Math.max(21, Math.min(180, dayDiff(first, latest) + 4));
    const size = 34, width = days * size;
    const dates = Array.from({ length: days }, (_, i) => addDays(first, i));
    const today = dayDiff(first, ctx.boot.today);
    const labels = `<div class="gantt-labels"><div class="gantt-label-head">${timeline ? 'Initiative / milestone' : 'Work item'}<span>Planned dates</span></div>${rows.map(r => `<button class="gantt-label ${r.childCount ? 'summary' : ''}" data-record="${r.id}" style="--depth:${Math.min(r.depth, 3)}"><span>${icon(r.kind === 'milestone' ? 'flag' : r.childCount ? 'folder' : 'circle')}<strong>${esc(r.title || "Restricted item")}</strong></span><small>${esc(r.key)} · ${hours(r.rollupEstimate)}</small></button>`).join('')}</div>`;
    const grid = `<div class="gantt-grid" style="width:${width}px;--day-width:${size}px"><div class="gantt-dates">${dates.map(d => `<div class="${[0, 6].includes(localDate(d).getDay()) ? 'weekend' : ''} ${d === ctx.boot.today ? 'today-date' : ''}"><span>${esc(dateLabel(d, { month: 'short' }))}</span><strong>${localDate(d).getDate()}</strong></div>`).join('')}</div><div class="gantt-lines">${dates.map((d, i) => [0, 6].includes(localDate(d).getDay()) ? `<span class="weekend-band" style="left:${i * size}px;width:${size}px"></span>` : '').join('')}${today >= 0 && today < days ? `<span class="today-line" style="left:${today * size + size / 2}px"><b>Today</b></span>` : ''}${rows.map(r => { const st = r.start || r.due, en = r.due || r.start; const left = Math.max(0, dayDiff(first, st)) * size; const span = Math.max(1, dayDiff(st, en) + 1) * size; const b = ctx.boot.bases.find(b => b.id === r.baseId); const col = b?.statuses.find(s => s.id === r.status)?.color || '#26735b'; return `<div class="gantt-row">${st ? `<button class="gantt-bar ${r.childCount ? 'summary' : ''} ${r.kind === 'milestone' ? 'milestone' : ''}" data-record="${r.id}" style="left:${left + 3}px;width:${Math.max(18, span - 6)}px;--bar:${esc(col)}" aria-label="${esc(r.title || "Restricted item")}, ${esc(dateLabel(st))} to ${esc(dateLabel(en))}"><span class="gantt-complete" style="width:${r.completion}%"></span><span>${r.kind === 'milestone' ? icon('flag') : esc(r.title)}</span></button>` : '<span class="unscheduled">Unscheduled</span>'}</div>`; }).join('')}</div></div>`;
    return `<div class="gantt-legend"><span><i class="legend-bar"></i>Planned work</span><span>${icon('folder')}Summary rollup</span><span>${icon('flag')}Milestone</span><span class="muted">Select a bar to edit dates and dependencies</span></div><div class="gantt-scroll"><div class="gantt">${labels}${grid}</div></div><p class="view-note">Finish-to-start dependencies are managed in each item. Dates are day-level; this is not a critical-path calculation.${dayDiff(first, latest) > 179 ? ' The visible window is limited to 180 days.' : ''}</p>`;
}
function calendar(ctx: UIContext, q: QueryResult, opts: ViewOptions): string {
    const month = opts.month || ctx.boot.today.slice(0, 7);
    const first = month + '-01', begin = monday(first);
    const monthDate = localDate(first);
    const next = new Date(monthDate.getFullYear(), monthDate.getMonth() + 1, 1);
    const days = Math.ceil((dayDiff(begin, dateISO(next))) / 7) * 7;
    const cells = Array.from({ length: days }, (_, i) => addDays(begin, i));
    const event = (r: ComputedRecord) => `<button class="calendar-event" data-record="${r.id}"><i style="background:${esc(ctx.boot.bases.find(b => b.id === r.baseId)?.statuses.find(s => s.id === r.status)?.color)}"></i><span>${esc(r.title || "Restricted item")}</span></button>`;
    const dated = q.records.filter(r => r.due && r.due.startsWith(month));
    return `<div class="view-subhead"><h3>${esc(dateLabel(first, { month: 'long', year: 'numeric' }))}</h3><div class="button-group">${button('Previous', 'month-prev', 'back')}${button('Today', 'month-today')}${button('Next', 'month-next', 'arrow')}</div><span class="muted">Showing due dates</span></div><div class="calendar-grid"><div class="calendar-weekdays">${['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'].map(d => `<span>${d}</span>`).join('')}</div><div class="calendar-days">${cells.map(d => `<section class="calendar-day ${d.slice(0, 7) !== month ? 'outside' : ''} ${d === ctx.boot.today ? 'today' : ''}"><span class="day-number">${localDate(d).getDate()}</span>${q.records.filter(r => r.due === d).map(event).join('')}</section>`).join('')}</div></div><div class="calendar-agenda">${dated.length ? dated.sort((a, b) => (a.due || "").localeCompare(b.due || "")).map(r => `<div><span>${esc(dateLabel(r.due, { weekday: 'short', day: 'numeric', month: 'short' }))}</span>${event(r)}</div>`).join('') : empty('Nothing due this month', 'Use Previous or Next to browse your schedule.')}</div><p class="view-note">${q.records.filter(r => !r.due).length} items without a due date are not shown.</p>`;
}
export function availableOn(r: Resource, d: string): number { if (r.archived || !r.weekdays?.includes(localDate(d).getDay()) || r.leave?.some(v => d >= v.start && d <= v.end))
    return 0; return r.hoursPerDay; }
export function loadFor(r: Resource, records: ComputedRecord[], start: string, days = 28): number[] { const load = Array.from({ length: days }, () => 0); for (const task of records) {
    if (task.estimate === null || task.actualHours === null || task.completion === null) return Array.from({length:days},()=>Number.NaN);
    if (task.childCount || task.completion >= 100 || !task.assignees?.includes(r.id) || !task.start || !task.due)
        continue;
    const n = dayDiff(task.start, task.due) + 1;
    if (n > 3660 || n < 1)
        continue;
    let capacity = 0;
    for (let i = 0; i < n; i++)
        capacity += availableOn(r, addDays(task.start, i));
    if (!capacity)
        continue;
    const share = Math.max(0, task.estimate - task.actualHours) / task.assignees.length;
    for (let i = 0; i < days; i++) {
        const d = addDays(start, i);
        if (d >= task.start && d <= task.due)
            load[i] += share * availableOn(r, d) / capacity;
    }
} return load; }
function workload(ctx: UIContext, q: QueryResult, opts: ViewOptions): string {
    const start = monday(opts.month ? opts.month + '-01' : ctx.boot.today);
    const dates = Array.from({ length: 28 }, (_, i) => addDays(start, i));
    const people = ctx.boot.resources.filter(r => !r.archived);
    return `<div class="view-subhead"><h3>Capacity & workload</h3><span class="muted">${esc(dateLabel(start))} – ${esc(dateLabel(dates.at(-1)!))}</span>${button('Resource calendars', 'nav-resources', 'users')}${button('Level workload', 'schedule', 'gantt')}</div><div class="capacity-scroll"><table class="capacity-table"><thead><tr><th>Resource <small>Daily capacity</small></th>${dates.map(d => `<th class="${[0, 6].includes(localDate(d).getDay()) ? 'weekend' : ''}"><span>${esc(dateLabel(d, { weekday: 'short' }))}</span><strong>${localDate(d).getDate()}</strong></th>`).join('')}<th>4-week load</th></tr></thead><tbody>${people.map(r => { const load = loadFor(r, q.records, start), cap = dates.reduce((s, d) => s + availableOn(r, d), 0), total = load.reduce((s, v) => s + v, 0); return `<tr><th><button class="person-cell" data-resource="${r.id}">${avatar(r)}<span><strong>${esc(r.name)}</strong><small>${hours(r.hoursPerDay)} / working day</small></span></button></th>${dates.map((d, i) => { const capacity = availableOn(r, d), ratio = capacity ? load[i] / capacity : 0; return `<td><button class="load-cell ${!capacity ? 'off' : ratio > 1.01 ? 'over' : ratio > .85 ? 'full' : ratio > 0 ? 'partial' : 'free'}" data-resource="${r.id}" title="${esc(r.name)} · ${d}: ${hours(load[i])} planned / ${hours(capacity)} available">${!capacity ? '—' : load[i] > 0 ? num(load[i]) : '·'}</button></td>`; }).join('')}<td><span class="numeric ${total > cap ? 'text-danger' : ''}">${cap ? Math.round(total / cap * 100) : 0}%</span><small>${hours(total)} / ${hours(cap)}</small></td></tr>`; }).join('')}</tbody></table></div><div class="load-legend"><span><i class="partial"></i>Available capacity</span><span><i class="full"></i>85–100% allocated</span><span><i class="over"></i>Over capacity</span><span><i class="off"></i>Not working / leave</span></div><p class="view-note">Planning estimate: remaining hours are spread across each item’s planned working dates, equally between assignees. Use Plan schedule for the exact resource-leveled allocation preview. Only the currently filtered records are included.</p>`;
}
function dashboard(ctx: UIContext, q: QueryResult): string {
    const s = q.summary, b = ctx.boot.bases.find(b => b.id === ctx.baseId), currency = b?.currency || 'CHF';
    const leaf = q.records.filter(r => !r.childCount);
    const active = leaf.filter(r => r.completion !== null && r.completion < 100);
    const finish = active.map(r => r.due).filter((value): value is string => !!value).sort().at(-1);
    const statusGroups = groupRecords(leaf, 'status', ctx);
    const baseGroups = groupRecords(leaf, 'baseId', ctx);
    return `<div class="dashboard"><div class="dashboard-heading"><div><h2>${b?.kind === 'portfolio' ? 'A clear view of the whole portfolio.' : 'From work in progress to work delivered.'}</h2><p>Live totals from your records. No separate reporting database.</p></div><span class="live-label"><i></i>Connected</span></div><div class="metric-grid"><div class="metric"><span>Delivery progress</span><strong>${percent(s.completion)}</strong>${progress(s.completion)}<p>${num(s.done)} of ${s.leaves} leaf items complete</p></div><div class="metric"><span>Planned effort</span><strong>${num(s.estimate)}<small>h</small></strong><p>${hours(s.actualHours)} logged · leaf estimates only</p></div><div class="metric"><span>Forecast labour cost</span><strong class="money-value">${money(s.forecastCost, currency)}</strong><p>${money(s.cost, currency)} recorded at current rates</p></div><div class="metric"><span>Needs attention</span><strong>${num(sumKnown([s.overdue,s.blocked]))}<small>flags</small></strong><p>${num(s.overdue)} overdue · ${num(s.blocked)} blocked; may overlap</p></div></div><div class="dashboard-panels"><section class="dashboard-panel wide-panel"><header><h3>${baseGroups.length > 1 ? 'Portfolio initiatives' : 'Workstream progress'}</h3><span class="muted">${finish ? 'Latest planned finish: ' + esc(dateLabel(finish)) : 'Not scheduled'}</span></header><div class="initiative-list">${(baseGroups.length > 1 ? baseGroups : groupRecords(leaf, b?.fields.some(f => f.id === 'area') ? 'fields.area' : 'kind', ctx)).map(([name, rs]) => { const done = rs.some(r => r.completion === null) ? null : (sumKnown(rs.map(r=>r.completion)) as number) / Math.max(1,rs.length); return `<div class="initiative-row"><span class="initiative-icon">${icon(baseGroups.length > 1 ? 'folder' : 'layers')}</span><div><strong>${esc(name)}</strong><small>${rs.length} items · ${hours(sumKnown(rs.map(r => r.estimate)))}</small></div><div class="initiative-progress">${progress(done)}<span>${percent(done)}</span></div><span class="muted">${rs.filter(r => r.completion === 100).length} delivered</span></div>`; }).join('') || empty('No work to report', 'Add records to see live reporting.')}</div></section><section class="dashboard-panel"><header><h3>Workflow distribution</h3><span class="muted">Leaf items</span></header><div class="status-distribution">${statusGroups.map(([name, rs]) => `<div><span>${esc(name)}</span><strong>${rs.length}</strong><div class="distribution-bar"><i style="width:${rs.length / Math.max(1, leaf.length) * 100}%"></i></div></div>`).join('')}</div></section><section class="dashboard-panel wide-panel"><header><h3>Attention queue</h3><span class="muted">Blocked or overdue</span></header>${active.filter(r => r.overdue || r.blocked).slice(0, 8).map(r => `<button class="attention-row" data-record="${r.id}"><span class="attention-icon">${icon(r.overdue ? 'clock' : 'link')}</span><span><strong>${esc(r.title || "Restricted item")}</strong><small>${esc(r.key)} · ${r.overdue ? 'Overdue ' + esc(dateLabel(r.due)) : 'Waiting for predecessor'}</small></span>${avatars(r.assignees, ctx.boot.resources)}${icon('chevron')}</button>`).join('') || (q.records.some(r=>hiddenField(r.fieldAccess,'blocked')||hiddenField(r.fieldAccess,'overdue')) ? '<div class="quiet-state">'+icon('lock')+'<div><strong>Some delivery flags are restricted</strong><p>No conclusion is shown for unavailable data.</p></div></div>' : '<div class="quiet-state">' + icon('checkCircle') + '<div><strong>No delivery flags</strong><p>No blocked or overdue items in this view.</p></div></div>')}</section><section class="dashboard-panel"><header><h3>Budget guardrail</h3></header><div class="budget-view"><strong>${b?.budget === null ? 'Restricted' : b?.budget ? money(b.budget, currency) : 'No budget set'}</strong><span>Approved budget for this base</span>${b?.budget && s.forecastCost !== null ? `${progress(s.forecastCost / b.budget * 100)}<p class="${s.forecastCost > b.budget ? 'text-danger' : ''}">${money(b.budget - s.forecastCost, currency)} ${s.forecastCost > b.budget ? 'over budget' : 'remaining against forecast'}</p>` : b?.budget === null || s.forecastCost === null ? '<p>Budget comparison is restricted.</p>' : '<p>Set a budget in Configure base.</p>'}</div></section></div></div>`;
}
function overview(ctx: UIContext, q: QueryResult, view: SavedView, opts: ViewOptions): string {
    const attention = q.records.filter(r => r.overdue || r.blocked);
    return `<div class="overview-layout"><div class="overview-main"><div class="overview-metrics"><div><strong>${new Set(q.records.map(r => r.baseId)).size}</strong><span>Projects in view</span></div><div><strong>${num(q.summary.leaves)}</strong><span>Work items</span></div><div><strong>${num(q.summary.done)}</strong><span>Completed</span></div><div><strong>${percent(q.summary.completion)}</strong><span>Overall progress</span>${progress(q.summary.completion)}</div></div><div class="overview-table">${table(ctx, q, view, opts)}</div></div><aside class="overview-attention"><h2>Attention <span>${attention.length}</span></h2>${attention.slice(0, 8).map(r => `<button class="attention-row" data-record="${r.id}"><span class="attention-icon">${icon(r.overdue ? 'clock' : 'link')}</span><span><strong>${esc(r.title || 'Restricted item')}</strong><small>${r.overdue ? 'Overdue' : 'Blocked'} · ${esc(r.key)}</small></span>${icon('chevron')}</button>`).join('') || `<div class="quiet-state">${icon('checkCircle')}<div><strong>No delivery flags</strong><p>No visible blocked or overdue work.</p></div></div>`}<p class="view-note">Attention shows visible items in this page.</p></aside></div>`;
}
export function renderView(ctx: UIContext, q: QueryResult, view: SavedView, opts: ViewOptions): string {
    const needed: Record<string,string[]> = {board:['status'],roadmap:['fields.horizon','status'],gantt:['start','due','completion'],timeline:['start','due','completion'],calendar:['start','due'],workload:['start','due','assignees','estimate','actualHours','completion']};
    if ((needed[view.type] || []).some(field => q.records.some(r=>hiddenField(r.fieldAccess,field)))) {
        return `<div class="hint-box">${icon('lock')}<span>This perspective needs restricted fields. Your permitted data is shown in a table instead.</span></div>` + table(ctx,q,{...view,groupBy:''},opts);
    }
    switch (view.type) {
    case 'board': return board(ctx, q);
    case 'roadmap': return board(ctx, q, true);
    case 'list': return list(ctx, q, view, opts);
    case 'gantt': return gantt(ctx, q);
    case 'timeline': return gantt(ctx, q, true);
    case 'calendar': return calendar(ctx, q, opts);
    case 'workload': return workload(ctx, q, opts);
    case 'dashboard': return !ctx.baseId ? `<div class="dashboard overview-dashboard">${overview(ctx, q, { ...view, type: 'table', columns: ['title', 'assignees', 'completion', 'status', 'due'] }, opts)}<details class="overview-report"><summary>Delivery, effort and budget report</summary>${dashboard(ctx, q).replace('class="dashboard"', 'class="delivery-report"')}</details></div>` : dashboard(ctx, q);
    default: return !ctx.baseId && view.name === 'Overview' ? overview(ctx, q, view, opts) : table(ctx, q, view, opts);
} }
