import {test} from 'node:test';
import assert from 'node:assert/strict';
import {notificationFeed} from '../public/assets/guild-notifications.js';

const task={id:'a/b',title:'Fix <photos>',projectName:'Atlas',key:'AT-4',agentName:'Leo',at:'2026-03-19T13:21:48Z'};
const update={id:'new',state:'review',jobId:task.id,title:'Ready for review',body:'Photos now survive a reload.',at:task.at};
test('each current action appears once, with its own deep link and the result in plain text',()=>{
    const feed=notificationFeed({attention:[{...task,state:'review'}],notifications:[update]});
    assert.equal(feed.match(/<article/g).length,1);
    assert.match(feed,/#attention\/a%2Fb/);
    assert.match(feed,/Fix &lt;photos&gt;/);
    assert.match(feed,/Atlas · AT-4 · Leo/);
    assert.match(feed,/Photos now survive/);
    assert.match(feed,/Mark all as read/);
    assert.doesNotMatch(feed,/Open Dayguild/);
});
test('marking notices read keeps the decision distinct from the quiet completed task',()=>{
    const feed=notificationFeed({decisions:[{...task,question:'Which phone?'}],notifications:[
        {...update,state:'question',read:true},
        {...update,state:'done',title:'Task completed',taskTitle:'Restore images',jobId:undefined,read:true,recordId:'i/d'}]});
    assert.match(feed,/1 waiting for you/);
    assert.match(feed,/#decisions\/a%2Fb/);
    assert.match(feed,/Which phone/);
    assert.match(feed,/Recent updates/);
    assert.match(feed,/Restore images/);
    assert.match(feed,/#record\/i%2Fd/);
    assert.doesNotMatch(feed,/data-guild-action/);
});
