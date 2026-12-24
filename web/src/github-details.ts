import { command, ApiError } from './api.js';
import type { UIContext, QueryResult } from './types.js';
import { $, esc, icon, button, field, input, option, dialog, formDialog, confirmDialog, value, toast, errorMessage, markdown } from './ui.js';
import type { GitHubStatus, GitHubRepository, GitHubObject, GitHubData, GitHubDetail, GitHubKind, GitHubLink, GitHubPage } from './github-types.js';
import { dataObject as object, dataArray as array, text, kinds, kindIcons } from './github-types.js';
import { githubState, githubDate, externalLink, canAct, githubSafe, githubMutation, newRequestID, confirmedMutation } from './github-ui.js';
// A request ID stays stable across uncertain browser/network retries. Known
// rejections permit editing and retry; no external write is retried automatically.
function mutationForm() { let id = newRequestID(); return async (repoId: number, action: string, data: unknown, opts: {
    number?: number;
    id?: string;
} = {}) => { try {
    return await githubMutation(repoId, action, data, { ...opts, requestId: id });
}
catch (e) {
    if (e instanceof ApiError && [400, 401, 403, 404, 410, 422, 429].includes(e.status))
        id = newRequestID();
    throw e;
} }; }
const comma = (v: string) => [...new Set(v.split(',').map(x => x.trim()).filter(Boolean))];
const names = (v: unknown, key = 'name') => array(v).map(x => text(x[key])).filter(Boolean).join(', ');
const repositorySelect = (repos: GitHubRepository[], id: number) => `<select name="repo" required>${repos.map(r => option(String(r.id), r.fullName, String(id || repos[0]?.id || 0))).join('')}</select>`;
const bodyField = (body = '') => field('Description (Markdown)', `<textarea name="body" rows="7" maxlength="65000" placeholder="Context, expected behaviour and acceptance criteria…">${esc(body)}</textarea>`);
export function createGitHubIssue(s: GitHubStatus, repoId: number, done: () => Promise<void>): void {
    const repos = s.repositories.filter(r => canAct(s, r, 'issues.write'));
    if (!repos.length) {
        toast('No repository allows issue creation.', 'info');
        return;
    }
    const mutate = mutationForm();
    formDialog('Create a GitHub issue', `${field('Repository', repositorySelect(repos, repoId))}${field('Issue title', input('title', '', 'text', 'required maxlength="256"'))}${bodyField()}<div class="form-grid">${field('Labels', input('labels', '', 'text'), 'Existing label names, comma-separated.')}${field('Assignees', input('assignees', '', 'text'), 'GitHub usernames, comma-separated.')}</div><p class="view-note">This creates an issue on GitHub as the Dayguild App. The local initiating user is recorded in the integration audit.</p>`, async (f) => { await mutate(Number(value(f, 'repo')), 'issue.create', { title: value(f, 'title'), body: value(f, 'body'), labels: comma(value(f, 'labels')), assignees: comma(value(f, 'assignees')) }); toast('Issue created on GitHub.'); await done(); }, { wide: true, submit: 'Create on GitHub' });
}
export function createGitHubPull(s: GitHubStatus, repoId: number, done: () => Promise<void>): void {
    const repos = s.repositories.filter(r => canAct(s, r, 'pulls.write'));
    if (!repos.length) {
        toast('No repository allows pull request creation.', 'info');
        return;
    }
    const mutate = mutationForm();
    const current = repos.find(r => r.id === repoId) || repos[0];
    const d = formDialog('Create a pull request', `${field('Repository', repositorySelect(repos, repoId))}${field('Title', input('title', '', 'text', 'required maxlength="256"'))}<div class="form-grid">${field('Head branch', input('head', '', 'text', 'required placeholder="feature/my-change"'))}${field('Base branch', input('base', current.defaultBranch, 'text', 'required'))}</div>${bodyField()}<label class="check-row"><input type="checkbox" name="draft"><span>Create as a draft</span></label>`, async (f) => { await mutate(Number(value(f, 'repo')), 'pull.create', { title: value(f, 'title'), head: value(f, 'head'), base: value(f, 'base'), body: value(f, 'body'), draft: new FormData(f).has('draft') }); toast('Pull request created on GitHub.'); await done(); }, { wide: true, submit: 'Create on GitHub' });
    $('[name=repo]', d.el).addEventListener('change', () => { $<HTMLInputElement>('[name=base]', d.el).value = repos.find(r => r.id === Number($<HTMLSelectElement>('[name=repo]', d.el).value))?.defaultBranch || ''; });
}
function workflowDispatch(r: GitHubRepository, o: GitHubObject, done: () => Promise<void>): void { const mutate = mutationForm(); formDialog('Run ' + o.title, `${field('Branch or tag', input('ref', r.defaultBranch, 'text', 'required maxlength="255"'))}${field('Workflow inputs (JSON object)', `<textarea name="inputs" class="gh-json" rows="6" spellcheck="false">{}</textarea>`, 'The workflow must declare workflow_dispatch. Use its declared input names.')}<p class="hint-box">This runs repository-defined code on GitHub Actions. It does not execute repository code on the Dayguild server.</p>`, async (f) => { await mutate(r.id, 'actions.dispatch', { ref: value(f, 'ref'), inputs: JSON.parse(value(f, 'inputs')) }, { id: o.id }); toast('Workflow dispatch accepted.'); await done(); }, { submit: 'Run on GitHub' }); }
function elapsed(d: GitHubData): string { const start = Date.parse(text(d.started_at)), end = Date.parse(text(d.completed_at)); if (!Number.isFinite(start) || !Number.isFinite(end))
    return '—'; const n = Math.max(0, Math.round((end - start) / 1000)); return n >= 60 ? `${Math.floor(n / 60)}m ${n % 60}s` : `${n}s`; }
