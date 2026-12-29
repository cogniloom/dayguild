import {reportStep} from './attention-guide.js';
import type {Attention} from './guild-state.js';

// Keep the exact task, original report and permissions intact. These fields
// explain an obstacle. They never supply a reply or authorize an action.
export function memberGuidance(j:Attention) {
    const {action,suggestion}=reportStep(j);
    const recommendation=j.recommendation?.trim()||suggestion;
    const lead=j.state==='blocked'&&!j.workspaceWait?(j.text||'').split(/\r?\n/,6).join('\n'):'';
    const context=lead.match(/^Context:[ \t]*(.+)$/mi)?.[1]?.trim()||'';
    const tried=lead.match(/^Tried:[ \t]*(.+)$/mi)?.[1]?.trim()||'';
    const reason=lead.match(/^Only you:[ \t]*(.+)$/mi)?.[1]?.trim()||'';
    const access=!!lead&&/\b(?:grant|allow|enable|request|restore|need|obtain)\b.{0,60}\baccess\b/i.test(action);
    // Older support requests can describe a missing delivery check entirely
    // in event names. Only explain that uncertainty when the report says it.
    if(!context&&access&&!j.suggestedReply&&/read.only/i.test(action)&&/event (metadata|history|logs?)/i.test(action)&&
        /\b(?:cannot|can’t|can't|does not|doesn’t|doesn't) (?:verify|prove|confirm|show)\b/i.test(recommendation)&&
        /\b(?:phone|mobile)\b/i.test(recommendation)&&/\b(?:upload|capture|media|submission)\b/i.test(recommendation)) {
        const date=action.match(/\b(?:January|February|March|April|May|June|July|August|September|October|November|December) \d{1,2}\b/i)?.[0];
        const task=date?'the '+date+' task':'the original task';
        return {access,context:'Creating a task doesn’t tell us whether the phone sent the upload or whether it arrived. The upload may have worked.',
            tried:'',reason:'I need to see the activity history for '+task+' to confirm delivery.',
            action:'',recommendation:'Let me check for proof of delivery with my current access. That could save you from changing permissions or sending the file twice.'};
    }
    return {action,context,tried,reason,recommendation,access};
}

export function decisionExplanation(value:string) {
    return value?.replace(/^Tried:\s*(.+?)\s+Only you:\s*(.+)$/s,'$1 $2')||'';
}
