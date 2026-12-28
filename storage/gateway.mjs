// One dedicated Worker and private RESULTS bucket per project. This Worker
// never accepts a caller-selected storage key or a caller-selected callback.
const objectPattern = /^dayguild\/v1\/[0-9a-f]{24}\/[\w-]{1,100}\/[a-f0-9]{24}\/[a-f0-9]{24}$/;
const partSize = 16 * 1024 * 1024;
const encode = value => new TextEncoder().encode(value);
const hex = data => Array.from(new Uint8Array(data), b => b.toString(16).padStart(2, '0')).join('');
const bytes = value => Uint8Array.from(value.match(/../g), x => parseInt(x, 16));
const denied = (status = 403) => new Response(null, {status, headers: {'cache-control': 'no-store'}});
const reply = value => Response.json(value, {headers: {'cache-control': 'no-store'}});
const mime = {
    png: 'image/png', jpg: 'image/jpeg', jpeg: 'image/jpeg', webp: 'image/webp',
    mp4: 'video/mp4', webm: 'video/webm', mp3: 'audio/mpeg', m4a: 'audio/mp4',
    wav: 'audio/wav', ogg: 'audio/ogg', diff: 'text/plain', txt: 'text/plain', patch: 'text/plain',
};
async function authorize(url, key, token) {
    if (!token || token.length > 3072 || !/^[\w-]+\.[0-9a-f]{64}$/.test(token)) return;
    const [payload, signature] = token.split('.');
    if (!await crypto.subtle.verify('HMAC', key, bytes(signature), encode('link\n' + payload))) return;
    const raw = atob(payload.replace(/-/g, '+').replace(/_/g, '/'));
    const grant = JSON.parse(new TextDecoder().decode(Uint8Array.from(raw, c => c.charCodeAt(0))));
    if (grant.aud !== url.origin || !Number.isSafeInteger(grant.exp) || grant.exp * 1000 <= Date.now() ||
        !Number.isSafeInteger(grant.size) || grant.size < 1 || grant.size > 16 * 1024 ** 3 ||
        !/^[0-9a-f]{64}$/.test(grant.sha256) ||
        !objectPattern.test(grant.key) ||
        grant.guild !== grant.key.split('/')[2]) return;
    return grant;
}

async function confirm(env, key, grant, object) {
    if (object.size !== grant.size) return denied(409);
    // R2 verifies a single PUT inline. Multipart ETags are not whole-file
    // checksums. Stream the completed object through a digest in the owner's
    // account before signing its exact version. No buffering on the app.
    let digest = object.checksums?.sha256;
    if (!digest) {
        const stream = new crypto.DigestStream('SHA-256');
        const copy = await env.RESULTS.get(grant.key);
        if (!copy || copy.version !== object.version) return denied(409);
        await copy.body.pipeTo(stream);
        digest = await stream.digest;
    }
    if (hex(digest) !== grant.sha256 || !/^[\w-]{1,100}$/.test(object.version)) return denied(409);
    const msg = ['receipt', grant.key, grant.size, grant.sha256, object.version].join('\n');
    return reply({receipt: object.version + '.' + hex(await crypto.subtle.sign('HMAC', key, encode(msg)))});
}

async function upload(request, url, env, key, grant) {
    const action = url.searchParams.get('action') || '';
    const bucket = env.RESULTS;
    const existing = await bucket.head(grant.key);
    if (action === 'status' && request.method === 'POST') {
        return existing ? confirm(env, key, grant, existing) : reply({receipt: ''});
    }
    if (existing) return denied(409);
    const length = Number(request.headers.get('content-length'));
    if (grant.size <= partSize) {
        if (action || request.method !== 'PUT' || length !== grant.size) return denied(400);
        const object = await bucket.put(grant.key, request.body, {
            onlyIf: {etagDoesNotMatch: '*'}, sha256: grant.sha256,
        });
        return object ? confirm(env, key, grant, object) : denied(409);
    }
    if (action === 'create' && request.method === 'POST') {
        const upload = await bucket.createMultipartUpload(grant.key);
        return reply({uploadId: upload.uploadId});
    }
    const id = url.searchParams.get('uploadId');
    if (!id || id.length > 1024) return denied(400);
    const count = Math.ceil(grant.size / partSize);
    const upload = bucket.resumeMultipartUpload(grant.key, id);
    if (action === 'part' && request.method === 'PUT') {
        const n = Number(url.searchParams.get('partNumber'));
        if (!Number.isInteger(n) || n < 1 || n > count ||
            length !== Math.min(partSize, grant.size - (n - 1) * partSize)) return denied(400);
        const part = await upload.uploadPart(n, request.body);
        return reply({etag: part.etag});
    }
    if (action === 'complete' && request.method === 'POST') {
        if (length < 1 || length > 640 * 1024) return denied(400);
        const {parts} = await request.json();
        if (!Array.isArray(parts) || parts.length !== count ||
            !parts.every((p, i) => p?.partNumber === i + 1 && typeof p.etag === 'string' && p.etag.length <= 512)) {
            return denied(400);
        }
        const object = await upload.complete(parts);
        return confirm(env, key, grant, object);
    }
    return denied(400);
}

function getRange(value, size) {
    const match = /^bytes=(\d*)-(\d*)$/.exec(value);
    if (!match || (!match[1] && !match[2])) return;
    const offset = match[1] ? Number(match[1]) : Math.max(0, size - Number(match[2]));
    const end = match[1] && match[2] ? Math.min(Number(match[2]), size - 1) : size - 1;
    if (!Number.isSafeInteger(offset) || offset > end) return;
    return {offset, length: end - offset + 1};
}

