export interface Model {
    id: string;
    name: string;
    efforts: string[];
    defaultEffort: string;
    isDefault: boolean;
}
export interface Preference {model: string; effort: string}
export interface MemoryNote {project:string;topic:string;revision:number;body:string}
export interface MemoryPreview extends MemoryNote {guildId:string;previewId:string}
export interface Run {
    pickup?:{claimedAt:string;receivedAt?:string;readyAt?:string;turnStartedAt?:string};
    id:string; kind:string; state:string; agentId:string; recordId:string; input:string; text:string; at:string;
    recovery?:'checking'|'waiting'|'held'|'limit'|'unverified'|'stopped'; recoveryCount?:number; recoverAt?:number;
    autonomyRole?:'qa'|'dawn'|'releaseReview'|'release'; working?:boolean; followup?:boolean; superseded?:boolean; handoffName?:string; waitingForBackground?:boolean;
    canCorrect?:boolean; coordinationHeld?:boolean; version?:number; recordVersion?:number;
    projectId?:string; projectName?:string; projectCreated?:boolean; updatedAt?:string; queuePosition?:number;
    conversationId?:string; turnRef?:string; interactive?:boolean; pending?:string;
    model?:string; effort?:string;
    activity?:{
        status:string;message?:string;plan?:{step:string;status:string}[];diff?:string;
        usage?:{input:number;output:number;cached:number;total:number;context:number};
        items?:{id:string;type:string;status:string;label:string}[];
    };
    question?:{requestId:string;approval?:{command:string;cwd:string;reason?:string;environmentId?:string};questions:{id:string;header:string;question:string;isOther:boolean;options?:{label:string;description:string}[]}[]};
}
export function pickupWait(j:Run){
    if(j.state!=='running'||j.question||(j.kind!=='task'&&j.kind!=='chat'))return '';
    if(j.pickup&&!j.pickup.turnStartedAt)return j.pickup.readyAt?'Worker ready · waiting for Codex':
        j.pickup.receivedAt?'Worker received the assignment · preparing Codex':'Waiting for worker confirmation';
    return j.working===false?'Waiting for runner confirmation':'';
}
export interface Decision {
    recommendation?:string; suggestedReply?:string;
    id:string;version:number;recordId:string;recordVersion:number;key:string;title:string;
    projectId:string;projectName:string;agentId:string;agentName:string;at:string;
    question:string;context:string;choices:string[];detail?:string;answer?:string;answeredAt?:string;
    hire?:{name:string;role:string;reason:string};
    followup?:boolean; followupId?:string;followupState?:string;
}
export interface Blocker {
    kind:'evidence'|'access'|'implementation'|'external'|'interrupted'|'decision';
    stage:'implementation'|'verification'|'release';
    state:'waiting'|'eligible'|'checking'|'checked'|'stopped'|'held';
    lead:string; next:string; trigger:string; group:string; related?:string[]; human:boolean; finding?:string; request?:string;
}
export interface Attention extends Run {
    blocker?:Blocker;
    recommendation?:string; suggestedReply?:string;
    brief?:{id:string;state:string;text:string};
    verification?:{state:'running'|'waiting'|'verified'|'failed';text?:string;action?:string};
    assignmentTurns?:number; additionalChecks?:number; reviewTurnsRemaining?:number; reviewStale?:boolean;
    artifactRecheck?:boolean; specialistWaiting?:boolean;
    checkoutCycle?:'eligible'|'correcting'|'submitted'|'verifying'|'stopped'|'waiting';
    resumeReason?:'internal'|'interrupted'|'legacy'|'upload'|'uploadStopped'|'transfer'|'specialist'|'signin';
    version:number; recordVersion:number; key:string; title:string; agentName:string;
    projectId:string; awaitEvidence:boolean; needsSource?:boolean; workspaceWait?:string;
}
export interface RunnerFeatures {
    version:string;
    countsReported?:boolean; enabledSkills?:number; enabledPlugins?:number; enabledHooks?:number; callableApps?:number;
    skills?:string[]|null; hooks?:string[]|null; plugins?:string[]|null; apps?:string[]|null;
    mcp?:string[]|null; profiles?:string[]|null; providers?:string[]|null; features?:string[]|null; warnings?:string[]|null;
}
export interface RunnerReport {
    pairing:number; platform?:string; installationHint?:string; version?:string; codexVersion?:string;
    loginTarget?:string; signingIn?:boolean;
    online:boolean; connected:boolean; autonomy:boolean; parallelism:number; recovery?:string;
    features?:RunnerFeatures; discoveredAt?:number; pending?:boolean;
}
export interface Guild {
    reviewerProjectId?:string;
    reviewerProjectName?:string;
    reviewerPaused?:boolean;
    sourceAccess?:boolean;
    attention?:Attention[];
    autonomousRunner?:boolean;
    runnerReports?:RunnerReport[];
    lessons?:{id:string;version:number;key:string;projectId:string;projectName:string;text:string}[];
    hiringEnabled?:boolean;
    hiringVersion?:number;
    dawnCoordinates?:boolean;
    coordinationVersion?:number;
    decisions?:Decision[];
    decisionFollowups?:Decision[];
    answeredDecisions?:Decision[];
    accounts?:string;
    memoryChoice?:''|'skipped'|'connected';
    memoryNote?:MemoryNote|null;
    downloads?:string[];
    id:string; name:string; owner:boolean; userId:string; ledgerUrl:string;
    guilds:{id:string; name:string}[];
    members:{id:string; name:string; email:string; role:string; reviewerProjectId?:string; sourceAccess?:boolean}[];
    pairBackground?:boolean;
    canCreateGuild?:boolean; limits:{unlimited?:boolean; portfolios:number; projects:number; guests:number};
    setup:{version:number; step:number; answers:string[]; question:string; done:boolean};
    assistant: Preference & {
        pendingSignIn?:boolean; connected:boolean; online:boolean; paired:boolean; mode:string;
        background:boolean; autoClose:boolean; delegated?:boolean; delegationVersion?:number;
        parallelism?:number; autonomy?:boolean; recovery?:'ready'|'unavailable'; device?:{url:string; code:string};
        liveSupported?:boolean; features?:RunnerFeatures;
        models:Model[]; rateLimits?:Partial<Record<"primary"|"secondary",{usedPercent:number;windowDurationMins?:number;resetsAt?:number}>>;
    };
    profiles:(Preference & {resourceId:string; instructions:string})[];
    threads?:{id:string;name:string;active:boolean;archived:boolean;local?:boolean;goal?:string;updated:string}[];
    jobs:Run[];
    jobCounts?:{task:Record<string,number>;chat:Record<string,number>};
    assignmentCounts?:Record<string,number>;
    notifications:{id:string; projectId?:string; title:string; body:string; at:string; read:boolean;
        recordId?:string; jobId?:string; state?:string; taskTitle?:string; key?:string; projectName?:string; agentName?:string}[];
    pushKey:string; pushEnabled:boolean; emailEnabled:boolean;
}

