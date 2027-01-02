import {followUp,responsible,reviewStatus,sharedActionKey,suggestedUpdate,needsMember,teamInbox,teamStatus} from './attention.js';
import {liveQuestions} from './decision-inbox.js';
import {memberGuidance} from './member-guidance.js';
import {blockerFor,memberStep} from './blockers.js';
import {esc,icon} from './ui.js';
import {coordinationHint,type Guild} from './guild-state.js';

type Notice=Guild['notifications'][number];
type Update={title:string; label:string; project?:string; key?:string; agent?:string; at:string;
    message:string; href:string; action:string; notice?:Notice};

function item(row:Update){
    const {title,label,project,key,agent,at,message,href,action,notice}=row;
    const unread=notice&&!notice.read;
    const time=Date.parse(at);
    const date=Number.isFinite(time)?new Date(time).toLocaleString(undefined,{month:'short',day:'numeric',hour:'numeric',minute:'2-digit'}):'';
    const meta=[project,key,agent].filter(Boolean).join(' · ');
    const content=`<strong>${esc(title)}</strong>${message&&message!==title?`<span>${esc(message)}</span>`:''}`;
    return `<article class="g-update" ${unread?'data-new':''}>
        <header><span>${esc(label)}${meta?' · '+esc(meta):''}</span><time datetime="${esc(at)}" title="${esc(new Date(at).toLocaleString())}">${esc(date)}</time></header>
        ${href?`<a href="${esc(href)}">${content}<b>${esc(action)} ${icon('arrow')}</b></a>`:`<div>${content}</div>`}
        ${unread?`<button data-guild-action="read" data-id="${esc(notice.id)}" aria-label="Mark as read · ${esc(title)}">Mark as read</button>`:''}
    </article>`;
}

// Keep each task link and read receipt, even when a single step covers several tasks.
function requestItem(entry:Update|Update[]){
    if(!Array.isArray(entry))return item(entry);
    if(entry.length===1)return item(entry[0]);
    const same=entry.every(row=>row.message.replace(/\s+/g,' ')===entry[0].message.replace(/\s+/g,' '));
    return `<section class="g-update" aria-label="Next step for ${entry.length} tasks"><strong>${same?esc(entry[0].message):'Shared dependency'}</strong>
        ${entry.map(row=>item(same?{...row,message:''}:row)).join('')}</section>`;
}

