import {memberGuidance} from './member-guidance.js';
import {command,request} from './api.js';
import {confirmDialog,errorMessage,esc,icon} from './ui.js';
import {portrait} from './dawn.js';
import {readyReply,replies,replyType,reportStep,type Need} from './attention-guide.js';
import {decisionCount,nextDecisionKey} from './decision-inbox.js';
import {coordinationHint,runAgent,type Attention,type Guild} from './guild-state.js';
import {blockerDetail,blockerFor,blockerStatus,dependencyFilters,dependencyHeading,dependencyKey,dependencySections} from './blockers.js';

const qty=(n:number,s:string)=>n+' '+s+(n===1?'':'s');
// A waiting QA report alone never grants a correction. Only the server
// knows whether the same isolated copy and delegation still qualify.
const checkoutSteps={
    eligible:{label:'Local correction available',detail:'The team can make one local correction and QA can recheck it once, even after the usual turn limit. No agent has picked up the correction yet.'},
    correcting:{label:'Local correction in progress',detail:'An agent is working in the task’s private copy. QA can recheck the result once.'},
    submitted:{label:'Local correction submitted',detail:'The agent reported a change in the private copy. Independent QA has yet to pick it up.'},
    verifying:{label:'QA recheck in progress',detail:'Independent QA is checking the corrected copy against the task requirements.'},
    stopped:{label:'Local follow-up stopped',detail:'The correction or its recheck did not finish successfully. No further attempt is scheduled.'},
    waiting:{label:'Recheck found a blocker',detail:'QA checked the corrected copy and still needs evidence. No further correction is scheduled.'}
};
const checkoutOpen=(j:Attention)=>!!j.checkoutCycle&&j.checkoutCycle!=='waiting'&&j.checkoutCycle!=='stopped';
const restricted=(j:Attention)=>j.blocker?.state==='held'||j.blocker?.state==='checking'||j.blocker?.kind==='decision';
const canUpdate=(j:Attention)=>!j.coordinationHeld&&!restricted(j)&&!checkoutOpen(j)&&j.awaitEvidence&&j.reviewTurnsRemaining!==0;
const correctedCheck=(j:Attention)=>j.artifactRecheck&&j.reviewTurnsRemaining===0;
const reviewPending=(j:Attention)=>j.verification?.state==='running';
const target=(j:Attention)=>({id:j.id,version:j.version,recordVersion:j.recordVersion});
const token=(j:Attention)=>JSON.stringify(target(j));
const labels={offline:'Reconnect workspace',files:'Connect project files',evidence:'Share an update',review:'Review the result',
    connection:'Check Codex',uncertain:'Verify what ran',retry:'Check the blocker',specialist:'Specialist needed'};
type Kind=keyof typeof labels;
export function nextStep(j:Attention):Kind {
    if(j.coordinationHeld)return j.state==='review'?'review':'specialist';
    if(j.workspaceWait)return 'offline';
    if(j.state==='review')return 'review';
    if(j.state==='uncertain'||j.recovery==='unverified')return 'uncertain';
    if(j.waitingForBackground)return 'connection';
    if(j.needsSource)return 'files';
    return canUpdate(j)?'evidence':'retry';
}

type Group={key:string;kind:Kind;need:Need;title:string;project:string;items:Attention[]};
function reach(group:Group){
    const shared=['files','offline','connection'].includes(group.kind)||group.need!=='other';
    return shared?group.items.length:1;
}
const individual=(j:Attention,delegated=false)=>!!(delegated||j.blocker||j.coordinationHeld||j.recommendation||j.suggestedReply||j.checkoutCycle||correctedCheck(j)||j.specialistWaiting||reviewPending(j));
export function suggestedUpdate(j:Attention) {
    // The source assignment's suggested reply predates the checkout review.
    if(j.checkoutCycle||j.blocker&&(!j.blocker.human||j.blocker.kind==='decision'))return '';
    const reply=j.suggestedReply?.trim()||'';
    return canUpdate(j)&&readyReply(reply)?reply:'';
}

// Distinguish the number of things a member can act on from the
// number of affected tasks. Keep every task and its individual controls.
export function sharedActionKey(j:Attention){
    if(j.blocker)return blockerFor(j)?.human?dependencyKey(j):'';
    const v=j.verification;
    if(j.coordinationHeld||j.reviewStale||v?.state!=='waiting'||!v.action?.trim()||!j.projectId||j.state==='review'||suggestedUpdate(j))return '';
    return JSON.stringify([j.projectId,v.action.trim().replace(/\s+/g,' ')]);
}
export function waitingOnly(j:Attention){
    if(j.blocker)return blockerFor(j)?.human===false;
    if(j.coordinationHeld||j.workspaceWait||j.waitingForBackground||suggestedUpdate(j))return false;
    if(j.checkoutCycle)return !j.verification?.action?.trim();
    // Keep an unconfirmed outcome visible while independent QA owns the
    // investigation. A specific member request still takes priority.
    if((j.state==='blocked'||j.state==='uncertain')&&(reviewPending(j)||correctedCheck(j)&&!j.verification?.action?.trim()))return true;
    if(j.state!=='blocked'||j.recovery==='unverified')return false;
    if(j.reviewStale)return true;
    const v=j.verification;
    if(v?.state==='waiting')return !v.action?.trim();
    return !!j.specialistWaiting&&!v||j.reviewTurnsRemaining===0;
}
export function reviewStatus(j:Attention){
    if(coordinationHint(j))return labels.specialist;
    if(j.checkoutCycle)return checkoutSteps[j.checkoutCycle].label;
    const b=blockerFor(j);
    if(b)return blockerStatus(b);
    const last=j.reviewTurnsRemaining===0;
    // Both queued checks and leased checks arrive as "running".
    if(reviewPending(j))return last?'Final review pending':'Independent check pending';
    const limit=correctedCheck(j)?'QA can check corrected evidence once.':last?'No review turns left for this assignment.':'';
    return [j.reviewStale&&'Evidence changed since the last check.',j.specialistWaiting&&!j.verification&&'Specialist waiting for evidence.',limit].filter(Boolean).join(' ');
}
export const teamInbox=(g?:Guild)=>!!(g?.dawnCoordinates&&g.assistant?.delegated);
export const inboxName=(g?:Guild)=>teamInbox(g)?'Task inbox':'Needs you';

