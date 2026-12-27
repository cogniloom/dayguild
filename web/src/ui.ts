import type { ComputedRecord, Resource, Status, WorkRecord } from './types.js';
export const $ = <T extends Element = HTMLElement>(selector: string, root: ParentNode = document): T => { const el = root.querySelector<T>(selector); if (!el)
    throw new Error(`Missing interface element: ${selector}`); return el; };
export const esc = (value: unknown): string => String(value ?? '').replace(/[&<>"']/g, s => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[s]!));
const paths: Record<string, string> = {
    chat: '<path d="M6 4h12a3 3 0 0 1 3 3v8a3 3 0 0 1-3 3H9l-6 4V7a3 3 0 0 1 3-3Z"/><path d="M8 9h8m-8 4h5"/>',
    dawn: '<path d="M14.4 3.9C9.8 1.8 4 5 3.5 10c-.3 3.5-2.2 4.5-1.6 6.6.4 1.4 1.5 2.2 3.1 2.4m14.1-9c.4 3.3 2 4.6 1.5 6.6-.3 1.2-1.2 2-2.4 2.4M5 11c0 6 2 10 6.5 10s6.8-4 6.4-10c-2.5 0-5.3-1.4-6.1-3.5C10.7 9.5 8.3 11 5 11Z"/><path d="M9 13.6v.6m5-.6v.6m-4.1 2.7q1.6 1.4 3.2 0"/><path fill="currentColor" stroke="none" d="M19 .6c.6 3.3 1.4 4.2 4.7 4.9C20.4 6.1 19.6 7 19 10.3c-.7-3.3-1.5-4.2-4.8-4.8C17.5 4.8 18.3 3.9 19 .6Z"/>',
    decisions: '<path d="M12 2v3m0 4v3m0 4v6M4 5h14l2 2-2 2H4zM20 12H6l-2 2 2 2h14z"/>',
    bell: '<path d="M5 10a7 7 0 0 1 14 0v4l2 3H3l2-3v-4M10 20q2 3 4 0"/>',
    monitor: '<rect x="3" y="4" width="18" height="13" rx="2"/><path d="M12 17v4m-5 0h10"/>',
    refresh: '<path d="M20 5v5h-5m-11 9v-5h5M4.6 9a8 8 0 0 1 14.8-1L20 10M4 14l.6 2a8 8 0 0 0 14.8-1"/>',
    layers: '<path d="m12 3 9 5-9 5-9-5 9-5Z"/><path d="m3 12 9 5 9-5M3 16l9 5 9-5"/>',
    grid: '<rect x="3" y="3" width="7" height="7" rx="1.5"/><rect x="14" y="3" width="7" height="7" rx="1.5"/><rect x="3" y="14" width="7" height="7" rx="1.5"/><rect x="14" y="14" width="7" height="7" rx="1.5"/>',
    folder: '<path d="M3 7V5a2 2 0 0 1 2-2h5l2 3h7a2 2 0 0 1 2 2v11a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7Z"/>',
    box: '<path d="m12 3 9 5v9l-9 5-9-5V8l9-5Zm0 10v9M3 8l9 5 9-5M8 5l9 5"/>',
    check: '<path d="m5 12 4 4L19 6"/>', circle: '<circle cx="12" cy="12" r="8"/>',
    info: '<circle cx="12" cy="12" r="9"/><path d="M12 11v5m0-9v.4"/>',
    checkCircle: '<circle cx="12" cy="12" r="9"/><path d="m8 12 3 3 5-6"/>',
    board: '<rect x="3" y="3" width="18" height="18" rx="2"/><path d="M9 3v18M15 3v18M5 7h2m4 3h2m4-3h2"/>',
    table: '<rect x="3" y="3" width="18" height="18" rx="2"/><path d="M3 9h18M3 15h18M9 3v18"/>',
    list: '<path d="M8 6h13M8 12h13M8 18h13"/><circle cx="3" cy="6" r=".5"/><circle cx="3" cy="12" r=".5"/><circle cx="3" cy="18" r=".5"/>',
    gantt: '<path d="M4 4h7M8 9h9M13 14h7M6 19h8M4 2v20"/>',
    calendar: '<rect x="3" y="5" width="18" height="16" rx="2"/><path d="M7 3v4M17 3v4M3 11h18m-12 4h1m4 0h1m-6 3h1"/>',
    users: '<circle cx="9" cy="8" r="3"/><path d="M3 21v-3a6 6 0 0 1 12 0v3M16 5a3 3 0 0 1 0 6m2 3a5 5 0 0 1 3 4v3"/>',
    chart: '<path d="M3 3v18h18M7 16v-4M12 16V7M17 16v-7"/>',
    road: '<path d="M6 3 3 21M18 3l3 18M12 3v3m0 4v3m0 4v4"/>',
    rocket: '<path d="M14 4c3-2 6-1 6-1s1 3-1 6l-7 7-5-5 7-7Z"/><path d="m7 11-4 1 2-5 5-1M12 16l-1 5 5-2 1-6m-11 4-3 4"/><circle cx="16" cy="7" r="1"/>',
    branch: '<circle cx="6" cy="5" r="2"/><circle cx="6" cy="19" r="2"/><circle cx="18" cy="5" r="2"/><path d="M6 7v10m12-10a10 10 0 0 1-10 10H6"/>',
    bolt: '<path d="m13 2-9 12h7l-1 8 10-12h-7l1-8Z"/>',
    file: '<path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8l-6-6Z"/><path d="M14 2v6h6M8 13h8M8 17h6"/>',
    settings: '<path d="m9 3-1 3-3 1-2 4 2 2 1 4 3 1 2 3 4-1 1-3 3-1 2-4-2-2-1-4-3-1-2-3-4 1Z"/><circle cx="12" cy="12" r="3"/>',
    search: '<circle cx="10" cy="10" r="6.5"/><path d="m15 15 6 6"/>',
    plus: '<path d="M12 5v14M5 12h14"/>', x: '<path d="m6 6 12 12M6 18 18 6"/>',
    chevron: '<path d="m9 5 7 7-7 7"/>', down: '<path d="m5 9 7 7 7-7"/>',
    arrow: '<path d="M4 12h16m-6-6 6 6-6 6"/>', back: '<path d="M20 12H4m6-6-6 6 6 6"/>',
    filter: '<path d="M3 4h18l-7 8v7l-4 2v-9L3 4Z"/>', sort: '<path d="M7 3v18m-4-4 4 4 4-4M13 6h8m-8 5h5m-5 5h2"/>',
    columns: '<rect x="3" y="3" width="18" height="18" rx="2"/><path d="M10 3v18M16 3v18"/>',
    download: '<path d="M12 3v12m-4-4 4 4 4-4M4 17v4h16v-4"/>', upload: '<path d="M12 16V4m-4 4 4-4 4 4M4 17v4h16v-4"/>',
    link: '<path d="m10 13 4-4m-6 6-2 2a3 3 0 0 1-4-4l5-5a3 3 0 0 1 4 0m2 5a3 3 0 0 0 4 0l5-5a3 3 0 0 0-4-4l-2 2"/>',
    clock: '<circle cx="12" cy="12" r="9"/><path d="M12 7v5l4 2"/>', flag: '<path d="M4 22V3m0 0c6-4 10 4 16 0v10c-6 4-10-4-16 0"/>',
    play: '<path d="m8 4 12 8-12 8V4Z"/>', stop: '<rect x="5" y="5" width="14" height="14" rx="2"/>',
    pause: '<rect x="5" y="4" width="4" height="16" rx="1"/><rect x="15" y="4" width="4" height="16" rx="1"/>',
    shield: '<path d="m12 2 9 4v6c0 6-9 10-9 10S3 18 3 12V6l9-4Z"/><path d="m8 12 3 3 5-6"/>',
    code: '<path d="m8 6-6 6 6 6m8-12 6 6-6 6m-3-14-2 16"/>',
    copy: '<rect x="8" y="8" width="13" height="13" rx="2"/><path d="M16 8V3H3v13h5"/>',
    trash: '<path d="M3 6h18M5 6l1 15h12l1-15M9 6V3h6v3M10 10v7m4-7v7"/>',
    archive: '<rect x="3" y="3" width="18" height="5" rx="1"/><path d="M5 8v13h14V8m-10 4h6"/>',
    edit: '<path d="m16 3 5 5-12 12-6 1 1-6L16 3Zm-3 3 5 5"/>',
    save: '<path d="M4 3h14l3 3v15H3V3Zm3 0v7h10V3M7 21v-7h10v7"/>',
    menu: '<path d="M4 6h16M4 12h16M4 18h16"/>',
    moon: '<path d="M21 13a9 9 0 0 1-10-10A9 9 0 1 0 21 13Z"/>',
    sun: '<circle cx="12" cy="12" r="4"/><path d="M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1 1m12 12 1 1M5 19l1-1M18 6l1-1"/>',
    help: '<circle cx="12" cy="12" r="9"/><path d="M9 9a3 3 0 1 1 5 2c-2 1-2 2-2 3m0 3v.1"/>',
    logout: '<path d="M10 3H3v18h7m4-15 6 6-6 6m-7-6h13"/>',
    alert: '<path d="m12 3 10 18H2L12 3Zm0 6v5m0 3v.1"/>',
    robot: '<rect x="3" y="6" width="18" height="14" rx="3"/><path d="M12 2v4M8 10v3m8-3v3m-8 3h8M1 10v6m22-6v6"/>',
    group: '<rect x="3" y="3" width="18" height="5" rx="1"/><path d="M3 13h7m-7 5h7m4-5h7m-7 5h7"/>',
    external: '<path d="M14 3h7v7m0-7L10 14M10 3H3v18h18v-7"/>',
    history: '<path d="M3 3v6h6M3 9a9 9 0 1 1 0 6M12 7v5l4 2"/>',
    lock: '<rect x="4" y="10" width="16" height="11" rx="2"/><path d="M7 10V6a5 5 0 0 1 10 0v4m-5 5v2"/>',
    eye: '<path d="M2 12s4-7 10-7 10 7 10 7-4 7-10 7-10-7-10-7Z"/><circle cx="12" cy="12" r="3"/>',
};
export const icon = (name: string, cls = ''): string => `<svg class="icon ${esc(cls)}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${paths[name] || paths.circle}</svg>`;
export const viewIcon: Record<string, string> = { table: 'table', board: 'board', list: 'list', gantt: 'gantt', timeline: 'gantt', calendar: 'calendar', workload: 'users', dashboard: 'chart', roadmap: 'road' };
export const button = (label: string, action: string, ico = '', cls = '', extra = ''): string => `<button type="button" class="btn ${cls}" data-action="${esc(action)}" ${extra}>${ico ? icon(ico) : ''}<span>${esc(label)}</span></button>`;
export const iconButton = (label: string, action: string, ico: string, extra = ''): string => `<button type="button" class="icon-btn" aria-label="${esc(label)}" title="${esc(label)}" data-action="${esc(action)}" ${extra}>${icon(ico)}</button>`;
export const option = (value: string, label: string, selected?: string | null): string => `<option value="${esc(value)}" ${value === selected ? 'selected' : ''}>${esc(label)}</option>`;
export const options = (values: string[], selected?: string | null): string => values.map(v => option(v, v.charAt(0).toUpperCase() + v.slice(1).replaceAll('_', ' '), selected)).join('');
export const initials = (name: string): string => name.split(/\s+/).filter(Boolean).slice(0, 2).map(x => x[0]).join('').toUpperCase();
export const avatar = (r: Resource | undefined, size = ''): string => r ? `<span class="avatar ${size}" style="--avatar:${esc(r.color)}" title="${esc(r.name)}" aria-label="${esc(r.name)}">${r.kind === 'agent' ? icon(r.id==='dawn'?'dawn':'robot') : esc(initials(r.name))}</span>` : `<span class="avatar empty ${size}" title="Unassigned" aria-label="Unassigned">${icon('users')}</span>`;
export const avatars = (ids: string[] | null, people: Resource[]): string => ids === null ? '<span class="field-restricted">Restricted</span>' : `<span class="avatars">${(ids?.length ? ids : ['']).slice(0, 3).map(id => avatar(people.find(r => r.id === id))).join('')}${ids?.length > 3 ? `<span class="avatar empty">+${ids.length - 3}</span>` : ''}</span>`;
export const statusPill = (s: Status | undefined): string => s ? `<span class="status-pill" style="--status:${esc(s.color)}"><span class="status-dot"></span>${esc(s.name)}</span>` : '';
// Reuse ICU formatters in dense tables instead of constructing one per cell.
const numberFormatter = new Intl.NumberFormat('en-CH', { maximumFractionDigits: 1 });
const currencyFormatters = new Map<string, Intl.NumberFormat>();
export const num = (n: number | null): string => n === null || !Number.isFinite(n) ? "Restricted" : numberFormatter.format(n || 0);
export const percent = (n: number | null): string => n === null || !Number.isFinite(n) ? "Restricted" : `${Math.round(n)}%`;
export const sumKnown = (values: (number | null)[]): number | null => values.some(v => v === null) ? null : (values as number[]).reduce((sum, value) => sum + value, 0);
export const hours = (n: number | null): string => n === null || !Number.isFinite(n) ? "Restricted" : `${num(n)}h`;
export function money(n: number | null, currency = 'CHF'): string {
    if (n === null || !Number.isFinite(n)) return 'Restricted';
    let formatter = currencyFormatters.get(currency);
    if (!formatter) {
        formatter = new Intl.NumberFormat('en-CH', { style: 'currency', currency, maximumFractionDigits: 0 });
        if (currencyFormatters.size >= 32) currencyFormatters.clear();
        currencyFormatters.set(currency, formatter);
    }
    return formatter.format(n || 0);
}
export const localDate = (value: string): Date => new Date(value.length === 10 ? value + 'T12:00:00' : value);
export const dateLabel = (value: string | null, opts: Intl.DateTimeFormatOptions = { day: 'numeric', month: 'short' }): string => value === null ? "Restricted" : value ? new Intl.DateTimeFormat('en-GB', opts).format(localDate(value)) : 'Not scheduled';
export const dateISO = (d: Date): string => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
export const addDays = (iso: string, days: number): string => { const d = localDate(iso); d.setDate(d.getDate() + days); return dateISO(d); };
export const dayDiff = (a: string | null, b: string | null): number => a === null || b === null ? Number.NaN : Math.round((Date.parse(b + 'T00:00:00Z') - Date.parse(a + 'T00:00:00Z')) / 86400000);
export const monday = (iso: string): string => { const d = localDate(iso); return addDays(iso, -((d.getDay() + 6) % 7)); };
export const progress = (value: number | null): string => value === null ? '<span class="field-restricted">Restricted</span>' : `<span class="progress-track" role="progressbar" aria-valuenow="${Math.round(value)}" aria-valuemin="0" aria-valuemax="100"><span style="width:${Math.min(100, Math.max(0, value))}%"></span></span>`;
export const empty = (title: string, text: string, action = ''): string => `<div class="empty-state">${icon('layers')}<h3>${esc(title)}</h3><p>${esc(text)}</p>${action}</div>`;
export function toast(message: string, tone: 'success' | 'error' | 'info' = 'success'): void { if(tone==='success') $('#toasts').querySelector('.toast.success')?.remove(); const el = document.createElement('div'); el.className = `toast ${tone}`; el.innerHTML = `${icon(tone === 'error' ? 'alert' : 'checkCircle')}<span>${esc(message)}</span>`; $('#toasts').append(el); setTimeout(() => el.remove(), tone === 'error' ? 9000 : 4500); }
export async function copy(value: string): Promise<void> { try {
    await navigator.clipboard.writeText(value);
    toast('Copied to clipboard.');
}
catch {
    toast('Clipboard is unavailable in this browser. Select and copy the text manually.', 'error');
} }
export function plainRecord(r: ComputedRecord | WorkRecord): WorkRecord { const { id, version, createdAt, updatedAt, baseId, key, title, description, kind, status, priority, parentId, assignees, estimate, start, notBefore, due, deadline, progress, fields, tags, position, archived } = r; return { id, version, createdAt, updatedAt, baseId, key, title, description, kind, status, priority, parentId, assignees: [...(assignees || [])], estimate, start, notBefore, due, deadline, progress, fields: { ...fields }, tags: [...(tags || [])], position, archived }; }
export function errorMessage(e: unknown): string { return e instanceof Error ? e.message : String(e); }
let fieldCount = 0;
export function field(label: string, control: string, hint = ''): string {
    const id = `field-label-${++fieldCount}`;
    // A wrapping label otherwise includes option/hint text in its accessible
    // name. Associate the control with only its visible caption instead.
    const markup = control.replace(/^(\s*<(?:input|select|textarea)\b)([^>]*>)/i, (_, start: string, attrs: string) => {
        const labelled = /\baria-labelledby\s*=/.test(attrs) ? '' : ` aria-labelledby="${id}"`;
        const described = hint && !/\baria-describedby\s*=/.test(attrs) ? ` aria-describedby="${id}-hint"` : '';
        return start + labelled + described + attrs;
    });
    return `<label class="field"><span id="${id}">${esc(label)}</span>${markup}${hint ? `<small id="${id}-hint">${esc(hint)}</small>` : ''}</label>`;
}
export const input = (name: string, value: unknown = '', type = 'text', extra = ''): string => `<input name="${esc(name)}" type="${type}" value="${esc(value)}" ${extra}>`;
let dialogCount = 0;
export interface Dialog {
    el: HTMLDialogElement;
    body: HTMLElement;
    footer: HTMLElement;
    close: () => void;
}
export function dialog(title: string, html: string, opts: {
    wide?: boolean;
    panel?: boolean;
    projectId?: string;
    subtitle?: string;
    footer?: string;
} = {}): Dialog {
    const el = document.createElement('dialog');
    if (opts.projectId) el.dataset.projectId = opts.projectId;
    el.className = `dialog ${opts.wide ? 'wide' : ''} ${opts.panel ? 'panel' : ''}`;
    const id = `dialog-title-${++dialogCount}`;
    el.setAttribute('aria-labelledby', id);
    el.innerHTML = `<header class="dialog-head"><div><h2 id="${id}">${esc(title)}</h2>${opts.subtitle ? `<p>${esc(opts.subtitle)}</p>` : ''}</div><button type="button" class="icon-btn" aria-label="Close dialog" data-close>${icon('x')}</button></header><div class="dialog-body">${html}</div><footer class="dialog-footer">${opts.footer || ''}</footer>`;
    $('#dialogs').append(el);
    const close = () => el.close();
    el.querySelector('[data-close]')!.addEventListener('click', close);
    el.addEventListener('close', () => el.remove(), { once: true });
    el.showModal();
    return { el, body: $('.dialog-body', el), footer: $('.dialog-footer', el), close };
}
export function confirmDialog(title: string, text: string, label = 'Confirm'): Promise<boolean> { return new Promise(resolve => { const d = dialog(title, `<p class="confirm-text">${esc(text)}</p>`, { footer: `<button type="button" class="btn" data-cancel>Cancel</button><button type="button" class="btn primary" data-confirm>${esc(label)}</button>` }); let done = false; $('[data-confirm]', d.el).addEventListener('click', () => { done = true; resolve(true); d.close(); }); $('[data-cancel]', d.el).addEventListener('click', d.close); d.el.addEventListener('close', () => { if (!done)
    resolve(false); }, { once: true }); }); }
export function formDialog(title: string, html: string, onSave: (form: HTMLFormElement, d: Dialog) => Promise<void>, opts: {
    wide?: boolean;
    panel?: boolean;
    projectId?: string;
    subtitle?: string;
    submit?: string;
} = {}): Dialog {
    const id = `form-${++dialogCount}`;
    const d = dialog(title, `<div class="form-error" role="alert" hidden></div><form id="${id}" class="editor-form">${html}</form>`, { ...opts, footer: `<span class="save-state">Changes are saved when you submit.</span><button type="button" class="btn" data-cancel>Cancel</button><button type="submit" form="${id}" class="btn primary" data-save>${icon('check')}<span>${esc(opts.submit || 'Save changes')}</span></button>` });
    const form = $<HTMLFormElement>('form', d.el);
    let busy = false, dirty = false;
    form.addEventListener('input', () => { dirty = true; d.el.dataset.dirty = 'true'; });
    form.addEventListener('change', () => { dirty = true; d.el.dataset.dirty = 'true'; });
    const guardedClose = async () => { if (busy)
        return; if (dirty && !await confirmDialog('Discard unsaved changes?', 'Your saved data will not change. The edits in this dialog will be discarded.', 'Discard changes'))
        return; d.close(); };
    const closeButton = $<HTMLButtonElement>('[data-close]', d.el);
    const replacement = closeButton.cloneNode(true);
    closeButton.replaceWith(replacement);
    replacement.addEventListener('click', () => { void guardedClose(); });
    $('[data-cancel]', d.el).addEventListener('click', () => { void guardedClose(); });
    d.el.addEventListener('cancel', e => { e.preventDefault(); void guardedClose(); });
    form.addEventListener('submit', async (e) => { e.preventDefault(); if (busy)
        return; if (!form.reportValidity())
        return; busy = true; const save = $<HTMLButtonElement>('[data-save]', d.el); save.disabled = true; save.classList.add('loading'); const err = $<HTMLElement>('.form-error', d.el); err.hidden = true; try {
        await onSave(form, d);
        dirty = false;
        d.close();
    }
    catch (e) {
        err.textContent = errorMessage(e);
        err.hidden = false;
        err.scrollIntoView({ block: 'nearest' });
    }
    finally {
        busy = false;
        save.disabled = false;
        save.classList.remove('loading');
    } });
    return d;
}
export const value = (form: HTMLFormElement, name: string): string => String(new FormData(form).get(name) ?? '').trim();
export const values = (form: HTMLFormElement, name: string): string[] => new FormData(form).getAll(name).map(String);
export function markdown(source: string): string {
    const lines = source.split('\n');
    let code = false, list = false;
    const out: string[] = [];
    for (const raw of lines) {
        if (raw.startsWith('```')) {
            if (list) {
                out.push('</ul>');
                list = false;
            }
            out.push(code ? '</code></pre>' : '<pre><code>');
            code = !code;
            continue;
        }
        if (code) {
            out.push(esc(raw) + '\n');
            continue;
        }
        const text = esc(raw).replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>').replace(/`([^`]+)`/g, '<code>$1</code>');
        if (/^[-*] /.test(raw)) {
            if (!list) {
                out.push('<ul>');
                list = true;
            }
            out.push('<li>' + text.slice(2) + '</li>');
            continue;
        }
        if (list) {
            out.push('</ul>');
            list = false;
        }
        if (raw.startsWith('### '))
            out.push('<h3>' + text.slice(4) + '</h3>');
        else if (raw.startsWith('## '))
            out.push('<h2>' + text.slice(3) + '</h2>');
        else if (raw.startsWith('# '))
            out.push('<h1>' + text.slice(2) + '</h1>');
        else if (raw.trim())
            out.push('<p>' + text + '</p>');
    }
    if (list)
        out.push('</ul>');
    if (code)
        out.push('</code></pre>');
    return out.join('');
}
