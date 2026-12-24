import { request } from './api.js';
import { $, esc, field, input, icon, value, errorMessage } from './ui.js';

type Ticket = {email:string;name:string;workspaceName:string;existing:boolean;mfaRequired:boolean;kind:string;expiresAt:string;accessExpiresAt:string};
// Secrets stay in the fragment until captured in memory, never in a request URL,
// browser storage, analytics, logs or a Referrer header. Refresh requests a new link.
export function identityEntry(root:HTMLElement,hash:string,onSignIn:()=>void):boolean {
    const match=/^#(invite|recover)\/(it_[a-f0-9]{64})$/.exec(hash);
    if(hash!=='#forgot'&&!match&&!/^#(invite|recover)\//.test(hash))return false;
    history.replaceState(null,'',location.pathname+'#signin');
    document.title=(hash==='#forgot'?'Recover your account':match?.[1]==='invite'?'Accept your invitation':'Reset your password')+' · Dayguild';
    root.innerHTML=`<main class="identity-entry"><a class="identity-entry-brand" href="#signin">${icon('layers')}strata</a><section class="identity-entry-card" aria-live="polite"><div data-identity-entry><h1>Checking your link</h1><p>Verifying its workspace, expiry and permissions.</p></div><button type="button" class="btn identity-return" data-signin>${icon('back')}Return to sign in</button></section><p class="identity-entry-note">Tenant-local accounts. No third-party sign-in required.</p></main>`;
    $('[data-signin]',root).addEventListener('click',onSignIn);
    $('.identity-entry-brand',root).addEventListener('click',e=>{e.preventDefault();onSignIn();});
    const target=$<HTMLElement>('[data-identity-entry]',root);
    const form=(title:string,description:string,fields:string,label:string,fn:(f:HTMLFormElement)=>Promise<void>)=>{
        if(!target.isConnected)return;
        target.innerHTML=`<div class="identity-entry-icon">${icon('shield')}</div><h1>${esc(title)}</h1><p>${description}</p><form data-identity-form>${fields}<p class="form-error" role="alert" hidden></p><button type="submit" class="btn primary">${label}</button></form>`;
        const f=$<HTMLFormElement>('form',target);
        f.addEventListener('submit',async e=>{
            e.preventDefault();if(!f.reportValidity())return;
            const btn=$<HTMLButtonElement>('[type=submit]',f),err=$<HTMLElement>('.form-error',f);if(btn.disabled)return;btn.disabled=true;err.hidden=true;
            try{await fn(f);}catch(e){err.textContent=errorMessage(e);err.hidden=false;}finally{btn.disabled=false;}
        });
    };
    if(hash==='#forgot'){
        form('Recover your account','Enter your email address. Recovery links expire after 15 minutes; MFA remains required.',field('Email address',input('email','','email','required maxlength="255" autocomplete="email"')),'Send recovery email',async f=>{
            const receipt=await request<{message:string}>('/api/auth/recovery/request','POST',{email:value(f,'email')});
            if(target.isConnected)target.innerHTML=`<div class="identity-entry-icon">${icon('mail')}</div><h1>Check your inbox</h1><p role="status">${esc(receipt.message)}</p><p>Nothing changes until you use the link. Your existing password still works.</p>`;
        });return true;
    }
    if(!match){target.innerHTML='<h1>This link is invalid</h1><p>Use the full invitation or recovery link supplied by your workspace.</p>';return true;}
    const purpose=match[1],token=match[2];
    void(async()=>{
        const ticket=await request<Ticket>('/api/auth/identity/check','POST',{purpose,token});
        const current=purpose==='invite'&&ticket.existing;
        const passLabel=current?'Current password':'New password';
        const fields=`<div class="identity-recipient"><strong>${esc(ticket.name)}</strong><span>${esc(ticket.email)}</span><small>${esc(ticket.workspaceName)}</small></div>${field(passLabel,input('password','','password',`required minlength="16" maxlength="1024" autocomplete="${current?'current-password':'new-password'}"`))}${!current?field('Confirm new password',input('confirmPassword','','password','required minlength="16" maxlength="1024" autocomplete="new-password"')):''}${ticket.mfaRequired?field('Authenticator or recovery code',input('code','','text','required maxlength="80" autocomplete="one-time-code"')):''}`;
        form(purpose==='invite'?'Join your workspace':'Choose a new password',current?'You already have an account. Confirm your current password to accept this additional role.':purpose==='invite'?'Set your own password. Your access is limited to the base and role in this invitation.':'All sessions and API tokens will be revoked. Your MFA settings remain unchanged.',fields,purpose==='invite'?'Accept invitation':'Reset password',async f=>{
            const password=String(new FormData(f).get('password')||'');
            if(!current&&password!==String(new FormData(f).get('confirmPassword')||''))throw new Error('The passwords do not match.');
            await request('/api/auth/identity/complete','POST',{purpose,token,password,code:value(f,'code')});
            f.reset();
            if(target.isConnected)target.innerHTML=`<div class="identity-entry-icon">${icon('checkCircle')}</div><h1>${purpose==='invite'?'Invitation accepted':'Password changed'}</h1><p role="status">Sign in with your ${current?'existing':'new'} password${ticket.mfaRequired?' and a fresh authenticator or recovery code':''} to continue.</p>`;
        });
    })().catch(e=>{if(target.isConnected)target.innerHTML=`<h1>This link is unavailable</h1><p role="alert">${esc(errorMessage(e))}</p>`;});
    return true;
}
