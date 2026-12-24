export type GitHubKind = 'issues' | 'pulls' | 'runs' | 'workflows' | 'jobs' | 'commits' | 'branches' | 'releases' | 'deployments' | 'dependabot' | 'code-scanning' | 'checks' | 'statuses' | 'deployment-statuses';
export interface GitHubRepository {
    id: number;
    installationId: number;
    fullName: string;
    description: string;
    url: string;
    defaultBranch: string;
    private: boolean;
    archived: boolean;
    active: boolean;
    topics: string[];
    baseIds: string[];
    attributes: Record<string, string>;
    actions: string[];
    lastSync: string;
}
export interface GitHubObject {
    repoId: number;
    kind: GitHubKind;
    id: string;
    number: number;
    title: string;
    state: string;
    url: string;
    author: string;
    updatedAt: string;
}
export interface GitHubPage {
    items: GitHubObject[];
    total: number;
    offset: number;
    limit: number;
}
export interface GitHubEvent {
    id: string;
    repoId: number;
    type: string;
    action: string;
    actor: string;
    title: string;
    at: string;
}
export interface GitHubTask {
    id: string;
    repoId: number;
    kind: string;
    page: number;
    attempts: number;
    state: string;
    error: string;
    due: number;
}
export interface GitHubStatus {
    tenantId: string;
    configured: boolean;
    admin: boolean;
    repositories: GitHubRepository[];
    app?: {
        id: number;
        slug: string;
        mode: 'observe' | 'collaborate' | 'delivery';
        security: boolean;
    };
    installationURL?: string;
    queue?: GitHubTask[];
    apiVersion: string;
}
export interface GitHubGrant {
    userId: string;
    repoId: number;
    role: string;
}
export interface GitHubIAM {
    version: number;
    grants: GitHubGrant[];
    policies: unknown[];
    attributes: Record<string, Record<string, string>>;
}
export interface GitHubLink {
    link: {
        recordId: string;
        repoId: number;
        kind: GitHubKind;
        externalId: string;
    };
    object: GitHubObject;
}
export interface GitHubData {
    [key: string]: unknown;
}
export interface GitHubDetail {
    object: GitHubObject;
    data: GitHubData;
    actions?: string[];
    source?: string;
    notice?: string;
}
export const kinds: Record<GitHubKind, string> = { issues: 'Issues', pulls: 'Pull requests', runs: 'Workflow runs', workflows: 'Workflows', jobs: 'Jobs', commits: 'Commits', branches: 'Branches', releases: 'Releases', deployments: 'Deployments', dependabot: 'Dependabot alerts', 'code-scanning': 'Code scanning', checks: 'Checks', statuses: 'Commit statuses', 'deployment-statuses': 'Deployment statuses' };
export const kindIcons: Record<GitHubKind, string> = { issues: 'circle', pulls: 'branch', runs: 'play', workflows: 'bolt', jobs: 'code', commits: 'code', branches: 'branch', releases: 'box', deployments: 'rocket', dependabot: 'shield', 'code-scanning': 'shield', checks: 'checkCircle', statuses: 'checkCircle', 'deployment-statuses': 'rocket' };
export const dataObject = (v: unknown): GitHubData => v && typeof v === 'object' && !Array.isArray(v) ? v as GitHubData : {};
export const dataArray = (v: unknown): GitHubData[] => Array.isArray(v) ? v.map(dataObject) : [];
export const text = (v: unknown): string => typeof v === 'string' || typeof v === 'number' ? String(v) : '';
