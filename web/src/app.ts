import { inboxName, teamInbox, attentionCount, attentionCall, markAssignments, updateAttention } from './attention.js';
import { activityPanel, mountWorkActivity, sessionLink } from './work-activity.js';
import { activityFeed, mountOverviewActivity } from './overview-activity.js';
import { productOptions, showImport } from './transfer-ui.js';
import { products } from './product-formats.js';
import { exportFor } from './transfers.js';
import { captureConnect, clearConnect, resumeConnect } from './guild-connect.js';
import { nativeReady, nativeSignOut } from './guild-native.js';
import { decisionCount, syncDecisionCount, updateDecisionBadges } from './decision-inbox.js';
import { mountDecisions } from './decisions.js';
import { guild, guildMode, guildPages, detectGuild, mountGuild, refreshProjectVisibility, ssoEntry, watchGuild } from './guild.js';
import { renderQueryProfile } from './query-profile.js';
import { workspaceEntry } from './workspaces.js';
import { identityEntry } from './identity-entry.js';
import { hiddenField } from './field-access.js';
import { ApiError, command, login, logout, request, session } from './api.js';
import type { Base, Boot, ComputedRecord, Detail, Query, QueryResult, SavedView, UIContext } from './types.js';
import { activeBase, canPauseProject, emptyMeta, isWriter, can, pauseChanged, projectPauseUpdate, recordCan } from './types.js';
import { $, button, confirmDialog, dialog, errorMessage, esc, field, formDialog, hours, icon, iconButton, initials, localDate, num, option, plainRecord, progress, toast, value, viewIcon } from './ui.js';
import { baselineEditor, configureBase, configureView, createBase, filterEditor, openRecordEditor, resourceEditor, scheduleEditor } from './editors.js';
import { columnNames, rawValue, renderView } from './views.js';
import { applyTheme, download, mountPage, pageTitles, readPreference, writePreference } from './pages.js';
// All records and configuration live on the server. Only appearance/navigation preferences
// are stored in the browser. Request cancellation and versions protect against stale updates.
let boot: Boot | undefined, ctx: UIContext, view: SavedView, base: Base | undefined, routeKey = '', pageName = '';
let queryResult: QueryResult | undefined, source: EventSource | undefined, controller: AbortController | undefined;
let search = '', offset = 0, pageSize = 100, month = '', sequence = 0, searchTimer = 0, liveTimer = 0, latestRevision = 0, reauthenticating = false;
let workspaceBridgeActive = false;
let viewDirty = false, refreshNeeded = false, initializing = false;
const selected = new Map<string, ComputedRecord>(), collapsed = new Set<string>();
const root = $<HTMLElement>('#app');
const virtualView = (type: SavedView['type'], name: string, baseId = ''): SavedView => ({ ...emptyMeta(), baseId, name, type, columns: ['key', 'title', 'status', 'priority', 'assignees', 'estimate', 'due', 'completion'], filters: [], groupBy: '', sortBy: 'position', sortDir: 'asc', density: 'comfortable', includeChildren: true, showArchived: false, locked: false });
const editing = () => !!document.querySelector('dialog[open]');
const unsafeDraft = () => !!document.querySelector('dialog[data-dirty=true], [data-content] form[data-dirty=true]');
const pendingEdits = () => editing() || unsafeDraft() || viewDirty;
root.addEventListener('input', e => { const form=(e.target as Element).closest<HTMLFormElement>('[data-content] form'); if(form) form.dataset.dirty='true'; });
root.addEventListener('change', e => { const form=(e.target as Element).closest<HTMLFormElement>('[data-content] form'); if(form) form.dataset.dirty='true'; });
let bootstrapRevision = 0;
async function loadBoot(snapshot?: Boot): Promise<boolean> {
    const b = snapshot || await request<Boot>('/api/v1/bootstrap');
    b.bases ??= []; b.views ??= []; b.resources ??= []; b.users ??= [];
    if (boot?.user.id === b.user.id && b.revision < bootstrapRevision) return false;
    const changed = !!boot && pauseChanged(boot.bases, b.bases);
    const previousBases = boot?.bases || [];
    boot = b;
    bootstrapRevision = b.revision;
    latestRevision = Math.max(latestRevision, b.revision);
    if (ctx) ctx.boot = b;
    if (changed) {
        const paused = new Set(b.bases.filter(project => project.paused).map(project => project.id));
        const newPause = previousBases.some(project => !project.paused && paused.has(project.id));
        for (const [id, r] of selected) if (paused.has(r.baseId)) selected.delete(id);
        ctx.records = ctx.records.filter(r => !paused.has(r.baseId));
        // A pause in another tab must also hide a record or decision already open
        // here. Close its child dialogs, but leave unrelated editors alone.
        let closeChildren = false;
        for (const d of document.querySelectorAll<HTMLDialogElement>('#dialogs dialog[open]')) {
            const selectedProject = d.querySelector<HTMLSelectElement>('select[name=baseId]')?.value;
            // Audit details and workspace searches may contain several projects
            // without a reliable project ID for each line of the snapshot.
            const mixedScope = d.querySelector('[data-audit-detail], [data-palette-results], [data-picker-results], [data-baseline-result], [data-plan-result], [data-export-state], [data-gh-work], .job-history');
            if (paused.has(d.dataset.projectId || '') || paused.has(selectedProject || '') || (newPause && mixedScope))
                closeChildren = true;
            if (closeChildren) d.close();
            else d.dispatchEvent(new CustomEvent('project-visibility', { detail: { newPause } }));
        }
        if (guild) refreshProjectVisibility(paused);
    }
    return changed;
}
function myResources(): string[] { return boot?.resources.filter(r => r.userId === boot?.user.id && !r.archived).map(r => r.id) || []; }
function getQuery(): Query {
    const filters = [...(view?.filters || [])];
    if (pageName === 'my-work')
        filters.push({ field: 'assignees', op: 'intersects', value: myResources() });
    return { baseId: base?.id || '', search, filters, sortBy: view?.sortBy || 'position', sortDir: view?.sortDir || 'asc', includeChildren: view?.includeChildren ?? true, showArchived: view?.showArchived ?? false, offset, limit: ['table', 'list'].includes(view?.type) ? pageSize : 2000 };
}
async function refresh(full = false, snapshot?: Boot): Promise<void> {
    try {
        if (full) {
            const changed = await loadBoot(snapshot);
            if (changed) {
                drawSidebar();
                if (pageName === 'decisions' && root.querySelector('.di')) {
                    window.dispatchEvent(new Event('decision-records-changed'));
                    return;
                }
                if (guild && root.querySelector('.guild-ui form[data-dirty=true]') && pageName !== 'notifications') {
                    for (const card of root.querySelectorAll<HTMLElement>('.dg-question')) {
                        if (boot!.bases.some(b => b.paused && b.id === card.dataset.projectId)) card.remove();
                    }
                    root.querySelector('.dg-decisions:not(:has(.dg-question))')?.remove();
                    if (controller) await syncDecisionCount(guild, ctx, controller.signal);
                    refreshNeeded = true;
                    showRefreshBanner();
                    return;
                }
                if (base && !!base.paused !== !!boot!.bases.find(b => b.id === base!.id)?.paused) {
                    routeKey = '';
                    await route();
                    return;
                }
                queryResult = undefined;
            }
            if (base)
                base = boot!.bases.find(b => b.id === base!.id);
            if (view?.id && !viewDirty) {
                const saved = boot!.views.find(v => v.id === view.id);
                if (saved)
                    view = structuredClone(saved);
            }
            drawSidebar();
            drawHead();
            drawControls();
        }
        await renderData();
    }
    catch (e) {
        if (!(e instanceof DOMException && e.name === 'AbortError'))
            toast('Saved changes remain on the server. ' + errorMessage(e), 'error');
    }
}
function setContext(): void { ctx = { boot: boot!, baseId: base?.id || '', records: queryResult?.records || [], getQuery, refresh, refreshNavigation: async () => { await loadBoot(); drawSidebar(); }, openRecord: async (id?: string) => { await openRecordEditor(ctx, id); } }; }
function navigate(hash: string): void { location.hash = hash; closeNavigation(); }
function nav(label: string, target: string, ico: string): string { return `<button type="button" class="nav-item ${routeKey === target || pageName === target ? 'active' : ''}" data-nav="${esc(target)}" ${routeKey === target || pageName === target ? 'aria-current="page"' : ''}>${icon(ico)}<span class="nav-text">${esc(label)}</span>${target==='attention'?`<span class="decision-count" data-needs-count ${attentionCount(guild?.attention,guild)?'':'hidden'}>${attentionCount(guild?.attention,guild)}</span>`:target==='decisions'?`<span class="decision-count" data-decision-count ${guild&&decisionCount(guild)?'':'hidden'}>${guild?decisionCount(guild):''}</span>`:''}</button>`; }
function homeRoute(): string { return guild ? 'dawn' : 'portfolio'; }
function drawSidebar(): void {
    if (!boot || !root.querySelector('.sidebar'))
        return;
    const sidebar = $<HTMLElement>('.sidebar', root);
    const scrollTop = sidebar.querySelector('.sidebar-scroll')?.scrollTop ?? 0;
    const expanded = new Set([...sidebar.querySelectorAll<HTMLDetailsElement>('details[open]')].map(el => el.dataset.group));
    type Link = [label: string, target: string, icon: string];
    const group = (name: string, ico: string, links: Link[]) => {
        const current = links.some(([, target]) => target === pageName);
        return `<details class="nav-group" data-group="${esc(name)}" ${current || expanded.has(name) ? 'open' : ''}>
            <summary class="nav-item">${icon(ico)}<span class="nav-text">${esc(name)}</span>${icon('chevron', 'nav-arrow')}</summary>
            <div class="nav-children">${links.map(link => nav(...link)).join('')}</div>
        </details>`;
    };
    const agents: Link[] = guild ? [['Codex', 'codex', 'bolt'], ['Project workspaces','sources','folder'], ['Connected hosts', 'hosts', 'monitor'], ['Agent profiles', 'specialists', 'robot']] : [];
    agents.push([guild ? 'Manual agents' : 'Agents', 'agents', 'users'], [guild ? 'Manual runs' : 'Agent runs', 'agent-runs', 'play']);
    const access: Link[] = [];
    if (!guild && boot.access?.identityManagement) access.push(['People & onboarding', 'people', 'users']);
    if (!guild && boot.workspacesEnabled) access.push(['Workspaces', 'workspaces', 'layers']);
    if (boot.user.role === 'admin') access.push(['Access control', 'access', 'shield']);
    access.push(['Account security', 'account', 'lock']);
    const bases = boot.bases.filter(b => !b.archived);
    const createBase = can(ctx, 'bases.write');
    sidebar.innerHTML = `<a class="brand" href="#${homeRoute()}" aria-label="Dayguild home"><span class="brand-mark"><img src="/assets/dayguild-mark.svg" alt=""></span><span class="brand-name">Dayguild</span><small>${esc(boot.version.split('.').slice(0, 2).join('.'))}</small></a><button type="button" class="workspace-switch" data-nav="${guild?'guild':boot.workspacesEnabled?'workspaces':'portfolio'}"><span class="workspace-logo">${esc(initials(guild?.name || boot.workspaceName || "Dayguild").slice(0, 1))}</span><span><strong data-guild-name>${esc(guild?.name||boot.workspaceName||'Your workspace')}</strong><small>${guild?'Switch guild':'Workspace'}</small></span>${icon('down')}</button>
    <nav class="sidebar-scroll" aria-label="Workspace navigation">
        <div class="nav-section">
            ${guild ? nav('Dawn', 'dawn', 'dawn')+`<div class="nav-children">${nav('Chat','dawn/chat','chat')}</div>`+nav(inboxName(guild),'attention','flag')+nav('Decisions','decisions','decisions') : ''}
            ${nav('Overview', 'portfolio', 'grid')}
            ${nav('My work', 'my-work', 'checkCircle')}
            ${nav('Inbox', 'inbox', 'archive')}
            ${guild ? nav('Notifications', 'notifications', 'bell') : ''}
        </div>
        ${bases.length || createBase ? `<div class="nav-section">
            <div class="nav-label">Bases ${createBase ? iconButton('Create a base', 'create-base', 'plus') : ''}</div>
            ${bases.map(b => `<button class="nav-item ${base?.id === b.id ? 'active' : ''}" data-nav="base/${esc(b.id)}" ${base?.id === b.id ? 'aria-current="page"' : ''}>
                <i class="base-dot" style="background:${esc(b.color)}"></i><span class="nav-text">${esc(b.name)}</span>${b.paused ? '<span class="project-status">Paused</span>' : b.kind === 'portfolio' ? icon('layers', 'small') : ''}
            </button>`).join('') || '<p class="sidebar-empty">No bases yet</p>'}
        </div>` : ''}
        <div class="nav-section">
            <div class="nav-label">Tools</div>
            ${group('Planning', 'folder', [
                ['Project', 'project', 'folder'], ['Brands & attention', 'brands', 'layers'],
                ['Documents', 'documents', 'file'], ['Resources', 'resources', 'users'], ['Time & costs', 'time', 'clock']
            ])}
            ${group(guild ? 'Agents & Codex' : 'Agents', 'robot', agents)}
            ${group('Delivery & automation', 'branch', [
                ['Delivery', 'delivery', 'branch'], ['GitHub', 'github', 'code'], ['Automations', 'automations', 'bolt']
            ])}
            ${group('Activity & history', 'history', [
                ['Activity', 'activity', 'history'], ['Operation history', 'operations', 'checkCircle'], ['Background jobs', 'jobs', 'clock']
            ])}
        </div>
        <div class="nav-section">
            <div class="nav-label">${guild ? 'Your guild' : 'Workspace'}</div>
            ${guild ? nav(guild.owner ? 'Members & invites' : 'Members', 'guild', 'users') : ''}
            ${group('Access & security', 'shield', access)}
            ${nav('Settings', 'settings', 'settings')}
        </div>
    </nav><a class="sidebar-about" href="/site">About Dayguild <span aria-hidden="true">↗</span></a><div class="sidebar-footer"><span class="comment-avatar">${esc(initials(boot.user.name))}</span><div class="user-info"><strong>${esc(boot.user.name)}</strong><small>${esc(boot.user.role)}</small></div>${iconButton('Sign out', 'logout', 'logout')}</div>`;
    $('.brand', sidebar).addEventListener('click', closeNavigation);
    const scroll = $<HTMLElement>('.sidebar-scroll', sidebar);
    scroll.scrollTop = scrollTop;
    scroll.querySelector('[aria-current="page"]')?.scrollIntoView({block: 'nearest'});
}
function drawShell(): void {
    root.innerHTML = `<div class="app-shell"><aside class="sidebar" id="workspace-navigation"></aside><button class="mobile-backdrop" aria-label="Close navigation" hidden></button><main class="main" id="main" tabindex="-1"><header class="global-header">${iconButton('Open navigation', 'menu', 'menu', 'aria-controls="workspace-navigation" aria-expanded="false"')}<div class="breadcrumbs" aria-label="Location"><span>Workspace</span>${icon('chevron')}<span data-breadcrumb>Overview</span></div><div class="global-tools">${guild?`${sessionLink(guild)}<button type="button" class="icon-btn g-alert" data-nav="attention" data-mobile-needs hidden aria-label="Needs you">${icon('flag')}<span data-needs-count></span></button><button class="icon-btn g-alert mobile-decisions" aria-label="Decisions" data-nav="decisions">${icon('decisions')}<span data-decision-mobile hidden></span></button><button class="icon-btn g-alert" data-nav="notifications" aria-label="Notifications">${icon('bell')}<span data-unread hidden></span></button>`:''}<button class="search-trigger" data-action="command-palette" aria-label="Search workspace">${icon('search')}<span>Search workspace</span><kbd>⌘ K</kbd></button><span class="live-indicator" role="status" data-connection><i></i>Connecting</span>${iconButton('Switch colour theme', 'theme', 'moon')}${iconButton('Help and keyboard shortcuts', 'help', 'help')}</div></header><div data-page-head></div><div class="stale-banner" data-refresh-banner hidden>${icon('history')}<p>New workspace changes are available. Refresh when you’re ready.</p>${button('Refresh', 'refresh', 'history', 'small')}</div><div data-view-controls></div><section class="workspace-content" data-content aria-label="Workspace content" aria-live="polite"></section></main></div>`;
    // Add the mobile class separately to avoid duplicate HTML class attributes.
    root.querySelector('[data-action=menu]')?.classList.add('mobile-menu');
    root.querySelector('[data-session-link]')?.addEventListener('click',event=>{
        // Jump to activity without remounting the dashboard.
        if(pageName!=='dawn'||!(event instanceof MouseEvent)||event.metaKey||event.ctrlKey||event.shiftKey||event.altKey)return;
        const panel=root.querySelector<HTMLElement>('[data-work-activity]');
        if(!panel)return;
        event.preventDefault();
        history.replaceState(null,'','#dawn/activity');
        routeKey='dawn/activity';
        panel.scrollIntoView({block:'start'});
        panel.focus({preventScroll:true});
    });
    $('.mobile-backdrop', root).addEventListener('click', closeNavigation);
    drawSidebar();
    syncNavigation();
    if(guild){updateDecisionBadges(guild);updateAttention(guild);}
}
function syncNavigation(): void { const sidebar = root.querySelector<HTMLElement>('.sidebar'); if (sidebar)
    sidebar.inert = matchMedia('(max-width:700px)').matches && !root.querySelector('.app-shell')?.classList.contains('menu-open'); }