// Actionability comes from the live inbox. A read receipt cannot create,
// dismiss or approve a task. Link only by server-provided identifiers.
export function notificationFeed(g:Guild) {
    const seen=new Set<string>(), active:(Update|Update[])[]=[], updates:Update[]=[],team:Update[]=[];
    const shared=new Map<string,Update[]>();
    const byJob=new Map(g.notifications.filter(n=>n.jobId).map(n=>[n.jobId,n]));
    for(const j of liveQuestions(g)){
        if(j.followup)continue;
        seen.add(j.id);
        const q=j.question!,approve=!!q.approval;
        active.push({label:approve?'Command approval':'Question',project:j.projectName,at:j.updatedAt||j.at,
            title:j.kind==='chat'?'Dawn needs your input':j.input,message:approve?'A command needs your permission to run.':q.questions[0].question,
            href:'#decisions/'+encodeURIComponent(j.id),action:approve?'Review command':'Answer question',notice:byJob.get(j.id)});
    }
    const decisions=(g.decisions||[]).filter(d=>!d.followup&&!d.answer);
    for(const d of decisions){
        seen.add(d.id);
        active.push({label:'Decision needed',project:d.projectName,key:d.key,agent:d.agentName,at:d.at,
            title:d.title||d.question,message:d.question,href:'#decisions/'+encodeURIComponent(d.id),
            action:d.suggestedReply?'Review suggested reply':'View decision',notice:byJob.get(d.id)});
    }
    for(const j of g.attention||[]){
        if(seen.has(j.id))continue;
        seen.add(j.id);
        const review=j.state==='review', uncertain=j.state==='uncertain'||j.recovery==='unverified';
        const info=memberGuidance(j),status=reviewStatus(j),key=sharedActionKey(j),blocker=blockerFor(j);
        const task={project:j.projectName,key:j.key,agent:j.agentName,at:j.updatedAt||j.at,
            title:j.title,href:'#attention/'+encodeURIComponent(j.id),notice:byJob.get(j.id)};
        if(j.coordinationHeld&&!review){
            active.push({...task,label:'Specialist needed',message:coordinationHint(j),action:'View task'});
            continue;
        }
        if(!needsMember(j,g)){
            if(teamInbox(g)){
                team.push({...task,agent:blocker?.lead||responsible(j),label:teamStatus(j),
                    message:followUp(j),
                    action:'View report'});
                continue;
            }
            updates.push({...task,label:'Waiting',message:status||'Waiting for evidence.',action:'View status'});
            continue;
        }
        if(key){
            const batch=shared.get(key)??[];
            if(!batch.length){shared.set(key,batch);active.push(batch);}
            batch.push({...task,label:uncertain?'Result unconfirmed':'Next step',message:memberStep(j),
                action:uncertain?'Check outcome':'View task'});
            continue;
        }
        const message=review?byJob.get(j.id)?.body||'The work is ready. Check the result before closing the task.':
            blocker?memberStep(j):
            j.workspaceWait?j.workspaceWait:
            uncertain?[status,'Check what finished before trying again.'].filter(Boolean).join(' '):
            j.needsSource?'The team needs the project files before it can continue.':
            info.context||info.reason||info.action||'The team needs help to continue.';
        active.push({...task,label:review?'Ready for review':uncertain?'Result unconfirmed':teamInbox(g)?'Next step':'Waiting for you',message,
            action:review?'Review result':suggestedUpdate(j)?'Review suggested reply':'See next step'});
    }
    for(const n of g.notifications){
        if(n.jobId&&seen.has(n.jobId))continue;
        const question=n.state==='question'||n.title==='Decision needed'||n.title==='Codex has a question';
        const chat=n.state==='chat';
        const href=chat?'#dawn/chat':question?'#decisions'+(n.jobId?'/'+encodeURIComponent(n.jobId):''):
            n.recordId?'#record/'+encodeURIComponent(n.recordId):'';
        const row={label:n.taskTitle?n.title:question?'Decision needed':'Update',project:n.projectName,key:n.key,agent:n.agentName,
            title:n.taskTitle||n.title,message:n.body,at:n.at,href,action:chat?'Open chat':question?'View decision':n.state==='done'?'View result':'Open task',notice:n};
        (question?active:updates).push(row);
    }
    const unread=g.notifications.filter(n=>!n.read).length;
    const total=active.length;
    const more=active.slice(3);
    const heading=g.assistant?.delegated?total+(total===1?' item':' items')+' to review':total+' waiting for you';
    return `<div class="g-update-bar"><h2>${total?heading:team.length?'No requests for you':'You’re all caught up'}</h2>
        ${unread?`<button data-guild-action="read" data-id="">Mark all as read (${unread})</button>`:''}</div>
        ${total?`<section class="g-updates" aria-label="${g.assistant?.delegated?'To review':'Waiting for you'}">${active.slice(0,3).map(requestItem).join('')}
        ${more.length?`<details data-notice-more><summary>Show ${more.length} more</summary>${more.map(requestItem).join('')}</details>`:''}</section>`:''}
        ${team.length?`<h2>Team follow-up · ${team.length}</h2><section class="g-updates" aria-label="Team follow-up">${team.map(item).join('')}</section>`:''}
        ${updates.length?`<h2>Recent updates</h2><section class="g-updates" aria-label="Recent updates">${updates.map(item).join('')}</section>`:
        !total?'<p>New decisions and task results will appear here.</p>':''}`;
}
