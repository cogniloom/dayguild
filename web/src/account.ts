import { command } from './api.js';
import type { UIContext } from './types.js';
import { $, esc, icon, button, field, input, value, formDialog, dialog, confirmDialog, toast, errorMessage, copy, dateLabel } from './ui.js';
type SecurityStatus = {
    mfaEnabled: boolean;
    recoveryRemaining: number;
    encryptionReady: boolean;
    tenantId: string;
};
type Session = {
    id: string;
    createdAt: string;
    expiresAt: string;
    userAgent: string;
    current: boolean;
};
const safe = (fn: () => Promise<void>) => void fn().catch(e => toast(errorMessage(e), 'error'));
const password = () => field('Current password', input('password', '', 'password', 'required autocomplete="current-password" maxlength="1024"'));
const code = (required = false) => field('Authenticator or recovery code', input('code', '', 'text', `${required ? 'required' : ''} autocomplete="one-time-code" maxlength="80"`));
const reauthenticate = () => window.dispatchEvent(new CustomEvent('session-expired'));
export async function mountAccount(ctx: UIContext, root: HTMLElement, signal: AbortSignal): Promise<void> {
    const [status, sessions] = await Promise.all([command<SecurityStatus>('security.status', {}, signal), command<Session[]>('security.sessions', {}, signal)]);
    if (signal.aborted)
        return;
    root.innerHTML = `<div class="account-layout"><div><div class="access-banner"><div class="access-banner-icon">${icon('lock')}</div><div><h2>Your account, protected.</h2><p>${esc(ctx.boot.user.email)} · ${esc(ctx.boot.workspaceName || 'Your workspace')}</p></div></div><section class="settings-box account-card"><div class="access-section-head"><div><h2>Two-factor authentication</h2><p>${status.mfaEnabled ? 'Your password and a one-time code are required to sign in.' : 'Add an authenticator so a password alone cannot sign in.'}</p></div><span class="access-effect ${status.mfaEnabled ? 'allowed' : 'denied'}">${icon(status.mfaEnabled ? 'checkCircle' : 'lock')}${status.mfaEnabled ? 'Enabled' : 'Not enabled'}</span></div>${status.mfaEnabled ? `<p><strong>${status.recoveryRemaining}</strong> recovery codes remaining. Each code can be used once.</p>${button('Disable authenticator', 'account-disable', 'lock')}` : status.encryptionReady ? button('Set up authenticator', 'account-enable', 'shield', 'primary') : '<p class="form-error">MFA encryption is not configured. Ask the operator to restore the tenant credential key.</p>'}</section><section class="settings-box account-card"><div class="access-section-head"><div><h2>Password</h2><p>Use at least 16 characters. Changing your password revokes all sessions and API tokens.</p></div>${button('Change password', 'account-password', 'edit')}</div></section><section class="settings-box account-card"><div class="access-section-head"><div><h2>Active sessions</h2><p>Sessions survive application restarts and expire after 24 hours.</p></div><span class="tag">${sessions.length} active</span></div>${sessions.map(s => `<div class="settings-row"><div><strong>${s.current ? 'This session' : 'Browser session'}</strong><small class="account-agent">${esc(s.userAgent || 'Unknown client')}</small><small>Signed in ${esc(dateLabel(s.createdAt, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }))} · Expires ${esc(dateLabel(s.expiresAt, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }))}</small></div>${button(s.current ? 'Sign out' : 'Revoke', 'account-revoke', 'logout', 'small', `data-id="${s.id}"`)}</div>`).join('')}</section></div><aside class="account-notes"><h3>${icon('shield')}Local security</h3><p>Authenticator secrets are encrypted with this tenant's key. Recovery codes are stored as hashes.</p><h3>Changing your credentials</h3><p>Enabling or disabling MFA and changing your password signs out every session and revokes existing API tokens.</p><h3>Keep a recovery route</h3><p>Save recovery codes offline or in your password manager. They are shown only when MFA is enabled.</p><h3>Tenant boundary</h3><p>Accounts are local to this workspace. Another tenant's cookie or API token cannot authenticate here.</p></aside></div>`;
    root.addEventListener('click', e => {
        const t = (e.target as Element).closest<HTMLElement>('button');
        if (!t)
            return;
        if (t.dataset.action === 'account-password')
            formDialog('Change password', `${password()}${field('New password', input('newPassword', '', 'password', 'required minlength="16" maxlength="1024" autocomplete="new-password"'))}${status.mfaEnabled ? code(true) : ''}<p>All sessions and API tokens will be revoked.</p>`, async (f) => { await command('security.password', { password: String(new FormData(f).get('password') || ''), newPassword: String(new FormData(f).get('newPassword') || ''), code: value(f, 'code') }); toast('Password changed. Sign in with your new credentials.'); reauthenticate(); });
        if (t.dataset.action === 'account-disable')
            formDialog('Disable authenticator', `${password()}${code(true)}<p>Your password will become the only sign-in factor. All sessions and API tokens will be revoked.</p>`, async (f) => { await command('security.mfa.disable', { password: String(new FormData(f).get('password') || ''), code: value(f, 'code') }); toast('Authenticator disabled. Sign in again.'); reauthenticate(); });
        if (t.dataset.action === 'account-enable')
            formDialog('Set up an authenticator', `${password()}<p>Re-enter your password to start enrollment. No account changes take effect until the authenticator code is verified.</p>`, async (f) => { const setup = await command<{
                secret: string;
                uri: string;
            }>('security.mfa.begin', { password: String(new FormData(f).get('password') || '') }); enroll(setup); }, { submit: 'Continue' });
        if (t.dataset.action === 'account-revoke')
            safe(async () => { if (!await confirmDialog('Revoke this session?', 'That browser will lose access immediately.', 'Revoke session'))
                return; await command('security.sessions.revoke', { id: t.dataset.id }); if (t.dataset.id === sessions.find(s => s.current)?.id) {
                reauthenticate();
                return;
            } await ctx.refresh(); });
    }, { signal });
    function enroll(setup: {
        secret: string;
        uri: string;
    }): void {
        const d = formDialog('Verify your authenticator', `<p>Add a time-based account in your authenticator using this setup key. Keep the key private.</p><code class="token-output">${esc(setup.secret)}</code><div class="button-group">${button('Copy setup key', 'account-copy-key', 'copy', 'small')}${button('Copy authenticator URI', 'account-copy-uri', 'copy', 'small')}</div>${code(true)}<p class="muted">Setup expires after 10 minutes. Enter the current 6-digit code from your authenticator.</p>`, async (f) => { const result = await command<{
            recoveryCodes: string[];
        }>('security.mfa.confirm', { code: value(f, 'code') }); const recovery = dialog('Save your recovery codes', `<p>MFA is enabled. Each code below works once. This is the only time the original codes are displayed.</p><pre class="account-recovery">${esc(result.recoveryCodes.join('\n'))}</pre><div class="hint-box">${icon('lock')}<span>All sessions and API tokens were revoked. Save the codes, then sign in with your next authenticator code or a recovery code.</span></div>`, { footer: `${button('Copy recovery codes', 'account-copy-recovery', 'copy')}${button('Saved · sign in', 'account-done', 'arrow', 'primary')}` }); $('[data-action=account-copy-recovery]', recovery.el).addEventListener('click', () => safe(() => copy(result.recoveryCodes.join('\n')))); $('[data-action=account-done]', recovery.el).addEventListener('click', () => { recovery.close(); reauthenticate(); }); }, { submit: 'Enable MFA' });
        $('[data-action=account-copy-key]', d.el).addEventListener('click', () => safe(() => copy(setup.secret)));
        $('[data-action=account-copy-uri]', d.el).addEventListener('click', () => safe(() => copy(setup.uri)));
    }
}