function closeNavigation(): void { const wasOpen = root.querySelector('.app-shell')?.classList.contains('menu-open'); if (wasOpen) root.querySelector<HTMLButtonElement>('[data-action=menu]')?.focus(); root.querySelector('.app-shell')?.classList.remove('menu-open'); const b = root.querySelector<HTMLElement>('.mobile-backdrop'); if (b)
    b.hidden = true; root.querySelector('[data-action=menu]')?.setAttribute('aria-expanded', 'false'); syncNavigation(); }
async function route(): Promise<void> {
    if (!boot)
        return;
    const requestedHash = decodeURIComponent(location.hash.slice(1) || homeRoute());
    const hash = requestedHash === 'dashboard' ? 'portfolio' : requestedHash;
    if (hash.startsWith('record/')) {
        const id = hash.split('/')[1];
        try {
            const detail = await command<Detail>('records.get', { id });
            history.replaceState(null, '', '#base/' + detail.record.baseId);
            await route();
            await openRecordEditor(ctx, id);
        }
        catch (e) {
            toast(errorMessage(e), 'error');
            navigate('portfolio');
        }
        return;
    }
    if (routeKey === hash && view) {
        await renderData();
        return;
    }
    controller?.abort();
    routeKey = hash;
    pageName = hash === 'dawn/chat' ? hash : hash.split('/')[0];
    if(guild && ['people','workspaces'].includes(pageName)) { navigate('guild'); return; }
    base = pageName === 'base' ? boot.bases.find(b => b.id === hash.split('/')[1]) : undefined;
    if (pageName === 'base' && !base) {
        toast('This base no longer exists or is not available.', 'error');
        navigate('portfolio');
        return;
    }
    if (pageName !== 'base' && pageName !== 'portfolio' && pageName !== 'my-work' && !pageTitles[pageName]) {
        navigate('portfolio');
        return;
    }
    const saved = base ? (boot.views.find(v => v.id === hash.split('/')[2] && v.baseId === base!.id) || boot.views.find(v => v.id === readPreference('view:' + base!.id, '') && v.baseId === base!.id) || boot.views.find(v => v.baseId === base!.id)) : undefined;
    view = structuredClone(saved || virtualView(pageName === 'portfolio' ? 'dashboard' : 'table', pageName === 'my-work' ? 'My work' : 'Overview', base?.id));
    if (saved)
        writePreference('view:' + saved.baseId, saved.id);
    search = '';
    offset = 0;
    month = '';
    selected.clear();
    collapsed.clear();
    viewDirty = false;
    queryResult = undefined;
    setContext();
    drawSidebar();
    drawHead();
    drawControls();
    closeNavigation();
    await renderData();
}
function drawHead(): void {
    const page = pageName==='attention'&&teamInbox(guild)?
        {...pageTitles[pageName],name:inboxName(guild),description:'See requests for you and follow-ups for the team.'}:pageTitles[pageName];
    const title = base?.name || page?.name || (pageName === 'my-work' ? 'My work' : 'Workspace overview'), ico = base ? (base.kind === 'portfolio' ? 'layers' : base.kind === 'product' ? 'box' : 'folder') : page?.icon || (pageName === 'my-work' ? 'checkCircle' : 'grid');
    const description = base?.paused ? '' : base?.description || page?.description || (pageName === 'my-work' ? 'Every item assigned to your linked resources, across the workspace.' : 'Portfolio, product and delivery. The same work, seen from every angle.');
    $('[data-breadcrumb]', root).textContent = base?.kind || page?.name || 'Overview';
    document.title = title + ' · Dayguild';
    const pause = base && canPauseProject(ctx, base) ? button('Pause project', 'pause-project', 'pause', '', 'title="Hide items and decisions and pause agent work for everyone"') : '';
    const results = guild && base?.kind==='project' && !base.archived ?
        button('Results','project-results','play')+(guild.owner?button('Invite reviewer','invite-reviewer','users'):'') : '';
    const actions = pageName==='dawn' ? `<a class="btn dawn-switch" href="#dawn/chat">${icon('chat')} Chat</a>` :
        pageName==='dawn/chat' ? `<a class="btn dawn-switch" href="#dawn">${icon('chart')} Status</a>` :
        page || base?.paused ? '' : `${results}${pause}${base && can(ctx, 'bases.write', base.id) ? button('Configure', 'configure-base', 'settings') : ''}${can(ctx, 'schedule.manage') ? button('Plan schedule', 'schedule', 'gantt') : ''}${(base ? can(ctx, 'records.write', base.id) : isWriter(ctx)) ? button('New item', 'new-item', 'plus', 'primary') : ''}`;
    $('[data-page-head]', root).innerHTML = `<section class="page-heading"><span class="heading-icon">${icon(ico)}</span><div class="heading-copy"><h1>${esc(title)}${base ? `<span class="base-kind">${esc(base.kind)}</span>` : ''}</h1><p class="description">${esc(description)}</p></div><div class="heading-actions">${actions}</div></section>`;
}
function drawControls(): void {
    const target = $('[data-view-controls]', root);
    if (pageTitles[pageName] || base?.paused) {
        target.innerHTML = '';
        return;
    }
    const tabs = base ? boot!.views.filter(v => v.baseId === base!.id) : [];
    target.innerHTML = `<div class="view-bar"><div class="view-tabs" role="tablist" aria-label="Views">${(tabs.length ? tabs : [view]).map(v => `<button type="button" class="view-tab ${v.id === view.id ? 'active' : ''}" role="tab" aria-selected="${v.id === view.id}" data-view="${esc(v.id)}">${icon(viewIcon[v.type])}${esc(v.name)}${v.locked ? icon('lock', 'small') : ''}</button>`).join('')}</div>${base && can(ctx, 'views.write', base.id) ? iconButton('Add a saved view', 'new-view', 'plus') : ''}${base ? iconButton('View settings and columns', 'view-settings', 'settings') : ''}</div><div class="toolbar"><label class="search-box">${icon('search')}<input type="search" data-search aria-label="Search this view" placeholder="Search items…" value="${esc(search)}"></label>${button('Filter' + (view.filters.length ? ' · ' + view.filters.length : ''), 'filters', 'filter')}${button('Sort', 'sort', 'sort')}${button('Group', 'group', 'group')}${base ? button('Columns', 'view-settings', 'columns') : ''}<span class="toolbar-spacer"></span>${base ? button('Baselines', 'baselines', 'history') : ''}${base && !base.archived && base.kind!=='portfolio' && can(ctx,'records.write',base.id) ? button('Import','import') : ''}${button('Export', 'export', 'download')}${viewDirty && can(ctx, 'views.write', base?.id) && view.id ? button('Save view', 'save-view', 'save', 'primary') : ''}${viewDirty ? button('Reset', 'reset-view', '', 'ghost') : ''}</div>${view.filters.length ? `<div class="filter-chips">${view.filters.map((f, i) => `<span class="filter-chip">${esc(columnNames(base)[f.field] || f.field)} ${esc(f.op)} ${esc(Array.isArray(f.value) ? f.value.join(', ') : f.value)}<button type="button" data-remove-filter="${i}" aria-label="Remove filter ${i + 1}">${icon('x')}</button></span>`).join('')}</div>` : ''}<div class="summary-strip" data-summary></div><div data-bulk></div>`;
    const input = $<HTMLInputElement>('[data-search]', root);
    input.addEventListener('input', () => { search = input.value; offset = 0; selected.clear(); clearTimeout(searchTimer); searchTimer = window.setTimeout(() => { void renderData(); }, 180); });
    drawSummary();
    drawBulk();
}
function drawSummary(): void { const s = queryResult?.summary, node = root.querySelector('[data-summary]'); if (!node)
    return; node.innerHTML = s ? `<span><strong>${num(s.count)}</strong> items</span><i class="separator"></i><span><strong>${hours(s.estimate)}</strong> estimated</span><span><strong>${hours(s.actualHours)}</strong> logged</span><i class="separator"></i><span>${progress(s.completion)}<strong>${s.completion === null ? "Restricted" : Math.round(s.completion) + "%"}</strong> complete</span>${s.blocked ? `<span>${icon('link', 'small')}<strong>${s.blocked}</strong> blocked</span>` : ''}${s.overdue ? `<span class="text-danger">${icon('clock', 'small')}<strong>${s.overdue}</strong> overdue</span>` : ''}` : ''; }
