import { request } from './api.js';
import { esc, icon } from './ui.js';
import type { Guild } from './guild-state.js';

// A request ID can only retrieve a comparison code. The app secret never
// enters the browser. Preserve only this ID across same-tab SSO.
const storageKey='dayguild.connect.request';
const validId=/^[a-f0-9]{32}$/;
let current='';
export function captureConnect():boolean {
    if(!location.hash.startsWith('#connect='))return false;
    const value=location.hash.slice('#connect='.length);
    history.replaceState(null,'','/#codex');
    current=validId.test(value)?value:'invalid';
    try {
        sessionStorage.removeItem(storageKey);
        if(validId.test(current))sessionStorage.setItem(storageKey,current);
    } catch { /* An already signed-in browser can continue in memory. */ }
    return true;
}
export function resumeConnect() {
    try {
        const saved=sessionStorage.getItem(storageKey);
        sessionStorage.removeItem(storageKey);
        if(!current&&saved&&validId.test(saved)&&!location.hash)current=saved;
    } catch { /* With storage disabled the user may reopen Connect after SSO. */ }
    if(current)history.replaceState(null,'','/#codex');
}
export function connectPending() {return !!current;}
export function clearConnect() {
    current='';
    try {sessionStorage.removeItem(storageKey);}catch { /* Storage is optional. */ }
}

const windowsBundles=[
    ['windows-amd64.zip','Windows · x64'],
    ['windows-arm64.zip','Windows · ARM64']
];
const unixBundles=[
    {file:'darwin-arm64.zip',label:'macOS · Apple silicon',shell:'Finder or Terminal',
        folder:'Dayguild Connect.app',launch:'"./Dayguild Connect.app/Contents/MacOS/dayguild-worker"',
        filename:'Dayguild-Connect-macOS.zip',extract:'/usr/bin/ditto -x -k Dayguild-Connect-macOS.zip .',
        desktop:'Double-click the ZIP in Finder, then open <strong>Dayguild Connect.app</strong>. This preview is unsigned. Approve installation of the background service as an administrator. If macOS blocks the app, leave Gatekeeper enabled.'},
    {file:'linux-amd64.tar.gz',label:'Linux · x86-64',shell:'Desktop or terminal',
        folder:'Dayguild Connect',launch:'"./Dayguild Connect/dayguild-worker"',
        filename:'Dayguild-Connect-Linux.tar.gz',extract:'tar -xzf Dayguild-Connect-Linux.tar.gz',
        desktop:'Extract the archive and open <strong>Start Dayguild Connect</strong> in the Dayguild Connect folder. Keep the files together. Connect uses systemd and enables lingering for your user so it can run after logout.'}
];

// Use fixed filenames only. A server capability is never a URL.
function download(file:string,label:string,filename=file) {
    return `<a class="btn${filename==='dayguild-worker'?'':' primary'}" href="/guild/download/${file}" download="${filename}">
        ${icon('download')}${label}</a>`;
}
export function standaloneDownloads(g:Guild) {
    return unixBundles.map(({file,label})=>{
        const name=file.split('.')[0];
        return g.downloads?.includes(name)?download(name,label,'dayguild-worker'):'';
    }).join('');
}
function platform(label:string,method:string,content:string) {
    return `<details class="g-platform"><summary>${label} <small>${method}</small></summary>
        <div class="g-stack">${content}</div></details>`;
}

function terminalInstall(item:typeof unixBundles[number],paired:boolean) {
    // Only the public app uses the production installer and profile.
    if(globalThis.location?.origin==='https://app.dayguild.com')return `
        <p><strong>Or install from the terminal</strong></p>
        <p>Start in an empty folder. Download and review the installer, then press Q to exit.</p>
        <pre>curl -fsS https://dayguild.com/install.sh -o install.sh &amp;&amp; less install.sh</pre>
        <p>If you trust the script, install and start Connect as your regular user, without sudo.</p>
        <pre>bash install.sh &amp;&amp; "$HOME/.local/bin/dayguild" ${paired?'resume':'--headless'}</pre>
        ${paired?'':`<p>Open the link printed in the terminal. To restart after pairing, run</p>
        <pre>"$HOME/.local/bin/dayguild" resume</pre>`}`;
    return `<p><strong>Terminal</strong> · Save the download in an empty folder. Open a terminal there and run</p>
        <pre>${item.extract} &amp;&amp;
${item.launch} ${paired?'resume':`connect ${esc(globalThis.location?.origin)} --headless`}</pre>
        ${paired?'':`<p>Open the printed link in your browser. To restart from the same folder, run</p>
        <pre>${item.launch} resume</pre>`}`;
}

export function platformSetup(g:Guild,paired=!!g.assistant?.paired) {
    const windows=windowsBundles.filter(([file])=>g.downloads?.includes(file));
    const win=windows.length?platform('Windows','File Explorer',`
        <p>Check Settings → System → About → System type to choose x64 or ARM64.</p>
        <div class="g-line">${windows.map(([file,label])=>download(file,label)).join('')}</div>
        <p>Use Extract All, then open <strong>Dayguild Connect.exe</strong> in the extracted folder.
        Connect registers a startup task, which may require administrator approval. This preview is unsigned. If Windows blocks it, leave security protections in place.</p>`):'';
    return win+unixBundles.filter(item=>g.downloads?.includes(item.file)).map(item=>
        platform(item.label,item.shell,`<div class="g-line">${download(item.file,item.label,item.filename)}</div>
        <p>${item.desktop}</p>${terminalInstall(item,paired)}`)).join('');
}

