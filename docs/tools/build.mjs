// Build an offline edition. Source headings define sheets and PDF destinations.
import { readFileSync, readdirSync, mkdirSync, copyFileSync, cpSync, mkdtempSync, rmSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { join, resolve } from 'node:path';
import { tmpdir } from 'node:os';
import assert from 'node:assert/strict';
import { marked } from 'marked';
import { chromium } from 'playwright';

const root = fileURLToPath(new URL('../..', import.meta.url));
const manual = join(root, 'docs/manual');
const out = resolve(root, 'build/manual');
const version = '2026.12';
const baseline = 'ba3ab9233d8cd16a4764d9943c0d72adcbecfd2a';
const text = path => readFileSync(path, 'utf8');
const data = (file, type) => `data:${type};base64,${readFileSync(file).toString('base64')}`;
const logo = data(join(root,'branding/sun.svg'),'image/svg+xml');
const css = text(join(root,'docs/tools/manual.css'))
    .replace('FONT_SANS',data(join(root,'marketing/assets/strata-font.woff2'),'font/woff2'))
    .replace('FONT_SERIF',data(join(root,'marketing/assets/source-serif-normal.woff2'),'font/woff2'));
const pad = num => String(num).padStart(2,'0');
const refs = new Set();
const used = new Set();
const check = process.argv.includes('--check');
const stage = mkdtempSync(join(tmpdir(),'dayguild-manual-'));
process.on('exit',()=>rmSync(stage,{recursive:true,force:true}));
const pack = join(stage,'source');
mkdirSync(pack);
if(!check)mkdirSync(out,{recursive:true});
const products=JSON.parse(text(join(root,'comparisons/transfers.json')));
execFileSync('python3',[join(root,'docs/tools/transfers.py'),pack]);
const chapters = readdirSync(manual).filter(file => /^\d\d-.*\.md$/.test(file)).sort();

function readChapter(file) {
    const [heading,...topics] = text(file).trim().split(/^## /m);
    assert.ok(heading.startsWith('# ') && topics.length, file);
    const name=heading.trim().slice(2);
    return {name, topics: topics.map(section=>{
        const [title,...lines]=section.split('\n');
        assert.ok(!refs.has(title),title);
        refs.add(title);
        const html=marked.parse(lines.join('\n')).replace(/<img src="([^"]+)"/g,(_,src)=>{
            assert.match(src,/^figures\/[a-z-]+\.(svg|png)$/);
            used.add(src.slice(8));
            const diagram=src.endsWith('.svg');
            const uri=data(join(manual,src),diagram?'image/svg+xml':'image/png');
            return `<img class="${diagram?'diagram':'capture'}" src="${uri}"`;
        });
        return {name,title,html};
    })};
}