// Only explicitly marked first options carry the agent’s endorsement.
export function recommendedChoice(label:string,index:number) {
    return index===0&&/\(recommended\)\s*$/i.test(label);
}

export function coordinationHint(job:Run) {
    if(!job.coordinationHeld||job.state==='review')return '';
    return job.state==='uncertain'||job.recovery==='unverified'?
        'The outcome is unconfirmed. Check what finished before assigning this task to a specialist.':
        'Dawn is coordinating. Replace Dawn with a specialist on this task to continue.';
}

export function runAgent(job:Run, fallback:string) {
    switch(job.autonomyRole){
        case 'releaseReview':return 'Release review';
        case 'release':return 'Release';
        case 'qa':return 'Independent QA';
        case 'dawn':return 'Dawn';
    }
    return job.kind==='chat'||job.agentId==='dawn'?'Dawn':fallback;
}

// Current assignments are counted across the full Guild history by the server.
// The recent job list can omit a task or contain several attempts at it.
export function assignmentSummary(g:Guild) {
    const counts=g.assignmentCounts;
    if(!counts)return '';
    const labels={blocked:'blocked',review:'awaiting review',uncertain:'uncertain',failed:'failed'};
    return Object.entries(labels).filter(([key])=>counts[key]>0)
        .map(([key,label])=>counts[key].toLocaleString()+' '+label).join(' · ');
}

// Private checks belong to attention, outside task and chat run counts.
export function privateCheckStatus(g:Guild) {
    if(g.attention?.some(j=>j.verification?.state==='running'))return 'Independent check pending';
    if(g.attention?.some(j=>j.brief?.state==='running'))return 'Dawn is checking reports privately';
    if(g.attention?.some(j=>j.brief?.state==='queued'))return 'A private check is queued';
    return '';
}

export function usageWait(g:Guild) {
    const limits=g.assistant.rateLimits;
    if(!limits)return '';
    const now=Date.now()/1000;
    const full=[limits.primary,limits.secondary].filter(w=>w&&w.usedPercent>=100&&(w.resetsAt==null||w.resetsAt>now));
    if(!full.length)return '';
    const reset=new Date(Math.max(...full.map(w=>w?.resetsAt??NaN))*1000);
    return 'Codex usage limit reached. '+(Number.isFinite(+reset)?'Waiting for reset at '+reset.toLocaleString()+'. ':'')+
        'Use Check connection in Codex to refresh limits.';
}

export function visibleGuildWork(g:Guild, paused:ReadonlySet<string>):Guild {
    if (!paused.size) return g;
    const visible = (item:{projectId?:string}) => !item.projectId || !paused.has(item.projectId);
    return {...g, attention:g.attention?.filter(visible), lessons:g.lessons?.filter(visible), jobs:g.jobs.filter(visible), notifications:g.notifications.filter(visible),
        decisions:g.decisions?.filter(visible), decisionFollowups:g.decisionFollowups?.filter(visible),
        answeredDecisions:g.answeredDecisions?.filter(visible)};
}

export function resolveModel(models:Model[], ...choices:Preference[]) {
    const id = choices.find(c => c.model)?.model;
    const model = id ? models.find(m => m.id === id) : models.find(m => m.isDefault);
    const effort = choices.find(c => c.effort)?.effort || model?.defaultEffort;
    return {model, effort, unavailable: !!(id && !model || model && effort && !model.efforts?.includes(effort))};
}

export function trustedUrl(input:string, device=false):string {
    try {
        const url = new URL(input);
        if (url.username || url.password) return '';
        if (device) {
            if (!['https://auth.openai.com','https://chatgpt.com'].includes(url.origin)) return '';
        } else if (url.protocol !== 'https:' &&
            !(url.protocol === 'http:' && ['localhost','127.0.0.1','[::1]'].includes(url.hostname))) return '';
        return url.href;
    } catch { return ''; }
}
