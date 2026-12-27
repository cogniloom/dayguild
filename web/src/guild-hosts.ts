import { request } from './api.js';
import { patchLive } from './guild-runs.js';
import type { Guild } from './guild-state.js';
import { $, dialog, esc, icon } from './ui.js';

interface Host {
    pairing?:number;
    memberId:string;
    member:string;
    id:string;
    platform:string;
    version:string;
    online:boolean;
    lastSeen:number;
}
interface Inventory {
    guildId:string;
    userId:string;
    hosts:Host[];
    releases:Record<string,string>;
}

// Only link to a known package on this deployment. A host report is
// untrusted and must never supply a download path or a shell command.
const packages=[
    {platform:'linux-amd64',label:'Linux · x86-64',file:'linux-amd64.tar.gz',launcher:'Start Dayguild Connect'},
    {platform:'darwin-arm64',label:'macOS · Apple silicon',file:'darwin-arm64.zip',launcher:'Dayguild Connect.app'},
    {platform:'windows-amd64',label:'Windows · x64',file:'windows-amd64.zip',launcher:'Dayguild Connect.exe'},
    {platform:'windows-arm64',label:'Windows · ARM64',file:'windows-arm64.zip',launcher:'Dayguild Connect.exe'}
];

function compareVersions(installed:string,release:string) {
    const current=installed.split('.').map(Number);
    const target=release.split('.').map(Number);
    return current[0]-target[0] || current[1]-target[1] || current[2]-target[2];
}

export function hostRelease(h:Host,releases:Inventory['releases']) {
    const bundle=packages.find(p=>p.platform===h.platform);
    const version=bundle&&releases[bundle.file];
    const label=bundle?.label||h.platform||'Platform unknown';
    const order=version&&h.version?compareVersions(h.version,version):undefined;
    const update=order!==undefined&&order<0;
    const status=!h.version?'Not reported':!version?'No matching release':update?`${version} available`:
        order===0?'Up to date':'Newer than release';
    return {bundle,version,label,update,status};
}

const key=(h:Host)=>h.memberId+'-'+(h.pairing||0)+'-'+h.id;
const runner=(h:Host)=>h.pairing?'Runner '+h.pairing:'';
const shortId=(h:Host)=>h.id?h.id.slice(0,8):'ID unavailable';
const timeFormat=new Intl.DateTimeFormat(undefined,{dateStyle:'medium',timeStyle:'short'});

export function hostRows(data:Inventory,query:string,filter:string) {
    const term=query.trim().toLowerCase();
    const rows=data.hosts.map(h=>{
        const {label,update,status}=hostRelease(h,data.releases);
        if(filter==='online'&&!h.online || filter==='offline'&&h.online || filter==='update'&&!update ||
            filter==='unknown'&&h.version || term&&![h.member,h.id,h.platform,label,h.version,runner(h)].some(s=>s.toLowerCase().includes(term)))return '';
        const name=h.member+(h.memberId===data.userId?' (you)':'');
        const action=update?'Update':h.version||!Object.keys(data.releases).length?'Details':'Get Connect';
        const seen=h.lastSeen?timeFormat.format(new Date(h.lastSeen*1000)):'Awaiting first check-in';
        return `<tr data-id="${esc(key(h))}">
            <th scope="row"><div class="host-device"><span class="host-icon">${icon('monitor')}</span>
                <div><strong>${esc([runner(h),label].filter(Boolean).join(" · "))}</strong><small title="${esc(h.id)}">${esc(shortId(h))}</small></div></div></th>
            <td class="host-member">${esc(name)}</td>
            <td class="host-presence"><strong class="${h.online?'online':'offline'}">${h.online?'Online':'Offline'}</strong>
                <small>${esc(seen)}</small></td>
            <td class="host-version"><strong>${h.version?'v'+esc(h.version):'Unknown'}</strong>
                <small class="${update?'available':status==='Up to date'?'current':''}">${esc(status)}</small></td>
            <td class="host-action"><button type="button" class="btn small${update?' primary':''}" data-host="${esc(key(h))}"
                aria-label="${action} · ${esc(name)} · ${esc(runner(h)||label)} · ${esc(shortId(h))}">${update?icon('download'):''}${action}</button></td>
        </tr>`;
    }).join('');
    return rows;
}

