import type { Base, WorkRecord } from './types.js';
import { hiddenField } from './field-access.js';
import { products } from './product-formats.js';

export const fields = ['title', 'description', 'status', 'priority', 'due', 'start', 'kind', 'tags'] as const;
export type Field = (typeof fields)[number];
export type Product = (typeof products)[number];
export type Table = { headers: string[]; rows: string[][] };
export type Mapping = Record<Field, number>;
export type Task = Record<Exclude<Field, 'tags'>, string> & { tags: string[] };
const common: Record<Field, string[]> = {
    title: [
        'title',
        'task',
        'name',
        'summary',
        'issue',
        'subject',
        'task name',
        'card name',
        'item',
        'item name',
        'text',
        'text area 1',
        'action item',
        'issue title',
    ],
    description: [
        'description',
        'body',
        'notes',
        'details',
        'content',
        'task content',
        'task description',
        'card description',
        'text area 2',
    ],
    priority: ['priority', 'importance'],
    status: [
        'status',
        'state',
        'list',
        'progress',
        'section',
        'column',
        'completed',
        'done',
        'list name',
        'task status',
        'issue status',
        'status name',
    ],
    due: [
        'due',
        'due date',
        'due at',
        'deadline',
        'finish date',
        'target date',
        'end date',
        'end',
        'date due',
    ],
    start: ['start', 'start date', 'start at', 'started at', 'start time'],
    kind: ['type', 'kind', 'tracker', 'issue type', 'work item type', 'task type'],
    tags: ['tags', 'labels', 'label', 'categories', 'tag'],
};
const norm = (v: string) =>
    v
        .trim()
        .toLowerCase()
        .replace(/[\s_./-]+/g, '');
const utf8 = new TextEncoder();
const maxRows = 2000;
function checkTable(table: Table): Table {
    if (!table.rows.length)
        throw Error('There are no tasks to import. Check the header setting and the export filters.');
    if (table.rows.length > maxRows || table.headers.length > 150)
        throw Error('Split the file into parts of up to 2,000 tasks and 150 columns.');
    if (table.rows.some((r) => r.length > table.headers.length))
        throw Error('A row has more cells than the header. Check the separator and quoted text.');
    return table;
}

