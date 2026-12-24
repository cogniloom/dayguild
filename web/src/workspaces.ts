import { login, request, session } from './api.js';
import type { UIContext } from './types.js';
import { $, button, confirmDialog, errorMessage, esc, field, formDialog, icon, input, toast, value } from './ui.js';

interface Workspace { id: string; name: string; origin: string; accountName: string; email: string; role: string; current: boolean }
interface Directory { linkedSignIn: boolean; current: string; identityId: string; workspaces: Workspace[]; provisioning: { enabled: boolean; domain?: string; scheme?: string; port?: number; maxTenants?: number } }
interface Redirect { redirect: string }
const api = <T>(op = '', data?: unknown) => request<T>('/api/workspaces' + op, data === undefined ? 'GET' : 'POST', data);

// Force a new document even for the final same-origin return. No old tenant's
// loaded records, dialogs or event stream can survive an account switch.
function follow(reply: Redirect): void {
    const url = new URL(reply.redirect);
    const localHost = url.hostname === 'localhost' || url.hostname.endsWith('.localhost') || /^127\.\d{1,3}\.\d{1,3}\.\d{1,3}$/.test(url.hostname) || url.hostname === '[::1]';
    if (url.username || url.password || url.pathname !== '/' || url.search || (!url.hash.startsWith('#workspace/') && url.hash !== '#workspaces') || (url.protocol !== 'https:' && !(url.protocol === 'http:' && localHost))) throw new Error('Invalid workspace destination.');
    const local = url.origin === location.origin;
    location.replace(url.href);
    if (local) location.reload();
}
export async function mountWorkspaces(ctx: UIContext, root: HTMLElement, signal: AbortSignal): Promise<void> {
    if (!ctx.boot.workspacesEnabled) {
        root.innerHTML = '<div class="empty-state"><h2>Your workspace</h2><p>To connect multiple workspaces, configure an operator-owned tenant manifest. Your existing single-workspace installation is unchanged.</p></div>';
        return;
    }
    const data = await request<Directory>('/api/workspaces', 'GET', undefined, signal);
    if (signal.aborted) return;
    root.innerHTML = `<div class="page-intro"><div><h2>Workspaces, connected.</h2><p>One verified identity. Independent permissions in every workspace.</p></div><div class="button-group">${button('Connect workspace', 'workspace-connect', 'link')}${data.provisioning.enabled ? button('Create workspace', 'workspace-create', 'plus', 'primary') : ''}</div></div>
    <div class="workspace-summary"><div>${icon('shield')}<strong>Separate by design</strong><span>Records, credentials and permissions stay inside each workspace.</span></div><div>${icon('lock')}<strong>Explicit account linking</strong><span>Matching emails never grant access. Prove both accounts before connecting.</span></div></div>
    ${data.linkedSignIn?'<div class="hint-box warning">This session uses a linked sign-in. Credential changes and account creation require a local password/MFA sign-in. Your project permissions are unchanged.</div>':''}
    <h3 class="section-title">Your workspaces <span class="muted">${data.workspaces.length}</span></h3>
    <div class="workspace-cards">${data.workspaces.map(w => `<article class="workspace-card ${w.current ? 'current' : ''}"><div class="workspace-card-top"><span class="workspace-logo">${esc(w.name.slice(0, 1).toUpperCase())}</span><span class="pill">${w.current ? 'Current workspace' : 'Identity verified'}</span></div><h3>${esc(w.name)}</h3><p class="workspace-origin">${esc(w.origin)}</p><dl><dt>Local account</dt><dd>${esc(w.accountName)}</dd><dt>Email</dt><dd>${esc(w.email)}</dd><dt>Workspace role</dt><dd>${esc(w.role)}</dd></dl><div class="button-group">${w.current ? '<span class="muted">You are working here</span>' : `<button type="button" class="btn primary" data-switch="${esc(w.id)}">${icon('arrow')}Switch workspace</button><button type="button" class="btn small" data-unlink="${esc(w.id)}">Disconnect</button>`}</div></article>`).join('')}</div>
    <div class="hint-box" style="margin-top:24px">${icon('info')}<span>Signing out of your original sign-in workspace also invalidates sessions opened through it. A password, MFA or membership change requires a new account-link proof. Disconnecting never deletes project data or the local account.</span></div>`;
    root.addEventListener('click', e => {
        const el = (e.target as Element).closest<HTMLButtonElement>('button'); if (!el) return;
        const run = async () => {
            if (el.dataset.switch) { el.disabled = true; try { follow(await api<Redirect>('/switch/start', { tenantId: el.dataset.switch })); } finally { el.disabled = false; } return; }
            if (el.dataset.unlink) {
                const w = data.workspaces.find(w => w.id === el.dataset.unlink)!;
                if (await confirmDialog('Disconnect ' + w.name + '?', 'Linked sign-in sessions will stop working. Local sign-in and all workspace data remain unchanged.')) { await api('/unlink', { tenantId: w.id }); await ctx.refresh(); }
                return;
            }
            if (el.dataset.action === 'workspace-connect') {
                formDialog('Connect an existing workspace', `<p>Use a workspace registered in this deployment. You will sign in there and confirm the two accounts before the link is created.</p>${field('Workspace origin', input('origin', '', 'url', 'required placeholder="https://team.example.com"'))}`, async f => follow(await api<Redirect>('/connect/start', { origin: value(f, 'origin').replace(/\/$/, '') })), { submit: 'Continue to workspace' });
            }
            if (el.dataset.action === 'workspace-create') {
                const requestId = crypto.randomUUID();
                formDialog('Create a workspace', `<div class="hint-box">${icon('layers')}<span>The new workspace starts empty, with its own database, encryption key and your administrator account. No projects, roles or credentials are copied.</span></div>${field('Workspace name', input('name', '', 'text', 'required maxlength="120" placeholder="Customer delivery"'))}${field('Workspace ID', input('id', '', 'text', 'required pattern="[a-z](([a-z0-9]|-){0,46}[a-z0-9])?" maxlength="48" placeholder="delivery"'), `Address: ID.${esc(data.provisioning.domain)}${data.provisioning.port ? ':' + data.provisioning.port : ''}. DNS and TLS must already serve this namespace.`)}${field('New local password', input('password', '', 'password', 'required minlength="16" maxlength="1024" autocomplete="new-password"'))}${field('Confirm local password', input('confirm', '', 'password', 'required minlength="16" maxlength="1024" autocomplete="new-password"'))}<p class="muted">Your new account is explicitly linked to your current identity. The new password is a local sign-in fallback; MFA remains configured separately per workspace.</p>`, async f => {
                    const password = String(new FormData(f).get('password') || '');
                    if (password !== String(new FormData(f).get('confirm') || '')) throw new Error('The passwords do not match.');
                    await api('/provision', { id: value(f, 'id'), name: value(f, 'name'), password, requestId }); f.reset(); await ctx.refresh(); toast('Workspace created and linked.');
                }, { submit: 'Create workspace' });
            }
        };
        void run().catch(e => toast(errorMessage(e), 'error'));
    }, { signal });
}

