import test from 'node:test';
import assert from 'node:assert/strict';
import {jobRunAt,renderJobRow} from '../../web/public/assets/jobs.js';
const job={id:'test-job-id-00001',version:1,operation:'records.save',state:'queued',runAt:'2026-09-07T12:00:00Z',attempts:0,maxAttempts:5,lastCode:'',canRetry:false};
test('job rows expose correct controls and no secret payload',()=>{
 const html=renderJobRow({...job,payload:'never expose',lease:'secret'});
 assert.match(html,/Save work item/);assert.match(html,/job-now/);assert.match(html,/job-cancel/);
 assert.doesNotMatch(html,/never expose|secret|job-retry/);
 const done=renderJobRow({...job,state:'succeeded',completedAt:job.runAt});
 assert.match(done,/Completed/);assert.doesNotMatch(done,/job-now|job-cancel|job-retry/);
 const failed=renderJobRow({...job,state:'dead_letter',canRetry:true,lastCode:'temporarily_unavailable'});
 assert.match(failed,/job-retry/);assert.match(failed,/bounded backoff/);
});
test('job rows escape stored strings and refuse forged CSS states or numeric markup',()=>{
 const html=renderJobRow({...job,id:'"><img src=x>',operation:'<script>bad</script>',state:'" onclick="bad',attempts:'<img>',maxAttempts:NaN});
 assert.doesNotMatch(html,/<img|<script|onclick|NaN/);assert.match(html,/job-unknown/);assert.match(html,/Unavailable/);
});
test('local schedule input requires an actual minute and preserves timezone offset',()=>{
 assert.equal(jobRunAt(''),'');
 for(const invalid of ['2026-02-30T12:00','bad','2026-09-07','2026-09-07T12:01:23'])assert.throws(()=>jobRunAt(invalid));
 const date=new Date('2026-09-07T12:01');assert.equal(jobRunAt('2026-09-07T12:01'),date.toISOString());
});
