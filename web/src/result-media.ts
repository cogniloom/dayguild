import { request } from './api.js';
import { $, errorMessage, esc, icon, option, toast } from './ui.js';

export interface PublishedFile {
    id:string; name:string; kind:'image'|'video'|'audio'|'diff'|'source'|'build';
    label?:string; size:number; sha256:string; verified?:boolean;
}

export function mediaURL(raw:string, endpoint=false):string {
    const url=new URL(raw);
    if(url.protocol!=='https:' || url.username || url.password || url.port || url.hash ||
        !/^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.workers\.dev$/.test(url.hostname) ||
        (endpoint && raw!==url.origin && raw!==url.origin+'/')) {
        throw new Error('Use an HTTPS Worker address like https://review.example.workers.dev.');
    }
    return endpoint ? url.origin : url.href;
}

export function fileSize(bytes:number) {
    const unit=Math.min(4,Math.floor(Math.log(Math.max(bytes,1))/Math.log(1024)));
    return (bytes/1024**unit).toLocaleString(undefined,{maximumFractionDigits:1})+' '+['B','KiB','MiB','GiB','TiB'][unit];
}
export function timecode(seconds:number) {
    return Math.floor(seconds/60)+':'+String(Math.floor(seconds%60)).padStart(2,'0');
}
function fileTitle(f:PublishedFile) {return f.label || f.name;}

export function fileRows(files:PublishedFile[]) {
    return files.map(f=>{
        const archive=f.kind==='build'||f.kind==='source';
        const label=f.kind==='build'?(f.verified?'Verified build':'Unverified build'):f.kind==='source'?'Source files':f.kind;
        return `<div class="pr-file">
            <div class="pr-file-name"><strong>${esc(fileTitle(f))}</strong>
                <small>${esc(label)} · ${fileSize(f.size)}${f.label?' · '+esc(f.name):''}</small>
                <details><summary>SHA-256</summary><code>${esc(f.sha256)}</code></details>
            </div>
            <div class="button-group">
                ${archive?'':`<button class="btn small" type="button" data-open-file="${esc(f.id)}">${icon(f.kind==='audio'||f.kind==='video'?'play':'eye')}Preview</button>`}
                ${f.kind==='build'&&!f.verified?'':`<button class="btn small" type="button" data-download="${esc(f.id)}">${icon('download')}Download</button>`}
            </div></div>`;
    }).join('');
}

// Download and playback use short grants directly against the project's
// storage. Neither the grant nor any file content is persisted by the app.
async function grant(id:string,fileId:string,download:boolean,signal:AbortSignal) {
    const link=await request<{url:string;expiresAt:string}>('/guild/results/open','POST',{id,fileId,download},signal);
    return {src:mediaURL(link.url),expires:Date.parse(link.expiresAt)};
}
async function previewDiff(src:string,file:PublishedFile,signal:AbortSignal) {
    const max=512*1024;
    if(file.size>max)throw new Error('Download this diff to read it. In-browser previews support up to 512 KiB.');
    const res=await fetch(src,{signal,credentials:'omit',cache:'no-store',redirect:'error',referrerPolicy:'no-referrer'});
    if(!res.ok||!res.body)throw new Error('This diff is unavailable. Try opening the file again.');
    const reader=res.body.getReader(), decoder=new TextDecoder();
    let text='', bytes=0;
    for(;;){
        const {done,value}=await reader.read();
        if(done)break;
        bytes+=value.length;
        if(bytes>max){await reader.cancel();throw new Error('Diff too large to preview.');}
        text+=decoder.decode(value,{stream:true});
    }
    return text+decoder.decode();
}

