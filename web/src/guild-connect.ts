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
const bundles=[
    ...windowsBundles,
    ['darwin-arm64.zip','macOS · Apple silicon'],
    ['linux-amd64.tar.gz','Linux · x86-64']
];
export function hasWindows(g:Guild) {
    return windowsBundles.some(([file])=>g.downloads?.includes(file));
}
export function windowsSetup(g:Guild) {
    if(!hasWindows(g))return '';
    return `<p><strong>Windows</strong> · Check Settings → System → About → System type to choose x64 or ARM64.
        Use Extract All, then open <strong>Dayguild Connect.exe</strong> in the extracted folder.
        This preview is unsigned. If Windows blocks it, leave security protections in place.</p>`;
}
export function downloads(g:Guild, manual=false) {
    // Use fixed filenames only. A server capability is never a URL.
    return bundles.map(([bundle,label])=>{
        if(manual&&bundle.startsWith('windows-'))return '';
        const file=manual?bundle.split('.')[0]:bundle;
        if(!g.downloads?.includes(file))return '';
        return `<a class="btn${manual?'':' primary'}" href="/guild/download/${file}" download="${manual?'dayguild-worker':file}">
            ${icon('download')}${label}</a>`;
    }).join('');
}
export function connectSetup(g:Guild) {
    const links=downloads(g);
    if(!links)return `<p>Dayguild Connect downloads are unavailable on this server. You can finish workspace setup and connect later.</p>`;
    return `<section class="g-stack g-connect">
        <h3>Download Dayguild Connect</h3>
        <p>Use your ChatGPT subscription on a computer you control. Keep the app open while Dawn works.</p>
        <div class="g-line">${links}</div>
        ${windowsSetup(g)}
        <ol><li>Extract the download and open Dayguild Connect.</li>
        <li>Compare the eight digits in the app and browser. Confirm only if both match.</li>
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
    if(g.assistant.paired)return card('<p>A runner is already paired. To replace it, cancel this request, unpair the existing runner in Codex and reopen Dayguild Connect.</p>');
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
        <p>By connecting, you authorize this computer to process your requests. OpenAI receives messages and task context. Dayguild receives results and temporary sign-in codes. Your computer keeps login and thread data.</p>
        <small>Requests use your ChatGPT allowance. Background assignments stay off until you enable them in Codex.</small>
        <button type="submit" class="btn primary">Authorize and connect</button></form>`);
}
export async function approveConnect(data:FormData) {
    const id=current;
    if(!validId.test(id)||!data.has('match'))throw new Error('Review the code and consent before pairing.');
    await request('/guild/link/approve','POST',{id,consent:true});
    if(current===id)clearConnect();
}
