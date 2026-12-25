"""Generate crawlable public comparisons from the editorial records and survey snapshot."""
from html import escape as h
import json
from pathlib import Path
import re
from survey import selected, SURVEY
import manuals

HERE=Path(__file__).resolve().parent
PUBLIC=HERE.parent/'marketing'
ORIGIN='https://dayguild.com'
GROUPS={
    'Software delivery':['GitHub','Jira','GitLab','Azure DevOps','Linear','Redmine','YouTrack'],
    'Boards and workflows':['Trello','Asana','ClickUp','Microsoft Planner','monday.com','Airtable'],
    'Planning and docs':['Confluence','Notion','Obsidian','Google Workspace','Miro','Lucid','Coda']
}
records={}
prices={}
features={}
dayguild_features={
    'timeline':('Timeline and Gantt','Timeline and Gantt views'),
    'calendar':('Calendar','Calendar view for project tasks'),
    'reporting':('Reporting','Project and portfolio dashboards'),
    'capacity':('Workload','Hours, capacity and time off'),
    'baselines':('Schedule baselines','Saved dates and estimates'),
    'dependencies':('Task dependencies','Finish-to-start links'),
    'hours':('Time tracking','Log hours against tasks'),
    'fields':('Custom fields','Custom fields for each project'),
    'automation':('Automations','Rules on creation or status change'),
    'audit':('Activity history','Workspace audit log'),
    'planning':('Project views','Boards, lists, tables and roadmaps'),
    'portfolio':('Portfolios','1 portfolio with up to 5 projects'),
    'access':('Access controls','Roles and project permissions')
}
for groupfile,pricefile in [('devtools','devprices'),('boards','boardprices'),('planning','planprices')]:
    features.update(json.loads((HERE/(pricefile.replace('prices','features')+'.json')).read_text()))
    prices.update(json.loads((HERE/(pricefile+'.json')).read_text()))
    for item in json.loads((HERE/(groupfile+'.json')).read_text()):
        assert item['name'] not in records and re.fullmatch('[a-z0-9-]+',item['slug'])
        assert all(url.startswith('https://') for _,url in item['sources'])
        records[item['name']] = item
by_slug={record['slug']:record for record in records.values()}
ranking=selected()
assert set(records)=={k for k,_ in ranking}=={k for group in GROUPS.values() for k in group}
assert {r['slug'] for r in records.values()}==set(prices)==set(features) and len(prices)==20
home=(PUBLIC/'index.html').read_text()
def snippet(start,end):
    return home[home.index(start):home.index(end,home.index(start))+len(end)]
symbols=snippet('<svg class="defs"','</svg>')
symbols=symbols.replace('</svg>',(HERE/'icons.html').read_text()+'</svg>')
header=snippet('<header','</header>').replace('<a href="#','<a href="/#').replace('/#main','/')
footer=snippet('<footer','</footer>').replace('<a href="#','<a href="/#').replace('/#main','/')
arrow='<svg aria-hidden="true"><use href="#arrow"/></svg>'
def path(name):
    return '/compare/dayguild-vs-'+records[name]['slug']+'/'
def group(name):
    return next(g for g in GROUPS if name in GROUPS[g])

