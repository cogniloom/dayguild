import assert from 'node:assert/strict';
import { test } from 'node:test';
import { can, canAny, recordCan, isWriter } from '../../web/public/assets/types.js';

test('UI capability checks do not infer access from a workspace role', () => {
    const ctx = { boot: { user: { role: 'admin' }, bases: [{id:'a'}, {id:'b'}], access: {
        workspaceActions: [], baseActions: {a:['bases.read','records.read','records.write'],b:['bases.read','records.read']}
    }}};
    assert.equal(can(ctx, 'bases.write'), false);
    assert.equal(can(ctx, 'records.write', 'b'), false);
    assert.equal(can(ctx, 'records.write', 'unknown'), false);
    assert.equal(can(ctx, 'records.write', 'a'), true);
    assert.equal(canAny(ctx, 'records.write'), true);
    assert.equal(isWriter(ctx), true);
});

test('record-specific decisions override broader UI base capabilities', () => {
    const ctx = { boot: { user: {role:'member'}, bases: [{id:'a'}], access: {
        workspaceActions: [], baseActions: {a:['records.write']}
    }}};
    assert.equal(recordCan(ctx, {baseId:'a',actions:[]}, 'records.write'), false);
    assert.equal(recordCan(ctx, {baseId:'a',actions:['comments.write']}, 'comments.write'), true);
    assert.equal(recordCan(ctx, {baseId:'a',actions:['comments.write']}, 'records.write'), false);
});