export function mountMedia(root:HTMLElement,id:string,files:PublishedFile[],signal:AbortSignal) {
    const pane=$<HTMLElement>('[data-preview]',root);
    const gallery=files.filter(f=>f.kind==='image'||f.kind==='video'||f.kind==='audio');
    let showing:PublishedFile|undefined, active:AbortController|undefined;
    const find=(fileId?:string)=>files.find(f=>f.id===fileId);
    function stop(){
        active?.abort();
        pane.querySelectorAll('audio,video').forEach(el=>{
            const media=el as HTMLMediaElement;
            media.pause(); media.removeAttribute('src'); media.load();
        });
        pane.replaceChildren();
        pane.hidden=true;
        showing=undefined;
    }
    signal.addEventListener('abort',stop,{once:true});
    function position(){
        const media=pane.querySelector<HTMLMediaElement>('video,audio');
        return {file:showing,seconds:media?Math.round(media.currentTime*100)/100:undefined};
    }
    async function show(file:PublishedFile,seconds=0,resume=false,renew=true){
        stop();
        active=new AbortController();
        const playback=active.signal;
        showing=file;
        pane.hidden=false;
        const alternates=files.filter(f=>f.kind===file.kind&&f.id!==file.id);
        const compare=file.kind==='image'?'Compare with':file.kind==='audio'?'Switch at the same time':'';
        const index=gallery.indexOf(file);
        const browse=index>=0&&gallery.length>1;
        pane.innerHTML=`<div class="pr-line"><strong>${esc(fileTitle(file))}</strong>
            <div class="button-group">
                ${browse?`<button type="button" class="btn small" data-prev aria-label="Previous file">${icon('back')}</button>
                <small>${index+1} / ${gallery.length}</small>
                <button type="button" class="btn small" data-next aria-label="Next file">${icon('arrow')}</button>`:''}
                <button type="button" class="btn small ghost" data-stop-preview>Close preview</button></div></div>
            <div class="pr-player"><div data-primary role="status">Opening…</div><div data-compare-view hidden></div></div>
            <div class="pr-line" data-tools>
                ${file.kind==='image'?'<button type="button" class="btn small" data-zoom>Actual size</button>':''}
                ${compare&&alternates.length?`<label>${compare}<select data-compare>${option('','Choose a file')}${alternates.map(f=>option(f.id,fileTitle(f))).join('')}</select></label>`:''}
                <button type="button" class="btn small" data-renew>Refresh link</button>
            </div>`;
        const comment=root.querySelector<HTMLButtonElement>('[data-review=comment]');
        if(comment){
            const pin=document.createElement('button');
            pin.type='button';
            pin.textContent='Comment here';
            pin.className='btn small';
            pin.onclick=()=>comment.click();
            $('[data-tools]',pane).prepend(pin);
        }
        pane.scrollIntoView({block:'start'});
        const main=$<HTMLElement>('[data-primary]',pane);
        const second=$<HTMLElement>('[data-compare-view]',pane);
        if(browse){
            $('[data-prev]',pane).onclick=()=>void show(gallery[(index+gallery.length-1)%gallery.length]);
            $('[data-next]',pane).onclick=()=>void show(gallery[(index+1)%gallery.length]);
        }
        $('[data-stop-preview]',pane).onclick=stop;
        $('[data-renew]',pane).onclick=()=>void show(file,position().seconds);
        const describe=(node:HTMLElement,msg:string)=>{if(!playback.aborted)node.textContent=msg;};
        const zoom=pane.querySelector<HTMLButtonElement>('[data-zoom]');
        if(zoom)zoom.onclick=()=>{zoom.textContent=main.classList.toggle('pr-zoomed')?'Fit image':'Actual size';second.classList.toggle('pr-zoomed',main.classList.contains('pr-zoomed'));};
        const addImage=(node:HTMLElement,f:PublishedFile,url:string)=>{
            const image=new Image();
            image.alt=fileTitle(f);
            image.referrerPolicy='no-referrer';
            image.onerror=()=>describe(node,'Image unavailable. Refresh the link or download the file.');
            image.src=url;
            node.replaceChildren(image);
        };
        const selection=pane.querySelector<HTMLSelectElement>('[data-compare]');
        if(selection)selection.onchange=async()=>{
            const other=find(selection.value);
            second.hidden=!other;
            if(!other){second.replaceChildren();return;}
            if(file.kind==='audio'){
                const player=main.querySelector('audio');
                return show(other,player?.currentTime,!!player&&!player.paused);
            }
            second.textContent='Opening…';
            try {
                const {src}=await grant(id,other.id,false,playback);
                if(!playback.aborted&&selection.value===other.id)addImage(second,other,src);
            } catch(e){if(selection.value===other.id)describe(second,errorMessage(e));}
        };
        try {
            const {src,expires}=await grant(id,file.id,false,playback);
            if(playback.aborted)return;
            if(file.kind==='image')addImage(main,file,src);
            if(file.kind==='diff'){
                const pre=document.createElement('pre');
                pre.textContent=await previewDiff(src,file,playback);
                if(!playback.aborted)main.replaceChildren(pre);
            }
            if(file.kind==='video'||file.kind==='audio'){
                const player=document.createElement(file.kind);
                player.controls=true;
                player.preload='metadata';
                if(player instanceof HTMLVideoElement)player.playsInline=true;
                player.onloadedmetadata=()=>{
                    if(seconds)player.currentTime=Math.min(player.duration,seconds);
                    if(resume)void player.play().catch(()=>{ /* Browser requires another gesture. */ });
                };
                player.onerror=()=>{
                    if(playback.aborted)return;
                    if(renew&&Date.now()>=expires)void show(file,player.currentTime,!player.paused,false);
                    else describe(main,'Playback failed. Refresh the link or download the file.');
                };
                player.src=src;
                main.replaceChildren(player);
            }
        } catch(e){describe(main,errorMessage(e));}
    }
    root.addEventListener('click',async event=>{
        const button=(event.target as Element).closest<HTMLButtonElement>('[data-open-file],[data-download]');
        if(!button)return;
        const file=find(button.dataset.openFile||button.dataset.download);
        if(!file)return;
        if(!button.dataset.download){
            if(file.kind!=='source'&&file.kind!=='build')void show(file,Number(button.dataset.seconds)||0);
            return;
        }
        button.disabled=true;
        try{
            const {src}=await grant(id,file.id,true,signal);
            if(signal.aborted)return;
            const a=document.createElement('a');
            a.href=src;
            a.download=file.name;
            a.target='_blank';
            a.rel='noreferrer noopener';
            a.referrerPolicy='no-referrer';
            a.click();
        }catch(e){if(!signal.aborted)toast(errorMessage(e),'error');}
        finally{button.disabled=false;}
    },{signal});
    return position;
}