function drawBulk(): void { const n = root.querySelector('[data-bulk]'); if (!n)
    return; n.innerHTML = selected.size ? `<div class="bulk-bar"><strong>${selected.size} selected</strong>${button('Change status', 'bulk-status', 'circle', 'small')}${button('Set priority', 'bulk-priority', 'flag', 'small')}${button('Assign', 'bulk-assignees', 'users', 'small')}${button('Clear', 'clear-selected', 'x', 'small ghost')}<span class="muted">All changes are saved together.</span></div>` : ''; }
async function renderData(): Promise<void> {
    if (!boot || !view)
        return;
    const ticket = ++sequence;
    controller?.abort();
    controller = new AbortController();
    const signal = controller.signal;
    const content = $<HTMLElement>('[data-content]', root);
    content.classList.toggle('page-content', !!pageTitles[pageName]);
    if(guild&&pageName!=='dawn'&&pageName!=='decisions'){
        void syncDecisionCount(guild,ctx,signal).catch(e=>{if(!signal.aborted)toast(errorMessage(e),'error');});
    }
    if (base?.paused) {
        content.innerHTML = `<section class="empty-state" data-project-paused>
            ${icon('pause')}<h2>Project paused</h2>
            <p>Items and decisions are hidden for everyone. Agents won’t start new work here until the project resumes.</p>
            ${canPauseProject(ctx, base) ? button('Resume project', 'resume-project', 'play', 'primary') : ''}
        </section>`;
        refreshNeeded = latestRevision > bootstrapRevision;
        showRefreshBanner();
        return;
    }
    if (!queryResult || pageTitles[pageName])
        content.innerHTML = `<div class="loading-state"><img class="loading-mark" src="/assets/dayguild-mark.svg" alt="Dayguild"><span>Loading your workspace…</span></div>`;
    try {
        if (pageTitles[pageName]) {
            const revisionAtStart = latestRevision;
            if(guild && Object.hasOwn(guildPages,pageName)) await mountGuild(pageName, ctx, content, signal);
            else await mountPage(pageName, ctx, content, signal);
            if (!signal.aborted && ticket === sequence && !pendingEdits()) {
                boot.revision = Math.max(boot.revision, revisionAtStart);
                refreshNeeded = latestRevision > revisionAtStart;
                showRefreshBanner();
            }
            return;
        }
        const q = await command<QueryResult>('records.list', getQuery(), signal);
        if (signal.aborted || ticket !== sequence)
            return;
        if (offset && offset >= q.total) {
            offset = 0;
            await renderData();
            return;
        }
        queryResult = q;
        boot.revision = q.revision;
        ctx.records = q.records || [];
        drawSummary();
        content.innerHTML = (pageName === 'my-work' && !myResources().length ? `<div class="hint-box">${icon('users')}<span>No resource is linked to your user account. An administrator can link your resource under Resources. Nothing is being hidden by a default assignment.</span></div>` : '') + `<div class="view-surface ${view.density === 'compact' ? 'compact' : ''}">${renderView(ctx, q, view, { month, selected: new Set(selected.keys()), collapsed })}</div>${q.total > q.limit && !['table', 'list'].includes(view.type) ? `<p class="view-note">${q.total} records match. Headline totals cover all matches; detailed panels show the first ${q.limit}. Narrow the filters to inspect a smaller set.</p>` : ''}${['table', 'list'].includes(view.type) ? `<footer class="page-footer"><span>${q.total ? `${q.offset + 1}–${Math.min(q.offset + q.records.length, q.total)} of ${num(q.total)}` : '0'} items</span><div class="button-group"><label class="sr-only" for="page-size">Items per page</label><select id="page-size" data-page-size>${[50, 100, 200].map(n => option(String(n), n + ' / page', String(pageSize))).join('')}</select>${button('Previous', 'page-prev', 'back', 'small', offset === 0 ? 'disabled' : '')}${button('Next', 'page-next', 'arrow', 'small', offset + q.records.length >= q.total ? 'disabled' : '')}</div></footer>` : ''}${renderQueryProfile(q.diagnostics,q.total)}`;
        if (guild) { mountDecisions(content,ctx,ctx.records); markAssignments(content,guild); }
        if (guild && pageName==='portfolio' && view.type==='dashboard') {
            content.insertAdjacentHTML('afterbegin',activityPanel+activityFeed);
            mountWorkActivity(content,guild,ctx,signal);
            mountOverviewActivity(content,signal);
        }
        if(guild&&(base||pageName==='portfolio'))content.insertAdjacentHTML('afterbegin',attentionCall(guild,base?.id));
        refreshNeeded = latestRevision > q.revision;
        showRefreshBanner();
    }
    catch (e) {
        if (signal.aborted || ticket !== sequence)
            return;
        if (e instanceof ApiError && e.status === 401)
            return;
        content.innerHTML = `<div class="error-state">${icon('alert')}<p>${esc(errorMessage(e))}</p>${button('Retry', 'refresh', 'history')}</div>`;
    }
}
function showRefreshBanner(): void { const n = root.querySelector<HTMLElement>('[data-refresh-banner]'); if (n)
    n.hidden = !refreshNeeded; }
