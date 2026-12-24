import { command } from './api.js';
import { esc, icon, dateLabel, toast, errorMessage, confirmDialog } from './ui.js';
import type { GitHubObject, GitHubRepository, GitHubStatus } from './github-types.js';
export function githubURL(raw: string): string { try {
    const u = new URL(raw);
    return u.protocol === 'https:' && u.hostname === 'github.com' && !u.username && !u.password && !u.port ? u.href : '';
}
catch {
    return '';
} }
export function externalLink(url: string, label = 'Open in GitHub', classes = 'btn small'): string { const target = githubURL(url); return target ? `<a class="${esc(classes)}" href="${esc(target)}" target="_blank" rel="noopener noreferrer">${icon('external')}${esc(label)}</a>` : ''; }
export function githubState(s: string): string { const ok = ['success', 'merged', 'published', 'fixed', 'completed', 'approved'].includes(s), bad = ['failure', 'timed_out', 'action_required', 'startup_failure', 'error'].includes(s), active = ['in_progress', 'queued', 'requested', 'waiting', 'pending'].includes(s); return `<span class="gh-state ${ok ? 'good' : bad ? 'bad' : active ? 'pending' : ''}">${icon(ok ? 'checkCircle' : bad ? 'alert' : active ? 'clock' : 'circle', 'small')}${esc((s || 'unknown').replaceAll('_', ' '))}</span>`; }
export const githubDate = (v: string): string => v && Number.isFinite(Date.parse(v)) ? esc(dateLabel(v, { dateStyle: 'medium', timeStyle: 'short' })) : 'Not fetched yet';
export const repoName = (s: GitHubStatus, id: number): string => s.repositories.find(r => r.id === id)?.fullName || 'Repository';
export function canAct(s: GitHubStatus, r: GitHubRepository | undefined, permission: string): boolean { if (!r?.actions?.includes(permission))
    return false; const read = permission.startsWith('issues.') ? 'issues.read' : permission.startsWith('pulls.') ? 'pulls.read' : permission.startsWith('actions.') ? 'actions.read' : ''; if (read && !r.actions.includes(read))
    return false; if (permission === 'links.write' || permission === 'repository.sync' || permission.endsWith('.read'))
    return true; return s.app?.mode !== 'observe' && (permission !== 'pulls.merge' || s.app?.mode === 'delivery'); }
export function githubObjectButton(o: GitHubObject, i: number): string { return `<button type="button" class="gh-object-title" data-gh-object="${i}">${icon(({ issues: 'circle', pulls: 'branch', runs: 'play', commits: 'code' } as Record<string, string>)[o.kind] || 'file')}<span>${esc(o.title)}<small>${o.number ? '#' + o.number : esc(o.id.slice(0, 12))}</small></span></button>`; }
export const githubSafe = (fn: () => Promise<void>): void => { void fn().catch(e => toast(errorMessage(e), 'error')); };
export function newRequestID(): string { const bytes = new Uint8Array(24); crypto.getRandomValues(bytes); return Array.from(bytes, n => n.toString(16).padStart(2, '0')).join(''); }
export async function githubMutation(repoId: number, action: string, data: unknown, opts: {
    id?: string;
    number?: number;
    requestId?: string;
} = {}): Promise<unknown> { return command('github.action', { repoId, action, data, ...opts, requestId: opts.requestId || newRequestID() }); }
export async function confirmedMutation(repoId: number, action: string, data: unknown, opts: {
    id?: string;
    number?: number;
}, title: string, detail: string, done: () => Promise<void>): Promise<void> { if (!await confirmDialog(title, detail, 'Confirm on GitHub'))
    return; await githubMutation(repoId, action, data, opts); toast('GitHub accepted the request.'); await done(); }
