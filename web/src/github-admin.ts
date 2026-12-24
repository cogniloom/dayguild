import { command, request, ApiError } from './api.js';
import type { UIContext } from './types.js';
import { $, esc, button, field, input, option, formDialog, dialog, value, values, toast, confirmDialog, errorMessage } from './ui.js';
import type { GitHubStatus, GitHubRepository, GitHubIAM } from './github-types.js';
import { externalLink, githubSafe } from './github-ui.js';
export function registerGitHubApp(done: () => Promise<void>): void {
    formDialog('Create the Dayguild GitHub App', `<p class="hint-box">GitHub will show the requested permissions before you approve. Credentials stay on your Dayguild server; no personal access token is needed.</p>${field('App owner organization (optional)', input('owner', '', 'text', 'placeholder="my-organization" pattern="[A-Za-z0-9-]+" maxlength="100"'), 'Leave blank to register under your personal GitHub account. A private App can be installed only by its owner.')}${field('Permission profile', `<select name="mode"><option value="observe">Observe — read-only repository visibility</option><option value="collaborate">Collaborate — issues, PRs and workflow actions</option><option value="delivery">Delivery — collaboration plus PR merges</option></select>`, 'Dayguild repository roles and deny-first policies restrict these permissions further.')}<label class="check-row"><input type="checkbox" name="security"><span>Request access to Dependabot and code-scanning alerts</span></label><p class="view-note">This requires a public HTTPS Dayguild origin. Each tenant registers its own App. GitHub feature availability and organizational approval still apply.</p>`, async (f) => {
        const result = await request<{
            action: string;
            manifest: unknown;
        }>('/api/github/setup/start', 'POST', { owner: value(f, 'owner'), mode: value(f, 'mode'), security: new FormData(f).has('security') });
        const form = document.createElement('form');
        form.method = 'POST';
        form.action = result.action;
        const manifest = document.createElement('input');
        manifest.type = 'hidden';
        manifest.name = 'manifest';
        manifest.value = JSON.stringify(result.manifest);
        form.append(manifest);
        document.body.append(form);
        form.submit();
        await done();
    }, { submit: 'Continue to GitHub' });
}
export async function connectGitHub(s: GitHubStatus, done: () => Promise<void>): Promise<void> {
    const d = dialog('Connect repositories', `<div class="gh-setup-steps"><section><span>1</span><div><h3>Install your App</h3><p>Choose the repositories GitHub should make available to Dayguild.</p>${externalLink(s.installationURL || '', 'Install or manage repositories')}</div></section><section><span>2</span><div><h3>Verify your access</h3><p>Authorize with GitHub. Dayguild imports only repositories where you are an administrator.</p>${button('Verify with GitHub', 'gh-authorize', 'lock', 'primary')}</div></section><section><span>3</span><div><h3>Select repositories for this tenant</h3><div data-gh-installations>Checking for a recent verification…</div></div></section></div>`, { wide: true });
    $('[data-action=gh-authorize]', d.el).addEventListener('click', () => githubSafe(async () => { const v = await request<{
        url: string;
    }>('/api/github/connect/start', 'POST', {}); location.assign(v.url); }));
    let selectedInstallation = '';
    let page = 0;
    const selected = new Map<number, GitHubRepository>();
    type Candidates = {
        repositories: {
            repository: GitHubRepository;
            canConnect: boolean;
        }[];
        hasMore: boolean;
        offset: number;
    };
    const load = async () => {
        const out = await command<Candidates>('github.candidates', { id: selectedInstallation, offset: page });
        if (!d.el.isConnected)
            return;
        $('[data-gh-candidates]', d.el).innerHTML = `<div class="gh-candidate-list">${out.repositories.map(({ repository: r, canConnect }) => `<label class="gh-candidate"><input type="checkbox" name="repo" value="${r.id}" ${selected.has(r.id) ? 'checked' : ''} ${canConnect ? '' : 'disabled'}><span><strong>${esc(r.fullName)}</strong><small>${r.private ? 'Private' : 'Public'}${canConnect ? '' : ' · GitHub repository administrator required'}${s.repositories.some(x => x.id === r.id) ? ' · Already connected' : ''}</small></span></label>`).join('') || '<p class="muted">No repositories in this installation.</p>'}</div><div class="page-footer"><span data-gh-selected>${selected.size} selected</span><div class="button-group">${button('Previous', 'gh-candidate-prev', 'back', 'small', page === 0 ? 'disabled' : '')}${button('Next', 'gh-candidate-next', 'arrow', 'small', out.hasMore ? '' : 'disabled')}${button('Connect selected', 'gh-connect-selected', 'link', 'primary')}</div></div>`;
        const current = new Map(out.repositories.map(x => [x.repository.id, x.repository]));
        for (const el of d.el.querySelectorAll<HTMLInputElement>('[name=repo]'))
            el.addEventListener('change', () => { if (el.checked)
                selected.set(Number(el.value), current.get(Number(el.value))!);
            else
                selected.delete(Number(el.value)); $('[data-gh-selected]', d.el).textContent = `${selected.size} selected`; });
        $('[data-action=gh-candidate-prev]', d.el).addEventListener('click', () => githubSafe(async () => { page -= 100; await load(); }));
        $('[data-action=gh-candidate-next]', d.el).addEventListener('click', () => githubSafe(async () => { page += 100; await load(); }));
        $('[data-action=gh-connect-selected]', d.el).addEventListener('click', () => githubSafe(async () => { if (!selected.size)
            throw new Error('Select at least one repository.'); const btn = $<HTMLButtonElement>('[data-action=gh-connect-selected]', d.el); btn.disabled = true; try {
            await command('github.connect', { id: selectedInstallation, data: { repoIds: [...selected.keys()] } });
            d.close();
            toast('Repositories connected. Initial indexing has started.');
            await done();
        }
        finally {
            btn.disabled = false;
        } }));
    };
    try {
        const proof = await command<{
            login: string;
            installations: {
                id: number;
                account: string;
            }[];
        }>('github.candidates');
        if (!d.el.isConnected)
            return;
        $('[data-gh-installations]', d.el).innerHTML = `<p class="view-note">Verified as ${esc(proof.login)}. Verification expires after 10 minutes.</p>${proof.installations.length ? field('GitHub installation', `<select data-gh-installation>${proof.installations.map(i => option(String(i.id), i.account, String(proof.installations[0].id))).join('')}</select>`) : '<p class="muted">Install the App, then verify with GitHub again.</p>'}<div data-gh-candidates></div>`;
        if (proof.installations.length) {
            selectedInstallation = String(proof.installations[0].id);
            $('[data-gh-installation]', d.el).addEventListener('change', e => githubSafe(async () => { selectedInstallation = (e.target as HTMLSelectElement).value; page = 0; selected.clear(); await load(); }));
            await load();
        }
    }
    catch (e) {
        if (d.el.isConnected)
            $('[data-gh-installations]', d.el).textContent = e instanceof ApiError && [400, 404].includes(e.status) ? 'Complete verification above to select repositories.' : errorMessage(e);
    }
}
export function configureGitHubRepository(ctx: UIContext, r: GitHubRepository, done: () => Promise<void>): void {
    const d = formDialog('Configure ' + r.fullName, `<h3>Project, programme and portfolio mappings</h3><p class="view-note">A repository can support multiple bases. Mapping does not copy private data into shared records or grant repository access.</p><div class="check-grid">${ctx.boot.bases.filter(b => !b.archived).map(b => `<label class="check-row"><input type="checkbox" name="baseId" value="${esc(b.id)}" ${r.baseIds?.includes(b.id) ? 'checked' : ''}><span>${esc(b.name)} · ${esc(b.kind)}</span></label>`).join('') || '<p class="muted">Create a base first.</p>'}</div>${field('Trusted repository attributes (JSON)', `<textarea name="attributes" class="gh-json" rows="5" spellcheck="false">${esc(JSON.stringify(r.attributes || {}, null, 2))}</textarea>`, 'For ABAC, e.g. {"team":"platform","environment":"production"}. Only administrators can edit these attributes.')}<hr class="gh-rule">${button('Disconnect repository', 'gh-disconnect', 'trash', 'danger')}<p class="view-note">Disconnect removes cached repository content from this tenant, but does not uninstall the App on GitHub.</p>`, async (f) => { await command('github.repository.configure', { repoId: r.id, data: { baseIds: values(f, 'baseId'), attributes: JSON.parse(value(f, 'attributes') || '{}') } }); toast('Repository configuration saved.'); await done(); }, { wide: true });
    $('[data-action=gh-disconnect]', d.el).addEventListener('click', () => githubSafe(async () => { if (await confirmDialog('Disconnect ' + r.fullName + '?', 'Cached GitHub content and access will be removed. GitHub itself will not be changed.', 'Disconnect')) {
        await command('github.disconnect', { repoId: r.id });
        d.close();
        await done();
    } }));
}
export async function githubPermissions(ctx: UIContext, s: GitHubStatus, done: () => Promise<void>): Promise<void> {
    const iam = await command<GitHubIAM>('github.permissions.get');
    let grants = structuredClone(iam.grants || []);
    const d = formDialog('GitHub access policies', `<p class="hint-box">Deny by default for ordinary users. Explicit ABAC denies override role grants and administrator data access. Administrators retain policy-management authority. Read-only API tokens cannot write.</p><h3>Repository role grants</h3><div data-gh-grants></div><div class="form-grid three">${field('Local user', `<select name="grantUser">${ctx.boot.users.filter(u => !u.disabled).map(u => option(u.id, u.name, '')).join('')}</select>`)}${field('Repository', `<select name="grantRepo"><option value="0">Every connected repository</option>${s.repositories.map(r => option(String(r.id), r.fullName, '')).join('')}</select>`)}${field('Repository role', `<select name="grantRole">${['viewer', 'triager', 'developer', 'maintainer'].map(role => option(role, role, 'viewer')).join('')}</select>`)}</div>${button('Add role grant', 'gh-add-grant', 'plus', 'small')}<p class="view-note">Viewer: repository content. Triager: issue updates and links. Developer: PR collaboration and workflow runs. Maintainer: merges, cancellation and security alerts, subject to App permissions.</p><h3>Attribute-based policies</h3>${field('ABAC policies (JSON array)', `<textarea name="policies" class="gh-json" rows="9" spellcheck="false">${esc(JSON.stringify(iam.policies || [], null, 2))}</textarea>`, 'Each rule has id, name, effect (allow/deny), actions, repoId (0 for all), optional userId, and ANDed conditions. Operators: eq, neq, in, exists, not_exists. Missing attributes match only not_exists.')}${field('Trusted user attributes (JSON object)', `<textarea name="attributes" class="gh-json" rows="5" spellcheck="false">${esc(JSON.stringify(iam.attributes || {}, null, 2))}</textarea>`, 'Keys are local user IDs. Example: {"USER_ID":{"team":"platform"}}. Reserved identity/role attributes cannot be overwritten.')}<details class="details-block"><summary>Example: forbid production merges unless teams match</summary><pre class="gh-code">${esc(JSON.stringify([{ id: 'production-merge-boundary', name: 'Restrict production merges', effect: 'deny', actions: ['pulls.merge'], repoId: 0, conditions: [{ left: 'resource.environment', op: 'eq', value: 'production' }, { left: 'subject.team', op: 'neq', right: 'resource.team' }] }], null, 2))}</pre><p class="view-note">Use default-deny plus explicit attribute-based allow rules to require attributes to exist; neq does not match missing attributes.</p></details>`, async (f) => { await command('github.permissions.save', { data: { version: iam.version, grants, policies: JSON.parse(value(f, 'policies')), attributes: JSON.parse(value(f, 'attributes')) } }); toast('GitHub permissions saved.'); await done(); }, { wide: true });
    const render = () => { $('[data-gh-grants]', d.el).innerHTML = grants.map((g, i) => `<div class="gh-grant"><span><strong>${esc(ctx.boot.users.find(u => u.id === g.userId)?.name || g.userId)}</strong><small>${esc(g.repoId ? s.repositories.find(r => r.id === g.repoId)?.fullName || String(g.repoId) : 'Every repository')} · ${esc(g.role)}</small></span><button type="button" class="btn small ghost" data-remove-grant="${i}">Remove</button></div>`).join('') || '<p class="view-note">No role grants. Only workspace administrators currently have implicit repository access.</p>'; };
    render();
    d.el.addEventListener('click', e => { const t = (e.target as Element).closest<HTMLElement>('button'); if (!t)
        return; const f = $<HTMLFormElement>('form', d.el); if (t.dataset.action === 'gh-add-grant') {
        const g = { userId: value(f, 'grantUser'), repoId: Number(value(f, 'grantRepo')), role: value(f, 'grantRole') };
        if (!g.userId)
            return;
        grants = grants.filter(x => x.userId !== g.userId || x.repoId !== g.repoId);
        grants.push(g);
        render();
        f.dispatchEvent(new Event('input', { bubbles: true }));
    } if (t.dataset.removeGrant !== undefined) {
        grants.splice(Number(t.dataset.removeGrant), 1);
        render();
        f.dispatchEvent(new Event('input', { bubbles: true }));
    } });
}
