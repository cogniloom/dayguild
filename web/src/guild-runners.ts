import type {Guild,RunnerFeatures,RunnerReport} from './guild-state.js';
import {esc} from './ui.js';

const platforms=new Map([
    ['linux-amd64','Linux · x86-64'],['darwin-arm64','macOS · Apple silicon'],
    ['windows-amd64','Windows · x64'],['windows-arm64','Windows · ARM64']
]);
const name=(r:RunnerReport)=>'Runner '+r.pairing;
const identity=(r:RunnerReport)=>[name(r),platforms.get(r.platform||'')||r.platform,r.installationHint?.slice(0,8)].filter(Boolean).join(' · ');
const available=(r:RunnerReport)=>r.online&&r.connected;
const healthy=(r:{recovery?:string})=>r.recovery!=='unavailable';
const ready=(r:RunnerReport)=>available(r)&&healthy(r)&&r.autonomy;

// The server checks every pairing. The last worker to call home need not be
// the worker that can take a delegated task.
export function autonomyReady(g:Guild) {
    const a=g.assistant;
    return g.autonomousRunner??g.runnerReports?.some(ready)??!!(a.connected&&a.online&&a.autonomy&&healthy(a));
}

export function delegationWarning(g:Guild) {
    const a=g.assistant;
    if(!a.paired||a.mode!=='byos'||!a.connected)return 'Connect a personal runner to enable delegation.';
    if(autonomyReady(g))return '';
    const runners=g.runnerReports||[];
    const offline=runners.find(r=>!r.online&&r.connected&&r.autonomy&&healthy(r));
    if(offline)return name(offline)+' has autonomy on but is offline. Open Dayguild Connect on that computer.';
    const unsigned=runners.find(r=>r.online&&!r.connected&&r.autonomy&&healthy(r));
    if(unsigned)return name(unsigned)+' needs sign-in. Choose Sign in with ChatGPT under Connect Codex.';
    if(!a.online||runners.length&&!runners.some(available))return 'Open Dayguild Connect on a signed-in computer to resume delegated work.';
    if(runners.length?!runners.some(r=>available(r)&&healthy(r)):!healthy(a))
        return 'Repair Dayguild Connect on a signed-in computer to resume delegated work.';
    return 'Delegated work needs autonomy on an online, signed-in runner. Turn it on in Dayguild Connect.';
}

function runnerState(r:RunnerReport) {
    if(!r.online)return 'Offline';
    if(!r.connected)return 'Online · Needs ChatGPT sign-in';
    if(!healthy(r))return 'Online · Connect needs repair';
    if(r.autonomy)return 'Ready for delegation';
    return r.parallelism?'Online · Autonomy off':'Online · Execution not reported';
}

export function defaultsScope(g:Guild) {
    const runners=g.runnerReports;
    if(g.assistant.mode!=='byos'||!runners?.length)return '';
    return `<div class="g-scope">
        <p>These defaults apply to all your runners in this Guild. Each computer has its own sign-in, tools, session limit and autonomy setting.</p>
        ${runners.map(r=>`<div class="g-line" data-panel="defaults-${esc(r.pairing)}">
            <strong>${esc(identity(r))}</strong><small class="${ready(r)?'g-ready':''}">${runnerState(r)}</small></div>`).join('')}
        <div class="g-line"><a href="#hosts">Compare installations</a>${runners.some(r=>!r.connected)?'<a href="#codex">Manage sign-ins</a>':''}</div>
    </div>`;
}

function runnerHeading(r:RunnerReport) {
    const status=!r.online?'Offline':r.connected?'Online · Signed in':'Online · Needs sign-in';
    return `<div class="g-line"><strong>${esc(identity(r))}</strong><small class="${available(r)?'g-ready':''}">${status}</small></div>`;
}

function signInHint(r:RunnerReport) {
    return r.connected?'':`<p>${r.online?'':'Open Connect on this computer. '}Choose <strong>Sign in with ChatGPT</strong> under Connect Codex. Other signed-in runners stay connected.</p>`;
}

const categories=[
    ['skills','Skills','skills/list','enabledSkills'],
    ['hooks','Hooks','hooks/list','enabledHooks'],
    ['plugins','Plugins','plugin/installed','enabledPlugins'],
    ['apps','Apps','app/installed','callableApps'],
    ['mcp','Model Context Protocol servers','mcpServerStatus/list'],
    ['profiles','Profiles','permissionProfile/list'],
    ['providers','Model providers','modelProvider/list'],
    ['features','Features','experimentalFeature/list'],
    ['warnings','Warnings','']
] as const;