export function hostDetails(h:Host,data:Inventory) {
    const {bundle,version,update,status}=hostRelease(h,data.releases);
    const candidates=packages.filter(p=>(!h.platform||p===bundle)&&data.releases[p.file]&&
        (!h.version||compareVersions(h.version,data.releases[p.file])<0));
    const links=candidates.map(p=>{
        const release=data.releases[p.file];
        return `<a class="btn primary" href="/guild/download/${p.file}?version=${encodeURIComponent(release)}" download>
            ${icon('download')}Download ${p.label} · v${esc(release)}</a>`;
    }).join('');
    return `<section class="host-details">
        ${h.pairing?`<strong>${esc(runner(h))}</strong>`:""}
        <p>${h.id?`Installation <code>${esc(h.id)}</code>`:'This worker has not reported its installation ID yet.'}</p>
        <p>${h.version?`Last reported version <strong>v${esc(h.version)}</strong>`:'Installed version unknown'}${version?` · Available <strong>v${esc(version)}</strong>`:''}</p>
        ${!links?`<p>${version?esc(status)+'.':'No verified package is available for this host. Contact the deployment administrator.'}</p>`:`
        <p>${h.memberId===data.userId?'Wait for active runs to finish on the selected host before updating it.':
            esc(h.member)+' needs to install the update on their computer when all active runs finish.'}
            Downloading a package leaves the running service unchanged.</p>
        ${!update?'<p>Check the system and installed version on the host before replacing Connect.</p>':''}
        <div class="host-downloads">${links}</div>
        <ol><li>Quit Studio and stop any foreground worker. Run <strong>Disable background service</strong> (formerly <strong>Disable start at login</strong>) if enabled. Keep the pairing.</li>
        <li><strong>Installer users</strong> should rerun the latest trusted installer for this deployment to update the <code>dayguild</code> command.
        <strong>Archive users</strong> should extract the full download into a new permanent folder and open <strong>${bundle?.launcher||'Dayguild Connect'}</strong> there.
        ${bundle?.platform==='linux-amd64'?'Or run <code>./dayguild-worker resume</code> there.':''}</li>
        <li>Return here and refresh. Check that the host is online and reports the new version.</li></ol>`}
        </section>`;
}

