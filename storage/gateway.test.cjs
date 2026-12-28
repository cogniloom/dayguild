const {test} = require('node:test');
const assert = require('node:assert/strict');
const {randomBytes, createHash, createHmac} = require('node:crypto');
const {Miniflare, Response, convertV4MiniflareOptions} = require('miniflare');
const {join} = require('node:path');
const secret = randomBytes(32);
const sign = msg => createHmac('sha256', secret).update(msg).digest('hex');
const digest = data => createHash('sha256').update(data).digest('hex');
const guild = 'b'.repeat(24);
const aud = 'https://storage.example.workers.dev';
const origin = 'https://app.dayguild.com';
const url = grant => {
    const body = Buffer.from(JSON.stringify(grant)).toString('base64url');
    return aud + '/v1/file?t=' + body + '.' + sign('link\n' + body);
};
const options = (method, body) => ({method, body, headers: body ? {'content-length':String(Buffer.byteLength(body))} : {}});
test('private R2 gateway verifies contents, range reads and live revocation', async t => {
    let enabled = true, checks = 0;
    const mf = new Miniflare(convertV4MiniflareOptions({
        modules: true, scriptPath: join(__dirname, 'gateway.mjs'), compatibilityDate:'2025-11-01',
        r2Buckets: ['RESULTS'], bindings: {RESULTS_SIGNING_KEY:secret.toString('hex')},
        outboundService: async req => {
            assert.equal(req.url, origin + '/guild/results/verify');
            assert.equal(req.headers.get('Cookie'), null);
            const payload = await req.json();
            assert.equal(payload.guildId, guild);
            assert.ok(payload.token);
            checks++;
            return new Response(null, {status:enabled ? 204 : 403});
        },
    }));
    t.after(() => mf.dispose());
    for (const size of [100, 16*1024*1024+53]) {
        const data = Buffer.alloc(size,7);
        const key = 'dayguild/v1/' + guild + '/project/' + 'd'.repeat(24) + '/' + randomBytes(12).toString('hex');
        const grant = {mode:'write', guild, aud, key, size, sha256:digest(data), exp:Math.floor(Date.now()/1000)+100};
        const target = url(grant);
        const send = async (target, method, body, expected=200) => {
            const response = await mf.dispatchFetch(target, options(method,body));
            assert.equal(response.status, expected, method+' '+(new URL(target).searchParams.get('action')||'file'));
            if (expected===200) return response.json();
        };
        await send(target+'x','POST',null,403);
        await send(target,'GET',null,400);
        assert.equal((await send(target+'&action=status','POST')).receipt,'');
        let receipt;
        if(size===100){
            await send(target,'PUT',data.subarray(0,20),400);
            receipt = (await send(target,'PUT',data)).receipt;
            await send(target,'PUT',data,409);
        } else {
            const {uploadId} = await send(target+'&action=create','POST');
            const part = target+'&action=part&uploadId='+encodeURIComponent(uploadId)+'&partNumber=';
            const a = await send(part+'1','PUT',data.subarray(0,16*1024*1024));
            const b = await send(part+'2','PUT',data.subarray(16*1024*1024));
            const parts = [{partNumber:1,etag:a.etag},{partNumber:2,etag:b.etag}];
            receipt = (await send(target+'&action=complete&uploadId='+encodeURIComponent(uploadId),'POST',JSON.stringify({parts}))).receipt;
        }
        assert.equal((await send(target+'&action=status','POST')).receipt,receipt);
        const [version,sig]=receipt.split('.');
        assert.equal(sig,sign(['receipt',key,size,grant.sha256,version].join('\n')));
        const read={...grant,mode:'read',version,kind:'video',name:'test.mp4',proof:'browser'};
        const link=url(read);
        enabled=true;
        assert.equal((await mf.dispatchFetch(link,{headers:{Origin:'https://unrelated.test'}})).status,403);
        assert.equal((await mf.dispatchFetch(link,{headers:{Range:'bytes=90000000-'}})).status,416);
        await send(url({...grant,sha256:'f'.repeat(64)})+'&action=status','POST',null,409);
        const range=await mf.dispatchFetch(link,{headers:{Range:'bytes=10-16',Origin:origin}});
        assert.equal(range.status,206);
        assert.equal(range.headers.get('content-range'),'bytes 10-16/'+size);
        assert.equal(range.headers.get('access-control-allow-origin'),origin);
        assert.deepEqual(Buffer.from(await range.arrayBuffer()),data.subarray(10,17));
        assert.equal((await mf.dispatchFetch(link,{method:'HEAD'})).status,200);
        const resp = await mf.dispatchFetch(link);
        assert.equal(resp.status,200);
        assert.equal(resp.headers.get('content-type'),'video/mp4');
        assert.equal(digest(Buffer.from(await resp.arrayBuffer())),grant.sha256);
        await send(url({...read,exp:1}),'GET',null,403);
        await send(url({...read,version:'wrong'}),'GET',null,404);
        enabled=false;
        await send(link,'GET',null,403);
        assert.ok(checks>=5);
    }
});

test('cleanup waits for age, signed withdrawal and a matching version, skips other keys',async t=>{
    const decisions=[];
    const prefix='dayguild/v1/'+guild+'/project/'+'a'.repeat(24)+'/';
    const old=prefix+'1'.repeat(24), pinned=prefix+'2'.repeat(24), unknown='something/private';
    const mf=new Miniflare(convertV4MiniflareOptions({
        modules:true,scriptPath:join(__dirname,'gateway.mjs'),compatibilityDate:'2025-11-01',
        r2Buckets:['RESULTS'],bindings:{RESULTS_SIGNING_KEY:secret.toString('hex'),RESULTS_ORIGIN:aud,RESULTS_RETENTION_DAYS:'30'},
        outboundService:async req=>{
            assert.equal(req.url,origin+'/guild/results/verify');
            const {token}=await req.json();
            const [payload,mac]=token.split('.');
            assert.equal(mac,sign('expire\n'+payload));
            const grant=JSON.parse(Buffer.from(payload,'base64url'));
            assert.equal(grant.mode,'expire');
            assert.equal(grant.days,30);
            assert.equal(grant.aud,aud);
            assert.ok(grant.version);
            decisions.push(grant.key);
            return new Response(null,{status:grant.key===old?204:403});
        },
    }));
    t.after(()=>mf.dispose());
    const bucket=await mf.getR2Bucket('RESULTS');
    for (const key of [old,pinned,unknown]) await bucket.put(key,'test');
    const worker=await mf.getWorker();
    await worker.scheduled({scheduledTime: Date.now()});
    assert.equal(decisions.length,0);
    await worker.scheduled({scheduledTime: Date.now()+31*86400000});
    assert.deepEqual(decisions,[old,pinned]);
    assert.equal(await bucket.head(old),null);
    assert.ok(await bucket.head(pinned));
    assert.ok(await bucket.head(unknown));
});