// The previous speaker may be Dawn or QA. The record's assignee is the
// person or agent responsible for the next step.
export const responsible=(j:Attention)=>j.agentName||'Assigned agent';
const pending=(j:Attention)=>j.brief?.state==='queued'||j.brief?.state==='running';
export const pendingCheck=(j:Attention)=>reviewPending(j)||pending(j)||blockerFor(j)?.state==='checking';

// Only report controls and checks present in the member projection. A
// waiting verdict, an assignment and an available turn are not scheduled work.
export function followUp(j:Attention){
    const b=blockerFor(j);
    if(!b&&(j.coordinationHeld||j.workspaceWait||j.waitingForBackground||!['blocked','uncertain'].includes(j.state)))return '';
    if(j.checkoutCycle)return checkoutSteps[j.checkoutCycle].detail+' Any existing hold still applies.';
    if(b)return b.next||b.trigger;
    if(reviewPending(j))return 'QA can check existing evidence without repeating the task. The result will appear in the task inbox.';
    if(pending(j))return 'Dawn’s private check can explain the blocker. It cannot restart or close the task.';
    if(correctedCheck(j))return 'The paired computer can submit a corrected evidence package for one final check.';
    if(j.reviewTurnsRemaining===0)return 'The team has used this assignment’s turn allowance. A fresh attempt requires checking the previous result first.';
    if(j.state==='uncertain'||j.recovery==='unverified'){
        const why=j.resumeReason==='internal'?'An internal request was interrupted. ':
            j.resumeReason==='legacy'?'This run predates delegation. Its earlier permissions cannot be reused. ':'';
        return why+'The team needs to verify what already happened before starting another attempt.';
    }
    if(j.resumeReason==='uploadStopped')return 'Files were added. The team must check the current task and permissions before starting a new review.';
    if(j.resumeReason==='upload'&&!j.verification)return 'Files were added. QA can check this version when the paired computer, access and review allowance permit.';
    if(j.resumeReason==='upload')return 'The team needs to check the latest finding. Adding new evidence can qualify this task for a fresh review.';
    const why=j.resumeReason==='transfer'?'The handoff kept the earlier blocker. ':
        j.resumeReason==='specialist'?'The specialist finished this attempt. ':'';
    if(canUpdate(j)){
        if(j.needsSource&&!j.verification&&!j.reviewStale)return why+'A project member can link the missing checkout. Connect must confirm the link before work can resume.';
        return why+'A new finding shared through the task inbox can resume the assigned agent’s work.';
    }
    return why+'The team needs a fresh review of the blocker before another attempt.';
}

// A labelled next step can describe another person's action or a timer.
// Check the imperative at the start, not words quoted later in a report.
function memberRequest(text:string){
    const step=text.trim().replace(/^(?:please\s+|(?:can|could|would) you\s+)?/i,'');
    if(!step)return false;
    if(/\b(?:your (?:approval|permission|decision|sign[- ]?in)|you (?:must|need to) (?:approve|authorize|sign in|reconnect))\b/i.test(step))return true;
    return !/^(?:wait(?:ing)?\b|await(?:ing)?\b|on hold\b|hold (?:until|for|off)\b|pending\b|no (?:action|reply|input)\b)/i.test(step);
}

// Classify the current projection only. A task may accept comments or
// retries without anyone having asked the member for either one.
export function needsMember(j:Attention,g?:Guild){
    if(j.blocker)return !waitingOnly(j);
    if(!teamInbox(g))return !waitingOnly(j);
    if(j.coordinationHeld||j.recovery==='held'||j.recovery==='limit'||j.state==='review'||j.question||j.workspaceWait||j.waitingForBackground||suggestedUpdate(j))return true;
    if(j.reviewStale||reviewPending(j))return false;
    if(j.verification?.state==='waiting')return memberRequest(j.verification.action||'');
    if(j.checkoutCycle||j.specialistWaiting||correctedCheck(j))return false;
    if(j.needsSource)return true;
    // The first lines of a specialist report can carry an explicit request.
    // Do not turn a generic blocker or an unconfirmed outcome into one.
    const lead=(j.text||'').trim().split(/\r?\n/,6);
    return lead.some(line=>memberRequest(line.match(/^(?:next step|only you):\s*(.*)$/i)?.[1]||''))||
        /^(?:please\s+|(?:can|could|would) you\s+)?(?:grant|share|attach|provide|send|supply|upload|approve|authorize|reconnect|sign in|link)\s+\S/i.test(lead[0]||'');
}

export function teamStatus(j:Attention){
    const uncertain=j.state==='uncertain'||j.recovery==='unverified';
    const b=blockerFor(j);
    if(b)return [uncertain&&'Result unconfirmed',reviewStatus(j)].filter(Boolean).join(' · ');
    const state=uncertain?'Result unconfirmed':j.state==='failed'?'Run failed':j.state==='queued'?'Queued':'Blocked';
    return [state,reviewStatus(j)||(pendingCheck(j)?'Private check pending':j.verification?.state==='waiting'?'Waiting for evidence':'')].filter(Boolean).join(' · ');
}

export function attentionCount(rows:Attention[]=[],g?:Guild){
    const steps=new Set<string>();
    let individual=0;
    for(const j of rows){
        if(!needsMember(j,g))continue;
        const key=sharedActionKey(j);
        if(key)steps.add(key);
        else individual++;
    }
    return steps.size+individual;
}

export function groups(rows:Attention[],combined='',delegated=false,g?:Guild){
    // Escalations are individual exceptions. Never merge them on a guess
    // about shared evidence, or route one reply to several tasks.
    const groups=new Map<string,Group>();
    for(const j of rows){
        const kind=nextStep(j);
        if(individual(j,delegated)){
            const key='exception/'+(delegated?token(j):j.id);
            groups.set(key,{key,kind,need:'other',title:j.title,project:j.projectName||'Project',items:[j]});
            continue;
        }
        const need=kind==='evidence'&&j.projectId!==combined?replyType(j):'other';
        const title=kind==='evidence'?replies[need].title:labels[kind];
        const key=kind+'/'+need+'/'+j.projectId;
        if(!groups.has(key))groups.set(key,{key,kind,need,title,project:j.projectName||'Project',items:[]});
        groups.get(key)!.items.push(j);
    }
    const ready=(group:Group)=>{
        const j=group.items[0];
        if(!needsMember(j,g))return -1;
        if(sharedActionKey(j))return 1;
        return delegated&&group.kind==='evidence'&&suggestedUpdate(j)?2:0;
    };
    return [...groups.values()].sort((a,b)=>ready(b)-ready(a)||reach(b)-reach(a)||b.items.length-a.items.length||
        Object.keys(labels).indexOf(a.kind)-Object.keys(labels).indexOf(b.kind)||a.project.localeCompare(b.project));
}