export function tokenSetup(g:Guild) {
    const origin=esc(location.origin);
    const windows=windowsBundles.some(([file])=>g.downloads?.includes(file));
    const unix=unixBundles.filter(item=>g.downloads?.includes(item.file));
    if(!windows&&!unix.length)return '';
    return `<p>Extract the Connect download without opening the app. Run the command for your system, check the address and type <strong>yes</strong>. Paste the token only at the hidden prompt.</p>
        ${windows?platform('Windows','PowerShell',`<p>Open PowerShell in the extracted folder.</p>
        <pre>&amp; ".\\Dayguild Connect.exe" pair ${origin}</pre>
        <p>To resume, reopen Dayguild Connect.exe.</p>`):''}
        ${unix.map(({label,launch,folder})=>platform(label,'Terminal',`
        <p>Open a terminal where you extracted the archive, one level above <strong>${folder}</strong>.</p>
        <pre>${launch} pair ${origin}</pre>
        <p>To resume later, run</p><pre>${launch} resume</pre>`)).join('')}
        <p>Wait for the background service to start. You can then close the terminal and return here to sign in with ChatGPT.</p>`;
}

export function connectSetup(g:Guild) {
    const platforms=platformSetup(g);
    if(!platforms)return `<p>Dayguild Connect downloads are unavailable on this server. You can finish workspace setup and connect later.</p>`;
    return `<section class="g-stack g-connect">
        <h3>Download Dayguild Connect</h3>
        <p>Choose your system. Connect includes Codex and uses your ChatGPT subscription. All agents can use your connected tools, including those in a matching local Codex profile.</p>
        <div class="g-platforms">${platforms}</div>
        <ol><li>Start Connect on a computer you control. Pairing installs a background service. Once it starts, you can close the terminal or SSH session.</li>
        <li>Compare the eight digits shown by Connect and your browser. Confirm only if both match.</li>
        <li>Follow the OpenAI link and enter the separate ChatGPT sign-in code.</li></ol>
        </section>`;
}
export async function connectReview(g:Guild,email:string,signal:AbortSignal) {
    const close='<button type="button" class="btn" data-guild-action="dismiss-link">Cancel and return to Codex</button>';
    const card=(content:string)=>`<article class="g-card g-connect"><div class="g-line"><span class="g-sun">${icon('sun')}</span><h2>Dayguild Connect</h2></div>
        <p>Signed in as <strong>${esc(email)}</strong> · ${esc(g.name)}</p>${content}${close}</article>
        <aside class="g-card"><h3>Wrong account or guild?</h3>
        <p>Cancel this request. Switch guilds or sign out and sign back in to the right account, then open Connect again.</p>
        <p>Never approve a request you didn’t start, even if someone sends you a matching code.</p></aside>`;
    if(g.assistant.paired&&g.assistant.mode!=='byos')return card('<p>Unpair your hosted API-key runner in Codex before connecting a personal computer.</p>');
    let code='';
    if(validId.test(current)){
        try {
            const info=await request<{code:string}>('/guild/link/info?id='+current,'GET',undefined,signal);
            if(typeof info.code==='string'&&/^\d{8}$/.test(info.code))code=info.code;
        } catch(error) {
            if(signal.aborted)throw error;
        }
    }
    if(!code)return card('<p role="alert">This request expired or is unavailable. Reopen Dayguild Connect on your computer to start a new one.</p>');
    return card(`<h3>Do these digits match the app?</h3>
        <strong class="g-device-code" aria-label="${code.split('').join(' ')}">${code.slice(0,4)} ${code.slice(4)}</strong>
        <p>If the digits differ, cancel now. This code is only for comparing your screens.</p>
        <form data-op="approve-link" autocomplete="off">
        <label class="g-check"><input name="match" required type="checkbox">I opened Connect and these codes match.</label>
        <p>By connecting, you authorize this computer to process your requests. Connect runs as a background service after logout and reboot. OpenAI receives messages and task context. Dayguild receives results and temporary sign-in codes. Your computer keeps login and thread data. All sessions, including background work and private briefs, can use your enabled apps, MCP servers, hooks, plugins and skills within their permissions. Connect uses the local Codex profile by default when your account and workspace match.</p>
        ${g.assistant.paired?`<p>This adds another runner. Your existing runners stay paired. Background work is ${g.pairBackground?'on':'off'} for this account and can be changed in Codex.</p>`:`
        <label class="g-check"><input name="pairBackground" type="checkbox" ${g.pairBackground!==false?'checked':''}>Allow background work on assignments</label>
        <small>Codex will use your ChatGPT allowance for new and existing open issues assigned to agents. You can turn this off in Codex settings.</small>`}
        <button type="submit" class="btn primary">Authorize and connect</button></form>`);
}
export async function approveConnect(data:FormData) {
    const id=current;
    if(!validId.test(id)||!data.has('match'))throw new Error('Review the code and consent before pairing.');
    await request('/guild/link/approve','POST',{id,consent:true,pairBackground:data.has('pairBackground')});
    if(current===id)clearConnect();
}