async function download(request, env, grant, token, origin) {
    if (request.method !== 'GET' && request.method !== 'HEAD') return denied(405);
    // Never use cookies, caller-provided endpoints or redirects for this check.
    const response = await fetch(origin + '/guild/results/verify', {
        method: 'POST', redirect: 'manual', headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({guildId: grant.guild, token}),
    });
    if (response.status !== 204) return denied();
    if (!/^[\w][\w .-]{0,159}$/.test(grant.name)) return denied();
    const rawRange = request.headers.get('range');
    const range = rawRange && getRange(rawRange, grant.size);
    if (rawRange && !range) return new Response(null, {status: 416, headers: {'Content-Range': 'bytes */' + grant.size}});
    const head = request.method === 'HEAD';
    const obj = head ? await env.RESULTS.head(grant.key) : await env.RESULTS.get(grant.key, range ? {range} : {});
    if (!obj || obj.version !== grant.version || obj.size !== grant.size) return denied(404);
    const type = mime[grant.name.split('.').pop().toLowerCase()];
    const attachment = grant.download || !type || grant.kind === 'source' || grant.kind === 'build';
    const headers = new Headers({
        'Content-Type': attachment ? 'application/octet-stream' : type,
        'Content-Disposition': (attachment ? 'attachment' : 'inline') + '; filename="' + grant.name + '"',
        'Content-Length': String(range ? range.length : obj.size),
        'Accept-Ranges': 'bytes', 'Cache-Control': 'private, no-store', 'Referrer-Policy': 'no-referrer',
        'Content-Security-Policy': "default-src 'none'; sandbox", 'X-Content-Type-Options': 'nosniff',
        'Access-Control-Allow-Origin': origin, 'Access-Control-Expose-Headers': 'Content-Range, Accept-Ranges',
        'Vary': 'Origin',
    });
    if (range) headers.set('Content-Range', 'bytes ' + range.offset + '-' + (range.offset + range.length - 1) + '/' + obj.size);
    return new Response(head ? null : obj.body, {status: range ? 206 : 200, headers});
}

// Disabled unless the bucket owner sets BOTH variables and a cron trigger.
// Advance a small, bounded page even if the first page is entirely pinned.
// The app atomically withdraws the revision before authorizing each deletion.
async function sweep(env, scheduledTime) {
    const days = Number(env.RESULTS_RETENTION_DAYS);
    const origin = env.DAYGUILD_ORIGIN || 'https://app.dayguild.com';
    const aud = env.RESULTS_ORIGIN;
    if (!Number.isInteger(days) || days < 7 || days > 3650 ||
        !/^https:\/\/[a-z0-9.-]+$/.test(origin) || !/^https:\/\/[a-z0-9-]+\.[a-z0-9-]+\.workers\.dev$/.test(aud) ||
        !/^[a-f0-9]{64}$/.test(env.RESULTS_SIGNING_KEY)) return;
    const secret = await crypto.subtle.importKey('raw', bytes(env.RESULTS_SIGNING_KEY),
        {name:'HMAC', hash:'SHA-256'}, false, ['sign']);
    const cursor = 'dayguild/cleanup-cursor';
    const state = await env.RESULTS.get(cursor);
    const after = state && state.size < 512 ? await state.text() : '';
    const page = await env.RESULTS.list({prefix:'dayguild/v1/', limit:12, ...(after && {startAfter:after})});
    for (const object of page.objects) {
        const {key,version} = object;
        if (!objectPattern.test(key) || object.uploaded.getTime() > scheduledTime - days*86400000) continue;
        const guild = key.split('/')[2];
        const grant = {mode:'expire', guild, aud, key, version, days, exp:Math.floor(Date.now()/1000)+60};
        const payload = btoa(JSON.stringify(grant)).replaceAll('+','-').replaceAll('/','_').replace(/=+$/,'');
        const token = payload+'.'+hex(await crypto.subtle.sign('HMAC',secret,encode('expire\n'+payload)));
        const response = await fetch(origin+'/guild/results/verify', {
            method:'POST', redirect:'manual', headers:{'Content-Type':'application/json'},
            body:JSON.stringify({guildId:guild,token}),
        });
        if (response.status === 204 && (await env.RESULTS.head(key))?.version === version) {
            await env.RESULTS.delete(key);
        } else {
            await response.body?.cancel();
        }
    }
    await env.RESULTS.put(cursor, page.truncated && page.objects.length ? page.objects.at(-1).key : '');
}

export default {
    async scheduled(controller, env) {
        await sweep(env, controller.scheduledTime);
    },
    async fetch(request, env) {
        try {
            const url = new URL(request.url);
            const origin = env.DAYGUILD_ORIGIN || 'https://app.dayguild.com';
            if (url.pathname !== '/v1/file' || !/^https:\/\/[a-z0-9.-]+$/.test(origin) ||
                !/^[a-f0-9]{64}$/.test(env.RESULTS_SIGNING_KEY)) return denied();
            const key = await crypto.subtle.importKey('raw', bytes(env.RESULTS_SIGNING_KEY),
                {name: 'HMAC', hash: 'SHA-256'}, false, ['verify', 'sign']);
            const token = url.searchParams.get('t');
            const grant = await authorize(url, key, token);
            if (!grant) return denied();
            const caller = request.headers.get('origin');
            if (caller && caller !== origin) return denied();
            if (grant.mode === 'write' && !caller) return await upload(request, url, env, key, grant);
            if (grant.mode === 'read') return await download(request, env, grant, token, origin);
            return denied();
        } catch {
            // URLs contain short-lived authorizations. Never log the request.
            return denied(502);
        }
    },
};