export function attentionSummary(rows:Attention[]){
    const review=rows.filter(j=>j.state==='review').length;
    const uncertain=rows.filter(j=>j.state==='uncertain').length;
    const failed=rows.filter(j=>j.state==='failed').length;
    const queued=rows.filter(j=>j.state==='queued').length;
    const blocked=rows.length-review-uncertain-failed-queued;
    return [blocked&&blocked+' blocked',uncertain&&qty(uncertain,'unknown outcome'),failed&&failed+' failed',
        queued&&queued+' queued',review&&review+' ready for approval'].filter(Boolean).join(' · ');
}

export function attentionCall(g:Guild,project=''){
    const rows=(g.attention||[]).filter(j=>!project||j.projectId===project);
    const top=g.assistant?.delegated?undefined:groups(rows)[0];
    const count=attentionCount(rows,g);
    const heading=teamInbox(g)?count?qty(count,'item')+' to review':'Team follow-up':count?'Needs you':'Waiting';
    return `<a class="needs-call" href="#attention${project?'/'+encodeURIComponent(project):''}" data-needs-call="${esc(project)}" ${rows.length?'':'hidden'}>
        ${icon('flag')}<span><strong>${heading}</strong> ${esc(attentionSummary(rows))}
        ${top&&top.items.length>1?`<small>${esc(top.title)} · ${esc(top.project)} · ${qty(top.items.length,'assignment')}</small>`:''}</span>
        ${icon('arrow')}</a>`;
}
// Shared issue status and the signed-in member's next action are independent.
// Patch only the private link so a live update never rebuilds an active edit.
export function markAssignments(root:ParentNode,g:Guild){
    if(!root.querySelector('.view-surface'))return;
    const rows=new Map<string,Attention>();
    for(const j of g.attention||[])if(!rows.has(j.recordId))rows.set(j.recordId,j);
    for(const button of root.querySelectorAll<HTMLElement>('.view-surface .record-link[data-record]')){
        const j=rows.get(button.dataset.record||'');
        let link=button.parentElement?.querySelector<HTMLAnchorElement>(':scope > .needs-issue');
        if(!j){link?.remove();continue;}
        if(!link){
            link=document.createElement('a');
            link.className='needs-issue';
            link.draggable=false;
            button.after(link);
        }
        const waiting=!needsMember(j,g);
        const team=teamInbox(g)&&waiting;
        const label=team?'Team follow-up':waiting?'Waiting':coordinationHint(j)?labels.specialist:j.workspaceWait?'Reconnect':j.state==='review'?'Review result':j.state==='uncertain'?'Verify':j.needsSource?'Files needed':j.state==='failed'?'Failed':'Blocked';
        if(link.textContent!==label)link.textContent=label;
        link.href='#attention/'+encodeURIComponent(j.id);
        link.title=team?teamStatus(j):waiting?reviewStatus(j)||'Waiting for evidence':labels[nextStep(j)];
        link.setAttribute('aria-label',link.title+' · '+(j.key||j.title));
    }
}

export function updateAttention(g:Guild){
    markAssignments(document,g);
    const count=attentionCount(g.attention,g);
    const sidebar=document.querySelector('[data-nav="attention"] .nav-text');
    if(sidebar)sidebar.textContent=inboxName(g);
    for(const node of document.querySelectorAll<HTMLElement>('[data-needs-count]')){
        node.hidden=!count;
        node.textContent=String(count);
        if(node.parentElement?.matches('[data-mobile-needs]')){
            node.parentElement.hidden=!count;
            node.parentElement.setAttribute('aria-label',inboxName(g)+', '+qty(count,'item')+(teamInbox(g)?' to review':''));
        }
    }
    for(const node of document.querySelectorAll<HTMLElement>('[data-needs-call]')){
        const next=document.createElement('template');
        next.innerHTML=attentionCall(g,node.dataset.needsCall);
        const call=next.content.firstElementChild as HTMLElement;
        node.hidden=call.hidden;
        if(node.innerHTML!==call.innerHTML)node.replaceChildren(...call.childNodes);
    }
}

function guidance(group:Group){
    const {kind,items:jobs,need}=group;
    return {
        specialist:coordinationHint(jobs[0]),
        offline:'Open Dayguild Connect on the linked computer. Queued work will resume when the workspace is ready.',
        files:'Link a checkout once for this project. Dawn can then recheck eligible tasks. If files are already available, share their location.',
        evidence:jobs.length===1&&reportStep(jobs[0]).suggestion||replies[need].hint,
        review:'Read each result before approving it. Approval shares the full result on the issue and closes it.',
        connection:'Check the runner and background permission. Eligible assignments will resume when the connection is restored.',
        uncertain:'The run ended without a confirmed result. Some work may have taken effect.',
        retry:'Check the last report and fix the cause before starting a fresh run.'
    }[kind];
}

const names=(jobs:Attention[])=>jobs.map(j=>j.key||j.title).join(', ');
function advice(jobs:Attention[],all:Attention[]){
    // Searching by one key must retain the full scope of a multi-task brief.
    const ids=new Set(jobs.flatMap(j=>j.brief?.id?[j.brief.id]:[]));
    return [...ids].map(id=>{
        const batch=all.filter(j=>j.brief?.id===id);
        if(!batch.length)return '';
        const {state,text}=batch[0].brief!;
        const label=state==='done'?'Dawn’s brief':state==='queued'?'Waiting for Dawn':
            state==='running'?'Dawn is checking the reports…':'Dawn couldn’t prepare a brief';
        return `<div class="needs-brief" data-brief="${esc(state)}">
            <strong>${label}</strong> <small>${esc(names(batch))} · Private</small>
            ${text&&!pending(batch[0])?`<p>${esc(text)}</p>`:''}</div>`;
    }).join('');
}
function row(j:Attention,kind:Kind,selected:boolean,open:boolean){
    const name=runAgent(j,j.agentName);
    const {action}=reportStep(j);
    return `<article data-job="${esc(j.id)}">${canUpdate(j)?`<input type="checkbox" aria-label="Include ${esc(j.key||j.title)}" ${selected?'checked':''}>`:''}
        <details ${open?'open':''}><summary><span>${esc(j.key)} · ${esc(name)}</span>
        <strong>${esc(j.title)}</strong>${action?`<small>${esc(action)}</small>`:''}${icon('down')}</summary>
        <div class="needs-report">${esc(j.workspaceWait||j.text||'No report was returned.')}</div>
        <div class="needs-actions"><a class="btn small" href="#record/${encodeURIComponent(j.recordId)}" target="_blank" rel="noopener">Open issue ↗</a>
        ${kind==='review'?'<button class="btn primary" data-run-op="approve">Approve &amp; close</button>':
            kind!=='connection'&&kind!=='offline'?'<button class="btn small" data-run-op="retry">Retry run</button>':''}</div></details></article>`;
}

