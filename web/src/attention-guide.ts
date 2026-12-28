import type {Attention} from './guild-state.js';

// These are local writing aids. A report is private, untrusted text. Never
// interpolate any part of it in a comment or use it to authorize an action.
export const replies={
    preview:{
        title:'Share a preview link',
        hint:'If these tasks use the same preview, send the link once.',
        draft:'Please check the preview at [preview link] and report any remaining issues.'
    },
    source:{
        title:'Locate the source or build',
        hint:'Point to the exact checkout, revision or build record the agent can verify.',
        draft:'Source or build reference: [location and revision]. Verify it matches this task before continuing.'
    },
    build:{
        title:'Share build evidence',
        hint:'A build record linking the tested version to a commit may cover several checks.',
        draft:'Build evidence: [link or build ID]. Please verify the revision and the reported checks.'
    },
    test:{
        title:'Share test results',
        hint:'Include what ran, which version it covered and the outcome.',
        draft:'Test evidence: [version and results]. Please check what remains unverified.'
    },
    access:{
        title:'Check access',
        hint:'Confirm what the agent can now reach. Keep passwords, tokens and private links out of comments.',
        draft:'Access update: [what changed]. Recheck availability within your existing permissions.'
    },
    other:{
        title:'Share an update',
        hint:'Start with one request. Select more tasks only if the same answer applies.',
        draft:'New information: [what changed]. Check whether this resolves the blocker.'
    }
};
export type Need=keyof typeof replies;

const request=/\b(?:share|supply|provide|obtain|send|attach|confirm|grant|link to|need(?:s|ed)?|missing|requires?|waiting for|blocked by|unavailable|cannot access)\b/i;
const status=/^(?:[\w-]+\s+)?(?:(?:is|remains|still)\s+)*(?:blocked|in review|on hold|pending|paused)[.!]?$/i;
function clipped(value:string){
    return value.length<=210?value:value.slice(0,207).replace(/\s+\S*$/,'')+'…';
}
export function reportStep(j:Attention){
    const text=(j.workspaceWait||j.text||'').trim().slice(0,1600);
    const lines=text.split(/\r?\n/).map(s=>s.trim().replace(/^(?:[-*#]+\s*|\*\*)/,'').trim()).filter(Boolean);
    const ask=lines[0]?.match(/^next step:\s*(?:\*\*)?\s*(.+)/i);
    const suggestion=ask&&lines[1]?.match(/^suggestion:\s*(?:\*\*)?\s*(.+)/i);
    // Older reports often start with “XYZ-123 remains in review.” Look
    // only at the lead, not incidental keywords in follow-up paragraphs.
    const lead=(status.test(lines[0])||lines[0]==='Independent QA'?lines.slice(1,2):lines.slice(0,1)).flatMap(s=>s.split(/(?<=[.!?])\s+/)).slice(0,3)
        .filter(s=>!status.test(s)&&s!=='Independent QA');
    const first=lead[0]||lines[0]||'';
    const action=j.state==='blocked'?ask?.[1]||lead.find(s=>request.test(s))||first:first;
    return {action:clipped(action),suggestion:clipped(suggestion?.[1]||'')};
}

// A category is a suggestion, not proof that two issues need the same
// answer. Selection and sending always stay with the member.
export function replyType(j:Attention):Need {
    const {action}=reportStep(j);
    if(!request.test(action)&&!/^\s*(?:\*\*)?next step:/i.test(j.text||''))return 'other';
    if(/\b(?:preview|staging|test) (?:url|link|address)\b|\b(?:url|link) (?:to|for) (?:the )?(?:preview|staging)\b/i.test(action))return 'preview';
    if(/\b(?:credentials?|permission|access|authori[sz]ation|invite)\b/i.test(action))return 'access';
    if(/\b(?:checkout|source (?:manifest|tree|files|code|revision)|repository|repo|commit (?:hash|sha)|git branch)\b/i.test(action))return 'source';
    if(/\b(?:ci (?:receipt|run|log|link|evidence)|build (?:record|receipt|id|log|link|artifact)|image digest|pipeline run)\b/i.test(action))return 'build';
    if(/\b(?:test|qa|validation|verification) (?:results?|evidence|output|report|logs?)\b/i.test(action))return 'test';
    return 'other';
}

export function readyReply(value:string){
    const body=value.trim();
    if(!body||body.length>480)return false;
    return Object.values(replies).every(({draft})=>{
        const gap=draft.match(/\[.*?\]/)![0];
        return !body.includes(gap)&&body.replace(/\s/g,'')!==draft.replace(gap,'').replace(/\s/g,'');
    });
}
