import type { Base, QueryResult } from './types.js';
import { command } from './api.js';
import { dialog, esc, option, toast, errorMessage } from './ui.js';
import { products } from './product-formats.js';
import { fields, mapColumns, parseFile, toTask, mapStatus } from './transfers.js';
import type { Mapping, Table, Task } from './transfers.js';

export const productOptions = products
    .map((p) => option(p.id, p.name + ' · ' + p.format.toUpperCase()))
    .join('');
export function showImport(base: Base, refresh: () => Promise<void>) {
    const d = dialog(
        'Import tasks',
        `
    <div class="transfer">
    <p>New tasks will go to <strong>${esc(base.name)}</strong> without assignees. Preview your file here before sending tasks to Dayguild.</p>
    <div class="transfer-grid">
      <label>From<select data-source>${products.map((p) => option(p.id, p.name)).join('')}</select></label>
      <label>Export file<input data-file type="file" accept=".csv,.tsv,.json,.md,.txt"></label>
    </div>
    <p data-hint></p>
    <details><summary>Or paste rows from a spreadsheet</summary>
      <label>Copy the header and task rows from Excel or Sheets<textarea data-paste autocomplete="off" spellcheck="false" rows="4" placeholder="Paste tab-separated rows"></textarea></label>
      <button class="btn" type="button" data-check>Preview pasted rows</button>
    </details>
    <details><summary>File settings</summary><div class="transfer-grid">
      <label>Separator<select data-sep><option value="">Detect</option><option value=",">Comma</option><option value=";">Semicolon</option><option value="tab">Tab</option></select></label>
      <label>Date format<select data-order><option value="">YYYY-MM-DD</option><option value="dmy">DD/MM/YYYY</option><option value="mdy">MM/DD/YYYY</option></select></label>
      <label><input type="checkbox" data-header> No header row</label>
    </div></details>
    <div data-preview hidden>
      <details open><summary>Match columns</summary><div data-map class="transfer-grid"></div></details>
      <div data-states class="transfer-grid"></div>
      <label><input type="checkbox" data-skip checked> Skip duplicates with the same title and due date</label>
      <div data-report></div>
      <div data-rows></div>
    </div>
    <p role="status" data-info></p>
    </div>`,
        {
            wide: true,
            projectId: base.id,
            footer: '<button type="button" class="btn" data-cancel>Cancel</button><button type="button" data-import class="btn primary" disabled>Import tasks</button>',
        },
    );
    const get = <T extends HTMLElement = HTMLElement>(key: string) =>
        d.el.querySelector<T>('[data-' + key + ']')!;
    const select = (key: string) => get<HTMLSelectElement>(key);
    const file = get<HTMLInputElement>('file'),
        save = get<HTMLButtonElement>('import'),
        info = get('info');
    const product = () => products.find((p) => p.id === select('source').value)!;
    let table: Table,
        mapping: Mapping,
        generation = 0,
        busy = false,
        committed = 0;
    let ready: Task[] = [];
    const existing = new Set<string>(),
        states = new Map<string, string>();
    const key = (title: string, due: string) => JSON.stringify([title.trim().toLowerCase(), due]);
    const hint = () => {
        const p = product();
        get('hint').innerHTML =
            `<a target="_blank" rel="noopener noreferrer" href="https://dayguild.com/docs/migrate/${p.id}/">How to export from ${esc(p.name)} ↗</a> · ${p.id === 'trello' ? 'JSON or CSV' : p.format.toUpperCase()} · UTF-8 · 5 MiB · 2,000 tasks`;
    };
    hint();
    function preview() {
        ready = [];
        save.disabled = true;
        const seen = new Set(existing);
        let invalid = 0,
            duplicates = 0;
        const html = table.rows.map((row, i) => {
            try {
                const task = toTask(row, mapping, base, states, select('order').value, product());
                const id = key(task.title, task.due);
                const skip = get<HTMLInputElement>('skip').checked && seen.has(id);
                seen.add(id);
                if (skip) duplicates++;
                else ready.push(task);
                const state = base.statuses.find((s) => s.id === task.status)?.name;
                return `<details><summary>${i + 1}. ${esc(task.title)} · ${skip ? 'Skipped duplicate' : esc(state)} ${esc(task.due)}</summary><p>${esc([task.kind, task.priority, task.start, ...task.tags].filter(Boolean).join(' · '))}</p><p>${esc(task.description)}</p></details>`;
            } catch (e) {
                invalid++;
                return `<p class="transfer-error">Row ${i + 1} · ${esc(errorMessage(e))}</p>`;
            }
        });
        get('rows').innerHTML = html.join('');
        get('report').textContent =
            ready.length +
            ' ready · ' +
            duplicates +
            ' duplicate' +
            (duplicates === 1 ? '' : 's') +
            ' skipped · ' +
            invalid +
            ' invalid';
        info.textContent = invalid
            ? 'Fix invalid rows or adjust the column mapping. No tasks sent.'
            : 'Check the details above. Imports save in batches of up to 50. Earlier batches stay saved if a later one fails.';
        save.textContent = 'Import ' + ready.length + (ready.length === 1 ? ' task' : ' tasks');
        save.disabled = invalid > 0 || !ready.length || mapping.title < 0 || busy;
    }
    function workflow() {
        states.clear();
        const values = [...new Set(table.rows.map((row) => row[mapping.status] || ''))];
        if (values.length > 100) {
            get('states').textContent = 'Over 100 statuses. Choose another status column.';
            save.disabled = true;
            get('rows').replaceChildren();
            get('report').replaceChildren();
            return;
        }
        get('states').innerHTML = values
            .map((raw, i) => {
                const target = mapStatus(base, raw);
                states.set(raw, target);
                return `<label>${esc(raw || 'No status')} →<select data-state-index="${i}">${base.statuses.map((s) => option(s.id, s.name, target)).join('')}</select></label>`;
            })
            .join('');
        get('states')
            .querySelectorAll('select')
            .forEach(
                (el, i) =>
                    (el.onchange = () => {
                        states.set(values[i], el.value);
                        preview();
                    }),
            );
        preview();
    }
    async function read() {
        const request = ++generation;
        save.disabled = true;
        get('preview').hidden = true;
        info.textContent = '';
        const pasted = get<HTMLTextAreaElement>('paste').value;
        const source = pasted ? new File([pasted], 'sheet.tsv') : file.files?.[0];
        if (!source) return;
        try {
            if (source.size > 5 * 1024 * 1024) throw Error('Choose a file up to 5 MiB.');
            info.textContent = 'Checking the file and existing titles…';
            const bytes = await source.arrayBuffer();
            if (generation !== request || !d.el.open) return;
            const sep = select('sep').value;
            const parsed = parseFile(
                product(),
                new TextDecoder('utf-8', { fatal: true }).decode(bytes),
                source.name,
                sep === 'tab' ? '\t' : sep,
                get<HTMLInputElement>('header').checked,
            );
            existing.clear();
            for (let offset = 0; ; offset += 2000) {
                const result = await command<QueryResult>('records.list', {
                    baseId: base.id,
                    includeChildren: false,
                    offset,
                    limit: 2000,
                });
                if (generation !== request || !d.el.open) return;
                for (const r of result.records) if (r.title) existing.add(key(r.title, r.due || ''));
                if (!result.records.length || offset + result.records.length >= result.total) break;
            }
            table = parsed;
            mapping = mapColumns(product(), table.headers);
            get('map').innerHTML = fields
                .map(
                    (k) =>
                        `<label>${k[0].toUpperCase() + k.slice(1)}<select>${option('-1', k === 'title' ? 'Choose a column' : 'Skip')}${table.headers.map((v, i) => option(String(i), i + 1 + ' · ' + v.slice(0, 120), String(mapping[k]))).join('')}</select></label>`,
                )
                .join('');
            get('map')
                .querySelectorAll('select')
                .forEach(
                    (el, i) =>
                        (el.onchange = () => {
                            mapping[fields[i]] = Number(el.value);
                            if (fields[i] === 'status') workflow();
                            else if (states.size) preview();
                        }),
                );
            get('preview').hidden = false;
            workflow();
        } catch (e) {
            if (request === generation) info.textContent = errorMessage(e);
        }
    }
    const pasted = get<HTMLTextAreaElement>('paste');
    select('source').onchange = () => {
        hint();
        file.value = '';
        pasted.value = '';
        void read();
    };
    pasted.oninput = () => {
        file.value = '';
        generation++;
        save.disabled = true;
        get('preview').hidden = true;
        info.textContent = '';
    };
    get('check').onclick = () => void read();
    file.onchange = () => {
        pasted.value = '';
        void read();
    };
    select('sep').onchange = get('header').onchange = () => void read();
    select('order').onchange = get('skip').onchange = () => {
        if (!get('preview').hidden && states.size) preview();
    };
    const cancel = get<HTMLButtonElement>('cancel');
    cancel.onclick = () => d.close();
    d.el.oncancel = (e) => {
        if (busy) e.preventDefault();
    };
    d.el.addEventListener('close', () => {
        generation++;
        if (committed) void refresh().catch((e) => toast(errorMessage(e), 'error'));
    });
    save.onclick = async () => {
        if (busy || save.disabled) return;
        busy = true;
        const controls = d.el.querySelectorAll<
            HTMLInputElement | HTMLButtonElement | HTMLSelectElement | HTMLTextAreaElement
        >('input,button,select,textarea');
        controls.forEach((c) => (c.disabled = true));
        const encoder = new TextEncoder();
        try {
            while (committed < ready.length && d.el.open) {
                const batch = ready.slice(committed, committed + 50);
                while (batch.length > 1 && encoder.encode(JSON.stringify(batch)).length > 450000) batch.pop();
                info.textContent = `Saving tasks ${committed + 1}–${committed + batch.length} of ${ready.length}…`;
                await command('records.import', { baseId: base.id, baseVersion: base.version, rows: batch });
                committed += batch.length;
            }
            if (d.el.open) {
                toast(`${committed} ${committed === 1 ? 'task' : 'tasks'} imported into ${base.name}.`);
                d.close();
            }
        } catch (e) {
            info.textContent = `${committed} confirmed saved. ${errorMessage(e)} Check the project and operation history before retrying.`;
            cancel.disabled = false;
            cancel.textContent = 'Close';
        } finally {
            busy = false;
        }
    };
}