def render(url,title,desc,hero,body,name=None,manual=None):
    canonical = ORIGIN + url
    crumbs=[('Dayguild','/'),('Downloads','/downloads/')] if url=='/downloads/' else [('Dayguild','/'),('Compare','/compare/')]
    if name: crumbs.append(('Dayguild vs '+name,url))
    if manual: crumbs=manual
    ld={'@context':'https://schema.org','@type':'BreadcrumbList','itemListElement':[
        {'@type':'ListItem','position':i,'name':label,'item':ORIGIN+link}
        for i,(label,link) in enumerate(crumbs,1)]}
    is_download=url=='/downloads/'
    css='compare.css?v=4' if is_download else 'buyers.css?v=2'
    mode='comparisons' if is_download else ('comparison-guide' if name else 'comparison-index')
    nav=header if is_download else header.replace('href="/compare/"','href="/compare/" aria-current="page"')
    scripts='<script src="/compare.js?v=5" defer></script>'
    if manual:
        mode='manual'
        css='manual.css?v=2'
        nav=header.replace('href="/docs/"','href="/docs/" aria-current="page"') if url.startswith('/docs/') else header
        scripts='<script src="/manual.js?v=2" defer></script>'
    dest=PUBLIC/url.strip('/')
    dest.mkdir(parents=True,exist_ok=True)
    (dest/'index.html').write_text(f'''<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{h(title)}</title>
<meta name="description" content="{h(desc)}">
<link rel="canonical" href="{canonical}">
<meta property="og:url" content="{canonical}">
<meta property="og:title" content="{h(title)}">
<meta property="og:description" content="{h(desc)}">
<meta property="og:image" content="{ORIGIN}/assets/sunrise.webp">
<meta property="og:type" content="website">
<meta name="theme-color" content="#fff0ce">
<link rel="icon" href="/assets/dayguild-mark.svg" type="image/svg+xml">
<link rel="stylesheet" href="/site.css?v=9">
<link rel="stylesheet" href="/{css}">
<script type="application/ld+json">{json.dumps(ld).replace('<','&lt;')}</script>
<script src="/site.js?v=5" defer></script>{scripts}
</head>
<body class="{mode}"><a class="skip" href="#main">Skip to content</a>
{symbols}
<div class="mast">{nav}<div class="wrap mastcopy" id="main">{hero}</div></div>
<main class="wrap reading">{body}</main>
<div class="landscape" aria-hidden="true"></div>{footer}
</body></html>
''')

def money(value):
    return '$'+(f'{value:,.2f}' if round(value,2)!=round(value) else f'{value:,.0f}')

def cost(pr, yearly=False):
    if pr['four'] is None:
        return 'Hosting varies'
    return money(pr['four']*(12 if yearly else 1))

icons=json.loads((HERE/'icons.json').read_text())
decisions=json.loads((HERE/'decisions.json').read_text())
assert set(icons)==set(decisions)==set(prices)
SIGNUP='https://app.dayguild.com/guild/login?mode=signup'
def mark(slug='dayguild'):
    file='dayguild-mark.svg' if slug=='dayguild' else 'tools/'+icons[slug]['file']
    assert (PUBLIC/'assets'/file).is_file()
    return f'<img class="toolmark" src="/assets/{file}" alt="" width="42" height="42">'
def symbol(key):
    return f'<svg aria-hidden="true"><use href="#{key}"/></svg>'
def yes(label):
    return f'<span class="affirm">{symbol("check")}{h(label)}</span>'
def eligibility(slug, detail=False):
    if slug in ('asana','monday'):
        return '<span class="no">2 people only</span>'
    if slug=='microsoft-planner': return 'With Microsoft 365'
    if slug=='obsidian': return 'Local notes only'
    if slug=='redmine': return 'Self-hosted'
    return yes('Yes' if not detail else by_slug[slug]['freeTitle'])

