import {command,request} from './api.js';
import {attentionCount,needsMember,pendingCheck,teamInbox,sharedActionKey,attentionSummary,reviewStatus,suggestedUpdate} from './attention.js';
import {memberGuidance,decisionExplanation} from './member-guidance.js';
import {blockerFor,memberStep} from './blockers.js';
import {readyReply} from './attention-guide.js';
import {decisionCount,proposedAnswer} from './decision-inbox.js';
import {portrait} from './dawn.js';
import type {Attention,Guild} from './guild-state.js';
import {activeBase,can,type UIContext} from './types.js';
import {esc,icon,option} from './ui.js';

type Prompt={
    kind:'answer'|'comment'; id:string; version:number; recordVersion:number; recordId:string;
    projectId:string; label:string; title:string; action:string; explanation:string; reason:string; draft:string;
};

// Only the server's own versioned, actionable projections qualify. A brief,
// command, hire, uncertain result or unstructured report is never actionable here.
export function suggestions(g:Guild) {
    const list:Prompt[]=[];
    if(!g.assistant.delegated)return list;
    for(const d of g.decisions||[]){
        const draft=proposedAnswer(d);
        if(!d.id||!d.recordId||!d.projectId||d.followup||!readyReply(draft)||!d.recommendation||!d.version||!d.recordVersion)continue;
        list.push({kind:'answer',id:d.id,version:d.version,recordVersion:d.recordVersion,recordId:d.recordId,projectId:d.projectId,
            label:[d.projectName,d.key].filter(Boolean).join(' · '),title:d.title,action:d.question,explanation:decisionExplanation(d.context),reason:d.recommendation,draft});
    }
    for(const j of g.attention||[]){
        const draft=suggestedUpdate(j);
        if(!j.id||!j.recordId||!j.projectId||!draft||!j.recommendation||!j.version||!j.recordVersion||j.state!=='blocked'||j.needsSource||j.workspaceWait||j.waitingForBackground||j.recovery==='unverified')continue;
        const {action,context,tried,reason}=memberGuidance(j);
        list.push({kind:'comment',id:j.id,version:j.version,recordVersion:j.recordVersion,recordId:j.recordId,projectId:j.projectId,
            label:[j.projectName,j.key].filter(Boolean).join(' · '),title:j.title,action,
            explanation:[context,tried,reason].filter(Boolean).join(' '),reason:j.recommendation,draft});
    }
    return list;
}
const identity=(g:Guild,p:Prompt)=>JSON.stringify([g.id,g.userId,g.assistant.delegationVersion,p.kind,p.id,p.recordId,p.projectId,p.version,p.recordVersion]);

export function replyTarget(g:Guild,key:string) {
    return suggestions(g).find(p=>identity(g,p)===key);
}
export function sendSuggestion(g:Guild,key:string,raw:string) {
    const p=replyTarget(g,key);
    if(!p)throw new Error('This request changed. Open the latest request before replying.');
    const {id,version,recordVersion,recordId}=p, body=raw.trim();
    if(!readyReply(body))throw new Error('Write your reply in up to 480 characters.');
    return p.kind==='answer'?
        request('/guild/decision','POST',{id,version,recordVersion,answer:body}):
        command('comments.create',{recordId,body,attention:{id,version,recordVersion}});
}

// Keep the displayed audience and version stable while a member reads or edits.
// After a send, only advance to a request that was already present and unchanged.
export function homeQueue(){
    let order:string[]|undefined;
    let editing='',advance=false;
    return {
        sent(key:string){
            order=order?.filter(k=>k!==key);
            editing='';
            advance=true;
        },
        render(g:Guild) {
            const items=new Map(suggestions(g).map(p=>[identity(g,p),p]));
            if(!items.size)order=undefined;
            else if(!order)order=[...items.keys()];
            else if(advance)order=order.filter(k=>items.has(k));
            advance=false;
            const key=order?.[0]||'';
            const selected=items.get(key);
            const live=g.jobs.filter(j=>j.state==='running'&&j.interactive&&j.question?.questions.length&&j.turnRef&&!j.pending&&!j.followup);
            const urgent=live.find(j=>j.question?.approval)||live[0];
            // A live request gets priority on entry, without displacing an open reply.
            const show=urgent&&key!==editing?undefined:selected;
            editing=show?key:'';
            return dawnActions(g,show,urgent);
        }
    };
}