const verificationLabels={running:'Independent check pending',waiting:'Waiting for evidence',verified:'Evidence verified',failed:'Independent check failed'};
function verificationDetails(j:Attention){
    const v=j.verification;
    if(!v||j.checkoutCycle&&v.state==='running')return '';
    const step=v.state==='waiting'?v.action?.trim():'';
    const text=v.state==='running'?'':v.text?.trim();
    const label=j.checkoutCycle&&v.state==='waiting'?(j.checkoutCycle==='waiting'?'Recheck finding':'Original finding'):
        v.state==='running'?reviewStatus(j):verificationLabels[v.state];
    return `<div class="needs-brief" data-verification="${esc(v.state)}">
        <strong>${label}</strong> <small>Independent QA</small>
        ${step?`<p>${esc(step)}</p>`:''}
        ${text&&text!==step?`<p>${esc(text)}</p>`:''}</div>`;
}

export function exceptionDetail(j:Attention,shortcut:string,open:boolean,draft?:string,rows:Attention[]=[j],canAsk=false,g?:Guild) {
    const kind=nextStep(j);
    if(kind==='specialist')return `<h2>${esc(j.title)}</h2><p>${esc(coordinationHint(j))}</p>
        <div class="needs-actions"><a class="btn primary" href="#record/${encodeURIComponent(j.recordId)}" target="_blank" rel="noopener">Open issue ↗</a></div>
        <details ${open?'open':''}><summary><strong>Previous report</strong>${icon('down')}</summary>
            <div class="needs-report">${esc(j.text||'No report was returned.')}</div>
            ${verificationDetails(j)}${advice([j],rows)}</details>`;
    const {action,context,tried,reason,recommendation,access}=memberGuidance(j);
    const hint=kind==='evidence'?'':guidance(groups([j])[0]);
    const explain=j.workspaceWait||j.text||'No report was returned.';
    const step=j.workspaceWait||(['evidence','retry','files'].includes(kind)?action||hint:hint);
    const proposed=suggestedUpdate(j);
    const waiting=!needsMember(j,g);
    const team=teamInbox(g)&&waiting;
    const replyFirst=!!proposed||kind==='evidence'||waiting;
    const blocker=blockerFor(j);
    const checkOnly=restricted(j)||checkoutOpen(j)||correctedCheck(j)||reviewPending(j);
    const retry=!checkOnly&&(kind==='uncertain'||!proposed&&!access&&(kind==='evidence'||kind==='retry'))?
        '<button class="btn small" data-run-op="retry">Retry run</button>':'';
    const status=reviewStatus(j);
    const cycle=j.checkoutCycle;
    const resume=cycle||!blocker&&g?.assistant?.delegated?followUp(j):'';
    const heading=cycle?status:pendingCheck(j)?'Next result':'No follow-up queued';
    const next=resume?`<div class="needs-brief" data-resume><strong>${esc(heading)}</strong>
        ${team?'':`<small>Assigned to ${esc(responsible(j))}</small>`}<p>${esc(resume)}</p></div>`:'';
    const turns=j.assignmentTurns||0,checks=j.additionalChecks||0;
    // The correction itself is charged alongside the independent checks.
    const usage=turns&&(cycle||j.reviewTurnsRemaining===0)?
        [qty(turns,'assignment turn'),checks&&qty(checks,cycle?'follow-up turn':'additional check')].filter(Boolean).join(' + '):'';
    const hasReview=!!j.verification||!!status;
    const inspectFirst=team||kind==='uncertain'||hasReview;
    const clarify=canAsk&&!checkOnly&&!j.workspaceWait&&!proposed&&(j.state==='blocked'||kind==='uncertain')&&!pending(j)&&j.brief?.state!=='done';
    const editor=draft===undefined||!canUpdate(j)?'':`<form><label for="needs-update">${proposed?'Suggested update · Edit if needed':access?'What did you find out?':'What changed?'}</label>
        <textarea id="needs-update" rows="${Math.min(10,Math.max(2,Math.ceil(draft.length/34)))}" required maxlength="480" placeholder="Tell the agent what’s available now…">${esc(draft)}</textarea>
        <div><small>Posts to ${esc(j.key||'the issue')} and resumes work using your Codex allowance. Keep secrets out.</small>
        <button class="btn primary" type="submit">Share &amp; resume</button></div></form>`;
    const original=`<div class="needs-help">${portrait('concern')}
            <div>${context?`<p>${esc(context)}</p>`:''}
            ${tried?`<p class="needs-checked">${esc(tried)}</p>`:''}
            ${reason&&reason!==step?`<p>${esc(reason)}</p>`:''}
            ${step||!context?`<p>${esc(step||explain)}</p>`:''}</div></div>
        ${recommendation?`<div class="dg-recommendation"><strong>Dawn recommends</strong><p>${esc(recommendation)}</p></div>`:''}`;
    const brief=j.brief?advice([j],rows):'';
    const prior=hasReview&&j.brief?.state==='done';
    const showReport=j.state==='blocked'&&!blocker&&!cycle&&!j.reviewStale&&!pendingCheck(j)&&j.resumeReason!=='upload'&&j.resumeReason!=='uploadStopped';
    const finding=j.verification&&!j.reviewStale?verificationDetails(j):
        showReport&&(team||j.specialistWaiting)?`<p>${esc(action||explain)}</p>`:team||hasReview?'':original;
    const explainButton=clarify?`<div class="needs-actions needs-explain">
            <button class="btn primary" data-explain>Ask Dawn to check and explain</button>
            <small>Private · Uses one Codex request with existing access</small></div>`:'';
    return `<h2>${esc(j.title)}</h2>
        ${blocker||team?`<p><strong>${waiting?'Team follow-up':'Assigned to'} · ${esc(blocker?.lead||responsible(j))}</strong></p>`:''}
        ${team&&!cycle&&!blocker?`<p>${kind==='uncertain'?'Result unconfirmed. Some work may have taken effect.':'No specific request for you was reported.'}</p>`:''}
        ${!team&&!blocker&&hasReview&&kind==='uncertain'?checkOnly?'<p>The original outcome is unconfirmed. QA checks evidence without repeating the work.</p>':'<p>Outcome unconfirmed. Check what finished before trying again.</p>':''}
        ${blocker?blockerDetail(j,blocker,rows,cycle?resume:''):status&&!cycle&&j.verification?.state!=='running'?`<p>${esc(status)}</p>`:''}
        ${usage?`<p class="needs-checked">${esc(usage)}. ${cycle?'Earlier turns still count.':'A timed-out turn still counts toward the limit.'}</p>`:''}
        ${blocker?'':cycle?next+finding:finding+next}
        ${prior?'':brief}
        ${waiting?'':explainButton}
        ${access&&editor?'<small>A comment here can’t grant access. Keep passwords and private links out.</small>':''}
        ${replyFirst&&(access||hasReview||team)&&!proposed&&editor?`<details data-update ${draft?'open':''}><summary><strong>Share an update</strong>${icon('down')}</summary>${editor}</details>`:replyFirst?editor:''}
        <div class="needs-actions">
            ${waiting?'':shortcut}
            ${j.workspaceWait?`<a class="btn small" href="#dawn/run/${encodeURIComponent(j.id)}">Check or stop run</a>`:''}
            ${kind==='review'?'<button class="btn primary" data-run-op="approve">Approve &amp; close</button>':inspectFirst?'':retry}
            <a class="btn small" href="#record/${encodeURIComponent(j.recordId)}" target="_blank" rel="noopener">Open issue ↗</a>
        </div>
        <details ${open||kind==='review'?'open':''}><summary><strong>${esc(runAgent(j,j.agentName))} · Full report</strong>${icon('down')}</summary>
            ${blocker?finding:''}
            ${hasReview||team?original:''}
            ${prior?brief:''}
            <div class="needs-report">${esc(explain)}</div>
            ${waiting?explainButton+shortcut:''}
            ${inspectFirst&&retry?`<div class="needs-actions">${retry}</div>`:''}</details>
        ${replyFirst?'':editor}`;
}

