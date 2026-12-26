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
    id:string; kind:string; state:string; agentId:string; recordId:string; projectId?:string; input:string; text:string; at:string;
    working?:boolean; followup?:boolean; handoffName?:string; waitingForBackground?:boolean;
    updatedAt?:string; queuePosition?:number;
    conversationId?:string; turnRef?:string; interactive?:boolean; pending?:string;
    activity?:{
        status:string;message?:string;plan?:{step:string;status:string}[];diff?:string;
        usage?:{input:number;output:number;cached:number;total:number;context:number};
        items?:{id:string;type:string;status:string;label:string}[];
    };
    question?:{requestId:string;questions:{id:string;header:string;question:string;isOther:boolean;options?:{label:string;description:string}[]}[]};
}
export interface Decision {
    id:string;version:number;recordId:string;recordVersion:number;key:string;title:string;
    projectId:string;projectName:string;agentId:string;agentName:string;at:string;
    question:string;context:string;choices:string[];detail?:string;answer?:string;answeredAt?:string;
    hire?:{name:string;role:string;reason:string};
    followup?:boolean; followupId?:string;followupState?:string;
}
export interface Guild {
    hiringEnabled?:boolean;
    hiringVersion?:number;
    decisions?:Decision[];
    decisionFollowups?:Decision[];
    answeredDecisions?:Decision[];
    accounts?:string;
    memoryChoice?:''|'skipped'|'connected';
    memoryNote?:MemoryNote|null;
    downloads?:string[];
    id:string; name:string; owner:boolean; userId:string; ledgerUrl:string;
    guilds:{id:string; name:string}[];
    members:{id:string; name:string; email:string; role:string}[];
    limits:{portfolios:number; projects:number; guests:number};
    setup:{step:number; answers:string[]; question:string; done:boolean};
    assistant: Preference & {
        connected:boolean; online:boolean; paired:boolean; mode:string;
        background:boolean; autoClose:boolean; device?:{url:string; code:string};
        liveSupported?:boolean; features?:{version:string;skills:string[];plugins:string[];apps:string[];mcp:string[];profiles:string[];providers:string[];features:string[];warnings:string[]};
        models:Model[]; rateLimits?:Partial<Record<"primary"|"secondary",{usedPercent:number;windowDurationMins?:number;resetsAt?:number}>>;
    };
    profiles:(Preference & {resourceId:string; instructions:string})[];
    threads?:{id:string;name:string;active:boolean;archived:boolean;goal?:string;updated:string}[];
    jobs:Run[];
    notifications:{id:string; projectId?:string; title:string; body:string; at:string; read:boolean}[];
    pushKey:string; pushEnabled:boolean; emailEnabled:boolean;
}

export function visibleGuildWork(g:Guild, paused:ReadonlySet<string>):Guild {
    if (!paused.size) return g;
    const visible = (item:{projectId?:string}) => !item.projectId || !paused.has(item.projectId);
    return {...g, jobs:g.jobs.filter(visible), notifications:g.notifications.filter(visible),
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