const books=[
    {title:'Technical manual',slug:'Technical-Manual',
     intro:'Installation, configuration and recovery for Dayguild Connect, the Guild gateway and the standalone board.',
     scope:'For members, administrators and integration developers. Screens use synthetic data. Model responses, device codes and usage values in the Guild walkthrough are test fixtures.',
     chapters:chapters.map(file=>readChapter(join(manual,file)))},
    {title:'Data transfer reference',slug:'Data-Transfer-Reference',
     intro:'Import and export procedures, column mappings and sample files for 23 project management tools.',
     scope:'Each preset moves task fields through a file. Verify destination support before cutover. Retain the original system until your team has checked the results.',
     chapters:[readChapter(join(pack,'transfers.md'))]}
];
assert.deepEqual([...used].sort(),readdirSync(join(manual,'figures')).sort());
assert.equal(books[1].chapters[0].topics.length,23);
const browser=await chromium.launch({headless:true,args:['--disable-background-networking']});
try {
    for(const book of books) {
        const {title,chapters}=book;
        const sheets=chapters.flatMap((c,i)=>c.topics.map((v,j)=>({...v,section:pad(i+1),n:pad(j+1)})));
        const groups=chapters.map(c=>sheets.filter(s=>s.name===c.name));
        sheets.forEach((s,i)=>s.page=i+3);
        const tocGroups=groups.length>1?groups:[sheets.slice(0,12),sheets.slice(12)];
        const columns=groups.length>1?[groups.slice(0,3),groups.slice(3)]:tocGroups.map(g=>[g]);
        const table=columns.map(col=>`<div>${col.map(group=>`<div class="group"><h3>${groups.length===1?'Presets '+group[0].n+'–'+group.at(-1).n:group[0].section+' · '+group[0].name}</h3>
            ${group.map(t=>`<a href="#p${t.page}"><small>${t.n}</small>${t.title}<span>${t.page}</span></a>`).join('')}</div>`).join('')}</div>`).join('');
        const header=`<header><img src="${logo}" alt=""><b>Dayguild</b><span>${title} &nbsp; / &nbsp; ${version}</span></header>`;
        const footer=i=>`<footer>Connect 2 &nbsp; / &nbsp; Codex 0.179.0<a href="#contents">Contents</a><b>${pad(i)} &nbsp; / &nbsp; ${sheets.length+2}</b></footer>`;
        const formats=groups.length>1?'':Object.entries({csv:'CSV',tsv:'TSV',json:'JSON',md:'Markdown'}).map(([id,label])=>{
            const entries=products.flatMap((p,i)=>p.format===id?[`<a href="#p${sheets[i].page}">${p.name}</a>`]:[]);
            return `<div class="format"><b>${label}</b><div>${entries.join(' · ')}</div></div>`;
        }).join('');
        const html=`<!doctype html><html lang="en"><meta charset="utf-8"><title>Dayguild · ${title} · ${version}</title>
        <style>${css}</style><body>
        <section class="page cover"><div class="brand"><img src="${logo}" alt="">Dayguild</div>
        <div class="kicker edition">Edition ${version} &nbsp; / &nbsp; 25 December 2026</div>
        <h1>${title}</h1><p>${book.intro}</p>
        ${groups.map((g,i)=>`<a class="index" href="#p${g[0].page}"><small>${pad(i+1)}</small>${g[0].name}<span>${pad(g[0].page)} – ${pad(g.at(-1).page)}</span></a>`).join('')}
        ${formats}<div class="scope">${book.scope}</div>${footer(1)}</section>
        <section class="page toc" id="contents">${header}<main><div class="kicker">Dayguild · ${version}</div>
        <h2>Contents</h2><p>Select a topic to jump to its page. Each footer returns here. Software baseline <a href="https://github.com/cogniloom/dayguild/tree/${baseline}">${baseline.slice(0,7)}</a>.</p>
        <div class="colset">${table}</div>
        ${groups.length===1?'<h3>Before importing</h3><p>Use a UTF-8 file up to 5 MiB, 2,000 rows and 150 columns. Run the sample in an empty project first. Verify status mappings, dates, skipped duplicates and access before assigning imported work. Consult the technical manual for batch recovery.</p>':''}</main>${footer(2)}</section>
        ${sheets.map(s=>`<section class="page" id="p${s.page}">${header}<main>
        <div class="kicker">${s.section}.${s.n} &nbsp; / &nbsp; ${s.name}</div>
        <h2>${s.title}</h2>${s.html}</main>${footer(s.page)}</section>`).join('')}
        </body></html>`;
        const page=await browser.newPage({serviceWorkers:'block'});
        const errors=[];
        page.on('pageerror',err=>errors.push(err.message));
        await page.route('**/*',route=>route.abort());
        await page.emulateMedia({media:'print'});
        await page.setContent(html);
        const issues=await page.evaluate(async()=>{
            await document.fonts.ready;
            await Promise.all([...document.images].map(img=>img.decode()));
            const errors=[];
            const rect=el=>el.getBoundingClientRect();
            const bottom=el=>rect(el).bottom;
            for(const sheet of document.querySelectorAll('.page')){
                const main=sheet.querySelector('main');
                if(!main){
                    if(bottom([...sheet.querySelectorAll('.index,.format')].at(-1))>rect(sheet.querySelector('.scope')).top-12)errors.push('cover');
                    continue;
                }
                const limit=rect(sheet.querySelector('footer')).top-16;
                const crowded=()=>bottom(main)>limit;
                // Keep one task on a sheet. Shrink figures before reducing the type size.
                for(let h=130;crowded()&&h>=88;h-=2)main.style.setProperty('--max-height',h+'mm');
                for(let size=10.9;crowded()&&size>=9.6;size-=.1) main.style.fontSize=size.toFixed(1)+'pt';
                if(crowded())errors.push([sheet.id,main.querySelector('h2').textContent,Math.ceil(bottom(main)-limit)]);
                for(const node of main.querySelectorAll('pre,td,th,p,a,h2,li,img')){
                    if(rect(node).right>rect(main).right+1 || node.scrollWidth>node.clientWidth+1&&node.clientWidth)errors.push([sheet.id,'width',node.innerText?.slice(0,30)]);
                }
            }
            for(const a of document.querySelectorAll('a[href^="#"]')) if(!document.getElementById(a.hash.slice(1)))errors.push(a.hash);
            return errors;
        });
        assert.deepEqual([...errors,...issues],[],JSON.stringify([...errors,...issues]));
        if(!check)await page.pdf({path:join(out,`Dayguild-${book.slug}-${version}.pdf`),printBackground:true,preferCSSPageSize:true,outline:true,tagged:true});
        console.log(title,sheets.length+2,'pages checked');
        await page.close();
    }
} finally { await browser.close(); }
if (!check) {
    for (const file of [...chapters,'dayguild.1','examples/brief.md','examples/scope.txt','examples/jira.csv',...[...used].map(name=>'figures/'+name)]) {
        const to=join(pack,'manual',file);
        cpSync(join(manual,file),to);
    }
    for (const file of ['README.md','local.md','hosting.md','releases.md'])copyFileSync(join(root,'docs',file),join(pack,file));
    for (const file of ['LICENSE','THIRD_PARTY_NOTICES.md','CONTRACT.md'])copyFileSync(join(root,file),join(pack,file));
    for (const file of ['licenses/Strata-MIT.txt','vendor/sqlcipher/LICENSE','vendor/golang.org/x/sys/LICENSE',
        'vendor/golang.org/x/sys/PATENTS','web/public/assets/strata-font-LICENSE.txt',
        'web/public/assets/source-serif-LICENSE.txt','cmd/dayguild-worker/LICENSE-Go.txt','cmd/dayguild-worker/LICENSE-Codex.txt']) {
        cpSync(join(root,file),join(pack,file));
    }
    execFileSync('python3',[join(root,'docs/tools/package.py'),out,version,pack,baseline],{stdio:'inherit'});
}