function patchHTML(d: GitHubData): string { const patch = text(d.patch), limit = 24000; return `<details class="gh-diff"><summary><span>${esc(d.filename)}</span><span class="gh-diff-count">+${Number(d.additions) || 0} / −${Number(d.deletions) || 0} · ${esc(d.status)}</span></summary>${patch ? `<pre class="gh-code gh-patch">${esc(patch.slice(0, limit))}</pre>${patch.length > limit ? '<p class="view-note">This preview is limited to 24,000 characters. Open the file on GitHub for the complete patch.</p>' : ''}` : '<p class="gh-panel-empty">GitHub did not include a patch (binary, oversized or unavailable).</p>'}${externalLink(text(d.blob_url), 'Open file')}</details>`; }
export async function openGitHubObject(ctx: UIContext, initial: GitHubObject, s?: GitHubStatus, done: () => Promise<void> = async () => { }): Promise<void> {
    const status = s || await command<GitHubStatus>('github.status');
    const repo = status.repositories.find(r => r.id === initial.repoId);
    if (!repo)
        throw new Error('This repository is not available to your user.');
    let o = initial, data: GitHubData = {}, notice = '', active = 'summary', offset = 0, seq = 0, hasMore = false;
    const abort = new AbortController(), d = dialog(initial.title, `<div class="loading-state">${icon('code')}<span>Fetching current GitHub details…</span></div>`, { panel: true, subtitle: `${repo.fullName} · ${kinds[initial.kind]}` });
    d.el.classList.add('gh-detail');
    d.el.addEventListener('close', () => { abort.abort(); seq++; }, { once: true });
    const args = () => ({ repoId: o.repoId, kind: o.kind, id: o.id, number: o.number });
    const sections = () => o.kind === 'issues' ? ['summary', 'comments', 'timeline', 'work'] : o.kind === 'pulls' ? ['summary', 'comments', 'reviews', ...(canAct(status, repo, 'code.read') ? ['files', 'commits', 'review-comments'] : []), ...(canAct(status, repo, 'actions.read') ? ['checks'] : []), 'work'] : o.kind === 'runs' ? ['summary', 'jobs', 'artifacts', ...(canAct(status, repo, 'deployments.read') ? ['pending-deployments'] : []), 'work'] : o.kind === 'deployments' ? ['summary', 'statuses', 'work'] : o.kind === 'jobs' ? ['summary', 'logs', 'work'] : ['summary', 'work'];
    const labels: Record<string, string> = { summary: 'Overview', comments: 'Comments', timeline: 'Timeline', reviews: 'Reviews', files: 'Files', commits: 'Commits', checks: 'Checks', 'review-comments': 'Review threads', jobs: 'Jobs & steps', artifacts: 'Artifacts', 'pending-deployments': 'Environment gates', statuses: 'Deployment history', work: 'Linked work', logs: 'Log' };
    const draw = () => { d.body.innerHTML = `<div class="gh-detail-meta">${githubState(o.state)}<span>${o.number ? '#' + o.number : esc(o.id.slice(0, 12))}</span><span>${esc(o.author || 'GitHub')} · ${githubDate(o.updatedAt)}</span></div>${o.kind === 'pulls' ? `<div class="gh-branch-line">${icon('branch')}<code>${esc(object(data.head).ref)}</code>${icon('arrow', 'small')}<code>${esc(object(data.base).ref)}</code><span>${esc(text(data.additions))} additions · ${esc(text(data.deletions))} deletions · ${esc(text(data.changed_files))} files</span></div>` : ''}<div class="gh-detail-actions">${externalLink(o.url)}${button('Refresh details', 'gh-detail-refresh', 'history', 'small')}${canAct(status, repo, 'links.write') ? button('Link work item', 'gh-detail-link', 'link', 'small') : ''}${button('Copy link', 'gh-copy-link', 'copy', 'small')}${canAct(status, repo, o.kind === 'pulls' ? 'pulls.write' : 'issues.write') && ['issues', 'pulls'].includes(o.kind) ? button('Comment', 'gh-comment', 'file', 'small') : ''}${canAct(status, repo, o.kind === 'issues' ? 'issues.write' : 'pulls.write') && ['issues', 'pulls'].includes(o.kind) ? button('Edit', 'gh-edit', 'edit', 'small') : ''}${o.kind === 'pulls' && canAct(status, repo, 'pulls.write') ? `${button('Review', 'gh-review', 'checkCircle', 'small')}${button('Request reviewers', 'gh-reviewers', 'users', 'small')}` : ''}${o.kind === 'pulls' && data.state === 'open' && !data.draft && canAct(status, repo, 'pulls.merge') ? button('Merge…', 'gh-merge', 'branch', 'small primary') : ''}${o.kind === 'workflows' && canAct(status, repo, 'actions.run') ? button('Run workflow', 'gh-dispatch', 'play', 'small primary') : ''}${o.kind === 'runs' && data.status === 'completed' && canAct(status, repo, 'actions.run') ? `${button('Re-run all jobs', 'gh-rerun', 'history', 'small')}${button('Re-run failed jobs', 'gh-rerun-failed', 'history', 'small')}` : ''}${o.kind === 'runs' && data.status !== 'completed' && canAct(status, repo, 'actions.cancel') ? button('Cancel run', 'gh-cancel', 'stop', 'small danger') : ''}</div><div class="gh-tabs gh-detail-tabs" role="tablist" aria-label="GitHub item details">${sections().map(key => `<button role="tab" type="button" data-gh-section="${key}" aria-selected="${active === key}" class="${active === key ? 'active' : ''}">${labels[key]}</button>`).join('')}</div><div data-gh-section-body></div>`; };
    const reload = async () => { const n = ++seq; try {
        const result = await command<GitHubDetail>('github.detail', args(), abort.signal);
        if (abort.signal.aborted || n !== seq)
            return;
        o = result.object;
        data = result.data;
        notice = result.notice || '';
        $('.dialog-head h2', d.el).textContent = o.title;
        draw();
        await section();
    }
    catch (e) {
        if (!abort.signal.aborted)
            d.body.innerHTML = `<div class="error-state">${icon('alert')}<p>${esc(errorMessage(e))}</p>${button('Retry', 'gh-detail-refresh', 'history')}</div>`;
    } };
    const summary = () => {
        const body = text(data.body) || text(object(data.commit).message), labelsHTML = array(data.labels).map(l => `<span class="tag">${esc(l.name)}</span>`).join(' ');
        const facts: [
            string,
            string
        ][] = [];
        if (['issues', 'pulls'].includes(o.kind))
            facts.push(['Assignees', names(data.assignees, 'login') || 'Unassigned'], ['Milestone', text(object(data.milestone).title) || 'None'], ['Comments', text(data.comments) || '0']);
        if (o.kind === 'pulls')
            facts.push(['Head SHA', text(object(data.head).sha)], ['Mergeability', data.mergeable === null ? 'GitHub is calculating' : data.mergeable === false ? 'Conflicts detected' : data.mergeable === true ? 'No merge conflicts' : 'Unknown'], ['Merge state', text(data.mergeable_state) || 'Unknown']);
        if (o.kind === 'runs')
            facts.push(['Workflow', text(data.name)], ['Branch', text(data.head_branch)], ['Commit', text(data.head_sha)], ['Trigger', text(data.event)], ['Run attempt', text(data.run_attempt)], ['Started', githubDate(text(data.run_started_at))]);
        if (o.kind === 'jobs')
            facts.push(['Runner', text(data.runner_name) || 'Not assigned'], ['Runner group', text(data.runner_group_name) || '—'], ['Duration', elapsed(data)]);
        if (o.kind === 'workflows')
            facts.push(['Workflow file', text(data.path)], ['State', text(data.state)]);
        if (o.kind === 'releases')
            facts.push(['Tag', text(data.tag_name)], ['Target', text(data.target_commitish)], ['Published', text(data.published_at) || 'Not published']);
        if (o.kind === 'deployments')
            facts.push(['Environment', text(data.environment)], ['Ref', text(data.ref)], ['SHA', text(data.sha)], ['Task', text(data.task)]);
        if (['statuses', 'deployment-statuses'].includes(o.kind))
            facts.push(['Context', text(data.context || data.environment)], ['Description', text(data.description)], ['State', text(data.state)]);
        if (o.kind === 'branches')
            facts.push(['Commit', text(object(data.commit).sha)], ['Protection', data.protected ? 'Protected' : 'Not protected']);
        if (['dependabot', 'code-scanning'].includes(o.kind)) {
            const advisory = object(data.security_advisory), rule = object(data.rule);
            facts.push(['Severity', text(advisory.severity || rule.security_severity_level || rule.severity)], ['Package / rule', text(object(object(data.dependency).package).name || rule.id)], ['Dismissed reason', text(data.dismissed_reason) || '—']);
        }
        return `${notice ? `<p class="hint-box">${esc(notice)}</p>` : ''}${labelsHTML ? `<div class="gh-labels">${labelsHTML}</div>` : ''}${facts.length ? `<dl class="gh-facts">${facts.map(([key, v]) => `<div><dt>${key}</dt><dd>${esc(v || '—')}</dd></div>`).join('')}</dl>` : ''}${body ? `<article class="document-preview gh-markdown">${markdown(body)}</article>` : '<p class="gh-panel-empty">No description supplied.</p>'}${o.kind === 'commits' ? array(data.files).map(patchHTML).join('') : ''}${o.kind === 'jobs' ? stepsHTML(array(data.steps)) : ''}${o.kind === 'releases' && array(data.assets).length ? `<h3 class="section-title">Release assets</h3>${array(data.assets).map(a => `<div class="gh-asset"><span><strong>${esc(a.name)}</strong><small>${Math.round(Number(a.size || 0) / 1024)} KiB · ${Number(a.download_count || 0)} downloads</small></span>${externalLink(text(a.browser_download_url), 'Download')}</div>`).join('')}` : ''}<p class="view-note">Repository text is untrusted content. Dayguild does not execute embedded HTML or commands. GitHub remains authoritative.</p>`;
    };
    const stepsHTML = (steps: GitHubData[]) => `<div class="gh-steps">${steps.map(step => `<div><span class="gh-step-no">${Number(step.number) || ''}</span><strong>${esc(step.name)}</strong>${githubState(text(step.conclusion || step.status))}<small>${elapsed(step)}</small></div>`).join('')}</div>`;
    const section = async () => {
        const n = ++seq;
        const node = $('[data-gh-section-body]', d.el);
        node.setAttribute('aria-busy', 'true');
        node.innerHTML = '<p class="gh-panel-empty">Loading…</p>';
        try {
            if (active === 'summary') {
                node.innerHTML = summary();
                return;
            }
            if (active === 'work') {
                await mountObjectLinks(ctx, node, o, status, async () => { await section(); await done(); });
                return;
            }
            if (active === 'logs') {
                const result = await command<{
                    text: string;
                    truncated: boolean;
                }>('github.detail', { ...args(), action: 'logs' }, abort.signal);
                if (n !== seq || abort.signal.aborted)
                    return;
                node.innerHTML = `${result.truncated ? '<p class="hint-box warning">Log preview limited to 4 MiB. Open the job on GitHub for the complete log.</p>' : ''}<pre class="gh-code gh-log">${esc(result.text || 'No log content available.')}</pre>`;
                return;
            }
            const result = await command<{
                items: GitHubData[];
                hasMore: boolean;
            }>('github.detail', { ...args(), action: active, offset, limit: 100 }, abort.signal);
            if (n !== seq || abort.signal.aborted)
                return;
            const items = Array.isArray(result.items) ? result.items : [];
            hasMore = result.hasMore;
            if (active === 'files')
                node.innerHTML = items.map(patchHTML).join('') || '<p class="gh-panel-empty">No changed files returned.</p>';
            else if (active === 'jobs')
                node.innerHTML = items.map(j => `<details class="gh-job" open><summary><span>${icon('code')}<strong>${esc(j.name)}</strong></span>${githubState(text(j.conclusion || j.status))}<small>${elapsed(j)}</small></summary>${stepsHTML(array(j.steps))}<button class="btn small" type="button" data-gh-job="${esc(j.id)}" data-gh-job-name="${esc(j.name)}">${icon('file')}Open job and log</button></details>`).join('') || '<p class="gh-panel-empty">No jobs available yet.</p>';
            else if (active === 'artifacts')
                node.innerHTML = items.map(a => `<div class="gh-asset"><span><strong>${esc(a.name)}</strong><small>${Math.round(Number(a.size_in_bytes || 0) / 1024)} KiB · ${a.expired ? 'Expired' : 'Expires ' + githubDate(text(a.expires_at))}</small></span>${!a.expired ? `<a class="btn small" href="/api/github/artifacts/${o.repoId}/${encodeURIComponent(text(a.id))}" download>${icon('download')}Download ZIP</a>` : '<span class="muted">Unavailable</span>'}</div>`).join('') || '<p class="gh-panel-empty">No retained artifacts for this run.</p>';
            else if (active === 'pending-deployments')
                node.innerHTML = items.map(g => `<div class="gh-gate"><h3>${icon('lock')}${esc(object(g.environment).name)}</h3><p>Waiting for environment protection rules. Required reviewers: ${array(g.reviewers).map(r => esc(object(r.reviewer).login || object(r.reviewer).name)).join(', ') || 'Configured on GitHub'}.</p><p class="view-note">Approvals by named users or teams must be performed by those reviewers on GitHub. Dayguild does not impersonate them or bypass environment protections.</p>${externalLink(o.url, 'Review on GitHub')}</div>`).join('') || '<p class="gh-panel-empty">No pending environment approvals for this run.</p>';
            else if (active === 'checks')
                node.innerHTML = items.map(c => `<div class="gh-check"><span><strong>${esc(c.name)}</strong><small>${esc(object(c.app).name)} · ${elapsed(c)}</small></span>${githubState(text(c.conclusion || c.status))}</div>${object(c.output).summary ? `<div class="document-preview gh-markdown">${markdown(text(object(c.output).summary))}</div>` : ''}`).join('') || '<p class="gh-panel-empty">No check runs for this head commit.</p>';
            else if (active === 'commits')
                node.innerHTML = items.map(c => `<div class="gh-comment"><header><code>${esc(text(c.sha).slice(0, 12))}</code><span>${esc(object(c.author).login || object(object(c.commit).author).name)}</span>${externalLink(text(c.html_url), 'Commit')}</header><p>${esc(object(c.commit).message)}</p></div>`).join('') || '<p class="gh-panel-empty">No commits returned.</p>';
            else if (active === 'statuses')
                node.innerHTML = items.map(x => `<div class="gh-comment"><header>${githubState(text(x.state))}<span>${githubDate(text(x.created_at))}</span></header><p>${esc(x.description || x.environment || 'Deployment update')}</p><small>${esc(x.environment_url || x.log_url)}</small></div>`).join('') || '<p class="gh-panel-empty">No deployment status updates returned.</p>';
            else
                node.innerHTML = items.map(c => `<article class="gh-comment"><header><strong>${esc(object(c.user || c.actor).login || 'GitHub')}</strong><span>${esc(c.state || c.event || 'comment')} · ${githubDate(text(c.updated_at || c.submitted_at || c.created_at))}</span>${externalLink(text(c.html_url), 'Open')}</header>${c.path ? `<p><code>${esc(c.path)}</code> · line ${esc(c.line || c.original_line || '—')}${c.in_reply_to_id ? ' · Reply to #' + esc(c.in_reply_to_id) : ''}</p>` : ''}${c.diff_hunk ? `<pre class="gh-code">${esc(text(c.diff_hunk).slice(0, 16000))}</pre>` : ''}<div class="document-preview gh-markdown">${markdown(text(c.body) || text(c.message) || 'No additional text.')}</div></article>`).join('') || '<p class="gh-panel-empty">Nothing here yet.</p>';
            if (offset || hasMore)
                node.insertAdjacentHTML('beforeend', `<div class="page-footer"><span>Page ${offset / 100 + 1} · ${items.length} records</span><div class="button-group">${button('Previous', 'gh-detail-prev', 'back', 'small', offset ? '' : 'disabled')}${button('Next', 'gh-detail-next', 'arrow', 'small', hasMore ? '' : 'disabled')}</div></div>`);
        }
        catch (e) {
            if (!abort.signal.aborted && n === seq)
                node.innerHTML = `<div class="error-state"><p>${esc(errorMessage(e))}</p>${button('Retry section', 'gh-section-retry', 'history')}</div>`;
        }
        finally {
            if (!abort.signal.aborted && n === seq)
                node.removeAttribute('aria-busy');
        }
    };
    const after = async () => { await reload(); await done(); };
    d.el.addEventListener('click', e => {
        const t = (e.target as Element).closest<HTMLElement>('button');
        if (!t)
            return;
        githubSafe(async () => {
            if (t.dataset.ghSection) {
                active = t.dataset.ghSection;
                offset = 0;
                draw();
                await section();
                return;
            }
            if (t.dataset.ghJob) {
                await openGitHubObject(ctx, { ...o, kind: 'jobs', id: t.dataset.ghJob, number: 0, title: t.dataset.ghJobName || 'Job' }, status, done);
                return;
            }
            switch (t.dataset.action) {
                case 'gh-detail-refresh':
                    await reload();
                    break;
                case 'gh-section-retry':
                    await section();
                    break;
                case 'gh-detail-prev':
                    offset = Math.max(0, offset - 100);
                    await section();
                    break;
                case 'gh-detail-next':
                    offset += 100;
                    await section();
                    break;
                case 'gh-copy-link':
                    await navigator.clipboard.writeText(`${location.origin}/#github/${o.repoId}/${o.kind}/${encodeURIComponent(o.id)}/${o.number}`);
                    toast('GitHub item link copied.');
                    break;
                case 'gh-detail-link': {
                    const { pickRecords } = await import('./editors.js');
                    const selected = await pickRecords(ctx, [], { single: true, title: 'Link a Dayguild work item' });
                    if (selected?.length) {
                        await command('github.links.save', { ...args(), recordId: selected[0].id });
                        toast('Work item linked.');
                        active = 'work';
                        draw();
                        await section();
                    }
                    break;
                }
                case 'gh-dispatch':
                    workflowDispatch(repo, o, after);
                    break;
                case 'gh-rerun':
                    await confirmedMutation(repo.id, 'actions.rerun', {}, { id: o.id }, 'Re-run every job?', 'GitHub will execute the repository workflow again. This may incur compute costs and external side effects.', after);
                    break;
                case 'gh-rerun-failed':
                    await confirmedMutation(repo.id, 'actions.rerun-failed', {}, { id: o.id }, 'Re-run failed jobs?', 'GitHub will re-run the failed jobs and their dependent jobs.', after);
                    break;
                case 'gh-cancel':
                    await confirmedMutation(repo.id, 'actions.cancel', {}, { id: o.id }, 'Cancel this workflow run?', 'Running jobs will receive a cancellation request. Already completed external effects cannot be undone.', after);
                    break;
                case 'gh-comment': {
                    const mutate = mutationForm();
                    formDialog('Comment on ' + (o.number ? '#' + o.number : o.title), field('Comment', `<textarea name="body" required rows="7" maxlength="65000"></textarea>`), async (f) => { await mutate(repo.id, o.kind === 'pulls' ? 'pull.comment' : 'issue.comment', { body: value(f, 'body') }, { number: o.number }); active = 'comments'; await after(); }, { submit: 'Post on GitHub' });
                    break;
                }
                case 'gh-edit': {
                    const mutate = mutationForm();
                    formDialog('Edit ' + (o.number ? '#' + o.number : o.title), `${field('Title', input('title', text(data.title), 'text', 'required maxlength="256"'))}${bodyField(text(data.body))}${field('State', `<select name="state">${option('open', 'Open', text(data.state))}${option('closed', 'Closed', text(data.state))}</select>`)}${o.kind === 'issues' ? `<div class="form-grid">${field('Labels', input('labels', names(data.labels), 'text'))}${field('Assignees', input('assignees', names(data.assignees, 'login'), 'text'))}</div>` : ''}<p class="view-note">These changes are written to GitHub, not just Dayguild. Check for concurrent edits before saving.</p>`, async (f) => { const v: GitHubData = { title: value(f, 'title'), body: value(f, 'body'), state: value(f, 'state') }; if (o.kind === 'issues') {
                        v.labels = comma(value(f, 'labels'));
                        v.assignees = comma(value(f, 'assignees'));
                    } await mutate(repo.id, o.kind === 'issues' ? 'issue.update' : 'pull.update', v, { number: o.number }); await after(); }, { wide: true, submit: 'Save on GitHub' });
                    break;
                }
                case 'gh-review': {
                    const mutate = mutationForm();
                    formDialog('Review pull request #' + o.number, `${field('Review decision', `<select name="event"><option value="COMMENT">Comment</option><option value="APPROVE">Approve</option><option value="REQUEST_CHANGES">Request changes</option></select>`)}${field('Review comment', `<textarea name="body" rows="6" maxlength="65000"></textarea>`)}<p class="view-note">The review is submitted as the GitHub App against head ${esc(text(object(data.head).sha).slice(0, 12))}, not as your personal GitHub account.</p>`, async (f) => { await mutate(repo.id, 'pull.review', { event: value(f, 'event'), body: value(f, 'body'), commit_id: text(object(data.head).sha) }, { number: o.number }); active = 'reviews'; await after(); }, { submit: 'Submit review' });
                    break;
                }
                case 'gh-reviewers': {
                    const mutate = mutationForm();
                    formDialog('Request reviewers', `${field('GitHub usernames', input('reviewers', '', 'text'), 'Comma-separated.')}${field('Team slugs', input('teams', '', 'text'), 'Comma-separated organization team slugs.')}`, async (f) => { const reviewers = comma(value(f, 'reviewers')), teams = comma(value(f, 'teams')); if (!reviewers.length && !teams.length)
                        throw new Error('Choose at least one reviewer or team.'); await mutate(repo.id, 'pull.request-review', { reviewers, team_reviewers: teams }, { number: o.number }); await after(); }, { submit: 'Request on GitHub' });
                    break;
                }
                case 'gh-merge': {
                    const sha = text(object(data.head).sha), mutate = mutationForm();
                    formDialog('Merge pull request #' + o.number, `<p class="hint-box warning">This changes ${esc(object(data.base).ref)} on GitHub. The current head SHA is pinned; Dayguild will not merge a newer, unseen head.</p><code class="gh-sha">${esc(sha)}</code>${field('Merge method', `<select name="method"><option value="squash">Squash</option><option value="merge">Merge commit</option><option value="rebase">Rebase</option></select>`)}<label class="check-row"><input type="checkbox" name="approved" required><span>I have reviewed this change and authorize the merge.</span></label>`, async (f) => { await mutate(repo.id, 'pull.merge', { sha, merge_method: value(f, 'method') }, { number: o.number }); toast('Pull request merged.'); active = 'summary'; await after(); }, { submit: 'Merge on GitHub' });
                    break;
                }
            }
        });
    });
    await reload();
}
async function mountObjectLinks(ctx: UIContext, node: HTMLElement, o: GitHubObject, s: GitHubStatus, done: () => Promise<void>): Promise<void> {
    const links = await command<GitHubLink[]>('github.links.list', { repoId: o.repoId, kind: o.kind, id: o.id });
    if (!node.isConnected)
        return;
    const q = links.length ? await command<QueryResult>('records.list', { filters: [{ field: 'id', op: 'in', value: links.map(l => l.link.recordId).slice(0, 200) }], limit: 200 }) : undefined;
    node.innerHTML = links.map((l, i) => { const work = q?.records.find(r => r.id === l.link.recordId); return `<div class="gh-work-link"><button class="gh-object-title" type="button" data-gh-work="${esc(l.link.recordId)}">${icon('link')}<span>${esc(work?.title || 'Linked work item')}<small>${esc(work?.key || l.link.recordId)}</small></span></button>${canAct(s, s.repositories.find(r => r.id === o.repoId), 'links.write') ? `<button class="btn small ghost" type="button" data-gh-unlink="${i}">Unlink</button>` : ''}</div>`; }).join('') || '<p class="gh-panel-empty">No Dayguild work items linked. Use “Link work item” above to connect this delivery evidence.</p>';
    node.onclick = e => { const t = (e.target as Element).closest<HTMLElement>('button'); if (!t)
        return; githubSafe(async () => { if (t.dataset.ghWork)
        await ctx.openRecord(t.dataset.ghWork); if (t.dataset.ghUnlink !== undefined && await confirmDialog('Remove this work link?', 'Neither the Dayguild record nor the GitHub object will be deleted.', 'Unlink')) {
        const l = links[Number(t.dataset.ghUnlink)].link;
        await command('github.links.delete', { repoId: l.repoId, kind: l.kind, id: l.externalId, recordId: l.recordId });
        await done();
    } }); };
}
export async function mountRecordDevelopment(ctx: UIContext, node: HTMLElement, recordId: string): Promise<void> {
    let status: GitHubStatus;
    try {
        status = await command<GitHubStatus>('github.status');
    }
    catch (e) {
        if (node.isConnected)
            node.innerHTML = `<p class="view-note">${esc(errorMessage(e))}</p>`;
        return;
    }
    const load = async () => {
        const links = await command<GitHubLink[]>('github.links.list', { recordId });
        if (!node.isConnected)
            return;
        node.innerHTML = `<div class="gh-record-head"><p>Repository evidence stays behind its own permissions.</p>${status.repositories.some(r => canAct(status, r, 'links.write')) ? button('Link GitHub item', 'gh-record-link', 'link', 'small') : ''}</div>${links.map((l, i) => `<div class="gh-work-link"><button class="gh-object-title" type="button" data-gh-linked="${i}">${icon(kindIcons[l.object.kind])}<span>${esc(l.object.title)}<small>${esc(status.repositories.find(r => r.id === l.object.repoId)?.fullName)} · ${esc(kinds[l.object.kind])}${l.object.number ? ' #' + l.object.number : ''}</small></span></button>${githubState(l.object.state)}${canAct(status, status.repositories.find(r => r.id === l.object.repoId), 'links.write') ? `<button class="btn small ghost" type="button" data-gh-remove-link="${i}">Unlink</button>` : ''}</div>`).join('') || '<p class="gh-panel-empty">No visible GitHub items linked to this work yet.</p>'}${!status.configured ? '<p class="view-note">An administrator can register the App from the GitHub page.</p>' : ''}`;
        node.onclick = e => { const t = (e.target as Element).closest<HTMLElement>('button'); if (!t)
            return; githubSafe(async () => { if (t.dataset.ghLinked !== undefined)
            await openGitHubObject(ctx, links[Number(t.dataset.ghLinked)].object, status, load); if (t.dataset.ghRemoveLink !== undefined && await confirmDialog('Unlink GitHub item?', 'The source item will remain on GitHub.', 'Unlink')) {
            const l = links[Number(t.dataset.ghRemoveLink)].link;
            await command('github.links.delete', { repoId: l.repoId, kind: l.kind, id: l.externalId, recordId });
            await load();
        } if (t.dataset.action === 'gh-record-link') {
            const choice = await pickGitHubObject(status);
            if (choice) {
                await command('github.links.save', { repoId: choice.repoId, kind: choice.kind, id: choice.id, recordId });
                await load();
            }
        } }); };
    };
    await load();
}
async function pickGitHubObject(s: GitHubStatus): Promise<GitHubObject | null> {
    return new Promise(resolve => {
        const repos = s.repositories.filter(r => canAct(s, r, 'links.write'));
        if (!repos.length) {
            resolve(null);
            return;
        }
        let repoId = repos[0].id, kind: GitHubKind = 'issues', offset = 0, chosen: GitHubObject | undefined, seq = 0, timer: ReturnType<typeof setTimeout> | undefined, settled = false;
        const abort = new AbortController(), d = dialog('Choose a GitHub item', `<div class="form-grid">${field('Repository', repositorySelect(repos, repoId))}${field('Dataset', `<select name="kind">${(['issues', 'pulls', 'runs', 'commits', 'releases', 'deployments'] as GitHubKind[]).map(k => option(k, kinds[k], kind)).join('')}</select>`)}</div>${field('Search', input('search', '', 'search', 'placeholder="Title or #number"'))}<div data-gh-picker></div>`, { wide: true, footer: button('Use selected item', 'gh-picker-use', 'link', 'primary', 'disabled') });
        const load = async () => {
            chosen = undefined;
            $<HTMLButtonElement>('[data-action=gh-picker-use]', d.el).disabled = true;
            const n = ++seq;
            const page = await command<GitHubPage>('github.objects', { repoId, kind, offset, limit: 50, search: $<HTMLInputElement>('[name=search]', d.el).value }, abort.signal);
            if (abort.signal.aborted || n !== seq)
                return;
            $('[data-gh-picker]', d.el).innerHTML = page.items.map((o, i) => `<label class="gh-candidate"><input type="radio" name="ghChoice" value="${i}"><span><strong>${esc(o.title)}</strong><small>${o.number ? '#' + o.number : esc(o.id.slice(0, 12))} · ${esc(o.state)}</small></span></label>`).join('') + `<div class="page-footer"><span>${page.total} indexed items</span><div class="button-group">${button('Previous', 'gh-picker-prev', 'back', 'small', offset ? '' : 'disabled')}${button('Next', 'gh-picker-next', 'arrow', 'small', offset + 50 < page.total ? '' : 'disabled')}</div></div>`;
            for (const radio of d.el.querySelectorAll<HTMLInputElement>('[name=ghChoice]'))
                radio.onchange = () => { chosen = page.items[Number(radio.value)]; $<HTMLButtonElement>('[data-action=gh-picker-use]', d.el).disabled = false; };
        };
        const safeLoad = () => githubSafe(load);
        d.el.addEventListener('change', e => { const t = e.target as HTMLSelectElement; if (t.name === 'repo')
            repoId = Number(t.value); if (t.name === 'kind')
            kind = t.value as GitHubKind; if (['repo', 'kind'].includes(t.name)) {
            offset = 0;
            chosen = undefined;
            $<HTMLButtonElement>('[data-action=gh-picker-use]', d.el).disabled = true;
            safeLoad();
        } });
        $('[name=search]', d.el).addEventListener('input', () => { offset = 0; clearTimeout(timer); timer = setTimeout(safeLoad, 180); });
        d.el.addEventListener('click', e => { const t = (e.target as Element).closest<HTMLElement>('button'); if (!t)
            return; if (t.dataset.action === 'gh-picker-next') {
            offset += 50;
            safeLoad();
        } if (t.dataset.action === 'gh-picker-prev') {
            offset -= 50;
            safeLoad();
        } if (t.dataset.action === 'gh-picker-use' && chosen) {
            settled = true;
            resolve(chosen);
            d.close();
        } });
        d.el.addEventListener('close', () => { abort.abort(); clearTimeout(timer); if (!settled)
            resolve(null); }, { once: true });
        safeLoad();
    });
}