def hub():
    hero='''<h1>Compare Dayguild.</h1>
<p>What would your team of four pay? Check free plans, project features and how often your AI agents can use each tool.</p>
<div class="quicksearch" hidden>
<svg aria-hidden="true" viewBox="0 0 24 24"><circle cx="10" cy="10" r="7"/><path d="m15 15 6 6"/></svg>
<input type="search" id="tool-search" aria-label="Search tools" placeholder="Search Jira, ClickUp, Notion…" autocomplete="off">
<button id="clear" type="button" aria-label="Reset search and category" hidden>Clear</button></div>'''
    items=''
    for name,_ in ranking:
        r=records[name]
        slug=r['slug']
        pr=prices[slug]
        rate=' / mo' if pr['four'] is not None else ''
        tariff=pr['plan']
        if slug=='youtrack': tariff='Cloud · 11 seats'
        elif slug=='monday': tariff='Basic · 5 seats + credits'
        elif slug=='coda': tariff='Pro · 4 Doc Makers'
        elif pr['billing'].startswith(('Annual','One-year')): tariff+=' · billed yearly'
        items+=f'''<li data-group="{group(name)}"><a class="listing" href="{path(name)}">
<div class="product">{mark(slug)}<div><strong>{h(name)}</strong><small>{h(r['structure'])}</small></div></div>
<div class="free"><span class="ml">Free for four?</span>{eligibility(slug)}</div>
<div class="tier"><span class="ml">Plan for four</span><strong>{cost(pr)}</strong>{rate}<small>{h(tariff)}</small></div>
<div class="cap"><span class="ml">MCP requests</span>{h(r['mcpTitle'])}</div>
<span class="jump">Compare {symbol('up')}</span></a></li>'''
    tabs=''.join(f'<button type="button" data-group="{key}" aria-pressed="{str(not key).lower()}">{key or "All tools"}</button>' for key in ('','Boards and workflows','Software delivery','Planning and docs'))
    body=f'''<section aria-label="Project management tools">
<div class="filters" hidden role="group" aria-label="Filter by type of work">{tabs}<span id="matches" aria-live="polite">20 tools</span></div>
<div class="directory">
<div class="listing directory-labels" aria-hidden="true"><span>Tool</span><span>Free for four?</span><span>Plan for four</span><span>MCP requests</span></div>
<div class="listing benchmark"><div class="product">{mark()}<div><strong>Dayguild</strong><small>Projects with your own Codex</small></div></div>
<div class="free"><span class="ml">Free for four?</span>{yes("Yes")}</div>
<div class="tier"><span class="ml">Plan for four</span><strong>$0</strong> / mo<small>Public beta</small></div>
<div class="cap"><span class="ml">MCP requests</span>90/min per member<small>No daily or monthly cap</small></div>
<a class="jump" href="{SIGNUP}" aria-label="Try Dayguild for free">Try free {symbol('up')}</a></div>
<ol id="tools">{items}</ol></div>
<div id="empty" hidden><h3>No matching tools</h3><p>Try a different name or category.</p><button id="reset-all" type="button">View all 20 tools</button></div>
<p class="explain">Prices are in USD per month for four people on the plan shown. Paid upgrades can be optional. Each guide explains billing terms, AI costs and how the provider counts requests.</p>
</section>
<section class="method" id="method"><h2>How we chose these tools</h2>
<p>We ordered the tools by reported use in the <a href="{SURVEY}">2025 Stack Overflow Developer Survey</a>. The collaboration question had 30,065 respondents. People could select multiple tools, including suites with project planning features.</p>
<p>The results describe <a href="https://survey.stackoverflow.co/2025/methodology/">developers in this survey</a> and cover each whole product. GitHub’s count, for instance, includes people who use it only to host code. Worldwide usage can differ.</p>
<details><summary>View the 20 survey counts</summary><ol>{''.join(f'<li>{h(name)} · {count:,}</li>' for name,count in ranking)}</ol></details>
<p>Dayguild’s beta includes one portfolio and five projects. Bring your own Codex plan or API key. The 90 requests per minute are shared by a member’s API tokens. MCP also has a limit of 100 requests per minute per IP.</p></section>'''
    render('/compare/','Compare Dayguild with 20 project management tools',
           'Compare project tools for a team of four. See free limits, paid plan costs, agent features and MCP request allowances for Jira, Asana, ClickUp and more.',hero,body)

