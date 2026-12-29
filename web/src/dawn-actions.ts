import {command,request} from './api.js';
import {suggestedUpdate} from './attention.js';
import {memberGuidance,decisionExplanation} from './member-guidance.js';
import {readyReply} from './attention-guide.js';
import {decisionCount,proposedAnswer} from './decision-inbox.js';
import {portrait} from './dawn.js';
import type {Guild} from './guild-state.js';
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

// The member sees one concrete next step. Preserve an in-progress edit on
// refresh, and never swap in another action underneath a pending tap.
function dawnActions(g:Guild,first?:Prompt,urgent?:Guild['jobs'][number]) {
    if(!g.assistant.delegated)return '';
    const decisions=decisionCount(g),tasks=g.attention?.length||0;
    const total=decisions+tasks;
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
          </div></article>`;
    }
    const a=g.assistant;
    const ready=g.autonomousRunner??(a.autonomy&&a.recovery!=='unavailable');
    const setup=!a.paired||!a.connected||!a.online||!a.background||!ready;
    const title=urgent?.question?.approval?'A command needs approval':urgent?'A live question is waiting':total?'Your input is needed':
        setup?'Delegated work is paused':followup?'No new decisions':'Nothing needs your attention';
    const detail=urgent?.question?.approval?'Review the exact command and working folder.':urgent?urgent.input:
        total?'Open the current request to continue.':!a.online?'Open Dayguild Connect on your paired computer.':
        !a.connected||!a.paired?'Sign in to your paired Codex account.':!a.background?'Enable background work to start assignments.':
        !ready?'Enable autonomous execution in Dayguild Connect on a paired computer.':
        followup?'A previous conversation has a follow-up.':'Dawn is handling eligible reviews and fixes.';
    const target=urgent?liveLink:
        total?nav:setup?jump('codex','Check connection'):followup?jump('decisions/'+encodeURIComponent(followup.id),'View follow-up'):jump('codex/defaults','Delegation settings');
    return `<div class="g-card dawn-line dawn-summary">${portrait(total?'question':setup?'concern':'welcome')}<div><h2>${esc(title)}</h2><p>${esc(detail)}</p></div>${target}</div>`;
}

// Offer the one-field path only where the normal task editor does not need
// additional required fields. Never guess a destination among several projects.
function assignable(ctx:UIContext){
    if(!ctx.boot.resources.some(r=>r.id==='dawn'&&r.kind==='agent'&&!r.archived))return [];
    return ctx.boot.bases.filter(b=>b.kind==='project'&&activeBase(b)&&b.types?.includes('task')&&
        b.statuses.some(s=>s.category==='todo')&&!b.fields?.some(f=>f.required)&&can(ctx,'records.write',b.id));
}
export function assignForm(g:Guild,ctx:UIContext){
    if(!g.setup.done||!g.assistant.connected||!g.assistant.background)return '';
    const bases=assignable(ctx);
    if(!bases.length)return '';
    const dest=bases.length===1?`<input type="hidden" name="project" value="${esc(bases[0].id)}"><strong>${esc(bases[0].name)}</strong>`:
        `<select name="project" required aria-label="Project"><option value="">Choose project</option>${bases.map(b=>option(b.id,b.name,'')).join('')}</select>`;
    return `<form class="g-card dawn-assign" data-op="assign">
        <label>What should Dawn do next?<textarea rows="2" name="goal" maxlength="4000" required placeholder="Describe the outcome you want…"></textarea></label>
        <div class="dawn-line">${dest}<button type="submit" class="btn primary">Assign to Dawn</button></div>
        <small>Creates a shared task. Background work uses your Codex allowance.</small>
    </form>`;
}
export function newAssignment(g:Guild,ctx:UIContext,project:string,input:string){
    const base=assignable(ctx).find(b=>b.id===project);
    const goal=input.trim();
    if(!g.setup.done||!g.assistant.connected||!g.assistant.background||!base)throw new Error('Choose an active project with background work enabled.');
    if(!goal||goal.length>4000)throw new Error('Enter a goal of up to 4,000 characters.');
    const title=[...goal.split(/\r?\n/,1)[0]].slice(0,120);
    const encoder=new TextEncoder();
    while(encoder.encode(title.join('')).length>240)title.pop();
    const line=title.join('').trim();
    return {baseId:base.id,title:line,description:goal===line?'':goal,kind:'task',status:base.statuses.find(s=>s.category==='todo')!.id,
        priority:'normal',assignees:['dawn']};
}
