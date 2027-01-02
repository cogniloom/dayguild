import type {Attention,Blocker} from './guild-state.js';
import {esc} from './ui.js';

// Only group the current member's server-projected dependencies. A linked
// issue, common category, similar text or shared agent is never a group ID.
export function blockerFor(j:Attention) {
    if(j.state==='review'||j.question||j.coordinationHeld||
        j.recovery==='held'||j.recovery==='limit')return;
    return j.blocker;
}
export function dependencyKey(j:Attention) {
    const b=blockerFor(j);
    return b?.group&&b.kind!=='decision'?JSON.stringify(['blocker',b.group]):'';
}

// This grouping controls reading order only. The originals, their versions
// and every reply target stay separate, including across projects.
export function dependencySections<T>(items:T[],task:(item:T)=>Attention){
    const sections:T[][]=[],shared=new Map<string,T[]>();
    for(const item of items){
        const id=dependencyKey(task(item));
        const section=id&&shared.get(id);
        if(section)section.push(item);
        else{
            const row=[item];
            sections.push(row);
            if(id)shared.set(id,row);
        }
    }
    return sections;
}

// Shared and Waiting are optional filters within the current owner's list,
// never a source of new member actions.
export function dependencyFilters(rows:Attention[]){
    const shared=new Set(dependencySections(rows,j=>j).filter(section=>section.length>1).map(section=>dependencyKey(section[0])));
    const waiting=new Set(rows.filter(j=>{
        const b=blockerFor(j);
        return b&&!b.human&&(b.state==='waiting'||b.state==='held'||b.state==='checked'&&b.kind==='external');
    }));
    return {shared,waiting};
}

const stages={implementation:'Implementation',verification:'Verification',release:'Release'};
const states={waiting:'Waiting',eligible:'Ready for pickup',checking:'In progress',checked:'Checked, still open',stopped:'Check stopped',held:'On hold'};
const kinds={evidence:'Evidence',access:'Access',implementation:'Local work',external:'External dependency',interrupted:'Interrupted',decision:'Decision needed'};

export function blockerStatus(b:Blocker){
    return [stages[b.stage],states[b.state]].join(' · ');
}

// Team instructions are never a proposed reply. Show an explicit current
// request when present, otherwise the condition that requires a person.
export function memberStep(j:Attention){
    const b=blockerFor(j);
    if(b&&!b.human)return '';
    const action=!j.reviewStale&&j.verification?.state==='waiting'&&j.verification.action?.trim();
    return b?.request||action||b?.trigger||b?.next||'';
}

export function dependencyHeading(items:Attention[]){
    const first=blockerFor(items[0]);
    if(!first||items.length<2)return '';
    const same=(field:'next'|'trigger'|'kind')=>items.every(j=>blockerFor(j)?.[field]===first[field]);
    const request=memberStep(items[0]);
    const heading=request&&items.every(j=>memberStep(j)===request)&&request||
        same('next')&&first.next||same('trigger')&&first.trigger||same('kind')&&kinds[first.kind]||'';
    const lead=items.every(j=>!blockerFor(j)?.human)?'Team · ':'';
    return `<header><span>${lead}Shared dependency · ${items.length} tasks</span>${heading?`<strong>${esc(heading)}</strong>`:''}</header>`;
}

function relatedTasks(j:Attention,b:Blocker,rows:Attention[]){
    const id=dependencyKey(j);
    const peers=rows.filter(other=>other.id!==j.id&&id&&dependencyKey(other)===id);
    const link=(other:Attention)=>`<a href="#attention/${encodeURIComponent(other.id)}" title="${esc(other.title)}">${esc(other.key||other.title)}</a>`;
    const related=[...new Set(b.related||[])].filter(key=>key!==j.key&&!peers.some(r=>r.key===key));
    const links=related.map(key=>{
        const matches=rows.filter(other=>other.key===key);
        return matches.length===1?link(matches[0]):esc(key);
    });
    return `${peers.length?`<p>Same dependency · ${peers.map(link).join(' · ')}</p>`:''}
        ${links.length?`<p>Related · ${links.join(' · ')}</p>`:''}`;
}

export function blockerDetail(j:Attention,b:Blocker,rows:Attention[],cycle=''){
    const interrupted=b.kind==='interrupted'||j.state==='uncertain'||j.recovery==='unverified';
    const finding=j.reviewStale?'':b.finding?.trim();
    const request=memberStep(j);
    return `<div class="needs-brief needs-blocker">
        <strong>${esc(blockerStatus(b))}</strong> <small>${esc(kinds[b.kind])}</small>
        ${interrupted?'<p>The previous run was interrupted. Its outcome is unconfirmed.</p>':''}
        ${request?`<p><span>For you</span> ${esc(request)}</p>`:''}
        ${cycle?`<p>${esc(cycle)}</p>`:b.next&&b.next!==request?`<p><span>Team’s next step</span> ${esc(b.next)}</p>`:''}
        ${b.trigger&&b.trigger!==b.next&&b.trigger!==request?`<p><span>What can move this forward</span> ${esc(b.trigger)}</p>`:''}
        ${j.reviewStale?'<p>Evidence changed since the last check.</p>':''}
        ${finding&&finding!==b.next&&finding!==b.trigger?`<p><span>Latest finding</span> ${esc(finding)}</p>`:''}
        ${relatedTasks(j,b,rows)}
    </div>`;
}