// Capability fragments are removed immediately. They are never put in query
// strings, localStorage, analytics, screenshots or referrer headers.
export function workspaceEntry(root: HTMLElement, hash: string): boolean {
    if (!hash.startsWith('#workspace/')) return false;
    const match = /^#workspace\/(connect-approve|connect-finish|switch-begin|switch-authorize|switch-finish)\/(wf_[a-f0-9]{64})$/.exec(hash);
    history.replaceState(null, '', location.pathname);
    root.innerHTML = `<main class="workspace-bridge"><span class="brand-mark">${icon('layers')}</span><h1>Connect your workspaces</h1><p data-message>Checking your workspace connection…</p><div data-body></div><p class="form-error" role="alert" hidden></p><a class="btn" href="/#workspaces">Cancel and return to workspace</a></main>`;
    const body = $<HTMLElement>('[data-body]', root), error = $<HTMLElement>('.form-error', root);
    const message = (s: string) => { $('[data-message]', root).textContent = s; };
    const failed = (e: unknown) => { error.textContent = errorMessage(e); error.hidden = false; message('The connection was not completed. Your existing workspace data is unchanged.'); };
    if (!match) { failed(new Error('This workspace connection link is invalid.')); return true; }
    const [, step, flow] = match;
    const approve = async () => {
        const details = await api<{ source: Workspace; target: Workspace }>('/connect/info', { flow });
        message('Confirm that both accounts belong to you. No permissions are copied.');
        body.innerHTML = `<div class="workspace-link-pair">${[details.source, details.target].map(w => `<section><strong>${esc(w.name)}</strong><span>${esc(w.accountName)}</span><span>${esc(w.email)}</span><small>${esc(w.origin)}</small></section>`).join('')}</div><p>Only connect accounts you personally control. The connection finishes when you return to the browser session that started it.</p><button class="btn primary" data-approve type="button">Connect these accounts</button>`;
        $('[data-approve]', body).addEventListener('click', () => { void api<Redirect>('/connect/approve', { flow }).then(follow).catch(failed); });
    };
    void (async () => {
        if (step === 'switch-begin' || step === 'switch-finish') { follow(await api<Redirect>('/switch/' + step.slice(7), { flow })); return; }
        if (step === 'connect-approve') {
            // Always collect a fresh local sign-in through the regular rate-limited
            // login endpoint; no existing password crosses into the source origin.
            message('Sign in to ' + location.host + ' to prove this local account.');
            body.innerHTML = `<form>${field('Email address', input('email', '', 'email', 'required autocomplete="username"'))}${field('Password', input('password', '', 'password', 'required maxlength="1024" autocomplete="current-password"'))}${field('Authenticator or recovery code', input('code', '', 'text', 'maxlength="80" autocomplete="one-time-code"'), 'Required only when MFA is enabled.')}<button class="btn primary" type="submit">Sign in and review connection</button></form>`;
            const f = $<HTMLFormElement>('form', body);
            f.addEventListener('submit', e => { e.preventDefault(); const b = $<HTMLButtonElement>('button', f); if (b.disabled) return; b.disabled = true; error.hidden = true; void (async () => { await login(value(f, 'email'), String(new FormData(f).get('password') || ''), value(f, 'code')); f.reset(); await approve(); })().catch(failed).finally(() => { b.disabled = false; }); });
            return;
        }
        await session();
        follow(await api<Redirect>(step === 'connect-finish' ? '/connect/finish' : '/switch/authorize', { flow }));
    })().catch(failed);
    return true;
}