// Parse quoted delimiters, doubled quotes, CRLF and multi-line cells without
// passing imported text to the DOM or spreadsheet formula evaluation.
function delimited(text: string, sep: string, noHeader: boolean): Table {
    const rows: string[][] = [];
    let row: string[] = [],
        value = '',
        quoted = false,
        ended = false;
    for (let i = 0; i <= text.length; i++) {
        const c = i === text.length ? '\n' : text[i];
        if (quoted) {
            if (c === '"' && text[i + 1] === '"') {
                value += '"';
                i++;
            } else if (c === '"') {
                quoted = false;
                ended = true;
            } else value += c;
        } else if (c === sep || c === '\n' || c === '\r') {
            row.push(value.trim());
            value = '';
            ended = false;
            if (row.length > 150)
                throw Error('More than 150 columns. Select another separator or remove unused columns.');
            if (c !== sep) {
                if (row.some(Boolean)) rows.push(row);
                row = [];
                if (rows.length > maxRows + 1) throw Error('Choose a file with at most 2,000 tasks.');
                if (c === '\r' && text[i + 1] === '\n') i++;
            }
        } else if (c === '"' && !value && !ended) quoted = true;
        else if (ended && c.trim())
            throw Error('Unexpected text after a quoted cell. Check the file separator.');
        else value += c;
    }
    if (quoted) throw Error('A quoted cell is missing its closing quote.');
    const headers = noHeader
        ? Array.from({ length: Math.max(...rows.map((r) => r.length), 0) }, (_, i) => 'Column ' + (i + 1))
        : rows.shift() || [];
    return checkTable({ headers, rows });
}
function cell(v: unknown): string {
    if (Array.isArray(v))
        return v
            .map((x) =>
                typeof x === 'object' && x !== null ? String(x.name ?? x.title ?? '') : String(x ?? ''),
            )
            .join(', ');
    if (v && typeof v === 'object') {
        const x = v as Record<string, unknown>;
        return String(x.name ?? x.title ?? x.label ?? '');
    }
    return String(v ?? '').trim();
}
function fromJSON(text: string, id: string): Table {
    let o;
    try {
        o = JSON.parse(text);
    } catch {
        throw Error('Choose a valid JSON export, without markdown or surrounding text.');
    }
    let list = Array.isArray(o)
        ? o
        : (o?.issues ??
          o?.items ??
          o?.data?.issues ??
          o?.data?.items ??
          o?.data ??
          o?.records ??
          o?.tasks ??
          o?.results);
    if (id === 'trello' && Array.isArray(o?.cards) && Array.isArray(o?.lists)) {
        const lists = new Map<string, string>(
            o.lists
                .filter((l: { closed: boolean }) => !l.closed)
                .map((l: { id: string; name: string }) => [l.id, l.name]),
        );
        list = o.cards
            .filter((c: { closed: boolean; idList: string }) => !c.closed && lists.has(c.idList))
            .map(
                (c: {
                    name: string;
                    desc: string;
                    idList: string;
                    due: string;
                    start: string;
                    labels: unknown;
                }) => ({
                    'Card Name': c.name,
                    'Card Description': c.desc,
                    'List Name': lists.get(c.idList),
                    'Due Date': c.due,
                    'Start Date': c.start,
                    Labels: c.labels,
                }),
            );
    }
    if (
        !Array.isArray(list) ||
        list.length > maxRows ||
        list.some((r) => !r || typeof r !== 'object' || Array.isArray(r))
    )
        throw Error('Choose a JSON array with up to 2,000 issue objects, or a supported export.');
    const keys = new Set<string>();
    for (const obj of list)
        for (const k of Object.keys(obj)) {
            keys.add(k);
            if (keys.size > 150) throw Error('Too many fields. Export a smaller selection.');
        }
    const headers = [...keys];
    return checkTable({
        headers,
        rows: list.map((obj) => headers.map((k) => (Object.hasOwn(obj, k) ? cell(obj[k]) : ''))),
    });
}
function fromMarkdown(text: string): Table {
    const rows: string[][] = [];
    let fence = '';
    for (const line of text.split(/\r?\n/)) {
        const marker = line.trimStart().match(/^([~]{3,}|[\x60]{3,})/)?.[1];
        if (marker) {
            if (!fence) fence = marker;
            else if (marker.startsWith(fence)) fence = '';
            continue;
        }
        if (fence) continue;
        const m = line.match(/^\s*(?:[-*+]|\d+[.)])\s+\[([ xX])\]\s+(.+)$/);
        if (m) rows.push([m[2].trim(), m[1] === ' ' ? 'Backlog' : 'Done']);
    }
    return checkTable({ headers: ['Title', 'Status'], rows });
}
export function parseFile(
    source: Product,
    text: string,
    filename: string,
    sep = '',
    noHeader = false,
): Table {
    text = text.replace(/^\uFEFF/, '');
    if (text.includes('\0')) throw Error('Save the text as UTF-8 before importing.');
    if (/\.(xlsx?|zip)$/i.test(filename))
        throw Error('Extract the archive or save the task worksheet as CSV UTF-8 first.');
    if (/\.json$/i.test(filename)) return fromJSON(text, source.id);
    if (/\.md$/i.test(filename)) return fromMarkdown(text);
    const first = text.split(/\r?\n/, 1)[0].replace(/"([^"]|"")*"/g, '');
    const count = (d: string) => first.split(d).length;
    const delimiter =
        sep || (/\.tsv$/i.test(filename) ? '\t' : [',', '\t', ';'].sort((a, b) => count(b) - count(a))[0]);
    const table = delimited(text, delimiter, noHeader);
    if (source.id === 'asana') {
        const completed = table.headers.findIndex((v) => norm(v) === 'completedat');
        const section = table.headers.findIndex((v) => norm(v) === 'sectioncolumn');
        if (completed >= 0) {
            table.rows.forEach((row) => {
                row[table.headers.length] = row[completed] ? 'Done' : row[section] || 'Backlog';
            });
            table.headers.push('Asana progress');
        }
    }
    return table;
}
export function mapColumns(product: Product, headers: string[]): Mapping {
    const names = headers.map(norm);
    return Object.fromEntries(
        fields.map((f, i) => {
            const aliases = [product.columns[i], ...common[f]];
            if (f === 'status' && product.id === 'asana') aliases.unshift('Asana progress');
            if (f === 'title') aliases.push('Column 1');
            const index = aliases.map((alias) => names.indexOf(norm(alias))).find((k) => k >= 0);
            return [f, index ?? -1];
        }),
    ) as Mapping;
}
export function mapStatus(b: Base, raw: string) {
    const value = norm(raw);
    const direct = b.statuses.find((s) => value && (norm(s.id) === value || norm(s.name) === value));
    if (direct) return direct.id;
    const group = /^(closed|completed?|resolved|verified|finished|true|100%|merged|shipped|fixed)$/.test(
        value,
    )
        ? 'done'
        : /^(doing|started|working|inreview|reviewing|inprogress|ongoing|testing|50%)$/.test(value)
          ? 'active'
          : 'todo';
    return (b.statuses.find((s) => s.category === group) || b.statuses[0]).id;
}
function dateValue(value: string, order: string): string {
    if (!value) return '';
    let date = value.match(/^(\d{4}-\d\d-\d\d)(?:[T ].*)?$/)?.[1];
    const m = value.match(/^(\d{1,2})[/.-](\d{1,2})[/.-](\d{4})(?:[ T].*)?$/);
    if (m && order)
        date =
            m[3] +
            '-' +
            m[order === 'mdy' ? 1 : 2].padStart(2, '0') +
            '-' +
            m[order === 'mdy' ? 2 : 1].padStart(2, '0');
    if (!date || !Number.isFinite(Date.parse(date)) || new Date(date).toISOString().slice(0, 10) !== date)
        throw Error('Check the date format or unmap the date column.');
    return date;
}
export function toTask(
    row: string[],
    map: Mapping,
    base: Base,
    statuses: Map<string, string>,
    order: string,
    product: Product,
): Task {
    const get = (k: Field) => (row[map[k]] || '').trim();
    const title = get('title'),
        description = get('description');
    if (!title || utf8.encode(title).length > 240) throw Error('A title of 1–240 UTF-8 bytes is required.');
    if (utf8.encode(description).length > 100000 || description.includes('\0') || title.includes('\0'))
        throw Error('Check the length or encoding of the text.');
    const rawTags = get('tags');
    const tags = [
        ...new Set(
            rawTags
                .split(/[,;|]/)
                .map((s) => s.trim())
                .filter(Boolean),
        ),
    ];
    if (tags.length > 30 || tags.some((s) => utf8.encode(s).length > 80))
        throw Error('Use up to 30 tags of 80 UTF-8 bytes each.');
    const start = dateValue(get('start'), order),
        due = dateValue(get('due'), order);
    if (start && due && start > due) throw Error('Start date is after the due date.');
    const sourcePriority = norm(
        product.id === 'azure-devops' ? get('priority').replace(/^([1-4])\s+.*$/, '$1') : get('priority'),
    );
    const priority = /^(urgent|highest|critical|blocker|immediate|1|p0)$/.test(sourcePriority)
        ? 'urgent'
        : /^(high|important|2|p1)$/.test(sourcePriority)
          ? 'high'
          : /^(low|lowest|minor|trivial|4|p3)$/.test(sourcePriority)
            ? 'low'
            : 'normal';
    const kind =
        base.types.find((t) => norm(t) === norm(get('kind'))) ||
        (base.types.includes('task') ? 'task' : base.types[0]);
    const status = statuses.get(get('status')) || mapStatus(base, get('status'));
    return { title, description, kind, priority, status, start, due, tags };
}
function spreadsheetCell(text: string) {
    const safe = /^[\s\u0000-\u001f]*[=+@\-＝＋－＠]/.test(text) ? "'" + text : text;
    return '"' + safe.replaceAll('"', '""') + '"';
}
export function exportFor(product: Product, records: WorkRecord[], bases: Base[]) {
    const data = records.map((record) =>
        fields.map((k) => {
            if (hiddenField(record.fieldAccess, k)) return '';
            if (k === 'status')
                return (
                    bases.find((b) => b.id === record.baseId)?.statuses.find((s) => s.id === record.status)
                        ?.name ||
                    record.status ||
                    ''
                );
            if (k === 'tags') return record.tags?.join('; ') || '';
            return record[k] || '';
        }),
    );
    if (product.format === 'json')
        return JSON.stringify(
            data.map((row) =>
                Object.fromEntries(
                    product.columns.map((k, i) => [
                        k,
                        k === 'labels' ? row[i].split('; ').filter(Boolean) : row[i],
                    ]),
                ),
            ),
            null,
            2,
        );
    if (product.format === 'md')
        return (
            data
                .map((row, i) => {
                    const done =
                        bases
                            .find((b) => b.id === records[i].baseId)
                            ?.statuses.some((s) => s.id === records[i].status && s.category === 'done') &&
                        !!row[2];
                    const plain = (s: string) => s.replace(/[\r\n]+/g, ' ').replace(/([\\\[\]<>!])/g, '\\$1');
                    return (
                        '- [' +
                        (done ? 'x' : ' ') +
                        '] ' +
                        plain(row[0]) +
                        (row[4] ? '\n    Due ' + row[4] : '') +
                        (row[1] ? '\n    ' + plain(row[1]) : '')
                    );
                })
                .join('\n') + '\n'
        );
    return (
        '\uFEFF' +
        [product.columns, ...data]
            .map((row) => row.map(spreadsheetCell).join(product.format === 'tsv' ? '\t' : ','))
            .join('\r\n')
    );
}
