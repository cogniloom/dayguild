import { test } from 'node:test';
import assert from 'node:assert/strict';
import { hostRows, hostDetails, hostRelease } from '../public/assets/guild-hosts.js';

const host={member:'Demo member',memberId:'member',id:'ab'.repeat(16),platform:'linux-amd64',version:'2.9.9',online:true,lastSeen:1000};
const data={userId:'member',guildId:'guild',hosts:[host],releases:{
    'linux-amd64.tar.gz':'2.10.0','windows-arm64.zip':'2.0.0','windows-amd64.zip':'2.0.0','darwin-arm64.zip':'2.0.0'
}};

test('Connect versions compare numerically per platform and never suggest a downgrade',()=>{
    assert.equal(hostRelease(host,data.releases).update,true);
    assert.match(hostDetails(host,data),/href="\/guild\/download\/linux-amd64.tar.gz\?version=2.10.0"/);
    assert.doesNotMatch(hostDetails(host,data),/windows|darwin/);
    for(const [version,status] of [['2.10.0','Up to date'],['2.10.1','Newer than release'],['3.0.0','Newer than release']]){
        const current={...host,version};
        assert.equal(hostRelease(current,data.releases).status,status);
        assert.doesNotMatch(hostDetails(current,data),/href=/);
    }
    const arm={...host,platform:'windows-arm64',version:'2.0.0'};
    assert.equal(hostRelease(arm,data.releases).status,'Up to date');
    assert.doesNotMatch(hostDetails({...arm,platform:'linux-arm64'},data),/href=/);
});

test('legacy pairings remain identifiable as unknown with only verified local options',()=>{
    const legacy={...host,id:'',platform:'',version:'',online:false,lastSeen:0};
    const inventory={...data,hosts:[legacy],releases:{...data.releases,'https://invalid.test/x':'3.0.0'}};
    assert.match(hostRows(inventory,'','unknown'),/Awaiting first check-in/);
    assert.equal(hostRows(inventory,'','update'),'');
    const html=hostDetails(legacy,inventory);
    assert.equal(html.match(/href="\/guild\/download\//g).length,4);
    assert.doesNotMatch(html,/invalid.test|Up to date/);
    assert.doesNotMatch(hostDetails(legacy,{...data,releases:{}}),/href=/);
    assert.match(hostRows({...data,releases:{}},'',''),/No matching release/);
});

test('the initial list and filters preserve every installation independently',()=>{
    const hosts=Array.from({length:140},(_,i)=>({...host,id:i.toString(16).padStart(32,'0'),online:i%2===0}));
    const render=(term='',filter='')=>hostRows({...data,hosts},term,filter);
    assert.equal(render().match(/<tr /g).length,140);
    assert.equal(render('','offline').match(/<tr /g).length,70);
    assert.equal(render('LINUX','online').match(/<tr /g).length,70);
    assert.equal(render('demo','update').match(/<tr /g).length,140);
    assert.equal(render(hosts[98].id).match(/<tr /g).length,1);
    assert.equal(render('missing'),'');
});

test('host and member data are escaped and cannot choose download URLs',()=>{
    const unsafe={...host,member:'<img src=x>',platform:'../other',id:'" onclick="x'};
    const rows=hostRows({...data,hosts:[unsafe]},'','');
    assert.match(rows,/&lt;img src=x&gt;/);
    assert.doesNotMatch(rows,/<img| onclick="x/);
    assert.doesNotMatch(hostDetails(unsafe,data),/href=|<img/);
});

test('unidentified runners have distinct labels, details and search results',()=>{
    const hosts=[1,2].map(pairing=>({...host,pairing,id:'',platform:'',version:''}));
    const rows=hostRows({...data,hosts},'','');
    assert.match(rows,/Runner 1/);
    assert.match(rows,/Runner 2/);
    assert.equal(new Set([...rows.matchAll(/data-host="([^"]+)"/g)].map(m=>m[1])).size,2);
    assert.doesNotMatch(hostRows({...data,hosts},'runner 2',''),/Runner 1/);
    assert.match(hostDetails(hosts[1],data),/Runner 2/);
});
