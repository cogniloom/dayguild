import test from 'node:test';
import assert from 'node:assert/strict';
import {activityAge,activityRow,activitySnapshot,mountOverviewActivity} from '../public/assets/overview-activity.js';

const now='2026-12-30T12:15:00Z';
const work={id:'w',kind:'work',at:'2026-12-30T11:15:00Z',actor:'Scout',action:'Checked the export',
    baseId:'atlas',project:'Atlas',recordId:'task',key:'AT-1',title:'Repair CSV'};
const assignment={...work,id:'a',kind:'assignment',at:now,actor:'Jo',action:'Assigned to Scout',baseId:'other',project:'Other'};
const data={events:[work,assignment,work],at:now,lastProgress:work.at};

test('Overview deduplicates by event, keeps both projects and measures progress from server evidence',()=>{
    const snapshot=activitySnapshot(data);
    assert.deepEqual(snapshot.events,[assignment,work]);
    assert.equal(activityAge(snapshot.lastProgress,snapshot.at),'1 hour ago');
    assert.equal(activityAge(assignment.at,now),'Just now');
    assert.equal(activityAge('2026-12-27T12:15:00Z',now),'3 days ago');
    assert.equal(activityAge('2026-12-30T12:00:00Z',now),'15 minutes ago');
    for(const override of [{events:null},{events:[{...work,kind:'other'}]},{at:'invalid'},
        {lastProgress:'broken'},{events:[{...work,at:'unknown'}]}]){
        assert.throws(()=>activitySnapshot({...data,...override}));
    }
});

test('the actor, action and linked entities stay literal and the exact timestamp is accessible',()=>{
    const row=activityRow({...work,actor:'<script>',action:'Checked "it"',project:'A&B',title:'<img>',recordId:'?"/t'},now);
    assert.match(row,/Agent work/);
    assert.match(row,/&lt;script&gt;<\/strong> Checked &quot;it&quot;/);
    assert.match(row,/href="#base\/atlas">A&amp;B/);
    assert.match(row,/href="#record\/%3F%22%2Ft">AT-1 · &lt;img&gt;/);
    assert.match(row,/<details><summary><time datetime="2026-12-30T11:15:00Z".*1 hour ago/);
    assert.match(row,/data-exact>[^<]+/);
    assert.doesNotMatch(row,/<script>|<img>/);
    for(const kind of ['update','assignment','automation']){
        const event=activityRow({...work,kind,recordId:'',baseId:''},now);
        assert.ok(event.includes(kind[0].toUpperCase()+kind.slice(1)));
        assert.doesNotMatch(event,/<a |Agent work/);
    }
});

test('visible polling recovers from errors, removes stale data and ignores superseded requests',async t=>{
    const original={document:globalThis.document,window:globalThis.window};
    t.after(()=>Object.assign(globalThis,original));
    const element=()=>Object.assign(new EventTarget(),{dataset:{},isConnected:true,setAttribute(){},removeAttribute(){}});
    const list={children:[],replaceChildren(){this.children=[];},insertBefore(el){this.children.push(el);}};
    const fields={'ol':list};
    const panel=Object.assign(element(),{querySelector:key=>fields[key]??=element()});
    const root={querySelector:()=>panel};
    let timer;
    globalThis.window=Object.assign(new EventTarget(),{setTimeout:(fn,delay)=>{timer={fn,delay};}});
    globalThis.document=Object.assign(new EventTarget(),{hidden:false,createElement:()=>Object.assign(element(),{
        querySelector:element,remove(){list.children=list.children.filter(el=>el!==this);}
    })});
    let calls=0,reply=()=>Response.json({}, {status:503});
    t.mock.method(globalThis,'fetch',(path,options)=>{
        assert.equal(path,'/guild/activity');
        assert.equal(options.method,'GET');
        calls++;
        return reply();
    });
    const settle=()=>new Promise(resolve=>setImmediate(resolve));
    const controller=new AbortController();
    mountOverviewActivity(root,controller.signal);
    await settle();
    assert.equal(panel.dataset.state,'error');
    assert.ok(timer.delay>0&&timer.delay<60000);
    reply=()=>Response.json(data);
    await timer.fn();
    assert.equal(panel.dataset.state,'ready');
    assert.equal(list.children.length,2);
    assert.match(fields['[data-progress-age]'].innerHTML,/1 hour ago/);
    const success=fields['[data-activity-refreshed]'].innerHTML;
    assert.ok(success.includes(now));
    await timer.fn();
    assert.equal(list.children.length,2);
    reply=()=>Response.json({error:'secret'}, {status:403});
    await timer.fn();
    assert.equal(panel.dataset.state,'stale');
    assert.equal(fields['[data-activity-refreshed]'].innerHTML,success);
    assert.doesNotMatch(fields['[data-activity-status]'].textContent,/secret/);
    assert.equal(list.children.length,0);
    const before=calls;
    document.hidden=true;
    document.dispatchEvent(new Event('visibilitychange'));
    await timer.fn();
    assert.equal(calls,before);
    let delayed;
    reply=()=>new Promise(resolve=>{delayed=resolve;});
    document.hidden=false;
    document.dispatchEvent(new Event('visibilitychange'));
    reply=()=>Response.json({at:now,events:[]});
    window.dispatchEvent(new Event('online'));
    await settle();
    delayed(Response.json(data));
    await settle();
    assert.equal(panel.dataset.state,'empty');
    assert.equal(list.children.length,0);
    assert.match(fields['[data-progress-age]'].innerHTML,/No agent progress/);
    controller.abort();
    window.dispatchEvent(new Event('online'));
    await timer.fn();
    assert.equal(calls,before+2);
});