const jump=(href:string,label:string)=>`<a href="#${href}">${esc(label)} ${icon('arrow')}</a>`;
const count=(n:number,name:string)=>n+' '+name+(n===1?'':'s');
const taskLinks=(batch:Attention[])=>batch.map(j=>jump('attention/'+encodeURIComponent(j.id),j.key||j.title)).join('');

// Group links for reading only. A shared dependency can precede a QA result.
function checks(rows:Attention[],g:Guild){
    const reports=privateReports(rows);
    const waits=new Map<string,Attention[]>();
    for(const j of rows){
        const status=reviewStatus(j);
        if(!status||blockerFor(j)||j.verification?.state==='running')continue;
        const batch=waits.get(status)??[];
        batch.push(j);
        waits.set(status,batch);
    }
    const reasons=[...waits].map(([status,batch])=>
        `<div class="g-line"><strong>${esc(status)}</strong>${taskLinks(batch)}</div>`).join('');
    const inspected=rows.filter(j=>j.verification&&!j.reviewStale);
    const steps=new Map<string,Attention[]>();
    type State=NonNullable<Attention['verification']>['state'];
    const states={running:'pending',waiting:'waiting',verified:'verified',failed:'inconclusive'};
    const byState=new Map<State,Attention[]>();
    for(const j of inspected){
        const {state}=j.verification!;
        const items=byState.get(state)??[];
        items.push(j);
        byState.set(state,items);
    }
    for(const j of rows){
        const key=sharedActionKey(j)||(blockerFor(j)?.human?'task/'+j.id:'');
        if(!key||!needsMember(j,g)||!memberStep(j))continue;
        const batch=steps.get(key)??[];
        batch.push(j);
        steps.set(key,batch);
    }
    if(!inspected.length&&!steps.size)return reasons+reports;
    const links=[...byState].map(([state,batch])=>
        `<div class="g-line"><strong>${states[state]}</strong>${taskLinks(batch)}</div>`).join('');
    const counts=[...byState].map(([state,batch])=>batch.length+' '+states[state]);
    const entries=[...steps.values()].sort((a,b)=>b.length-a.length).map(batch=>{
        const j=batch[0],action=memberStep(j);
        const scope=batch.some(other=>other.projectId!==j.projectId)?'Across projects':j.projectName||'Project';
        return `<details class="g-platform" data-panel="step-${esc(j.id)}">
            <summary>${esc(action)}<small>${esc(scope)} · ${count(batch.length,'task')}</small></summary>
            <div class="g-line">${taskLinks(batch)}</div></details>`;
    });
    const more=entries.length>2?`<details class="g-platform" data-panel="more-steps">
        <summary>${count(entries.length-2,'more step')}</summary>${entries.slice(2).join('')}</details>`:'';
    const pending=rows.some(j=>j.brief?.state==='running'||j.brief?.state==='queued');
    return `<section class="g-stack" data-panel="verification">
        ${counts.length?`<details data-panel="check-status"><summary>Independent QA · ${counts.join(' · ')}</summary>
            <div class="g-stack">${links}</div></details>`:''}
        ${reasons}
        ${entries.length?`<div class="g-platforms" role="group" aria-label="Next steps">${entries.slice(0,2).join('')}${more}</div>`:''}
        ${reports&&!pending?`<details data-panel="prior-reports"><summary>Private reports by project</summary>${reports}</details>`:reports}
    </section>`;
}

