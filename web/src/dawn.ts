import {pickupWait,type Guild} from './guild-state.js';

export type Expression = 'welcome'|'question'|'working'|'review'|'celebrate'|'concern';
type Job=Guild['jobs'][number];
export const expressions: Record<Expression,string> = {
    welcome:'Dawn waving hello', question:'Dawn has a question', working:'Dawn taking notes',
    review:'Dawn asking for your review', celebrate:'Dawn celebrating', concern:'Dawn needs your help'
};
export function portrait(state:Expression) {
    return `<span class="dawn-portrait" data-expression="${state}" role="img" aria-label="${expressions[state]}"></span>`;
}

export function jobExpression(j:Job):Expression {
    switch(j.state) {
        case 'running':return j.question&&!j.pending?'question':pickupWait(j)?'welcome':'working';
        case 'review':return 'review';
        case 'uncertain':case 'failed':return 'concern';
        case 'blocked':return j.kind==='task'?'welcome':'concern';
        case 'done':
            if (j.kind==='chat') return /[?？]$/.test(j.text.trim())?'question':'welcome';
            return 'celebrate';
        default:return 'welcome';
    }
}

// Worker readiness and actual turn start are separate progress events.
export function presence(g:Guild):[Expression,string] {
    const own=g.jobs.filter(j=>j.kind==='chat'||j.kind==='task'&&j.agentId==='dawn');
    if(own.some(j=>j.state==='running'&&j.question&&!j.pending))return ['question','I need your input below before I can continue.'];
    const starting=own.find(pickupWait);
    if(starting&&g.assistant.online&&!own.some(j=>j.state==='running'&&!pickupWait(j)))return ['welcome',pickupWait(starting)];
    if(own.some(j=>j.state==='running'))return g.assistant.online
        ?['working','I’m working on it. I’ll put my notes here.']
        :['concern','I lost contact with your computer. Let’s check the last update.'];
    if(own.some(j=>j.state==='queued'))return g.assistant.online
        ?['welcome','Your request is queued. You can follow its progress below.']
        :['concern','I’ve saved your request. Open Dayguild Connect when you’re ready.'];
    if(own[0]?.kind==='chat'&&own[0].projectId&&own[0].state==='done')return ['celebrate','Your project is ready. Open it below.'];
    if(!g.assistant.delegated&&own.some(j=>j.state==='review'))return ['review','I have work ready for you to review.'];
    const last=own[0];
    if(last?.kind==='task'&&last.state==='blocked'){
        if(g.decisions?.some(d=>d.id===last.id))return ['question','I have a question in Decisions.'];
        return ['welcome','The latest assignment is paused. Its status is in the task history.'];
    }
    if(last && ['failed','uncertain','blocked'].includes(last.state))
        return ['concern','I hit a snag. Let’s check the last update together.'];
    if(last?.state==='done' && jobExpression(last)==='question')return ['question','I’ve got a question for you below.'];
    if(last?.state==='done' && last.kind==='task')return ['celebrate','That one’s done. What’s next?'];
    if(g.assistant.device)return ['review','Finish signing in at OpenAI so we can get started.'];
    if(g.assistant.paired&&!g.assistant.online)return ['concern','I’m waiting for your computer to reconnect.'];
    if(!g.assistant.connected)return ['welcome','Connect your own Codex account to work with me.'];
    return ['welcome','I’m here. What are we working on today?'];
}
export function livePortrait(g:Guild) {
    const [state,line]=presence(g);
    return `<div class="dawn-presence" data-live-dawn><div class="dawn-art">${portrait(state)}</div><div><h2>Ask Dawn</h2><p aria-live="polite">${line}</p></div></div>`;
}
