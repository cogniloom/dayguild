import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, existsSync } from 'node:fs';
import { products } from '../public/assets/product-formats.js';
import { parseFile, mapColumns, toTask, exportFor } from '../public/assets/transfers.js';

const base = {
    id: 'checkout',
    types: ['task', 'bug'],
    statuses: [
        { id: 'open', name: 'Backlog', category: 'todo' },
        { id: 'working', name: 'In progress', category: 'active' },
        { id: 'resolved', name: 'Done', category: 'done' },
    ],
};
const record = {
    baseId: base.id,
    title: 'Review the rollout plan',
    description: 'Ask “why”,\nthen review',
    status: 'working',
    priority: 'high',
    kind: 'task',
    tags: ['launch', 'pilot'],
    start: '2027-03-17',
    due: '2027-03-22',
};
const profile = (id) => products.find((p) => p.id === id);
const convert = (id, content, ext = 'csv', order = '', noHeader = false) => {
    const product = profile(id),
        { headers, rows } = parseFile(product, content, 'example.' + ext, '', noHeader);
    const mapping = mapColumns(product, headers);
    return rows.map((row) => toTask(row, mapping, base, new Map(), order, product));
};

test('unique product formats cover the full comparison set plus three agent tools', () => {
    assert.equal(new Set(products.map((p) => p.id)).size, 23);
    for (const id of ['paperclip', 'multica', 'vibe-kanban', 'github', 'linear']) assert.ok(profile(id));
});
for (const p of products)
    test('task mapping, exported file and starter for ' + p.name, () => {
        const file = exportFor(p, [record], [base]);
        const [row] = convert(p.id, file, p.format);
        assert.equal(row.title, record.title);
        if (p.format !== 'md') {
            for (const field of ['description', 'due', 'priority', 'status', 'start', 'kind', 'tags'])
                assert.deepEqual(row[field], record[field], field);
        }
        const example = new URL(
            '../../marketing/docs/migrate/' + p.id + '/' + p.id + '-example.' + p.format,
            import.meta.url,
        );
        // Standalone frontend tests also run before the marketing generator in a clean checkout.
        if (existsSync(example)) {
            const [starter] = convert(p.id, readFileSync(example, 'utf8'), p.format);
            assert.equal(starter.title, record.title);
        }
    });
test('Trello JSON reads active cards and list names and ignores archived lists', () => {
    const input = {
        lists: [
            { id: 'one', name: 'Doing' },
            { id: 'old', closed: true },
        ],
        cards: [
            {
                idList: 'one',
                name: 'Live',
                desc: 'quoted',
                labels: [{ name: 'priority' }],
                due: '2027-01-03T02:30:00Z',
            },
            { idList: 'one', name: 'Old', closed: true },
            { idList: 'old', name: 'Archived' },
        ],
    };
    const rows = convert('trello', JSON.stringify(input), 'json');
    assert.equal(rows.length, 1);
    assert.equal(rows[0].status, 'working');
    assert.equal(rows[0].due, '2027-01-03');
    assert.deepEqual(rows[0].tags, ['priority']);
});
test('common export variations and localized dates', () => {
    assert.equal(
        convert(
            'jira',
            '\ufeffSummary;Due date;Issue Type\r\n"Pilot; ""go""";03/04/2027;Bug',
            'csv',
            'dmy',
        )[0].due,
        '2027-04-03',
    );
    assert.equal(
        convert('asana', 'Name,Completed At,Section/Column\nFinish,2026-03-02,In progress')[0].status,
        'resolved',
    );
    assert.equal(convert('miro', 'First note\nSecond note', 'csv', '', true).length, 2);
    assert.equal(convert('obsidian', '~~~\n- [x] hidden\n~~~\n- [X] Very done', 'md')[0].status, 'resolved');
    assert.equal(
        convert('paperclip', '{"data":{"issues":[{"title":"Test","status":"in_progress"}]}}', 'json')[0]
            .status,
        'working',
    );
    assert.equal(
        convert('multica', '{"items":[{"title":"Issue","status":{"name":"Done"}}]}', 'json')[0].status,
        'resolved',
    );
    assert.equal(convert('github', 'Title\tStatus\tLabels\nIssue\tDone\ta; b', 'tsv')[0].status, 'resolved');
});
test('invalid files and bad dates fail before sending', () => {
    for (const value of [
        'Name\n"Bad',
        'Name\nbad,row',
        'Not title\nfoo',
        'Title,Due\nbad,2027-02-29',
        'Title\n' + 'ü'.repeat(121),
        'Name\n' + 'name\n'.repeat(2001),
    ])
        assert.throws(() => convert('asana', value));
    assert.throws(() => convert('clickup', 'Test', 'xlsx'));
    assert.throws(() => convert('trello', '{}', 'json'));
});
test('spreadsheet exports neutralize formula-like values and honor field restrictions', () => {
    for (const p of products) {
        const body = exportFor(
            p,
            [
                {
                    ...record,
                    title: '  =HYPERLINK("example")',
                    description: 'restricted text',
                    fieldAccess: { hidden: ['description', 'due'], writable: [] },
                },
            ],
            [base],
        );
        assert.doesNotMatch(body, /restricted text|2027-03-22/);
        if (['csv', 'tsv'].includes(p.format)) assert.ok(body.includes("'  =HYPERLINK"), p.id);
    }
});
