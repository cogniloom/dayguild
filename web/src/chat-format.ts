import {esc} from './ui.js';

// Model output is untrusted. Only emit fixed tags and keep links, images and
// HTML inert. Match code and emphasis together so code stays literal.
function inline(text:string) {
    return esc(text).replace(/`([^`]+)`|\*\*([^*]+)\*\*/g,(_,code,bold)=>
        code===undefined?`<strong>${bold}</strong>`:`<code>${code}</code>`);
}

function cells(line:string) {
    if(!line.includes('|'))return [];
    const row=line.trim().replace(/^\|/,'');
    const parts:string[]=[];
    let start=0;
    for(let i=0;i<row.length;i++){
        if(row[i]==='\\'){i++;continue;}
        if(row[i]==='|'){
            parts.push(row.slice(start,i));
            start=i+1;
        }
    }
    if(start<row.length)parts.push(row.slice(start));
    return parts.map(s=>s.trim().replaceAll('\\|','|'));
}

export function chatFormat(source:string):string {
    // Bound DOM growth when a large reply is re-rendered with live updates.
    // Preserve the full answer as escaped text when beyond the formatting budget.
    if(source.length>32768||(source.match(/[\r\n|`*]/g)?.length||0)>1024)
        return `<pre tabindex="0">${esc(source)}</pre>`;
    const lines=source.replace(/\r\n?/g,'\n').split('\n');
    const out:string[]=[];
    let block:''|'p'|'ul'|'ol'='';
    function close(){
        if(block)out.push(`</${block}>`);
        block='';
    }
    for(let i=0;i<lines.length;i++){
        const line=lines[i].trim();
        if(!line){close();continue;}
        if(/^```[^`]*$/.test(line)){
            close();
            const start=++i;
            while(i<lines.length&&lines[i].trim()!=='```')i++;
            out.push(`<pre tabindex="0"><code>${esc(lines.slice(start,i).join('\n'))}</code></pre>`);
            continue;
        }
        const heading=/^(#{1,6})\s+(.+)$/.exec(line);
        if(heading){
            close();
            const level=Math.min(5,heading[1].length+2);
            out.push(`<h${level}>${inline(heading[2])}</h${level}>`);
            continue;
        }
        if(line.includes('|')&&lines[i+1]?.includes('|')){
            const header=cells(line),rule=cells(lines[i+1]);
            if(header.length>=2&&header.length<=12&&rule.length===header.length&&rule.every(s=>/^:?-+:?$/.test(s))){
                close();
                out.push('<div class="chat-table" tabindex="0"><table><thead><tr>',
                    ...header.map(s=>`<th scope="col">${inline(s)}</th>`),'</tr></thead><tbody>');
                i++;
                while(i+1<lines.length){
                    const row=cells(lines[i+1]);
                    if(row.length!==header.length)break;
                    out.push('<tr>',...row.map(s=>`<td>${inline(s)}</td>`),'</tr>');
                    i++;
                }
                out.push('</tbody></table></div>');
                continue;
            }
        }
        const item=/^(?:[-*+]|(\d{1,9})[.)])\s+(.+)$/.exec(line);
        const number=item?.[1];
        const next=item?(number?'ol':'ul'):'p';
        if(block!==next){
            close();
            block=next;
            out.push(number&&number!=='1'?`<ol start="${Number(number)}">`:`<${next}>`);
        }else if(block==='p')out.push('<br>');
        out.push(item?`<li>${inline(item[2])}</li>`:inline(line));
    }
    close();
    return out.join('');
}