export function delegationNotice(g:Guild) {
    const a=g.assistant;
    if(a.delegated)return `<a href="#codex/defaults">${icon('dawn')}Delegated to Dawn · Settings ${icon('arrow')}</a>`;
    return a.mode==='byos'&&a.paired?`<a href="#codex/defaults">${icon('dawn')}Let Dawn handle reviews and fixes ${icon('arrow')}</a>`:'';
}

// Scope edits to the exact visible versions. A filter, a new run reusing
// an ID or a live update must never address an old draft to new recipients.
export const draftKey=(jobs:Attention[])=>JSON.stringify(jobs.map(token).sort());
type Draft={body:string;selected:Set<string>};
const briefLimit=12;

// The sidebar can arrange links under a shared heading without ever
// combining the targets used by the editor and confirmation dialogs.
export function attentionList(sections:Group[][],current:string,g:Guild){
    const delegated=g.assistant.delegated;
    function button(b:Group,i:number){
        if(individual(b.items[0],delegated)){
            const j=b.items[0];
            const blocker=blockerFor(j);
            const note=blocker?[blocker.human?'For you':'Team',blocker.lead,teamStatus(j)].filter(Boolean).join(' · '):
                teamInbox(g)&&!needsMember(j,g)?'Team · '+responsible(j)+' · '+teamStatus(j):reviewStatus(j)||(j.verification?verificationLabels[j.verification.state]:delegated&&suggestedUpdate(j)?'Suggested reply':
                pending(j)?'Preparing brief':j.brief?.state==='done'?'Brief ready':'');
            return `<button data-needs-group="${esc(b.key)}" aria-current="${current===b.key}">
                <span><em>${esc(b.project)} · ${esc(j.key)}</em><strong>${esc(j.title)}</strong>${note?`<small>${esc(note)}</small>`:''}</span></button>`;
        }
        const note=b.items.some(pending)?'Preparing brief':b.items.some(j=>j.brief?.state==='done')?'Brief ready':
            !i&&sections.length>1&&reach(b)>1?'Suggested first':'';
        return `<button data-needs-group="${esc(b.key)}" aria-current="${current===b.key}">
            <span>${note?`<em>${icon('dawn')}${note}</em>`:''}<strong>${esc(b.project)}</strong><small>${b.title}</small></span><b>${b.items.length}</b></button>`;
    }
    return sections.map((section,i)=>{
        const buttons=section.map(b=>button(b,i)).join('');
        if(section.length===1)return buttons;
        return `<section class="needs-dependency">${dependencyHeading(section.map(b=>b.items[0]))}${buttons}</section>`;
    }).join('');
}

