import { guildMode } from './guild.js';
import { command } from './api.js';
import { esc, errorMessage } from './ui.js';
import { can, type UIContext } from './types.js';
import type { SharedView } from './shared-work-types.js';

/** Base-scoped knowledge workspace. All bodies are loaded through authorized commands. */
export async function mountSharedProject(ctx: UIContext, root: HTMLElement, signal: AbortSignal): Promise<void> {
    const baseId = ctx.baseId || ctx.boot.bases[0]?.id;
    if (!baseId) { root.innerHTML = '<div class="empty-state"><h2>Select a project</h2><p>Create a base to collect shared knowledge.</p></div>'; return; }
    const writable = can(ctx, 'documents.write', baseId);
    root.innerHTML = `<section class="shared-project"><header><span class="shared-eyebrow">Project workspace</span><h2>Knowledge &amp; collaboration</h2><p>Keep deliverables, decisions and conversations together.</p></header><p role="status" data-status>Loading project…</p><div data-body></div></section>`;
    const status = root.querySelector<HTMLElement>('[data-status]')!;
    const body = root.querySelector<HTMLElement>('[data-body]')!;
    const api = <T = SharedView>(op: string, data: unknown) => command<T>(op, data, signal);
    const list = async (prefix: string, extra = {}) => (await api<{items: SharedView[]}>(prefix + '.list', {baseId, ...extra})).items || [];
    const field = (name: string, label: string, multiline = false) => `<label>${label}${multiline ? `<textarea name="${name}" rows="4" required></textarea>` : `<input name="${name}" required>`}</label>`;
    const form = (kind: string, title: string, fields: string, submit: string) => writable ? `<details><summary>${title}</summary><form data-form="${kind}">${fields}<button class="btn" type="submit">${submit}</button></form></details>` : '';
    let activePanel = 0;
    let assets: SharedView[] = [], conversations: SharedView[] = [];
    let proposal: SharedView | undefined;
        const templates: Record<string,string> = {planning:'Propose a prioritized task plan with dependencies, reasons and acceptance criteria. Return proposed changes for human review.', standup:'Write a standup summary: completed work, next actions, blockers and decisions needed. Cite sources and distinguish unknowns.', changelog:'Draft a changelog grouped into features, fixes and breaking changes. Cite evidence and flag unverified claims.', document:'Draft a clear project document from the supplied brief. Include sources and open questions. Do not apply changes.'};
    const runOutput = (run: SharedView): string => { try { const envelope = JSON.parse(run.content || '{}'); return typeof envelope.output === 'string' ? envelope.output : run.content || ''; } catch { return run.content || ''; } };
    const schema = ctx.boot.bases.find(b => b.id === baseId);
    const defaultKind = schema?.types.includes('task') ? 'task' : schema?.types[0] || '';
    const defaultStatus = schema?.statuses.find(s => s.id === 'todo')?.id || schema?.statuses[0]?.id || '';
    const protocol = `Return only JSON {"summary":"reviewable explanation","operations":[{"op":"records.save","input":{"baseId":"${baseId}","version":0,"title":"Task title","description":"Acceptance criteria","kind":"${defaultKind}","status":"${defaultStatus}","priority":"normal","assignees":[],"fields":{},"estimate":0}},{"op":"documents.save","input":{"baseId":"${baseId}","version":0,"title":"Document title","body":"Draft text"}}]}. Only propose relevant, role-permitted operations for review. Priorities: urgent,high,normal,low,none. Types: ${schema?.types.join(', ')}. Base status IDs: ${schema?.statuses.map(s => s.id).join(', ')}. New objects use version 0 without id. Assign only authorized resource IDs. Edits require exact id/version and all writable fields. Human approval required. If unsure, return operations:[] with questions in summary.`;
    let activeConversation = '';
    const contextItems = new Map<string,{prefix:string; item:SharedView}>();
    let pendingAsk: {request: Record<string, unknown>; conversation: string} | undefined;
    async function load() {
        [assets, conversations] = await Promise.all([list('assets'), list('conversations')]);
        const scheduledProposals = await list('planning');
        const skills = await list('skills');
        const roles = await list('roles'), connections = await list('agentConnections');
        const choices = (name: string, label: string, items: {id:string; title:string}[]) => `<label>${label}<select name="${name}" required>${items.map(i => `<option value="${esc(i.id)}">${esc(i.title)}</option>`).join('')}</select></label>`;
        const skillExecution = choices('roleId','Role',roles.map(r => ({id:r.id,title:String(r.payload.name)}))) + choices('connectionId','Provider',connections.filter(c => c.payload.enabled).map(c => ({id:c.id,title:`${c.payload.name} · ${c.payload.endpoint} · retention ${c.payload.retentionPolicy || 'unknown'}`}))) + choices('recordId','Task',ctx.records.filter(r => r.baseId === baseId).map(r => ({id:r.id,title:r.title || 'Untitled task'})));
        if (signal.aborted) return;
        body.innerHTML = `<section><h3>Assets &amp; deliverables</h3><p>${guildMode?'Text documents only. Open Results on the project to connect external storage for media and builds.':'Immutable revisions · 5 MiB per revision · archive preserves history'}</p>${form('asset','Add an asset',field('title','Title') + field('content','Document',true) + (guildMode?'':'<label>Or upload a file<input type="file" name="file"></label>'), 'Save asset')}<div>${assets.map(a => `<article><button class="btn" data-asset="${esc(a.id)}">${esc(a.payload.title || 'Untitled asset')}</button><small>Version ${a.version}</small>${a.recordId ? `<button class="btn" data-record="${esc(a.recordId)}">Open linked work</button>` : ''}</article>`).join('') || '<p>No assets yet. Add a document to begin a review.</p>'}</div><div data-detail></div></section><section><h3>Conversations</h3><p>Messages preserve context. Proposed changes require a separate review.</p>${form('conversation','Start a conversation',field('title','Title'),'Create conversation')}${conversations.map(c => `<button class="btn" data-conversation="${esc(c.id)}">${esc(c.payload.title || 'Conversation')}</button>`).join('') || '<p>No conversations yet.</p>'}<div data-chat></div></section><section><h3>Plan changes</h3><h4>Scheduled proposals</h4>${scheduledProposals.map(p => `<button class="btn" data-proposal="${esc(p.id)}">Review proposal ${esc(p.createdAt || p.id)}</button>`).join('') || '<p>No proposals awaiting review.</p>'}<p>Preview a complete operation list before applying it atomically.</p>${form('guidedPlan','Adjust a task schedule','<label>Task<select name="recordId">' + ctx.records.filter(r => r.baseId === baseId).map(r => `<option value="${esc(r.id)}">${esc(r.title)}</option>`).join('') + '</select></label>' + field('revision','Current schedule revision') + '<label>Start<input type="date" name="start" required></label><label>Due<input type="date" name="due" required></label>','Preview schedule change')}${form('plan','Advanced operation preview',field('revision','Current schedule revision') + field('operations','Operations (JSON array)',true),'Preview changes')}<div data-plan></div></section><section><h3>Reusable skills</h3>${skills.map(s => `<article><h4>${esc(s.payload.name)}</h4><p>${esc(s.payload.enabled ? 'Enabled' : 'Disabled')} · ${esc(s.payload.schedule?.frequency || 'Manual')} · ${esc(s.payload.schedule?.timezone || 'UTC')}</p>${writable ? `<button class="btn" data-toggle-skill="${esc(s.id)}">${s.payload.enabled ? 'Disable' : 'Enable'}</button><button class="btn" data-edit-skill="${esc(s.id)}">Edit instructions</button>` : ''}</article>`).join('') || '<p>No skills configured.</p>'}${form('skill','Create a skill',field('name','Name') + skillExecution + '<label>Template<select name="template"><option value="planning">Planning</option><option value="standup">Standup</option><option value="changelog">Changelog</option><option value="document">Document draft</option></select></label>' + field('content','Additional instructions',true) + '<label>Schedule<input name="schedule" placeholder="daily or weekly (optional)"></label><label>Timezone<input name="timezone" value="UTC" required></label><label><input type="checkbox" name="enabled">Enable schedule</label><label><input type="checkbox" name="execute">Opt in to provider execution on each occurrence</label><p>Scheduled execution sends instructions and role context to the selected provider. Results remain pending human review. Leave unchecked for local proposals only.</p><fieldset><legend>Local proposal action</legend><p>For proposal-only skills, choose schedule dates for the selected task. Each occurrence proposes this change for review.</p><label>Proposed start<input type="date" name="proposalStart"></label><label>Proposed due<input type="date" name="proposalDue"></label></fieldset><label>First occurrence (RFC3339)<input name="nextAt" placeholder="2026-12-16T09:00:00Z"></label>', 'Save skill')}<div data-skill-editor></div></section>`;
        const panels = Array.from(body.children).filter((el): el is HTMLElement => el instanceof HTMLElement && el.tagName === 'SECTION');
        const navigation = document.createElement('nav');
        navigation.className = 'project-navigation';
        navigation.setAttribute('aria-label', 'Project sections');
        const labels = ['Documents', 'Chat', 'Plans', 'Skills'];
        panels.forEach((panel, index) => {
            panel.id = `project-panel-${index}`;
            const button = document.createElement('button');
            button.className = 'btn';
            button.textContent = labels[index] || panel.querySelector('h3')?.textContent || 'Section';
            button.setAttribute('aria-controls', panel.id);
            const activate = () => {
                activePanel = index;
                panels.forEach((item, i) => { item.hidden = i !== index; });
                navigation.querySelectorAll('button').forEach((item, i) => item.setAttribute('aria-current', i === index ? 'page' : 'false'));
            };
            button.addEventListener('click', activate);
            navigation.append(button);
        });
        body.prepend(navigation);
        (navigation.children[Math.min(activePanel, panels.length - 1)] as HTMLButtonElement | undefined)?.click();
        status.textContent = 'Project is up to date.';
    }
    root.addEventListener('click', async event => {
        const target = (event.target as Element).closest<HTMLElement>('button');
        if (!target) return;
        try {
            if (target.dataset.apply && proposal) { await api('planning.apply',{id:proposal.id,version:proposal.version,revision:proposal.payload.revision}); proposal = undefined; await ctx.refresh(); await load(); }
            if (target.dataset.proposal) { proposal = await api('planning.get',{id:target.dataset.proposal}); body.querySelector('[data-plan]')!.innerHTML = `<h4>Review scheduled proposal</h4><pre style="white-space:pre-wrap">${esc(JSON.stringify(proposal!.payload,null,2))}</pre>${writable ? '<button class="btn" data-apply="true">Apply reviewed proposal</button>' : ''}`; }
            if (target.dataset.toggleSkill) { const skill = await api('skills.get',{id:target.dataset.toggleSkill}); if (!skill.payload.enabled && !skill.payload.execution?.enabled && !skill.payload.operations?.length) throw new Error('Add an actionable local proposal before enabling this skill. Create a skill with task schedule dates or opt in to provider execution.'); await api('skills.save',{id:skill.id,baseId,version:skill.version,payload:{...skill.payload,enabled:!skill.payload.enabled},content:skill.content || ''}); await load(); }
            if (target.dataset.editSkill) { const skill = await api('skills.get',{id:target.dataset.editSkill}); body.querySelector('[data-skill-editor]')!.innerHTML = form('editSkill','Edit ' + esc(skill.payload.name),`<input type="hidden" name="id" value="${esc(skill.id)}"><input type="hidden" name="version" value="${skill.version}"><label>Instructions<textarea name="content" rows="8" required>${esc(skill.content)}</textarea></label>`,'Save instruction revision'); }
            if (target.dataset.record) await ctx.openRecord(target.dataset.record);
            if (target.dataset.asset) {
                const asset = assets.find(a => a.id === target.dataset.asset)!;
                const revisions = await list('assets', {kind:'assetRevision', parentId:asset.id, archived:true});
                body.querySelector('[data-detail]')!.innerHTML = `<h4>${esc(asset.payload.title)} · revision history</h4>${revisions.map(r => `<button class="btn" data-revision="${esc(r.id)}">${esc(r.createdAt || r.id)} · ${esc(r.payload.mimeType)}</button>`).join('') || '<p>No revisions.</p>'}${form('revision','Save new revision',`<input type="hidden" name="asset" value="${esc(asset.id)}">` + field('content','New content',true),'Save revision')}<div data-revision-detail></div>${writable ? `<button class="btn" data-archive="${esc(asset.id)}">Archive asset</button>` : ''}`;
            }
            if (target.dataset.revision) {
                const revision = await api('assets.get',{id:target.dataset.revision});
                const entries = [...await list('assets',{kind:'comment',parentId:revision.id}), ...await list('assets',{kind:'review',parentId:revision.id})];
                const history = await Promise.all(entries.map(e => api('assets.get',{id:e.id})));
                body.querySelector('[data-revision-detail]')!.innerHTML = `<h5>Revision ${esc(revision.id)}</h5><a class="btn" href="/api/v1/assets/download?id=${encodeURIComponent(revision.id)}">Download revision</a><h5>Comments &amp; reviews</h5>${history.map(e => `<article><strong>${esc(e.kind === 'review' ? e.payload.decision : 'Comment')}</strong><small>${esc(e.createdAt)}</small><p style="white-space:pre-wrap">${esc(e.content)}</p><p>${esc((e.payload.mentions || []).join(', '))}</p></article>`).join('') || '<p>No comments or decisions on this revision.</p>'}<pre style="white-space:pre-wrap;overflow-wrap:anywhere">${esc(revision.content)}</pre>${form('comment','Comment on this revision',`<input type="hidden" name="revision" value="${esc(revision.id)}">` + field('content','Comment',true) + '<label>Mention member IDs (comma separated)<input name="mentions"></label>','Add comment')}${form('review','Review this exact revision',`<input type="hidden" name="revision" value="${esc(revision.id)}"><label>Decision<select name="decision"><option value="approve">Approve</option><option value="changes_requested">Request changes</option></select></label>` + field('content','Review notes',true),'Submit review')}`;
            }
            if (target.dataset.archive) { const a = assets.find(a => a.id === target.dataset.archive)!; await api('assets.archive',{id:a.id,version:a.version}); await load(); }
            if (target.dataset.conversation) {
                const id = target.dataset.conversation; activeConversation = id;
                const messages = await list('conversations',{kind:'message',parentId:id});
                const roles = await list('roles'), connections = await list('agentConnections');
                const brands = await list('brands');
                contextItems.clear();
                for (const m of messages) contextItems.set(m.id,{prefix:'conversations',item:m});
                for (const b of brands) contextItems.set(b.id,{prefix:'brands',item:b});
                for (const a of assets) contextItems.set(a.id,{prefix:'assets',item:a});
                const contextChoices = `<fieldset><legend>Include context (optional, up to 8 items)</legend>${messages.map((m,i) => `<label><input type="checkbox" name="context" value="${esc(m.id)}">Earlier message ${i+1} · ${esc(m.createdAt || m.id)}</label>`).join('')}${brands.map(b => `<label><input type="checkbox" name="context" value="${esc(b.id)}">Brand: ${esc(b.payload.name)}</label>`).join('')}${assets.map(a => `<label><input type="checkbox" name="context" value="${esc(a.id)}">Asset: ${esc(a.payload.title)} (current revision)</label>`).join('')}<p>Selected bodies are shown before dispatch. Maximum combined context: 32 KiB.</p></fieldset>`;
                body.querySelector('[data-chat]')!.innerHTML = `<h4>Conversation</h4>${messages.map(m => `<article><p style="white-space:pre-wrap">${esc(m.content || 'Open message to read')}</p><button class="btn" data-message="${esc(m.id)}">Read message</button><pre>${esc(JSON.stringify(m.payload.citations || []))}</pre>${(m.payload.citations || []).filter((c: {kind:string}) => (c.kind === 'run' || c.kind === 'sharedItem')).map((c: {id:string}) => `<button class="btn" data-run-evidence="${esc(c.id)}">Open durable run response</button>`).join('')}</article>`).join('')}${form('message','Add a message',`<input type="hidden" name="conversation" value="${esc(id)}">` + field('content','Message',true),'Save message')}${form('ask','Ask agent',`<input type="hidden" name="conversation" value="${esc(id)}"><label>Role<select name="roleId" required>${roles.map(r => `<option value="${esc(r.id)}">${esc(r.payload.name)}</option>`).join('')}</select></label><label>Provider<select name="connectionId" required>${connections.filter(c => c.payload.enabled).map(c => `<option value="${esc(c.id)}">${esc(c.payload.name)} · ${esc(c.payload.endpoint)} · retention: ${esc(c.payload.retentionPolicy || 'unknown')}</option>`).join('')}</select></label><label>Task<select name="recordId" required>${ctx.records.filter(r => r.baseId === baseId).map(r => `<option value="${esc(r.id)}">${esc(r.title)}</option>`).join('')}</select></label>` + '<label>Help with<select name="template"><option value="planning">Task proposal</option><option value="document">Document draft</option><option value="standup">Standup</option><option value="changelog">Changelog</option></select></label>' + field('content','Question and context to send',true) + contextChoices + '<p>This question, selected context and role context are sent. Earlier messages are included only when selected. Content leaves Dayguild for the selected provider; provider copies cannot be retracted.</p>','Preview agent context')}<div data-ask-preview></div><div data-agent-response></div>`;
            }
            if (target.dataset.startAsk && pendingAsk) {
                const ask = pendingAsk; pendingAsk = undefined; target.setAttribute('disabled','');
                const run = await api('agentRuns.start',ask.request);
                body.querySelector('[data-agent-response]')!.innerHTML = `<p>Run ${esc(run.id)} · ${esc(run.payload.state)}</p><button class="btn" data-run-evidence="${esc(run.id)}">Refresh response and evidence</button><div data-run-output></div>`;
                try { await api('conversations.message',{baseId,parentId:ask.conversation,version:0,payload:{citations:[{baseId,kind:'sharedItem',id:run.id,version:run.version}],operations:[]},content:`Agent run ${run.id} requested for task ${String(ask.request.recordId)}. Question: ${String(ask.request.input)}`}); }
                catch (e) { status.textContent = `Run ${run.id} was created, but its conversation reference could not be saved: ${errorMessage(e)}. Open the run evidence above; do not resubmit the run.`; }
            }
            if (target.dataset.runEvidence) {
                const run = await api('agentRuns.get',{id:target.dataset.runEvidence});
                if (!body.querySelector('[data-run-output]')) body.querySelector('[data-agent-response]')!.innerHTML = '<div data-run-output></div>';
                body.querySelector('[data-run-output]')!.innerHTML = `<p>${esc(run.payload.state)} · Evidence ${esc(run.id)}</p><pre style="white-space:pre-wrap">${esc(runOutput(run))}</pre><p>Output requires human review before changes can be applied.</p>${writable && run.payload.state === 'awaiting_review' ? `<button class="btn" data-save-response="${esc(run.id)}">Save response in conversation</button><button class="btn" data-draft-response="${esc(run.id)}">Review as document draft</button><button class="btn" data-task-response="${esc(run.id)}">Review as task draft</button>` : ''}`;
            }
            if (target.dataset.taskResponse) { const run = await api('agentRuns.get',{id:target.dataset.taskResponse}); body.querySelector('[data-run-output]')!.insertAdjacentHTML('beforeend',form('taskDraft','Review and create task',field('title','Task title') + `<label>Description and acceptance criteria<textarea name="content" rows="10" required>${esc(runOutput(run))}</textarea></label><label>Type<select name="kind">${(schema?.types || []).map(k => `<option value="${esc(k)}">${esc(k)}</option>`).join('')}</select></label><label>Status<select name="status">${(schema?.statuses || []).map(s => `<option value="${esc(s.id)}">${esc(s.name)}</option>`).join('')}</select></label><label>Priority<select name="priority"><option value="normal">Normal</option><option value="high">High</option><option value="urgent">Urgent</option><option value="low">Low</option><option value="none">None</option></select></label><label>Assignee resource IDs (comma separated)<input name="assignees"></label>`,'Create reviewed task')); }
            if (target.dataset.draftResponse) { const run = await api('agentRuns.get',{id:target.dataset.draftResponse}); body.querySelector('[data-run-output]')!.insertAdjacentHTML('beforeend',form('documentDraft','Review and save document',field('title','Document title') + `<label>Reviewed document<textarea name="content" rows="12" required>${esc(runOutput(run))}</textarea></label>`,'Save reviewed document revision')); }
            if (target.dataset.saveResponse && activeConversation) {
                const run = await api('agentRuns.get',{id:target.dataset.saveResponse});
                await api('conversations.message',{baseId,parentId:activeConversation,version:0,payload:{citations:[{baseId,kind:'sharedItem',id:run.id,version:run.version}],operations:[]},content:runOutput(run) || 'No response content.'});
                target.setAttribute('disabled',''); status.textContent = 'Response saved with run evidence reference.';
            }
            if (target.dataset.message) { const m = await api('conversations.get',{id:target.dataset.message}); target.parentElement!.querySelector('p')!.textContent = m.content || ''; }
        } catch (e) { status.textContent = errorMessage(e); status.setAttribute('role','alert'); }
    }, {signal});
    root.addEventListener('submit', async event => {
        const f = event.target as HTMLFormElement; if (!f.dataset.form) return; event.preventDefault();
        const data = new FormData(f), value = (key: string) => String(data.get(key) || '');
        const submit = f.querySelector<HTMLButtonElement>('button[type=submit]')!; submit.disabled = true;
        try {
            const kind = f.dataset.form; let content = value('content');
            if (kind === 'documentDraft') { await api('documents.save',{baseId,version:0,title:value('title'),body:content}); delete f.dataset.dirty; await load(); return; }
            if (kind === 'taskDraft') { await api('records.save',{baseId,version:0,title:value('title'),description:content,kind:value('kind'),status:value('status'),priority:value('priority'),fields:{},assignees:value('assignees').split(',').map(x => x.trim()).filter(Boolean),estimate:0}); delete f.dataset.dirty; await ctx.refresh(); await load(); return; }
            if (kind === 'editSkill') { const old = await api('skills.get',{id:value('id')}); await api('skills.save',{id:old.id,baseId,version:Number(value('version')),payload:old.payload,content}); await load(); return; }
            if (kind === 'ask') {
                const selected = data.getAll('context').map(String);
                if (selected.length > 8) throw new Error('Choose at most 8 context items.');
                const sources = []; const excerpts: string[] = [];
                for (const id of selected) {
                    const choice = contextItems.get(id); if (!choice) throw new Error('Context changed; reopen the conversation.');
                    let item = await api(choice.prefix + '.get',{id});
                    if (item.kind === 'asset' && item.payload.currentRevisionId) item = await api('assets.get',{id:item.payload.currentRevisionId});
                    const text = item.content || JSON.stringify(item.payload);
                    excerpts.push(`[Source ${item.id} version ${item.version} · ${item.kind}]\n${text}`);
                    sources.push({baseId:item.baseId,kind:'sharedItem',id:item.id,version:item.version,digest:String(item.payload.digest || '')});
                }
                const contextText = excerpts.join('\n\n');
                if (new TextEncoder().encode(contextText).length > 32768) throw new Error('Selected context exceeds 32 KiB. Select fewer or smaller items.');
                const request = {baseId,recordId:value('recordId'),roleId:value('roleId'),connectionId:value('connectionId'),sources,input:protocol + '\n' + (templates[value('template')] || '') + '\n\n' + content + (contextText?'\n\nSelected context:\n'+contextText:''),deadlineSeconds:120};
                const preview = await api<unknown>('agentRuns.preview',request);
                pendingAsk = {request,conversation:value('conversation')};
                body.querySelector('[data-ask-preview]')!.innerHTML = `<h4>Review context sent to provider</h4><pre style="white-space:pre-wrap">${esc(contextText || 'No earlier messages or project sources selected.')}</pre><pre style="white-space:pre-wrap">${esc(JSON.stringify(preview,null,2))}</pre><button class="btn" data-start-ask="true">Confirm and start agent run</button>`; return;
            }
            let skillOperations: unknown[] = [];
            if (kind === 'skill' && data.get('execute') !== 'on') {
                const record = ctx.records.find(r => r.id === value('recordId'));
                if (!record || !value('proposalStart') || !value('proposalDue')) throw new Error('Proposal-only skills require a task and proposed start and due dates.');
                if (value('proposalDue') < value('proposalStart')) throw new Error('Proposed due date must follow the start date.');
                skillOperations = [{op:'records.schedule',input:{id:record.id,version:record.version,start:value('proposalStart'),due:value('proposalDue')}}];
            }
            if (kind === 'skill' && data.get('enabled') === 'on') {
                if (!['daily','weekly'].includes(value('schedule')) || !Number.isFinite(Date.parse(value('nextAt')))) throw new Error('Enabled skills require a daily or weekly schedule and a valid first occurrence.');
                new Intl.DateTimeFormat('en', {timeZone:value('timezone')});
            }
            if (kind === 'plan' || kind === 'guidedPlan') {
                const record = ctx.records.find(r => r.id === value('recordId'));
                const operations: unknown = kind === 'guidedPlan' ? [{op:'records.schedule',input:{id:record!.id,version:record!.version,start:value('start'),due:value('due')}}] : JSON.parse(value('operations'));
                if (!Array.isArray(operations)) throw new Error('Operations must be a JSON array.');
                const revision = Number(value('revision'));
                if (!Number.isSafeInteger(revision) || revision < 0) throw new Error('Enter a valid schedule revision.');
                proposal = await api('planning.preview',{baseId,revision,operations});
                body.querySelector('[data-plan]')!.innerHTML = `<h4>Review proposed changes</h4><pre style="white-space:pre-wrap">${esc(JSON.stringify(proposal!.payload,null,2))}</pre><button class="btn" data-apply="true">Apply reviewed plan</button>`;
                status.textContent = 'Preview ready. Review all changes before applying.'; return;
            }
            if (kind === 'asset') {
                const file = data.get('file');
                if (!guildMode && file instanceof File && file.size) { if (file.size > 5 * 1024 * 1024) throw new Error('The revision exceeds 5 MiB.'); content = await new Promise<string>((resolve,reject) => { const reader = new FileReader(); reader.onload = () => resolve(String(reader.result)); reader.onerror = reject; reader.readAsDataURL(file); }); }
                const a = await api('assets.save',{baseId,version:0,payload:{title:value('title'),kind:'document'}});
                await api('assets.revise',{baseId,parentId:a.id,version:a.version,payload:{mimeType:'text/plain'},content});
            } else if (kind === 'revision') { const a = assets.find(a => a.id === value('asset'))!; await api('assets.revise',{baseId,parentId:a.id,version:a.version,payload:{mimeType:'text/plain'},content}); }
            else if (kind === 'comment' || kind === 'review') await api('assets.' + kind,{baseId,parentId:value('revision'),version:0,payload:kind === 'comment' ? {mentions:value('mentions').split(',').map(x => x.trim()).filter(Boolean)} : {decision:value('decision'),revisionId:value('revision')},content});
            else if (kind === 'conversation') await api('conversations.save',{baseId,version:0,payload:{title:value('title')}});
            else if (kind === 'message') await api('conversations.message',{baseId,parentId:value('conversation'),version:0,payload:{citations:[],operations:[]},content});
            else if (kind === 'skill') await api('skills.save',{baseId,version:0,payload:{name:value('name'),roleId:value('roleId'),sources:[],operations:skillOperations,execution:{enabled:data.get('execute') === 'on',roleId:value('roleId'),connectionId:value('connectionId'),recordId:value('recordId')},schedule:value('schedule') ? {frequency:value('schedule'),timezone:value('timezone'),nextAt:value('nextAt')} : undefined,enabled:data.get('enabled') === 'on'},content:protocol + '\n' + (templates[value('template')] || '') + '\n\n' + content});
            delete f.dataset.dirty;
            await load();
        } catch(e) { status.textContent = errorMessage(e) + ' Your draft is preserved. Refresh current state before retrying a conflict or interrupted request.'; status.setAttribute('role','alert'); }
        finally { submit.disabled = false; }
    }, {signal});
    try { await load(); } catch(e) { status.textContent = errorMessage(e); status.setAttribute('role','alert'); }
}
