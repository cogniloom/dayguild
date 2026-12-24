import assert from 'node:assert/strict';
import { test } from 'node:test';
import { num, hours, money, markdown, addDays, dayDiff, plainRecord, field } from '../../web/public/assets/ui.js';

test('cached number formatters preserve finite output and label unavailable values', () => {
    for (const value of [0, -12.25, 100000.6, 7.777]) {
        const expected = new Intl.NumberFormat('en-CH', { maximumFractionDigits: 1 }).format(value || 0);
        assert.equal(num(value), expected);
        assert.equal(hours(value), expected + 'h');
        for (const currency of ['CHF', 'EUR', 'USD']) {
            const wanted = new Intl.NumberFormat('en-CH', { style: 'currency', currency, maximumFractionDigits: 0 }).format(value || 0);
            assert.equal(money(value, currency), wanted);
        }
    }
    for (const value of [NaN, null, Infinity]) {
        assert.equal(num(value), 'Restricted');
        assert.equal(hours(value), 'Restricted');
        assert.equal(money(value), 'Restricted');
    }
});

test('Markdown never executes markup from repository content', () => {
    const rendered = markdown('# <script>alert("bad")</script>\n- <img src=x onerror=alert(1)>\n```\n</code><script>bad</script>\n```');
    assert.ok(!rendered.includes('<script>'));
    assert.ok(!rendered.includes('<img '));
    assert.ok(rendered.includes('&lt;script&gt;'));
    assert.ok(rendered.includes('<pre><code>'));
});

test('calendar helpers remain date-only across leap and month boundaries', () => {
    assert.equal(addDays('2024-02-28', 1), '2024-02-29');
    assert.equal(addDays('2026-12-31', 1), '2027-01-01');
    assert.equal(dayDiff('2026-03-28', '2026-03-30'), 2);
});

test('editing copies mutable top-level record collections', () => {
    const original = { assignees: ['one'], tags: ['tag'], fields: { score: 2 } };
    const copy = plainRecord(original);
    copy.assignees.push('two'); copy.tags.push('other'); copy.fields.score = 3;
    assert.deepEqual(original, { assignees: ['one'], tags: ['tag'], fields: { score: 2 } });
});


test('form controls have a unique caption-only accessible label and separate hint', () => {
    const first = field('Manager', '<select name="manager"><option>Ava Chen</option></select>', 'Choose a manager');
    const second = field('Email & name', '<input name="email">');
    const id = first.match(/<span id="([^"]+)">Manager<\/span>/)[1];
    assert.ok(first.includes(`<select aria-labelledby="${id}" aria-describedby="${id}-hint"`));
    assert.ok(first.includes(`<small id="${id}-hint">Choose a manager</small>`));
    assert.ok(!second.includes(`id="${id}"`));
    assert.ok(second.includes('Email &amp; name'));
    const custom = field('Notes', '<textarea aria-labelledby="existing" aria-describedby="existing-hint"></textarea>', 'More context');
    assert.equal((custom.match(/aria-labelledby=/g) || []).length, 1);
    assert.ok(custom.includes('aria-labelledby="existing"'));
});
