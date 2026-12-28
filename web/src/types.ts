export interface FieldAccess { hidden: string[]; writable: string[] }
export interface Meta {
    id: string;
    version: number;
    createdAt: string;
    updatedAt: string;
}
export interface Status {
    id: string;
    name: string;
    color: string;
    category: 'todo' | 'active' | 'done';
    wip: number;
}
export interface Field {
    id: string;
    name: string;
    type: 'text' | 'number' | 'date' | 'select' | 'multiselect' | 'checkbox' | 'url' | 'relation' | 'formula' | 'rollup';
    required: boolean;
    options: string[] | null;
    formula: string;
    relationField: string;
    targetField: string;
    aggregate: string;
}
export interface Base extends Meta {
    fieldAccess?: FieldAccess;
    paused?: boolean;
    canPause?: boolean;
    name: string;
    description: string;
    kind: string;
    prefix: string;
    parentId: string;
    color: string;
    budget: number | null;
    currency: string;
    statuses: Status[];
    types: string[];
    fields: Field[];
    transitions: Record<string, string[]>;
    archived: boolean;
}
export interface WorkRecord extends Meta {
    fieldAccess?: FieldAccess;
    baseId: string;
    key: string;
    title: string | null;
    description: string | null;
    kind: string | null;
    status: string | null;
    priority: string | null;
    parentId: string;
    assignees: string[] | null;
    estimate: number | null;
    start: string | null;
    notBefore: string | null;
    due: string | null;
    deadline: string | null;
    progress: number | null;
    fields: Record<string, unknown>;
    tags: string[] | null;
    position: number;
    archived: boolean;
}
export interface ComputedRecord extends WorkRecord {
    actions?: string[];
    rollupEstimate: number | null;
    actualHours: number | null;
    cost: number | null;
    forecastCost: number | null;
    completion: number | null;
    childCount: number;
    depth: number;
    blocked: boolean | null;
    pausedPrerequisite?: boolean;
    overdue: boolean | null;
    computed: Record<string, unknown>;
    fieldErrors: string[];
}
export interface Filter {
    field: string;
    op: string;
    value: unknown;
}
export type ViewType = 'table' | 'board' | 'list' | 'gantt' | 'timeline' | 'calendar' | 'workload' | 'dashboard' | 'roadmap';
export interface SavedView extends Meta {
    baseId: string;
    name: string;
    type: ViewType;
    columns: string[];
    filters: Filter[];
    groupBy: string;
    sortBy: string;
    sortDir: string;
    density: string;
    includeChildren: boolean;
    showArchived: boolean;
    locked: boolean;
}
export interface Resource extends Meta {
    fieldAccess?: FieldAccess;
    name: string;
    role: string;
    kind: string;
    userId: string;
    color: string;
    hoursPerDay: number;
    weekdays: number[];
    rate: number | null;
    skills: string[];
    leave: {
        start: string;
        end: string;
        note: string;
    }[];
    archived: boolean;
}
export interface User extends Meta {
    name: string;
    email: string;
    role: string;
    disabled: boolean;
}
export interface Principal {
    id: string;
    name: string;
    email: string;
    role: string;
    reviewerProjectId?: string;
    sourceAccess?: boolean;
}
export interface Boot {
    workspacesEnabled?: boolean;
    tenantId?: string;
    workspaceName?: string;
    access?: {identityManagement?:boolean;workspaceActions:string[];baseActions:Record<string,string[]>;scopedResults:boolean;fieldPermissions:boolean};
    user: Principal;
    bases: Base[];
    views: SavedView[];
    resources: Resource[];
    users: User[];
    revision: number;
    version: string;
    today: string;
    deployment: string;
}
export interface Summary {
    count: number;
    leaves: number;
    done: number | null;
    overdue: number | null;
    blocked: number | null;
    estimate: number | null;
    actualHours: number | null;
    cost: number | null;
    forecastCost: number | null;
    completion: number | null;
}
export interface Query {
    baseId?: string;
    viewId?: string;
    search?: string;
    filters?: Filter[];
    sortBy?: string;
    sortDir?: string;
    includeChildren?: boolean;
    showArchived?: boolean;
    offset?: number;
    limit?: number;
}
export interface QueryDiagnostics {
 engine: string; visibleCandidates: number; evaluatedRecords: number; relatedRows: number; maxRecords: number; elapsedMs: number;
}
export interface QueryResult {
 diagnostics?: QueryDiagnostics;
    records: ComputedRecord[];
    summary: Summary;
    total: number;
    offset: number;
    limit: number;
    revision: number;
}
export interface Dependency extends Meta {
    from: string;
    to: string;
    lag: number;
}
export interface Comment extends Meta {
    recordId: string;
    authorId: string;
    body: string;
}
export interface TimeEntry extends Meta {
    recordId: string;
    resourceId: string;
    date: string;
    hours: number;
    note: string;
}
export interface Audit {
    id: string;
    actorId: string;
    actor: string;
    action: string;
    entityId: string;
    name: string;
    at: string;
    details?: unknown;
}
export interface Detail {
    record: ComputedRecord;
    comments: Comment[];
    dependencies: Dependency[];
    timeEntries: TimeEntry[];
    activity: Audit[];
}
export interface ScheduleEntry {
    id: string;
    start: string;
    due: string;
    hours: number;
}
export interface Schedule {
    revision: number;
    start: string;
    finish: string;
    entries: Record<string, ScheduleEntry>;
    allocations: {
        recordId: string;
        resourceId: string;
        date: string;
        hours: number;
    }[];
    warnings: string[];
    unscheduled: string[];
    algorithm: string;
}
export interface Baseline extends Meta {
    name: string;
    baseId: string;
    records: Record<string, ScheduleEntry>;
}
export interface Rule extends Meta {
    baseId: string;
    name: string;
    enabled: boolean;
    trigger: string;
    conditions: Filter[];
    actionField: string;
    actionValue: unknown;
}
export interface Document extends Meta {
    baseId: string;
    title: string;
    body: string;
}
export interface Step {
    id: string;
    name: string;
    stage: string;
    command: string;
    timeout: number;
}
export interface Pipeline extends Meta {
    name: string;
    baseId: string;
    repository: string;
    ref: string;
    environment: string;
    steps: Step[];
    enabled: boolean;
    webhookEnabled: boolean;
}
export interface StepResult {
    id: string;
    name: string;
    stage: string;
    status: string;
    exitCode: number;
    log: string;
    startedAt: string;
    finishedAt: string;
}
export interface Run extends Meta {
    pipelineId: string;
    pipeline: Pipeline;
    recordId: string;
    actorId: string;
    approvedBy: string;
    status: string;
    commit: string;
    results: StepResult[];
    worker: string;
    startedAt: string;
    finishedAt: string;
    cancelRequested: boolean;
    message: string;
}
export interface Token extends Meta {
    name: string;
    userId: string;
    scope: string;
    expiresAt: string;
}
export interface UIContext {
    boot: Boot;
    refresh: (full?: boolean) => Promise<void>;
    refreshNavigation?: () => Promise<void>;
    openRecord: (id?: string) => Promise<void>;
    baseId: string;
    records: ComputedRecord[];
    getQuery: () => Query;
}
export const emptyMeta = (): Meta => ({ id: '', version: 0, createdAt: '', updatedAt: '' });
/** Capabilities describe current server decisions; mutation handlers reauthorize. */
export const can = (ctx: UIContext, action: string, baseId = ''): boolean => {
    if (ctx.boot.access) {
        const actions = baseId ? ctx.boot.access.baseActions[baseId] : ctx.boot.access.workspaceActions;
        return !!actions?.includes(action);
    }
    return action.endsWith('.read') || ctx.boot.user.role !== 'viewer';
};
export const canAny = (ctx: UIContext, action: string): boolean =>
    can(ctx, action) || ctx.boot.bases.some(base => can(ctx, action, base.id));
export const recordCan = (ctx: UIContext, record: ComputedRecord, action: string): boolean =>
    record.actions ? record.actions.includes(action) : can(ctx, action, record.baseId);
export const isWriter = (ctx: UIContext): boolean => canAny(ctx, 'records.write');
export const isAdmin = (ctx: UIContext): boolean => ctx.boot.user.role === 'admin';
export const activeBase = (b: Base): boolean => !b.archived && !b.paused;
export const canPauseProject = (ctx: UIContext, b: Base): boolean =>
    b.kind === 'project' && !b.archived && (b.canPause ?? can(ctx, 'bases.write', b.id));
export function projectPauseUpdate(b: Base, paused: boolean): Base {
    const { canPause, fieldAccess, ...data } = b;
    return { ...data, paused };
}
export function pauseChanged(before: Base[], after: Base[]): boolean {
    const paused = new Set(before.filter(b => b.paused).map(b => b.id));
    for (const b of after)
        if (b.paused && !paused.delete(b.id)) return true;
    return paused.size > 0;
}