function changedView(): void { viewDirty = true; offset = 0; selected.clear(); drawControls(); void renderData(); }
async function mutateRecord(id: string, fieldName: string, newValue: unknown): Promise<void> {
    const original = ctx.records.find(r => r.id === id);
    if (!original)
        return;
    const r = plainRecord(original);
    if (fieldName.startsWith('fields.'))
        r.fields = { ...r.fields, [fieldName.slice(7)]: newValue };
    else
        (r as unknown as Record<string, unknown>)[fieldName] = newValue;
    await command('records.save', r);
    await refresh();
    toast('Item updated.');
}
async function addItem(defaults: Partial<ComputedRecord> = {}): Promise<void> {
    if (!isWriter(ctx) || base?.paused)
        return;
    if (base) {
        await openRecordEditor(ctx, undefined, defaults);
        return;
    }
    const bases = boot!.bases.filter(b => activeBase(b) && can(ctx, 'records.write', b.id));
    if (!bases.length) {
        if (can(ctx, 'bases.write')) createBase(ctx); else toast('No base allows new work items.', 'info');
        return;
    }
    if (bases.length === 1) {
        await openRecordEditor({ ...ctx, baseId: bases[0].id }, undefined, defaults);
        return;
    }
    const d = dialog('Choose a base', `<div class="base-picker">${bases.map(b => `<button class="base-choice" data-create-in="${b.id}"><span class="heading-icon">${icon(b.kind === 'product' ? 'box' : b.kind === 'portfolio' ? 'layers' : 'folder')}</span><span><strong>${esc(b.name)}</strong><small>${esc(b.kind)} · ${b.fields.length} custom fields</small></span>${icon('chevron')}</button>`).join('')}</div>`);
    d.el.addEventListener('click', e => { const el = (e.target as Element).closest<HTMLElement>('[data-create-in]'); if (el) {
        d.close();
        void openRecordEditor({ ...ctx, baseId: el.dataset.createIn! }, undefined, defaults);
    } });
}
function sortEditor(): void { const fields = columnNames(base); formDialog('Sort this view', `${field('Sort by', `<select name="sortBy">${option('position', 'Manual / creation order', view.sortBy)}${Object.entries(fields).map(([key, label]) => option(key, label, view.sortBy)).join('')}</select>`)}${field('Direction', `<select name="sortDir">${option('asc', 'Ascending', view.sortDir)}${option('desc', 'Descending', view.sortDir)}</select>`)}`, async (f) => { view.sortBy = value(f, 'sortBy'); view.sortDir = value(f, 'sortDir'); changedView(); }, { submit: 'Apply sort' }); }
function groupEditor(): void { formDialog('Group this view', field('Group by', `<select name="groupBy">${option('', 'No grouping', view.groupBy)}${Object.entries(columnNames(base)).filter(([k]) => !['title', 'key', 'completion', 'cost', 'forecastCost', 'start', 'due'].includes(k)).map(([k, n]) => option(k, n, view.groupBy)).join('')}</select>`, 'Grouping applies to table and list views. Boards use workflow columns.'), async (f) => { view.groupBy = value(f, 'groupBy'); changedView(); }, { submit: 'Apply grouping' }); }
function bulkEditor(name: string): void {
    if (!selected.size || !isWriter(ctx))
        return;
    const records = [...selected.values()];
    if (records.some(r => !recordCan(ctx, r, 'records.write'))) { toast('Some selected items are read-only.', 'info'); return; }
    const baseIds = new Set(records.map(r => r.baseId));
    if (name === 'status' && baseIds.size > 1) {
        toast('Select items from a single base to change their workflow status.', 'info');
        return;
    }
    const b = boot!.bases.find(b => b.id === records[0].baseId)!;
    const allowDawn = !guild?.dawnCoordinates || records.every(r => r.kind === 'decision');
    const control = name === 'status' ? `<select name="newValue">${b.statuses.map(s => option(s.id, s.name)).join('')}</select>` : name === 'priority' ? `<select name="newValue">${['urgent', 'high', 'normal', 'low'].map(v => option(v, v)).join('')}</select>` : `<div class="people-checks">${boot!.resources.filter(r => !r.archived && (allowDawn || r.id !== 'dawn')).map(r => `<label><input type="checkbox" name="assignees" value="${r.id}">${esc(r.name)}</label>`).join('')}</div>`;
    formDialog(`Update ${selected.size} items`, field(name === 'assignees' ? 'Replace assignees' : name === 'status' ? 'New status' : 'New priority', control, 'Conflicting edits, workflow restrictions and capacity rules cancel the entire batch.'), async (f) => { const valueNext = name === 'assignees' ? new FormData(f).getAll('assignees').map(String) : value(f, 'newValue'); await command('records.batch', { ids: records.map(r => r.id), versions: Object.fromEntries(records.map(r => [r.id, r.version])), field: name, value: valueNext }); selected.clear(); drawBulk(); await refresh(); toast('All selected items updated.'); }, { submit: 'Update all items' });
}
async function exportRecords(): Promise<void> {
    const d = dialog('Export this view', `<p>Exports include every matching record, not just the current page. A concurrent workspace change stops the export rather than mixing different snapshots.</p><div class="button-group" style="margin-top:20px">${button('CSV spreadsheet', 'export-csv', 'table', 'primary')}${button('JSON records', 'export-json', 'code')}</div><p class="view-note">CSV uses the visible columns and neutralizes spreadsheet formula prefixes. JSON includes calculated values and record versions.</p><div class="transfer-grid"><label>Export for another product<select data-destination>${productOptions}</select></label>${button('Download file','export-product','download')}</div><p class="view-note">Exports task fields from this view, excluding assignments, files and history. <a class="transfer-link" data-outguide target="_blank" rel="noopener noreferrer">Check the destination format ↗</a></p><div data-export-state role="status"></div>`);
    const destination=$<HTMLSelectElement>('[data-destination]',d.el);
    const guide=$<HTMLAnchorElement>('[data-outguide]',d.el);
    const updateGuide=()=>{guide.href='https://dayguild.com/docs/migrate/'+destination.value+'/#export';};
    destination.onchange=updateGuide;
    updateGuide();
    const snapshot=getQuery(), directory=boot!.bases, label=base?.name||'workspace';
    d.el.addEventListener('click', async (e) => {
        const a = (e.target as Element).closest<HTMLElement>('button')?.dataset.action;
        if (a !== 'export-csv' && a !== 'export-json' && a !== 'export-product')
            return;
        const buttons = d.el.querySelectorAll<HTMLButtonElement>('[data-action]');
        buttons.forEach(b => b.disabled = true);
        destination.disabled=true;
        try {
            const records: ComputedRecord[] = [];
            let rev: number | undefined;
            for (let start = 0;; start += 2000) {
                const q = await command<QueryResult>('records.list', { ...snapshot, offset: start, limit: 2000 });
                if (!d.el.open) return;
                if (rev !== undefined && q.revision !== rev)
                    throw new Error('The workspace changed during export. Retry for a consistent snapshot.');
                rev = q.revision;
                records.push(...q.records);
                $('[data-export-state]', d.el).textContent = `${records.length} of ${q.total} records read…`;
                if (records.length >= q.total || !q.records.length)
                    break;
            }
            const filename = label.replace(/[^a-z0-9_-]/gi, '-');
            if (a === 'export-product') {
                const product=products.find(p=>p.id===destination.value)!;
                download(filename+'-'+product.id+'.'+product.format,exportFor(product,records,directory),
                    ({csv:'text/csv',tsv:'text/tab-separated-values',md:'text/markdown',json:'application/json'})[product.format]);
            } else if (a === 'export-json')
                download(filename + '.json', JSON.stringify({ version: boot?.version, revision: rev, records }, null, 2), 'application/json');
            else {
                const columns = view.columns?.length ? view.columns : ['key', 'title', 'status', 'estimate'];
                const csv = (v: unknown) => { let s = Array.isArray(v) ? v.join('; ') : String(v ?? ''); if (/^[\s]*[=+@-]/.test(s))
                    s = "'" + s; return '"' + s.replaceAll('"', '""') + '"'; };
                const rows = [columns.map(k => csv(columnNames(base)[k] || k)).join(','), ...records.map(r => columns.map(k => csv(hiddenField(r.fieldAccess, k) ? 'Restricted' : rawValue(r, k))).join(','))];
                download(filename + '.csv', '\ufeff' + rows.join('\r\n'), 'text/csv');
            }
            toast(`${records.length} records exported.`);
            d.close();
        }
        catch (e) {
            $('[data-export-state]', d.el).textContent = errorMessage(e);
        }
        finally {
            buttons.forEach(b => b.disabled = false);
            destination.disabled=false;
        }
    });
}
function commandPalette(): void {
    if (!boot || reauthenticating)
        return;
    const d = dialog('Search workspace', `<label class="palette-search">${icon('search')}<input type="search" data-palette-input placeholder="Find an item, a base, or an action…" aria-label="Search records and actions" autocomplete="off"></label><div class="palette-results" data-palette-results role="listbox" aria-label="Search results"></div><p class="view-note">↑ ↓ to move · Enter to open · Escape to close</p>`);
    let queryController: AbortController | undefined, timer = 0, index = 0;
    const input = $<HTMLInputElement>('[data-palette-input]', d.el), results = $<HTMLElement>('[data-palette-results]', d.el);
    const mark = () => { const nodes = [...results.querySelectorAll<HTMLButtonElement>('button')]; index = Math.max(0, Math.min(index, nodes.length - 1)); nodes.forEach((n, i) => { n.classList.toggle('selected', i === index); n.setAttribute('aria-selected', String(i === index)); }); nodes[index]?.scrollIntoView({ block: 'nearest' }); };
    const searchNow = async () => {
        queryController?.abort();
        queryController = new AbortController();
        const { signal } = queryController;
        const text = input.value.trim().toLowerCase();
        index = 0;
        const commands = [{ name: 'Create a work item', action: 'new-item', icon: 'plus', capability: 'records.write' }, { name: 'Plan workspace schedule', action: 'schedule', icon: 'gantt', capability: 'schedule.manage' }, { name: 'Create a base', action: 'create-base', icon: 'folder', capability: 'bases.write' }, ...Object.entries(pageTitles).map(([key, p]) => ({ name: p.name, nav: key, icon: p.icon })), ...boot!.bases.filter(b => !b.archived).map(b => ({ name: b.name + (b.paused ? ' · Paused' : ''), nav: 'base/' + b.id, icon: 'folder' }))].filter(c => (!('action' in c) || (c.capability === 'records.write' ? isWriter(ctx) : can(ctx, c.capability))) && c.name.toLowerCase().includes(text)).slice(0, 12);
        results.innerHTML = commands.map(c => `<button class="palette-result" role="option" ${'nav' in c ? `data-palette-nav="${esc(c.nav)}"` : `data-palette-action="${esc(c.action)}"`}>${icon(c.icon)}<span>${esc(c.name)}</span><small>Action</small></button>`).join('');
        mark();
        if (text.length < 2)
            return;
        try {
            const q = await command<QueryResult>('records.list', { search: text, limit: 30 }, signal);
            if (signal.aborted || !d.el.open)
                return;
            results.insertAdjacentHTML('beforeend', q.records.map(r => `<button class="palette-result" role="option" data-palette-record="${r.id}">${icon('circle')}<span><strong>${esc(r.title)}</strong><small>${esc(r.key)} · ${esc(boot!.bases.find(b => b.id === r.baseId)?.name)}</small></span></button>`).join('') || '<p class="view-note">No matching work items.</p>');
            mark();
        }
        catch (e) {
            if (!signal.aborted && d.el.open)
                results.insertAdjacentHTML('beforeend', `<p class="text-danger">${esc(errorMessage(e))}</p>`);
        }
    };
    input.addEventListener('input', () => { clearTimeout(timer); timer = window.setTimeout(() => { void searchNow(); }, 160); });
    input.addEventListener('keydown', e => { if (['ArrowDown', 'ArrowUp', 'Enter'].includes(e.key)) {
        e.preventDefault();
        if (e.key === 'Enter')
            results.querySelector<HTMLButtonElement>('button.selected')?.click();
        else {
            index += e.key === 'ArrowDown' ? 1 : -1;
            mark();
        }
    } });
    results.addEventListener('click', e => { const b = (e.target as Element).closest<HTMLElement>('button'); if (!b)
        return; d.close(); if (b.dataset.paletteNav)
        navigate(b.dataset.paletteNav);
    else if (b.dataset.paletteRecord)
        void ctx.openRecord(b.dataset.paletteRecord).catch(e => toast(errorMessage(e), 'error'));
    else if (b.dataset.paletteAction)
        void action(b.dataset.paletteAction); });
    d.el.addEventListener('close', () => { clearTimeout(timer); queryController?.abort(); }, { once: true });
    input.focus();
    void searchNow();
}
function help(): void { dialog('Work with fewer clicks', `<div class="settings-row"><strong>Find anything</strong><kbd>Ctrl / ⌘ K</kbd></div><div class="settings-row"><strong>New item</strong><kbd>N</kbd></div><div class="settings-row"><strong>Search current view</strong><kbd>/</kbd></div><div class="settings-row"><strong>Save the active editor</strong><kbd>Ctrl / ⌘ S</kbd></div><div class="settings-row"><strong>Close an editor</strong><kbd>Escape</kbd></div><hr><p><a href="https://dayguild.com/docs/" target="_blank" rel="noopener">Documentation</a> · <a href="https://dayguild.com/docs/migrate/" target="_blank" rel="noopener">Migration guides</a> · <a href="/site">Explore Dayguild →</a></p><p><a href="https://dayguild.com/privacy/">Privacy</a> · <a href="https://dayguild.com/terms/">Terms</a> · <a href="https://dayguild.com/imprint/">Imprint</a></p><h3>One base, different perspectives</h3><p>A record edited in the table immediately changes in the board, Gantt, calendar and reports. Filters, grouping and visible columns can be saved per view. Estimates belong to leaf items; parent effort is a rollup.</p><p style="margin-top:12px">Configure schemas and workflow transitions under Configure base. Resource calendars and time off control the scheduler. Delivery commands run only on a separately configured, trusted-code runner.</p>`); }
async function setProjectPaused(paused: boolean): Promise<void> {
    const project = base;
    if (!project || !!project.paused === paused || !canPauseProject(ctx, project)) return;
    if (viewDirty && !await confirmDialog('Discard view changes?', 'Pausing this project will clear unsaved filters and view changes.', 'Pause project')) return;
    const trigger = root.querySelector<HTMLButtonElement>(paused ? '[data-action=pause-project]' : '[data-action=resume-project]');
    if (!trigger || trigger.disabled) return;
    trigger.disabled = true;
    try {
        await command('bases.save', projectPauseUpdate(project, paused));
        if (base?.id === project.id) viewDirty = false;
        await refresh(true);
    } catch (e) {
        if (e instanceof ApiError && e.status === 409) await refresh(true);
        throw e;
    } finally {
        trigger.disabled = false;
    }
}
async function action(name: string): Promise<void> {
    try {
        switch (name) {
            case 'menu': {
                const open = !root.querySelector('.app-shell')!.classList.contains('menu-open');
                root.querySelector('.app-shell')!.classList.toggle('menu-open', open);
                $<HTMLElement>('.mobile-backdrop', root).hidden = !open;
                root.querySelector('[data-action=menu]')?.setAttribute('aria-expanded', String(open));
                syncNavigation();
                if (open)
                    root.querySelector<HTMLButtonElement>('.sidebar .nav-item')?.focus();
                break;
            }
            case 'logout':
                if (unsafeDraft() && !await confirmDialog('Sign out and discard edits?', 'Unsaved editor changes will be discarded. Saved data remains on the server.', 'Sign out'))
                    return;
                if(guild) await nativeSignOut();
                await logout();
                source?.close();
                boot = undefined;
                routeKey = '';
                $('#dialogs').innerHTML = '';
                if (guildMode && guild?.accounts) {
                    const form = document.createElement('form');
                    form.method = 'post';
                    form.action = new URL('/dayguild/logout', guild.accounts).href;
                    document.body.replaceChildren(form);
                    form.submit();
                } else if (guildMode) {history.replaceState(null,'','/');location.reload();}
                else renderLogin();
                break;
            case 'command-palette':
                commandPalette();
                break;
            case 'help':
                help();
                break;
            case 'theme':
                writePreference('theme', document.documentElement.dataset.theme === 'dark' ? 'light' : 'dark');
                applyTheme();
                break;
            case 'create-base':
                createBase(ctx);
                break;
            case 'new-item':
                await addItem();
                break;
            case 'invite-reviewer':
                if (guild?.owner && base) navigate('guild/'+base.id);
                break;
            case 'project-results': {
                const project=base;
                if (guild && project) {
                    const {openProjectResults}=await import('./project-results.js');
                    if (base===project) openProjectResults(project);
                }
                break;
            }
            case 'pause-project':
            case 'resume-project':
                await setProjectPaused(name === 'pause-project');
                break;
            case 'configure-base':
                if (base)
                    configureBase(ctx, base);
                break;
            case 'new-view':
                configureView(ctx, undefined, v => navigate('base/' + v.baseId + '/' + v.id));
                break;
            case 'view-settings':
                if (base)
                    configureView(ctx, view, v => { view = structuredClone(v); viewDirty = false; drawControls(); void renderData(); });
                break;
            case 'save-view':
                view = await command<SavedView>('views.save', view);
                viewDirty = false;
                await loadBoot();
                drawControls();
                toast('View configuration saved.');
                break;
            case 'reset-view':
                view = structuredClone(boot!.views.find(v => v.id === view.id) || virtualView(view.type, view.name, base?.id));
                viewDirty = false;
                drawControls();
                await renderData();
                break;
            case 'filters':
                filterEditor(ctx, view.filters, filters => { view.filters = filters; changedView(); });
                break;
            case 'sort':
                sortEditor();
                break;
            case 'group':
                groupEditor();
                break;
            case 'schedule':
                await scheduleEditor(ctx);
                break;
            case 'baselines':
                await baselineEditor(ctx);
                break;
            case 'import':
                if(base)showImport(base,async()=>refresh(true));
                break;
            case 'export':
                await exportRecords();
                break;
            case 'refresh':
                if (pendingEdits()) { toast('Finish or discard your current edits before refreshing.', 'info'); break; }
                await refresh(true);
                break;
            case 'nav-resources':
                navigate('resources');
                break;
            case 'clear-selected':
                selected.clear();
                drawBulk();
                await renderData();
                break;
            case 'bulk-status':
                bulkEditor('status');
                break;
            case 'bulk-priority':
                bulkEditor('priority');
                break;
            case 'bulk-assignees':
                bulkEditor('assignees');
                break;
            case 'page-prev':
                offset = Math.max(0, offset - pageSize);
                selected.clear();
                drawBulk();
                await renderData();
                break;
            case 'page-next':
                offset += pageSize;
                selected.clear();
                drawBulk();
                await renderData();
                break;
            case 'month-today':
                month = boot!.today.slice(0, 7);
                await renderData();
                break;
            case 'month-prev':
            case 'month-next': {
                const d = localDate((month || boot!.today.slice(0, 7)) + '-01');
                d.setMonth(d.getMonth() + (name === 'month-next' ? 1 : -1));
                month = d.getFullYear() + '-' + String(d.getMonth() + 1).padStart(2, '0');
                await renderData();
                break;
            }
        }
    }
    catch (e) {
        toast(errorMessage(e), 'error');
    }
}
root.addEventListener('click', e => {
    if (!boot)
        return;
    const el = (e.target as Element).closest<HTMLElement>('button,[data-record]');
    if (!el)
        return;
    if (el.dataset.nav) {
        navigate(el.dataset.nav);
        return;
    }
    if (el.dataset.action) {
        void action(el.dataset.action);
        return;
    }
    if (el.dataset.view && base) {
        navigate('base/' + base.id + '/' + el.dataset.view);
        return;
    }
    if (el.dataset.record) {
        void ctx.openRecord(el.dataset.record).catch(e => toast(errorMessage(e), 'error'));
        return;
    }
    if (el.dataset.resource) {
        resourceEditor(ctx, boot.resources.find(r => r.id === el.dataset.resource));
        return;
    }
    if (el.dataset.sort) {
        view.sortDir = view.sortBy === el.dataset.sort && view.sortDir === 'asc' ? 'desc' : 'asc';
        view.sortBy = el.dataset.sort;
        changedView();
        return;
    }
    if (el.dataset.collapse) {
        collapsed.has(el.dataset.collapse) ? collapsed.delete(el.dataset.collapse) : collapsed.add(el.dataset.collapse);
        void renderData();
        return;
    }
    if (el.dataset.removeFilter !== undefined) {
        view.filters.splice(Number(el.dataset.removeFilter), 1);
        changedView();
        return;
    }
    if (el.hasAttribute('data-new-status')) {
        const defaults: Partial<ComputedRecord> = el.dataset.newField ? { fields: { [el.dataset.newField.replace(/^fields\./, '')]: el.dataset.newStatus } } : { status: el.dataset.newStatus };
        void addItem(defaults);
    }
});
root.addEventListener('change', async (e) => {
    if (!boot)
        return;
    const el = e.target as HTMLInputElement;
    try {
        if (el.dataset.inlineStatus) {
            el.disabled = true;
            await mutateRecord(el.dataset.inlineStatus, 'status', el.value);
            return;
        }
        if (el.hasAttribute('data-page-size')) {
            pageSize = Number(el.value);
            offset = 0;
            selected.clear();
            drawBulk();
            await renderData();
            return;
        }
        if (el.dataset.select) {
            const r = ctx.records.find(r => r.id === el.dataset.select);
            if (r) {
                if (el.checked) {
                    if (selected.size >= 200) {
                        el.checked = false;
                        toast('Bulk edits are limited to 200 items at a time.', 'info');
                        return;
                    }
                    selected.set(r.id, r);
                }
                else
                    selected.delete(r.id);
            }
            drawBulk();
            return;
        }
        if (el.hasAttribute('data-select-all')) {
            selected.clear();
            if (el.checked)
                ctx.records.slice(0, 200).forEach(r => selected.set(r.id, r));
            root.querySelectorAll<HTMLInputElement>('[data-select]').forEach(n => n.checked = selected.has(n.dataset.select!));
            drawBulk();
        }
    }
    catch (err) {
        toast(errorMessage(err), 'error');
        await renderData();
    }
});
root.addEventListener('dragstart', e => { const el = (e.target as Element).closest<HTMLElement>('[data-drag-record]'); if (!el || !e.dataTransfer)
    return; e.dataTransfer.setData('text/strata-record', el.dataset.dragRecord!); e.dataTransfer.effectAllowed = 'move'; el.classList.add('dragging'); });