// Only the current attention projection can supply a private brief. Group
// the reading experience, never the replies, approvals or task versions.
function privateReports(rows:Attention[]){
    const projects=new Map<string,Map<string,Attention[]>>();
    for(const j of rows){
        if(!j.brief?.id||!j.projectId)continue;
        const reports=projects.get(j.projectId)??new Map<string,Attention[]>();
        const batch=reports.get(j.brief.id)??[];
        batch.push(j);
        reports.set(j.brief.id,batch);
        projects.set(j.projectId,reports);
    }
    if(!projects.size)return '';
    const entries=[...projects].map(([project,reports])=>{
        const batches=[...reports.values()];
        const tasks=batches.flat();
        const statuses=new Map<string,number>();
        const body=batches.map(batch=>{
            const {id,state,text}=batch[0].brief!;
            const status=state==='done'?'ready':state==='running'?'in progress':state==='queued'?'queued':'unavailable';
            statuses.set(status,(statuses.get(status)||0)+1);
            return `<div data-panel="brief-${esc(id)}">
                <div class="g-line">${taskLinks(batch)}
                  ${batches.length>1?`<small>Check ${status}</small>`:''}</div>
                ${state==='done'?`<p class="g-text">${esc(text)}</p>`:''}</div>`;
        }).join('');
        const status=[...statuses].map(([label,n])=>(batches.length>1?count(n,'check'):'Check')+' '+label).join(' · ');
        return `<details class="g-platform" data-panel="project-${esc(project)}">
            <summary>${esc(tasks[0].projectName||'Project')}<small>${count(tasks.length,'task')} · ${status}</small></summary>
            <div class="g-stack">${body}</div></details>`;
    });
    const more=entries.length>3?`<details class="g-platform" data-panel="more-projects">
        <summary>${count(entries.length-3,'more project')}</summary>${entries.slice(3).join('')}</details>`:'';
    return `<section class="g-stack"><h3>Dawn’s private checks</h3>
        <div class="g-platforms">${entries.slice(0,3).join('')}${more}</div></section>`;
}

// The member sees one concrete next step. Preserve an in-progress edit on
// refresh, and never swap in another action underneath a pending tap.
function dawnActions(g:Guild,first?:Prompt,urgent?:Guild['jobs'][number]) {
    if(!g.assistant.delegated)return '';
    const rows=g.attention||[];
    const decisions=decisionCount(g),tasks=rows.length;
    const actionable=attentionCount(rows,g);
    const team=teamInbox(g)?rows.filter(j=>!needsMember(j,g)):[];
    const checking=team.filter(pendingCheck).length;
    const total=decisions+actionable;
    const followup=g.decisions?.find(d=>d.followup)||g.jobs.find(j=>j.followup&&j.question?.questions.length&&j.turnRef&&!j.pending&&j.state==='running');
    const liveLink=urgent?jump('decisions/'+encodeURIComponent(urgent.id),urgent.question?.approval?'Review command':'Answer now'):'';
    const nav=`<div class="dawn-links">${liveLink}${decisions?jump('decisions',count(decisions,'decision')):''}${tasks?jump('attention',count(tasks,'task')):''}</div>`;
    if(first){
        const shared=first.kind==='comment';
        const where=(shared?'attention/':'decisions/')+encodeURIComponent(first.id);
        return `<article class="g-card dawn-next">
          <div class="dawn-line"><strong>${esc(first.label)}</strong>${nav}</div>
          <div class="dawn-prompt">${portrait('question')}<div><h2 aria-live="polite">${esc(first.title)}</h2>
            <p>${esc(first.action)}</p>${first.explanation?`<small>${esc(first.explanation)}</small>`:''}</div></div>
          <div class="dawn-response">
            <div><strong>Dawn recommends</strong><p>${esc(first.reason)}</p>${jump(where,'View details')}</div>
            <form data-op="suggestion" data-id="${esc(identity(g,first))}">
              <label>${shared?'Shared issue comment':'Private answer'}<textarea rows="2" name="reply" required maxlength="480">${esc(first.draft)}</textarea></label>
              <div class="dawn-line"><small>${shared?'Posts to this task and resumes work.':'Sent to your agent only.'} Uses your Codex allowance.</small>
               <button type="submit" class="btn primary">${shared?'Share &amp; resume':'Send reply'}</button></div>
            </form>
          </div>${checks(rows,g)}</article>`;
    }
    const a=g.assistant;
    const ready=g.autonomousRunner??(a.autonomy&&a.recovery!=='unavailable');
    const setup=!a.paired||!a.connected||!a.online||!a.background||!ready;
    const projects=new Set(rows.map(j=>j.projectId)).size;
    const title=urgent?.question?.approval?'A command needs approval':urgent?'A live question is waiting':
        decisions?count(decisions,'decision')+' waiting':setup?'Delegated work is paused':
        team.length&&!actionable?'Team follow-up':tasks&&actionable<tasks?(actionable?count(actionable,'item')+' to review':'No reply needed'):
        tasks?count(tasks,'task')+(projects>1?' across '+count(projects,'project'):' in '+(rows[0].projectName||'this project')):
        followup?'No new decisions':'Nothing needs your attention';
    const detail=urgent?.question?.approval?'Review the exact command and working folder.':urgent?urgent.input:
        decisions?'Open Decisions to review the available choices.':!a.online?'Open Dayguild Connect on your paired computer.':
        !a.connected||!a.paired?'Sign in to your paired Codex account.':!a.background?'Enable background work to start assignments.':
        !ready?'Enable autonomous execution in Dayguild Connect on a paired computer.':
        team.length?count(team.length,'task')+' with the team. '+(checking?count(checking,'task')+' pending a check.':'No check queued for these tasks. Open the inbox to see what can restart them.'):tasks?'':
        followup?'A previous conversation has a follow-up.':'Dawn is handling eligible reviews and fixes.';
    const target=urgent?liveLink:decisions?nav:tasks?jump('attention',actionable<tasks?'View all '+count(tasks,'task')+(projects>1?' across '+count(projects,'project'):''):'View tasks'):setup?jump('codex','Check connection'):
        followup?jump('decisions/'+encodeURIComponent(followup.id),'View follow-up'):jump('codex/defaults','Delegation settings');
    return `<div class="g-card dawn-summary"><div class="dawn-line">${portrait(total?'question':setup?'concern':'welcome')}
        <div><h2>${esc(title)}</h2>${detail?`<p>${esc(detail)}</p>`:''}
        ${tasks?`<p>${esc(attentionSummary(rows))}</p>`:''}</div>${target}</div>${checks(rows,g)}</div>`;
}