def guide(i,name,count):
    item=records[name]
    slug=item['slug']
    pr=prices[slug]
    n=h(name)
    copy=decisions[slug]
    hero=f'''<div class="duel" aria-hidden="true">{mark()}<em>vs</em>{mark(slug)}</div>
<h1>Dayguild <span>vs</span> {n}</h1><p>{h(copy['summary'])}</p>
<div class="heroactions"><a class="button" href="{SIGNUP}">Try Dayguild free {symbol('up')}</a><a href="/compare/" class="choose-tool">Compare another tool {arrow}</a></div>'''
    def cell(value,note=''):
        return '<td>'+value+(f'<small>{h(note)}</small>' if note else '')+'</td>'
    def row(icon,label,ours,theirs,ours_note='',their_note='',cl=''):
        return f'<tr class="{cl}"><th scope="row">{symbol(icon)}<span>{label}</span></th>'+cell(ours,ours_note)+cell(theirs,their_note)+'</tr>\n'
    def amount(text,data=''):
        return f'<strong {data}>{text}</strong>'+(' <span class="per">/ month</span>' if text.startswith('$') else '')
    data=f'aria-live="polite" data-month="{cost(pr)}" data-year="{cost(pr,True)}"'
    basis=(money(pr['seat'])+(' per Doc Maker' if slug=='coda' else ' per user')+'/mo') if pr['seat']!=None else pr['billing']
    basis={'azure-devops':'First 5 users included','monday':'5 seats plus AI credits','youtrack':'11-seat minimum'}.get(slug,basis)
    yearly=pr['billing'].startswith(('Annual','One-year'))
    plan_note=pr['plan']+' · '+basis+(' · billed yearly' if yearly else '')
    if slug=='redmine':plan_note='Self-hosted · $0 license fee'
    if slug=='monday':plan_note='Basic · 5 seats plus AI credits, before discounts'
    first=row('coins','Cost for four',amount('$0'),amount(cost(pr),data),'Public beta · 4 members',plan_note,'totals')
    free=eligibility(slug,True)
    first+=row('gift','Free plan',yes('4 people'),free,'1 portfolio · 5 projects',item['freeDetail'])
    first+=row('connector','MCP requests',yes('90/min per member'),h(item['mcpTitle'])+'<small><a href="#mcp">How requests count ↓</a></small>','No daily or monthly cap')
    first+=row('spark','AI for tasks','Your own Codex',h(item['ai']),'ChatGPT plan or API key','Access depends on the plan')
    second=row('layers','Organize work','Projects, boards and tasks',h(item['structure']))
    assert len({key for key,_,_ in features[slug]})==len(features[slug])>=3
    for key,feature,source in features[slug]:
        title,ours=dayguild_features[key]
        assert source.startswith('https://')
        their_feature=f'<a href="{h(source)}" class="feature-source">{h(feature)} {symbol("up")}</a>'
        icon={'timeline':'timeline','hours':'time','capacity':'person','reporting':'report','audit':'time','dependencies':'connector','automation':'spark','fields':'list','calendar':'timeline','planning':'layers','access':'person'}.get(key,'bookmark')
        second+=row(icon,h(title),yes(ours),their_feature)
    second+=row('check','Review work','Manual review or auto-complete',h(item['review']))
    second+=row('bookmark','Plan details','<a href="/#pricing">Dayguild pricing '+arrow+'</a>',f'<a href="{h(pr["priceUrl"])}">{n} pricing {symbol("up")}</a>')
    refs=[(name+' pricing',pr['priceUrl']),(name+' MCP',pr['mcpUrl'])]
    if pr.get('extraUrl'): refs.append(('Plan and usage details',pr['extraUrl']))
    if pr.get('limitUrl'): refs.append(('API request limits',pr['limitUrl']))
    refs.extend(item['sources'])
    links=''.join(f'<li><a href="{h(link)}">{h(label)} ↗</a></li>' for label,link in refs if link)
    choices=GROUPS[group(name)]
    j=choices.index(name)
    other=''.join(f'<a href="{path(k)}">{mark(records[k]["slug"])}Dayguild vs {h(k)} {arrow}</a>' for k in [choices[j-1],choices[(j+1)%len(choices)]])
    period='' if pr['four'] is None else '''<div id="periods" hidden role="group" aria-label="Time period for four-person total"><button aria-pressed="true" data-period="month">Monthly</button><button aria-pressed="false" data-period="year">Yearly</button></div>'''
    hint={
        'asana':'Asana Personal covers two people. Four teammates need Starter or above.',
        'monday':'Four people need five paid monday.com seats. The estimate includes AI credits.',
        'obsidian':'Local notes are free. The figures cover a shared vault using Obsidian Sync.',
        'microsoft-planner':'Check whether your Microsoft 365 subscription already includes basic Planner.',
        'google-workspace':'Both offer a free option for four. Business Starter includes business email.',
        'redmine':'Both have a $0 software fee. Redmine needs a server and ongoing maintenance.',
        'azure-devops':'Both cover four people at $0. Azure DevOps Basic starts charging at user six.',
        'youtrack':'Four people can use either tool for free. YouTrack’s smallest paid subscription covers 11 people.',
    }.get(slug, f'Both cover four people for free. {name} {pr["plan"]} is an optional upgrade.')
    body=f'''<article>
<section id="features">
<div class="sectionheading"><h2>Side by side</h2>{period}</div>
<p class="cost-hint">{h(hint)}</p>
<table aria-label="Dayguild and {n} pricing, AI and features">
<thead><tr><th scope="col"><span class="visually-hidden">What you get</span></th>
<th scope="col"><div>{mark()}Dayguild</div></th><th scope="col"><div>{mark(slug)}{n}</div></th></tr></thead>
<tbody>{first}</tbody><tbody id="projects">{second}</tbody></table>
<p class="basis">{h(pr['billing'])}. {h(pr['costNote'])} {'USD before tax. Yearly totals use 12 months at the same rate. ' if pr['four']!=None else ''}AI usage and add-ons can cost extra.</p>
</section>
<section id="agents"><h2>Which fits your team?</h2>
<div class="twoup"><div><h3>{mark()}Choose Dayguild if…</h3><p>{h(copy["ours"])}</p></div>
<div><h3>{mark(slug)}Choose {n} if…</h3><p>{h(copy["theirs"])}</p></div></div>
<div class="inpractice"><h3>From assignment to review</h3>
<p>Give one specialist a task and choose its model. With background work on, Connect starts Codex on your computer. When the draft arrives, you can ask for changes, hand it to another specialist or approve it yourself.</p>
<div><a class="button" href="/#how">Try the demo {arrow}</a><a class="choose-tool" href="/docs/migrate/{slug}/">Move from {n} {symbol("arrow")}</a><a class="choose-tool" href="/downloads/">Download Connect {symbol("down")}</a></div></div></section>
<section id="mcp"><h2>How many MCP requests?</h2>
<p>One task can take several requests. An assistant might read a task, check its dependencies and post a result.</p>
<div class="twoup"><div><h3>{mark()}Dayguild</h3><strong>90 requests per minute</strong>
<p>Each member shares that rate across their API tokens in a Guild. MCP also has a shared limit of 100 requests per minute per IP. No daily or monthly cap. Your Codex usage limits still apply.</p></div>
<div><h3>{mark(slug)}{n}</h3><strong>{h(item['mcpTitle'])}</strong><p>{h(pr['mcpNote'])}</p><a href="{h(pr['mcpUrl'])}">{n} MCP documentation {symbol("up")}</a></div></div></section>
<section class="references"><details><summary>Sources and pricing assumptions</summary>
<p>Reviewed December 24, 2026. We compare free access and a named plan for four people. Discounts and regional pricing can vary. A missing published limit does not imply unlimited use.</p>
<ul>{links}</ul><p>{count:,} people reported using {n} in the 2025 Stack Overflow survey. <a href="/compare/#method">See our selection method</a>.</p></details></section>
</article><nav class="related" aria-label="Related comparisons">{other}</nav>'''
    render(path(name),f'Dayguild vs {name} | Pricing, AI agents and MCP limits',
           f'Compare Dayguild and {name} for four people. Check free plan limits, team pricing, Codex workflows and MCP request allowances.',hero,body,name)

