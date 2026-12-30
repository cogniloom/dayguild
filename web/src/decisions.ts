import {command} from './api.js';
import {decisionEvidence} from './decision-evidence.js';
import {hiddenField,protectedEdit,writableField} from './field-access.js';
import {recordCan,type ComputedRecord,type Detail,type QueryResult,type UIContext} from './types.js';
import {dialog,errorMessage,esc,icon,plainRecord,toast} from './ui.js';

// Compatibility for imported decisions. New questions use the runner's
// structured request_user_input channel and never need a work record.
const prefix = 'Decision recorded\n';

// Old review cards can ask a member to route work between agents. Match only
// the question and simple routing options. Keep mixed decisions answerable.
const handoffTarget=/ to (?:dawn(?: \(@\d+\))?|@\d+)$/i;
const handoffApproval=/^(?:(?:do you |can you |please )?(?:approve|confirm|authorize|reject|decline) )?(?:(?:the|this|a) )?(?:proposed )?(?:internal |agent )?(?:hand[ -]?off|reassignment)$/i;
const handoffAction=/^(?:(?:should|can|may) (?:i|we) )?(?:hand off|hand (?:this|it) off|reassign|route|send)(?: (?:this|it|(?:this|the) (?:task|issue)|[a-z0-9]+-\d+))?$/i;
const handoffReply=/^(?:yes|no|approve|confirm|reject|decline|wait|hold|defer|keep (?:it )?in review|keep (?:the )?current (?:agent|assignee|assignment))$/i;
function internalHandoff(title:string,context:string[],choices:string[]){
    const clean=(s:string)=>s.replaceAll('**','').trim().replace(/\s+/g,' ').replace(/^question:\s*/i,'').replace(/[?？.]$/,'').trim();
    const routing=(s:string)=>{
        const action=s.replace(handoffTarget,'');
        return handoffApproval.test(action)||(action!==s&&handoffAction.test(action));
    };
    const question=(s:string)=>/^(?:\*\*)?(?:question:|(?:approve|authorize|confirm) )/i.test(s)||/[?？](?:\*\*)?\s*$/.test(s);
    const questions=context.filter(question).map(clean);
    const heading=clean(title);
    if(routing(heading)||question(title))questions.push(heading);
    return questions.length>0&&questions.every(routing)&&choices.every(choice=>{
        const reply=clean(choice).replace(/ \(recommended\)$/i,'');
        return handoffReply.test(reply)||routing(reply);
    });
}

export function readDecision(record:ComputedRecord) {
    if(record.kind!=='decision'||!record.description||hiddenField(record.fieldAccess,'description'))return;
    const text=record.description.trim().replace(/\r\n?/g,'\n');
    if(text.startsWith(prefix)){
        const [answer,...rest]=text.slice(prefix.length).split('\n\n');
        return {answer,context:rest.join('\n\n'),choices:[] as string[]};
    }
    const lines=text.split('\n');
    const choices:string[]=[],context:string[]=[];
    for(const line of lines){
        const option=/^([A-Z])[.)]\s+(.+)$/.exec(line.trim());
        if(option){
            const value=option[2].trim();
            if(option[1]!==String.fromCharCode(65+choices.length)||!value||choices.includes(value)||value.length>512)return;
            choices.push(value);
        }else{
            // Preserve any scope limit after a legacy "Reply …" sentence.
            const rest=line.replace(/^\s*Reply (?:with )?(?:[A-Z0-9]+-\d+ (?:and )?)?A or B(?: in (?:this )?chat)?(?:, or write your own answer here)?\.?\s*/i,'');
            if(rest.trim())context.push(rest.trim());
        }
    }
    if(choices.length<2||choices.length>8||internalHandoff(record.title||'',context,choices))return;
    return {answer:'',context:context.join('\n'),choices};
}

export function eligible(ctx:UIContext,r:ComputedRecord) {
    const base=ctx.boot.bases.find(b=>b.id===r.baseId);
    if(!base||base.archived||base.paused||r.archived||r.status!=='review'||base.statuses.find(s=>s.id===r.status)?.category!=='active')return false;
    const people=ctx.boot.resources;
    if(!people.some(a=>a.id==='dawn'&&a.kind==='agent'&&!a.archived))return false;
    const assigned=r.assignees||[];
    // Never replace a team, another agent, or an active Dawn assignment.
    if(assigned.length>1||assigned.some(id=>!people.some(a=>a.id===id&&a.kind==='person')))return false;
    return (ctx.boot.user.role==='admin'||people.some(a=>a.userId===ctx.boot.user.id&&assigned.includes(a.id)))&&
        recordCan(ctx,r,'records.write')&&writableField(r.fieldAccess,'description')&&writableField(r.fieldAccess,'assignees');
}

export function answerUpdate(record:ComputedRecord,answer:string){
    const question=readDecision(record);
    if(!question||question.answer||!answer.trim())throw new Error('Review the current question before answering.');
    const original=plainRecord(record);
    // Two newlines delimit the original scope on imported cards.
    const description=prefix+answer.trim().replace(/[\r\n]+/g,'\n')+(question.context?'\n\n'+question.context:'');
    // One versioned records.save writes the answer and schedules Dawn through
    // guildCommit. Its request receipt also makes transport retries safe.
    return protectedEdit(original,{...original,description,assignees:['dawn']},record.fieldAccess);
}

