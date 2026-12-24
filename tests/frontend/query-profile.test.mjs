import test from 'node:test';
import assert from 'node:assert/strict';
import { renderQueryProfile } from '../../web/public/assets/query-profile.js';

const profile={engine:'indexed-graph',visibleCandidates:18,evaluatedRecords:24,relatedRows:6,maxRecords:25000,elapsedMs:5.25};
test('query profile is optional and native keyboard-accessible disclosure',()=>{
 assert.equal(renderQueryProfile(undefined,0),'');
 assert.equal(renderQueryProfile({...profile,engine:'unknown'},0),'');
 const html=renderQueryProfile(profile,12);
 assert.match(html,/<details class="query-profile">/);
 assert.match(html,/<summary>/);
 assert.match(html,/Matching items<\/dt><dd>12/);
 assert.match(html,/Scope candidates<\/dt><dd>18/);
 assert.match(html,/Calculation items<\/dt><dd>24/);
 assert.match(html,/5\.3 ms/);
 assert.match(html,/25,000/);
 assert.doesNotMatch(html,/onclick|onkeydown|<script/);
});
test('query profile does not render forged text as markup or invalid counts as zeros',()=>{
 const html=renderQueryProfile({...profile,visibleCandidates:'<img src=x onerror=alert(1)>',evaluatedRecords:-1,elapsedMs:Infinity},NaN);
 assert.doesNotMatch(html,/<img|onerror|Infinity|NaN/);
 assert.ok(html.match(/Unavailable/g).length>=4);
});
test('query profile states totals, permissions, dependency scope and failure policy',()=>{
 const html=renderQueryProfile(profile,3);
 for(const text of ['permitted','every match','not just this page','outside the selected base','fails without returning partial totals']) assert.ok(html.includes(text));
});