export function toolInventory(f:RunnerFeatures) {
    return `<div class="g-inventory">${categories.map(([key,label,method,field])=>{
        const names=f[key];
        const unavailable=f.warnings?.includes(method+' unavailable');
        const limited=f.warnings?.includes(method+' shows a limited selection');
        // Names are a bounded preview and can include disabled entries.
        const count=field&&f.countsReported?(f[field]??0):undefined;
        const known=count!==undefined&&Number.isSafeInteger(count)&&count>=0;
        const value=unavailable?'Unknown':known?count+(key==='apps'?' callable':' enabled'):
            names?.length?names.length+' listed':names?'None listed':'Unknown';
        if(!names?.length&&!field&&key!=='mcp'&&!unavailable&&!limited)return '';
        if(!names?.length)return `<div>${label} · ${value}</div>`;
        return `<details data-panel="${key}"><summary>${label} · ${value}</summary>
            ${limited||known&&count>names.length?'<small>Only some names are listed.</small>':''}
            <ul>${names.map(item=>`<li>${esc(item)}</li>`).join('')}</ul></details>`;
    }).join('')}</div>`;
}

function checkedAt(seconds?:number) {
    if(!seconds||seconds<0)return '';
    const date=new Date(seconds*1000);
    if(!Number.isFinite(+date))return '';
    const minutes=Math.floor((Date.now()-date.getTime())/60000);
    const age=minutes>=1440?date.toLocaleDateString():minutes>=60?Math.floor(minutes/60)+' h ago':
        minutes>=1?minutes+' min ago':'just now';
    return `<time datetime="${date.toISOString()}" title="${esc(date.toLocaleString())}">Checked ${esc(age)}</time>`;
}

function toolsForRunner(r:RunnerReport) {
    const f=r.connected?r.features:undefined;
    const versions=[r.version&&'Connect '+r.version,r.codexVersion&&'Codex '+r.codexVersion].filter(v=>v&&!f?.version?.includes(v));
    const stamp=[...versions.map(esc),esc(f?.version),f&&checkedAt(r.discoveredAt)].filter(Boolean).join(' · ');
    return `<section class="g-runner-report" data-panel="tools-${esc(r.pairing)}" data-runner-pairing="${esc(r.pairing)}" aria-label="${esc(name(r))} tools">
        ${runnerHeading(r)}
        ${stamp?`<small>${stamp}</small>`:''}
        ${r.connected?'':'<p>Sign in to discover tools on this runner.</p>'}
        ${r.pending?'<small role="status">Waiting for a new tool report…</small>':''}
        ${!r.connected?'':!f?r.pending?'':'<p>Tools unknown. No current report from this runner.</p>':
            r.online?toolInventory(f):`<details data-panel="last-report"><summary>Last tool report · currently offline</summary>${toolInventory(f)}</details>`}
    </section>`;
}

export function discovery(g:Guild) {
    const a=g.assistant;
    const reports=a.mode==='byos'?g.runnerReports:undefined;
    const online=reports?reports.some(available):a.online&&a.connected;
    const pending=reports?.every(r=>!available(r)||r.pending);
    const button=online?`<button type="button" class="btn" data-guild-action="discover" ${pending?'aria-busy="true" disabled':''}>Discover runner tools</button>`:'';
    const intro=a.mode==='byos'?'Discovery checks all online, signed-in runners. Sessions use the tools allowed by their Codex profile and permissions.':'Discovery checks your hosted runner. Tools may require setup or authorization.';
    // A legacy member-wide report cannot be attributed to an installation.
    const report=reports?reports.map(toolsForRunner).join(''):a.features?.version?
        `<small>Last report · ${esc(a.features.version)}</small>${toolInventory(a.features)}`:'';
    return `<div class="g-line"><h2>Runner tools</h2>${button}</div>
        <p>${intro}</p>
        ${!online&&!reports?.length?'<small>Connect a runner to discover tools.</small>':''}
        ${report}`;
}

export function executionStatus(g:Guild) {
    const a=g.assistant;
    const reports=g.runnerReports;
    const intro=autonomyReady(g)?'Dawn checks stalled tasks. Independent QA verifies submissions before closure.':delegationWarning(g);
    const runners:RunnerReport[]=reports??[{pairing:1,online:a.online,connected:a.connected,parallelism:a.parallelism||0,autonomy:!!a.autonomy,recovery:a.recovery}];
    return `<p>${esc(intro)}</p>${runners.map(r=>{
        const n=r.parallelism;
        const execution=n>0?`<strong>Approve for me</strong> · ${n===1?'1 session':'Up to '+esc(n)+' sessions'}`:'Project execution not reported';
        return `<section class="g-runner-report" data-panel="execution-${esc(r.pairing)}">
            ${runnerHeading(r)}
            <p>${r.online?'':'Last reported · '}${execution}${n||r.autonomy?' · Autonomy '+(r.autonomy?'on':'off'):''}</p>
            ${r.recovery==='unavailable'?'<p role="alert">Connect needs repair. Reinstall Connect on this computer.</p>':
                r.recovery==='ready'&&available(r)?'<small>Automatic recovery ready</small>':''}
            ${signInHint(r)}
        </section>`;
    }).join('')}`;
}
