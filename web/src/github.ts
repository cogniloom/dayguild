import { command } from './api.js';
import type { UIContext } from './types.js';
import { esc, icon, button, option, empty, toast, errorMessage, num } from './ui.js';
import type { GitHubStatus, GitHubKind, GitHubObject, GitHubPage, GitHubEvent } from './github-types.js';
import { kinds } from './github-types.js';
import { githubState, githubDate, repoName, githubObjectButton, githubSafe, canAct, externalLink } from './github-ui.js';
import { registerGitHubApp, connectGitHub, configureGitHubRepository, githubPermissions } from './github-admin.js';
import { openGitHubObject, createGitHubIssue, createGitHubPull } from './github-details.js';
type Tab = 'overview' | 'issues' | 'pulls' | 'actions' | 'code' | 'releases' | 'deployments' | 'security' | 'activity';
const tabs: [
    Tab,
    string,
    string
][] = [['overview', 'Overview', 'grid'], ['issues', 'Issues', 'circle'], ['pulls', 'Pull requests', 'branch'], ['actions', 'Actions', 'play'], ['code', 'Code', 'code'], ['releases', 'Releases', 'box'], ['deployments', 'Deployments', 'rocket'], ['security', 'Security', 'shield'], ['activity', 'Activity', 'history']];
const tabKinds: Partial<Record<Tab, GitHubKind[]>> = { issues: ['issues'], pulls: ['pulls'], actions: ['runs', 'workflows', 'jobs', 'checks', 'statuses'], code: ['commits', 'branches'], releases: ['releases'], deployments: ['deployments'], security: ['dependabot', 'code-scanning'] };
let lastUser = '';
const state: {
    repoId: number;
    baseId: string;
    tab: Tab;
    kind: GitHubKind;
    query: string;
    status: string;
    offset: number;
} = { repoId: 0, baseId: '', tab: 'overview', kind: 'issues', query: '', status: '', offset: 0 };
export async function mountGitHub(ctx: UIContext, root: HTMLElement, signal: AbortSignal): Promise<void> {
    if (lastUser !== ctx.boot.user.id) {
        Object.assign(state, { repoId: 0, baseId: '', tab: 'overview', kind: 'issues', query: '', status: '', offset: 0 });
        lastUser = ctx.boot.user.id;
    }
    let s = await command<GitHubStatus>('github.status', {}, signal);
    if (signal.aborted)
        return;
    let seq = 0, searchTimer: ReturnType<typeof setTimeout> | undefined, visibleObjects: GitHubObject[] = [];
    const currentRepo = () => s.repositories.find(r => r.id === state.repoId);
    const scope = () => ({ repoId: state.repoId, baseId: state.baseId });
    const reload = async () => { s = await command<GitHubStatus>('github.status', {}, signal); if (signal.aborted)
        return; if (state.repoId && !currentRepo())
        state.repoId = 0; drawChrome(); await load(); };
    const drawChrome = () => {
        if (!s.configured) {
            root.innerHTML = `<section class="gh-onboarding"><span class="gh-onboarding-icon">${icon('code')}</span><h2>Your repositories, connected to your work.</h2><p>Issues, pull requests, build pipelines and releases. One view across the repositories behind your projects.</p><div class="gh-feature-list"><span>${icon('branch')}Review and track pull requests</span><span>${icon('play')}Follow Actions, jobs and logs</span><span>${icon('link')}Connect delivery to Dayguild work</span><span>${icon('shield')}Local roles and repository policies</span></div>${s.admin ? button('Create GitHub App', 'gh-register', 'plus', 'primary') : '<p class="hint-box">Ask your workspace administrator to connect GitHub.</p>'}<p class="view-note">No personal access tokens. You choose the App permissions and repositories. A public HTTPS origin is required for GitHub callbacks.</p></section>`;
            return;
        }
        const r = currentRepo(), pending = (s.queue || []).filter(t => t.state === 'pending'), failed = (s.queue || []).filter(t => t.state === 'failed');
        root.innerHTML = `<div class="gh-topline"><div class="gh-connection"><span class="gh-connection-mark">${icon('code')}</span><div><strong>${esc(s.app?.slug || 'GitHub')}</strong><small>${s.repositories.length} visible repositories · ${esc(s.app?.mode || 'observe')} profile</small></div></div><div class="button-group">${button('Refresh', 'gh-refresh', 'history')}${r && canAct(s, r, 'repository.sync') ? button('Sync repository', 'gh-sync', 'download') : ''}${s.admin ? `${button('Access policies', 'gh-permissions', 'shield')}${button('Connect repositories', 'gh-connect', 'plus', 'primary')}` : ''}</div></div>
  <div class="gh-scope"><label>Repository<select data-gh-repo>${option('0', 'All visible repositories', String(state.repoId))}${s.repositories.map(r => option(String(r.id), r.fullName, String(state.repoId))).join('')}</select></label><label>Dayguild base<select data-gh-base>${option('', 'All mapped and unmapped repositories', state.baseId)}${ctx.boot.bases.filter(b => !b.archived).map(b => option(b.id, b.name, state.baseId)).join('')}</select></label>${r ? `<span class="gh-repo-meta">${icon(r.private ? 'lock' : 'eye', 'small')}${r.private ? 'Private' : 'Public'} · ${esc(r.defaultBranch || 'No default branch')}${r.archived ? ' · Archived' : ''}</span><div class="button-group">${externalLink(r.url, 'Repository')}${s.admin ? button('Configure', 'gh-repo-configure', 'settings') : ''}</div>` : ''}</div>
  <div class="gh-tabs" role="tablist" aria-label="GitHub views">${tabs.map(([key, label, ico]) => `<button type="button" role="tab" aria-selected="${state.tab === key}" class="${state.tab === key ? 'active' : ''}" data-gh-tab="${key}">${icon(ico)}${label}</button>`).join('')}</div>
  <div class="gh-sync-caption"><span>${icon('history', 'small')}Webhook-driven index · ${r?.lastSync ? 'Latest fetch ' + githubDate(r.lastSync) : 'Background reconciliation every 15 minutes'}</span><span>${s.admin ? `${pending.length}${pending.length >= 200 ? '+' : ''} visible queued · ${failed.length} needing attention` : 'Repository permissions applied'}</span></div>
  ${failed.length ? `<details class="gh-sync-errors"><summary>${failed.length} sync requests need attention</summary>${failed.slice(0, 12).map(t => `<p><strong>${esc(repoName(s, t.repoId))} · ${esc(t.kind)}</strong> ${esc(t.error)} ${s.repositories.some(r => r.id === t.repoId && canAct(s, r, 'repository.sync')) ? `<button class="btn small" type="button" data-gh-retry="${t.repoId}">Retry repository sync</button>` : ''}</p>`).join('')}<p class="view-note">Other datasets continue syncing. Features disabled in GitHub may not be available to the App. The queue panel shows up to 200 authorized requests.</p></details>` : ''}
  <div data-gh-controls></div><div data-gh-data role="tabpanel" aria-label="${esc(tabs.find(t => t[0] === state.tab)?.[1])}"></div>`;
        drawControls();
    };
    const drawControls = () => {
        const node = root.querySelector('[data-gh-controls]');
        if (!node)
            return;
        const available = tabKinds[state.tab] || [];
        if (state.tab === 'overview' || state.tab === 'activity') {
            node.innerHTML = '';
            return;
        }
        if (!available.includes(state.kind))
            state.kind = available[0];
        const r = currentRepo(), states = state.kind === 'issues' ? ['open', 'closed'] : state.kind === 'pulls' ? ['open', 'draft', 'merged', 'closed'] : ['runs', 'jobs', 'checks', 'statuses'].includes(state.kind) ? ['queued', 'in_progress', 'waiting', 'success', 'failure', 'cancelled', 'timed_out', 'action_required', 'skipped'] : state.kind === 'branches' ? ['active', 'protected'] : state.kind === 'releases' ? ['published', 'draft', 'prerelease'] : ['dependabot', 'code-scanning'].includes(state.kind) ? ['open', 'dismissed', 'fixed', 'auto_dismissed'] : [];
        node.innerHTML = `<div class="gh-toolbar">${available.length > 1 ? `<label class="sr-only" for="gh-kind">Dataset</label><select id="gh-kind" data-gh-kind>${available.map(k => option(k, kinds[k], state.kind)).join('')}</select>` : ''}<label class="search-box">${icon('search')}<input type="search" data-gh-search aria-label="Search GitHub records" placeholder="Search titles or #number…" value="${esc(state.query)}"></label>${states.length ? `<label class="sr-only" for="gh-state">GitHub status</label><select id="gh-state" data-gh-state>${option('', 'All statuses', state.status)}${states.map(st => option(st, st.replaceAll('_', ' '), state.status)).join('')}</select>` : ''}<span class="toolbar-spacer"></span>${state.tab === 'issues' && (r ? canAct(s, r, 'issues.write') : s.repositories.some(r => canAct(s, r, 'issues.write'))) ? button('New issue', 'gh-new-issue', 'plus', 'primary') : ''}${state.tab === 'pulls' && (r ? canAct(s, r, 'pulls.write') : s.repositories.some(r => canAct(s, r, 'pulls.write'))) ? button('New pull request', 'gh-new-pull', 'plus', 'primary') : ''}</div>`;
    };
    const dataNode = () => root.querySelector<HTMLElement>('[data-gh-data]');
    const load = async () => {
        if (!s.configured || signal.aborted)
            return;
        const n = ++seq, node = dataNode();
        if (!node)
            return;
        node.setAttribute('aria-busy', 'true');
        try {
            if (state.tab === 'overview') {
                const [issues, pulls, failures, runs, activity] = await Promise.all([
                    command<GitHubPage>('github.objects', { ...scope(), kind: 'issues', state: 'open', limit: 1 }, signal), command<GitHubPage>('github.objects', { ...scope(), kind: 'pulls', state: 'open', limit: 6 }, signal), command<GitHubPage>('github.objects', { ...scope(), kind: 'runs', state: 'failure', limit: 6 }, signal), command<GitHubPage>('github.objects', { ...scope(), kind: 'runs', limit: 5 }, signal), command<GitHubEvent[]>('github.activity', { ...scope(), limit: 7 }, signal)
                ]);
                if (signal.aborted || n !== seq)
                    return;
                visibleObjects = [...failures.items, ...pulls.items, ...runs.items];
                const group = (items: GitHubObject[], offset: number) => items.map((o, i) => `<div class="gh-attention-row">${githubObjectButton(o, offset + i)}<span>${githubState(o.state)}<small>${esc(repoName(s, o.repoId))}</small></span></div>`).join('') || '<p class="gh-panel-empty">No indexed records in this scope.</p>';
                const repos = s.repositories.filter(r => (!state.repoId || r.id === state.repoId) && (!state.baseId || r.baseIds?.includes(state.baseId)));
                node.innerHTML = `<div class="gh-metrics"><button type="button" data-gh-overview-target="issues"><span>Open issues</span><strong>${num(issues.total)}</strong><small>Indexed across this scope ${icon('arrow', 'small')}</small></button><button type="button" data-gh-overview-target="pulls"><span>Open pull requests</span><strong>${num(pulls.total)}</strong><small>Drafts excluded ${icon('arrow', 'small')}</small></button><button type="button" data-gh-overview-target="failures"><span>Failed workflow runs</span><strong>${num(failures.total)}</strong><small>Indexed run history ${icon('arrow', 'small')}</small></button><div><span>Repositories in scope</span><strong>${repos.length}</strong><small>${repos.filter(r => r.private).length} private · ${repos.filter(r => r.archived).length} archived</small></div></div>
    <div class="gh-overview-grid"><section class="gh-panel"><header><h3>${icon('alert')}Failed workflow runs</h3><button class="btn ghost small" data-gh-overview-target="failures" type="button">View all</button></header>${group(failures.items, 0)}</section><section class="gh-panel"><header><h3>${icon('branch')}Open pull requests</h3><button class="btn ghost small" data-gh-overview-target="pulls" type="button">View all</button></header>${group(pulls.items, failures.items.length)}</section><section class="gh-panel"><header><h3>${icon('play')}Latest workflow runs</h3><button class="btn ghost small" data-gh-overview-target="actions" type="button">View all</button></header>${group(runs.items, failures.items.length + pulls.items.length)}</section><section class="gh-panel"><header><h3>${icon('history')}Repository activity</h3><button class="btn ghost small" data-gh-overview-target="activity" type="button">View all</button></header>${renderActivity(activity)}</section></div><p class="view-note">Counts reflect the local index, not an assumption that the initial backfill is complete. GitHub is authoritative; opening an item fetches its current details. Only repositories and datasets you can read are included.</p>`;
            }
            else if (state.tab === 'activity') {
                const items = await command<GitHubEvent[]>('github.activity', { ...scope(), offset: state.offset, limit: 50 }, signal);
                if (signal.aborted || n !== seq)
                    return;
                visibleObjects = [];
                node.innerHTML = `<section class="gh-panel">${renderActivity(items)}</section>${pager(items.length === 50, items.length, undefined)}`;
            }
            else {
                const page = await command<GitHubPage>('github.objects', { ...scope(), kind: state.kind, search: state.query, state: state.status, offset: state.offset, limit: 50 }, signal);
                if (signal.aborted || n !== seq)
                    return;
                visibleObjects = page.items;
                node.innerHTML = page.items.length ? `<div class="gh-table-scroll"><table class="gh-table"><thead><tr><th scope="col">${esc(kinds[state.kind])}</th><th scope="col">Repository</th><th scope="col">Status</th><th scope="col">Author</th><th scope="col">Updated</th></tr></thead><tbody>${page.items.map((o, i) => `<tr><td>${githubObjectButton(o, i)}</td><td><span class="gh-repo-cell">${esc(repoName(s, o.repoId))}</span></td><td>${githubState(o.state)}</td><td>${esc(o.author || '—')}</td><td class="gh-date-cell">${githubDate(o.updatedAt)}</td></tr>`).join('')}</tbody></table></div>${pager(page.offset + page.items.length < page.total, page.items.length, page.total)}` : empty('No matching ' + kinds[state.kind].toLowerCase(), 'Change the filters, check the sync status, or connect a repository. Missing permissions and disabled GitHub features do not appear as empty imported records.');
            }
        }
        catch (e) {
            if (!signal.aborted && n === seq)
                node.innerHTML = `<div class="error-state">${icon('alert')}<p>${esc(errorMessage(e))}</p>${button('Retry', 'gh-reload-data', 'history')}</div>`;
        }
        finally {
            if (!signal.aborted && n === seq)
                node.setAttribute('aria-busy', 'false');
        }
    };
    const pager = (more: boolean, count: number, total: number | undefined) => `<footer class="page-footer"><span>${count ? state.offset + 1 : 0}–${state.offset + count}${total !== undefined ? ' of ' + num(total) : ''} indexed records</span><div class="button-group">${button('Previous', 'gh-prev', 'back', 'small', state.offset === 0 ? 'disabled' : '')}${button('Next', 'gh-next', 'arrow', 'small', more ? '' : 'disabled')}</div></footer>`;
    const renderActivity = (items: GitHubEvent[]) => items.map(e => `<div class="gh-event">${icon(e.type === 'strata' ? 'shield' : e.type.startsWith('workflow') ? 'play' : e.type.startsWith('pull') ? 'branch' : 'history')}<div><strong>${esc(e.title)}</strong><small>${esc(e.actor || 'GitHub')} · ${e.repoId ? esc(repoName(s, e.repoId)) : 'Tenant integration'} · ${githubDate(e.at)}</small></div></div>`).join('') || '<p class="gh-panel-empty">No activity received in this scope yet.</p>';
    root.addEventListener('click', e => {
        const t = (e.target as Element).closest<HTMLElement>('button');
        if (!t)
            return;
        githubSafe(async () => {
            if (t.dataset.ghObject !== undefined) {
                const object = visibleObjects[Number(t.dataset.ghObject)];
                if (object)
                    await openGitHubObject(ctx, object, s, reload);
                return;
            }
            if (t.dataset.ghTab || t.dataset.ghOverviewTarget) {
                const target = t.dataset.ghTab || t.dataset.ghOverviewTarget!;
                state.tab = (target === 'failures' ? 'actions' : target) as Tab;
                state.kind = tabKinds[state.tab]?.[0] || 'issues';
                state.status = target === 'failures' ? 'failure' : '';
                state.offset = 0;
                state.query = '';
                drawChrome();
                await load();
                return;
            }
            if (t.dataset.ghRetry) {
                await command('github.sync', { repoId: Number(t.dataset.ghRetry) });
                toast('Reconciliation queued.');
                await reload();
                return;
            }
            switch (t.dataset.action) {
                case 'gh-register':
                    registerGitHubApp(reload);
                    break;
                case 'gh-connect':
                    await connectGitHub(s, reload);
                    break;
                case 'gh-refresh':
                    await reload();
                    break;
                case 'gh-reload-data':
                    await load();
                    break;
                case 'gh-sync':
                    await command('github.sync', { repoId: state.repoId });
                    toast('Reconciliation queued.');
                    await reload();
                    break;
                case 'gh-repo-configure':
                    if (currentRepo())
                        configureGitHubRepository(ctx, currentRepo()!, reload);
                    break;
                case 'gh-permissions':
                    await githubPermissions(ctx, s, reload);
                    break;
                case 'gh-new-issue':
                    createGitHubIssue(s, state.repoId, reload);
                    break;
                case 'gh-new-pull':
                    createGitHubPull(s, state.repoId, reload);
                    break;
                case 'gh-prev':
                    state.offset = Math.max(0, state.offset - 50);
                    await load();
                    break;
                case 'gh-next':
                    state.offset += 50;
                    await load();
                    break;
            }
        });
    }, { signal });
    root.addEventListener('change', e => { const t = e.target as HTMLSelectElement; githubSafe(async () => { if (t.matches('[data-gh-repo]')) {
        state.repoId = Number(t.value);
        state.offset = 0;
        drawChrome();
        await load();
    }
    else if (t.matches('[data-gh-base]')) {
        state.baseId = t.value;
        state.offset = 0;
        await load();
    }
    else if (t.matches('[data-gh-kind]')) {
        state.kind = t.value as GitHubKind;
        state.status = '';
        state.query = '';
        state.offset = 0;
        drawControls();
        await load();
    }
    else if (t.matches('[data-gh-state]')) {
        state.status = t.value;
        state.offset = 0;
        await load();
    } }); }, { signal });
    root.addEventListener('input', e => { const t = e.target as HTMLInputElement; if (t.matches('[data-gh-search]')) {
        state.query = t.value;
        state.offset = 0;
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => { void load(); }, 180);
    } }, { signal });
    const deep = location.hash.slice(1).split('/').map(decodeURIComponent);
    if (deep[0] === 'github' && deep.length >= 4) {
        state.repoId = Number(deep[1]);
        const kind = deep[2] as GitHubKind;
        if (kinds[kind]) {
            state.kind = kind;
            state.tab = (Object.entries(tabKinds).find(([, ks]) => ks?.includes(kind))?.[0] || 'overview') as Tab;
        }
    }
    drawChrome();
    await load();
    if (deep.length >= 4 && currentRepo() && kinds[deep[2] as GitHubKind]) {
        await openGitHubObject(ctx, { repoId: state.repoId, kind: deep[2] as GitHubKind, id: deep[3], number: Number(deep[4]) || 0, title: 'GitHub item', state: '', url: '', author: '', updatedAt: '' }, s, reload);
        history.replaceState(null, '', '#github');
    }
    const poll = setInterval(() => { if (!document.hidden && !document.querySelector('dialog[open]') && !root.querySelector('input:focus,textarea:focus,select:focus')) {
        githubSafe(reload);
    } }, 15000);
    signal.addEventListener('abort', () => { clearInterval(poll); clearTimeout(searchTimer); seq++; }, { once: true });
}
