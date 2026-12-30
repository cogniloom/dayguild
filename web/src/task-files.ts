export type TaskFile = {token:string, name:string, alt?:string, media:string, size:number, pixels:number};
type Draft = TaskFile & {data:string};
type FetchFile = (file:string)=>Promise<{data:string,files:TaskFile[]}>;
const limit = 1024*1024;
const reference = (token:string) => '[[asset:'+token+']]';

// Only these delimiters create elements. All user strings become text nodes.
export function parts(text:string) {
    return text.split(/(\[https:\/\/[^\s<>"\[\]]+\]|\[\[asset:[a-f0-9]{16}\]\]|\*\*[^*\n\[]+\*\*|\*[^*\n\[]+\*|`[^`\n\[]+`)/g)
        .map((value,index)=>{
            if (!(index%2)) return {tag:'span',value};
            if (value.startsWith('[[')) return {tag:'file',value:value.slice(8,-2)};
            if (value.startsWith('[https://')) {
                try {
                    const url=new URL(value.slice(1,-1));
                    if(url.protocol==='https:' && !url.username && !url.password) return {tag:'a',value:url.href};
                } catch { /* Leave malformed URLs as text. */ }
                return {tag:'span',value};
            }
            const bold=value.startsWith('**');
            return {tag:bold?'strong':value.startsWith('*')?'em':'code',value:bold?value.slice(2,-2):value.slice(1,-1)};
        });
}

export function pending(text:string, drafts:Draft[], saved:TaskFile[] = []) {
    const used=drafts.filter(f=>text.includes(reference(f.token)));
    const all=[...saved.filter(f=>text.includes(reference(f.token))),...used];
    if (all.length>12) throw Error('Keep at most 12 files per task.');
    if (all.some(f=>text.indexOf(reference(f.token))!==text.lastIndexOf(reference(f.token)))) throw Error('Keep only one marker for each attachment.');
    if (all.reduce((n,f)=>n+f.size,0)>limit) throw Error('Files exceed 1 MiB per task. Remove a file first.');
    if (all.reduce((n,f)=>n+f.pixels,0)>12000000) throw Error('Images exceed 12 megapixels per task.');
    return used.map(({name,token,alt,data})=>({name,token,alt,data}));
}

async function prepare(file:File):Promise<Draft> {
    let blob:Blob=file, name=file.name, alt='';
    const inline=['image/png','image/jpeg'].includes(file.type);
    if (inline) {
        alt=window.prompt('Describe '+name+' for readers who cannot see it')?.trim() || '';
        if (!alt) throw Error('Image skipped. Alt text is required.');
        if (file.size>limit/3) {
            if (!window.confirm('Fit '+name+' to a smaller JPEG for inline review? Cancel keeps the original.')) {
                if (file.size>limit) throw Error('Original exceeds 1 MiB.');
            } else {
                const img=await createImageBitmap(file);
                try {
                    const canvas=document.createElement('canvas');
                    for (let edge=1920;edge>=480;edge=Math.floor(edge*.75)) {
                        const ratio=Math.min(1,edge/Math.max(img.width,img.height));
                        canvas.width=Math.max(1,Math.round(img.width*ratio));
                        canvas.height=Math.max(1,Math.round(img.height*ratio));
                        const ctx=canvas.getContext('2d')!;
                        ctx.fillStyle='white';
                        ctx.fillRect(0,0,canvas.width,canvas.height);
                        ctx.drawImage(img,0,0,canvas.width,canvas.height);
                        blob=await new Promise<Blob>((resolve,reject)=>canvas.toBlob(b=>b?resolve(b):reject(Error('Image conversion failed.')),'image/jpeg',.84));
                        if (blob.size<=limit/3) break;
                    }
                    name=name.replace(/\.[^.]*$/,'')+'-review.jpg';
                } finally {img.close();}
            }
        }
    }
    if (!blob.size || blob.size>limit) throw Error('Choose a nonempty file up to 1 MiB.');
    let pixels=0;
    if (inline && typeof createImageBitmap==='function') {
        const image=await createImageBitmap(blob);
        pixels=image.width*image.height;
        image.close();
    }
    const bytes=new Uint8Array(await blob.arrayBuffer());
    let binary='';
    for(let i=0;i<bytes.length;i+=8192) binary+=String.fromCharCode(...bytes.subarray(i,i+8192));
    const token=Array.from(crypto.getRandomValues(new Uint8Array(8)),v=>v.toString(16).padStart(2,'0')).join('');
    return {token,name,alt,media:inline?blob.type:'application/octet-stream',size:bytes.length,pixels,data:btoa(binary)};
}

export function bindFiles(area:HTMLTextAreaElement,files:TaskFile[],read:FetchFile,readonly:boolean) {
    const drafts:Draft[]=[];
    const preview=document.createElement('div'), status=document.createElement('small');
    status.setAttribute('role','status');
    preview.style.cssText='white-space:pre-wrap;overflow-wrap:anywhere;min-width:0;max-width:100%';
    area.closest('.field')!.after(status,preview);
    const images=new Map<string,Promise<string>>();
    async function bytes(f:TaskFile) {
        const draft=drafts.find(d=>d.token===f.token);
        if(draft) return draft.data;
        const result=await read(f.token);
        if(!result.files.some(x=>x.token===f.token && x.name===f.name && x.media===f.media)) throw Error('File changed');
        return result.data;
    }
    function render() {
        preview.replaceChildren();
        const shown=new Set<string>();
        let list:HTMLUListElement|undefined;
        for(const line of area.value.split('\n')) {
            const item=line.startsWith('- '), heading=line.startsWith('# ');
            if (!item) list=undefined;
            if (item && !list) {list=document.createElement('ul');preview.append(list);}
            const row=document.createElement(item?'li':heading?'h3':'div');
            (list||preview).append(row);
            if(!line) row.append(document.createElement('br'));
            for(const {tag,value} of parts(item||heading?line.slice(2):line)) {
                if(tag!=='file') {
                    const node=document.createElement(tag);
                    node.textContent=value;
                    if(tag==='a') {
                        node.setAttribute('href',value);
                        node.setAttribute('rel','noreferrer noopener');
                    }
                    row.append(node);
                    continue;
                }
                const f=[...files,...drafts].find(x=>x.token===value);
                if(!f || shown.has(value) || shown.size>=12) { row.append(reference(value)); continue; }
                shown.add(value);
                if(f.alt && ['image/jpeg','image/png'].includes(f.media)) {
                    const img=document.createElement('img');
                    img.alt=f.alt;
                    img.style.cssText='display:block;max-width:100%;height:auto;margin:8px 0';
                    row.append(img);
                    if(!images.has(value)) images.set(value,bytes(f));
                    images.get(value)!.then(data=>{img.src='data:'+f.media+';base64,'+data;})
                        .catch(()=>{images.delete(value);img.replaceWith('Image unavailable. Reopen to retry.');});
                }
                const button=document.createElement('button');
                button.type='button';
                button.className='btn small';
                button.style.cssText='max-width:100%;white-space:normal;height:auto;overflow-wrap:anywhere';
                button.textContent='Download '+f.name;
                button.onclick=async()=>{
                    try {
                        const raw=atob(await bytes(f));
                        const a=document.createElement('a');
                        a.href=URL.createObjectURL(new Blob([Uint8Array.from(raw,c=>c.charCodeAt(0))],{type:'application/octet-stream'}));
                        a.download=f.name;
                        a.click();
                        setTimeout(()=>URL.revokeObjectURL(a.href),30000);
                    } catch { status.textContent='File unavailable. Check your access and reopen.'; }
                };
                row.append(button);
            }
        }
    }
    let busy=false;
    render();
    if(readonly || area.disabled) {
        area.hidden=true;
    } else {
        const bar=document.createElement('div');
        bar.style.cssText='display:flex;flex-wrap:wrap;gap:6px';
        status.textContent='Up to 12 files, 1 MiB and 12 megapixels total per task.';
        area.closest('.field')!.before(bar);
        function insert(text:string) {
            area.setRangeText(text,area.selectionStart,area.selectionEnd,'end');
            area.dispatchEvent(new Event('input',{bubbles:true}));
        }
        area.addEventListener('input',render);
        for(const [label,marker] of [['Heading','# '],['List','- '],['HTTPS link','['],['Bold','**'],['Italic','*'],['Code','`'],['Attach files','']]) {
            const b=document.createElement('button');
            b.type='button'; b.className='btn small'; b.textContent=label;
            b.onclick=()=>{
                if(!marker){picker.click();return;}
                const start=area.selectionStart, selection=area.value.slice(start,area.selectionEnd)||(marker==='['?'https://':label);
                insert(marker+selection+(marker==='['?']':marker.endsWith(' ')?'':marker));
                area.focus();
                area.setSelectionRange(start+marker.length,start+marker.length+selection.length);
            };
            bar.append(b);
        }
        async function add(list:File[]) {
            if(busy) return;
            busy=true;
            status.textContent='Preparing files…';
            try {
                for(const file of list) {
                    const draft=await prepare(file);
                    const text=area.value.slice(0,area.selectionStart)+reference(draft.token)+area.value.slice(area.selectionEnd);
                    pending(text,[...drafts,draft],files);
                    drafts.push(draft);
                    insert(reference(draft.token));
                }
                status.textContent='Save to upload. Remove a file marker to detach it.';
            } catch(e) { status.textContent=String(e); }
            finally {busy=false;}
        }
        const picker=document.createElement('input');
        picker.type='file'; picker.multiple=true;
        picker.onchange=()=>{void add(Array.from(picker.files||[]));picker.value='';};
        area.onpaste=e=>{if(e.clipboardData?.files.length){e.preventDefault();void add([...e.clipboardData.files]);}};
        area.ondragover=e=>{if(e.dataTransfer?.types.includes('Files'))e.preventDefault();};
        area.ondrop=e=>{if(e.dataTransfer?.files.length){e.preventDefault();void add([...e.dataTransfer.files]);}};
    }
    return ()=>{
        if(busy)throw Error('Wait for files to finish loading.');
        return pending(area.value,drafts,files);
    };
}