def downloads():
    hero='''<h1>Dayguild <em>Connect.</em></h1>
<p>Run Codex on your computer. Connect picks up new tasks, and Studio gives you a local terminal for working with Codex directly.</p>'''
    files=[
        ('Windows','x64','WINX','windows-amd64.zip'),
        ('Windows','ARM64','WINARM','windows-arm64.zip'),
        ('macOS','Apple silicon','MAC','darwin-arm64.zip'),
        ('Linux','x86-64','LINUX','linux-amd64.tar.gz')]
    bundles=''
    for os,arch,key,file in files:
        bundles+=f'''<li><div><h3>{os}</h3><span>{arch}</span></div>
        <a class="button" download href="/downloads/files/{file}" aria-label="Download {os} {arch}">Download ↓</a>
        <small>{'ZIP' if file.endswith('.zip') else 'TAR.GZ'} · @{key}SIZE@ · <a href="/downloads/files/{file}.sha256" download>SHA-256</a></small></li>'''
    commands=[
      ('PowerShell','Windows x64 and ARM64','ps1',"""& { $f = Join-Path $env:TEMP ("dayguild-" + [guid]::NewGuid() + ".ps1"); Invoke-WebRequest -UseBasicParsing https://dayguild.com/install.ps1 -OutFile $f -ErrorAction Stop; & $f }"""),
      ('Bash','Linux x86-64 and Apple silicon Macs','sh','(f=$(mktemp) && curl -fsSL https://dayguild.com/install.sh -o "$f" && bash "$f")')]
    cli=''
    for label,systems,ext,cmd in commands:
        cli+=f'''<div class="terminal"><div><h3>{label}</h3><a href="/install.{ext}" download>Download script ↓</a></div>
        <p>{systems}</p><div class="copyline"><code>{h(cmd)}</code><button type="button" class="copy" aria-live="polite" hidden>Copy</button></div></div>'''
    body=f'''<section class="packages"><div class="sectionheading"><h2>Desktop downloads</h2><a href="#cli">Install from the terminal ↓</a></div>
<ul>{bundles}</ul>
<p class="fine">Connect 2 includes Studio and Codex CLI 0.179.0. Windows and macOS builds are unsigned previews. Keep your system protections enabled. You can download before signing in.</p>
<details><summary>Which version should I choose?</summary><p>On Windows, open Settings → System → About → System type. Choose x64 for Intel or AMD, or ARM64 for an ARM processor. On a Mac, check About This Mac for an Apple chip. Linux requires x86-64.</p></details>
</section>
<div class="install-help"><a href="/docs/install/">Installation guides</a><a href="/docs/configure/">Configure Connect</a><a href="/docs/uninstall/">Uninstall Connect</a><a href="/docs/troubleshooting/">Troubleshooting</a></div>
<section id="cli"><h2>Install from the terminal</h2><p>Copy your command into a regular terminal on your computer. Each installer verifies the package’s SHA-256 checksum and installs for your account. Run <code>dayguild</code> to pair when you’re ready.</p>
{cli}
<p class="fine">Windows adds the command to your user PATH. The Bash installer uses <code>~/.local/bin</code> and prints the full command if needed. If a security policy blocks a script, review it with your administrator.</p>
</section>
<section class="instructions"><h2>Get connected</h2><ol>
<li><strong>Start Connect.</strong> Run <code>dayguild</code> after installing. For a manual download, extract the whole archive and open Dayguild Connect. On Linux, open Start Dayguild Connect.</li>
<li><strong>Pair your device.</strong> Sign in to <a href="https://app.dayguild.com/#codex">Dayguild</a>, check all eight digits and approve only your own pairing. Complete the separate OpenAI device sign-in with your own eligible account.</li>
<li><strong>Choose when to work.</strong> Enable background work to start assignments automatically. Keep your computer awake and connected. To open the separate local Studio, run <code>dayguild studio</code>.</li>
</ol></section>'''
    render('/downloads/','Download Dayguild Connect for Windows, macOS and Linux',
           'Download Dayguild Connect and Studio for Windows x64, Windows ARM64, Apple silicon and Linux. Install from PowerShell or Bash, then pair your own Codex.',hero,body)

if __name__=='__main__':
    hub()
    for i,(name,count) in enumerate(ranking,1): guide(i,name,count)
    downloads()
    urls=['/','/compare/']+[path(name) for name,_ in ranking]+['/downloads/']
    manuals.formats()
    urls += manuals.notices(render)
    urls += sorted('/' + file.parent.relative_to(PUBLIC).as_posix() + '/'
                   for file in (PUBLIC / 'docs').rglob('index.html') if file.parent.name != 'search')
    sitemap=''.join(f'  <url><loc>{ORIGIN}{url}</loc></url>\n' for url in urls)
    (PUBLIC/'sitemap.xml').write_text('<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n'+sitemap+'</urlset>\n')
    (PUBLIC/'robots.txt').write_text(f'User-agent: *\nAllow: /\nSitemap: {ORIGIN}/sitemap.xml\n')