root.addEventListener('dragend', () => { root.querySelectorAll('.dragging,.drag-over').forEach(el => el.classList.remove('dragging', 'drag-over')); });
root.addEventListener('dragover', e => { const el = (e.target as Element).closest<HTMLElement>('[data-drop-status]'); if (el && isWriter(ctx) && e.dataTransfer?.types.includes('text/strata-record')) {
    e.preventDefault();
    e.dataTransfer.dropEffect = 'move';
    el.classList.add('drag-over');
} });
root.addEventListener('dragleave', e => { (e.target as Element).closest('[data-drop-status]')?.classList.remove('drag-over'); });
root.addEventListener('drop', e => { const el = (e.target as Element).closest<HTMLElement>('[data-drop-status]'), id = e.dataTransfer?.getData('text/strata-record'); if (!el || !id)
    return; e.preventDefault(); el.classList.remove('drag-over'); void mutateRecord(id, el.dataset.dropField || 'status', el.dataset.dropStatus).catch(e => toast(errorMessage(e), 'error')); });
function connectEvents(): void {
    source?.close();
    source = new EventSource('/api/v1/events');
    const label = (online: boolean) => { const n = root.querySelector('[data-connection]'); if (n) {
        n.classList.toggle('offline', !online);
        n.innerHTML = `<i></i>${online ? 'Live' : 'Reconnecting'}`;
    } };
    source.addEventListener('open', () => label(true));
    source.addEventListener('error', () => label(false));
    // A project pause must reach an open editor even when other updates
    // are deferred for a draft. The stream replays the last change on reconnect.
    let projectRevision = 0, projectTimer = 0;
    source.addEventListener('project-state', e => {
        const rev = Number((e as MessageEvent).data);
        if (!boot || !Number.isFinite(rev) || rev <= bootstrapRevision) return;
        projectRevision = rev;
        clearTimeout(projectTimer);
        projectTimer = window.setTimeout(async () => {
            if (!boot || projectRevision <= bootstrapRevision) return;
            try {
                const snapshot = await request<Boot>('/api/v1/bootstrap');
                if (boot && snapshot.revision >= bootstrapRevision && pauseChanged(boot.bases, snapshot.bases || []))
                    await refresh(true, snapshot);
            } catch {
                refreshNeeded = true;
                showRefreshBanner();
            }
        }, 120);
    });
    source.addEventListener('revision', e => {
        const rev = Number((e as MessageEvent).data);
        if (!boot || !Number.isFinite(rev) || rev <= boot.revision || rev <= projectRevision) return;
        latestRevision = Math.max(latestRevision, rev);
        if(guild && (pageName==='decisions'||pageName==='attention'||pageName==='sources')){
            // Refresh the inbox in place. Replacing the whole page would lose drafts.
            window.dispatchEvent(new Event('guild-refresh-activity'));
            window.dispatchEvent(new Event('decision-records-changed'));
            return;
        }
        refreshNeeded = true;
        clearTimeout(liveTimer);
        const update = () => {
            if (!boot || !refreshNeeded) return;
            if (pendingEdits() || root.querySelector('.guild-ui details[open]') || document.hidden || root.querySelector('[data-content] :focus, [data-search]:focus') || selected.size) {
                showRefreshBanner();
                liveTimer = window.setTimeout(update, 1000);
                return;
            }
            void refresh(true);
        };
        liveTimer = window.setTimeout(update, 250);
    });
}
function oauthLoginIntent(): string | undefined {
    const [path, query = ''] = location.hash.slice(1).split('?', 2);
    if (path !== 'oauth-login') return;
    const intent = new URLSearchParams(query).get('intent');
    return intent && /^[A-Za-z0-9_-]{1,256}$/.test(intent) ? intent : undefined;
}
function oauthLocalLogin(): boolean {
    return !!oauthLoginIntent() && new URLSearchParams(location.hash.split('?')[1] || '').get('local') === '1';
}
function resumeOAuthLogin(): boolean {
    const intent = oauthLoginIntent();
    if (!intent) return false;
    renderLogin(true);
    location.assign('/oauth/authorize/resume?intent=' + encodeURIComponent(intent));
    return true;
}
function loginMarkup(reauth = false): string { return `<div class="form-error" role="alert" hidden></div><form class="login-form" data-login><label class="field"><span>Email address</span><input type="email" name="email" required autocomplete="username" value="${esc(reauth ? boot?.user.email : '')}" placeholder="you@company.com"></label><label class="field"><span>Password</span><input type="password" name="password" required autocomplete="current-password"></label><label class="field"><span>Authenticator / recovery code · when enabled</span><input name="code" autocomplete="one-time-code" maxlength="80" placeholder="Enter code if MFA is enabled"></label><button class="btn primary" type="submit">${icon('arrow')}<span>${reauth ? 'Unlock workspace' : 'Sign in to your workspace'}</span></button></form><p class="login-note">Credentials are provisioned by your workspace administrator. No account or payment with Dayguild is required.</p>`; }
function bindLogin(container: HTMLElement, done: () => Promise<void>): void { const form = $<HTMLFormElement>('[data-login]', container); form.addEventListener('submit', async (e) => { e.preventDefault(); if (!form.reportValidity())
    return; const btn = $<HTMLButtonElement>('[type=submit]', form); if (btn.disabled)
    return; btn.disabled = true; const err = $<HTMLElement>('.form-error', container); err.hidden = true; try {
    await login(value(form, 'email'), String(new FormData(form).get('password') || ''),value(form,'code'));
    await done();
}
catch (e) {
    err.textContent = errorMessage(e);
    err.hidden = false;
}
finally {
    btn.disabled = false;
} }); }
function renderLogin(loading = false): void {
    if(guildMode){ssoEntry(root);return;}
    const connecting = !!oauthLoginIntent();
    controller?.abort();
    source?.close();
    root.innerHTML = `<main class="login-screen"><section class="login-story"><div class="brand"><span class="brand-mark"><img src="/assets/dayguild-mark.svg" alt=""></span><span class="brand-name">Dayguild</span></div><div class="login-message"><span class="login-kicker">PEOPLE. AGENTS. SHARED PURPOSE.</span><h1>One workspace<br>for people<br>and agents.</h1><p>Bring your projects, people and agents together.<br>Keep every layer of work connected.</p><img class="login-sculpture" src="/assets/dayguild-mark.svg" alt="Dayguild sun"><div class="login-features"><span>${icon('table')} One base, every perspective</span><span>${icon('users')} Real resource capacity</span><span>${icon('shield')} Self-hosted. Open source.</span></div></div><div class="login-story-footer">DAYGUILD <span>Portfolio · Product · Project · Delivery</span></div></section><section class="login-form-wrap"><div class="login-box"><div class="login-mobile-brand"><img src="/assets/dayguild-mark.svg" alt=""> Dayguild</div><h2>${connecting ? (loading ? 'Preparing your connection' : 'Sign in to connect Dayguild') : 'Welcome to your workspace'}</h2><p class="login-subtitle">${connecting ? 'Next, review the requested permissions and choose whether to connect your workspace.' : 'Sign in to pick up where your team left off.'}</p>${loading ? '<div class="oauth-login-status" role="status" aria-live="polite"><span class="oauth-login-dot" aria-hidden="true"></span>Opening permission review…</div>' : loginMarkup()}${loading ? '' : '<button type="button" class="btn identity-forgot" data-forgot>Forgot password?</button>'}</div><small class="login-privacy">Your data stays on your own infrastructure. <a href="/site">Explore Dayguild ↗</a></small></section></main>`;
    if (loading) return;
    bindLogin(root, async () => { if (!resumeOAuthLogin()) await initialize(); });
    $('[data-forgot]',root).addEventListener('click',()=>{boot=undefined;identityEntry(root,'#forgot',renderLogin);});
}
async function reauthenticate(): Promise<void> {
    if (reauthenticating || initializing)
        return;
    if (!boot) {
        renderLogin();
        return;
    }
    reauthenticating = true;
    const previousUserId = boot.user.id;
    controller?.abort();
    ++sequence;
    source?.close();
    const d = dialog('Your session has expired', `<p style="margin-bottom:18px">Sign in again to continue. Open editors and unsaved changes have been preserved.</p>${loginMarkup(true)}`);
    $('[data-close]', d.el).remove();
    d.el.addEventListener('cancel', e => e.preventDefault());
    bindLogin(d.body, async () => {
        await loadBoot();
        d.close();
        reauthenticating = false;
        if (boot!.user.id !== previousUserId) {
            // A different identity must never inherit another user's editors or data.
            document.querySelectorAll<HTMLDialogElement>('dialog').forEach(editor => {
                editor.close();
                editor.remove();
            });
            selected.clear();
            collapsed.clear();
            queryResult = undefined;
            viewDirty = false;
            routeKey = '';
            setContext();
            drawShell();
            await route();
        } else if (!editing()) {
            // Re-read security status and all other server state after re-login.
            // In particular, MFA enrollment revokes the session while this page
            // still displays its pre-enrollment status.
            await refresh(true);
        } else {
            drawSidebar();
            refreshNeeded = true;
            showRefreshBanner();
        }
        connectEvents();
        toast(editing() ? 'Session restored. Your edits are still here.' : 'Session restored. Workspace refreshed.');
    });
}
async function initialize(): Promise<void> { initializing = true; try {
    await loadBoot();
    routeKey = '';
    setContext();
    drawShell();
    await route();
    connectEvents();
}
finally {
    initializing = false;
} }
window.addEventListener('hashchange', () => { if(guildMode){if(captureConnect()&&guild)resumeConnect();if(boot)void route().catch(e=>toast(errorMessage(e),'error'));return;} if (oauthLoginIntent()) { if (oauthLocalLogin()) { renderLogin(); return; } renderLogin(true); void session().then(() => { resumeOAuthLogin(); }).catch(() => renderLogin()); return; } if (workspaceEntry(root,location.hash)) { workspaceBridgeActive=true; controller?.abort(); source?.close(); boot=undefined; return; } if(workspaceBridgeActive){workspaceBridgeActive=false; location.reload(); return;} if (identityEntry(root,location.hash,renderLogin)) { controller?.abort(); source?.close(); boot=undefined; return; } void route().catch(e => toast(errorMessage(e), 'error')); });
window.addEventListener('session-expired', () => { if(guildMode){source?.close();controller?.abort();boot=undefined;$('#dialogs').replaceChildren();ssoEntry(root);return;} if(!workspaceBridgeActive) void reauthenticate(); });
window.addEventListener('beforeunload', e => { if (unsafeDraft()) {
    e.preventDefault();
    e.returnValue = '';
} });
window.addEventListener('keydown', e => {
    if (!boot)
        return;
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        if (!editing())
            commandPalette();
        return;
    }
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
        const forms = [...document.querySelectorAll<HTMLFormElement>('dialog[open] form')];
        if (forms.length) {
            e.preventDefault();
            forms.at(-1)!.requestSubmit();
        }
        return;
    }
    if (e.key === 'Tab' && !editing() && root.querySelector('.app-shell.menu-open') && matchMedia('(max-width:700px)').matches) {
        const targets = [...root.querySelectorAll<HTMLElement>('.sidebar button, .sidebar a[href]')].filter(el => !el.hasAttribute('disabled'));
        const first = targets[0], last = targets.at(-1);
        if (first && last && ((e.shiftKey && document.activeElement === first) || (!e.shiftKey && document.activeElement === last))) {
            e.preventDefault();
            (e.shiftKey ? last : first).focus();
        }
    }
    if (e.key === 'Escape' && !editing()) {
        closeNavigation();
        return;
    }
    if (editing() || e.metaKey || e.ctrlKey || e.altKey || (e.target as Element).matches('input,textarea,select,[contenteditable=true]'))
        return;
    if (e.key.toLowerCase() === 'n') {
        e.preventDefault();
        void addItem();
    }
    if (e.key === '/') {
        const input = root.querySelector<HTMLInputElement>('[data-search]');
        if (input) {
            e.preventDefault();
            input.focus();
        }
    }
});
window.addEventListener('online', () => { if (boot) {
    connectEvents();
    refreshNeeded = true;
    showRefreshBanner();
} });
matchMedia('(max-width:700px)').addEventListener('change', syncNavigation);
matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => applyTheme());
applyTheme();
void (async () => {
    try {
        captureConnect();
        await detectGuild();
        if(guildMode) {
            if(!guild){ssoEntry(root);return;}
            Object.assign(pageTitles,guildPages);
            const principal=await session();
            if(principal.id!==guild.userId || principal.reviewerProjectId!==guild.reviewerProjectId ||
                !!principal.sourceAccess!==!!guild.sourceAccess) throw new Error('Membership changed while opening this Guild.');
            if (guild.reviewerProjectId) {
                // Reviewers never bootstrap the full workspace, subscribe to
                // Guild changes, or activate runner or native push features.
                clearConnect();
                const {mountReviewer}=await import('./reviewer.js');
                controller=new AbortController();
                mountReviewer(root,guild,controller.signal,()=>action('logout'));
                return;
            }
            resumeConnect();
            if (resumeOAuthLogin()) return;
            nativeReady(guild.userId);
            await initialize();
            watchGuild();
            return;
        }
    } catch (error) {
        if (error instanceof ApiError && error.status===401) ssoEntry(root);
        else root.innerHTML='<main class="initial"><h1>Dayguild</h1><p>Unable to open the workspace.</p><a class="btn" href="/">Try again</a></main>';
        return;
    }
    if (oauthLocalLogin()) { renderLogin(); return; } if(workspaceEntry(root,location.hash)){workspaceBridgeActive=true;return;} if(identityEntry(root,location.hash,renderLogin))return; initializing = true; try {
    if (oauthLoginIntent()) renderLogin(true);
    await session();
    if (!resumeOAuthLogin()) await initialize();
}
catch (e) {
    if (e instanceof ApiError && e.status === 401)
        renderLogin();
    else {
        renderLogin();
        const err = $<HTMLElement>('.form-error', root);
        err.textContent = errorMessage(e);
        err.hidden = false;
    }
}
finally {
    initializing = false;
} })();
