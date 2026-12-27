import { command } from './api.js';
import type { UIContext, Meta } from './types.js';
import { $, esc, icon, button, field, input, option, value, formDialog, confirmDialog, toast, errorMessage, initials } from './ui.js';
import { guild } from './guild.js';
import { userEditor } from './pages.js';
type Role = {
    id: string;
    name: string;
    actions: string[];
};
type Group = {
    id: string;
    name: string;
    users: string[];
};
type Grant = {
    id: string;
    userId: string;
    groupId: string;
    roleId: string;
    baseId: string;
    recordId: string;
};
type Condition = {
    left: string;
    op: string;
    right: string;
    value: string;
    values: string[];
};
type Rule = {
    id: string;
    name: string;
    effect: string;
    actions: string[];
    userId: string;
    groupId: string;
    baseId: string;
    recordId: string;
    conditions: Condition[];
};
type FieldRule = Rule & { kind: string; field: string };
type Policy = Meta & {
    fieldRules: FieldRule[];
    legacyRoles: boolean;
    roles: Role[];
    groups: Group[];
    grants: Grant[];
    rules: Rule[];
    subjectAttributes: Record<string, Record<string, string>>;
    baseAttributes: Record<string, Record<string, string>>;
};
let tab = 'members';
const safe = (fn: () => Promise<void>) => void fn().catch(e => toast(errorMessage(e), 'error'));
const id = () => crypto.randomUUID();
const label = (s: string) => s.replaceAll('.', ' · ').replaceAll('_', ' ');
const checks = (name: string, choices: [
    string,
    string
][], selected: string[]) => `<div class="access-checks">${choices.map(([v, l]) => `<label><input type="checkbox" name="${esc(name)}" value="${esc(v)}" ${selected.includes(v) ? 'checked' : ''}><span>${esc(l)}</span></label>`).join('')}</div>`;
const listValues = (f: HTMLFormElement, name: string) => new FormData(f).getAll(name).map(String);
export async function mountAccess(ctx: UIContext, root: HTMLElement, signal: AbortSignal): Promise<void> {
    if (ctx.boot.user.role !== 'admin') {
        root.innerHTML = `<div class="hint-box">${icon('lock')}<p>Only tenant administrators can manage access policies. Open Account security to manage your own credentials.</p></div>`;
        return;
    }
    const response = await command<{
        policy: Policy;
        actions: string[];
    }>('iam.get', {}, signal);
    if (signal.aborted)
        return;
    const policy = response.policy;
    policy.roles ??= [];
    policy.groups ??= [];
    policy.grants ??= [];
    policy.rules ??= [];
    policy.fieldRules ??= [];
    policy.subjectAttributes ??= {};
    policy.baseAttributes ??= {};
    const users = ctx.boot.users;
    const userName = (key: string) => users.find(u => u.id === key)?.name || key;
    const groupName = (key: string) => policy.groups.find(g => g.id === key)?.name || key;
    const baseName = (key: string) => key ? ctx.boot.bases.find(b => b.id === key)?.name || key : 'Entire tenant';
    const subjectName = (x: {
        userId: string;
        groupId: string;
    }) => x.userId ? userName(x.userId) : x.groupId ? groupName(x.groupId) : 'All members';
    const baseSelect = (selected: string) => `<select name="baseId">${option('', 'Entire tenant', selected)}${ctx.boot.bases.map(b => option(b.id, b.name, selected)).join('')}</select>`;
    const subjectSelect = (u: string, g: string, all = false) => `<select name="subject">${all ? option('', 'All members', u ? 'user:' + u : g ? 'group:' + g : '') : ''}<optgroup label="Users">${users.map(x => option('user:' + x.id, x.name, u ? 'user:' + u : g ? 'group:' + g : '')).join('')}</optgroup><optgroup label="Groups">${policy.groups.map(x => option('group:' + x.id, x.name, g ? 'group:' + g : u ? 'user:' + u : '')).join('')}</optgroup></select>`;
    const subject = (f: HTMLFormElement) => { const x = value(f, 'subject').split(':'); return { userId: x[0] === 'user' ? x[1] : '', groupId: x[0] === 'group' ? x[1] : '' }; };
    const editActions = (selected: string[]) => `<fieldset class="access-permissions"><legend>Allowed operations</legend>${checks('actions', response.actions.map(a => [a, label(a)]), selected)}</fieldset>`;
    const persist = async (next: Policy) => { await command('iam.save', next); await ctx.refresh(true); toast('Access policy saved. New requests use it immediately.'); };
    const rowButton = (name: string, kind: string, key: string, ico = 'edit') => button(name, 'access-' + kind, ico, 'small', `data-id="${esc(key)}"`);
    const noRows = (cols: number, text: string) => `<tr><td colspan="${cols}" class="access-empty">${esc(text)}</td></tr>`;
    const table = (heads: string[], rows: string) => `<div class="access-table-scroll"><table class="access-table"><thead><tr>${heads.map(h => `<th scope="col">${esc(h)}</th>`).join('')}</tr></thead><tbody>${rows}</tbody></table></div>`;
    const addMember = guild
        ? '<a class="btn primary" href="#guild">Invite guest</a>'
        : button('Add member', 'access-user', 'plus', 'primary');
    const members = table(['Member', 'Account role', 'Trusted attributes', 'Actions'], users.map(u => `<tr><td><div class="access-person"><span class="comment-avatar">${esc(initials(u.name))}</span><div><strong>${esc(u.name)}</strong><small>${esc(u.email)}</small></div></div></td><td><span class="tag">${esc(u.role)}</span>${u.disabled ? '<span class="access-deny">Disabled</span>' : ''}</td><td>${Object.entries(policy.subjectAttributes[u.id] || {}).map(([k, v]) => `<span class="tag">${esc(k)}: ${esc(v)}</span>`).join(' ') || '<span class="muted">Not assigned</span>'}</td><td><div class="button-group">${guild ? '' : rowButton('Manage', 'user', u.id)}${rowButton('Attributes', 'subject-attributes', u.id, 'settings')}</div></td></tr>`).join(''));
    const groups = table(['Group', 'Members', 'Actions'], policy.groups.map(g => `<tr><td><strong>${esc(g.name)}</strong></td><td>${esc(g.users.map(userName).join(', ') || 'No members')}</td><td>${rowButton('Edit', 'group', g.id)} ${rowButton('Remove', 'remove-group', g.id, 'trash')}</td></tr>`).join('') || noRows(3, 'Groups let you grant project access to a team at once.'));
    const grants = table(['Subject', 'Role', 'Scope', 'Actions'], policy.grants.map(g => `<tr><td>${icon(g.groupId ? 'users' : 'circle')} ${esc(subjectName(g))}</td><td>${esc(policy.roles.find(r => r.id === g.roleId)?.name || g.roleId)}</td><td><strong>${esc(baseName(g.baseId))}</strong><small>${g.recordId ? 'Only record ' + esc(g.recordId) : 'Includes nested bases'}</small></td><td>${rowButton('Edit', 'grant', g.id)} ${rowButton('Revoke', 'remove-grant', g.id, 'trash')}</td></tr>`).join('') || noRows(4, 'No explicit grants. New members have no work access until you add one.'));
    const roles = `<div class="access-roles">${policy.roles.map(r => `<article><div class="access-role-title">${icon('shield')}<h3>${esc(r.name)}</h3>${rowButton('Edit', 'role', r.id)}</div><p>${r.actions.length} operations</p><div class="access-action-tags">${r.actions.map(a => `<span class="tag">${esc(label(a))}</span>`).join('')}</div>${rowButton('Remove role', 'remove-role', r.id, 'trash')}</article>`).join('')}</div>`;
    const rules = policy.rules.map(r => `<article class="access-rule"><span class="access-effect ${r.effect === 'deny' ? 'denied' : 'allowed'}">${icon(r.effect === 'deny' ? 'lock' : 'checkCircle')}${esc(r.effect)}</span><div><h3>${esc(r.name)}</h3><p>${esc(subjectName(r))} · ${esc(baseName(r.baseId))}</p><div class="access-action-tags">${r.actions.map(a => `<span class="tag">${esc(label(a))}</span>`).join('')}</div><p class="access-rule-condition">${r.conditions.length ? r.conditions.map(c => `${esc(c.left)} <strong>${esc(c.op)}</strong> ${esc(c.right || c.values?.join(', ') || c.value)}`).join(' <span>AND</span> ') : 'Always matches in this scope'}</p></div><div class="button-group">${rowButton('Edit', 'rule', r.id)}${rowButton('Remove', 'remove-rule', r.id, 'trash')}</div></article>`).join('') || '<div class="access-empty">No attribute policies. Add a deny rule to restrict even an existing role grant.</div>';
    const bases = table(['Base', 'Kind', 'Trusted attributes', ''], ctx.boot.bases.map(b => `<tr><td><strong>${esc(b.name)}</strong></td><td>${esc(b.kind)}</td><td>${Object.entries(policy.baseAttributes[b.id] || {}).map(([k, v]) => `<span class="tag">${esc(k)}: ${esc(v)}</span>`).join(' ') || '<span class="muted">Not assigned</span>'}</td><td>${rowButton('Edit attributes', 'base-attributes', b.id)}</td></tr>`).join('') || noRows(4, 'Create a base to assign its attributes.'));
    const fieldRules = table(['Field / scope','Subject','Permission','Actions'],policy.fieldRules.map(r=>`<tr><td><strong>${esc(r.name)}</strong><small>${esc(r.kind)} · ${esc(r.field)} · ${esc(baseName(r.baseId))}${r.recordId ? ' · '+esc(r.recordId) : ''}</small></td><td>${esc(subjectName(r))}</td><td><span class="access-effect ${r.effect==='deny'?'denied':'allowed'}">${esc(r.effect)} · ${esc(r.actions.join(' / '))}</span>${r.conditions.length ? '<small>Conditional on trusted attributes</small>' : ''}</td><td>${rowButton('Edit','field',r.id)} ${rowButton('Remove','remove-field',r.id,'trash')}</td></tr>`).join('') || noRows(4,'No field restrictions. Existing record permissions apply.'));
    const content = tab === 'members' ? `<div class="access-section-head"><div><h2>People in this tenant</h2><p>Accounts and project access are separate. Members start without implicit grants.</p></div>${addMember}</div>${members}<div class="access-section-head"><h2>Groups</h2>${button('Create group', 'access-group', 'plus')}</div>${groups}` :
        tab === 'roles' ? `<div class="access-section-head"><div><h2>Explicit access grants</h2><p>Grant one role to a user or group, at tenant, base, or record scope.</p></div>${button('Add grant', 'access-grant', 'plus', 'primary')}</div>${grants}<div class="access-section-head"><h2>Custom roles</h2>${button('Create role', 'access-role', 'plus')}</div>${roles}` :
            tab === 'fields' ? `<div class="access-section-head"><div><h2>Field permissions</h2><p>Share the work without sharing every value. Hidden inputs also hide dependent formulas, rollups and totals.</p></div>${button('Add field rule','access-field','plus','primary')}</div><div class="hint-box">${icon('shield')}<span>A deny overrides all grants. An allow rule creates an allowlist for that field and action in its scope; other users are excluded. Reading a field never grants permission to edit its record.</span></div>${fieldRules}<div class="access-section-head"><h2>What stays protected</h2></div><div class="access-roles"><article><h3>Hidden values stay hidden</h3><p>API, MCP, searches, filters and exports enforce the same policy. Calculated dependants return an explicit unavailable value, not a false zero.</p></article><article><h3>Edits preserve private data</h3><p>Saving permitted fields preserves hidden values. Blind writes and bulk edits cannot guess or overwrite them.</p></article><article><h3>Financial inputs</h3><p>Restrict resource rates and base budgets separately. Cost totals are unavailable when their rate inputs are restricted.</p></article></div>` :
            tab === 'rules' ? `<div class="access-section-head"><div><h2>Attribute policies</h2><p>All conditions must match. An explicit deny wins over every allow and role.</p></div>${button('Add policy', 'access-rule', 'plus', 'primary')}</div><div class="access-rule-list">${rules}</div><div class="access-section-head"><h2>Base attributes</h2></div>${bases}` :
                `<div class="access-simulator"><div><h2>Check an effective permission</h2><p>This uses the server's actual policy evaluator. It performs no business operation.</p><form data-access-simulator>${field('Member', `<select name="userId">${users.filter(u => !u.disabled).map(u => option(u.id, u.name)).join('')}</select>`)}${field('Operation', `<select name="action">${response.actions.map(a => option(a, label(a), 'records.write')).join('')}</select>`)}${field('Base', baseSelect(''))}${field('Record ID · optional', input('recordId', '', 'text', 'maxlength="100"'))}<details><summary>Check a field permission instead</summary>${field('Data kind',`<select name="kind">${option('record','Work item')}${option('resource','Resource')}${option('base','Base')}</select>`)}${field('Field ID · leave blank for the operation above',input('field','','text','maxlength="100" placeholder="fields.confidential"'))}${field('Field operation',`<select name="fieldAction">${option('read','Read')}${option('write','Write')}</select>`)}</details><button class="btn primary" type="submit">${icon('shield')}Check permission</button></form></div><section class="access-decision" data-access-decision aria-live="polite">${icon('shield')}<h3>Choose a member and operation</h3><p>The result explains which grants and policies matched.</p></section></div>`;
    root.innerHTML = `<div class="access-workspace"><div class="access-banner"><div class="access-banner-icon">${icon('shield')}</div><div><h2>Local identity. Explicit access.</h2><p>${esc(ctx.boot.workspaceName || 'Your workspace')} · <code>${esc(ctx.boot.tenantId || 'default')}</code> · Policy revision ${policy.version}</p></div><a class="btn" href="#account">${icon('lock')}My account security</a></div><div class="access-stats">${[[users.filter(u => !u.disabled).length, 'Active members'], [policy.groups.length, 'Groups'], [policy.grants.length, 'Scoped grants'], [policy.rules.filter(r => r.effect === 'deny').length + policy.fieldRules.filter(r => r.effect === 'deny').length, 'Deny policies']].map(([n, l]) => `<div><strong>${n}</strong><span>${l}</span></div>`).join('')}</div><div class="access-mode ${policy.legacyRoles ? 'legacy' : ''}">${icon(policy.legacyRoles ? 'alert' : 'checkCircle')}<div><strong>${policy.legacyRoles ? 'Legacy workspace roles enabled' : 'Explicit-grant mode'}</strong><p>${policy.legacyRoles ? 'Editors and viewers retain their original workspace access. Members still require grants.' : 'Only administrators and explicitly granted identities can access tenant work. Attribute denies always apply.'}</p></div>${button(policy.legacyRoles ? 'Disable legacy access' : 'Enable legacy access', 'access-legacy', '', 'small')}</div><nav class="access-tabs" aria-label="Access control sections">${[['members', 'Members & groups'], ['roles', 'Roles & grants'], ['rules', 'Attribute policies'], ['fields', 'Field permissions'], ['simulate', 'Access simulator']].map(([key, name]) => `<button class="${key === tab ? 'active' : ''}" data-access-tab="${key}" ${key === tab ? 'aria-current="page"' : ''}>${name}</button>`).join('')}</nav>${content}<div class="hint-box access-boundary">${icon('lock')}<span>Base and record scopes are enforced in the API and MCP, before queries and totals. Field rules protect values and their calculated dependants. Tenant administrators can recover policy access; delegated administration is separate.</span></div></div>`;
    function editField(existing?: FieldRule): void {
        const r: FieldRule = structuredClone(existing || {id:id(),name:'',kind:'record',field:'',effect:'deny',actions:['read'],userId:'',groupId:'',baseId:'',recordId:'',conditions:[]});
        const catalogue = [...new Set(['title','description','kind','status','priority','assignees','estimate','start','notBefore','due','deadline','progress','tags','rollupEstimate','actualHours','cost','forecastCost','completion','blocked','overdue', ...ctx.boot.bases.flatMap(b=>b.fields.map(f=>'fields.'+f.id))])];
        const d = formDialog(existing ? 'Edit field permission' : 'Add field permission',`${field('Rule name',input('name',r.name,'text','required maxlength="120"'))}<div class="form-grid">${field('Data kind',`<select name="kind">${option('record','Work item',r.kind)}${option('resource','Resource hourly rate',r.kind)}${option('base','Base budget',r.kind)}</select>`)}${field('Field',`<select name="field" required><option value="">Choose a field</option>${catalogue.map(f=>option(f,f,r.field)).join('')}</select>`)}${field('Effect',`<select name="effect">${option('deny','Deny',r.effect)}${option('allow','Allowlist',r.effect)}</select>`)}${field('Subject',subjectSelect(r.userId,r.groupId,true))}${field('Base scope',baseSelect(r.baseId))}${field('Record or resource ID · optional',input('recordId',r.recordId,'text','maxlength="100"'))}</div><fieldset class="access-permissions"><legend>Operations</legend>${checks('actions',[['read','Read the value'],['write','Change the value']],r.actions)}</fieldset><p class="muted">Denying read also denies write. Structural IDs, hierarchy and revision metadata remain visible. Free-text content entered elsewhere is not automatically redacted.</p><details ${r.conditions.length?'open':''}><summary>Trusted-attribute conditions · optional</summary><p>All conditions must match. Only administrators control these attributes.</p><div data-field-conditions></div>${button('Add condition','field-condition-add','plus','small')}</details>`,async f=>{
            captureFieldConditions();
            Object.assign(r,subject(f),{name:value(f,'name'),kind:value(f,'kind'),field:value(f,'field'),effect:value(f,'effect'),actions:listValues(f,'actions'),baseId:value(f,'kind')==='resource'?'':value(f,'baseId'),recordId:value(f,'kind')==='base'?'':value(f,'recordId')});
            const next=structuredClone(policy);next.fieldRules=[...next.fieldRules.filter(x=>x.id!==r.id),r];await persist(next);
        },{wide:true});
        const captureFieldConditions=()=>{r.conditions=Array.from(d.el.querySelectorAll<HTMLElement>('[data-field-condition]')).map(row=>({left:$<HTMLInputElement>('[name=left]',row).value.trim(),op:$<HTMLSelectElement>('[name=op]',row).value,right:$<HTMLSelectElement>('[name=compare]',row).value==='attribute'?$<HTMLInputElement>('[name=rightValue]',row).value.trim():'',value:$<HTMLSelectElement>('[name=compare]',row).value==='value'?$<HTMLInputElement>('[name=rightValue]',row).value:'',values:$<HTMLInputElement>('[name=rightValue]',row).value.split(',').map(x=>x.trim()).filter(Boolean)}));};
        const drawFieldConditions=()=>{$('[data-field-conditions]',d.el).innerHTML=r.conditions.map((c,i)=>`<div class="access-condition" data-field-condition>${field('Attribute',input('left',c.left,'text','required maxlength="100" placeholder="subject.team"'))}${field('Comparison',`<select name="op">${[['eq','Equals'],['neq','Does not equal'],['in','Is in list'],['exists','Exists'],['not_exists','Does not exist']].map(([key,label])=>option(key,label,c.op)).join('')}</select>`)}${field('Compare with',`<select name="compare">${option('value','Value / list',c.right?'attribute':'value')}${option('attribute','Attribute',c.right?'attribute':'value')}</select>`)}${field('Value / attribute',input('rightValue',c.right||c.value||c.values.join(', '),'text','maxlength="500"'))}<button type="button" class="icon-btn" data-remove-field-condition="${i}" aria-label="Remove condition">${icon('trash')}</button></div>`).join('');};
        drawFieldConditions();
        d.el.addEventListener('click',e=>{const el=(e.target as Element).closest<HTMLElement>('button');if(el?.dataset.action==='field-condition-add'){captureFieldConditions();r.conditions.push({left:'subject.team',op:'eq',right:'',value:'',values:[]});drawFieldConditions();}if(el?.dataset.removeFieldCondition!==undefined){captureFieldConditions();r.conditions.splice(Number(el.dataset.removeFieldCondition),1);drawFieldConditions();}});
        const sync=()=>{
            const kind=$<HTMLSelectElement>('[name=kind]',d.el).value;
            const select=$<HTMLSelectElement>('[name=field]',d.el);const current=select.value;
            select.innerHTML=(kind==='record'?'<option value="">Choose a field</option>':'')+(kind==='record'?catalogue:[kind==='resource'?'rate':'budget']).map(f=>option(f,f,existing?.kind===kind?existing.field:current)).join('');
            $<HTMLSelectElement>('[name=baseId]',d.el).disabled=kind==='resource';
            $<HTMLInputElement>('[name=recordId]',d.el).disabled=kind==='base';
        };
        $<HTMLSelectElement>('[name=kind]',d.el).addEventListener('change',sync);sync();
    }
    function editRole(existing?: Role): void {
        const r = structuredClone(existing || { id: id(), name: '', actions: [] });
        formDialog(existing ? 'Edit role' : 'Create role', `${field('Role name', input('name', r.name, 'text', 'required maxlength="120"'))}${editActions(r.actions)}`, async (f) => { r.name = value(f, 'name'); r.actions = listValues(f, 'actions'); const next = structuredClone(policy); next.roles = [...next.roles.filter(x => x.id !== r.id), r]; await persist(next); }, { wide: true });
    }
    function editGroup(existing?: Group): void {
        const g = structuredClone(existing || { id: id(), name: '', users: [] });
        formDialog(existing ? 'Edit group' : 'Create group', `${field('Group name', input('name', g.name, 'text', 'required maxlength="120"'))}<fieldset class="access-permissions"><legend>Members</legend>${checks('members', users.map(u => [u.id, u.name]), g.users)}</fieldset>`, async (f) => { g.name = value(f, 'name'); g.users = listValues(f, 'members'); const next = structuredClone(policy); next.groups = [...next.groups.filter(x => x.id !== g.id), g]; await persist(next); });
    }
    function editGrant(existing?: Grant): void {
        const g = structuredClone(existing || { id: id(), userId: users.find(u => u.role === 'member')?.id || users[0]?.id || '', groupId: '', roleId: policy.roles[0]?.id || '', baseId: '', recordId: '' });
        formDialog(existing ? 'Edit access grant' : 'Add access grant', `${field('User or group', subjectSelect(g.userId, g.groupId))}${field('Role', `<select name="roleId" required>${policy.roles.map(r => option(r.id, r.name, g.roleId)).join('')}</select>`)}${field('Scope', baseSelect(g.baseId))}${field('Record ID · optional', input('recordId', g.recordId, 'text', 'maxlength="100"'), 'For record-only access, also grant base-read access so its schema can be opened.')}<div class="hint-box">${icon('shield')}<span>Base grants include nested bases. An explicit deny can still block access.</span></div>`, async (f) => { Object.assign(g, subject(f), { roleId: value(f, 'roleId'), baseId: value(f, 'baseId'), recordId: value(f, 'recordId') }); const next = structuredClone(policy); next.grants = [...next.grants.filter(x => x.id !== g.id), g]; await persist(next); });
    }
    function editAttributes(kind: 'subject' | 'base', key: string): void {
        const original = kind === 'subject' ? policy.subjectAttributes[key] : policy.baseAttributes[key];
        let rows = Object.entries(original || {});
        if (!rows.length)
            rows = [['team', '']];
        const d = formDialog('Trusted attributes · ' + (kind === 'subject' ? userName(key) : baseName(key)), `<p>Only tenant administrators can set these policy inputs. Do not put passwords or tokens in attributes.</p><div data-attribute-rows></div>${button('Add attribute', 'attribute-add', 'plus', 'small')}`, async (f) => { const attrs: Record<string, string> = {}; for (const row of f.querySelectorAll<HTMLElement>('[data-attribute-row]')) {
            const k = $<HTMLInputElement>('[name=key]', row).value.trim(), v = $<HTMLInputElement>('[name=attributeValue]', row).value;
            if (!k)
                continue;
            if (Object.hasOwn(attrs, k))
                throw new Error('Attribute keys must be unique.');
            attrs[k] = v;
        } const next = structuredClone(policy); (kind === 'subject' ? next.subjectAttributes : next.baseAttributes)[key] = attrs; await persist(next); });
        const draw = () => { $('[data-attribute-rows]', d.el).innerHTML = rows.map(([k, v], i) => `<div class="access-attribute-row" data-attribute-row>${field('Key', input('key', k, 'text', 'maxlength="100" placeholder="team"'))}${field('Value', input('attributeValue', v, 'text', 'maxlength="500" placeholder="Engineering"'))}<button type="button" class="icon-btn" data-remove-attribute="${i}" aria-label="Remove attribute">${icon('trash')}</button></div>`).join(''); };
        const capture = () => { rows = Array.from(d.el.querySelectorAll<HTMLElement>('[data-attribute-row]')).map(r => [$<HTMLInputElement>('[name=key]', r).value, $<HTMLInputElement>('[name=attributeValue]', r).value]); };
        draw();
        d.el.addEventListener('click', e => { const t = (e.target as Element).closest<HTMLElement>('button'); if (t?.dataset.action === 'attribute-add') {
            capture();
            rows.push(['', '']);
            draw();
        } if (t?.dataset.removeAttribute !== undefined) {
            capture();
            rows.splice(Number(t.dataset.removeAttribute), 1);
            draw();
        } });
    }
    function editRule(existing?: Rule): void {
        const r = structuredClone(existing || { id: id(), name: '', effect: 'deny', actions: ['records.read', 'records.write'], userId: '', groupId: '', baseId: '', recordId: '', conditions: [{ left: 'subject.team', op: 'neq', right: 'resource.team', value: '', values: [] }] });
        const d = formDialog(existing ? 'Edit attribute policy' : 'Add attribute policy', `${field('Policy name', input('name', r.name, 'text', 'required maxlength="120"'))}<div class="form-grid">${field('Effect', `<select name="effect">${option('deny', 'Deny access', r.effect)}${option('allow', 'Allow access', r.effect)}</select>`)}${field('Subject', subjectSelect(r.userId, r.groupId, true))}${field('Base scope', baseSelect(r.baseId))}${field('Record ID · optional', input('recordId', r.recordId, 'text', 'maxlength="100"'))}</div>${editActions(r.actions)}<h3>All conditions must match</h3><div data-policy-conditions></div>${button('Add condition', 'condition-add', 'plus', 'small')}<p class="muted">Missing attributes do not match comparisons, including “not equal”. Use “does not exist” in a separate deny rule to require an attribute.</p>`, async (f) => { capture(); Object.assign(r, subject(f), { name: value(f, 'name'), effect: value(f, 'effect'), baseId: value(f, 'baseId'), recordId: value(f, 'recordId'), actions: listValues(f, 'actions') }); const next = structuredClone(policy); next.rules = [...next.rules.filter(x => x.id !== r.id), r]; await persist(next); }, { wide: true });
        const capture = () => { r.conditions = Array.from(d.el.querySelectorAll<HTMLElement>('[data-condition]')).map(row => ({ left: $<HTMLInputElement>('[name=left]', row).value.trim(), op: $<HTMLSelectElement>('[name=op]', row).value, right: $<HTMLSelectElement>('[name=compare]', row).value === 'attribute' ? $<HTMLInputElement>('[name=rightValue]', row).value.trim() : '', value: $<HTMLSelectElement>('[name=compare]', row).value === 'value' ? $<HTMLInputElement>('[name=rightValue]', row).value : '', values: $<HTMLInputElement>('[name=rightValue]', row).value.split(',').map(x => x.trim()).filter(Boolean) })); };
        const draw = () => { $('[data-policy-conditions]', d.el).innerHTML = r.conditions.map((c, i) => `<div class="access-condition" data-condition>${field('Attribute', input('left', c.left, 'text', 'required placeholder="subject.team"'))}${field('Comparison', `<select name="op">${[['eq', 'Equals'], ['neq', 'Does not equal'], ['in', 'Is in list'], ['exists', 'Exists'], ['not_exists', 'Does not exist']].map(([k, v]) => option(k, v, c.op)).join('')}</select>`)}${field('Compare with', `<select name="compare">${option('attribute', 'Another attribute', c.right ? 'attribute' : 'value')}${option('value', 'Literal value / list', c.right ? 'attribute' : 'value')}</select>`)}${field('Value / attribute', input('rightValue', c.right || c.value || c.values.join(', '), 'text', 'maxlength="500"'))}<button type="button" class="icon-btn" data-remove-condition="${i}" aria-label="Remove condition">${icon('trash')}</button></div>`).join(''); };
        draw();
        d.el.addEventListener('click', e => { const t = (e.target as Element).closest<HTMLElement>('button'); if (t?.dataset.action === 'condition-add') {
            capture();
            r.conditions.push({ left: 'subject.team', op: 'eq', right: 'resource.team', value: '', values: [] });
            draw();
        } if (t?.dataset.removeCondition !== undefined) {
            capture();
            r.conditions.splice(Number(t.dataset.removeCondition), 1);
            draw();
        } });
    }
    root.addEventListener('click', e => {
        const t = (e.target as Element).closest<HTMLElement>('button');
        if (!t)
            return;
        if (t.dataset.accessTab) {
            tab = t.dataset.accessTab;
            safe(() => ctx.refresh());
            return;
        }
        const action = t.dataset.action, key = t.dataset.id || '';
        if (action === 'access-user')
            userEditor(ctx, users.find(x => x.id === key));
        if (action === 'access-role')
            editRole(policy.roles.find(x => x.id === key));
        if (action === 'access-group')
            editGroup(policy.groups.find(x => x.id === key));
        if (action === 'access-grant')
            editGrant(policy.grants.find(x => x.id === key));
        if (action === 'access-field') editField(policy.fieldRules.find(x=>x.id===key));
        if (action === 'access-rule')
            editRule(policy.rules.find(x => x.id === key));
        if (action === 'access-subject-attributes')
            editAttributes('subject', key);
        if (action === 'access-base-attributes')
            editAttributes('base', key);
        if (action === 'access-legacy')
            safe(async () => { if (!await confirmDialog('Change legacy role access?', policy.legacyRoles ? 'Existing editors and viewers will require explicit grants. Tenant administrators retain policy recovery access.' : 'Editors and viewers will regain tenant-wide legacy permissions, except where explicitly denied.', 'Apply change'))
                return; await persist({ ...structuredClone(policy), legacyRoles: !policy.legacyRoles }); });
        if (action?.startsWith('access-remove-'))
            safe(async () => { if (!await confirmDialog('Remove this access configuration?', 'Dependent grants must be removed before deleting a group or role. The server rejects inconsistent changes.', 'Remove'))
                return; const next = structuredClone(policy); const kind = action.replace('access-remove-', ''); if (kind === 'field') next.fieldRules=next.fieldRules.filter(x=>x.id!==key); if (kind === 'grant')
                next.grants = next.grants.filter(x => x.id !== key); if (kind === 'group')
                next.groups = next.groups.filter(x => x.id !== key); if (kind === 'role')
                next.roles = next.roles.filter(x => x.id !== key); if (kind === 'rule')
                next.rules = next.rules.filter(x => x.id !== key); await persist(next); });
    }, { signal });
    const simulator = root.querySelector<HTMLFormElement>('[data-access-simulator]');
    simulator?.addEventListener('submit', e => { e.preventDefault(); safe(async () => { const submit = $<HTMLButtonElement>('[type=submit]', simulator); submit.disabled = true; try {
        const result = await command<{
            allowed: boolean;
            reason: string;
            matched: string[];
        }>('iam.check', { userId: value(simulator, 'userId'), action: value(simulator,'field') ? value(simulator,'fieldAction') : value(simulator, 'action'), field:value(simulator,'field'),kind:value(simulator,'kind'), baseId: value(simulator, 'baseId'), recordId: value(simulator, 'recordId') }, signal);
        if (signal.aborted)
            return;
        const panel = $('[data-access-decision]', root);
        panel.classList.toggle('denied', !result.allowed);
        panel.innerHTML = `${icon(result.allowed ? 'checkCircle' : 'lock')}<h3>${result.allowed ? 'Allowed' : 'Denied'}</h3><p>${esc(result.reason)}</p><div>${result.matched.map(x => `<code>${esc(x)}</code>`).join('') || '<small>No matching grant</small>'}</div>`;
    }
    finally {
        submit.disabled = false;
    } }); }, { signal });
}
