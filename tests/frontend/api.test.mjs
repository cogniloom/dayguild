import assert from 'node:assert/strict';
import { afterEach, test } from 'node:test';
import { ApiError, command, login, logout, request } from '../../web/public/assets/api.js';

const originalFetch = globalThis.fetch;
const originalWindow = globalThis.window;
afterEach(() => { globalThis.fetch = originalFetch; globalThis.window = originalWindow; });
const response = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } });

test('success, CSRF propagation and command escaping', async () => {
    globalThis.fetch = async () => response({ user: { id: 'one' }, csrf: 'test-csrf' });
    assert.equal((await login('person@example.test', 'password')).id, 'one');
    globalThis.fetch = async (path, options) => {
        assert.equal(path, '/api/v1/commands/records%2Fquery');
        assert.equal(options.headers['X-CSRF-Token'], 'test-csrf');
        assert.equal(options.credentials, 'same-origin');
        assert.equal(options.body, '{"search":"query"}');
        return response({ total: 1 });
    };
    assert.equal((await command('records/query', { search: 'query' })).total, 1);
    globalThis.fetch = async () => response({ ok: true });
    await logout();
});

test('null and non-string error envelopes stay typed', async () => {
    for (const value of [null, [], 7, 'oops', { error: {} }, { error: false }]) {
        globalThis.fetch = async () => response(value, 403);
        await assert.rejects(request('/api/test'), error => error instanceof ApiError && error.status === 403 && error.message === 'Request failed (403).');
    }
    globalThis.fetch = async () => response({ error: 'Permission denied.' }, 403);
    await assert.rejects(request('/api/test'), /Permission denied/);
});

test('network and response-body failures have actionable errors without retries', async () => {
    for (const fail of ['fetch', 'body']) {
        let calls = 0;
        globalThis.fetch = async () => {
            calls++;
            if (fail === 'fetch') throw new TypeError('Network failure');
            return { status: 200, text: async () => { throw new TypeError('Body interrupted'); } };
        };
        await assert.rejects(request('/api/change', 'POST', {}), error => error instanceof ApiError && error.status === 0 && /Check the current state/.test(error.message));
        assert.equal(calls, 1);
    }
});

test('aborts propagate from fetch and body reading unchanged', async () => {
    const abort = new DOMException('Cancelled', 'AbortError');
    for (const fail of ['fetch', 'body']) {
        globalThis.fetch = async () => {
            if (fail === 'fetch') throw abort;
            return { status: 200, text: async () => { throw abort; } };
        };
        await assert.rejects(request('/api/test'), error => error === abort);
    }
});

test('401 invalidates session even for malformed proxy response', async () => {
    let expired = 0;
    globalThis.window = new EventTarget();
    window.addEventListener('session-expired', () => expired++);
    globalThis.fetch = async () => response({ user: { id: 'one' }, csrf: 'old-token' });
    await login('user@example.test', 'password');
    globalThis.fetch = async () => new Response('<html>Unauthorized</html>', { status: 401 });
    await assert.rejects(request('/api/protected'), error => error instanceof ApiError && error.status === 401);
    assert.equal(expired, 1);
    await assert.rejects(request('/api/auth/login', 'POST', {}));
    assert.equal(expired, 1);
    globalThis.fetch = async (_path, options) => {
        assert.equal(options.headers['X-CSRF-Token'], undefined);
        return response({});
    };
    await request('/api/next', 'POST', {});
});

test('empty success is handled, malformed JSON is reported', async () => {
    globalThis.fetch = async () => new Response(null, { status: 204 });
    assert.deepEqual(await request('/api/test'), {});
    globalThis.fetch = async () => new Response('{');
    await assert.rejects(request('/api/test'), error => error instanceof ApiError && /unexpected response/.test(error.message));
});

test('local serialization errors do not masquerade as network failures', async () => {
    const data = {}; data.self = data;
    globalThis.fetch = async () => { assert.fail('must not send invalid data'); };
    await assert.rejects(request('/api/test', 'POST', data), error => error instanceof TypeError && !(error instanceof ApiError));
});

test('tracked command retries a lost response once with identical request and body', async () => {
    let calls=0, first;
    globalThis.fetch=async(path,options)=>{
        assert.equal(path,'/api/v1/commands/requests.execute');
        const payload=JSON.parse(options.body);
        assert.equal(payload.operation,'records.save');
        assert.match(payload.requestId,/^[a-f0-9-]{36}$/);
        if(calls++===0){first=options.body;throw new TypeError('Lost response after commit');}
        assert.equal(options.body,first);
        return response({receipt:{id:'receipt'},replayed:true,resultState:'current',result:{id:'existing'}});
    };
    assert.equal((await command('records.save',{title:'Only once'})).id,'existing');
    assert.equal(calls,2);
});

test('tracked retry remains bounded and exposes its lookup ID on uncertainty',async()=>{
    let calls=0;
    globalThis.fetch=async()=>{calls++;throw new TypeError('Offline');};
    await assert.rejects(command('comments.create',{recordId:'one',body:'hello'}),e=>e instanceof ApiError && e.status===0 && /Operation history.*request [a-f0-9-]{36}/.test(e.message));
    assert.equal(calls,2);
});

test('tracked commands never retry authorization failures, conflicts or aborts',async()=>{
    for(const status of [401,403,409]){
        globalThis.window=new EventTarget();let calls=0;
        globalThis.fetch=async()=>{calls++;return response({error:'Denied'},status);};
        await assert.rejects(command('records.save',{}));assert.equal(calls,1);
    }
    let calls=0;const abort=new DOMException('Cancelled','AbortError');
    globalThis.fetch=async()=>{calls++;throw abort;};
    await assert.rejects(command('records.save',{}),e=>e===abort);assert.equal(calls,1);
});

test('tracked command does not retry under a changed login',async()=>{
    let calls=0;
    globalThis.fetch=async(path)=>{
        if(path==='/api/auth/login')return response({user:{id:'another'},csrf:'new-csrf'});
        calls++;await login('another@example.test','password');throw new TypeError('Lost old response');
    };
    await assert.rejects(command('records.save',{}));assert.equal(calls,1);
});

test('security writes stay outside generic replay',async()=>{
    let calls=0;globalThis.fetch=async(path)=>{assert.equal(path,'/api/v1/commands/security.password');calls++;throw new TypeError('Offline');};
    await assert.rejects(command('security.password',{}));assert.equal(calls,1);
});

test('tracked response cannot flow into a replacement session',async()=>{
    globalThis.fetch=async(path)=>{
        if(path==='/api/auth/login')return response({user:{id:'another'},csrf:'new-csrf'});
        await login('another@example.test','password');
        return response({receipt:{id:'receipt'},replayed:false,resultState:'committed',result:{id:'old-user-object'}});
    };
    await assert.rejects(command('records.save',{}),e=>e instanceof ApiError&&e.status===409&&/session changed/.test(e.message));
});