export function mountAttention(root:HTMLElement,initial:Guild,signal:AbortSignal){
    let g=initial;
    const route=decodeURIComponent(location.hash.slice('#attention/'.length));
    let current='',combined='',filter='all',query='',busy=false,receipt='',problem='';
    const drafts=new Map<string,Draft>(),sent=new Set<string>();
    const expanded=new Set<string>(),unfolded=new Set<string>();
    const deepLink=initial.attention?.find(j=>j.id===route)||
        groups((initial.attention||[]).filter(j=>j.projectId===route),'',initial.assistant.delegated,initial)[0]?.items[0];
    if(deepLink){
        current=groups([deepLink],'',initial.assistant.delegated)[0].key;
        if(deepLink.id===route&&!individual(deepLink,initial.assistant.delegated)){
            expanded.add(token(deepLink));
            unfolded.add(current);
        }
    }
    const items=()=> (g.attention||[]).filter(j=>!sent.has(token(j)));
    function visible(rows=items(),dependencies=dependencyFilters(rows)){
        return groups(rows.filter(j=>{
            if(query&&![j.projectName,j.title,j.key,j.agentName,j.text,j.blocker?.lead,j.blocker?.next,j.blocker?.trigger,
                j.verification?.state==='waiting'?j.verification.action:''].join(' ').toLowerCase().includes(query))return false;
            switch(filter){
                case 'team':return !needsMember(j,g);
                case 'member':return needsMember(j,g);
                case 'review':return j.state==='review';
                case 'blocked':return j.state!=='review';
                case 'waiting':return dependencies.waiting.has(j);
                case 'shared':return dependencies.shared.has(dependencyKey(j));
                default:return true;
            }
        }),combined,g.assistant.delegated,g);
    }
    let all:Group[]=[],group:Group|undefined,eligible:Attention[]=[],draft:Draft|undefined;
    const checked=()=>eligible.filter(j=>draft?.selected.has(token(j)));
    const forDawn=()=>{
        const selection=checked();
        const jobs=selection.length?selection:group?.items||[];
        const remaining=jobs.filter(j=>!j.brief||!pending(j)&&j.brief.state!=='done');
        return remaining.slice(0,briefLimit);
    };
    root.innerHTML=`<section class="needs" aria-label="${inboxName(g)}"><div data-needs-status role="status"></div>
        <div class="needs-layout"><aside><label>${icon('search')}<input type="search" aria-label="Search assignments" placeholder="Search projects or issues"></label>
        <div data-needs-filters></div><div data-needs-list></div></aside><div class="needs-main" tabindex="-1"></div></div></section>`;
    root.scrollTop=0;
    const el=root.querySelector<HTMLElement>('.needs')!;
    const main=el.querySelector<HTMLElement>('.needs-main')!;
    const list=el.querySelector<HTMLElement>('[data-needs-list]')!;
    const status=el.querySelector<HTMLElement>('[data-needs-status]')!;
    // Keep an explicit list of the versions the member opened. Polling can
    // reorder this list or add new work while a reply is being written.
    let order:string[]=[];
    function render(step:'open'|'advance'|'refresh'='refresh'){
        const rows=items(),decisions=decisionCount(g),delegated=g.assistant.delegated;
        if(!teamInbox(g)&&(filter==='team'||filter==='member'))filter='all';
        if(teamInbox(g)&&(filter==='review'||filter==='blocked'))filter='all';
        el.setAttribute('aria-label',inboxName(g));
        const dependencies=dependencyFilters(rows);
        if(filter==='shared'&&!dependencies.shared.size||filter==='waiting'&&!dependencies.waiting.size)filter='all';
        const sections=dependencySections(visible(rows,dependencies),b=>b.items[0]);
        all=sections.flat();
        el.classList.toggle('delegated',!!delegated);
        if(delegated&&step==='open')order=all.map(b=>b.key);
        if(delegated&&step==='advance')current=nextDecisionKey(order,current,new Set(all.map(b=>b.key)));
        const settingsInList=delegated&&all.length>0;
        status.innerHTML=`${receipt?`<p>${icon('checkCircle')}${esc(receipt)}</p>`:''}${problem?`<p role="alert">${esc(problem)}</p>`:''}
            ${decisions?`<a href="#decisions">${icon('decisions')}${qty(decisions,'decision')} waiting · Answer now ${icon('arrow')}</a>`:''}
            ${settingsInList?'':delegationNotice(g)}`;
        const team=teamInbox(g)?rows.filter(j=>!needsMember(j,g)).length:0;
        const filters=teamInbox(g)?[['all','All',rows.length],['member','For you',attentionCount(rows,g)],['team','Team',team]]:
            [['all','All',rows.length],['blocked','Stopped',rows.filter(j=>j.state!=='review').length],['review','Review',rows.filter(j=>j.state==='review').length]];
        if(dependencies.waiting.size)filters.push(['waiting','Waiting',dependencies.waiting.size]);
        if(dependencies.shared.size)filters.push(['shared','Shared dependencies',dependencies.shared.size]);
        el.querySelector('[data-needs-filters]')!.innerHTML=filters.map(([key,title,n])=>
                `<button data-filter="${key}" aria-pressed="${filter===key}">${title} ${n}</button>`).join('')+(settingsInList?delegationNotice(g):'');
        group=all.find(b=>b.key===current)||(!delegated||step==='open'?all[0]:undefined);
        current=group?.key||'';
        list.innerHTML=attentionList(sections,current,g);
        eligible=group?.items.filter(canUpdate)||[];
        draft=undefined;
        if(!group){
            el.classList.remove('show-detail');
            main.innerHTML=all.length?'<h2>Choose a task</h2><p>The list changed. Select a current task to continue.</p>':
                rows.length?'<h2>No matches</h2><button class="btn" data-clear>Show all assignments</button>':
                '<h2>No assignments waiting on you</h2><a href="#dawn">See what agents are doing</a>';
            return;
        }
        const {kind,items:jobs,project,need,title}=group;
        const projectKey=jobs[0].projectId;
        const singleTask=individual(jobs[0],delegated);
        const together=combined===projectKey;
        const mix=kind==='evidence'&&(together||all.some(b=>b!==group&&b.kind===kind&&!individual(b.items[0],delegated)&&b.items[0].projectId===projectKey));
        const merge=mix?`<button data-mix>${together?'Separate by request':'Show all project updates'}</button>`:'';
        const projectId=encodeURIComponent(projectKey);
        if(eligible.length){
            const key=(singleTask?'exception/':'')+draftKey(eligible);
            draft=drafts.get(key);
            if(!draft){
                const single=singleTask||jobs.length===1&&!query;
                draft={body:singleTask?suggestedUpdate(jobs[0]):replies[kind==='files'?'source':need].draft,selected:new Set(single?[token(eligible[0])]:[])};
                drafts.set(key,draft);
            }
        }
        const shortcut=kind==='offline'&&(jobs[0].resumeReason==='signin'||jobs[0].workspaceWait?.includes('autonomous execution'))?
            '<a class="btn primary" href="#codex">Open Codex settings</a>':kind==='files'||kind==='offline'?`<a class="btn primary" href="#sources/${projectId}">${icon('folder')} Set up workspace</a>`:
            kind==='connection'?'<a class="btn primary" href="#codex">Open Codex settings</a>':'';
        const nav=`<div class="needs-nav"><button class="needs-back" data-list>${icon('back')} ${delegated?'All tasks':'All groups'}</button>
            <div class="needs-meta">${esc(project)} · ${singleTask?esc(jobs[0].key):qty(jobs.length,'task')}</div>
            ${all.length>1?`<button data-next>${delegated?'Next task':'Next group'} ${icon('arrow')}</button>`:''}</div>`;
        const canAsk=g.assistant.paired&&g.assistant.connected&&kind!=='connection';
        if(singleTask){
            const j=jobs[0];
            main.innerHTML=nav+`<section data-job="${esc(j.id)}">${exceptionDetail(j,shortcut,expanded.has(token(j)),draft?.body,rows,canAsk,g)}</section>`;
            sync();
            return;
        }
        const limit=3,more=jobs.length>limit&&!unfolded.has(current);
        const prepared=jobs.every(j=>j.brief?.state==='done'&&j.brief.id===jobs[0].brief?.id);
        const first=kind==='review'&&!jobs.some(j=>expanded.has(token(j)))?jobs[0]:undefined;
        main.innerHTML=nav+`<h2>${esc(title)}</h2>
            <div class="needs-help">${portrait(kind==='review'?'review':'working')}
                <div>${prepared?advice(jobs,rows):`<p>${esc(guidance(group))}</p>`}
                <div class="needs-actions">${shortcut}${canAsk&&!prepared?'<button class="btn small" data-prepare></button>':''}${merge}</div></div></div>
            ${prepared?'':advice(jobs,rows)}
            ${draft?`<div class="needs-select"><button data-select-all></button><span data-selected></span></div>`:''}
            <div class="needs-rows">${(more?jobs.slice(0,limit):jobs).map(j=>row(j,kind,!!draft?.selected.has(token(j)),first===j||expanded.has(token(j)))).join('')}
            ${more?`<button data-more>Show all ${jobs.length} tasks ${icon('down')}</button>`:''}</div>
            ${draft?`<form><div><label for="needs-update">Edit your update</label><button type="button" data-write>Write my own</button></div><textarea id="needs-update" rows="2" required maxlength="480" placeholder="Add a link, test result or new information…">${esc(draft.body)}</textarea>
            <div><small>Shared on each selected issue. Follow-ups use your Codex allowance. Keep secrets out.</small><button class="btn primary" type="submit"></button></div></form>`:''}`;
        sync();
    }
    function sync(){
        const selected=checked(),n=selected.length;
        const prepare=main.querySelector<HTMLButtonElement>('[data-prepare]');
        if(prepare){
            const batch=forDawn();
            prepare.hidden=!batch.length;
            prepare.textContent='Ask Dawn about '+qty(batch.length,'task');
        }
        if(!draft)return;
        if(group&&individual(group.items[0],g.assistant.delegated)){
            const submit=main.querySelector<HTMLButtonElement>('button[type=submit]')!;
            submit.disabled=!n||!readyReply(draft.body)||busy;
            if(g.assistant.delegated){
                submit.setAttribute('aria-keyshortcuts','Control+Enter Meta+Enter');
                submit.title='Share & resume (Ctrl or ⌘ + Enter)';
            }
            return;
        }
        main.querySelector<HTMLButtonElement>('[data-write]')!.hidden=!Object.values(replies).some(r=>r.draft===draft?.body);
        const btn=main.querySelector<HTMLButtonElement>('[data-select-all]')!;
        btn.textContent=n===eligible.length?'Clear selection':eligible.length===1?'Select task':eligible.length===2?'Select both':'Select all '+eligible.length;
        main.querySelector('[data-selected]')!.textContent=n? (n<=3?names(selected):n+' selected'):'Choose tasks to update';
        const submit=main.querySelector<HTMLButtonElement>('button[type=submit]')!;
        submit.textContent=n?'Send & resume '+n:'Select tasks';
        submit.disabled=!n||!readyReply(draft.body)||busy;
    }
    function find(node:Element){
        const id=node.closest<HTMLElement>('[data-job]')?.dataset.job;
        return group?.items.find(j=>j.id===id);
    }
    function change(next:string){
        main.scrollTop=0;
        current=next;
        render('open');
        if(next){el.classList.add('show-detail');main.focus();}else el.classList.remove('show-detail');
    }
    function lock(value:boolean){
        busy=value;el.inert=value;el.setAttribute('aria-busy',String(value));
    }
    function done(advance=false){
        if(signal.aborted)return;
        lock(false);
        if(!g.assistant.delegated&&visible().length===0){filter='all';query='';el.querySelector('input')!.value='';}
        render(advance?'advance':'refresh');
        main.scrollTop=0;
        if(advance&&g.assistant.delegated&&group)main.focus({preventScroll:true});
        window.dispatchEvent(new Event('guild-refresh-activity'));
    }
    async function prepare(single=false){
        const batch=forDawn();
        if(!batch.length||busy)return;
        lock(true);
        const ok=single&&batch.length===1&&group?.items.length===1||await confirmDialog('Ask Dawn for a private brief?',
            'Dawn will compare the reports and available task evidence for '+names(batch)+
            '. Dawn can investigate with permitted read-only tools and your enabled integrations, hooks, plugins and skills. This uses your Codex allowance for one request. A brief cannot change or approve an assignment.','Prepare brief');
        if(!ok||signal.aborted){lock(false);render();return;}
        receipt=problem='';
        try{
            const reply=await request<{jobId:string}>('/guild/job','POST',{action:'prepare',targets:batch.map(target)});
            // Show the acknowledgement immediately, then follow the live projection.
            const ids=new Set(batch.map(token));
            g={...g,attention:g.attention?.map(j=>ids.has(token(j))?
                {...j,brief:{id:reply.jobId,state:'queued',text:''}}:j)};
        }catch(e){problem=errorMessage(e);}
        done();
    }
    async function run(j:Attention,op:string){
        const approve=op==='approve';
        if(!approve&&j.coordinationHeld)return;
        lock(true);
        const ok=await confirmDialog((approve?'Approve and close ':'Retry ')+(j.key||j.title)+'?',
            approve?'The full result will be shared as an issue comment.':'Check that earlier work had no unintended effects. This starts a fresh attempt and uses your allowance.',
            approve?'Share & close':'Retry run');
        if(!ok||signal.aborted){lock(false);render();return;}
        receipt=problem='';
        try{
            await request('/guild/job','POST',{...target(j),action:op});
            sent.add(token(j));receipt=(j.key||j.title)+(approve?' approved.':' queued.');
        }catch(e){problem=errorMessage(e);}
        done(sent.has(token(j)));
    }
    async function send(){
        const batch=checked(),body=draft?.body.trim();
        if(!batch.length||!body||!readyReply(body)||busy)return;
        lock(true);
        if(batch.length>1&&(!await confirmDialog('Share on '+qty(batch.length,'issue')+'?',
            names(batch)+'\n\n'+body,'Send & resume '+batch.length)||signal.aborted)){lock(false);render();return;}
        problem=receipt='';
        const errors:string[]=[];
        let count=0;
        for(const j of batch){
            if(signal.aborted)break;
            try{
                await command('comments.create',{recordId:j.recordId,body,attention:target(j)});
                count++;sent.add(token(j));
            }catch(e){errors.push((j.key||j.title)+' · '+errorMessage(e));break;}
        }
        if(count){
            drafts.delete((individual(batch[0],g.assistant.delegated)?'exception/':'')+draftKey(eligible));
            const source=g.assistant.delegated&&batch.length===1&&batch[0].key?batch[0].key+' · ':'';
            receipt=source+qty(count,'update')+' shared. Follow-up work queued.';
            const remaining=eligible.filter(j=>!sent.has(token(j)));
            if(errors.length&&remaining.length)drafts.set(draftKey(remaining),{body,selected:new Set()});
        }
        if(errors.length)problem=errors.join(' ')+(batch.length>1?' Stopped sending. Check remaining tasks before trying again.':'');
        done(count>0&&!errors.length);
    }
    el.addEventListener('submit',e=>{e.preventDefault();void send();});
    el.addEventListener('keydown',e=>{
        if(!g.assistant.delegated||e.key!=='Enter'||e.isComposing||e.repeat||busy||e.shiftKey||e.altKey)return;
        if(e.target instanceof HTMLInputElement&&e.target.type==='search'&&group){
            e.preventDefault();
            change(group.key);
            return;
        }
        if(!(e.target instanceof HTMLTextAreaElement)||!(e.ctrlKey||e.metaKey))return;
        e.preventDefault();
        e.target.form?.requestSubmit();
    });
    el.addEventListener('toggle',e=>{
        if(!(e.target instanceof HTMLDetailsElement)||!el.contains(e.target)||e.target.hasAttribute('data-update'))return;
        const j=find(e.target);
        if(j){if(e.target.open)expanded.add(token(j));else expanded.delete(token(j));}
    },true);
    el.addEventListener('input',e=>{
        const node=e.target as HTMLInputElement;
        if(node.type==='search'){query=node.value.trim().toLowerCase();render('open');}
        if(node.type==='checkbox'&&draft){
            const j=find(node);
            if(j){if(node.checked)draft.selected.add(token(j));else draft.selected.delete(token(j));sync();}
        }
        if(node.tagName==='TEXTAREA'&&draft){draft.body=node.value;sync();}
    });
    function selectGap(field:HTMLTextAreaElement){
        if(field.selectionStart!==field.selectionEnd)return;
        const match=/\[[^\]]+\]/.exec(field.value);
        if(match&&Object.values(replies).some(r=>r.draft===field.value)){
            field.setSelectionRange(match.index,match.index+match[0].length);
        }
    }
    let entering=false;
    let lastSubmit:{group:string;time:number;x:number;y:number}|undefined;
    el.addEventListener('pointerdown',e=>{entering=e.target instanceof HTMLTextAreaElement&&e.target!==document.activeElement;});
    el.addEventListener('focusin',e=>{if(e.target instanceof HTMLTextAreaElement)selectGap(e.target);});
    el.addEventListener('click',e=>{
        if(entering&&e.target instanceof HTMLTextAreaElement)selectGap(e.target);
        entering=false;
        const b=(e.target as Element).closest('button');
        if(!b||busy)return;
        // A fast second tap must not publish the next task’s proposed update.
        if((b.type==='submit'&&b.closest('form')||g.assistant.delegated&&b.hasAttribute('data-run-op'))&&e.detail>0){
            if(e.detail>1||lastSubmit&&lastSubmit.group!==current&&e.timeStamp-lastSubmit.time<400&&
                Math.hypot(e.clientX-lastSubmit.x,e.clientY-lastSubmit.y)<24){e.preventDefault();return;}
            lastSubmit={group:current,time:e.timeStamp,x:e.clientX,y:e.clientY};
        }
        const d=b.dataset;
        if(d.needsGroup)change(d.needsGroup);
        if(d.list!==undefined){el.classList.remove('show-detail');list.querySelector<HTMLElement>('[aria-current=true]')?.focus();}
        if(d.next!==undefined&&group)change(all[(all.indexOf(group)+1)%all.length].key);
        if(d.more!==undefined){
            const previous=main.querySelectorAll('article').length;
            unfolded.add(current);render();
            main.querySelectorAll('summary')[previous]?.focus();
        }
        if(d.prepare!==undefined)void prepare();
        if(d.explain!==undefined)void prepare(true);
        if(d.filter||d.clear!==undefined){
            filter=d.filter||'all';
            if(!d.filter){query='';el.querySelector('input')!.value='';}
            change('');
        }
        if(d.write!==undefined&&draft){
            draft.body='';
            const field=main.querySelector('textarea')!;
            field.value='';field.focus();sync();
        }
        if(d.selectAll!==undefined&&draft){
            const clear=checked().length===eligible.length;
            draft.selected=clear?new Set():new Set(eligible.map(token));
            if(!clear)unfolded.add(current);
            render();main.querySelector<HTMLElement>('[data-select-all]')?.focus({preventScroll:true});
        }
        if(d.mix!==undefined&&group){
            const first=group.items[0];
            combined=combined===first.projectId?'':first.projectId;
            change(groups([first],combined)[0].key);
        }
        const j=find(b);
        if(d.runOp&&j)void run(j,d.runOp);
    });
    if(deepLink||initial.assistant.delegated)el.classList.add('show-detail');
    render(initial.assistant.delegated&&route&&!deepLink?'refresh':'open');
    if(initial.assistant.delegated&&route&&deepLink?.projectId===route){
        order=all.filter(b=>b.items[0].projectId===route).map(b=>b.key);
    }
    if(deepLink&&!initial.assistant.delegated)main.querySelector('details[open]')?.scrollIntoView({block:'nearest'});
    return (next:Guild)=>{
        if(signal.aborted)return;
        const same=JSON.stringify(next.attention)===JSON.stringify(g.attention)&&decisionCount(next)===decisionCount(g)&&
            next.assistant.connected===g.assistant.connected&&next.assistant.paired===g.assistant.paired&&
            next.dawnCoordinates===g.dawnCoordinates&&next.assistant.delegated===g.assistant.delegated&&next.assistant.mode===g.assistant.mode;
        g=next;
        if(same||busy)return;
        const active=document.activeElement,writing=active instanceof HTMLTextAreaElement&&main.contains(active);
        const old=current,top=main.scrollTop,previous=draft;
        render();
        if(current===old){
            if(writing&&draft===previous){
                const field=main.querySelector('textarea');
                field?.focus({preventScroll:true});
                field?.setSelectionRange(active.selectionStart,active.selectionEnd);
            }
            main.scrollTop=top;
        }
    };
}