// Offer the one-field path only where the normal task editor does not need
// additional required fields. Never guess a destination among several projects.
function assignable(ctx:UIContext){
    if(!ctx.boot.resources.some(r=>r.id==='dawn'&&r.kind==='agent'&&!r.archived))return [];
    return ctx.boot.bases.filter(b=>b.kind==='project'&&activeBase(b)&&b.types?.includes('task')&&
        b.statuses.some(s=>s.category==='todo')&&!b.fields?.some(f=>f.required)&&can(ctx,'records.write',b.id));
}
// Match only complete skill and role names. Keep the chosen agent visible
// before submitting records.save, even when Dawn cannot take the task.
function teammates(g:Guild,ctx:UIContext){
    return ctx.boot.resources.filter(r=>r.kind==='agent'&&!r.archived&&(!g.dawnCoordinates||r.id!=='dawn'));
}
function goalRecipient(g:Guild,ctx:UIContext,goal:string,choice:string){
    const team=teammates(g,ctx);
    if(choice)return team.find(r=>r.id===choice);
    if(team.length===1)return team[0];
    const dawn=team.find(r=>r.id==='dawn');
    if(!g.dawnCoordinates&&!g.assistant.delegated)return dawn;
    const words=(value:string)=>' '+value.toLowerCase().replace(/[^\p{L}\p{N}+#]+/gu,' ').trim()+' ';
    const text=words(goal);
    const matches=team.filter(r=>r.id!=='dawn'&&[r.role,...(r.skills||[])].some(label=>{
        const phrase=words(label||'');
        return phrase.trim().length>=3&&text.includes(phrase);
    }));
    if(matches.length===1)return matches[0];
    if(g.dawnCoordinates)return;
    const generalists=team.filter(r=>r.id!=='dawn'&&r.role==='Project specialist');
    return !matches.length&&generalists.length===1?generalists[0]:dawn;
}

const chooseSpecialist='Choose a specialist or include a matching skill in the goal.';
export function previewAssignment(form:HTMLFormElement,g:Guild,ctx:UIContext){
    const button=form.querySelector<HTMLButtonElement>('button[type=submit]');
    if(!button)return;
    const data=new FormData(form);
    const agent=goalRecipient(g,ctx,String(data.get('goal')||''),String(data.get('teammate')||''));
    button.textContent=agent?'Assign to '+(agent.name||'Dawn'):'Choose a specialist';
    const select=form.querySelector<HTMLSelectElement>('[name=teammate]');
    if(select)select.required=!agent;
    const hint=form.querySelector<HTMLElement>('[data-assignment-hint]');
    if(hint)hint.textContent=agent?'':chooseSpecialist;
    form.dataset.agent=agent?.id||'';
}

export function assignForm(g:Guild,ctx:UIContext){
    if(!g.setup.done||!g.assistant.connected||!g.assistant.background)return '';
    const bases=assignable(ctx);
    if(!bases.length)return '';
    const dest=bases.length===1?`<input type="hidden" name="project" value="${esc(bases[0].id)}"><strong>${esc(bases[0].name)}</strong>`:
        `<select name="project" required aria-label="Project"><option value="">Choose project</option>${bases.map(b=>option(b.id,b.name,'')).join('')}</select>`;
    const team=teammates(g,ctx);
    if(!team.length)return `<div class="g-card dawn-assign"><strong>Dawn coordinates your team.</strong>
        <p>${g.owner?'Add a specialist in <a href="#resources">Resources</a> to take new tasks.':'The Guild owner can add a specialist to take new tasks.'}</p></div>`;
    const agent=goalRecipient(g,ctx,'','');
    const auto=g.dawnCoordinates||g.assistant.delegated;
    const control=team.length>1?`<select name="teammate" aria-label="Assign to"${agent?'':' required'}>
        ${auto?option('','Auto · match skills',''):''}
        ${team.map(r=>option(r.id,r.name+(r.role?' · '+r.role:''),auto?'':'dawn')).join('')}</select>`:'';
    return `<form class="g-card dawn-assign" data-op="assign" data-agent="${esc(agent?.id||'')}">
        <label>What should the team do next?<textarea rows="2" name="goal" maxlength="4000" required placeholder="Describe the outcome you want…"></textarea></label>
        <div class="dawn-line">${dest}${control}<button type="submit" class="btn primary" aria-live="polite">${agent?'Assign to '+esc(agent.name||'Dawn'):'Choose a specialist'}</button></div>
        ${!agent?`<small data-assignment-hint>${chooseSpecialist}</small>`:''}
        <small>Creates a shared task. Background work uses your Codex allowance.</small>
    </form>`;
}
export function newAssignment(g:Guild,ctx:UIContext,project:string,input:string,choice='',preview?:string){
    const base=assignable(ctx).find(b=>b.id===project);
    const goal=input.trim();
    if(!g.setup.done||!g.assistant.connected||!g.assistant.background||!base)throw new Error('Choose an active project with background work enabled.');
    if(!goal||goal.length>4000)throw new Error('Enter a goal of up to 4,000 characters.');
    const agent=goalRecipient(g,ctx,goal,choice);
    if(!agent)throw new Error(choice?'That agent is unavailable. Choose a current specialist.':chooseSpecialist);
    if(preview!==undefined&&agent.id!==preview)throw new Error('The team changed. Check the recipient and submit again.');
    const title=[...goal.split(/\r?\n/,1)[0]].slice(0,120);
    const encoder=new TextEncoder();
    while(encoder.encode(title.join('')).length>240)title.pop();
    const line=title.join('').trim();
    return {baseId:base.id,title:line,description:goal===line?'':goal,kind:'task',status:base.statuses.find(s=>s.category==='todo')!.id,
        priority:'normal',assignees:[agent.id]};
}