function showQuestion(ctx:UIContext,r:ComputedRecord,detail?:Detail){
    const q=readDecision(r);
    if(!q||ctx.boot.bases.some(b=>b.id===r.baseId&&b.paused))return;
    const routed=r.assignees?.includes('dawn');
    const pending=!q.answer&&q.choices.length>0&&eligible(ctx,r);
    if(!pending&&(!detail||(!q.answer&&!routed)))return;
    const card=document.createElement('article');
    card.className='dg-question';
    card.dataset.projectId=r.baseId;
    const project=ctx.boot.bases.find(b=>b.id===r.baseId)?.name;
    const own=detail?.comments?.filter(c=>c.authorId===ctx.boot.user.id).sort((a,b)=>b.createdAt.localeCompare(a.createdAt))[0];
    const reply=q.answer||own?.body;
    const evidence=decisionEvidence(ctx,r,q.context);
    card.innerHTML=`<div class="dg-source">${esc(project)} · ${esc(r.key)}</div>
        <h3>${esc(r.title)}</h3>
        ${q.context?`<p>${evidence.html}</p>`:''}
        <div class="dg-response" aria-live="polite"></div>`;
    evidence.bind(card);
    const panel=card.querySelector<HTMLElement>('.dg-response')!;
    if(!pending){
        panel.innerHTML=`${reply?`<strong>${q.answer?'Answer':'Your reply'}</strong><p>${esc(reply)}</p>`:''}
          <small>${routed?'Assigned to Dawn':'Answer saved'}</small>`;
        return card;
    }
    panel.innerHTML=`<div class="dg-options">${q.choices.map((choice,index)=>
        `<button type="button" class="dg-choice" data-choice="${index}"><span>${esc(choice)}</span>${icon('arrow')}</button>`).join('')}</div>
        <small>Choose once to assign this decision to Dawn and send your answer.</small>
        <details><summary>Write a different answer or add a note</summary>
          <form><textarea aria-label="Your answer" maxlength="2048" required rows="2"></textarea>
          <button type="submit" class="btn primary">Send to Dawn</button></form></details>
        <span role="alert"></span>`;
    let saving=false;
    const send=async(answer:string)=>{
        if(saving)return;
        if(!answer.trim()){
            panel.querySelector('[role=alert]')!.textContent='Write an answer or choose an option.';
            return;
        }
        saving=true;
        const buttons=panel.querySelectorAll('button,textarea');
        buttons.forEach(el=>el.setAttribute('disabled',''));
        panel.setAttribute('aria-busy','true');
        let saved:ComputedRecord;
        try {
            saved=await command<ComputedRecord>('records.save',answerUpdate(r,answer));
            Object.assign(r,saved);
        }catch(error){
            saving=false;
            panel.removeAttribute('aria-busy');
            buttons.forEach(el=>el.removeAttribute('disabled'));
            panel.querySelector('[role=alert]')!.textContent=errorMessage(error);
            return;
        }
        panel.removeAttribute('aria-busy');
        // A replayed save can return the newer record. Show only what it confirms.
        const reply=readDecision(saved)?.answer;
        const assigned=reply&&saved.assignees?.includes('dawn');
        const status=assigned?'Assigned to Dawn':reply?'Answer saved':'Decision updated';
        panel.innerHTML=`<strong>${status}</strong>${reply?`<p>${esc(reply)}</p>`:''}`;
        window.dispatchEvent(new CustomEvent('legacy-decision-saved',{detail:r.id}));
        window.dispatchEvent(new Event('guild-refresh-activity'));
        toast(assigned?'Answer saved and assigned to Dawn.':status+'.');
    };
    panel.querySelectorAll<HTMLButtonElement>('[data-choice]').forEach((btn,i)=>btn.onclick=()=>{
        const note=panel.querySelector('textarea')!.value.trim();
        void send([q.choices[i],note].filter(Boolean).join('\n'));
    });
    panel.querySelector('form')!.onsubmit=event=>{
        event.preventDefault();
        void send(panel.querySelector('textarea')!.value);
    };
    return card;
}

export function openDecision(ctx:UIContext,detail:Detail,edit:()=>void){
    const card=showQuestion(ctx,detail.record,detail);
    if(!card)return false;
    const d=dialog('Decision','',{footer:'<button type="button" class="btn" data-details>View details</button>'});
    d.el.dataset.projectId=detail.record.baseId;
    d.body.append(card);
    d.footer.querySelector<HTMLButtonElement>('[data-details]')!.onclick=()=>{d.close();edit();};
    return true;
}

export function mountDecisions(root:HTMLElement,ctx:UIContext,records:ComputedRecord[]){
    const cards=records.flatMap(r=>showQuestion(ctx,r)??[]);
    if(!cards.length)return;
    const section=document.createElement('section');
    section.className='dg-decisions';
    section.setAttribute('aria-label','Questions for you');
    section.innerHTML='<h2>Questions for you</h2>';
    section.append(...cards);
    root.prepend(section);
}

export async function pendingDecisions(signal:AbortSignal,includeHistory=false){
    const records:ComputedRecord[]=[];
    for(;;){
        const page=await command<QueryResult>('records.list',{includeChildren:true,filters:[
            {field:'kind',op:'eq',value:'decision'},...(includeHistory?[]:[{field:'status',op:'eq',value:'review'}])
        ],offset:records.length,limit:100},signal);
        if(!page.records?.length)break;
        records.push(...page.records);
        if(records.length>=page.total)break;
    }
    return records;
}