export function mountHosts(root:HTMLElement,g:Guild,signal:AbortSignal) {
    root.innerHTML=`<section class="host-list" aria-label="Dayguild Connect installations">
        <header><div><h2>${g.owner?'Guild installations':'My installations'}</h2><p data-host-count role="status">Checking hosts…</p></div>
        <button type="button" class="btn" data-refresh-hosts>${icon('refresh')}Refresh</button></header>
        <div class="host-tools" hidden>
            <label class="search-box">${icon('search')}<input type="search" aria-label="Search hosts" placeholder="Search by member, ID, system or version"></label>
            <select aria-label="Filter hosts"><option value="">All hosts</option><option value="online">Online</option>
                <option value="offline">Offline</option><option value="update">Update available</option><option value="unknown">Version unknown</option></select>
        </div>
        <p role="alert" hidden></p>
        <table aria-label="Connected hosts" hidden><thead><tr><th scope="col">Installation</th><th scope="col">Member</th>
            <th scope="col">Status &amp; last seen</th><th scope="col">Connect version</th><th scope="col">Action</th></tr></thead><tbody></tbody></table>
        <div class="empty-state" hidden></div>
        <footer><span>Match the ID with <code>dayguild version</code> or run the extracted worker with <code>--version</code>. Older installations may need an update to report their version.</span>
        <a href="#codex">Codex settings ${icon('arrow')}</a></footer>
    </section>`;
    const search=$<HTMLInputElement>('input',root);
    const filter=$<HTMLSelectElement>('select',root);
    const refresh=$<HTMLButtonElement>('[data-refresh-hosts]',root);
    const count=$('[data-host-count]',root);
    const table=$('table',root);
    const rows=$('tbody',root);
    const empty=$('.empty-state',root);
    const warning=$('[role=alert]',root);
    let data:Inventory|undefined;
    let timer:number;
    let details:{dialog:ReturnType<typeof dialog>; host:Host; html:string}|undefined;

    function render() {
        if(!data)return;
        const {hosts,releases}=data;
        const online=hosts.filter(h=>h.online).length;
        const updates=hosts.filter(h=>hostRelease(h,releases).update).length;
        const html=hostRows(data,search.value,filter.value);
        patchLive(rows,html);
        const shown=rows.childElementCount;
        const total=shown===hosts.length?String(shown):`${shown} of ${hosts.length}`;
        count.textContent=`${total} ${hosts.length===1?'host':'hosts'} · ${online} online · ${updates} ${updates===1?'update':'updates'} available`;
        $('.host-tools',root).hidden=!hosts.length;
        table.hidden=!shown;
        empty.hidden=!!shown;
        if(!shown)empty.innerHTML=hosts.length?`<h3>No matching hosts</h3><button type="button" class="btn" data-clear-hosts>Clear filters</button>`:
            `${icon('monitor')}<h3>No hosts paired yet</h3><p>Pair Dayguild Connect on a computer to see it here.</p><a class="btn primary" href="#codex">Connect Codex</a>`;
    }

    async function read() {
        if(signal.aborted||refresh.disabled||document.hidden)return;
        clearTimeout(timer);
        refresh.disabled=true;
        try {
            const next=await request<Inventory>('/guild/hosts','GET',undefined,signal);
            if(signal.aborted)return;
            if(next.guildId!==g.id||next.userId!==g.userId){
                location.reload();
                return;
            }
            if(details?.dialog.el.open){
                // Keep the dialog through heartbeats, but dismiss obsolete update links.
                const active=details;
                const current=next.hosts.find(h=>key(h)===key(active.host));
                if(!current||current.member!==active.host.member||hostDetails(current,next)!==active.html)active.dialog.close();
            }
            data=next;
            warning.hidden=true;
            render();
        } catch {
            if(signal.aborted)return;
            warning.hidden=false;
            warning.textContent=data?'Could not refresh. Host status may be out of date.':'Could not load hosts. Try refreshing.';
            if(!data)count.textContent='Hosts unavailable';
        } finally {
            refresh.disabled=false;
            if(!signal.aborted)timer=window.setTimeout(read,15000);
        }
    }

    search.addEventListener('input',render,{signal});
    filter.addEventListener('change',render,{signal});
    refresh.addEventListener('click',read,{signal});
    root.addEventListener('click',e=>{
        const button=(e.target as Element).closest('button');
        if(!button||!data)return;
        if(button.hasAttribute('data-clear-hosts')){
            search.value=filter.value='';
            render();
            search.focus();
            return;
        }
        const h=data.hosts.find(host=>key(host)===button.dataset.host);
        if(!h)return;
        const {label,update}=hostRelease(h,data.releases);
        const html=hostDetails(h,data);
        const d=dialog(update?'Update Dayguild Connect':'Dayguild Connect',html,{
            subtitle:h.member+' · '+label,
            footer:'<button type="button" class="btn" data-check-host>Refresh host status</button>'
        });
        details={dialog:d,host:h,html};
        $('[data-check-host]',d.footer).onclick=()=>{d.close();void read();};
    },{signal});
    document.addEventListener('visibilitychange',read,{signal});
    signal.addEventListener('abort',()=>{clearTimeout(timer);details?.dialog.close();},{once:true});
    void read();
}
