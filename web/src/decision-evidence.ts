import {command} from './api.js';
import {trustedUrl} from './guild-state.js';
import type {SharedView} from './shared-work-types.js';
import {activeBase,can,type ComputedRecord,type UIContext} from './types.js';
import {esc} from './ui.js';

// Only immutable app assets or raster bytes already provided to the reader
// can be image sources. Never use a Markdown link as a fetch destination.
const asset=/^\/api\/v1\/assets\/download\?id=([A-Za-z0-9_-]{1,100})$/;
const bundled=/^\/assets\/[A-Za-z0-9_-]+\.(?:png|webp)$/;
function raster(value:string){
    const data=/^data:image\/(png|jpeg|gif|webp);base64,([A-Za-z0-9+/]+={0,2})$/.exec(value);
    if(!data||data[2].length<16||data[2].length%4!==0)return false;
    const header=atob(data[2].slice(0,16));
    switch(data[1]){
        case 'png':return header.startsWith('\x89PNG\r\n\x1a\n');
        case 'jpeg':return header.startsWith('\xff\xd8\xff');
        case 'gif':return /^GIF8[79]a/.test(header);
        case 'webp':return header.startsWith('RIFF')&&header.slice(8)==='WEBP';
        default:return false;
    }
}

function canPreview(ctx:UIContext,r:ComputedRecord){
    return !r.archived&&ctx.boot.bases.some(b=>b.id===r.baseId&&activeBase(b))&&can(ctx,'documents.read',r.baseId);
}

// Only imported record context supports this small Markdown subset. Keep
// answers, choices, live approval requests and the original record literal.
export function decisionEvidence(ctx:UIContext,r:ComputedRecord,source:string){
    const previews:{id:string;alt:string}[]=[];
    let start=0,html='',count=0;
    for(const match of source.matchAll(/(!?)\[([^\[\]\r\n]{0,512})\]\(([^()\s<>"'\\\x00-\x1f]+)\)/g)){
        if(++count>32)break;
        const [raw,image,label,url]=match;
        const alt=label.trim()||(image?'Image':'Reference');
        const revision=asset.exec(url)?.[1];
        let content='';
        if(revision){
            if(canPreview(ctx,r)){
                if(image){
                    previews.push({id:revision,alt});
                    content='<button type="button" class="btn small" data-review-image>View image · '+esc(alt)+'</button>';
                }else content='<a href="'+esc(url)+'" download>'+esc(alt)+'</a>';
            }else content=esc(alt)+' (attachment unavailable)';
        }else if(image&&(bundled.test(url)||raster(url))){
            content='<img class="dg-evidence" loading="lazy" decoding="async" alt="'+esc(alt)+'" src="'+esc(url)+'">';
        }else if(/^https:\/\/[^/]/i.test(url)&&trustedUrl(url)){
            // External images are links with a local icon. Reading a private
            // card must never request a remote pixel or disclose its referrer.
            const external=new URL(url);
            const icon=image?'<img src="/assets/review-image.svg" width="18" height="18" alt="'+esc(alt)+'"> ':'';
            const title=image?'<span aria-hidden="true">'+esc(alt)+'</span> · Open image':esc(alt);
            content='<a class="dg-reference" target="_blank" rel="noopener noreferrer" href="'+esc(external.href)+'">'+
                icon+title+' <small>('+esc(external.host)+')</small></a>';
        }
        html+=esc(source.slice(start,match.index))+(content||esc(raw));
        start=match.index+raw.length;
    }
    return {html:html+esc(source.slice(start)),bind(root:HTMLElement,signal?:AbortSignal){
        if(!previews.length)return;
        root.querySelectorAll<HTMLButtonElement>('[data-review-image]').forEach((button,index)=>{
            const {id,alt}=previews[index];
            button.onclick=async()=>{
                button.disabled=true;
                button.textContent='Opening image…';
                try {
                    if(!canPreview(ctx,r))throw new Error();
                    const file=await command<SharedView>('assets.get',{id},signal);
                    if(signal?.aborted||!button.isConnected)return;
                    if(!canPreview(ctx,r)||file.id!==id||file.kind!=='assetRevision'||file.baseId!==r.baseId||
                        file.archived||!file.content||!raster(file.content))throw new Error();
                    const img=document.createElement('img');
                    img.className='dg-evidence';
                    img.alt=alt;
                    img.src=file.content;
                    button.replaceWith(img);
                }catch{
                    button.textContent='Image unavailable · '+alt;
                }
            };
        });
    }};
}
